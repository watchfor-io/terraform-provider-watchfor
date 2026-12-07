package catalog

import (
	"encoding/json"
	"fmt"
)

// Schema is the subset of JSON Schema the catalog uses for config fields.
type Schema struct {
	// Type is string, boolean, integer, number, array or object. It is
	// empty when the schema is only an AnyOf.
	Type string `json:"type"`
	// Enum lists the accepted values of a string.
	Enum []string `json:"enum"`
	// Const is the single accepted value, used inside AnyOf.
	Const json.RawMessage `json:"const"`
	// AnyOf lists alternatives.
	AnyOf []*Schema `json:"anyOf"`

	Minimum   *float64 `json:"minimum"`
	Maximum   *float64 `json:"maximum"`
	MinLength *int     `json:"minLength"`
	MaxLength *int     `json:"maxLength"`
	Pattern   string   `json:"pattern"`

	Items    *Schema `json:"items"`
	MinItems *int    `json:"minItems"`
	MaxItems *int    `json:"maxItems"`

	Properties map[string]*Schema `json:"properties"`
	Required   []string           `json:"required"`
	// AdditionalProperties is the schema of a map's values. It is nil when
	// the keyword is absent or a boolean.
	AdditionalProperties *Schema `json:"-"`

	Default json.RawMessage `json:"default"`
}

// UnmarshalJSON implements json.Unmarshaler. additionalProperties may be a
// boolean or a schema; only the schema form is kept.
func (s *Schema) UnmarshalJSON(data []byte) error {
	type plain Schema
	aux := struct {
		*plain
		AdditionalProperties json.RawMessage `json:"additionalProperties"`
	}{plain: (*plain)(s)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	if len(aux.AdditionalProperties) > 0 && aux.AdditionalProperties[0] == '{' {
		var values Schema
		if err := json.Unmarshal(aux.AdditionalProperties, &values); err != nil {
			return fmt.Errorf("additionalProperties: %w", err)
		}
		s.AdditionalProperties = &values
	}
	return nil
}

// ParseSchema decodes the field's JSON Schema. It returns nil without an
// error when the catalog has none for the field.
func (f ConfigField) ParseSchema() (*Schema, error) {
	if len(f.Schema) == 0 {
		return nil, nil
	}
	var s Schema
	if err := json.Unmarshal(f.Schema, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

// DefaultValue returns the server's default for the field as raw JSON: the
// field's own `default`, else the schema's. Empty when there is none.
func (f ConfigField) DefaultValue() json.RawMessage {
	if len(f.Default) > 0 {
		return f.Default
	}
	if s, err := f.ParseSchema(); err == nil && s != nil {
		return s.Default
	}
	return nil
}
