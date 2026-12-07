package provider

import (
	"sort"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

// Conversions between framework collections of strings and Go slices, used
// by every resource.

// setStrings returns the elements of a set of strings, sorted. Null and
// unknown sets, and null or unknown elements, yield nothing.
func setStrings(set types.Set) []string {
	if set.IsNull() || set.IsUnknown() {
		return nil
	}
	out := elementStrings(set.Elements())
	sort.Strings(out)
	return out
}

// listStrings returns the elements of a list of strings, in order.
func listStrings(list types.List) []string {
	if list.IsNull() || list.IsUnknown() {
		return nil
	}
	return elementStrings(list.Elements())
}

func elementStrings(elems []attr.Value) []string {
	out := make([]string, 0, len(elems))
	for _, e := range elems {
		if s, ok := e.(types.String); ok && !s.IsNull() && !s.IsUnknown() {
			out = append(out, s.ValueString())
		}
	}
	return out
}

// stringSet returns a set of strings. A nil or empty slice is an empty set,
// never null.
func stringSet(values []string) types.Set {
	return types.SetValueMust(types.StringType, stringValues(values))
}

// stringList returns a list of strings. A nil or empty slice is an empty
// list, never null.
func stringList(values []string) types.List {
	return types.ListValueMust(types.StringType, stringValues(values))
}

func stringValues(values []string) []attr.Value {
	elems := make([]attr.Value, 0, len(values))
	seen := map[string]bool{}
	for _, v := range values {
		if !seen[v] {
			seen[v] = true
			elems = append(elems, types.StringValue(v))
		}
	}
	return elems
}

// sortByID sorts objects whose IDs are whole numbers, oldest first: IDs
// grow with time, so a new object is added at the end of a list.
func sortByID[T any](items []T, id func(T) int64) {
	sort.SliceStable(items, func(i, j int) bool { return id(items[i]) < id(items[j]) })
}

// objectAsOptions is how an object is read into a model struct: strictly.
// The fields of the models are framework types, which hold null and unknown
// values themselves.
var objectAsOptions = basetypes.ObjectAsOptions{}

// known reports whether a value is neither null nor unknown.
func known(v attr.Value) bool {
	return !v.IsNull() && !v.IsUnknown()
}
