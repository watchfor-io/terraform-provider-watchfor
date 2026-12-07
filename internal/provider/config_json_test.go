package provider

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

func mustObject(t *testing.T, s string) map[string]any {
	t.Helper()
	obj, err := parseJSONObject(s)
	if err != nil {
		t.Fatalf("parseJSONObject(%s): %v", s, err)
	}
	return obj
}

func TestParseJSONObject(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{`[1]`, `"x"`, `1`, `null`, `{`, ``} {
		if _, err := parseJSONObject(bad); err == nil {
			t.Errorf("parseJSONObject(%q) succeeded", bad)
		}
	}
	obj := mustObject(t, `{"n": 12345678901234567890}`)
	if obj["n"] != json.Number("12345678901234567890") {
		t.Errorf("a large number lost precision: %v", obj["n"])
	}
}

func TestProjectJSON(t *testing.T) {
	t.Parallel()
	server := mustObject(t, `{"a": 1, "b": {"x": true, "y": [1, 2]}, "c": "[redacted]", "d": ["p", "q"], "e": 2.0, "serverOnly": 9}`)
	tests := []struct {
		name string
		user string
		want string
	}{
		{"only the user's keys", `{"a": 1}`, `{"a":1}`},
		{"a changed value is the server's", `{"a": 5}`, `{"a":1}`},
		{"nested objects are projected", `{"b": {"x": false}}`, `{"b":{"x":true}}`},
		{"arrays of the same length element by element", `{"d": ["p", "z"]}`, `{"d":["p","q"]}`},
		{"arrays of another length whole", `{"d": ["p"]}`, `{"d":["p","q"]}`},
		{"a masked string keeps the user's value", `{"c": "secret"}`, `{"c":"secret"}`},
		{"equal numbers keep the user's spelling", `{"e": 2}`, `{"e":2}`},
		{"a key the server lacks is dropped", `{"gone": 1, "a": 1}`, `{"a":1}`},
		{"a null for an absent key stays", `{"gone": null}`, `{"gone":null}`},
	}
	for _, tt := range tests {
		got, err := marshalJSONObject(projectJSON(mustObject(t, tt.user), server).(map[string]any))
		if err != nil {
			t.Fatal(err)
		}
		if got != tt.want {
			t.Errorf("%s: got %s, want %s", tt.name, got, tt.want)
		}
	}
}

func TestConfigJSONChanges(t *testing.T) {
	t.Parallel()
	prior := mustObject(t, `{"keep": 1, "change": "a", "remove": true}`)
	plan := mustObject(t, `{"keep": 1, "change": "b", "add": [1]}`)
	got, err := json.Marshal(configJSONChanges(prior, plan))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"add":[1],"change":"b","remove":null}`; string(got) != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if len(configJSONChanges(prior, prior)) != 0 {
		t.Error("an unchanged object produced changes")
	}
}

// nullSettings returns the model of an http monitor whose optional
// attributes are typed nulls, as the framework produces them from a plan or
// state.
func nullSettings() monitorModel {
	spec, _ := monitorSpecFor("http")
	return spec.fromObject(types.ObjectNull(spec.objectAttrTypes(context.Background())))
}

func apiMonitor(config string) *client.Monitor {
	return &client.Monitor{
		ID: "0b0f4a52-4a4c-4d54-9f43-3f0c2f0e7a11", Name: "Website", Type: "http", Target: "https://example.com",
		IntervalSeconds: 60, Active: true, SchedulingStrategy: "roundrobin", Locations: []string{"loc-1"},
		Tags: []string{}, Config: json.RawMessage(config), CreatedAt: "2026-12-06T10:00:00.123Z",
	}
}

func TestMonitorFromAPISubsetAndImport(t *testing.T) {
	t.Parallel()
	const config = `{"method":"GET","timeoutSeconds":30,"notificationGroupIds":["g1","g2"],"confirmationThreshold":2,"acceptedStatusCodes":["2xx"]}`

	// A refresh with a configuration that sets nothing optional.
	prior := nullSettings()
	got, diags := monitorFromAPI(prior, apiMonitor(config), false)
	if diags.HasError() {
		t.Fatal(diags)
	}
	if !got.Settings.IsNull() {
		t.Errorf("settings = %s, want null: the configuration has no settings block", got.Settings)
	}
	if !got.ConfirmationThreshold.IsNull() {
		t.Errorf("confirmation_threshold = %s, want null: a server default must not be tracked", got.ConfirmationThreshold)
	}
	if !got.Tags.IsNull() || !got.Description.IsNull() || !got.ConfigJSON.IsNull() || !got.PingURL.IsNull() {
		t.Errorf("optional attributes were filled: tags %s description %s config_json %s ping_url %s", got.Tags, got.Description, got.ConfigJSON, got.PingURL)
	}
	if got.Paused.ValueBool() || got.Interval.ValueInt64() != 60 || len(got.NotificationGroupIDs.Elements()) != 2 {
		t.Errorf("server-owned attributes: paused %s interval %s groups %s", got.Paused, got.Interval, got.NotificationGroupIDs)
	}
	if v := got.CreatedAt.ValueString(); v != "2026-12-06T10:00:00.123Z" {
		t.Errorf("created_at = %q", v)
	}

	// `tags = []` in the configuration stays an empty set.
	prior.Tags = types.SetValueMust(types.StringType, nil)
	prior.ConfirmationThreshold = types.Int64Value(5)
	prior.ConfigJSON = jsontypes.NewNormalizedValue(`{"acceptedStatusCodes":["2xx"]}`)
	got, _ = monitorFromAPI(prior, apiMonitor(config), false)
	if got.Tags.IsNull() || len(got.Tags.Elements()) != 0 {
		t.Errorf("tags = %s, want an empty set", got.Tags)
	}
	if got.ConfirmationThreshold.ValueInt64() != 2 {
		t.Errorf("confirmation_threshold = %s, want the server's 2 (drift)", got.ConfirmationThreshold)
	}
	if got.ConfigJSON.ValueString() != `{"acceptedStatusCodes":["2xx"]}` {
		t.Errorf("config_json = %s", got.ConfigJSON)
	}

	// An import reads every setting that is not at the server's default,
	// and never config_json. method GET and a 30 s timeout are the defaults
	// and stay null; the accepted status codes are not.
	got, _ = monitorFromAPI(nullSettings(), apiMonitor(config), true)
	if got.Settings.IsNull() || !got.Settings.Attributes()["method"].IsNull() || got.Settings.Attributes()["accepted_status_codes"].IsNull() ||
		got.ConfirmationThreshold.ValueInt64() != 2 || !got.ConfigJSON.IsNull() || !got.Tags.IsNull() {
		t.Errorf("import: settings %s confirmation_threshold %s config_json %s tags %s", got.Settings, got.ConfirmationThreshold, got.ConfigJSON, got.Tags)
	}
	got, _ = monitorFromAPI(nullSettings(), apiMonitor(`{"method":"HEAD","timeoutSeconds":30}`), true)
	if got.Settings.IsNull() || got.Settings.Attributes()["method"].(types.String).ValueString() != "HEAD" || !got.Settings.Attributes()["timeout_seconds"].IsNull() {
		t.Errorf("import of a non-default method: settings %s", got.Settings)
	}

	if _, diags := monitorFromAPI(nullSettings(), apiMonitor(`[1]`), false); !diags.HasError() {
		t.Error("a config that is not an object was accepted")
	}
}
