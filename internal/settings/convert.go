package settings

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/secret"
)

// DecodeConfig decodes an API object of settings. Numbers stay json.Number
// so that whole numbers and fractions are told apart exactly.
func DecodeConfig(raw json.RawMessage) (map[string]any, error) {
	if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return map[string]any{}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out map[string]any
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("decoding the config object: %w", err)
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

// Expand returns the API config keys for a new monitor: every attribute that
// is set in plan, and every secret that is set in plan or, for the
// write-only form, in config.
func (t Type) Expand(plan, config types.Object) map[string]any {
	return t.ExpandChanges(types.ObjectNull(t.AttrTypes()), plan, config, false)
}

// ExpandChanges returns the API config keys an update must send to get from
// prior to plan: a changed or newly set attribute maps to its value, an
// attribute that was set and no longer is maps to nil (JSON null removes the
// key, which puts the server default back). Unchanged attributes are left
// out, so nothing is touched that the configuration does not manage.
//
// Secrets are sent when they changed and, because the API demands the
// credential again whenever what it is used with changes, also whenever this
// update changes any other setting, any other secret, or targetChanged is
// true.
func (t Type) ExpandChanges(prior, plan, config types.Object, targetChanged bool) map[string]any {
	priorAttrs, planAttrs, configAttrs := attrsOf(prior), attrsOf(plan), attrsOf(config)
	out := map[string]any{}

	for _, f := range t.Fields {
		if f.Secret {
			continue
		}
		was, is := priorAttrs[f.Attr], planAttrs[f.Attr]
		switch {
		case isSet(is):
			if !isSet(was) || !was.Equal(is) {
				out[f.Key] = expandValue(f, is, configAttrs[f.Attr])
			}
		case isSet(was):
			out[f.Key] = nil
		}
	}

	type credential struct {
		key string
		in  secret.Input
	}
	var credentials []credential
	for _, f := range t.Fields {
		if !f.Secret {
			continue
		}
		credentials = append(credentials, credential{key: f.Key, in: secret.Input{
			PriorPlain:   stringAttr(priorAttrs[f.Attr]),
			PriorVersion: int64Attr(priorAttrs[secret.VersionName(f.Attr)]),
			PlanPlain:    stringAttr(planAttrs[f.Attr]),
			PlanVersion:  int64Attr(planAttrs[secret.VersionName(f.Attr)]),
			ConfigWO:     stringAttr(configAttrs[secret.WriteOnlyName(f.Attr)]),
		}})
	}
	resend := targetChanged || len(out) > 0
	if !resend {
		// A changed credential changes what the others are used with: a
		// webhook's URL (a credential) and its signing secret, an ntfy
		// topic and its token. The API wants them all in that request.
		for _, c := range credentials {
			if action, _ := secret.Decide(c.in, false); action != secret.Keep {
				resend = true
				break
			}
		}
	}
	for _, c := range credentials {
		switch action, value := secret.Decide(c.in, resend); action {
		case secret.Set:
			out[c.key] = value
		case secret.Remove:
			out[c.key] = nil
		case secret.Keep:
		}
	}
	return out
}

// Flatten builds the settings object for state from the API's config.
//
// With importing false it follows subset semantics: an attribute that is
// null in prior stays null whatever the server has, an attribute that is set
// takes the server's value. A null prior object stays null.
//
// With importing true (the resource is being imported, there is no prior
// configuration) every key the server returns becomes an attribute, except
// those at the server's default (Field.Default), and the object is null when
// nothing is left.
//
// Secrets are never read: their stored attribute and version keep the prior
// value and the write-only attribute is always null. A value the API masks
// (a request body, a credential header) keeps the prior value; on import,
// where there is none, the mask itself is stored, which the API accepts back
// as "keep the stored value".
func (t Type) Flatten(prior types.Object, server map[string]any, importing bool) types.Object {
	attrTypes := t.AttrTypes()
	if !importing && (prior.IsNull() || prior.IsUnknown()) {
		return types.ObjectNull(attrTypes)
	}
	values := flattenFields(t.Fields, attrsOf(prior), server, importing)
	if importing && allNull(values) {
		return types.ObjectNull(attrTypes)
	}
	return types.ObjectValueMust(attrTypes, values)
}

// Mismatches compares the settings the configuration asked for (plan) with
// what the API stored (the result of Flatten with plan as prior) and returns
// one line per attribute that differs. A non-empty result means the API
// normalized or dropped a value, which would otherwise show as a change on
// every later plan.
func (t Type) Mismatches(plan, stored types.Object) []string {
	planAttrs, storedAttrs := attrsOf(plan), attrsOf(stored)
	var out []string
	for _, f := range t.Fields {
		if f.Secret {
			continue
		}
		want := planAttrs[f.Attr]
		if !isSet(want) {
			continue
		}
		got := storedAttrs[f.Attr]
		if got == nil || !want.Equal(got) {
			if f.hidden() {
				out = append(out, fmt.Sprintf("%s.%s: the API stored another value than configured (sensitive value not shown)", t.Name, f.Attr))
				continue
			}
			shown := "nothing"
			if isSet(got) {
				shown = got.String()
			}
			out = append(out, fmt.Sprintf("%s.%s: configured %s, the API stored %s", t.Name, f.Attr, want.String(), shown))
		}
	}
	return out
}

func attrsOf(obj types.Object) map[string]attr.Value {
	if obj.IsNull() || obj.IsUnknown() {
		return nil
	}
	return obj.Attributes()
}

func isSet(v attr.Value) bool {
	return v != nil && !v.IsNull() && !v.IsUnknown()
}

func stringAttr(v attr.Value) types.String {
	if s, ok := v.(types.String); ok {
		return s
	}
	return types.StringNull()
}

func int64Attr(v attr.Value) types.Int64 {
	if n, ok := v.(types.Int64); ok {
		return n
	}
	return types.Int64Null()
}

func allNull(values map[string]attr.Value) bool {
	for _, v := range values {
		if !v.IsNull() {
			return false
		}
	}
	return true
}

// ── Terraform → API ─────────────────────────────────────────────────────────

// expandFields returns the API object of attrs (an object of the plan).
// config is the same object in the configuration, the one place where
// write-only values exist; it may be nil.
func expandFields(fields []Field, attrs, config map[string]attr.Value) map[string]any {
	out := map[string]any{}
	for _, f := range fields {
		v := attrs[f.Attr]
		if f.WriteOnlyTwin && !isSet(v) {
			if wo := config[secret.WriteOnlyName(f.Attr)]; isSet(wo) {
				out[f.Key] = stringAttr(wo).ValueString()
			}
			continue
		}
		if isSet(v) {
			out[f.Key] = expandValue(f, v, config[f.Attr])
		}
	}
	return out
}

// expandValue returns the API value of v, a value of the plan; config is
// the same value in the configuration (see expandFields), or nil.
func expandValue(f Field, v, config attr.Value) any {
	switch f.Kind {
	case KindString:
		return stringAttr(v).ValueString()
	case KindBool:
		b, _ := v.(types.Bool)
		return b.ValueBool()
	case KindInt:
		return int64Attr(v).ValueInt64()
	case KindFloat:
		n, _ := v.(types.Float64)
		return n.ValueFloat64()
	case KindStringSet:
		out := []string{}
		for _, e := range elements(v) {
			if isSet(e) {
				out = append(out, stringAttr(e).ValueString())
			}
		}
		sort.Strings(out)
		return out
	case KindIntSet:
		out := []int64{}
		for _, e := range elements(v) {
			if isSet(e) {
				out = append(out, int64Attr(e).ValueInt64())
			}
		}
		slices.Sort(out)
		return out
	case KindFloatMap:
		out := map[string]float64{}
		for k, e := range mapElements(v) {
			if n, ok := e.(types.Float64); ok && isSet(e) {
				out[k] = n.ValueFloat64()
			}
		}
		return out
	case KindObject:
		return expandFields(f.Fields, objectAttrs(v), objectAttrs(config))
	case KindObjectList:
		// The plan's list is the configuration's with write-only values
		// removed: the rows line up.
		configRows := elements(config)
		out := []any{}
		for i, e := range elements(v) {
			var row attr.Value
			if len(configRows) == len(elements(v)) {
				row = configRows[i]
			}
			out = append(out, expandFields(f.Fields, objectAttrs(e), objectAttrs(row)))
		}
		return out
	case KindObjectMap:
		configRows := mapElements(config)
		out := map[string]any{}
		for k, e := range mapElements(v) {
			out[k] = expandFields(f.Fields, objectAttrs(e), objectAttrs(configRows[k]))
		}
		return out
	default:
		panic(fmt.Sprintf("settings: field %q has unknown kind %d", f.Attr, f.Kind))
	}
}

// elements returns the elements of a list or set value.
func elements(v attr.Value) []attr.Value {
	switch c := v.(type) {
	case types.List:
		return c.Elements()
	case types.Set:
		return c.Elements()
	default:
		return nil
	}
}

func mapElements(v attr.Value) map[string]attr.Value {
	if m, ok := v.(types.Map); ok {
		return m.Elements()
	}
	return nil
}

func objectAttrs(v attr.Value) map[string]attr.Value {
	if obj, ok := v.(types.Object); ok {
		return attrsOf(obj)
	}
	return nil
}

// ── API → Terraform ─────────────────────────────────────────────────────────

// flattenFields decodes server (an API object) into attribute values.
// Decoding is tolerant: a value of an unexpected JSON type becomes null
// instead of an error, so a change in the API never breaks a refresh.
func flattenFields(fields []Field, prior map[string]attr.Value, server map[string]any, importing bool) map[string]attr.Value {
	out := make(map[string]attr.Value, len(fields))
	for _, f := range fields {
		if f.Secret {
			out[f.Attr] = types.StringNull()
			out[secret.WriteOnlyName(f.Attr)] = types.StringNull()
			out[secret.VersionName(f.Attr)] = types.Int64Null()
			if !importing {
				if v := prior[f.Attr]; isSet(v) {
					out[f.Attr] = v
				}
				if v := prior[secret.VersionName(f.Attr)]; isSet(v) {
					out[secret.VersionName(f.Attr)] = v
				}
			}
			continue
		}
		if f.WriteOnlyTwin {
			// The write-only form is never read; its version is the
			// configuration's. The plain value follows the rules below: it
			// stays null when the configuration uses the write-only form.
			out[secret.WriteOnlyName(f.Attr)] = types.StringNull()
			out[secret.VersionName(f.Attr)] = types.Int64Null()
			if v := prior[secret.VersionName(f.Attr)]; !importing && isSet(v) {
				out[secret.VersionName(f.Attr)] = v
			}
		}
		was := prior[f.Attr]
		value, present := server[f.Key]
		if (!importing && !isSet(was)) || !present || value == nil {
			out[f.Attr] = nullOf(f)
			continue
		}
		// A value at the server's default is not imported (see Field.Default).
		if importing && f.Default != "" && equalsDefault(value, f.Default) {
			out[f.Attr] = nullOf(f)
			continue
		}
		// An empty list or object on the server is "none": not imported, so
		// that a configuration without the attribute has no difference.
		if importing && !f.Required && isEmptyCollection(value) {
			out[f.Attr] = nullOf(f)
			continue
		}
		// An empty string on the server is "not set". Importing it as ""
		// would write a value into the generated configuration that the
		// attribute's own validation refuses.
		if s, isString := value.(string); isString && s == "" && importing && f.Kind == KindString && !f.Required {
			out[f.Attr] = nullOf(f)
			continue
		}
		out[f.Attr] = flattenValue(f, was, value, importing)
	}
	return out
}

func isEmptyCollection(value any) bool {
	switch v := value.(type) {
	case []any:
		return len(v) == 0
	case map[string]any:
		return len(v) == 0
	}
	return false
}

// equalsDefault reports whether an API value is the field's default (raw
// JSON). Both sides go through encoding/json, so 30 and 30.0 are one value.
func equalsDefault(value any, rawDefault string) bool {
	encoded, err := json.Marshal(value)
	if err != nil {
		return false
	}
	var have, want any
	if json.Unmarshal(encoded, &have) != nil || json.Unmarshal([]byte(rawDefault), &want) != nil {
		return false
	}
	return reflect.DeepEqual(have, want)
}

func flattenValue(f Field, prior attr.Value, value any, importing bool) attr.Value {
	switch f.Kind {
	case KindString:
		s, ok := scalarString(value)
		if !ok {
			return types.StringNull()
		}
		if secret.IsMask(s) && isSet(prior) {
			return prior
		}
		return types.StringValue(s)
	case KindBool:
		if b, ok := value.(bool); ok {
			return types.BoolValue(b)
		}
		return types.BoolNull()
	case KindInt:
		if n, ok := wholeNumber(value); ok {
			return types.Int64Value(n)
		}
		return types.Int64Null()
	case KindFloat:
		if n, ok := number(value); ok {
			return types.Float64Value(n)
		}
		return types.Float64Null()
	case KindStringSet:
		items, ok := value.([]any)
		if !ok {
			return types.SetNull(types.StringType)
		}
		elems := make([]attr.Value, 0, len(items))
		for _, item := range items {
			if s, ok := scalarString(item); ok {
				elems = append(elems, types.StringValue(s))
			}
		}
		return setOf(types.StringType, elems)
	case KindIntSet:
		items, ok := value.([]any)
		if !ok {
			return types.SetNull(types.Int64Type)
		}
		elems := make([]attr.Value, 0, len(items))
		for _, item := range items {
			if n, ok := wholeNumber(item); ok {
				elems = append(elems, types.Int64Value(n))
			}
		}
		return setOf(types.Int64Type, elems)
	case KindFloatMap:
		items, ok := value.(map[string]any)
		if !ok {
			return types.MapNull(types.Float64Type)
		}
		elems := make(map[string]attr.Value, len(items))
		for k, item := range items {
			if n, ok := number(item); ok {
				elems[k] = types.Float64Value(n)
			}
		}
		return types.MapValueMust(types.Float64Type, elems)
	case KindObject:
		object, ok := value.(map[string]any)
		if !ok {
			return types.ObjectNull(attrTypes(f.Fields))
		}
		return flattenObject(f, prior, object, importing)
	case KindObjectList:
		items, ok := value.([]any)
		if !ok {
			return types.ListNull(objectType(f))
		}
		var priorElems []attr.Value
		if list, ok := prior.(types.List); ok && isSet(prior) {
			priorElems = list.Elements()
		}
		elems := make([]attr.Value, 0, len(items))
		for i, item := range items {
			object, _ := item.(map[string]any)
			// Rows line up with the configuration's rows only while the two
			// lists have the same length; otherwise the list changed outside
			// Terraform and every row is shown as the server has it.
			if len(priorElems) == len(items) {
				elems = append(elems, flattenObject(f, priorElems[i], object, importing))
			} else {
				elems = append(elems, flattenObject(f, nil, object, true))
			}
		}
		return types.ListValueMust(objectType(f), elems)
	case KindObjectMap:
		items, ok := value.(map[string]any)
		if !ok {
			return types.MapNull(objectType(f))
		}
		var priorElems map[string]attr.Value
		if m, ok := prior.(types.Map); ok && isSet(prior) {
			priorElems = m.Elements()
		}
		elems := make(map[string]attr.Value, len(items))
		for k, item := range items {
			object, _ := item.(map[string]any)
			if was, ok := priorElems[k]; ok {
				elems[k] = flattenObject(f, was, object, importing)
			} else {
				elems[k] = flattenObject(f, nil, object, true)
			}
		}
		return types.MapValueMust(objectType(f), elems)
	default:
		panic(fmt.Sprintf("settings: field %q has unknown kind %d", f.Attr, f.Kind))
	}
}

func flattenObject(f Field, prior attr.Value, server map[string]any, importing bool) attr.Value {
	var priorAttrs map[string]attr.Value
	if obj, ok := prior.(types.Object); ok {
		priorAttrs = attrsOf(obj)
	}
	return types.ObjectValueMust(attrTypes(f.Fields), flattenFields(f.Fields, priorAttrs, server, importing || priorAttrs == nil))
}

func nullOf(f Field) attr.Value {
	switch f.Kind {
	case KindString:
		return types.StringNull()
	case KindBool:
		return types.BoolNull()
	case KindInt:
		return types.Int64Null()
	case KindFloat:
		return types.Float64Null()
	case KindStringSet:
		return types.SetNull(types.StringType)
	case KindIntSet:
		return types.SetNull(types.Int64Type)
	case KindFloatMap:
		return types.MapNull(types.Float64Type)
	case KindObject:
		return types.ObjectNull(attrTypes(f.Fields))
	case KindObjectList:
		return types.ListNull(objectType(f))
	case KindObjectMap:
		return types.MapNull(objectType(f))
	default:
		panic(fmt.Sprintf("settings: field %q has unknown kind %d", f.Attr, f.Kind))
	}
}

func setOf(elemType attr.Type, elems []attr.Value) attr.Value {
	// The API does not promise unique elements; a set value must have them.
	unique := elems[:0:0]
	for _, e := range elems {
		if !slices.ContainsFunc(unique, func(u attr.Value) bool { return u.Equal(e) }) {
			unique = append(unique, e)
		}
	}
	return types.SetValueMust(elemType, unique)
}

// scalarString reads a JSON string, or a number or boolean where the API
// stores one in a field the provider types as a string.
func scalarString(v any) (string, bool) {
	switch s := v.(type) {
	case string:
		return s, true
	case json.Number:
		return s.String(), true
	case bool:
		if s {
			return "true", true
		}
		return "false", true
	default:
		return "", false
	}
}

func number(v any) (float64, bool) {
	switch n := v.(type) {
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case float64:
		return n, true
	default:
		return 0, false
	}
}

func wholeNumber(v any) (int64, bool) {
	switch n := v.(type) {
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return i, true
		}
		if f, err := n.Float64(); err == nil && f == float64(int64(f)) {
			return int64(f), true
		}
		return 0, false
	case float64:
		if n == float64(int64(n)) {
			return int64(n), true
		}
		return 0, false
	default:
		return 0, false
	}
}
