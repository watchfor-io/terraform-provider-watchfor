package provider_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeSandboxes is the part of the API that groups of sandboxes use, with
// the API's own rules where the provider depends on them: a first key unless
// it is told not to make one, unique names, at most five working keys, a key
// that is shown once and not in a replay, and default rules that cannot be
// deleted.
type fakeSandboxes struct {
	mu      sync.Mutex
	next    int
	groups  []*fakeGroup // oldest first
	replays map[string]any

	// unavailable: the API has no sandbox paths.
	unavailable bool
	// loseAnswers is how many creates are done and then answered with a 502.
	loseAnswers int
	// rename is what the API makes of every name it is given.
	rename func(string) string
	// writes are the requests that change something, as "METHOD path body".
	writes []string
}

type fakeGroup struct {
	id    string
	body  map[string]any
	keys  []map[string]any
	rules []map[string]any
}

func newFakeSandboxes(t *testing.T) (*fakeSandboxes, string) {
	t.Helper()
	f := &fakeSandboxes{replays: map[string]any{}, rename: func(s string) string { return s }}
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	return f, server.URL
}

type fakeFailure struct {
	status        int
	code, message string
}

var (
	noSuchGroup = &fakeFailure{http.StatusNotFound, "not_found", "Group of sandboxes not found"}
	noSuchPath  = &fakeFailure{http.StatusNotFound, "not_found", "Unknown API path. See the documentation."}
)

func (f *fakeSandboxes) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-RateLimit-Limit", "1000000")
	w.Header().Set("X-RateLimit-Remaining", "999999")
	path := strings.TrimPrefix(r.URL.Path, "/api/v1")
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	if r.Method != http.MethodGet {
		f.writes = append(f.writes, strings.TrimSpace(r.Method+" "+path+" "+string(bytes.TrimSpace(raw))))
	}
	status, answer, failure := f.serve(r, path, body)
	if failure != nil {
		status, answer = failure.status, map[string]any{"error": map[string]any{"code": failure.code, "message": failure.message}}
	} else if r.Method == http.MethodPost && f.loseAnswers > 0 {
		f.loseAnswers--
		status, answer = http.StatusBadGateway, nil
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(answer)
}

func (f *fakeSandboxes) serve(r *http.Request, path string, body map[string]any) (int, any, *fakeFailure) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	idempotencyKey := r.Header.Get("Idempotency-Key")
	switch {
	case path == "/me":
		return http.StatusOK, map[string]any{"organization": map[string]any{"id": fakeOrg, "name": "Test", "slug": "test"}, "scope": "write"}, nil
	case path == "/plan":
		return http.StatusOK, map[string]any{"object": "plan", "name": "Test", "limits": map[string]any{}, "usage": map[string]any{"monitors": 0}}, nil
	case path == "/monitors" && r.Method == http.MethodGet:
		return http.StatusOK, fakeList(nil), nil // a group is not among the monitors
	case f.unavailable:
		return 0, nil, noSuchPath
	case f.replays[idempotencyKey] != nil:
		return http.StatusCreated, f.replays[idempotencyKey], nil
	case parts[0] == "monitors" && len(parts) >= 3 && parts[2] == "alert-rules":
		return f.serveRules(r.Method, parts, body)
	case parts[0] != "sandbox-groups":
		return 0, nil, noSuchPath
	case len(parts) == 1 && r.Method == http.MethodGet:
		return f.listGroups(r)
	case len(parts) == 1 && r.Method == http.MethodPost:
		return f.createGroup(body, idempotencyKey)
	case len(parts) == 1:
		return 0, nil, noSuchPath
	}
	g := f.group(parts[1])
	if g == nil {
		return 0, nil, noSuchGroup
	}
	switch {
	case len(parts) == 2:
		return f.serveGroup(r.Method, g, body)
	case parts[2] == "keys":
		return f.serveKeys(r.Method, g, parts[3:], body, idempotencyKey)
	}
	return 0, nil, noSuchPath
}

func fakeList(data []any) map[string]any {
	if data == nil {
		data = []any{}
	}
	return map[string]any{"object": "list", "data": data, "has_more": false, "next_cursor": nil}
}

func (f *fakeSandboxes) group(id string) *fakeGroup {
	for _, g := range f.groups {
		if strings.EqualFold(g.id, id) {
			return g
		}
	}
	return nil
}

// listGroups lists one group per page, newest first.
func (f *fakeSandboxes) listGroups(r *http.Request) (int, any, *fakeFailure) {
	at, _ := strconv.Atoi(r.URL.Query().Get("cursor"))
	out := fakeList(nil)
	if i := len(f.groups) - 1 - at; i >= 0 {
		out["data"] = []any{f.groups[i].body}
		if i > 0 {
			out["has_more"], out["next_cursor"] = true, strconv.Itoa(at+1)
		}
	}
	return http.StatusOK, out, nil
}

func unknownField(body map[string]any, accepted ...string) *fakeFailure {
	for name := range body {
		if !slices.Contains(accepted, name) {
			return &fakeFailure{http.StatusBadRequest, "invalid_request", "Unknown field: " + name}
		}
	}
	return nil
}

func (f *fakeSandboxes) nameTaken(name string, except *fakeGroup) *fakeFailure {
	for _, g := range f.groups {
		if g != except && strings.EqualFold(g.body["name"].(string), name) {
			return &fakeFailure{http.StatusConflict, "conflict", fmt.Sprintf("There is already a group named %q", name)}
		}
	}
	return nil
}

func (f *fakeSandboxes) createGroup(body map[string]any, idempotencyKey string) (int, any, *fakeFailure) {
	if failure := unknownField(body, "name", "provider", "paused", "create_key"); failure != nil {
		return 0, nil, failure
	}
	name := f.rename(body["name"].(string))
	if failure := f.nameTaken(name, nil); failure != nil {
		return 0, nil, failure
	}
	provider := body["provider"]
	if provider == nil {
		provider = "other"
	}
	f.next++
	id := fmt.Sprintf("7d0c2f7e-0000-4000-8000-%012x", f.next)
	g := &fakeGroup{id: id, body: map[string]any{
		"object": "sandbox_group", "id": id, "monitor_id": id, "name": name, "provider": provider, "paused": body["paused"] == true, "running": 0, "turned_away": 0,
		"last_24_hours":           map[string]any{"started": 0, "finished": 0, "failed": 0, "stopped": 0, "out_of_memory": 0},
		"open_incidents":          []any{},
		"report_interval_seconds": 15, "keep_days": 14, "first_report_at": nil, "created_at": "2026-12-27T08:00:00.000Z",
		"dashboard_url": "https://example.com/sandboxes/" + id, "something_new": true,
	}}
	for _, rule := range [][4]string{
		{"Out of Memory", "sandbox.oom", "1", "1"}, {"Disk Almost Full", "sandbox.disk_pct_max", "90", "2"},
		{"Forgotten Sandbox", "sandbox.longest_hours", "24", "1"}, {"Can't Reach an Address", "sandbox.unreachable", "1", "1"},
	} {
		threshold, _ := strconv.Atoi(rule[3])
		g.rules = append(g.rules, f.newRule(id, map[string]any{
			"name": rule[0], "metric": "metrics['" + rule[1] + "']", "operator": ">=", "value": rule[2], "severity": "warning", "failureThreshold": threshold,
		}, true))
	}
	f.groups = append(f.groups, g)

	answer := maps.Clone(g.body)
	answer["key"], answer["setup"] = nil, []any{map[string]any{"label": "Shell", "language": "bash", "code": "…"}}
	replay := maps.Clone(answer)
	if body["create_key"] != false {
		key := f.newKey(g, "First key")
		answer["key"], replay["key"] = key, withoutKey(key)
	}
	f.replays[idempotencyKey] = replay
	return http.StatusCreated, answer, nil
}

// newKey makes a key and returns the one answer that has it.
func (f *fakeSandboxes) newKey(g *fakeGroup, name string) map[string]any {
	f.next++
	id := fmt.Sprintf("k%011d", f.next)
	stored := map[string]any{"object": "sandbox_key", "id": id, "name": name, "created_at": "2026-12-27T09:00:00.000Z", "last_used_at": nil}
	g.keys = append(g.keys, stored)
	answer := maps.Clone(stored)
	answer["key"] = "wfsk_" + id + "_not-a-real-key"
	return answer
}

func withoutKey(key map[string]any) map[string]any {
	out := maps.Clone(key)
	out["key"] = nil
	return out
}

func (f *fakeSandboxes) serveGroup(method string, g *fakeGroup, body map[string]any) (int, any, *fakeFailure) {
	switch method {
	case http.MethodGet:
	case http.MethodPatch:
		if failure := unknownField(body, "name", "paused"); failure != nil {
			return 0, nil, failure
		}
		if len(body) == 0 {
			return 0, nil, &fakeFailure{http.StatusBadRequest, "invalid_request", "Nothing to change: send name, paused or both"}
		}
		if name, ok := body["name"].(string); ok {
			body["name"] = f.rename(name)
			if failure := f.nameTaken(name, g); failure != nil {
				return 0, nil, failure
			}
		}
		maps.Copy(g.body, body)
	case http.MethodDelete:
		f.groups = slices.DeleteFunc(f.groups, func(other *fakeGroup) bool { return other == g })
		return http.StatusOK, map[string]any{"id": g.id, "deleted": true}, nil
	default:
		return 0, nil, noSuchPath
	}
	detail := maps.Clone(g.body)
	detail["size_advice"], detail["measured_sandboxes"] = map[string]any{"verdict": "unknown"}, 0
	return http.StatusOK, detail, nil
}

func (f *fakeSandboxes) serveKeys(method string, g *fakeGroup, rest []string, body map[string]any, idempotencyKey string) (int, any, *fakeFailure) {
	switch {
	case len(rest) == 0 && method == http.MethodGet:
		var data []any
		for _, k := range g.keys {
			data = append(data, k)
		}
		return http.StatusOK, fakeList(data), nil
	case len(rest) == 0 && method == http.MethodPost:
		if failure := unknownField(body, "name"); failure != nil {
			return 0, nil, failure
		}
		if len(g.keys) >= 5 {
			return 0, nil, &fakeFailure{http.StatusBadRequest, "invalid_request", "A group can have 5 working keys. Revoke one you no longer use first."}
		}
		answer := f.newKey(g, f.rename(body["name"].(string)))
		f.replays[idempotencyKey] = withoutKey(answer)
		return http.StatusCreated, answer, nil
	case len(rest) == 1 && method == http.MethodGet:
		for _, k := range g.keys {
			if k["id"] == rest[0] {
				return http.StatusOK, k, nil
			}
		}
		return 0, nil, &fakeFailure{http.StatusNotFound, "not_found", "Key not found"}
	case len(rest) == 1 && method == http.MethodDelete:
		before := len(g.keys)
		g.keys = slices.DeleteFunc(g.keys, func(k map[string]any) bool { return k["id"] == rest[0] })
		if len(g.keys) == before {
			return 0, nil, &fakeFailure{http.StatusNotFound, "not_found", "Key not found"}
		}
		return http.StatusOK, map[string]any{"id": rest[0], "deleted": true}, nil
	}
	return 0, nil, noSuchPath
}

func (f *fakeSandboxes) newRule(groupID string, in map[string]any, system bool) map[string]any {
	f.next++
	rule := map[string]any{
		"id": fmt.Sprintf("9c1d2e3f-0000-4000-8000-%012x", f.next), "monitor_id": groupID, "severity": "critical", "failure_threshold": 1, "min_failed_probes": 1,
		"duration_window_seconds": 0, "regions": []any{}, "enabled": true, "is_system": system, "contact_group": nil,
	}
	setFakeRule(rule, in)
	return rule
}

// setFakeRule writes a request body, which has other field names than the
// answer, to a rule.
func setFakeRule(rule, in map[string]any) {
	names := map[string]string{"failureThreshold": "failure_threshold", "minFailedProbes": "min_failed_probes", "durationWindow": "duration_window_seconds"}
	for name, v := range in {
		if other, ok := names[name]; ok {
			name = other
		}
		if metric, ok := v.(string); ok && name == "metric" && !strings.HasPrefix(metric, "metrics[") {
			v = "metrics['" + metric + "']"
		}
		rule[name] = v
	}
}

func (f *fakeSandboxes) serveRules(method string, parts []string, body map[string]any) (int, any, *fakeFailure) {
	g := f.group(parts[1])
	if g == nil {
		return 0, nil, &fakeFailure{http.StatusNotFound, "not_found", "Monitor not found"}
	}
	if len(parts) == 3 {
		if method == http.MethodPost {
			rule := f.newRule(g.id, body, false)
			g.rules = append(g.rules, rule)
			return http.StatusCreated, rule, nil
		}
		var data []any
		for _, rule := range g.rules {
			data = append(data, rule)
		}
		return http.StatusOK, fakeList(data), nil
	}
	i := slices.IndexFunc(g.rules, func(rule map[string]any) bool { return rule["id"] == parts[3] })
	if i < 0 {
		return 0, nil, &fakeFailure{http.StatusNotFound, "not_found", "Alert rule not found"}
	}
	rule := g.rules[i]
	switch method {
	case http.MethodPatch:
		setFakeRule(rule, body)
	case http.MethodDelete:
		if rule["is_system"] == true {
			return 0, nil, &fakeFailure{http.StatusForbidden, "forbidden", "A default rule cannot be deleted"}
		}
		g.rules = slices.Delete(g.rules, i, i+1)
	}
	return http.StatusOK, rule, nil
}

// expectWrites compares the writes since the last call.
func (f *fakeSandboxes) expectWrites(t *testing.T, want ...string) {
	t.Helper()
	f.mu.Lock()
	got := f.writes
	f.writes = nil
	f.mu.Unlock()
	if !slices.Equal(got, want) {
		t.Errorf("requests:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// change runs f under the lock: what somebody does outside Terraform.
func (f *fakeSandboxes) change(do func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	do()
}
