package provider_test

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// These tests run the resources of sandboxes in the test process, over the
// plugin protocol, against a fake API (sandbox_fake_test.go): what is sent,
// what ends up in the state, and what happens when the API refuses. The
// acceptance tests are in sandbox_resources_test.go.

const (
	groupType = "watchfor_sandbox_group"
	keyType   = "watchfor_sandbox_key"
	ruleType  = "watchfor_alert_rule"
)

type values = map[string]tftypes.Value

func text(s string) tftypes.Value { return tftypes.NewValue(tftypes.String, s) }
func flag(b bool) tftypes.Value   { return tftypes.NewValue(tftypes.Bool, b) }
func triggers(version string) tftypes.Value {
	return tftypes.NewValue(tftypes.Map{ElementType: tftypes.String}, values{"version": text(version)})
}

// session does with one provider server what Terraform does for a resource.
type session struct {
	t       *testing.T
	server  tfprotov6.ProviderServer
	schemas *tfprotov6.GetProviderSchemaResponse
}

func newSession(t *testing.T, url string) *session {
	t.Helper()
	server, schemas := configuredServerAt(t, url)
	return &session{t: t, server: server, schemas: schemas}
}

// result is a resource after an apply: its state (nil without one), what
// the provider said, and whether the resource was replaced.
type result struct {
	state    values
	messages string
	failed   bool
	replaced bool
}

func (r *result) add(diags []*tfprotov6.Diagnostic) {
	for _, d := range diags {
		r.messages += d.Summary + ": " + d.Detail + "\n"
		r.failed = r.failed || d.Severity == tfprotov6.DiagnosticSeverityError
	}
}

func (s *session) schema(typ string) *tfprotov6.Schema { return s.schemas.ResourceSchemas[typ] }

func (s *session) encode(typ string, v values) *tfprotov6.DynamicValue {
	s.t.Helper()
	if v != nil {
		return objectOf(s.t, s.schema(typ), v)
	}
	schemaType := s.schema(typ).ValueType()
	dv, err := tfprotov6.NewDynamicValue(schemaType, tftypes.NewValue(schemaType, nil))
	if err != nil {
		s.t.Fatal(err)
	}
	return &dv
}

func (s *session) decode(typ string, dv *tfprotov6.DynamicValue) values {
	s.t.Helper()
	v, err := dv.Unmarshal(s.schema(typ).ValueType())
	if err != nil {
		s.t.Fatal(err)
	}
	if v.IsNull() {
		return nil
	}
	var out values
	if err := v.As(&out); err != nil {
		s.t.Fatal(err)
	}
	return out
}

// plan returns the planned values and whether they replace the resource.
func (s *session) plan(typ string, prior, config values, res *result) (values, bool) {
	s.t.Helper()
	proposed := values{}
	for _, a := range s.schema(typ).Block.Attributes {
		v, set := config[a.Name]
		if old, had := prior[a.Name]; !set && had && a.Computed {
			v, set = old, true
		}
		if set {
			proposed[a.Name] = v
		}
	}
	resp, err := s.server.PlanResourceChange(context.Background(), &tfprotov6.PlanResourceChangeRequest{
		TypeName: typ, PriorState: s.encode(typ, prior), ProposedNewState: s.encode(typ, proposed), Config: s.encode(typ, config),
	})
	if err != nil {
		s.t.Fatal(err)
	}
	res.add(resp.Diagnostics)
	if res.failed {
		return nil, false
	}
	return s.decode(typ, resp.PlannedState), len(resp.RequiresReplace) > 0
}

func (s *session) change(typ string, prior, planned, config values, res *result) {
	s.t.Helper()
	resp, err := s.server.ApplyResourceChange(context.Background(), &tfprotov6.ApplyResourceChangeRequest{
		TypeName: typ, PriorState: s.encode(typ, prior), PlannedState: s.encode(typ, planned), Config: s.encode(typ, config),
	})
	if err != nil {
		s.t.Fatal(err)
	}
	res.add(resp.Diagnostics)
	res.state = s.decode(typ, resp.NewState)
}

// apply validates, plans and applies a configuration (nil: destroy), and
// after a success checks the contract: the state is what was planned, and
// a refresh and another plan change nothing.
func (s *session) apply(typ string, prior, config values) result {
	s.t.Helper()
	var res result
	if config == nil {
		s.change(typ, prior, nil, nil, &res)
		return res
	}
	validated, err := s.server.ValidateResourceConfig(context.Background(), &tfprotov6.ValidateResourceConfigRequest{TypeName: typ, Config: s.encode(typ, config)})
	if err != nil {
		s.t.Fatal(err)
	}
	res.state = prior
	res.add(validated.Diagnostics)
	if res.failed {
		return res
	}
	planned, replace := s.plan(typ, prior, config, &res)
	if replace && prior != nil {
		res.replaced = true
		s.change(typ, prior, nil, nil, &res)
		prior = nil
		planned, _ = s.plan(typ, nil, config, &res)
	}
	if res.failed {
		return res
	}
	s.change(typ, prior, planned, config, &res)
	if res.failed {
		return res
	}
	for name, v := range planned {
		if v.IsKnown() && !v.Equal(res.state[name]) {
			s.t.Errorf("%s: planned %s, applied %s", name, v, res.state[name])
		}
	}
	state := s.refresh(typ, res.state)
	again, replace := s.plan(typ, state, config, &res)
	if replace {
		s.t.Error("the plan after the apply replaces the resource")
	}
	for name, v := range again {
		if !v.Equal(res.state[name]) {
			s.t.Errorf("the plan after the apply is not empty: %s is %s, planned %s", name, res.state[name], v)
		}
	}
	return res
}

// mustApply is apply for what has to work without a word.
func (s *session) mustApply(typ string, prior, config values) values {
	s.t.Helper()
	res := s.apply(typ, prior, config)
	if res.messages != "" {
		s.t.Fatalf("%s", res.messages)
	}
	return res.state
}

func (s *session) read(typ string, state values) result {
	s.t.Helper()
	resp, err := s.server.ReadResource(context.Background(), &tfprotov6.ReadResourceRequest{TypeName: typ, CurrentState: s.encode(typ, state)})
	if err != nil {
		s.t.Fatal(err)
	}
	var res result
	res.add(resp.Diagnostics)
	res.state = s.decode(typ, resp.NewState)
	return res
}

func (s *session) refresh(typ string, state values) values {
	s.t.Helper()
	res := s.read(typ, state)
	if res.messages != "" {
		s.t.Fatalf("read: %s", res.messages)
	}
	return res.state
}

func (s *session) importID(typ, id string) result {
	s.t.Helper()
	resp, err := s.server.ImportResourceState(context.Background(), &tfprotov6.ImportResourceStateRequest{TypeName: typ, ID: id})
	if err != nil {
		s.t.Fatal(err)
	}
	var res result
	res.add(resp.Diagnostics)
	if len(resp.ImportedResources) == 1 {
		res.state = s.decode(typ, resp.ImportedResources[0].State)
	}
	return res
}

func (s *session) expect(state values, want values) {
	s.t.Helper()
	for name, v := range want {
		if got := state[name]; !got.Equal(v) {
			s.t.Errorf("%s = %s, want %s", name, got, v)
		}
	}
}

func expectMessage(t *testing.T, res result, failed bool, want ...string) {
	t.Helper()
	if res.failed != failed {
		t.Errorf("failed = %v, want %v: %s", res.failed, failed, res.messages)
	}
	for _, w := range want {
		if !strings.Contains(res.messages, w) {
			t.Errorf("messages do not contain %q:\n%s", w, res.messages)
		}
	}
}

func TestSandboxGroupLifecycle(t *testing.T) {
	f, url := newFakeSandboxes(t)
	s := newSession(t, url)
	null := tftypes.NewValue(tftypes.String, nil)

	// The smallest group. Its first key is revoked at once.
	state := s.mustApply(groupType, nil, values{"name": text("Coding agents")})
	id := str(t, state["id"])
	keys := "/sandbox-groups/" + id + "/keys"
	f.expectWrites(t, `POST /sandbox-groups {"name":"Coding agents"}`, `DELETE `+keys+`/k00000000006`)
	s.expect(state, values{"sandbox_provider": text("other"), "paused": flag(false), "monitor_id": text(id)})
	if n := len(f.groups[0].keys); n != 0 {
		t.Errorf("the new group has %d working keys, want none", n)
	}

	// A rename, and paused left out: not sent, and not a difference when
	// somebody changes it.
	f.change(func() { f.groups[0].body["paused"] = true })
	state = s.refresh(groupType, state)
	state = s.mustApply(groupType, state, values{"name": text("Agents")})
	f.expectWrites(t, `PATCH /sandbox-groups/`+id+` {"name":"Agents"}`)
	s.expect(state, values{"id": text(id), "paused": flag(true), "sandbox_provider": text("other")})

	// Set, it is managed.
	state = s.mustApply(groupType, state, values{"name": text("Agents"), "paused": flag(false)})
	f.expectWrites(t, `PATCH /sandbox-groups/`+id+` {"name":"Agents","paused":false}`)
	s.expect(state, values{"paused": flag(false)})

	// The value it has is no change; another one is another group.
	state = s.mustApply(groupType, state, values{"name": text("Agents"), "sandbox_provider": text("other")})
	s.expect(state, values{"id": text(id)})
	f.expectWrites(t, `PATCH /sandbox-groups/`+id+` {"name":"Agents"}`)
	res := s.apply(groupType, state, values{"name": text("Agents"), "sandbox_provider": text("e2b"), "paused": flag(true)})
	if res.failed || !res.replaced {
		t.Fatalf("replaced = %v: %s", res.replaced, res.messages)
	}
	state = res.state
	second := str(t, state["id"])
	f.expectWrites(t, `DELETE /sandbox-groups/`+id, `POST /sandbox-groups {"name":"Agents","provider":"e2b"}`,
		`DELETE /sandbox-groups/`+second+`/keys/k00000000012`, `PATCH /sandbox-groups/`+second+` {"paused":true}`)
	s.expect(state, values{"sandbox_provider": text("e2b"), "paused": flag(true)})

	// A group the API knows no provider of: a rename must not replace it.
	f.change(func() { f.groups[0].body["provider"] = nil })
	state = s.refresh(groupType, state)
	res = s.apply(groupType, state, values{"name": text("Runs")})
	if res.failed || res.replaced {
		t.Fatalf("replaced = %v: %s", res.replaced, res.messages)
	}
	s.expect(res.state, values{"id": text(second), "sandbox_provider": null})
	f.writes = nil

	// Destroyed, and destroyed again.
	for range 2 {
		if res := s.apply(groupType, res.state, nil); res.messages != "" || res.state != nil {
			t.Errorf("destroy: %s", res.messages)
		}
	}
	if len(f.groups) != 0 {
		t.Error("the group still exists")
	}
	if s.refresh(groupType, res.state) != nil {
		t.Error("a deleted group is still in the state")
	}
}

func TestSandboxGroupFailures(t *testing.T) {
	f, url := newFakeSandboxes(t)
	s := newSession(t, url)
	state := s.mustApply(groupType, nil, values{"name": text("Agents")})
	id := str(t, state["id"])
	f.writes = nil

	// The name is taken: the message has the ID to import.
	expectMessage(t, s.apply(groupType, nil, values{"name": text("AGENTS")}), true, "There is already a group", "terraform import <address> "+id)
	other := s.mustApply(groupType, nil, values{"name": text("Jobs")})
	expectMessage(t, s.apply(groupType, other, values{"name": text("agents")}), true, "refused to rename the group")

	// Pausing the new group fails: it is kept, as it is.
	f.refuse = "PATCH " + "7d0c2f7e-0000-4000-8000-00000000000d"
	res := s.apply(groupType, nil, values{"name": text("Paused"), "paused": flag(true)})
	expectMessage(t, res, true, "Could not pause the new group", "refused by the test")
	s.expect(res.state, values{"id": text("7d0c2f7e-0000-4000-8000-00000000000d"), "paused": flag(false)})

	// The first key cannot be revoked: a warning that says which one.
	f.refuse = "DELETE k00000000024"
	res = s.apply(groupType, nil, values{"name": text("Keys")})
	expectMessage(t, res, false, "first key of the new group still works", "ID k00000000024")
	if res.state == nil {
		t.Error("the group is not in the state")
	}
	f.refuse = ""

	// The answer to the create was lost: the repeat finds the same group.
	f.loseAnswers = 1
	groups := len(f.groups)
	s.mustApply(groupType, nil, values{"name": text("Lost answer")})
	if n := len(f.groups); n != groups+1 || len(f.groups[n-1].keys) != 0 {
		t.Errorf("%d new groups, %d keys; want one without keys", n-groups, len(f.groups[n-1].keys))
	}

	// The API stores another name: the group is removed again; after an
	// update the state has what is stored.
	f.rename = strings.ToUpper
	groups = len(f.groups)
	res = s.apply(groupType, nil, values{"name": text("Loud")})
	expectMessage(t, res, true, `configured "Loud", the API stored "LOUD"`, "was not created")
	if len(f.groups) != groups || res.state != nil {
		t.Errorf("the group was left behind; state %v", res.state)
	}
	res = s.apply(groupType, state, values{"name": text("Quiet")})
	expectMessage(t, res, true, `the API stored "QUIET"`)
	s.expect(res.state, values{"name": text("QUIET")})

	// No sandboxes on this API is not a deleted group.
	f.unavailable = true
	res = s.read(groupType, state)
	expectMessage(t, res, true, "does not offer sandboxes")
	expectMessage(t, s.apply(groupType, state, nil), true, "does not offer sandboxes")
}

func TestSandboxKeyLifecycle(t *testing.T) {
	f, url := newFakeSandboxes(t)
	s := newSession(t, url)
	group := s.mustApply(groupType, nil, values{"name": text("Agents")})
	id := str(t, group["id"])
	keys := "/sandbox-groups/" + id + "/keys"
	f.writes = nil

	config := values{"group_id": text(id), "name": text("Backend")}
	state := s.mustApply(keyType, nil, config)
	first := str(t, state["id"])
	f.expectWrites(t, `POST `+keys+` {"name":"Backend"}`)
	s.expect(state, values{"key": text("wfsk_" + first + "_not-a-real-key"), "name": text("Backend"), "created_at": text("2026-12-27T09:00:00.000Z")})

	// Everything replaces it.
	for _, change := range []values{
		{"group_id": text(id), "name": text("Production backend")},
		{"group_id": text(id), "name": text("Production backend"), "rotation_triggers": triggers("1")},
		{"group_id": text(id), "name": text("Production backend"), "rotation_triggers": triggers("2")},
	} {
		old := str(t, state["id"])
		res := s.apply(keyType, state, change)
		if res.messages != "" || !res.replaced || str(t, res.state["id"]) == old || res.state["key"].Equal(state["key"]) {
			t.Fatalf("replaced = %v: %s", res.replaced, res.messages)
		}
		state = res.state
	}
	if n := len(f.groups[0].keys); n != 1 {
		t.Errorf("%d working keys after three replacements, want 1", n)
	}

	// The key is in the answer that was lost: another one is made.
	f.loseAnswers = 1
	lost := s.mustApply(keyType, nil, config)
	if lost["key"].IsNull() || len(f.groups[0].keys) != 2 {
		t.Errorf("key = %s, %d working keys; want a key, and 2", lost["key"], len(f.groups[0].keys))
	}

	// Imported: the key is not known, and that is no difference.
	imported := s.importID(keyType, id+"/"+str(t, lost["id"]))
	if imported.failed {
		t.Fatal(imported.messages)
	}
	read := s.refresh(keyType, imported.state)
	s.expect(read, values{"group_id": text(id), "name": text("Backend"), "key": tftypes.NewValue(tftypes.String, nil)})
	var res result
	if planned, replace := s.plan(keyType, read, config, &res); replace || res.failed || !planned["key"].IsNull() {
		t.Errorf("the plan after the import is not empty: %v %s", planned, res.messages)
	}

	// Revoked elsewhere, or the group is gone.
	f.change(func() { f.groups[0].keys = f.groups[0].keys[:1] })
	if s.refresh(keyType, lost) != nil {
		t.Error("a revoked key is still in the state")
	}
	s.mustApply(groupType, group, nil)
	if s.refresh(keyType, state) != nil {
		t.Error("the key of a deleted group is still in the state")
	}
	if res := s.apply(keyType, state, nil); res.messages != "" {
		t.Errorf("destroy after the group: %s", res.messages)
	}
	expectMessage(t, s.apply(keyType, nil, config), true, "no group of sandboxes with the ID "+id)
}

func TestSandboxKeyFailures(t *testing.T) {
	f, url := newFakeSandboxes(t)
	s := newSession(t, url)
	id := str(t, s.mustApply(groupType, nil, values{"name": text("Agents")})["id"])
	config := values{"group_id": text(id), "name": text("Backend")}
	for range 5 {
		s.mustApply(keyType, nil, config)
	}
	expectMessage(t, s.apply(keyType, nil, config), true, "A group can have 5 working keys")

	f.change(func() { f.groups[0].keys = nil })
	f.rename = strings.ToUpper
	res := s.apply(keyType, nil, config)
	expectMessage(t, res, true, `the API stored "BACKEND"`, "was not created")
	if strings.Contains(res.messages, "wfsk_") {
		t.Error("the message contains the key")
	}
	if len(f.groups[0].keys) != 0 {
		t.Error("the key with another name was left behind")
	}
	f.unavailable = true
	expectMessage(t, s.read(keyType, values{"id": text("k00000000001"), "group_id": text(id)}), true, "does not offer sandboxes")
}

func TestSandboxImportIDs(t *testing.T) {
	_, url := newFakeSandboxes(t)
	s := newSession(t, url)
	group := "7d0c2f7e-52c5-4a0e-9d7e-0f6b1f6f4a11"
	secret := "wfsk_k3v9x2m7q4ab_not-a-real-key"
	for _, tc := range []struct{ typ, id, want string }{
		{groupType, "Agents", "imported by its ID (a UUID). Got: Agents"},
		{keyType, group, "<group_id>/<key_id>"},
		{keyType, "Agents/k3v9x2m7q4ab", "Got: Agents/k3v9x2m7q4ab"},
		{keyType, group + "/K3V9", "Got: " + group},
		{keyType, group + "/" + secret, "This is a key, not its ID"},
		{keyType, secret, "This is a key, not its ID"},
	} {
		res := s.importID(tc.typ, tc.id)
		expectMessage(t, res, true, tc.want)
		if strings.Contains(res.messages, "not-a-real-key") {
			t.Errorf("import of %s: the message repeats the key", tc.typ)
		}
	}
}

func TestSandboxValidation(t *testing.T) {
	_, url := newFakeSandboxes(t)
	s := newSession(t, url)
	group := "7d0c2f7e-52c5-4a0e-9d7e-0f6b1f6f4a11"
	for _, tc := range []struct {
		typ    string
		config values
		want   string // "" is valid
	}{
		{groupType, values{"name": text(strings.Repeat("ž", 80)), "sandbox_provider": text("kubernetes")}, ""},
		{groupType, values{"name": text(strings.Repeat("a", 81))}, "Got 81"},
		{groupType, values{"name": text(strings.Repeat("🤖", 41))}, "Got 82"},
		{groupType, values{"name": text("")}, "nothing visible"},
		{groupType, values{"name": text(" Agents")}, `store " Agents" as "Agents"`},
		{groupType, values{"name": text("Coding\nagents")}, `as "Coding agents"`},
		{groupType, values{"name": text("Agents"), "sandbox_provider": text("fly")}, "sandbox_provider"},
		{groupType, values{"name": tftypes.NewValue(tftypes.String, tftypes.UnknownValue)}, ""},
		{keyType, values{"group_id": text(group), "name": text(strings.Repeat("a", 60)), "rotation_triggers": triggers("1")}, ""},
		{keyType, values{"group_id": text(group), "name": text(strings.Repeat("a", 61))}, "Got 61"},
		{keyType, values{"group_id": text("agents"), "name": text("Backend")}, "must be a UUID"},
	} {
		resp, err := s.server.ValidateResourceConfig(context.Background(), &tfprotov6.ValidateResourceConfigRequest{TypeName: tc.typ, Config: s.encode(tc.typ, tc.config)})
		if err != nil {
			t.Fatal(err)
		}
		var res result
		res.add(resp.Diagnostics)
		expectMessage(t, res, tc.want != "", tc.want)
	}
}

// The alert rules of a group are the rules of a monitor with the group's
// ID, although the API lists no such monitor: a default rule is taken over
// with adopt_system_rule, and other rules are added.
func TestSandboxGroupAlertRules(t *testing.T) {
	f, url := newFakeSandboxes(t)
	s := newSession(t, url)
	group := s.mustApply(groupType, nil, values{"name": text("Agents")})
	id := str(t, group["monitor_id"])
	f.writes = nil

	oom := values{"monitor_id": text(id), "adopt_system_rule": flag(true), "name": text("Out of memory"), "metric": text("sandbox.oom"),
		"operator": text(">="), "value": text("3"), "severity": text("critical")}
	adopted := s.mustApply(ruleType, nil, oom)
	rule := "/monitors/" + id + "/alert-rules"
	f.expectWrites(t, `PATCH `+rule+`/`+str(t, adopted["id"])+` {"name":"Out of memory","value":"3","severity":"critical"}`)
	s.expect(adopted, values{"is_system": flag(true), "metric": text("sandbox.oom")})

	quiet := s.mustApply(ruleType, nil, values{"monitor_id": text(id), "name": text("Too many"), "metric": text("sandbox.running"),
		"operator": text(">="), "value": text("20"), "severity": text("warning")})
	s.expect(quiet, values{"is_system": flag(false)})
	if n := len(f.groups[0].rules); n != 5 {
		t.Errorf("the group has %d rules, want its 4 default ones and the new one", n)
	}

	// Destroyed: the default rule is switched off, the other one deleted.
	s.mustApply(ruleType, adopted, nil)
	s.mustApply(ruleType, quiet, nil)
	if n := len(f.groups[0].rules); n != 4 || f.groups[0].rules[0]["enabled"] != false {
		t.Errorf("rules after the destroy: %v", f.groups[0].rules)
	}
}

func TestSandboxDataSources(t *testing.T) {
	f, url := newFakeSandboxes(t)
	s := newSession(t, url)
	agents := s.mustApply(groupType, nil, values{"name": text("Coding agents"), "sandbox_provider": text("modal")})
	s.mustApply(groupType, nil, values{"name": text("Batch jobs")})
	key := s.mustApply(keyType, nil, values{"group_id": agents["id"], "name": text("Backend")})
	f.change(func() {
		body := f.groups[0].body
		body["provider"], body["running"] = nil, 2
		body["last_24_hours"] = map[string]any{"started": 9, "finished": 4, "failed": 1, "stopped": 2, "out_of_memory": 3}
		body["open_incidents"] = []any{map[string]any{"id": "501", "severity": "warning", "rule_name": nil}}
	})

	read := func(typ string, config values) (values, result) {
		schema := s.schemas.DataSourceSchemas[typ]
		resp, err := s.server.ReadDataSource(context.Background(), &tfprotov6.ReadDataSourceRequest{TypeName: typ, Config: objectOf(t, schema, config)})
		if err != nil {
			t.Fatal(err)
		}
		var res result
		res.add(resp.Diagnostics)
		if res.failed {
			return nil, res
		}
		v, err := resp.State.Unmarshal(schema.ValueType())
		if err != nil {
			t.Fatal(err)
		}
		var out values
		if err := v.As(&out); err != nil {
			t.Fatal(err)
		}
		return out, res
	}
	list := func(v tftypes.Value) []values {
		var items []tftypes.Value
		if err := v.As(&items); err != nil {
			t.Fatal(err)
		}
		out := make([]values, len(items))
		for i, item := range items {
			if err := item.As(&out[i]); err != nil {
				t.Fatal(err)
			}
		}
		return out
	}

	for argument, v := range map[string]tftypes.Value{"id": agents["id"], "name": text("Coding agents")} {
		got, res := read(groupType, values{argument: v})
		if res.messages != "" {
			t.Fatalf("by %s: %s", argument, res.messages)
		}
		s.expect(got, values{"id": agents["id"], "name": text("Coding agents"), "monitor_id": agents["id"], "sandbox_provider": tftypes.NewValue(tftypes.String, nil),
			"running": tftypes.NewValue(tftypes.Number, 2), "keep_days": tftypes.NewValue(tftypes.Number, 14), "first_report_at": tftypes.NewValue(tftypes.String, nil)})
		var day values
		if err := got["last_24_hours"].As(&day); err != nil {
			t.Fatal(err)
		}
		s.expect(day, values{"started": tftypes.NewValue(tftypes.Number, 9), "out_of_memory": tftypes.NewValue(tftypes.Number, 3)})
		if keys := list(got["keys"]); len(keys) != 1 || !keys[0]["id"].Equal(key["id"]) || !keys[0]["last_used_at"].IsNull() {
			t.Errorf("keys by %s = %v", argument, keys)
		}
		if incidents := list(got["open_incidents"]); len(incidents) != 1 || !incidents[0]["id"].Equal(text("501")) {
			t.Errorf("open incidents by %s = %v", argument, incidents)
		}
	}
	_, res := read(groupType, values{"name": text("coding agents")})
	expectMessage(t, res, true, `No group of sandboxes of this organization is named "coding agents"`)
	_, res = read(groupType, values{"id": text("7d0c2f7e-52c5-4a0e-9d7e-0f6b1f6f4a11")})
	expectMessage(t, res, true, "no group of sandboxes with the ID")

	// Both pages, sorted by name.
	all, res := read("watchfor_sandbox_groups", nil)
	if res.messages != "" {
		t.Fatal(res.messages)
	}
	groups := list(all["groups"])
	if len(groups) != 2 || !groups[0]["name"].Equal(text("Batch jobs")) || !groups[1]["id"].Equal(agents["id"]) {
		t.Errorf("groups = %v", groups)
	}
	var ids []tftypes.Value
	if err := all["ids"].As(&ids); err != nil || len(ids) != 2 || !ids[1].Equal(agents["id"]) {
		t.Errorf("ids = %v, %v", ids, err)
	}
	f.unavailable = true
	_, res = read("watchfor_sandbox_groups", nil)
	expectMessage(t, res, true, "does not offer sandboxes")
}

func TestSandboxGroupListResource(t *testing.T) {
	_, url := newFakeSandboxes(t)
	s := newSession(t, url)
	agents := s.mustApply(groupType, nil, values{"name": text("shop-agents")})
	s.mustApply(groupType, nil, values{"name": text("jobs")})
	lister, ok := s.server.(tfprotov6.ListResourceServer)
	if !ok {
		t.Fatal("the provider server does not serve list resources")
	}
	stream, err := lister.ListResource(context.Background(), &tfprotov6.ListResourceRequest{
		TypeName: groupType, IncludeResource: true,
		Config: objectOf(t, s.schemas.ListResourceSchemas[groupType], values{"name_prefix": text("shop-")}),
	})
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for r := range stream.Results {
		var res result
		res.add(r.Diagnostics)
		if res.messages != "" {
			t.Fatal(res.messages)
		}
		found++
		if identity := identityOf(t, s.server, groupType, r.Identity); !identity["id"].Equal(agents["id"]) {
			t.Errorf("identity = %v", identity)
		}
		s.expect(s.decode(groupType, r.Resource), agents)
	}
	if found != 1 {
		t.Errorf("found %d groups with the prefix, want 1", found)
	}
}
