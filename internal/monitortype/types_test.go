package monitortype

import (
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/catalog"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/secret"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/settings"
)

var attrName = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)

// The generated table against the catalog it was generated from: every
// writable config key of every type is an attribute (or is one of the two
// known exclusions), names are snake_case and unique, and secrets are the
// catalog's secrets.
func TestGeneratedTableCoversTheCatalog(t *testing.T) {
	t.Parallel()
	cat := catalog.Get()
	excluded := map[string]bool{"grpc.services_baseline": true}

	var withSettings []string
	for _, ct := range cat.Types {
		mt, ok := Lookup(ct.Type)
		if !ok {
			if len(ct.ConfigKeys()) > 0 {
				t.Errorf("type %s has config keys but no settings", ct.Type)
			}
			if !slices.Contains(WithoutSettings, ct.Type) {
				t.Errorf("type %s is neither in Types nor in WithoutSettings", ct.Type)
			}
			continue
		}
		withSettings = append(withSettings, ct.Type)

		keys := map[string]bool{}
		attrs := map[string]bool{}
		for _, f := range mt.Fields {
			if !attrName.MatchString(f.Attr) {
				t.Errorf("%s: attribute name %q is not snake_case", ct.Type, f.Attr)
			}
			if attrs[f.Attr] {
				t.Errorf("%s: attribute %q is defined twice", ct.Type, f.Attr)
			}
			attrs[f.Attr], keys[f.Key] = true, true
			cf, ok := ct.Field(f.Key)
			if !ok && f.Pending {
				continue // accepted by the API, not in its catalog yet
			}
			if !ok {
				t.Errorf("%s: attribute %q maps to the key %q, which the catalog does not have", ct.Type, f.Attr, f.Key)
				continue
			}
			if f.Secret != cf.Secret && !f.SecretOverride {
				t.Errorf("%s.%s: Secret = %v, the catalog says %v", ct.Type, f.Attr, f.Secret, cf.Secret)
			}
			if f.Description == "" {
				t.Errorf("%s.%s has no description", ct.Type, f.Attr)
			}
			if strings.Contains(f.Description, "[redacted]\" to keep") || strings.Contains(f.Description, "null to remove") {
				t.Errorf("%s.%s: the description explains the REST convention: %q", ct.Type, f.Attr, f.Description)
			}
			for _, nested := range f.Fields {
				if !attrName.MatchString(nested.Attr) || nested.Description == "" {
					t.Errorf("%s.%s.%s: bad name or no description", ct.Type, f.Attr, nested.Attr)
				}
			}
		}
		for _, key := range ct.ConfigKeys() {
			if !keys[key] && !excluded[ct.Type+"."+key] {
				t.Errorf("%s: config key %q has no attribute", ct.Type, key)
			}
		}
		for _, key := range catalog.AlertingKeys {
			if keys[key] {
				t.Errorf("%s: the alerting key %q is a top-level attribute of the resource, not a setting", ct.Type, key)
			}
		}
	}
	if got := len(Types); got != len(withSettings) {
		t.Errorf("Types has %d entries, the catalog has %d types with settings", got, len(withSettings))
	}
}

// The mapping between API keys and attribute names is part of the public
// schema. These are the cases the conversion has to get right; a change
// here is a breaking change for users.
func TestAttributeNames(t *testing.T) {
	t.Parallel()
	want := map[string]map[string]string{
		"http": {
			"timeoutSeconds":             "timeout_seconds",
			"followRedirects":            "follow_redirects",
			"authPassword":               "auth_password",
			"requestHeaders":             "request_headers",
			"failIfBodyNotMatchesRegexp": "fail_if_body_not_matches_regexp",
			"expiryReminderDays":         "expiry_reminder_days",
			"ipVersion":                  "ip_version",
		},
		"tcp":             {"queryBase64": "query_base64", "expectMatchRegexp": "expect_match_regexp"},
		"ntp":             {"maxAbsOffsetMs": "max_abs_offset_ms"},
		"udp":             {"packetSpacingMs": "packet_spacing_ms"},
		"email_roundtrip": {"smtpVerifyTls": "smtp_verify_tls", "receiveSameCredentials": "receive_same_credentials"},
		"integrity":       {"autoAcceptAfterHours": "auto_accept_after_hours", "pageThresholds": "page_thresholds"},
		// Keys that are snake_case in the API already.
		"ftp":  {"check_list": "check_list", "list_limit": "list_limit"},
		"grpc": {"tls_skip_verify": "tls_skip_verify", "client_cert_pem": "client_cert_pem", "request_json": "request_json", "timeout_s": "timeout_seconds"},
		// One name for the timeout, whatever the API calls it.
		"ports": {"timeout_s": "timeout_seconds"},
		"seo":   {"timeout_s": "timeout_seconds", "fetch_as": "fetch_as"},
	}
	for typ, keys := range want {
		mt, ok := Lookup(typ)
		if !ok {
			t.Errorf("type %s has no settings", typ)
			continue
		}
		for key, attr := range keys {
			found := false
			for _, f := range mt.Fields {
				if f.Key == key {
					found = true
					if f.Attr != attr {
						t.Errorf("%s: key %q is the attribute %q, want %q", typ, key, f.Attr, attr)
					}
				}
			}
			if !found {
				t.Errorf("%s: key %q has no attribute", typ, key)
			}
		}
	}
}

func TestKindsFromTheSchema(t *testing.T) {
	t.Parallel()
	cases := []struct {
		typ, attr string
		kind      settings.Kind
		check     func(Field) bool
	}{
		{"http", "timeout_seconds", KindFloat, func(f Field) bool { return *f.Min == 1 && *f.Max == 120 }},
		{"icmp", "count", KindInt, func(f Field) bool { return *f.Min == 1 && *f.Max == 10 }},
		{"http", "method", KindString, func(f Field) bool { return slices.Contains(f.Enum, "HEAD") }},
		{"http", "follow_redirects", KindBool, nil},
		{"http", "expiry_reminder_days", KindIntSet, func(f Field) bool { return f.MaxItems == 5 && *f.ElemMin == 1 && *f.ElemMax == 365 }},
		{"dns", "expected_values", KindStringSet, func(f Field) bool { return f.MaxItems == 100 }},
		{"seo", "track", KindStringSet, func(f Field) bool { return slices.Contains(f.ElemEnum, "canonical") }},
		{"http", "request_headers", KindObjectList, func(f Field) bool { return len(f.Fields) == 2 && f.Fields[0].Required && f.MaxItems == 50 }},
		{"api", "assertions", KindObjectList, func(f Field) bool { return len(f.Fields) == 4 }},
		{"seo", "defaults", KindObject, func(f Field) bool { return len(f.Fields) == 3 }},
		{"seo", "expect", KindObjectMap, func(f Field) bool { return len(f.Fields) == 3 }},
		{"integrity", "page_thresholds", KindFloatMap, func(f Field) bool { return *f.ElemMin == 1 && *f.ElemMax == 100 }},
		// The catalog lists this one as an enum of strings; the API takes numbers.
		{"integrity", "auto_accept_after_hours", KindInt, func(f Field) bool { return reflect.DeepEqual(f.IntEnum, []int64{0, 1, 3, 6, 24}) }},
		// Where the API takes several JSON types, the kind is a choice (overrides.go).
		{"ports", "open", KindStringSet, nil},
		{"email_policy", "dkim_selectors", KindString, nil},
		{"grpc", "request_json", KindString, nil},
		{"sftp", "private_key", KindString, func(f Field) bool { return f.Secret }},
	}
	for _, tc := range cases {
		mt, _ := Lookup(tc.typ)
		f, ok := mt.Field(tc.attr)
		if !ok {
			t.Errorf("%s.%s does not exist", tc.typ, tc.attr)
			continue
		}
		if f.Kind != tc.kind {
			t.Errorf("%s.%s has kind %d, want %d", tc.typ, tc.attr, f.Kind, tc.kind)
		}
		if tc.check != nil && !tc.check(f) {
			t.Errorf("%s.%s: unexpected constraints: %+v", tc.typ, tc.attr, f)
		}
	}
	// Server-owned keys are not attributes.
	if hb, _ := Lookup("heartbeat"); hb.HasKey("pingToken") {
		t.Error("heartbeat.pingToken is read-only and must not be an attribute")
	}
	if grpc, _ := Lookup("grpc"); grpc.HasKey("services_baseline") {
		t.Error("grpc.services_baseline is server-owned and must not be an attribute")
	}
}

// Every type's schema can be built and its attribute types match the
// schema.
func TestSchemas(t *testing.T) {
	t.Parallel()
	for _, mt := range Types {
		// A block: Terraform checks its argument names; it is null in state
		// when absent, like an optional object.
		attribute := mt.Block("settings", BlockDescription(mt))
		attrTypes := mt.AttrTypes()
		if len(attribute.Attributes) != len(attrTypes) {
			t.Errorf("%s: %d schema attributes, %d attribute types", mt.Name, len(attribute.Attributes), len(attrTypes))
		}
		for name, a := range attribute.Attributes {
			if a.IsComputed() {
				t.Errorf("%s.%s is computed; a setting never is (a server default must not be stored)", mt.Name, name)
			}
			if a.IsRequired() {
				t.Errorf("%s.%s is required; every setting is optional", mt.Name, name)
			}
			if _, ok := attrTypes[name]; !ok {
				t.Errorf("%s.%s has no attribute type", mt.Name, name)
			}
		}
		for _, f := range mt.Fields {
			if !f.Secret {
				continue
			}
			for _, name := range []string{f.Attr, secret.WriteOnlyName(f.Attr), secret.VersionName(f.Attr)} {
				if _, ok := attribute.Attributes[name]; !ok {
					t.Errorf("%s: secret %s has no attribute %s", mt.Name, f.Attr, name)
				}
			}
			if !attribute.Attributes[secret.WriteOnlyName(f.Attr)].IsWriteOnly() || !attribute.Attributes[f.Attr].IsSensitive() {
				t.Errorf("%s: secret %s is not write-only / sensitive as it must be", mt.Name, f.Attr)
			}
		}
		// A null object of the right type is what state holds when the
		// configuration has no settings block.
		if !types.ObjectNull(attrTypes).IsNull() {
			t.Errorf("%s: cannot build a null settings object", mt.Name)
		}
	}
	if _, ok := Lookup("safe_browsing"); ok {
		t.Error("Lookup returned settings for a type without settings")
	}
	for _, fam := range Families {
		for _, typ := range fam.Types {
			if _, ok := catalog.Get().Lookup(typ); !ok {
				t.Errorf("family %s lists the unknown type %s", fam.ID, typ)
			}
		}
	}
}
