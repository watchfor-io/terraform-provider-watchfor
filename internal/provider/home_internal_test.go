package provider

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// Unit tests of the homes resources and data sources against a fake API
// that keeps one home the way the real one does: PATCH merges, a quiet
// window is sent as a whole, an override is added to or cleared.

const (
	testHomeID = "0b0f6a41-0000-4000-8000-000000000001"
	groupA     = "aaaaaaaa-0000-4000-8000-00000000000a"
	groupB     = "aaaaaaaa-0000-4000-8000-00000000000b"
)

type fakeHomes struct {
	mu        sync.Mutex
	home      map[string]any // nil: the home was deleted
	rows      map[string]map[string]any
	checks    []string
	overrides map[string]map[string]any
	// unavailable: the API has no homes paths for the organization.
	unavailable bool
	// rename is what the API makes of every name it is given.
	rename func(string) string
	// writes are the requests that change something, as "METHOD path body".
	writes []string
}

func newFakeHomes(t *testing.T) (*fakeHomes, *client.Client) {
	t.Helper()
	f := &fakeHomes{
		home: map[string]any{
			"object": "home", "id": testHomeID, "monitor_id": "0b0f6a41-0000-4000-8000-0000000000ff", "platform": "home_assistant", "instance_short": "0a1b2c3d",
			"name": "Cabin", "platform_version": "2026.12.1", "integration_version": "0.7.5", "state": "active", "alive_seconds": 60, "silence_seconds": 300,
			"time_zone": "Europe/Vilnius", "quiet_start": nil, "quiet_end": nil, "digest_time": "08:00", "gone_severity": "warning", "private": false,
			"status": "up", "last_report_at": nil, "checks_count": 2, "problems_count": 0, "dashboard_url": "https://example.com/homes/1", "created_at": "2026-12-01T10:00:00.000Z",
			"something_new": true,
		},
		rows:      map[string]map[string]any{},
		checks:    []string{"smoke_gas_co", "zigbee"},
		overrides: map[string]map[string]any{},
		rename:    func(s string) string { return s },
	}
	var m homeAlertingModel
	for _, row := range m.rows() {
		f.rows[row.key] = map[string]any{"row_key": row.key, "enabled": true, "urgency": "warning", "contact_group_ids": []any{groupA}, "quiet_hours": true}
	}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c, err := client.New(client.Config{BaseURL: srv.URL + "/api/v1", APIKey: "wf_live_0123456789abcdef0123456789abcdef01234567", UserAgent: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return f, c
}

func (f *fakeHomes) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-RateLimit-Limit", "1000000")
	w.Header().Set("X-RateLimit-Remaining", "999999")
	answer := func(status int, body any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	fail := func(status int, code, message string) {
		answer(status, map[string]any{"error": map[string]any{"code": code, "message": message}})
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/v1")
	if path == "/me" {
		answer(http.StatusOK, map[string]any{"organization": map[string]any{"id": "11111111-2222-4333-8444-555555555555", "name": "Test", "slug": "test"}, "scope": "write"})
		return
	}
	if f.unavailable {
		fail(http.StatusNotFound, "not_found", "Unknown API path. See the documentation.")
		return
	}
	var body map[string]any
	if r.Method != http.MethodGet {
		_ = json.NewDecoder(r.Body).Decode(&body)
		raw, _ := json.Marshal(body)
		f.writes = append(f.writes, r.Method+" "+strings.TrimPrefix(path, "/homes/"+testHomeID)+" "+string(raw))
	}
	if path == "/homes" {
		data := []any{}
		if f.home != nil {
			data = append(data, f.home)
		}
		answer(http.StatusOK, map[string]any{"object": "list", "data": data, "has_more": false, "next_cursor": nil})
		return
	}
	if f.home == nil || !strings.HasPrefix(path, "/homes/"+testHomeID) {
		fail(http.StatusNotFound, "not_found", "Home not found")
		return
	}
	switch r.Method + " " + strings.TrimPrefix(path, "/homes/"+testHomeID) {
	case "GET ":
	case "PATCH ":
		start, hasStart := body["quiet_start"]
		end, hasEnd := body["quiet_end"]
		if hasStart != hasEnd || (start == nil) != (end == nil) {
			fail(http.StatusBadRequest, "invalid_request", "quiet_start and quiet_end go together")
			return
		}
		if name, ok := body["name"].(string); ok {
			body["name"] = f.rename(name)
		}
		maps.Copy(f.home, body)
	case "POST /pause":
		f.home["state"] = "paused"
	case "POST /resume":
		f.home["state"] = "waiting_first_report"
	case "GET /checks":
		checks := []any{}
		for _, key := range slices.Backward(f.checks) {
			checks = append(checks, map[string]any{"key": key, "origin": "preset", "group": "safety", "name": "Check " + key, "status": "ok", "since": nil, "paused": false})
		}
		answer(http.StatusOK, map[string]any{"checks": checks})
		return
	case "GET /alerting":
		answer(http.StatusOK, f.alerting())
		return
	case "PATCH /alerting":
		if message := f.patchAlerting(body); message != "" {
			fail(http.StatusBadRequest, "invalid_request", message)
			return
		}
		answer(http.StatusOK, f.alerting())
		return
	default:
		fail(http.StatusNotFound, "not_found", "Unknown API path. See the documentation.")
		return
	}
	answer(http.StatusOK, f.home)
}

func (f *fakeHomes) patchAlerting(body map[string]any) string {
	rows, _ := body["rows"].([]any)
	for _, r := range rows {
		row, _ := r.(map[string]any)
		key, _ := row["row_key"].(string)
		maps.Copy(f.rows[key], row)
	}
	seen := map[string]bool{}
	overrides, _ := body["overrides"].([]any)
	for _, o := range overrides {
		override, _ := o.(map[string]any)
		key, _ := override["key"].(string)
		if seen[key] {
			return "the check " + key + " is in overrides twice"
		}
		seen[key] = true
		if !slices.Contains(f.checks, key) {
			return "No check " + key + " in this home."
		}
		if override["clear"] == true {
			if len(override) != 2 {
				return "clear goes without other fields"
			}
			delete(f.overrides, key)
			continue
		}
		delete(override, "key")
		if f.overrides[key] == nil {
			f.overrides[key] = map[string]any{}
		}
		maps.Copy(f.overrides[key], override)
	}
	return ""
}

func (f *fakeHomes) alerting() map[string]any {
	rows, checks := []any{}, []any{}
	for _, key := range slices.Sorted(maps.Keys(f.rows)) {
		rows = append(rows, f.rows[key])
	}
	for _, key := range f.checks {
		check := map[string]any{"key": key, "effective": map[string]any{}, "override": nil}
		if o := f.overrides[key]; len(o) > 0 {
			check["override"] = o
		}
		checks = append(checks, check)
	}
	return map[string]any{"rows": rows, "checks": checks}
}

// expectWrites compares the writes since the last call.
func (f *fakeHomes) expectWrites(t *testing.T, want ...string) {
	t.Helper()
	f.mu.Lock()
	got := f.writes
	f.writes = nil
	f.mu.Unlock()
	if !slices.Equal(got, want) {
		t.Errorf("requests:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// stateSpy is a stateSetter that remembers what was set.
type stateSpy struct{ value any }

func (s *stateSpy) Set(_ context.Context, val any) diag.Diagnostics {
	s.value = reflect.ValueOf(val).Elem().Interface()
	return nil
}

func noErrors(t *testing.T, diags diag.Diagnostics) {
	t.Helper()
	for _, d := range diags.Errors() {
		t.Fatalf("%s: %s", d.Summary(), d.Detail())
	}
}

func expectDiagnostic(t *testing.T, diags diag.Diagnostics, want string) {
	t.Helper()
	for _, d := range diags.Errors() {
		if strings.Contains(d.Summary()+": "+d.Detail(), want) {
			return
		}
	}
	t.Errorf("diagnostics = %v, want an error with %q", diags, want)
}

func schemaOf(r resource.Resource) schema.Schema {
	var resp resource.SchemaResponse
	r.Schema(context.Background(), resource.SchemaRequest{}, &resp)
	return resp.Schema
}

func nullOf(s schema.Schema) tftypes.Value {
	return tftypes.NewValue(s.Type().TerraformType(context.Background()), nil)
}

func validateResource(t *testing.T, r resource.ResourceWithValidateConfig, config any) diag.Diagnostics {
	t.Helper()
	ctx := context.Background()
	s := schemaOf(r)
	plan := tfsdk.Plan{Schema: s, Raw: nullOf(s)}
	noErrors(t, plan.Set(ctx, config))
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(ctx, resource.ValidateConfigRequest{Config: tfsdk.Config(plan)}, &resp)
	return resp.Diagnostics
}

// ── watchfor_home_settings ──────────────────────────────────────────────────

// settingsPlan is the plan of a configuration at create time: what the
// configuration leaves out is unknown.
func settingsPlan(config homeSettingsModel) homeSettingsModel {
	plan := config
	for _, s := range []*types.String{&plan.ID, &plan.Name, &plan.QuietStart, &plan.QuietEnd, &plan.DigestTime, &plan.GoneSeverity} {
		if s.IsNull() {
			*s = types.StringUnknown()
		}
	}
	if plan.SilenceSeconds.IsNull() {
		plan.SilenceSeconds = types.Int64Unknown()
	}
	if plan.Paused.IsNull() {
		plan.Paused = types.BoolUnknown()
	}
	return plan
}

func TestHomeSettingsWrite(t *testing.T) {
	t.Parallel()
	f, c := newFakeHomes(t)
	r := &homeSettingsResource{client: c}
	ctx := context.Background()
	write := func(config homeSettingsModel) (homeSettingsModel, diag.Diagnostics) {
		t.Helper()
		config.HomeID = types.StringValue(testHomeID)
		var state stateSpy
		var diags diag.Diagnostics
		r.write(ctx, settingsPlan(config), config, &state, &diags)
		out, _ := state.value.(homeSettingsModel)
		return out, diags
	}

	// Nothing set: nothing sent, everything read.
	state, diags := write(homeSettingsModel{})
	noErrors(t, diags)
	f.expectWrites(t)
	if want := homeSettingsFromAPI(types.StringValue(testHomeID), &client.Home{ID: testHomeID, Name: "Cabin", SilenceSeconds: 300, DigestTime: "08:00", GoneSeverity: "warning", State: "active"}); state != want {
		t.Errorf("state = %+v, want %+v", state, want)
	}

	// Only what differs is sent.
	_, diags = write(homeSettingsModel{Name: types.StringValue("Cabin"), SilenceSeconds: types.Int64Value(600), QuietStart: types.StringValue("22:00"), QuietEnd: types.StringValue("07:00"), Paused: types.BoolValue(false)})
	noErrors(t, diags)
	f.expectWrites(t, `PATCH  {"quiet_end":"07:00","quiet_start":"22:00","silence_seconds":600}`)

	// One bound changes: the window is sent as a whole.
	_, diags = write(homeSettingsModel{QuietStart: types.StringValue("23:00"), QuietEnd: types.StringValue("07:00")})
	noErrors(t, diags)
	f.expectWrites(t, `PATCH  {"quiet_end":"07:00","quiet_start":"23:00"}`)

	// Empty strings: no window. Pausing is a request of its own.
	state, diags = write(homeSettingsModel{QuietStart: types.StringValue(""), QuietEnd: types.StringValue(""), Paused: types.BoolValue(true)})
	noErrors(t, diags)
	f.expectWrites(t, `PATCH  {"quiet_end":null,"quiet_start":null}`, `POST /pause {"reason":"user"}`)
	if !state.Paused.ValueBool() || state.QuietStart.ValueString() != "" {
		t.Errorf("state = %+v, want a paused home without a quiet window", state)
	}

	// Resumed, the home waits for its first report: that is not paused.
	state, diags = write(homeSettingsModel{Paused: types.BoolValue(false)})
	noErrors(t, diags)
	f.expectWrites(t, `POST /resume {"reason":"user"}`)
	if state.Paused.IsNull() || state.Paused.ValueBool() {
		t.Errorf("paused = %s after a resume, want false", state.Paused)
	}

	// The API stores another name: an error, and the state has the stored one.
	f.rename = strings.TrimSpace
	state, diags = write(homeSettingsModel{Name: types.StringValue(" Cabin 2 ")})
	expectDiagnostic(t, diags, `name: configured " Cabin 2 ", the API stored "Cabin 2"`)
	if state.Name.ValueString() != "Cabin 2" {
		t.Errorf("state name = %s, want the stored one", state.Name)
	}

	// A home that is not there cannot be created.
	f.home = nil
	_, diags = write(homeSettingsModel{Name: types.StringValue("Cabin")})
	expectDiagnostic(t, diags, "Terraform cannot create a home")
}

func TestHomeSettingsQuietWindow(t *testing.T) {
	t.Parallel()
	null := types.StringNull()
	for _, tc := range []struct {
		start, end types.String
		want       string
	}{
		{types.StringValue("22:00"), types.StringValue("07:00"), ""},
		{types.StringValue(""), types.StringValue(""), ""},
		{null, null, ""},
		{types.StringUnknown(), types.StringValue(""), ""},
		{types.StringValue(""), types.StringValue("07:00"), "Half a quiet window"},
		{types.StringValue("07:00"), types.StringValue("07:00"), "Empty quiet window"},
	} {
		diags := validateResource(t, &homeSettingsResource{}, &homeSettingsModel{HomeID: types.StringValue(testHomeID), QuietStart: tc.start, QuietEnd: tc.end})
		if tc.want == "" {
			noErrors(t, diags)
		} else {
			expectDiagnostic(t, diags, tc.want)
		}
	}
	for value, ok := range map[string]bool{"": true, "07:00": true, "7:00": false, "24:00": false} {
		var resp validator.StringResponse
		quietTimeValidator{}.ValidateString(context.Background(), validator.StringRequest{Path: path.Root("quiet_start"), ConfigValue: types.StringValue(value)}, &resp)
		if resp.Diagnostics.HasError() == ok {
			t.Errorf("quiet time %q: accepted = %v, want %v", value, !ok, ok)
		}
	}
}

// ── watchfor_home_alerting ──────────────────────────────────────────────────

func homeRowObject(values map[string]attr.Value) types.Object {
	all := map[string]attr.Value{"enabled": types.BoolNull(), "urgency": types.StringNull(), "contact_group_ids": types.SetNull(types.StringType), "quiet_hours": types.BoolNull()}
	maps.Copy(all, values)
	return types.ObjectValueMust(homeRowAttrTypes, all)
}

func overrideObject(key string, values map[string]attr.Value) attr.Value {
	all := homeCheckOverrideFromAPI(key, client.HomeAlertSetting{}).Attributes()
	maps.Copy(all, values)
	return types.ObjectValueMust(homeCheckOverrideAttrTypes, all)
}

func overrideSet(overrides ...attr.Value) types.Set {
	return types.SetValueMust(homeCheckOverrideType, overrides)
}

// homeAlertingConfig is a configuration of the test home.
func homeAlertingConfig(rows map[string]types.Object, overrides ...attr.Value) homeAlertingModel {
	m := homeAlertingModel{
		ID: types.StringNull(), HomeID: types.StringValue(testHomeID),
		CheckOverrides: overrideSet(overrides...), WithoutOverride: types.SetNull(types.StringType),
	}
	for _, row := range m.rows() {
		*row.value = types.ObjectNull(homeRowAttrTypes)
		if v, ok := rows[row.key]; ok {
			*row.value = v
		}
	}
	return m
}

// homeAlertingPlan is the plan of a configuration at create time: what a
// block leaves out is unknown.
func homeAlertingPlan(config homeAlertingModel) homeAlertingModel {
	plan := config
	plan.ID = types.StringUnknown()
	unknown := map[string]attr.Value{
		"enabled": types.BoolUnknown(), "urgency": types.StringUnknown(), "contact_group_ids": types.SetUnknown(types.StringType), "quiet_hours": types.BoolUnknown(),
	}
	for _, row := range plan.rows() {
		if row.value.IsNull() {
			continue
		}
		values := row.value.Attributes()
		for name, value := range values {
			if value.IsNull() {
				values[name] = unknown[name]
			}
		}
		*row.value = types.ObjectValueMust(homeRowAttrTypes, values)
	}
	return plan
}

func TestHomeAlertingWrite(t *testing.T) {
	t.Parallel()
	f, c := newFakeHomes(t)
	r := &homeAlertingResource{client: c}
	ctx := context.Background()
	critical, warning, yes, no := types.StringValue("critical"), types.StringValue("warning"), types.BoolValue(true), types.BoolValue(false)
	state := homeAlertingConfig(nil)
	write := func(config homeAlertingModel) diag.Diagnostics {
		t.Helper()
		var spy stateSpy
		var diags diag.Diagnostics
		r.write(ctx, homeAlertingPlan(config), config, state.CheckOverrides, &spy, &diags)
		if next, ok := spy.value.(homeAlertingModel); ok {
			state = next
		}
		return diags
	}
	refresh := func() {
		t.Helper()
		alerting, err := c.GetHomeAlerting(ctx, testHomeID)
		if err != nil {
			t.Fatal(err)
		}
		next, diags := homeAlertingFromAPI(ctx, state, alerting, false)
		noErrors(t, diags)
		state = next
	}

	// Rows: only what differs, and only for the blocks there are.
	noErrors(t, write(homeAlertingConfig(map[string]types.Object{
		"safety":        homeRowObject(map[string]attr.Value{"urgency": critical, "enabled": yes}),
		"batteries_low": homeRowObject(map[string]attr.Value{"enabled": no, "contact_group_ids": stringSet(nil)}),
	})))
	f.expectWrites(t, `PATCH /alerting {"rows":[{"row_key":"safety","urgency":"critical"},{"contact_group_ids":[],"enabled":false,"row_key":"batteries_low"}]}`)
	if want := homeRowObject(map[string]attr.Value{"enabled": yes, "urgency": critical, "contact_group_ids": stringSet([]string{groupA}), "quiet_hours": yes}); !state.Safety.Equal(want) {
		t.Errorf("safety = %s, want %s", state.Safety, want)
	}
	if !state.System.IsNull() || state.ID.ValueString() != testHomeID {
		t.Errorf("system = %s, id = %s; want null and the home's ID", state.System, state.ID)
	}

	// An override is added; what the dashboard adds next to it is neither
	// shown nor touched.
	noErrors(t, write(homeAlertingConfig(nil, overrideObject("zigbee", map[string]attr.Value{"urgency": warning, "quiet_hours": no}))))
	f.expectWrites(t, `PATCH /alerting {"overrides":[{"key":"zigbee","quiet_hours":false,"urgency":"warning"}]}`)
	f.overrides["zigbee"]["gone_severity"] = "off"
	f.overrides["smoke_gas_co"] = map[string]any{"enabled": false}
	before := state
	refresh()
	if !state.CheckOverrides.Equal(before.CheckOverrides) {
		t.Errorf("after a change of what is not managed: %s, want %s", state.CheckOverrides, before.CheckOverrides)
	}

	// A field less: the override is cleared and written again without it,
	// with the field nobody here manages.
	urgent := overrideObject("zigbee", map[string]attr.Value{"urgency": critical, "contact_group_ids": stringSet([]string{groupB})})
	noErrors(t, write(homeAlertingConfig(nil, urgent)))
	f.expectWrites(t, `PATCH /alerting {"overrides":[{"clear":true,"key":"zigbee"}]}`,
		`PATCH /alerting {"overrides":[{"contact_group_ids":["`+groupB+`"],"gone_severity":"off","key":"zigbee","urgency":"critical"}]}`)

	// Drift of a managed field shows, and is put back with that field alone.
	f.overrides["zigbee"]["urgency"] = "digest"
	refresh()
	if want := overrideSet(overrideObject("zigbee", map[string]attr.Value{"urgency": types.StringValue("digest"), "contact_group_ids": stringSet([]string{groupB})})); !state.CheckOverrides.Equal(want) {
		t.Errorf("drift: %s, want %s", state.CheckOverrides, want)
	}
	noErrors(t, write(homeAlertingConfig(nil, urgent)))
	f.expectWrites(t, `PATCH /alerting {"overrides":[{"key":"zigbee","urgency":"critical"}]}`)

	// The block goes: its fields follow the row again, the other one stays.
	noErrors(t, write(homeAlertingConfig(nil)))
	f.expectWrites(t, `PATCH /alerting {"overrides":[{"clear":true,"key":"zigbee"}]}`, `PATCH /alerting {"overrides":[{"gone_severity":"off","key":"zigbee"}]}`)

	// checks_without_override clears whatever is there.
	config := homeAlertingConfig(nil)
	config.WithoutOverride = stringSet([]string{"smoke_gas_co", "zigbee", "not_there"})
	noErrors(t, write(config))
	f.expectWrites(t, `PATCH /alerting {"overrides":[{"clear":true,"key":"smoke_gas_co"},{"clear":true,"key":"zigbee"}]}`)
	refresh()
	if !state.WithoutOverride.Equal(config.WithoutOverride) {
		t.Errorf("checks_without_override = %s, want %s", state.WithoutOverride, config.WithoutOverride)
	}
	f.overrides["zigbee"] = map[string]any{"enabled": false}
	refresh()
	if want := stringSet([]string{"smoke_gas_co", "not_there"}); !state.WithoutOverride.Equal(want) {
		t.Errorf("checks_without_override with an override made elsewhere = %s, want %s", state.WithoutOverride, want)
	}

	// Nothing to do, nothing sent.
	delete(f.overrides, "zigbee")
	noErrors(t, write(config))
	f.expectWrites(t)

	// A check the home does not have: refused before anything is sent.
	expectDiagnostic(t, write(homeAlertingConfig(map[string]types.Object{"system": homeRowObject(map[string]attr.Value{"enabled": no})},
		overrideObject("freezer", map[string]attr.Value{"enabled": yes}))), "no check with these keys: freezer")
	f.expectWrites(t)

	// A check that Home Assistant removed drops out of the state.
	noErrors(t, write(homeAlertingConfig(nil, overrideObject("zigbee", map[string]attr.Value{"enabled": no}))))
	f.checks = []string{"smoke_gas_co"}
	refresh()
	if n := len(state.CheckOverrides.Elements()); n != 0 {
		t.Errorf("%d overrides after the check was removed, want 0", n)
	}
}

func TestHomeAlertingMismatches(t *testing.T) {
	t.Parallel()
	enabled, disabled, critical := true, false, "critical"
	want := homeAlertingWant{
		rows:            []client.HomeAlertRow{{RowKey: "safety", HomeAlertSetting: client.HomeAlertSetting{Enabled: &enabled, ContactGroupIDs: []string{groupA}}}},
		overrides:       []homeCheckWant{{key: "zigbee", setting: client.HomeAlertSetting{Urgency: &critical}}},
		withoutOverride: []string{"leak"},
	}
	stored := &client.HomeAlerting{
		Rows:   []client.HomeAlertRow{{RowKey: "safety", HomeAlertSetting: client.HomeAlertSetting{Enabled: &enabled, ContactGroupIDs: []string{}}}},
		Checks: []client.HomeCheckAlerting{{Key: "zigbee"}, {Key: "leak", Override: &client.HomeAlertSetting{Enabled: &disabled}}},
	}
	got := homeAlertingMismatches(want, stored)
	if len(got) != 3 || !strings.HasPrefix(got[0], "`safety`: contact_group_ids") || !strings.HasPrefix(got[1], "`check_override` of \"zigbee\": urgency") || !strings.Contains(got[2], `"leak"`) {
		t.Errorf("mismatches = %q", got)
	}
}

func TestHomeAlertingValidation(t *testing.T) {
	t.Parallel()
	enabled := map[string]attr.Value{"enabled": types.BoolValue(true)}
	contradicted := homeAlertingConfig(nil, overrideObject("zigbee", enabled))
	contradicted.WithoutOverride = stringSet([]string{"zigbee"})
	for name, tc := range map[string]struct {
		config homeAlertingModel
		want   string
	}{
		"valid":        {homeAlertingConfig(nil, overrideObject("zigbee", enabled), overrideObject("leak", enabled)), ""},
		"unknown":      {homeAlertingConfig(nil, overrideObject("zigbee", map[string]attr.Value{"contact_group_ids": types.SetUnknown(types.StringType)})), ""},
		"twice":        {homeAlertingConfig(nil, overrideObject("zigbee", enabled), overrideObject("zigbee", map[string]attr.Value{"enabled": types.BoolValue(false)})), "Several overrides of one check"},
		"empty":        {homeAlertingConfig(nil, overrideObject("zigbee", nil)), "Empty override"},
		"contradicted": {contradicted, "Conflicting settings of one check"},
	} {
		diags := validateResource(t, &homeAlertingResource{}, &tc.config)
		if tc.want != "" {
			expectDiagnostic(t, diags, tc.want)
		} else if diags.HasError() {
			t.Errorf("%s: %v", name, diags)
		}
	}

	for refused, object := range map[bool]types.Object{
		true:  homeRowObject(nil),
		false: homeRowObject(map[string]attr.Value{"contact_group_ids": types.SetUnknown(types.StringType)}),
	} {
		var resp validator.ObjectResponse
		notEmptyBlock{}.ValidateObject(context.Background(), validator.ObjectRequest{Path: path.Root("safety"), ConfigValue: object}, &resp)
		if resp.Diagnostics.HasError() != refused {
			t.Errorf("block %s: refused = %v, want %v", object, resp.Diagnostics.HasError(), refused)
		}
	}
}

// Removing a row block shows as a deletion in the plan; the warning says
// that nothing is deleted.
func TestHomeAlertingWarnsAboutDroppedRows(t *testing.T) {
	t.Parallel()
	r := &homeAlertingResource{}
	ctx := context.Background()
	s := schemaOf(r)
	row := homeRowObject(map[string]attr.Value{"enabled": types.BoolValue(true)})
	planned := func(m homeAlertingModel) tfsdk.Plan {
		plan := tfsdk.Plan{Schema: s, Raw: nullOf(s)}
		noErrors(t, plan.Set(ctx, &m))
		return plan
	}
	both := planned(homeAlertingConfig(map[string]types.Object{"safety": row, "system": row}))
	one := planned(homeAlertingConfig(map[string]types.Object{"safety": row}))
	modify := func(plan tfsdk.Plan) diag.Diagnostics {
		resp := resource.ModifyPlanResponse{Plan: plan}
		r.ModifyPlan(ctx, resource.ModifyPlanRequest{State: tfsdk.State(both), Plan: plan}, &resp)
		return resp.Diagnostics
	}
	if got := modify(one); len(got) != 1 || got.HasError() || !strings.Contains(got[0].Detail(), "for: `system`.") {
		t.Errorf("diagnostics = %v, want one warning about the system row", got)
	}
	if got := modify(both); len(got) != 0 {
		t.Errorf("no block removed: %v", got)
	}
	if got := modify(tfsdk.Plan{Schema: s, Raw: nullOf(s)}); len(got) != 0 {
		t.Errorf("destroy: %v", got)
	}
}

// ── Read, import, destroy, data source ──────────────────────────────────────

func TestHomeReadImportAndDelete(t *testing.T) {
	t.Parallel()
	f, c := newFakeHomes(t)
	f.overrides["zigbee"] = map[string]any{"enabled": false}
	ctx := context.Background()
	for _, r := range []resource.ResourceWithImportState{&homeSettingsResource{client: c}, &homeAlertingResource{client: c}} {
		s := schemaOf(r)
		empty := tfsdk.State{Schema: s, Raw: nullOf(s)}

		imported := resource.ImportStateResponse{State: empty}
		r.ImportState(ctx, resource.ImportStateRequest{ID: "cabin"}, &imported)
		expectDiagnostic(t, imported.Diagnostics, "by the ID of the home (a UUID). Got: cabin")

		imported = resource.ImportStateResponse{State: empty}
		r.ImportState(ctx, resource.ImportStateRequest{ID: testHomeID}, &imported)
		noErrors(t, imported.Diagnostics)
		read := func() resource.ReadResponse {
			resp := resource.ReadResponse{State: imported.State}
			r.Read(ctx, resource.ReadRequest{State: imported.State}, &resp)
			return resp
		}
		resp := read()
		noErrors(t, resp.Diagnostics)
		switch r.(type) {
		case *homeSettingsResource:
			var got homeSettingsModel
			noErrors(t, resp.State.Get(ctx, &got))
			if got.Name.ValueString() != "Cabin" || got.QuietStart.IsNull() || got.Paused.IsNull() || got.ID.ValueString() != testHomeID {
				t.Errorf("imported settings = %+v, want every setting", got)
			}
		case *homeAlertingResource:
			var got homeAlertingModel
			noErrors(t, resp.State.Get(ctx, &got))
			for _, row := range got.rows() {
				if row.value.IsNull() {
					t.Errorf("the import left out the row %s", row.key)
				}
			}
			if want := overrideSet(overrideObject("zigbee", map[string]attr.Value{"enabled": types.BoolValue(false)})); !got.CheckOverrides.Equal(want) {
				t.Errorf("imported overrides = %s, want %s", got.CheckOverrides, want)
			}
			if !got.WithoutOverride.IsNull() {
				t.Errorf("checks_without_override = %s after an import, want null", got.WithoutOverride)
			}
		}

		// Destroying changes nothing, and says so.
		deleted := resource.DeleteResponse{State: resp.State}
		r.Delete(ctx, resource.DeleteRequest{State: resp.State}, &deleted)
		if len(deleted.Diagnostics) != 1 || deleted.Diagnostics.HasError() || !strings.Contains(deleted.Diagnostics[0].Summary(), "unchanged") {
			t.Errorf("destroy: %v, want one warning", deleted.Diagnostics)
		}

		// Homes not offered is not a deleted home: the state stays.
		f.unavailable = true
		resp = read()
		expectDiagnostic(t, resp.Diagnostics, "does not offer homes")
		if resp.State.Raw.IsNull() {
			t.Error("the resource left the state although only the feature is unavailable")
		}
		f.unavailable = false

		home := f.home
		f.home = nil
		resp = read()
		noErrors(t, resp.Diagnostics)
		if !resp.State.Raw.IsNull() {
			t.Error("the home is deleted, the resource is still in the state")
		}
		f.home = home
	}
	f.expectWrites(t)
}

func TestHomeDataSourceRead(t *testing.T) {
	t.Parallel()
	f, c := newFakeHomes(t)
	ctx := context.Background()
	d := &homeDataSource{client: c}
	var s datasource.SchemaResponse
	d.Schema(ctx, datasource.SchemaRequest{}, &s)
	read := func(argument, value string) (homeDataModel, diag.Diagnostics) {
		state := tfsdk.State{Schema: s.Schema, Raw: tftypes.NewValue(s.Schema.Type().TerraformType(ctx), nil)}
		noErrors(t, state.SetAttribute(ctx, path.Root(argument), value))
		resp := datasource.ReadResponse{State: state}
		d.Read(ctx, datasource.ReadRequest{Config: tfsdk.Config(state)}, &resp)
		var out homeDataModel
		if !resp.Diagnostics.HasError() {
			noErrors(t, resp.State.Get(ctx, &out))
		}
		return out, resp.Diagnostics
	}
	for argument, value := range map[string]string{"id": testHomeID, "name": "Cabin"} {
		got, diags := read(argument, value)
		noErrors(t, diags)
		if got.ID.ValueString() != testHomeID || got.Name.ValueString() != "Cabin" || !got.QuietStart.IsNull() || !got.LastReportAt.IsNull() {
			t.Errorf("home by %s = %+v", argument, got)
		}
		if len(got.Checks) != 2 || got.Checks[0].Key.ValueString() != "smoke_gas_co" || got.Checks[1].Key.ValueString() != "zigbee" {
			t.Errorf("checks by %s = %+v, want both, sorted by key", argument, got.Checks)
		}
	}
	_, diags := read("name", "cabin")
	expectDiagnostic(t, diags, `No home of this organization is named "cabin"`)
	f.home = nil
	_, diags = read("id", testHomeID)
	expectDiagnostic(t, diags, "no home with the ID "+testHomeID)
}

// The API takes slugs of external services up to 200 characters.
func TestServiceSlugLength(t *testing.T) {
	t.Parallel()
	var s datasource.SchemaResponse
	newThirdPartyServiceDataSource().Schema(context.Background(), datasource.SchemaRequest{}, &s)
	block, ok := schemaOf(newStatusPageComponentResource()).Blocks["third_party"].(schema.SingleNestedBlock)
	if !ok {
		t.Fatal("watchfor_status_page_component has no third_party block")
	}
	for where, attribute := range map[string]any{"data source": s.Schema.Attributes["slug"], "component": block.Attributes["service_slug"]} {
		withValidators, ok := attribute.(interface{ StringValidators() []validator.String })
		if !ok {
			t.Fatalf("%s: no string validators", where)
		}
		for length, accepted := range map[int]bool{1: true, 61: true, 200: true, 201: false} {
			var resp validator.StringResponse
			for _, v := range withValidators.StringValidators() {
				v.ValidateString(context.Background(), validator.StringRequest{Path: path.Root("slug"), ConfigValue: types.StringValue(strings.Repeat("a", length))}, &resp)
			}
			if resp.Diagnostics.HasError() == accepted {
				t.Errorf("%s: a slug of %d characters: accepted = %v, want %v", where, length, !accepted, accepted)
			}
		}
	}
}
