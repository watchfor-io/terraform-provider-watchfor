package client

import (
	"errors"
	"io"
	"net/http"
	"slices"
	"testing"
)

const (
	testGroupPath = "/api/v1/sandbox-groups/g1"
	testKeysPath  = testGroupPath + "/keys"
)

// sandboxCalls answers requests from a table and remembers what was sent.
func sandboxCalls(t *testing.T, answers map[string][]any) (*Client, *[]string) {
	t.Helper()
	var sent []string
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		call := r.Method + " " + r.URL.RequestURI()
		sent = append(sent, call+" "+string(body))
		if r.Method == http.MethodPost && r.Header.Get(headerIdempotencyKey) == "" {
			t.Errorf("%s sent without an Idempotency-Key", call)
		}
		queue := answers[call]
		if len(queue) == 0 {
			writeError(w, http.StatusNotFound, "not_found", "Group of sandboxes not found")
			return
		}
		answers[call] = queue[1:]
		writeJSON(w, http.StatusOK, queue[0])
	})
	return c, &sent
}

func TestSandboxGroupBodies(t *testing.T) {
	t.Parallel()
	group := map[string]any{"id": "g1", "monitor_id": "g1", "name": "Agents", "provider": nil, "paused": true, "size_advice": map[string]any{}, "key": nil}
	c, sent := sandboxCalls(t, map[string][]any{
		"POST /api/v1/sandbox-groups": {group, group},
		"PATCH " + testGroupPath:      {group, group},
	})
	e2b := "e2b"
	created, err := c.CreateSandboxGroup(t.Context(), SandboxGroupCreate{Name: "Agents", Provider: &e2b, Paused: true}, NewIdempotencyKey())
	if err != nil {
		t.Fatal(err)
	}
	if created.ID != "g1" || created.Provider != nil || !created.Paused {
		t.Errorf("group = %+v", created)
	}
	for _, send := range []func() error{
		func() error {
			_, err := c.CreateSandboxGroup(t.Context(), SandboxGroupCreate{Name: "Agents"}, NewIdempotencyKey())
			return err
		},
		func() error {
			_, err := c.UpdateSandboxGroup(t.Context(), "g1", SandboxGroupUpdate{Name: Value("Runs")})
			return err
		},
		func() error {
			_, err := c.UpdateSandboxGroup(t.Context(), "g1", SandboxGroupUpdate{Name: Value("Runs"), Paused: Value(false)})
			return err
		},
	} {
		if err := send(); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{
		`POST /api/v1/sandbox-groups {"name":"Agents","provider":"e2b","paused":true,"create_key":false}`,
		`POST /api/v1/sandbox-groups {"name":"Agents","create_key":false}`,
		`PATCH ` + testGroupPath + ` {"name":"Runs"}`,
		`PATCH ` + testGroupPath + ` {"name":"Runs","paused":false}`,
	}
	if !slices.Equal(*sent, want) {
		t.Errorf("sent %q, want %q", *sent, want)
	}
}

func TestSandboxLists(t *testing.T) {
	t.Parallel()
	c, sent := sandboxCalls(t, map[string][]any{
		"GET /api/v1/sandbox-groups?limit=100":           {map[string]any{"data": []any{map[string]any{"id": "g2"}}, "has_more": true, "next_cursor": "c1"}},
		"GET /api/v1/sandbox-groups?cursor=c1&limit=100": {map[string]any{"data": []any{map[string]any{"id": "g1"}}, "has_more": false}},
		"GET " + testKeysPath:                            {map[string]any{"data": []any{map[string]any{"id": "k1", "name": "Backend", "last_used_at": nil}}, "has_more": false}},
		"GET " + testKeysPath + "/k1":                    {map[string]any{"id": "k1", "name": "Backend", "last_used_at": "2026-12-27T10:00:00.000Z"}},
	})
	groups, err := c.ListSandboxGroups(t.Context())
	if err != nil || len(groups) != 2 || groups[1].ID != "g1" {
		t.Errorf("groups = %+v, %v; want both pages", groups, err)
	}
	keys, err := c.ListSandboxKeys(t.Context(), "g1")
	if err != nil || len(keys) != 1 || keys[0].Key != nil {
		t.Errorf("keys = %+v, %v", keys, err)
	}
	key, err := c.GetSandboxKey(t.Context(), "g1", "k1")
	if err != nil || key.LastUsedAt == nil || key.Key != nil {
		t.Errorf("key = %+v, %v", key, err)
	}
	if len(*sent) != 4 {
		t.Errorf("sent %q", *sent)
	}
}

// The answer with the key was lost, and the repeated request is answered
// without it: that key is of no use to anyone. It is revoked, and another
// one is made.
func TestCreateSandboxKeyReplacesALostKey(t *testing.T) {
	t.Parallel()
	c, sent := sandboxCalls(t, map[string][]any{
		"POST " + testKeysPath:             {map[string]any{"id": "lost", "name": "Backend", "key": nil}, map[string]any{"id": "good", "name": "Backend", "key": "once"}},
		"DELETE " + testKeysPath + "/lost": {map[string]any{"deleted": true}},
	})
	key, err := c.CreateSandboxKey(t.Context(), "g1", "Backend")
	if err != nil {
		t.Fatal(err)
	}
	if key.ID != "good" || key.Key == nil || *key.Key != "once" {
		t.Errorf("key = %+v", key)
	}
	want := []string{`POST ` + testKeysPath + ` {"name":"Backend"}`, `DELETE ` + testKeysPath + `/lost `, `POST ` + testKeysPath + ` {"name":"Backend"}`}
	if !slices.Equal(*sent, want) {
		t.Errorf("sent %q, want %q", *sent, want)
	}
}

func TestCreateSandboxKeyWithoutAKey(t *testing.T) {
	t.Parallel()
	nothing := map[string]any{"id": "k", "key": nil}
	c, sent := sandboxCalls(t, map[string][]any{"POST " + testKeysPath: {nothing, nothing, nothing}})
	if key, err := c.CreateSandboxKey(t.Context(), "g1", "Backend"); err == nil {
		t.Errorf("key = %+v, want an error", key)
	}
	if len(*sent) != 4 {
		t.Errorf("sent %q, want two keys made and both revoked", *sent)
	}
}

func TestSandboxDeletesAreRepeatable(t *testing.T) {
	t.Parallel()
	c, _ := sandboxCalls(t, nil)
	if err := c.DeleteSandboxGroup(t.Context(), "g1"); err != nil {
		t.Errorf("a group that is gone: %v", err)
	}
	if err := c.RevokeSandboxKey(t.Context(), "g1", "k1"); err != nil {
		t.Errorf("a key that is gone: %v", err)
	}
	if _, err := c.GetSandboxGroup(t.Context(), "g1"); !IsNotFound(err) {
		t.Errorf("err = %v, want not found", err)
	}
	if _, err := c.GetSandboxKey(t.Context(), "g1", "k1"); !IsNotFound(err) {
		t.Errorf("err = %v, want not found", err)
	}
}

// An API without sandboxes answers with the 404 of an unknown path. Nothing
// may take that for a deleted group: state would be emptied, and a destroy
// would report success.
func TestSandboxesUnavailable(t *testing.T) {
	t.Parallel()
	c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "Unknown API path. See the documentation.")
	})
	ctx := t.Context()
	_, list := c.ListSandboxGroups(ctx)
	_, get := c.GetSandboxGroup(ctx, "g1")
	_, create := c.CreateSandboxGroup(ctx, SandboxGroupCreate{Name: "x"}, NewIdempotencyKey())
	_, update := c.UpdateSandboxGroup(ctx, "g1", SandboxGroupUpdate{Name: Value("x")})
	_, keys := c.ListSandboxKeys(ctx, "g1")
	_, key := c.CreateSandboxKey(ctx, "g1", "x")
	_, getKey := c.GetSandboxKey(ctx, "g1", "k1")
	for what, err := range map[string]error{
		"list": list, "get": get, "create": create, "update": update, "keys": keys, "create key": key, "get key": getKey,
		"delete": c.DeleteSandboxGroup(ctx, "g1"), "revoke": c.RevokeSandboxKey(ctx, "g1", "k1"),
	} {
		if !errors.Is(err, ErrSandboxesUnavailable) || IsNotFound(err) {
			t.Errorf("%s: err = %v, want ErrSandboxesUnavailable", what, err)
		}
	}
}
