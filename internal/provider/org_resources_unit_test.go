package provider

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework-timetypes/timetypes"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// Unit tests of the organization-level resources: what their model
// functions decide, without Terraform or the API.

func TestSameInstant(t *testing.T) {
	t.Parallel()
	tests := []struct {
		a, b string
		want bool
	}{
		{"2027-03-01T22:00:00Z", "2027-03-01T22:00:00.000Z", true},
		{"2027-03-01T22:00:00Z", "2027-03-02T00:00:00+02:00", true},
		{"2027-03-01T22:00:00Z", "2027-03-01T22:00:01Z", false},
		{"2027-03-01T22:00:00Z", "2027-03-01T22:00:00+02:00", false},
		{"2027-03-01T22:00:00Z", "not a time", false},
		{"", "", false},
	}
	for _, tc := range tests {
		if got := sameInstant(tc.a, tc.b); got != tc.want {
			t.Errorf("sameInstant(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestInstantFromAPI(t *testing.T) {
	t.Parallel()
	api := "2027-03-01T22:00:00.000Z"
	configured := timetypes.NewRFC3339ValueMust("2027-03-02T00:00:00+02:00")

	// The same moment keeps the spelling of the configuration.
	if got := instantFromAPI(&api, configured); !got.Equal(configured) {
		t.Errorf("same moment: got %s, want the configured spelling", got)
	}
	// Another moment, or no prior value: exactly what the API wrote.
	other := timetypes.NewRFC3339ValueMust("2027-03-05T00:00:00Z")
	for _, prior := range []timetypes.RFC3339{other, timetypes.NewRFC3339Null(), timetypes.NewRFC3339Unknown()} {
		if got := instantFromAPI(&api, prior); got.ValueString() != api {
			t.Errorf("prior %s: got %s, want %s", prior, got, api)
		}
	}
	// Nothing, or something that is no timestamp, is null.
	bad := "soon"
	if got := instantFromAPI(nil, configured); !got.IsNull() {
		t.Errorf("no value: got %s, want null", got)
	}
	if got := instantFromAPI(&bad, configured); !got.IsNull() {
		t.Errorf("an invalid value: got %s, want null", got)
	}
}

func TestOptionalChanges(t *testing.T) {
	t.Parallel()
	str, null := types.StringValue, types.StringNull()
	if c := stringChange(str("a"), str("a")); !c.IsZero() {
		t.Error("an unchanged string must be omitted")
	}
	if c := stringChange(null, null); !c.IsZero() {
		t.Error("a string that was never set must be omitted")
	}
	if got, _ := stringChange(null, str("a")).MarshalJSON(); string(got) != "null" {
		t.Errorf("a removed string = %s, want null", got)
	}
	if got, _ := stringChange(str("b"), str("a")).MarshalJSON(); string(got) != `"b"` {
		t.Errorf("a changed string = %s", got)
	}
	if c := stringChange(types.StringUnknown(), str("a")); !c.IsZero() {
		t.Error("an unknown string must be omitted")
	}

	none, empty, one, two := types.SetNull(types.StringType), stringSet(nil), stringSet([]string{"a"}), stringSet([]string{"b", "a"})
	if c := setChange(one, one); !c.IsZero() {
		t.Error("an unchanged set must be omitted")
	}
	if c := setChange(none, empty); !c.IsZero() {
		t.Error("removing a set that is already empty must be omitted")
	}
	if got, _ := setChange(none, one).MarshalJSON(); string(got) != "[]" {
		t.Errorf("a removed set = %s, want []", got)
	}
	if got, _ := setChange(empty, one).MarshalJSON(); string(got) != "[]" {
		t.Errorf("a set changed to empty = %s, want []", got)
	}
	if got, _ := setChange(two, one).MarshalJSON(); string(got) != `["a","b"]` {
		t.Errorf("a changed set = %s, want it sorted", got)
	}

	// `[]` from the API is null, unless the configuration writes `[]`.
	if got := setFromAPI(nil, none, false); !got.IsNull() {
		t.Errorf("nothing, not configured: %s, want null", got)
	}
	if got := setFromAPI(nil, empty, false); got.IsNull() || len(got.Elements()) != 0 {
		t.Errorf("nothing, configured as []: %s, want an empty set", got)
	}
	if got := setFromAPI(nil, empty, true); !got.IsNull() {
		t.Errorf("nothing, importing: %s, want null", got)
	}
	if got := setFromAPI([]string{"a"}, none, false); len(got.Elements()) != 1 {
		t.Errorf("one element, not configured: %s, want it in state so that the plan shows it", got)
	}
}

func TestMaintenanceWindowChanges(t *testing.T) {
	t.Parallel()
	have := maintenanceWindowModel{
		Name:            types.StringValue("Upgrade"),
		Description:     types.StringValue("why"),
		StartsAt:        timetypes.NewRFC3339ValueMust("2027-03-01T22:00:00.000Z"),
		DurationMinutes: types.Int64Value(30),
		MonitorIDs:      types.SetNull(types.StringType),
		MonitorTags:     stringSet([]string{"db"}),
		Timezone:        types.StringValue("UTC"),
		SuppressAlerts:  types.BoolValue(true),
		ExcludeFromSLA:  types.BoolValue(true),
		Enabled:         types.BoolValue(true),
		OnDestroy:       types.StringValue(onDestroyDelete),
	}

	// Another spelling of the start and a change of on_destroy alone send
	// nothing.
	want := have
	want.StartsAt = timetypes.NewRFC3339ValueMust("2027-03-02T00:00:00+02:00")
	want.OnDestroy = types.StringValue(onDestroyEnd)
	if patch := maintenanceWindowChanges(want, have); !patch.IsEmpty() {
		t.Errorf("patch = %+v, want nothing", patch)
	}
	// Values left to the server are not sent.
	want.SuppressAlerts, want.ExcludeFromSLA, want.Enabled = types.BoolUnknown(), types.BoolUnknown(), types.BoolUnknown()
	if patch := maintenanceWindowChanges(want, have); !patch.IsEmpty() {
		t.Errorf("patch with unknown values = %+v, want nothing", patch)
	}

	want = have
	want.Description = types.StringNull()
	want.StartsAt = timetypes.NewRFC3339ValueMust("2027-03-01T23:00:00Z")
	want.MonitorTags = types.SetNull(types.StringType)
	want.MonitorIDs = stringSet([]string{"0b0f4a52-4a4c-4d54-9f43-3f0c2f0e7a11"})
	want.Enabled = types.BoolValue(false)
	// What the API cannot change is never in a patch.
	want.Timezone = types.StringValue("Europe/Vilnius")
	patch := maintenanceWindowChanges(want, have)
	if !patch.Name.IsZero() || !patch.DurationMinutes.IsZero() || !patch.SuppressAlerts.IsZero() || !patch.ExcludeFromSLA.IsZero() {
		t.Errorf("unchanged attributes are in the patch: %+v", patch)
	}
	for name, field := range map[string]interface{ MarshalJSON() ([]byte, error) }{
		"description": patch.Description, "startsAt": patch.StartsAt, "monitorTags": patch.MonitorTags,
		"monitorIds": patch.MonitorIDs, "enabled": patch.Enabled,
	} {
		got, _ := field.MarshalJSON()
		wantJSON := map[string]string{
			"description": "null", "startsAt": `"2027-03-01T23:00:00Z"`, "monitorTags": "[]",
			"monitorIds": `["0b0f4a52-4a4c-4d54-9f43-3f0c2f0e7a11"]`, "enabled": "false",
		}[name]
		if string(got) != wantJSON {
			t.Errorf("%s = %s, want %s", name, got, wantJSON)
		}
	}
}

func TestVariablePut(t *testing.T) {
	t.Parallel()
	str, num, flag := types.StringValue, types.Int64Value, types.BoolValue
	noStr, noNum := types.StringNull(), types.Int64Null()
	model := func(secret types.Bool, value types.String, wo types.String, version types.Int64) variableModel {
		return variableModel{Name: str("X"), Secret: secret, Value: value, ValueWO: wo, ValueWOVersion: version}
	}
	// In state and plan the write-only value is always null.
	stored := func(secret types.Bool, value types.String, version types.Int64) variableModel {
		return model(secret, value, noStr, version)
	}

	tests := []struct {
		name                string
		prior, plan, config variableModel
		wantValue           string // "-" means the value is not sent
		wantSecret          string // "-" means the kind is not sent
	}{
		{
			name: "new plain variable, kind left to the server",
			plan: stored(types.BoolUnknown(), str("v"), noNum), config: model(types.BoolNull(), str("v"), noStr, noNum),
			wantValue: "v", wantSecret: "-",
		},
		{
			name: "new secret with a write-only value",
			plan: stored(flag(true), noStr, num(1)), config: model(flag(true), noStr, str("s"), num(1)),
			wantValue: "s", wantSecret: "true",
		},
		{
			name:  "plain value changed",
			prior: stored(flag(false), str("v"), noNum), plan: stored(flag(false), str("v2"), noNum), config: model(types.BoolNull(), str("v2"), noStr, noNum),
			wantValue: "v2", wantSecret: "false",
		},
		{
			name:  "write-only value with the same version: the secret keeps what is stored",
			prior: stored(flag(true), noStr, num(1)), plan: stored(flag(true), noStr, num(1)), config: model(flag(true), noStr, str("other"), num(1)),
			wantValue: "-", wantSecret: "true",
		},
		{
			name:  "version bumped",
			prior: stored(flag(true), noStr, num(1)), plan: stored(flag(true), noStr, num(2)), config: model(flag(true), noStr, str("s2"), num(2)),
			wantValue: "s2", wantSecret: "true",
		},
		{
			name:  "plain to secret: the value goes again although its version is new anyway",
			prior: stored(flag(false), str("v"), noNum), plan: stored(flag(true), noStr, num(1)), config: model(flag(true), noStr, str("s"), num(1)),
			wantValue: "s", wantSecret: "true",
		},
		{
			name:  "secret to plain with the stored attribute unchanged: the API needs the value again",
			prior: stored(flag(true), str("v"), noNum), plan: stored(flag(false), str("v"), noNum), config: model(flag(false), str("v"), noStr, noNum),
			wantValue: "v", wantSecret: "false",
		},
		{
			name:  "kind drifted to plain, write-only version unchanged: the value goes again",
			prior: stored(flag(false), noStr, num(1)), plan: stored(flag(true), noStr, num(1)), config: model(flag(true), noStr, str("s"), num(1)),
			wantValue: "s", wantSecret: "true",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var diags diag.Diagnostics
			body, ok := variablePut(tc.prior, tc.plan, tc.config, &diags)
			if !ok || diags.HasError() {
				t.Fatalf("variablePut failed: %v", diags)
			}
			gotValue, gotSecret := "-", "-"
			if body.Value != nil {
				gotValue = *body.Value
			}
			if body.Secret != nil {
				gotSecret = map[bool]string{true: "true", false: "false"}[*body.Secret]
			}
			if gotValue != tc.wantValue || gotSecret != tc.wantSecret {
				t.Errorf("value = %s, secret = %s; want value = %s, secret = %s", gotValue, gotSecret, tc.wantValue, tc.wantSecret)
			}
		})
	}

	// No value at all cannot be sent.
	var diags diag.Diagnostics
	if _, ok := variablePut(stored(flag(true), str("v"), noNum), stored(flag(true), noStr, noNum), model(flag(true), noStr, noStr, noNum), &diags); ok || !diags.HasError() {
		t.Error("a variable without a value must be refused")
	}
}

func TestVariableFromAPI(t *testing.T) {
	t.Parallel()
	value := "https://example.com"
	plainAPI := &client.Variable{Name: "X", Secret: false, Value: &value}
	secretAPI := &client.Variable{Name: "X", Secret: true}
	prior := variableModel{Name: types.StringValue("X"), Secret: types.BoolValue(true), Value: types.StringValue("kept"), ValueWO: types.StringNull(), ValueWOVersion: types.Int64Null()}

	// A secret is never returned: state keeps the configured value.
	if got := variableFromAPI(prior, secretAPI, false); got.Value.ValueString() != "kept" || !got.Secret.ValueBool() {
		t.Errorf("secret = %+v", got)
	}
	// A plain variable is read back, which is what shows drift.
	if got := variableFromAPI(prior, plainAPI, false); got.Value.ValueString() != value || got.Secret.ValueBool() {
		t.Errorf("plain = %+v", got)
	}
	// A secret given write-only that became plain outside Terraform: the
	// value stays out of state; `secret` shows the drift.
	writeOnly := prior
	writeOnly.Value, writeOnly.ValueWOVersion = types.StringNull(), types.Int64Value(3)
	if got := variableFromAPI(writeOnly, plainAPI, false); !got.Value.IsNull() || got.ValueWOVersion.ValueInt64() != 3 || got.Secret.ValueBool() {
		t.Errorf("write-only secret turned plain = %+v", got)
	}
	// Import: what the API has, and no version.
	if got := variableFromAPI(variableModel{Name: types.StringValue("X")}, plainAPI, true); got.Value.ValueString() != value || !got.ValueWOVersion.IsNull() {
		t.Errorf("imported plain = %+v", got)
	}
	if got := variableFromAPI(variableModel{Name: types.StringValue("X")}, secretAPI, true); !got.Value.IsNull() || !got.ValueWO.IsNull() {
		t.Errorf("imported secret = %+v", got)
	}
	// A differing value is reported without printing either side.
	other := "https://other.example.com"
	problems := variableMismatches(variableModel{Name: types.StringValue("X"), Secret: types.BoolValue(false), Value: types.StringValue(value)},
		&client.Variable{Name: "X", Value: &other})
	if len(problems) != 1 || strings.Contains(problems[0], "example.com") {
		t.Errorf("mismatches = %q, want one that names no value", problems)
	}
}

func TestContactGroupDeleteConflict(t *testing.T) {
	t.Parallel()
	conflict := &client.APIError{StatusCode: http.StatusConflict, Code: client.CodeConflict, Message: "refused", Method: http.MethodDelete, Path: "/contact-groups/x"}
	group := contactGroupModel{ID: types.StringValue("x"), Name: types.StringValue("Ops"), IsDefault: types.BoolValue(false)}

	summary, detail, ok := contactGroupDeleteConflict(group, conflict)
	if !ok || summary != "The contact group is still in use" || !strings.Contains(detail, "force_destroy = true") || !strings.Contains(detail, "refused") {
		t.Errorf("in use: %q / %q / %v", summary, detail, ok)
	}
	group.IsDefault = types.BoolValue(true)
	summary, detail, ok = contactGroupDeleteConflict(group, conflict)
	if !ok || summary != "The default contact group cannot be deleted" || !strings.Contains(detail, "removed") || strings.Contains(detail, "force_destroy") {
		t.Errorf("default group: %q / %q / %v", summary, detail, ok)
	}
	// Anything else is an ordinary API error.
	for _, err := range []error{errors.New("timeout"), &client.APIError{StatusCode: http.StatusForbidden}} {
		if _, _, ok := contactGroupDeleteConflict(group, err); ok {
			t.Errorf("%v was explained as a conflict", err)
		}
	}
}

// A limit that is missing or has another type than expected is null, never
// an error: the set of limits changes with the product.
func TestPlanObjectIsTolerant(t *testing.T) {
	t.Parallel()
	obj := planObject(planLimits, map[string]any{
		"max_monitors":             float64(250),
		"max_contacts":             float64(-1),
		"max_hosts":                "many",       // not a number
		"min_interval_seconds":     float64(1.5), // not whole
		"allow_postmortems":        true,
		"allow_incident_comments":  "yes", // not a boolean
		"allowed_strategies":       []any{"roundrobin", 7, "parallel"},
		"max_monitors_by_type":     map[string]any{"http": float64(10), "dns": "x"},
		"a_limit_added_next_month": float64(1),
	})
	attrs := obj.Attributes()
	if len(attrs) != len(planLimits) {
		t.Fatalf("%d attributes, want %d", len(attrs), len(planLimits))
	}
	check := func(name, want string) {
		t.Helper()
		if got := attrs[name].String(); got != want {
			t.Errorf("%s = %s, want %s", name, got, want)
		}
	}
	check("max_monitors", "250")
	check("max_contacts", "-1")
	check("max_hosts", "<null>")
	check("min_interval_seconds", "<null>")
	check("max_status_pages", "<null>") // missing
	check("allow_postmortems", "true")
	check("allow_incident_comments", "<null>")
	check("allowed_strategies", `["roundrobin","parallel"]`)
	check("max_monitors_by_type", `{"http":10}`)
	check("min_interval_seconds_by_type", "<null>")
}

// Every attribute of the organization-level resources and data sources,
// nested ones included, has a description: it is the documentation.
func TestOrganizationSchemasAreDocumented(t *testing.T) {
	t.Parallel()
	server, err := providerserver.NewProtocol6WithError(New("test")())()
	if err != nil {
		t.Fatal(err)
	}
	resp, err := server.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var walk func(path string, attrs []*tfprotov6.SchemaAttribute)
	walk = func(path string, attrs []*tfprotov6.SchemaAttribute) {
		for _, a := range attrs {
			if a.Description == "" {
				t.Errorf("%s.%s has no description", path, a.Name)
			}
			if a.NestedType != nil {
				walk(path+"."+a.Name, a.NestedType.Attributes)
			}
		}
	}
	for _, name := range []string{"watchfor_contact", "watchfor_contact_group", "watchfor_host", "watchfor_maintenance_window", "watchfor_report_schedule", "watchfor_variable"} {
		schema, ok := resp.ResourceSchemas[name]
		if !ok {
			t.Errorf("resource %s is not registered", name)
			continue
		}
		if schema.Block.Description == "" {
			t.Errorf("resource %s has no description", name)
		}
		walk(name, schema.Block.Attributes)
	}
	for _, name := range []string{"watchfor_contact_group", "watchfor_contact_groups", "watchfor_hosts", "watchfor_organization", "watchfor_plan"} {
		schema, ok := resp.DataSourceSchemas[name]
		if !ok {
			t.Errorf("data source %s is not registered", name)
			continue
		}
		if schema.Block.Description == "" {
			t.Errorf("data source %s has no description", name)
		}
		walk("data."+name, schema.Block.Attributes)
	}

	// What must never be shown in a plan.
	for resourceName, attribute := range map[string]string{"watchfor_host": "token", "watchfor_variable": "value"} {
		for _, a := range resp.ResourceSchemas[resourceName].Block.Attributes {
			if a.Name == attribute && !a.Sensitive {
				t.Errorf("%s.%s is not sensitive", resourceName, attribute)
			}
		}
	}
	for _, a := range resp.ResourceSchemas["watchfor_variable"].Block.Attributes {
		if a.Name == "value_wo" && (!a.WriteOnly || !a.Sensitive) {
			t.Error("watchfor_variable.value_wo must be write-only and sensitive")
		}
	}
}
