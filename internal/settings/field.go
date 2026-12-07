// Package settings is the engine behind every group of typed, optional
// settings that the API stores as one JSON object: the per-type settings of
// a monitor (`http { … }`) and of a notification channel (`slack { … }`).
//
// A Type is a named list of Fields. From it the package builds the
// Terraform schema (a single nested block) and converts between the
// block's object and the API object.
//
// The settings follow subset semantics. An argument the configuration does
// not set stays null in state: the server's value for it is never stored
// and never shows as a change. Read refreshes only the arguments that are
// set, and removing one sends null for its key, which hands the setting
// back to the server. Import, which has no configuration to follow, reads
// everything.
//
// Nothing here knows a particular monitor or channel type: the monitor
// types are generated from the API's catalog (package monitortype), the
// channel types are a table in package provider.
package settings

// Kind is the Terraform type of a settings attribute.
type Kind uint8

// The kinds a settings attribute can have.
const (
	KindString     Kind = iota + 1 // string
	KindBool                       // bool
	KindInt                        // number, whole
	KindFloat                      // number
	KindStringSet                  // set of string
	KindIntSet                     // set of number, whole
	KindFloatMap                   // map of number
	KindObject                     // object with Fields
	KindObjectList                 // list of objects with Fields
	KindObjectMap                  // map of objects with Fields
)

// Field is one argument of a settings block and the key of the API object
// it maps to.
type Field struct {
	// Attr is the Terraform attribute name (snake_case).
	Attr string
	// Key is the key in the API object. The API mixes camelCase and
	// snake_case keys; Attr never does.
	Key  string
	Kind Kind
	// Required makes a nested attribute required in the schema. An argument
	// of the block itself is always optional in the schema (the framework
	// would otherwise demand it even when the block is absent); there the
	// flag is information for the resource, which checks it in
	// ValidateConfig.
	Required bool
	// Secret marks a write-only credential. It is exposed as three
	// attributes (see package secret) and never read back.
	Secret bool
	// Enum and IntEnum list the accepted values.
	Enum    []string
	IntEnum []int64
	// Min and Max bound a number; MinLen and MaxLen (0 = none) a string;
	// MinItems and MaxItems (0 = none) a set or list. ElemEnum, ElemMin and
	// ElemMax constrain the elements of a set or the values of a map.
	Min, Max           *float64
	MinLen, MaxLen     int
	MinItems, MaxItems int
	ElemEnum           []string
	ElemMin, ElemMax   *float64
	Description        string
	// Default is the server's default for the key, as raw JSON; empty when
	// the catalog names none. An import does not take a value that equals
	// it: the generated configuration lists what was changed from the
	// defaults, and a configuration that leaves a default out has no
	// difference after an import.
	Default string
	// Sensitive hides a value that is not a credential the API keeps
	// write-only but that often carries one (a request body, a header or
	// metadata value, a webhook address): it is stored and refreshed like
	// any value, and never shown in a plan or a message.
	Sensitive bool
	// SecretOverride marks a Secret the provider declares although the
	// catalog does not (overrides.go `secretKeys`).
	SecretOverride bool
	// Pending marks a key the API accepts before its catalog lists it
	// (overrides.go `pending`).
	Pending bool
	// WriteOnlyTwin gives a string of a nested object (a header value) a
	// write-only form next to it: `<attr>_wo` with `<attr>_wo_version`, as a
	// Secret has. Unlike a Secret, the plain attribute is not sensitive and
	// is read back: it is for values that are not credentials (overrides.go
	// `writeOnlyTwins`). Exactly one of the two forms is set per object.
	WriteOnlyTwin bool
	// Fields are the nested attributes of the object kinds.
	Fields []Field
}

// Type is a named group of settings: a monitor type, a channel type.
type Type struct {
	// Name is the type id and the name of its settings block.
	Name string
	// Label is the type's display name.
	Label  string
	Fields []Field
}

// Field returns the argument with the given attribute name.
func (t Type) Field(attr string) (Field, bool) {
	for _, f := range t.Fields {
		if f.Attr == attr {
			return f, true
		}
	}
	return Field{}, false
}

// HasKey reports whether the type has an argument for the API key.
func (t Type) HasKey(key string) bool {
	for _, f := range t.Fields {
		if f.Key == key {
			return true
		}
	}
	return false
}

// hidden reports whether a field's value, or a part of it, must not be
// shown: a secret, a sensitive value, or an object with one inside.
func (f Field) hidden() bool {
	if f.Secret || f.Sensitive {
		return true
	}
	for _, nested := range f.Fields {
		if nested.hidden() {
			return true
		}
	}
	return false
}
