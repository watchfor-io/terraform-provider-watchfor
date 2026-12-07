package provider

import (
	"reflect"
	"sort"
	"testing"
)

// The table, the model struct and its accessor name the same types.
func TestChannelTypesTableIsConsistent(t *testing.T) {
	var fromStruct []string
	rt := reflect.TypeOf(channelSettings{})
	for i := range rt.NumField() {
		fromStruct = append(fromStruct, rt.Field(i).Tag.Get("tfsdk"))
	}
	sort.Strings(fromStruct)

	var fromTable []string
	seen := map[string]bool{}
	for _, typ := range channelTypes {
		if seen[typ.Name] {
			t.Errorf("channel type %q is in the table twice", typ.Name)
		}
		seen[typ.Name] = true
		fromTable = append(fromTable, typ.Name)

		var model channelSettings
		if model.object(typ.Name) == nil {
			t.Errorf("channelSettings.object has no case for %q", typ.Name)
		}
		if len(typ.Fields) == 0 {
			t.Errorf("channel type %q has no settings; a type without settings is not in the table (see channelTypeEmail)", typ.Name)
		}
		keys := map[string]bool{}
		for _, f := range typ.Fields {
			if f.Attr != f.Key {
				t.Errorf("%s.%s: the attribute and the API key differ (%q); channel settings use the API's own names", typ.Name, f.Attr, f.Key)
			}
			if keys[f.Key] {
				t.Errorf("%s.%s is in the table twice", typ.Name, f.Key)
			}
			keys[f.Key] = true
			if f.Description == "" {
				t.Errorf("%s.%s has no description", typ.Name, f.Attr)
			}
		}
	}
	if !sort.StringsAreSorted(fromTable) {
		t.Errorf("the table is not sorted by type name: %v", fromTable)
	}
	if !reflect.DeepEqual(fromStruct, fromTable) {
		t.Errorf("channelSettings has %v, the table has %v", fromStruct, fromTable)
	}
	var model channelSettings
	if model.object(channelTypeEmail) != nil || model.object("no-such-type") != nil {
		t.Error("object() must return nil for a type without settings")
	}
	if got := len(channelTypeNames()); got != len(channelTypes)+1 {
		t.Errorf("channelTypeNames() has %d names, want the table and email", got)
	}
}
