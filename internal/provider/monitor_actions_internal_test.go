package provider

import (
	"reflect"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// The result of a dispatched check is the first check after the newest one
// before the dispatch; checks come newest first.
func TestFirstCheckAfter(t *testing.T) {
	checks := []client.CheckRun{
		{RunID: "new", Timestamp: "2026-12-06T17:00:20.000Z"},
		{RunID: "ours", Timestamp: "2026-12-06T17:00:10.000Z"},
		{RunID: "before", Timestamp: "2026-12-06T17:00:00.000Z"},
	}
	if got, ok := firstCheckAfter(checks, "2026-12-06T17:00:00.000Z"); !ok || got.RunID != "ours" {
		t.Errorf("got %q, %v; want the first check after the dispatch", got.RunID, ok)
	}
	if _, ok := firstCheckAfter(checks[2:], "2026-12-06T17:00:00.000Z"); ok {
		t.Error("the check before the dispatch was taken for its result")
	}
	if got, ok := firstCheckAfter(checks[1:], ""); !ok || got.RunID != "before" {
		t.Errorf("without a check before the dispatch, got %q, %v; want the oldest listed", got.RunID, ok)
	}
	// Another offset is the same instant.
	if _, ok := firstCheckAfter([]client.CheckRun{{Timestamp: "2026-12-06T19:00:00+02:00"}}, "2026-12-06T17:00:00.000Z"); ok {
		t.Error("the same instant in another offset was taken for a newer check")
	}
}

func TestChunks(t *testing.T) {
	ids := make([]int, 250)
	got := chunks(ids, client.MaxBulkMonitors)
	if len(got) != 3 || len(got[0]) != 100 || len(got[2]) != 50 {
		t.Errorf("chunks of 250 = %d chunks", len(got))
	}
	if len(chunks([]int{}, 100)) != 0 {
		t.Error("an empty list made a chunk")
	}
}

func TestIdentityImportID(t *testing.T) {
	// fixed import ID of a singleton, parts joined by "/"
	if organizationSingleton.fixedImportID != defaultImportID || len(organizationSingleton.parts) != 0 {
		t.Error("the organization's defaults are not imported by the fixed ID")
	}
	if len(alertRuleIdentity.parts) != 2 || alertRuleIdentity.parts[0].name != "monitor_id" {
		t.Error("an alert rule's identity is not <monitor_id>/<id>")
	}
}

// identifiedResource forwards the optional interfaces resources implement
// today. A resource that gains another one (state upgrade, move, config
// validators, identity upgrade) would have it hidden by the wrapper: this
// test fails until the wrapper forwards it.
func TestIdentityWrapperHidesNothing(t *testing.T) {
	for _, newResource := range resources() {
		wrapped, ok := newResource().(*identifiedResource)
		if !ok {
			t.Fatalf("%T is registered without an identity", newResource())
		}
		inner := wrapped.inner
		for name, implements := range map[string]bool{
			"UpgradeState":     isA[resource.ResourceWithUpgradeState](inner),
			"MoveState":        isA[resource.ResourceWithMoveState](inner),
			"ConfigValidators": isA[resource.ResourceWithConfigValidators](inner),
			"UpgradeIdentity":  isA[resource.ResourceWithUpgradeIdentity](inner),
			"Identity":         isA[resource.ResourceWithIdentity](inner),
		} {
			if implements {
				t.Errorf("%T implements %s, which identifiedResource does not forward (identity.go)", inner, name)
			}
		}
	}
}

func isA[T any](v any) bool {
	_, ok := v.(T)
	return ok
}

func TestSameRuleValue(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{`["2xx", "3xx"]`, `["2xx","3xx"]`, true},
		{`["2xx","3xx"]`, `["3xx","2xx"]`, false},
		{"2000", "2000", true},
		{"2000", "2000.0", true}, // the same JSON number
		{"false", "0", false},
		{"abc", "abc ", false},
	} {
		if got := sameRuleValue(c.a, c.b); got != c.same {
			t.Errorf("sameRuleValue(%q, %q) = %v, want %v", c.a, c.b, got, c.same)
		}
	}
}

// A list resource returns the identity of its resource: the two
// registrations must describe it the same way.
func TestListResourcesShareTheResourceIdentity(t *testing.T) {
	specs := map[string]identitySpec{}
	for _, newResource := range resources() {
		r := newResource().(*identifiedResource)
		var meta resource.MetadataResponse
		r.Metadata(t.Context(), resource.MetadataRequest{ProviderTypeName: "watchfor"}, &meta)
		specs[meta.TypeName] = r.spec
	}
	for _, newList := range listResources() {
		l := newList().(*listResource)
		var meta resource.MetadataResponse
		l.Metadata(t.Context(), resource.MetadataRequest{ProviderTypeName: "watchfor"}, &meta)
		spec, ok := specs[meta.TypeName]
		if !ok {
			t.Errorf("list resource %s has no resource", meta.TypeName)
			continue
		}
		if !reflect.DeepEqual(spec, l.spec) {
			t.Errorf("list resource %s: identity %+v, the resource's is %+v", meta.TypeName, l.spec, spec)
		}
	}
}
