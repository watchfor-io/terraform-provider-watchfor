// Command gen writes internal/monitortype/types_gen.go: the typed settings
// of every monitor type, derived from the catalog snapshot
// (internal/catalog/monitor_types.json) and the override tables in
// overrides.go.
//
//	go run ./internal/monitortype/gen
//
// It works offline and is part of `make generate`. It fails, instead of
// guessing, when the catalog has something the tables do not cover.
package main

import (
	"bytes"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/catalog"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "monitortype gen:", err)
		os.Exit(1)
	}
}

// field is one generated attribute.
type field struct {
	Attr        string
	Key         string
	Kind        string
	Required    bool
	Secret      bool
	Enum        []string
	IntEnum     []int64
	Min, Max    *float64
	MinLen      int
	MaxLen      int
	MinItems    int
	MaxItems    int
	ElemEnum    []string
	ElemMin     *float64
	ElemMax     *float64
	Description string
	Default     string
	Sensitive   bool
	// SecretOverride: secret by secretKeys, not by the catalog.
	SecretOverride bool
	Pending        bool
	WriteOnlyTwin  bool
	Fields         []field
}

type monitorType struct {
	Name   string
	Label  string
	Fields []field
}

func run() error {
	cat := catalog.Get()
	var types []monitorType
	var without []string
	used := map[string]bool{}

	for _, ct := range cat.Types {
		mt := monitorType{Name: ct.Type, Label: ct.Label}
		seen := map[string]string{}
		for _, key := range ct.ConfigKeys() {
			cf, _ := ct.Field(key)
			scoped := ct.Type + "." + key
			if _, skip := excluded[scoped]; skip {
				used["excluded:"+scoped] = true
				continue
			}
			f, err := buildField(ct, cf, used)
			if err != nil {
				return fmt.Errorf("%s: %w", scoped, err)
			}
			if other, dup := seen[f.Attr]; dup {
				return fmt.Errorf("%s: attribute name %q is already used by key %q", scoped, f.Attr, other)
			}
			seen[f.Attr] = key
			mt.Fields = append(mt.Fields, f)
		}
		for _, cf := range pending[ct.Type] {
			scoped := ct.Type + "." + cf.Key
			if _, listed := ct.Field(cf.Key); listed {
				return fmt.Errorf("%s: the catalog lists this key now; delete it from `pending` in overrides.go", scoped)
			}
			used["pending:"+scoped] = true
			f, err := buildField(ct, cf, used)
			if err != nil {
				return fmt.Errorf("%s: %w", scoped, err)
			}
			f.Pending = true
			if other, dup := seen[f.Attr]; dup {
				return fmt.Errorf("%s: attribute name %q is already used by key %q", scoped, f.Attr, other)
			}
			seen[f.Attr] = cf.Key
			mt.Fields = append(mt.Fields, f)
		}
		if len(mt.Fields) == 0 {
			without = append(without, ct.Type)
			continue
		}
		types = append(types, mt)
	}

	if err := checkOverridesUsed(used); err != nil {
		return err
	}
	if err := checkFamilies(cat); err != nil {
		return err
	}

	src, err := render(types, without)
	if err != nil {
		return err
	}
	out := filepath.Join(packageDir(), "types_gen.go")
	if err := os.WriteFile(out, src, 0o644); err != nil {
		return err
	}
	attrs := 0
	for _, t := range types {
		attrs += len(t.Fields)
	}
	fmt.Printf("wrote %s: %d monitor types with settings (%d attributes), %d without\n", out, len(types), attrs, len(without))
	fmt.Printf("overrides: %d union kinds, %d excluded keys, %d renamed attributes, %d replaced descriptions, %d missing descriptions, %d nested descriptions\n",
		len(unions), len(excluded), len(attrNames), len(descriptions), len(fallbackDescriptions), len(nestedDescriptions))
	return nil
}

func buildField(ct catalog.MonitorType, cf catalog.ConfigField, used map[string]bool) (field, error) {
	scoped := ct.Type + "." + cf.Key
	schema, err := cf.ParseSchema()
	if err != nil {
		return field{}, fmt.Errorf("schema: %w", err)
	}
	if schema == nil {
		return field{}, fmt.Errorf("the catalog snapshot has no schema for this field; refresh it from an API that serves ?include=schema (make catalog)")
	}
	f, err := fromSchema(scoped, schema, used)
	if err != nil {
		return f, err
	}
	f.Key, f.Attr, f.Secret = cf.Key, attrName(cf.Key, used), cf.Secret
	if n, name, ok := lookup(minItems, ct.Type, cf.Key); ok {
		used["minItems:"+name] = true
		f.MinItems = n
	}
	if sensitive[scoped] {
		used["sensitive:"+scoped] = true
		f.Sensitive = true
	}
	if secretKeys[scoped] {
		used["secret:"+scoped] = true
		f.Secret, f.SecretOverride = true, true
	}
	if f.Secret && f.Kind != "String" {
		return f, fmt.Errorf("secret field of kind %s; secrets must be strings", f.Kind)
	}
	if def := cf.DefaultValue(); len(def) > 0 && !f.Secret {
		f.Default = string(def)
	}
	f.Description, err = describe(ct, cf, f, used)
	return f, err
}

// fromSchema maps a JSON Schema to an attribute kind with its constraints.
// path is "type.key" for a config field and "type.key.property" below it.
func fromSchema(path string, s *catalog.Schema, used map[string]bool) (field, error) {
	var f field
	if len(s.AnyOf) > 0 {
		// A closed list of numbers is an enum of numbers.
		if nums, ok := numericConsts(s.AnyOf); ok {
			f.Kind, f.IntEnum = "Int", nums
			return f, nil
		}
		kind, ok := unions[path]
		if !ok {
			return f, fmt.Errorf("the API accepts several JSON types here (anyOf); name the attribute kind in `unions` in overrides.go")
		}
		used["union:"+path] = true
		f.Kind = kind
		return f, nil
	}

	switch s.Type {
	case "string":
		f.Kind, f.Enum = "String", s.Enum
		f.MinLen, f.MaxLen = deref(s.MinLength), deref(s.MaxLength)
	case "boolean":
		f.Kind = "Bool"
	case "integer":
		f.Kind, f.Min, f.Max = "Int", s.Minimum, s.Maximum
	case "number":
		f.Kind, f.Min, f.Max = "Float", s.Minimum, s.Maximum
	case "array":
		if s.Items == nil {
			return f, fmt.Errorf("array without an item schema")
		}
		f.MinItems, f.MaxItems = deref(s.MinItems), deref(s.MaxItems)
		switch s.Items.Type {
		case "string":
			f.Kind, f.ElemEnum = "StringSet", s.Items.Enum
		case "integer":
			f.Kind, f.ElemMin, f.ElemMax = "IntSet", s.Items.Minimum, s.Items.Maximum
		case "object":
			nested, err := objectFields(path, s.Items, used)
			if err != nil {
				return f, err
			}
			f.Kind, f.Fields = "ObjectList", nested
		default:
			return f, fmt.Errorf("array of %q is not supported by the generator", s.Items.Type)
		}
	case "object":
		switch {
		case len(s.Properties) > 0:
			nested, err := objectFields(path, s, used)
			if err != nil {
				return f, err
			}
			f.Kind, f.Fields = "Object", nested
		case s.AdditionalProperties != nil && s.AdditionalProperties.Type == "object":
			nested, err := objectFields(path, s.AdditionalProperties, used)
			if err != nil {
				return f, err
			}
			f.Kind, f.Fields = "ObjectMap", nested
		case s.AdditionalProperties != nil && (s.AdditionalProperties.Type == "number" || s.AdditionalProperties.Type == "integer"):
			f.Kind = "FloatMap"
			f.ElemMin, f.ElemMax = s.AdditionalProperties.Minimum, s.AdditionalProperties.Maximum
		default:
			return f, fmt.Errorf("object without properties or typed values is not supported by the generator")
		}
	default:
		return f, fmt.Errorf("unknown schema type %q", s.Type)
	}
	return f, nil
}

// objectFields returns the nested attributes of an object schema, sorted by
// attribute name.
func objectFields(path string, s *catalog.Schema, used map[string]bool) ([]field, error) {
	names := make([]string, 0, len(s.Properties))
	for name := range s.Properties {
		names = append(names, name)
	}
	sort.Strings(names)
	var out []field
	for _, name := range names {
		nested, err := fromSchema(path+"."+name, s.Properties[name], used)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		nested.Key, nested.Attr = name, snake(name)
		nested.Required = slices.Contains(s.Required, name)
		if sensitive[path+"."+name] {
			used["sensitive:"+path+"."+name] = true
			nested.Sensitive = true
		}
		if _, key, ok := lookup(writeOnlyTwins, strings.SplitN(path, ".", 2)[0], strings.SplitN(path, ".", 2)[1]+"."+name); ok {
			if nested.Kind != "String" {
				return nil, fmt.Errorf("%s: a write-only twin needs a string, not %s", name, nested.Kind)
			}
			used["twin:"+key] = true
			nested.WriteOnlyTwin = true
		}
		if d, key, ok := lookup(nestedDescriptions, strings.SplitN(path, ".", 2)[0], strings.SplitN(path, ".", 2)[1]+"."+name); ok {
			used["nested:"+key] = true
			nested.Description = d
		} else {
			return nil, fmt.Errorf("%s: no description; add %q to `nestedDescriptions` in overrides.go", name, path+"."+name)
		}
		out = append(out, nested)
	}
	return out, nil
}

// numericConsts returns the values of an anyOf made only of whole-number
// constants.
func numericConsts(alternatives []*catalog.Schema) ([]int64, bool) {
	var out []int64
	for _, alt := range alternatives {
		if len(alt.Const) == 0 {
			return nil, false
		}
		n, err := strconv.ParseInt(string(alt.Const), 10, 64)
		if err != nil {
			return nil, false
		}
		out = append(out, n)
	}
	return out, len(out) > 0
}

func deref(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// lookup finds an override by "type.key", then by "key".
func lookup[T any](table map[string]T, typ, key string) (T, string, bool) {
	if v, ok := table[typ+"."+key]; ok {
		return v, typ + "." + key, true
	}
	v, ok := table[key]
	return v, key, ok
}

var (
	camelBoundary = regexp.MustCompile(`([a-z0-9])([A-Z])`)
	validAttr     = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
)

// snake converts an API key to snake_case: timeoutSeconds → timeout_seconds,
// queryBase64 → query_base64, check_list → check_list.
func snake(key string) string {
	return strings.ToLower(camelBoundary.ReplaceAllString(key, "${1}_${2}"))
}

func attrName(key string, used map[string]bool) string {
	if name, ok := attrNames[key]; ok {
		used["attr:"+key] = true
		return name
	}
	return snake(key)
}

const secretMarker = "Write-only, stored encrypted"

// describe turns a catalog description, written for REST callers, into an
// attribute description, and adds what the schema knows: the accepted
// values and the server's default.
func describe(ct catalog.MonitorType, cf catalog.ConfigField, f field, used map[string]bool) (string, error) {
	text := strings.TrimSpace(cf.Description)
	if d, name, ok := lookup(descriptions, ct.Type, cf.Key); ok {
		used["description:"+name] = true
		text = d
	} else {
		if cf.Secret {
			// Everything from the marker on explains the REST convention for
			// write-only values; the secret helper says it in Terraform terms.
			if i := strings.Index(text, secretMarker); i >= 0 {
				text = strings.TrimSpace(text[:i])
			}
			if text == "" {
				text = "Login password."
			}
		}
		if text == "" {
			d, name, ok := lookup(fallbackDescriptions, ct.Type, cf.Key)
			if !ok {
				return "", fmt.Errorf("the catalog has no description; add one to `fallbackDescriptions` in overrides.go")
			}
			used["fallback:"+name] = true
			text = d
		}
		text = renameKeys(ct, text)
		text = expandOrg(text)
	}
	if !strings.HasSuffix(text, ".") {
		text += "."
	}
	switch {
	case len(f.Enum) > 0:
		text += " One of: `" + strings.Join(f.Enum, "`, `") + "`."
	case len(f.IntEnum) > 0:
		values := make([]string, len(f.IntEnum))
		for i, v := range f.IntEnum {
			values[i] = strconv.FormatInt(v, 10)
		}
		text += " One of: `" + strings.Join(values, "`, `") + "`."
	case len(f.ElemEnum) > 0:
		text += " Values: `" + strings.Join(f.ElemEnum, "`, `") + "`."
	}
	conditional := conditionalDefaults[ct.Type+"."+cf.Key]
	if conditional {
		used["conditional:"+ct.Type+"."+cf.Key] = true
	}
	if def := cf.DefaultValue(); len(def) > 0 && !cf.Secret && !conditional {
		text += " Server default: `" + strings.Trim(string(def), `"`) + "`."
	}
	return text, nil
}

// orgWord is the catalog's short form of "organization".
var orgWord = regexp.MustCompile(`\borg\b`)

// expandOrg writes the catalog's "org" out as "organization", except where
// "org" is part of a domain name, an address or a path: zen.spamhaus.org,
// https://example.org/status, org/repo.
func expandOrg(text string) string {
	var b strings.Builder
	last := 0
	for _, m := range orgWord.FindAllStringIndex(text, -1) {
		if partOfName(text, m[0], m[1]) {
			continue
		}
		b.WriteString(text[last:m[0]])
		b.WriteString("organization")
		last = m[1]
	}
	b.WriteString(text[last:])
	return b.String()
}

// partOfName reports whether text[start:end] is glued to a name: after a
// dot, slash, at sign or colon, or before a dot or slash that another
// character follows (a dot that ends a sentence does not count).
func partOfName(text string, start, end int) bool {
	if start > 0 && strings.ContainsRune("./@:", rune(text[start-1])) {
		return true
	}
	if end+1 < len(text) && strings.ContainsRune("./", rune(text[end])) {
		next := text[end+1]
		return next != ' ' && next != '\n'
	}
	return false
}

// renameKeys replaces the type's API keys mentioned in a description with
// their attribute names. Only keys that cannot be mistaken for a plain word
// (camelCase or with an underscore) are replaced.
func renameKeys(ct catalog.MonitorType, text string) string {
	keys := make([]string, 0, len(ct.ConfigFields))
	for _, f := range ct.ConfigFields {
		if strings.ContainsFunc(f.Key, unicode.IsUpper) || strings.Contains(f.Key, "_") {
			keys = append(keys, f.Key)
		}
	}
	// Longest first, so failIfBodyNotMatchesRegexp is not half-replaced.
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	for _, key := range keys {
		name := snake(key)
		if n, ok := attrNames[key]; ok {
			name = n
		}
		re := regexp.MustCompile(`(^|[^A-Za-z0-9_.])(?:config\.)?` + regexp.QuoteMeta(key) + `($|[^A-Za-z0-9_])`)
		// Twice: adjacent matches share a delimiter.
		for range 2 {
			text = re.ReplaceAllString(text, "${1}`"+name+"`${2}")
		}
	}
	return text
}

func checkOverridesUsed(used map[string]bool) error {
	var stale []string
	for k := range unions {
		if !used["union:"+k] {
			stale = append(stale, "unions["+k+"]")
		}
	}
	for k := range sensitive {
		if !used["sensitive:"+k] {
			stale = append(stale, "sensitive["+k+"]")
		}
	}
	for k := range writeOnlyTwins {
		if !used["twin:"+k] {
			stale = append(stale, "writeOnlyTwins["+k+"]")
		}
	}
	for k := range secretKeys {
		if !used["secret:"+k] {
			stale = append(stale, "secretKeys["+k+"]")
		}
	}
	for typ, fields := range pending {
		for _, cf := range fields {
			if !used["pending:"+typ+"."+cf.Key] {
				stale = append(stale, "pending["+typ+"]."+cf.Key+" (no such monitor type)")
			}
		}
	}
	for k := range excluded {
		if !used["excluded:"+k] {
			stale = append(stale, "excluded["+k+"]")
		}
	}
	for k := range attrNames {
		if !used["attr:"+k] {
			stale = append(stale, "attrNames["+k+"]")
		}
	}
	for k := range descriptions {
		if !used["description:"+k] {
			stale = append(stale, "descriptions["+k+"]")
		}
	}
	for k := range minItems {
		if !used["minItems:"+k] {
			stale = append(stale, "minItems["+k+"]")
		}
	}
	for k := range conditionalDefaults {
		if !used["conditional:"+k] {
			stale = append(stale, "conditionalDefaults["+k+"]")
		}
	}
	for k := range fallbackDescriptions {
		if !used["fallback:"+k] {
			stale = append(stale, "fallbackDescriptions["+k+"] (the catalog has a description now)")
		}
	}
	for k := range nestedDescriptions {
		if !used["nested:"+k] {
			stale = append(stale, "nestedDescriptions["+k+"]")
		}
	}
	if len(stale) == 0 {
		return nil
	}
	sort.Strings(stale)
	return fmt.Errorf("override entries that match nothing in the catalog (remove them): %s", strings.Join(stale, ", "))
}

func checkFamilies(cat *catalog.Catalog) error {
	in := map[string]string{}
	for _, fam := range families {
		for _, t := range fam.Types {
			if _, ok := cat.Lookup(t); !ok {
				return fmt.Errorf("family %s lists %q, which is not in the catalog", fam.ID, t)
			}
			if other, dup := in[t]; dup {
				return fmt.Errorf("monitor type %q is in the families %s and %s", t, other, fam.ID)
			}
			in[t] = fam.ID
		}
	}
	for _, id := range cat.TypeIDs() {
		if _, ok := in[id]; !ok {
			return fmt.Errorf("monitor type %q is in no family; add it to `families` in overrides.go", id)
		}
	}
	return nil
}

func render(types []monitorType, without []string) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("// Code generated by internal/monitortype/gen from internal/catalog/monitor_types.json; DO NOT EDIT.\n\n")
	b.WriteString("package monitortype\n\n")

	b.WriteString("// Types are the monitor types that have settings, sorted by name.\nvar Types = []Type{\n")
	for _, t := range types {
		fmt.Fprintf(&b, "{\nName: %q,\nLabel: %q,\nFields: []Field{\n", t.Name, t.Label)
		for _, f := range t.Fields {
			writeField(&b, f)
		}
		b.WriteString("},\n},\n")
	}
	b.WriteString("}\n\n")

	b.WriteString("// WithoutSettings are the monitor types that have no settings of their own.\n")
	fmt.Fprintf(&b, "var WithoutSettings = %#v\n\n", without)

	b.WriteString("// Families group the monitor types for the documentation guides.\nvar Families = []Family{\n")
	for _, fam := range families {
		fmt.Fprintf(&b, "{ID: %q, Title: %q, Intro: %q, Types: %#v},\n", fam.ID, fam.Title, fam.Intro, fam.Types)
	}
	b.WriteString("}\n")

	return format.Source(b.Bytes())
}

func writeField(b *bytes.Buffer, f field) {
	fmt.Fprintf(b, "{Attr: %q, Key: %q, Kind: Kind%s", f.Attr, f.Key, f.Kind)
	if !validAttr.MatchString(f.Attr) {
		panic(fmt.Sprintf("invalid attribute name %q for key %q", f.Attr, f.Key))
	}
	if f.Required {
		b.WriteString(", Required: true")
	}
	if f.Secret {
		b.WriteString(", Secret: true")
	}
	if len(f.Enum) > 0 {
		fmt.Fprintf(b, ", Enum: %#v", f.Enum)
	}
	if len(f.IntEnum) > 0 {
		fmt.Fprintf(b, ", IntEnum: %#v", f.IntEnum)
	}
	if f.Min != nil {
		fmt.Fprintf(b, ", Min: num(%v)", *f.Min)
	}
	if f.Max != nil {
		fmt.Fprintf(b, ", Max: num(%v)", *f.Max)
	}
	if f.MinLen > 0 {
		fmt.Fprintf(b, ", MinLen: %d", f.MinLen)
	}
	if f.MaxLen > 0 {
		fmt.Fprintf(b, ", MaxLen: %d", f.MaxLen)
	}
	if f.MinItems > 0 {
		fmt.Fprintf(b, ", MinItems: %d", f.MinItems)
	}
	if f.MaxItems > 0 {
		fmt.Fprintf(b, ", MaxItems: %d", f.MaxItems)
	}
	if len(f.ElemEnum) > 0 {
		fmt.Fprintf(b, ", ElemEnum: %#v", f.ElemEnum)
	}
	if f.ElemMin != nil {
		fmt.Fprintf(b, ", ElemMin: num(%v)", *f.ElemMin)
	}
	if f.ElemMax != nil {
		fmt.Fprintf(b, ", ElemMax: num(%v)", *f.ElemMax)
	}
	if f.Description != "" {
		fmt.Fprintf(b, ", Description: %q", f.Description)
	}
	if f.Default != "" {
		fmt.Fprintf(b, ", Default: %q", f.Default)
	}
	if f.Sensitive {
		b.WriteString(", Sensitive: true")
	}
	if f.Pending {
		b.WriteString(", Pending: true")
	}
	if f.SecretOverride {
		b.WriteString(", SecretOverride: true")
	}
	if f.WriteOnlyTwin {
		b.WriteString(", WriteOnlyTwin: true")
	}
	if len(f.Fields) > 0 {
		b.WriteString(", Fields: []Field{\n")
		for _, nested := range f.Fields {
			writeField(b, nested)
		}
		b.WriteString("}")
	}
	b.WriteString("},\n")
}

func packageDir() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "internal/monitortype"
	}
	return filepath.Dir(filepath.Dir(file))
}
