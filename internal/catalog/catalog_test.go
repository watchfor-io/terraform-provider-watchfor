package catalog

import (
	"bytes"
	"context"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestEmbeddedSnapshot(t *testing.T) {
	t.Parallel()
	c, err := Parse(snapshot)
	if err != nil {
		t.Fatalf("embedded snapshot: %v", err)
	}
	if len(c.Types) < 30 {
		t.Fatalf("snapshot has %d monitor types; it looks truncated", len(c.Types))
	}
	if !slices.IsSorted(c.TypeIDs()) {
		t.Error("types are not sorted")
	}
	for _, typ := range c.Types {
		// The provider exposes these four keys as typed attributes of every
		// monitor; that only holds while every type accepts them.
		for _, key := range AlertingKeys {
			if _, ok := typ.Field(key); !ok {
				t.Errorf("type %s has no %s config field", typ.Type, key)
			}
		}
		for _, f := range typ.ConfigFields {
			schema, err := f.ParseSchema()
			if err != nil || schema == nil {
				t.Errorf("type %s: field %s has no usable schema (%v); the typed settings are generated from it", typ.Type, f.Key, err)
			}
		}
		if len(typ.AlertMetrics) == 0 {
			t.Errorf("type %s has no alert metrics", typ.Type)
		}
		for _, key := range typ.SecretKeys() {
			if f, _ := typ.Field(key); f.Type != "string" {
				t.Errorf("type %s: secret field %s has type %s; the secret attributes are strings", typ.Type, key, f.Type)
			}
		}
		for _, key := range typ.ConfigKeys() {
			if slices.Contains(AlertingKeys, key) {
				t.Errorf("type %s: ConfigKeys returned the alerting key %s", typ.Type, key)
			}
		}
	}

	// The file on disk is in canonical form, so `go generate` is a no-op
	// until the live catalog changes.
	canonical, err := c.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(canonical, snapshot) {
		t.Errorf("%s is not in canonical form; run `make catalog`", SnapshotFile)
	}
}

func TestLookup(t *testing.T) {
	t.Parallel()
	c := Get()
	http, ok := c.Lookup("http")
	if !ok {
		t.Fatal("http is missing")
	}
	if got := http.SecretKeys(); !slices.Equal(got, []string{"authPassword", "bearerToken"}) {
		t.Errorf("http secret keys = %v", got)
	}
	if f, ok := http.Field("method"); !ok || f.Type != "enum" || !slices.Contains(f.Enum, "POST") {
		t.Errorf("http method field = %+v", f)
	}
	if _, ok := c.Lookup("nope"); ok {
		t.Error("Lookup found a type that does not exist")
	}
	if _, ok := c.Lookup(""); ok {
		t.Error("Lookup found the empty type")
	}
}

func TestNormalizeMetric(t *testing.T) {
	t.Parallel()
	c := Get()
	for in, want := range map[string]string{
		"success":                       "success",
		"response_time":                 "response_time",
		"status_code":                   "status_code",
		"api.status_code":               "api.status_code", // a legacy dotted name the catalog lists as is
		"http.body_regexp_match":        "http.body_regexp_match",
		"heartbeat.missed":              "metrics['heartbeat.missed']",
		"ssl.days_until_expiry":         "metrics['ssl.days_until_expiry']",
		"metrics['heartbeat.missed']":   "metrics['heartbeat.missed']",
		"metrics[\"heartbeat.missed\"]": "metrics[\"heartbeat.missed\"]",
		"Not.A.Metric":                  "Not.A.Metric",
	} {
		if got := c.NormalizeMetric(in); got != want {
			t.Errorf("NormalizeMetric(%q) = %q, want %q", in, got, want)
		}
	}
	if !c.SameMetric("heartbeat.missed", "metrics['heartbeat.missed']") {
		t.Error("the bare and canonical spellings must be the same metric")
	}
	if !c.SameMetric("status_code", "metrics['http.status_code']") {
		t.Error("an alias and its canonical metric must be the same metric")
	}
	if c.SameMetric("success", "response_time") {
		t.Error("different metrics compare equal")
	}
	if !IsCanonicalMetric("metrics['a.b']") || IsCanonicalMetric("a.b") {
		t.Error("IsCanonicalMetric is wrong")
	}
}

// TestSnapshotMatchesLiveCatalog fails when the embedded snapshot no longer
// matches the catalog of a live API: a new config key or monitor type must
// not go unnoticed.
//
// It runs only when it is told which API to compare with: the snapshot is
// taken from the API the provider is tested against, and that API and the
// production API differ while a change is on its way. A unit test that
// asked "the" API on every run would fail for reasons that have nothing to
// do with the change under test.
//
//	WATCHFOR_CATALOG_URL     the catalog endpoint to compare with, e.g.
//	                         <test system>/api/v1/meta/monitor-types
//	WATCHFOR_CATALOG_STRICT  with the URL: an unreachable endpoint is a
//	                         failure, not a skip (the nightly workflow)
//
// `make catalog` refreshes the snapshot from the same URL.
func TestSnapshotMatchesLiveCatalog(t *testing.T) {
	source := os.Getenv("WATCHFOR_CATALOG_URL")
	if source == "" {
		t.Skip("skipped: set WATCHFOR_CATALOG_URL to the catalog endpoint of the API the provider is tested against")
	}
	data, withSchemas, err := FetchLatest(context.Background(), source)
	if err != nil {
		if os.Getenv("WATCHFOR_CATALOG_STRICT") != "" {
			t.Fatalf("fetching the live catalog: %v", err)
		}
		t.Skipf("skipped: the live catalog is unreachable: %v", err)
	}
	live, err := Parse(data)
	if err != nil {
		t.Fatalf("live catalog: %v", err)
	}
	if !withSchemas || !live.HasSchemas() {
		// The live API does not serve schemas yet: compare everything else.
		// A field that is new in the live catalog has no schema to take from
		// the snapshot and makes the two differ, as it should.
		t.Logf("%s does not serve ?include=schema yet; comparing the catalog without the schemas", source)
		live, _ = live.WithSchemasFrom(Get())
	}
	want, err := live.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(want, snapshot) {
		return
	}
	t.Errorf("the embedded catalog snapshot is stale against %s; run `make catalog` and commit the result.\n%s", source, describeDrift(Get(), live))
}

// describeDrift names what differs, so the failure is readable without a
// JSON diff.
func describeDrift(have, live *Catalog) string {
	var b strings.Builder
	for _, id := range live.TypeIDs() {
		if _, ok := have.Lookup(id); !ok {
			b.WriteString("  new monitor type: " + id + "\n")
		}
	}
	for _, old := range have.Types {
		cur, ok := live.Lookup(old.Type)
		if !ok {
			b.WriteString("  removed monitor type: " + old.Type + "\n")
			continue
		}
		for _, f := range cur.ConfigFields {
			if _, ok := old.Field(f.Key); !ok {
				b.WriteString("  " + old.Type + ": new config key " + f.Key + "\n")
			}
		}
		for _, f := range old.ConfigFields {
			if _, ok := cur.Field(f.Key); !ok {
				b.WriteString("  " + old.Type + ": removed config key " + f.Key + "\n")
			}
		}
		if len(cur.AlertMetrics) != len(old.AlertMetrics) {
			b.WriteString("  " + old.Type + ": alert metrics changed\n")
		}
	}
	if b.Len() == 0 {
		return "  (descriptions, defaults or enum values changed)"
	}
	return b.String()
}

func TestDefaultRuleAppliesTo(t *testing.T) {
	t.Parallel()
	always := DefaultAlertRule{Name: "Availability Check"}
	bot := DefaultAlertRule{Name: "Blocked by bot protection", RequiresConfig: &RuleCondition{Key: "botProtectionAsWarning", Equals: []byte("true")}}
	health := DefaultAlertRule{Name: "Service not serving", RequiresConfig: &RuleCondition{Key: "mode", Equals: []byte(`"health"`)}}
	cases := []struct {
		rule   DefaultAlertRule
		config map[string]any
		want   bool
	}{
		{always, nil, true},
		{bot, map[string]any{"botProtectionAsWarning": true}, true},
		{bot, map[string]any{"botProtectionAsWarning": false}, false},
		{bot, map[string]any{}, false}, // a monitor from before the key: no value
		{health, map[string]any{"mode": "health"}, true},
		{health, map[string]any{"mode": "call"}, false},
	}
	for _, tc := range cases {
		if got := tc.rule.AppliesTo(tc.config); got != tc.want {
			t.Errorf("%s with %v: AppliesTo = %v, want %v", tc.rule.Name, tc.config, got, tc.want)
		}
	}
}
