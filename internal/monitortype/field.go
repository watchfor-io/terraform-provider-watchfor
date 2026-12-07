// Package monitortype is the list of monitor types and their settings: the
// `settings` block of each monitor resource (watchfor_http_monitor, …).
//
// The list (types_gen.go) is generated from the catalog snapshot by
// `go generate`; nothing about a single monitor type is written by hand
// here. The schema and the conversion to and from the API's `config`
// object are those of package settings, which is generic over such lists.
package monitortype

//go:generate go run ./gen

import "github.com/watchfor-io/terraform-provider-watchfor/internal/settings"

// The generated table is written in terms of these names.
type (
	// Type is a monitor type with its settings.
	Type = settings.Type
	// Field is one setting of a monitor type.
	Field = settings.Field
)

// The kinds a setting can have; see package settings.
const (
	KindString     = settings.KindString
	KindBool       = settings.KindBool
	KindInt        = settings.KindInt
	KindFloat      = settings.KindFloat
	KindStringSet  = settings.KindStringSet
	KindIntSet     = settings.KindIntSet
	KindFloatMap   = settings.KindFloatMap
	KindObject     = settings.KindObject
	KindObjectList = settings.KindObjectList
	KindObjectMap  = settings.KindObjectMap
)

// DecodeConfig decodes the API's config object of a monitor.
var DecodeConfig = settings.DecodeConfig

// Family is a group of related monitor types.
type Family struct {
	ID    string
	Title string
	Intro string
	Types []string
}

// num is used by the generated table for optional bounds.
func num(v float64) *float64 { return &v }

// Lookup returns the monitor type with the given name. ok is false for a
// type without settings and for an unknown name.
func Lookup(name string) (Type, bool) {
	for _, t := range Types {
		if t.Name == name {
			return t, true
		}
	}
	return Type{}, false
}

// BlockDescription is the description of a monitor type's settings block.
func BlockDescription(t Type) string {
	return "Settings of the " + t.Label + " monitor. An argument left out keeps the server's default and is not tracked."
}
