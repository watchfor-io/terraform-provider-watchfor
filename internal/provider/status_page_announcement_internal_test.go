package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// The opening status of an announcement is the status of its first
// timeline entry, whatever was posted later.
func TestStatusPageAnnouncementFromAPI(t *testing.T) {
	t.Parallel()
	api := &client.Announcement{
		ID: "a", Title: "Exports are delayed", Body: "We are moving storage.", Status: "resolved", Severity: "minor",
		AffectedComponentIDs: []string{}, AffectedMonitorIDs: []string{},
		Updates: []client.AnnouncementUpdateEntry{
			{Body: "We are moving storage.", Status: "identified"},
			{Body: "Done.", Status: "resolved"},
		},
		CreatedAt: "2026-01-02T03:04:05.678Z",
	}
	imported, diags := statusPageAnnouncementFromAPI(statusPageAnnouncementModel{StatusPageID: types.StringValue("p")}, api, true)
	if diags.HasError() {
		t.Fatal(diags)
	}
	if imported.InitialStatus.ValueString() != "identified" || imported.Body.ValueString() != "We are moving storage." {
		t.Errorf("import: initial_status %s, body %s", imported.InitialStatus, imported.Body)
	}
	if !imported.AffectedComponentIDs.IsNull() || !imported.AffectedMonitorIDs.IsNull() || !imported.ResolveOnDestroy.IsNull() {
		t.Errorf("import: %+v", imported)
	}

	// Updates posted elsewhere, a resolution included, are not drift.
	prior := imported
	prior.ResolveOnDestroy = types.ObjectValueMust(resolveOnDestroyAttrTypes, map[string]attr.Value{"body": types.StringValue("All clear.")})
	refreshed, _ := statusPageAnnouncementFromAPI(prior, api, false)
	if !refreshed.InitialStatus.Equal(prior.InitialStatus) || !refreshed.ResolveOnDestroy.Equal(prior.ResolveOnDestroy) {
		t.Errorf("refresh changed what the timeline cannot change: %+v", refreshed)
	}
	if closing, ok := refreshed.resolveBody(); !ok || closing != "All clear." {
		t.Errorf("resolveBody = %q, %v", closing, ok)
	}
	if patch := statusPageAnnouncementChanges(refreshed, prior); !patch.IsEmpty() {
		t.Errorf("PATCH %s for an announcement that was only resolved elsewhere", patchJSON(t, patch))
	}

	want := prior
	want.Title = types.StringValue("Exports are back")
	want.AffectedComponentIDs = stringSet([]string{"c2", "c1"})
	if got := patchJSON(t, statusPageAnnouncementChanges(want, prior)); got != `{"title":"Exports are back","affectedComponentIds":["c1","c2"]}` {
		t.Errorf("PATCH %s", got)
	}
	want.AffectedComponentIDs = types.SetNull(types.StringType)
	prior.AffectedComponentIDs = stringSet([]string{"c1"})
	if got := patchJSON(t, statusPageAnnouncementChanges(want, prior)); got != `{"title":"Exports are back","affectedComponentIds":[]}` {
		t.Errorf("PATCH %s", got)
	}
}
