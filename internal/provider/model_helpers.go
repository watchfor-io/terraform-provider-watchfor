package provider

import (
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// Helpers for the …FromAPI, …Mismatches and …Changes functions of a
// resource (ARCHITECTURE.md, section 3).

// mismatchList collects the attributes the API stored differently from the
// plan (rule 3 of the contract).
type mismatchList []string

// check records a difference when the plan set the attribute (want is
// known) and the API stored something else.
func (m *mismatchList) check(name string, want, got attr.Value) {
	if !known(want) || want.Equal(got) {
		return
	}
	m.add(name, want.String(), got)
}

// add records a difference found by a comparison of the caller's own.
func (m *mismatchList) add(name, configured string, got attr.Value) {
	shown := "nothing"
	if !got.IsNull() {
		shown = got.String()
	}
	*m = append(*m, fmt.Sprintf("%s: configured %s, the API stored %s", name, configured, shown))
}

// fillUnknown gives a planned value the configuration left to the server
// what the server has. A known or null value stays as planned.
func fillUnknown[T attr.Value](planned *T, stored T) {
	if (*planned).IsUnknown() {
		*planned = stored
	}
}

// stringChange is the PATCH field for an optional string the API can clear
// with null: omitted when nothing changes, null when the attribute was
// removed from the configuration, else the new value.
func stringChange(want, have types.String) client.Nullable[string] {
	switch {
	case want.IsNull() && !have.IsNull():
		return client.Null[string]()
	case known(want) && !want.Equal(have):
		return client.Value(want.ValueString())
	default:
		return client.Nullable[string]{}
	}
}

// setChange is the PATCH field for an optional set the API replaces as a
// whole: omitted when nothing changes, the empty list when the attribute
// was removed from the configuration, else the new elements.
func setChange(want, have types.Set) client.Nullable[[]string] {
	switch {
	case want.IsNull() && !have.IsNull() && len(have.Elements()) > 0:
		return client.Value([]string{})
	case known(want) && !want.Equal(have):
		return client.Value(setStrings(want))
	default:
		return client.Nullable[[]string]{}
	}
}

// setFromAPI maps a list the API returns as `[]` for "none" to a set: null
// when there is nothing, unless the configuration says `[]` (the prior
// value is an empty set, not null).
func setFromAPI(values []string, prior types.Set, importing bool) types.Set {
	if len(values) > 0 || (!importing && !prior.IsNull()) {
		return stringSet(values)
	}
	return types.SetNull(types.StringType)
}
