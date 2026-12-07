package monitortype

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/secret"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/settings"
)

// object builds a settings object of a type with the given attributes set
// and every other attribute null.
func object(t *testing.T, mt Type, set map[string]attr.Value) types.Object {
	t.Helper()
	attrTypes := mt.AttrTypes()
	values := make(map[string]attr.Value, len(attrTypes))
	for name, typ := range attrTypes {
		v, ok := set[name]
		if !ok {
			values[name] = nullValue(t, typ)
			continue
		}
		values[name] = v
	}
	for name := range set {
		if _, ok := attrTypes[name]; !ok {
			t.Fatalf("%s has no attribute %q", mt.Name, name)
		}
	}
	obj, diags := types.ObjectValue(attrTypes, values)
	if diags.HasError() {
		t.Fatalf("building a %s object: %v", mt.Name, diags)
	}
	return obj
}

func nullValue(t *testing.T, typ attr.Type) attr.Value {
	t.Helper()
	switch v := typ.(type) {
	case types.ObjectType:
		return types.ObjectNull(v.AttrTypes)
	case types.ListType:
		return types.ListNull(v.ElemType)
	case types.SetType:
		return types.SetNull(v.ElemType)
	case types.MapType:
		return types.MapNull(v.ElemType)
	}
	switch typ {
	case types.StringType:
		return types.StringNull()
	case types.BoolType:
		return types.BoolNull()
	case types.Int64Type:
		return types.Int64Null()
	case types.Float64Type:
		return types.Float64Null()
	}
	t.Fatalf("no null value for %s", typ)
	return nil
}

var headerType = map[string]attr.Type{"key": types.StringType, "value": types.StringType, "value_wo": types.StringType, "value_wo_version": types.Int64Type}

func header(key, value string) attr.Value {
	return types.ObjectValueMust(headerType, map[string]attr.Value{
		"key": types.StringValue(key), "value": types.StringValue(value), "value_wo": types.StringNull(), "value_wo_version": types.Int64Null(),
	})
}

// woHeader is a header whose value is in the write-only form: wo is the
// value in the configuration, "" in a plan or state (where it is null).
func woHeader(key, wo string, version int64) attr.Value {
	value := types.StringNull()
	if wo != "" {
		value = types.StringValue(wo)
	}
	return types.ObjectValueMust(headerType, map[string]attr.Value{
		"key": types.StringValue(key), "value": types.StringNull(), "value_wo": value, "value_wo_version": types.Int64Value(version),
	})
}

func headers(rows ...attr.Value) attr.Value {
	return types.ListValueMust(types.ObjectType{AttrTypes: headerType}, rows)
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	out, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func decode(t *testing.T, raw string) map[string]any {
	t.Helper()
	cfg, err := DecodeConfig(json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func httpType(t *testing.T) Type {
	t.Helper()
	mt, ok := Lookup("http")
	if !ok {
		t.Fatal("http has no settings")
	}
	return mt
}

func TestExpandSendsOnlyWhatIsSet(t *testing.T) {
	t.Parallel()
	mt := httpType(t)
	plan := object(t, mt, map[string]attr.Value{
		"method":               types.StringValue("POST"),
		"timeout_seconds":      types.Float64Value(10),
		"follow_redirects":     types.BoolValue(false),
		"expiry_reminder_days": types.SetValueMust(types.Int64Type, []attr.Value{types.Int64Value(14), types.Int64Value(3)}),
		"request_headers":      headers(header("Accept", "text/html"), header("X-Probe", "1")),
		"auth_password":        types.StringValue("stored-secret"),
	})
	config := object(t, mt, map[string]attr.Value{
		"bearer_token_wo":         types.StringValue("write-only-secret"),
		"bearer_token_wo_version": types.Int64Value(1),
	})

	got := mustJSON(t, mt.Expand(plan, config))
	want := `{"authPassword":"stored-secret","bearerToken":"write-only-secret","expiryReminderDays":[3,14],"followRedirects":false,"method":"POST",` +
		`"requestHeaders":[{"key":"Accept","value":"text/html"},{"key":"X-Probe","value":"1"}],"timeoutSeconds":10}`
	if got != want {
		t.Errorf("Expand:\n got %s\nwant %s", got, want)
	}

	// No settings object: nothing to send.
	if got := mt.Expand(types.ObjectNull(mt.AttrTypes()), types.ObjectNull(mt.AttrTypes())); len(got) != 0 {
		t.Errorf("Expand of a null object = %v", got)
	}
}

func TestExpandChanges(t *testing.T) {
	t.Parallel()
	mt := httpType(t)
	prior := object(t, mt, map[string]attr.Value{
		"method":           types.StringValue("GET"),
		"timeout_seconds":  types.Float64Value(10),
		"follow_redirects": types.BoolValue(false),
		"auth_password":    types.StringValue("secret"),
	})
	null := types.ObjectNull(mt.AttrTypes())

	t.Run("nothing changed", func(t *testing.T) {
		if got := mt.ExpandChanges(prior, prior, null, false); len(got) != 0 {
			t.Errorf("an unchanged object produced %v", got)
		}
	})

	t.Run("changed, added and removed attributes", func(t *testing.T) {
		plan := object(t, mt, map[string]attr.Value{
			"method":          types.StringValue("GET"),    // unchanged: not sent
			"timeout_seconds": types.Float64Value(20),      // changed
			"ip_version":      types.StringValue("ip6"),    // added
			"auth_password":   types.StringValue("secret"), // unchanged, but resent with the change
			// follow_redirects removed: null resets it
		})
		got := mustJSON(t, mt.ExpandChanges(prior, plan, null, false))
		want := `{"authPassword":"secret","followRedirects":null,"ipVersion":"ip6","timeoutSeconds":20}`
		if got != want {
			t.Errorf("got %s\nwant %s", got, want)
		}
	})

	t.Run("a secret alone", func(t *testing.T) {
		plan := object(t, mt, map[string]attr.Value{
			"method":           types.StringValue("GET"),
			"timeout_seconds":  types.Float64Value(10),
			"follow_redirects": types.BoolValue(false),
			"auth_password":    types.StringValue("rotated"),
		})
		if got := mustJSON(t, mt.ExpandChanges(prior, plan, null, false)); got != `{"authPassword":"rotated"}` {
			t.Errorf("got %s", got)
		}
	})

	t.Run("a changed secret resends the others", func(t *testing.T) {
		before := object(t, mt, map[string]attr.Value{"auth_password": types.StringValue("secret"), "bearer_token": types.StringValue("token")})
		after := object(t, mt, map[string]attr.Value{"auth_password": types.StringValue("rotated"), "bearer_token": types.StringValue("token")})
		if got := mustJSON(t, mt.ExpandChanges(before, after, null, false)); got != `{"authPassword":"rotated","bearerToken":"token"}` {
			t.Errorf("got %s", got)
		}
		if got := mt.ExpandChanges(before, before, null, false); len(got) != 0 {
			t.Errorf("unchanged secrets sent %v", got)
		}
	})

	t.Run("a new target resends the credential", func(t *testing.T) {
		if got := mustJSON(t, mt.ExpandChanges(prior, prior, null, true)); got != `{"authPassword":"secret"}` {
			t.Errorf("got %s", got)
		}
	})

	t.Run("the settings object removed", func(t *testing.T) {
		got := mustJSON(t, mt.ExpandChanges(prior, null, null, false))
		want := `{"authPassword":null,"followRedirects":null,"method":null,"timeoutSeconds":null}`
		if got != want {
			t.Errorf("got %s\nwant %s", got, want)
		}
	})

	t.Run("write-only version bump", func(t *testing.T) {
		before := object(t, mt, map[string]attr.Value{"bearer_token_wo_version": types.Int64Value(1)})
		after := object(t, mt, map[string]attr.Value{"bearer_token_wo_version": types.Int64Value(2)})
		config := object(t, mt, map[string]attr.Value{"bearer_token_wo": types.StringValue("new"), "bearer_token_wo_version": types.Int64Value(2)})
		if got := mustJSON(t, mt.ExpandChanges(before, after, config, false)); got != `{"bearerToken":"new"}` {
			t.Errorf("got %s", got)
		}
		// Same version: the value in the configuration is not sent.
		if got := mt.ExpandChanges(before, before, config, false); len(got) != 0 {
			t.Errorf("an unchanged version sent %v", got)
		}
	})
}

func TestFlattenFollowsTheConfiguration(t *testing.T) {
	t.Parallel()
	mt := httpType(t)
	server := decode(t, `{
		"method": "GET", "authType": "none", "ipVersion": "any", "timeoutSeconds": 30, "followRedirects": true,
		"authPassword": "[redacted]", "requestBody": "[redacted]",
		"requestHeaders": [{"key": "Accept", "value": "text/html"}, {"key": "Authorization", "value": "[redacted]"}],
		"expiryReminderDays": [3, 14], "notificationGroupIds": ["g1"], "somethingNew": {"a": 1}
	}`)

	prior := object(t, mt, map[string]attr.Value{
		"method":               types.StringValue("POST"), // drifted on the server
		"timeout_seconds":      types.Float64Value(30),
		"request_body":         types.StringValue(`{"ping":true}`),
		"request_headers":      headers(header("Accept", "text/html"), header("Authorization", "Bearer abc")),
		"expiry_reminder_days": types.SetValueMust(types.Int64Type, []attr.Value{types.Int64Value(14), types.Int64Value(3)}),
		"auth_password":        types.StringValue("secret"),
		"keyword_value":        types.StringValue("hello"), // set, but the server has no such key
	})
	got := mt.Flatten(prior, server, false)
	attrs := got.Attributes()

	if v := attrs["method"].(types.String).ValueString(); v != "GET" {
		t.Errorf("method = %q, want the server's GET", v)
	}
	if !attrs["timeout_seconds"].Equal(types.Float64Value(30)) {
		t.Errorf("timeout_seconds = %s", attrs["timeout_seconds"])
	}
	// Not set in the configuration: not tracked, whatever the server has.
	for _, name := range []string{"auth_type", "ip_version", "follow_redirects"} {
		if !attrs[name].IsNull() {
			t.Errorf("%s = %s, want null: the configuration does not set it", name, attrs[name])
		}
	}
	// Masked on read: the configuration's value is kept.
	if v := attrs["request_body"].(types.String).ValueString(); v != `{"ping":true}` {
		t.Errorf("request_body = %q", v)
	}
	if !attrs["request_headers"].Equal(prior.Attributes()["request_headers"]) {
		t.Errorf("request_headers = %s", attrs["request_headers"])
	}
	// Sets do not care about order.
	if !attrs["expiry_reminder_days"].Equal(prior.Attributes()["expiry_reminder_days"]) {
		t.Errorf("expiry_reminder_days = %s", attrs["expiry_reminder_days"])
	}
	// Secrets are never read.
	if v := attrs["auth_password"].(types.String).ValueString(); v != "secret" {
		t.Errorf("auth_password = %q, want the prior value", v)
	}
	if !attrs[secret.WriteOnlyName("auth_password")].IsNull() {
		t.Error("the write-only attribute is not null")
	}
	// Set in the configuration and gone on the server: null, a difference.
	if !attrs["keyword_value"].IsNull() {
		t.Errorf("keyword_value = %s, want null", attrs["keyword_value"])
	}

	if problems := mt.Mismatches(prior, got); len(problems) != 2 {
		t.Errorf("Mismatches = %v, want method and keyword_value", problems)
	}
	if problems := mt.Mismatches(got, got); len(problems) != 0 {
		t.Errorf("an object mismatches itself: %v", problems)
	}

	// A null settings object stays null.
	if out := mt.Flatten(types.ObjectNull(mt.AttrTypes()), server, false); !out.IsNull() {
		t.Errorf("a null object was filled: %s", out)
	}
}

func TestFlattenOnImportReadsWhatDiffersFromTheDefaults(t *testing.T) {
	t.Parallel()
	mt := httpType(t)
	server := decode(t, `{
		"method": "GET", "authType": "basic", "authUsername": "", "timeoutSeconds": 12.5, "followRedirects": true,
		"authPassword": "[redacted]", "requestBody": "[redacted]",
		"requestHeaders": [{"key": "Authorization", "value": "[redacted]"}],
		"notificationGroupIds": ["g1"], "pingToken": "server-only"
	}`)
	got := mt.Flatten(types.ObjectNull(mt.AttrTypes()), server, true)
	if got.IsNull() {
		t.Fatal("import produced no settings object")
	}
	attrs := got.Attributes()
	// GET and followRedirects true are the server's defaults: not imported.
	// A configuration that leaves them out has no difference after the
	// import, and the generated configuration lists what was changed.
	if !attrs["method"].IsNull() || !attrs["follow_redirects"].IsNull() {
		t.Errorf("method = %s, follow_redirects = %s: a default was imported", attrs["method"], attrs["follow_redirects"])
	}
	if v := attrs["auth_type"].(types.String).ValueString(); v != "basic" {
		t.Errorf("auth_type = %q", v)
	}
	if !attrs["timeout_seconds"].Equal(types.Float64Value(12.5)) {
		t.Errorf("timeout_seconds = %s", attrs["timeout_seconds"])
	}
	// Credentials are not imported; not even their mask.
	if !attrs["auth_password"].IsNull() || !attrs["auth_password_wo"].IsNull() || !attrs["auth_password_wo_version"].IsNull() {
		t.Error("a secret attribute was filled on import")
	}
	// The request body is a credential to the provider: never read back,
	// not even its mask.
	if !attrs["request_body"].IsNull() || !attrs["request_body_wo"].IsNull() {
		t.Errorf("request_body = %s, want null", attrs["request_body"])
	}
	want := headers(header("Authorization", secret.Mask))
	if !attrs["request_headers"].Equal(want) {
		t.Errorf("request_headers = %s", attrs["request_headers"])
	}
	// "" on the server is "not set": it must not become a value that the
	// attribute's own validation refuses.
	if !attrs["auth_username"].IsNull() {
		t.Errorf("auth_username = %s, want null for an empty string", attrs["auth_username"])
	}

	// What import produces can be sent back unchanged: nothing to do.
	if changes := mt.ExpandChanges(got, got, types.ObjectNull(mt.AttrTypes()), false); len(changes) != 0 {
		t.Errorf("an imported object produced changes: %v", changes)
	}

	// A type whose config holds none of its own keys imports as null.
	if out := mt.Flatten(types.ObjectNull(mt.AttrTypes()), decode(t, `{"notificationGroupIds": []}`), true); !out.IsNull() {
		t.Errorf("an empty config imported as %s", out)
	}
}

// Nested objects, maps and tolerant decoding, on the types that have them.
func TestNestedKinds(t *testing.T) {
	t.Parallel()
	seo, _ := Lookup("seo")
	server := decode(t, `{
		"pages": ["https://a.example/", "https://a.example/x"],
		"defaults": {"indexable": true, "canonical": "self", "status": 200},
		"expect": {"https://a.example/x": {"indexable": false}},
		"track": ["title", "canonical"]
	}`)
	imported := seo.Flatten(types.ObjectNull(seo.AttrTypes()), server, true)
	got := mustJSON(t, seo.Expand(imported, types.ObjectNull(seo.AttrTypes())))
	want := `{"defaults":{"canonical":"self","indexable":true,"status":200},"expect":{"https://a.example/x":{"indexable":false}},` +
		`"pages":["https://a.example/","https://a.example/x"],"track":["canonical","title"]}`
	if got != want {
		t.Errorf("seo round trip:\n got %s\nwant %s", got, want)
	}

	integrity, _ := Lookup("integrity")
	imported = integrity.Flatten(types.ObjectNull(integrity.AttrTypes()), decode(t, `{"pageThresholds": {"https://a.example/": 10.5}, "autoAcceptAfterHours": 24}`), true)
	if got := mustJSON(t, integrity.Expand(imported, types.ObjectNull(integrity.AttrTypes()))); got != `{"autoAcceptAfterHours":24,"pageThresholds":{"https://a.example/":10.5}}` {
		t.Errorf("integrity round trip: %s", got)
	}

	// Values of an unexpected JSON type never fail a read: they are null.
	http := httpType(t)
	weird := decode(t, `{"method": 7, "timeoutSeconds": "soon", "followRedirects": "yes", "requestHeaders": {"not": "a list"}, "expiryReminderDays": [1, "two", 3.5]}`)
	out := http.Flatten(types.ObjectNull(http.AttrTypes()), weird, true).Attributes()
	if v := out["method"].(types.String).ValueString(); v != "7" {
		t.Errorf("a number in a string field = %q, want it as text", v)
	}
	for _, name := range []string{"timeout_seconds", "follow_redirects", "request_headers"} {
		if !out[name].IsNull() {
			t.Errorf("%s = %s, want null for a value of the wrong type", name, out[name])
		}
	}
	if !out["expiry_reminder_days"].Equal(types.SetValueMust(types.Int64Type, []attr.Value{types.Int64Value(1)})) {
		t.Errorf("expiry_reminder_days = %s, want only the whole number", out["expiry_reminder_days"])
	}
}

func TestDecodeConfig(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"", "null", "  "} {
		cfg, err := DecodeConfig(json.RawMessage(raw))
		if err != nil || cfg == nil || len(cfg) != 0 {
			t.Errorf("DecodeConfig(%q) = %v, %v", raw, cfg, err)
		}
	}
	cfg, err := DecodeConfig(json.RawMessage(`{"n": 12345678901234567890, "f": 1.5}`))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg["n"], json.Number("12345678901234567890")) {
		t.Errorf("a large number lost precision: %v", cfg["n"])
	}
	if _, err := DecodeConfig(json.RawMessage(`[1]`)); err == nil {
		t.Error("an array was accepted as a config object")
	}
}

// A value at the server's default is recognized in every JSON form the API
// can send it in.
func TestImportSkipsDefaultsInEveryForm(t *testing.T) {
	t.Parallel()
	mt := httpType(t)
	for _, raw := range []string{`{"timeoutSeconds": 30}`, `{"timeoutSeconds": 30.0}`, `{"followRedirects": true}`, `{"method": "GET"}`, `{"requestHeaders": []}`} {
		if got := mt.Flatten(types.ObjectNull(mt.AttrTypes()), decode(t, raw), true); !got.IsNull() {
			t.Errorf("%s: imported %s, want nothing (all defaults)", raw, got)
		}
	}
	for _, raw := range []string{`{"timeoutSeconds": 31}`, `{"followRedirects": false}`, `{"method": "get"}`} {
		if got := mt.Flatten(types.ObjectNull(mt.AttrTypes()), decode(t, raw), true); got.IsNull() {
			t.Errorf("%s: nothing imported, want the value that differs from the default", raw)
		}
	}
}

// A sensitive value is never shown in a mismatch message, also not inside a
// list of objects; a secret is not compared at all.
func TestMismatchesHideSensitiveValues(t *testing.T) {
	t.Parallel()
	mt := settings.Type{Name: "x", Fields: []settings.Field{
		{Attr: "token", Key: "token", Kind: settings.KindString, Sensitive: true},
		{Attr: "headers", Key: "headers", Kind: settings.KindObjectList, Fields: []settings.Field{
			{Attr: "key", Key: "key", Kind: settings.KindString, Required: true},
			{Attr: "value", Key: "value", Kind: settings.KindString, Required: true, Sensitive: true},
		}},
		{Attr: "password", Key: "password", Kind: settings.KindString, Secret: true},
	}}
	attrs := mt.AttrTypes()
	headerType := attrs["headers"].(types.ListType).ElemType.(types.ObjectType)
	with := func(token, value, password string) types.Object {
		values := map[string]attr.Value{}
		for name, typ := range attrs {
			values[name] = nullValue(t, typ)
		}
		values["token"] = types.StringValue(token)
		values["headers"] = types.ListValueMust(headerType, []attr.Value{types.ObjectValueMust(headerType.AttrTypes, map[string]attr.Value{
			"key": types.StringValue("X-Token"), "value": types.StringValue(value),
		})})
		values["password"] = types.StringValue(password)
		return types.ObjectValueMust(attrs, values)
	}
	got := mt.Mismatches(with("secret-1", "secret-2", "secret-3"), with("secret-4", "secret-5", "secret-6"))
	if len(got) != 2 {
		t.Fatalf("mismatches = %v, want two (token and headers)", got)
	}
	for _, line := range got {
		if strings.Contains(line, "secret-") {
			t.Errorf("a sensitive value is in the message: %s", line)
		}
	}
}

// A header value in the write-only form is sent from the configuration
// whenever the header list is sent, and never read back: the state keeps
// the value null and the version.
func TestWriteOnlyHeaderValue(t *testing.T) {
	t.Parallel()
	mt := httpType(t)
	build := func(rows attr.Value) types.Object {
		return object(t, mt, map[string]attr.Value{"request_headers": rows})
	}
	config := build(headers(header("Accept", "text/html"), woHeader("Authorization", "Bearer abc", 1)))
	plan := build(headers(header("Accept", "text/html"), woHeader("Authorization", "", 1)))

	sent := mt.Expand(plan, config)
	want := `[{"key":"Accept","value":"text/html"},{"key":"Authorization","value":"Bearer abc"}]`
	if got := mustJSON(t, sent["requestHeaders"]); got != want {
		t.Errorf("create sent %s, want %s", got, want)
	}

	// Nothing changed: nothing is sent. A new version sends the list again.
	if got := mt.ExpandChanges(plan, plan, config, false); len(got) != 0 {
		t.Errorf("unchanged headers sent %v", got)
	}
	rotated := build(headers(header("Accept", "text/html"), woHeader("Authorization", "", 2)))
	if got := mustJSON(t, mt.ExpandChanges(plan, rotated, config, false)["requestHeaders"]); got != want {
		t.Errorf("a new version sent %s, want %s", got, want)
	}

	// The API masks the credential; the state keeps null and the version.
	server := map[string]any{"requestHeaders": []any{
		map[string]any{"key": "Accept", "value": "text/html"},
		map[string]any{"key": "Authorization", "value": "[redacted]"},
	}}
	if got := mt.Flatten(plan, server, false); !got.Attributes()["request_headers"].Equal(plan.Attributes()["request_headers"]) {
		t.Errorf("refresh: request_headers = %s, want %s", got.Attributes()["request_headers"], plan.Attributes()["request_headers"])
	}
}
