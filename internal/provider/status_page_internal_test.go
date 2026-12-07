package provider

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/secret"
)

// The order that is sent, and the order that is read back: listed
// components take the listed order in the places listed components have;
// every other component keeps its place.
func TestComponentOrder(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name           string
		onPage, wanted []string
		send           []string
	}{
		{"everything listed", []string{"a", "b", "c"}, []string{"c", "a", "b"}, []string{"c", "a", "b"}},
		{"already in order", []string{"a", "b", "c"}, []string{"a", "b", "c"}, []string{"a", "b", "c"}},
		{"unlisted in the middle keeps its place", []string{"a", "x", "b"}, []string{"b", "a"}, []string{"b", "x", "a"}},
		{"unlisted first and last keep their places", []string{"x", "a", "b", "c", "y"}, []string{"c", "b", "a"}, []string{"x", "c", "b", "a", "y"}},
		{"new component listed first", []string{"a", "b", "n"}, []string{"n", "a", "b"}, []string{"n", "a", "b"}},
		{"one listed", []string{"x", "a", "y"}, []string{"a"}, []string{"x", "a", "y"}},
	}
	for _, tc := range cases {
		send := mergedComponentOrder(tc.onPage, tc.wanted)
		if !slices.Equal(send, tc.send) {
			t.Errorf("%s: sends %v, want %v", tc.name, send, tc.send)
		}
		if len(send) != len(tc.onPage) {
			t.Errorf("%s: sends %d IDs for a page of %d components", tc.name, len(send), len(tc.onPage))
		}
		// Reading the result back gives the configuration: no drift.
		if got := listedInPageOrder(send, tc.wanted); !slices.Equal(got, tc.wanted) {
			t.Errorf("%s: reads back %v, want %v", tc.name, got, tc.wanted)
		}
	}

	// A listed component that is gone drops out of what is read, which is
	// what shows as drift.
	if got := listedInPageOrder([]string{"b", "x"}, []string{"a", "b"}); !slices.Equal(got, []string{"b"}) {
		t.Errorf("after a listed component was deleted: %v", got)
	}
	if got := componentsNotOnPage([]string{"a", "q", "b", "r"}, []string{"b", "a"}); !slices.Equal(got, []string{"q", "r"}) {
		t.Errorf("componentsNotOnPage = %v", got)
	}
}

func patchJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func thirdPartyObject(slug string, components ...string) types.Object {
	set := types.SetNull(types.StringType)
	if len(components) > 0 {
		set = stringSet(components)
	}
	return types.ObjectValueMust(thirdPartyAttrTypes, map[string]attr.Value{"service_slug": types.StringValue(slug), "components": set})
}

// The PATCH of a component: only what differs, lists that leave the
// configuration emptied, and a service that is no longer mirrored removed
// together with its component names.
func TestStatusPageComponentChanges(t *testing.T) {
	t.Parallel()
	base := statusPageComponentModel{
		Name:        types.StringValue("API"),
		Description: types.StringValue("d"),
		DisplayMode: types.StringValue("rolled_up"),
		PublicCause: types.StringValue("hidden"),
		GameDetails: types.StringValue("hidden"),
		MonitorIDs:  types.SetNull(types.StringType),
		MonitorTags: stringSet([]string{"prod", "api"}),
		ThirdParty:  types.ObjectNull(thirdPartyAttrTypes),
	}
	mirror := base
	mirror.MonitorTags = types.SetNull(types.StringType)
	mirror.ThirdParty = thirdPartyObject("github", "API Requests")

	cases := []struct {
		name string
		want func(m *statusPageComponentModel)
		have statusPageComponentModel
		body string
	}{
		{"nothing", func(*statusPageComponentModel) {}, base, `{}`},
		{"server-chosen values that are unknown are left alone", func(m *statusPageComponentModel) {
			m.DisplayMode, m.PublicCause, m.GameDetails = types.StringUnknown(), types.StringUnknown(), types.StringUnknown()
		}, base, `{}`},
		{"description removed", func(m *statusPageComponentModel) { m.Description = types.StringNull() }, base, `{"description":null}`},
		{"tags removed", func(m *statusPageComponentModel) { m.MonitorTags = types.SetNull(types.StringType) }, base, `{"monitorTags":[]}`},
		{"tags are sent sorted", func(m *statusPageComponentModel) { m.MonitorTags = stringSet([]string{"web", "api"}) }, base, `{"monitorTags":["api","web"]}`},
		{"empty list in the configuration, none on the server", func(m *statusPageComponentModel) { m.MonitorIDs = stringSet(nil) }, base, `{}`},
		{"monitors to a service", func(m *statusPageComponentModel) {
			m.MonitorTags = types.SetNull(types.StringType)
			m.ThirdParty = thirdPartyObject("github")
		}, base, `{"monitorTags":[],"thirdPartyServiceSlug":"github","thirdPartyComponents":[]}`},
		{"a service to monitors", func(m *statusPageComponentModel) {
			m.ThirdParty = types.ObjectNull(thirdPartyAttrTypes)
			m.MonitorTags = stringSet([]string{"prod"})
		}, mirror, `{"monitorTags":["prod"],"thirdPartyServiceSlug":null,"thirdPartyComponents":[]}`},
		{"another service keeps no names", func(m *statusPageComponentModel) { m.ThirdParty = thirdPartyObject("stripe") }, mirror,
			`{"thirdPartyServiceSlug":"stripe","thirdPartyComponents":[]}`},
		{"other names of the same service", func(m *statusPageComponentModel) {
			m.ThirdParty = thirdPartyObject("github", "Actions", "API Requests")
		}, mirror,
			`{"thirdPartyComponents":["API Requests","Actions"]}`},
	}
	for _, tc := range cases {
		want := tc.have
		tc.want(&want)
		patch := statusPageComponentChanges(want, tc.have)
		if got := patchJSON(t, patch); got != tc.body {
			t.Errorf("%s: PATCH %s, want %s", tc.name, got, tc.body)
		}
		if patch.IsEmpty() != (tc.body == `{}`) {
			t.Errorf("%s: IsEmpty = %v for %s", tc.name, patch.IsEmpty(), tc.body)
		}
	}
}

// What a component looks like after an import, and that an empty list on
// the server is null in state unless the configuration says `[]`.
func TestStatusPageComponentFromAPI(t *testing.T) {
	t.Parallel()
	empty := ""
	api := &client.StatusPageComponent{
		ID: "c", Name: "API", Description: &empty, DisplayMode: "rolled_up", PublicCause: "hidden", GameDetails: "hidden",
		MonitorIDs: []string{}, MonitorTags: []string{},
		ThirdParty: &client.StatusPageThirdParty{ServiceSlug: "github", Components: []string{}},
	}
	prior := statusPageComponentModel{StatusPageID: types.StringValue("p"), MonitorTags: stringSet(nil), MonitorIDs: types.SetNull(types.StringType)}

	imported := statusPageComponentFromAPI(statusPageComponentModel{StatusPageID: types.StringValue("p")}, api, true)
	if !imported.Description.IsNull() || !imported.MonitorIDs.IsNull() || !imported.MonitorTags.IsNull() {
		t.Errorf("import: empty values are not null: %+v", imported)
	}
	if slug, components, ok := thirdPartyParts(imported.ThirdParty); !ok || slug.ValueString() != "github" || !components.IsNull() {
		t.Errorf("import: third_party = %s", imported.ThirdParty)
	}
	if imported.StatusPageID.ValueString() != "p" {
		t.Errorf("import: status_page_id = %s", imported.StatusPageID)
	}

	refreshed := statusPageComponentFromAPI(prior, api, false)
	if refreshed.MonitorTags.IsNull() || len(refreshed.MonitorTags.Elements()) != 0 {
		t.Errorf("refresh: `monitor_tags = []` of the configuration became %s", refreshed.MonitorTags)
	}
	if !refreshed.MonitorIDs.IsNull() {
		t.Errorf("refresh: monitor_ids that the configuration does not set became %s", refreshed.MonitorIDs)
	}
	if problems := statusPageComponentMismatches(refreshed, api); len(problems) != 0 {
		t.Errorf("a state read from the API mismatches it: %v", problems)
	}

	// Rule 3: something else than configured is reported.
	plan := refreshed
	plan.Name = types.StringValue("Other")
	plan.ThirdParty = thirdPartyObject("github", "Actions")
	if problems := statusPageComponentMismatches(plan, api); len(problems) != 2 {
		t.Errorf("mismatches = %v, want name and third_party", problems)
	}
}

// The password of a status page is never read. It stays what state has,
// unless the page has none any more.
func TestStatusPagePasswordState(t *testing.T) {
	t.Parallel()
	prior := statusPageModel{Password: types.StringValue("secret-1"), PasswordWOVersion: types.Int64Null()}
	writeOnly := statusPageModel{Password: types.StringNull(), PasswordWOVersion: types.Int64Value(3)}
	page := func(protected bool) *client.StatusPage {
		return &client.StatusPage{ID: "p", Slug: "acme", Name: "Acme", PasswordProtected: protected, CreatedAt: "2026-01-02T03:04:05.678Z"}
	}

	kept, diags := statusPageFromAPI(prior, page(true))
	if diags.HasError() || kept.Password.ValueString() != "secret-1" || !kept.PasswordProtected.ValueBool() || !kept.PasswordWO.IsNull() {
		t.Errorf("protected page: %+v %v", kept, diags)
	}
	if kept.CreatedAt.ValueString() != "2026-01-02T03:04:05.678Z" {
		t.Errorf("created_at = %s, want the API's string", kept.CreatedAt)
	}
	keptVersion, _ := statusPageFromAPI(writeOnly, page(true))
	if keptVersion.PasswordWOVersion.ValueInt64() != 3 {
		t.Errorf("protected page: password_wo_version = %s", keptVersion.PasswordWOVersion)
	}

	// Removed outside Terraform: null in state, so that the plan sets it
	// again.
	for _, m := range []statusPageModel{prior, writeOnly} {
		gone, _ := statusPageFromAPI(m, page(false))
		if gone.passwordManaged() || gone.PasswordProtected.ValueBool() {
			t.Errorf("unprotected page keeps a password in state: %+v", gone)
		}
	}

	// Rule 3 for the one thing about a password that can be compared:
	// whether the page has one after a request that set or removed it.
	plan := prior
	plan.Slug, plan.Name = types.StringValue("acme"), types.StringValue("Acme")
	for _, tc := range []struct {
		sent      secret.Action
		protected bool
		problems  int
	}{
		{secret.Set, true, 0}, {secret.Set, false, 1},
		{secret.Remove, false, 0}, {secret.Remove, true, 1},
		// A password the request did not touch is not this resource's to judge.
		{secret.Keep, true, 0}, {secret.Keep, false, 0},
	} {
		if problems := statusPageMismatches(plan, page(tc.protected), tc.sent); len(problems) != tc.problems {
			t.Errorf("request %v, page protected = %v: mismatches = %v, want %d", tc.sent, tc.protected, problems, tc.problems)
		}
	}
}

func TestStatusPageChanges(t *testing.T) {
	t.Parallel()
	have := statusPageModel{
		Slug: types.StringValue("acme"), Name: types.StringValue("Acme"), Description: types.StringValue("d"),
		Public: types.BoolValue(true), AutoPublishIncidents: types.BoolValue(true), DimUntrackedDays: types.BoolValue(true),
		Theme: types.StringValue("auto"), LogoPosition: types.StringValue("left"),
	}
	want := have
	if patch := statusPageChanges(want, have); !patch.IsEmpty() {
		t.Errorf("no change: PATCH %s", patchJSON(t, patch))
	}
	want.Slug = types.StringValue("acme-status")
	want.Description = types.StringNull()
	want.Public = types.BoolValue(false)
	want.Theme = types.StringUnknown() // left to the server
	if got := patchJSON(t, statusPageChanges(want, have)); got != `{"slug":"acme-status","description":null,"isPublic":false}` {
		t.Errorf("PATCH %s", got)
	}
}
