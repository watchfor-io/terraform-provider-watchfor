// Package catalog is the provider's built-in copy of the WatchFor monitor
// type catalog (GET /meta/monitor-types): every monitor type with its config
// fields, alert metrics and default alert rules.
//
// The copy is a snapshot taken by `go generate` (see gen/) and embedded in
// the binary. Everything type-specific in the provider is derived from it:
// the typed settings of the monitor resources (internal/monitortype),
// alert-metric handling and the generated documentation.
package catalog

//go:generate go run ./gen snapshot

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"sync"
)

// SourceURL is the public, unauthenticated endpoint the snapshot is taken
// from.
const SourceURL = "https://watchfor.io/api/v1/meta/monitor-types"

// SnapshotFile is the embedded snapshot, relative to this package.
const SnapshotFile = "monitor_types.json"

//go:embed monitor_types.json
var snapshot []byte

// Catalog is the monitor type catalog.
type Catalog struct {
	// Types are the monitor types, sorted by Type.
	Types []MonitorType `json:"data"`
	// Operators are the comparison operators number metrics accept.
	Operators []string `json:"operators"`
}

// MonitorType describes one monitor type.
type MonitorType struct {
	Type              string             `json:"type"`
	Label             string             `json:"label"`
	Description       string             `json:"description"`
	TargetFormat      string             `json:"target_format"`
	TargetExample     string             `json:"target_example"`
	ConfigFields      []ConfigField      `json:"config_fields"`
	AlertMetrics      []AlertMetric      `json:"alert_metrics"`
	DefaultAlertRules []DefaultAlertRule `json:"default_alert_rules"`
}

// ConfigField is a key a monitor type accepts in `config`.
type ConfigField struct {
	Key string `json:"key"`
	// Type is the coarse label: string, number, boolean, enum, array or
	// object. The exact type is in Schema.
	Type string   `json:"type"`
	Enum []string `json:"enum,omitempty"`
	// Schema is the JSON Schema of the value, derived by the API from its
	// own validation (GET /meta/monitor-types?include=schema). It is stored
	// in canonical form (keys sorted). Use ParseSchema to read it.
	Schema json.RawMessage `json:"schema,omitempty"`
	// Default is the server's default as raw JSON; empty when there is none.
	// Two fields carry it in the schema only; see DefaultValue.
	Default json.RawMessage `json:"default,omitempty"`
	// Secret marks a write-only credential: the API stores it encrypted and
	// returns "[redacted]".
	Secret bool `json:"secret,omitempty"`
	// ReadOnly marks a key the server sets and ignores on write.
	ReadOnly    bool   `json:"read_only,omitempty"`
	Description string `json:"description,omitempty"`
}

// AlertMetric is a metric an alert rule of a monitor type can watch.
type AlertMetric struct {
	// Metric is the exact string an alert rule uses.
	Metric              string `json:"metric"`
	Label               string `json:"label"`
	ValueType           string `json:"value_type"`
	RecommendedOperator string `json:"recommended_operator"`
	ExampleValue        string `json:"example_value"`
	DefaultSeverity     string `json:"default_severity"`
	// RegionScoped metrics (latency, packet loss, jitter) accept `regions`.
	RegionScoped bool `json:"region_scoped,omitempty"`
	// AliasOf is the canonical metric a legacy short name stands for.
	AliasOf string `json:"alias_of,omitempty"`
}

// DefaultAlertRule is a rule the API creates together with a monitor of the
// type. These are system rules: they can be changed and disabled, not
// deleted.
type DefaultAlertRule struct {
	Name     string `json:"name"`
	Metric   string `json:"metric"`
	Operator string `json:"operator"`
	Value    string `json:"value"`
	Severity string `json:"severity"`
	// RequiresConfig, when set, is the condition under which the API
	// creates the rule: a config key with a value. A monitor whose config
	// does not have that value has no such rule.
	RequiresConfig *RuleCondition `json:"requires_config,omitempty"`
}

// RuleCondition is a config key and the value it must have.
type RuleCondition struct {
	Key string `json:"key"`
	// Equals is the value as raw JSON (true, "health", …).
	Equals json.RawMessage `json:"equals"`
}

// AppliesTo reports whether the API creates the rule for a monitor with
// this config (decoded JSON). A key the config does not have does not have
// the value.
func (r DefaultAlertRule) AppliesTo(config map[string]any) bool {
	if r.RequiresConfig == nil {
		return true
	}
	have, ok := config[r.RequiresConfig.Key]
	if !ok {
		return false
	}
	var want any
	if err := json.Unmarshal(r.RequiresConfig.Equals, &want); err != nil {
		return false
	}
	return reflect.DeepEqual(have, want)
}

// AlertingKeys are the config keys every monitor type accepts. The provider
// exposes them as top-level attributes of the monitor resources, not inside the
// per-type settings object.
var AlertingKeys = []string{
	"notificationGroupIds",
	"confirmationThreshold",
	"durationWindow",
	"repeatIntervalSeconds",
}

var load = sync.OnceValues(func() (*Catalog, error) {
	return Parse(snapshot)
})

// Get returns the embedded catalog. It panics when the embedded snapshot is
// not valid, which a unit test rules out.
func Get() *Catalog {
	c, err := load()
	if err != nil {
		panic(fmt.Sprintf("catalog: embedded snapshot: %v", err))
	}
	return c
}

// Parse decodes a catalog document and puts it in canonical order: types
// sorted by id. The order of fields, metrics and rules inside a type is the
// server's and is kept.
func Parse(data []byte) (*Catalog, error) {
	var c Catalog
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, err
	}
	if len(c.Types) == 0 {
		return nil, fmt.Errorf("the catalog lists no monitor types")
	}
	sort.SliceStable(c.Types, func(i, j int) bool { return c.Types[i].Type < c.Types[j].Type })
	for i := range c.Types {
		for j := range c.Types[i].ConfigFields {
			f := &c.Types[i].ConfigFields[j]
			canonical, err := canonicalJSON(f.Schema)
			if err != nil {
				return nil, fmt.Errorf("%s.%s: schema: %w", c.Types[i].Type, f.Key, err)
			}
			f.Schema = canonical
		}
	}
	for i, t := range c.Types {
		if t.Type == "" {
			return nil, fmt.Errorf("monitor type %d has no id", i)
		}
		if i > 0 && c.Types[i-1].Type == t.Type {
			return nil, fmt.Errorf("monitor type %q is listed twice", t.Type)
		}
	}
	return &c, nil
}

// Marshal encodes the catalog the way the snapshot file stores it.
func (c *Catalog) Marshal() ([]byte, error) {
	out, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// TypeIDs returns every monitor type id, sorted.
func (c *Catalog) TypeIDs() []string {
	ids := make([]string, len(c.Types))
	for i, t := range c.Types {
		ids[i] = t.Type
	}
	return ids
}

// Lookup returns the monitor type with the given id.
func (c *Catalog) Lookup(id string) (MonitorType, bool) {
	i := sort.Search(len(c.Types), func(i int) bool { return c.Types[i].Type >= id })
	if i < len(c.Types) && c.Types[i].Type == id {
		return c.Types[i], true
	}
	return MonitorType{}, false
}

// Field returns the config field with the given key.
func (t MonitorType) Field(key string) (ConfigField, bool) {
	for _, f := range t.ConfigFields {
		if f.Key == key {
			return f, true
		}
	}
	return ConfigField{}, false
}

// ConfigKeys returns the type's own config keys that can be written:
// without the alerting keys every type has and without read-only keys, in
// catalog order.
func (t MonitorType) ConfigKeys() []string {
	var keys []string
	for _, f := range t.ConfigFields {
		if !f.ReadOnly && !slices.Contains(AlertingKeys, f.Key) {
			keys = append(keys, f.Key)
		}
	}
	return keys
}

// SecretKeys returns the config keys that are write-only credentials.
func (t MonitorType) SecretKeys() []string {
	var keys []string
	for _, f := range t.ConfigFields {
		if f.Secret {
			keys = append(keys, f.Key)
		}
	}
	return keys
}

var (
	bareMetric      = regexp.MustCompile(`^[a-z0-9_]+\.[a-z0-9_]+$`)
	canonicalMetric = regexp.MustCompile(`^metrics\['([a-z0-9_]+\.[a-z0-9_]+)'\]$`)
)

// NormalizeMetric returns the spelling the API stores for an alert-rule
// metric. A bare dotted probe metric (`heartbeat.missed`) is stored as
// `metrics['heartbeat.missed']`; the legacy short names the catalog lists
// (`success`, `response_time`, `api.status_code`, …) and strings already in
// canonical form are stored as written.
func (c *Catalog) NormalizeMetric(metric string) string {
	if c.isListedMetric(metric) || !bareMetric.MatchString(metric) {
		return metric
	}
	return "metrics['" + metric + "']"
}

// SameMetric reports whether two metric strings name the same metric: equal
// after normalization, or one is the catalog's alias of the other
// (`status_code` and `metrics['http.status_code']`).
func (c *Catalog) SameMetric(a, b string) bool {
	a, b = c.NormalizeMetric(a), c.NormalizeMetric(b)
	if a == b {
		return true
	}
	for _, t := range c.Types {
		for _, m := range t.AlertMetrics {
			if m.AliasOf == "" {
				continue
			}
			if (m.Metric == a && m.AliasOf == b) || (m.Metric == b && m.AliasOf == a) {
				return true
			}
		}
	}
	return false
}

func (c *Catalog) isListedMetric(metric string) bool {
	for _, t := range c.Types {
		for _, m := range t.AlertMetrics {
			if m.Metric == metric {
				return true
			}
		}
	}
	return false
}

// IsCanonicalMetric reports whether metric has the `metrics['ns.name']` form.
func IsCanonicalMetric(metric string) bool {
	return canonicalMetric.MatchString(metric)
}

// canonicalJSON re-encodes a JSON value with sorted object keys and exact
// numbers. Empty input stays empty.
func canonicalJSON(raw json.RawMessage) (json.RawMessage, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

// HasSchemas reports whether the catalog carries a JSON Schema for its
// config fields, i.e. whether it came from ?include=schema.
func (c *Catalog) HasSchemas() bool {
	for _, t := range c.Types {
		for _, f := range t.ConfigFields {
			if len(f.Schema) > 0 {
				return true
			}
		}
	}
	return false
}

// WithSchemasFrom returns a copy of c, a catalog fetched without schemas,
// completed from have: every field takes the schema of the same field in
// have, and read-only fields, which only the schema form of the catalog
// lists, are carried over. missing names the fields of c that have no
// schema in have ("type.key"): fields the API added since have was taken.
//
// It exists for the time the live API does not serve ?include=schema yet.
func (c *Catalog) WithSchemasFrom(have *Catalog) (merged *Catalog, missing []string) {
	merged = &Catalog{Operators: slices.Clone(c.Operators)}
	for _, t := range c.Types {
		out := t
		out.ConfigFields = slices.Clone(t.ConfigFields)
		old, known := have.Lookup(t.Type)
		for i := range out.ConfigFields {
			f := &out.ConfigFields[i]
			if prev, ok := old.Field(f.Key); known && ok && len(prev.Schema) > 0 {
				f.Schema = prev.Schema
			} else {
				missing = append(missing, t.Type+"."+f.Key)
			}
		}
		if known {
			for _, prev := range old.ConfigFields {
				if _, ok := out.Field(prev.Key); !ok && prev.ReadOnly {
					out.ConfigFields = append(out.ConfigFields, prev)
				}
			}
		}
		merged.Types = append(merged.Types, out)
	}
	return merged, missing
}
