package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
)

// Tests of the organization-level objects (contacts, contact groups,
// maintenance windows, variables, hosts, report schedules, plan): what
// their methods do beyond one request.

func requestJSON(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatalf("request body %q: %v", raw, err)
		}
	}
	return body
}

// A repeated create or rotation is answered without the token. A rotation
// is then done again with a new key; a create reports the missing token.
func TestHostTokenIsReturnedOnce(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var rotateKeys []string
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/hosts":
			// The answer to a replayed create.
			writeJSON(w, http.StatusCreated, map[string]any{"id": "h1", "name": "db1", "token": nil})
		case "/api/v1/hosts/h1/rotate-token":
			mu.Lock()
			rotateKeys = append(rotateKeys, r.Header.Get(headerIdempotencyKey))
			first := len(rotateKeys) == 1
			mu.Unlock()
			if first {
				writeJSON(w, http.StatusOK, map[string]any{"id": "h1", "name": "db1", "token": nil})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"id": "h1", "name": "db1", "token": "wfh_new"})
		case "/api/v1/hosts/h2/rotate-token":
			writeJSON(w, http.StatusOK, map[string]any{"id": "h2", "name": "db2", "token": nil})
		default:
			writeError(w, http.StatusNotFound, CodeNotFound, "Host not found")
		}
	})
	ctx := context.Background()

	created, err := c.CreateHost(ctx, HostCreate{Name: "db1"}, NewIdempotencyKey())
	if err != nil {
		t.Fatalf("CreateHost: %v", err)
	}
	if created.Token != nil {
		t.Errorf("token of a replayed create = %q, want none", *created.Token)
	}

	rotated, err := c.RotateHostToken(ctx, "h1")
	if err != nil {
		t.Fatalf("RotateHostToken: %v", err)
	}
	if rotated.Token == nil || *rotated.Token != "wfh_new" {
		t.Errorf("rotated token = %v, want wfh_new", rotated.Token)
	}
	if len(rotateKeys) != 2 || rotateKeys[0] == "" || rotateKeys[0] == rotateKeys[1] {
		t.Errorf("idempotency keys of the two rotations = %q, want two different keys", rotateKeys)
	}

	if _, err := c.RotateHostToken(ctx, "h2"); err == nil {
		t.Error("a rotation that never returns a token must be an error")
	}
	if _, err := c.RotateHostToken(ctx, "gone"); !IsNotFound(err) {
		t.Errorf("rotating a host that does not exist: %v, want a 404", err)
	}
}

// The API has no request for one variable. With bulk reads on, the list is
// read once for any number of variables and again after a write.
func TestVariablesAreReadFromOneList(t *testing.T) {
	t.Parallel()
	var lists atomic.Int32
	handler := func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/variables":
			lists.Add(1)
			writeJSON(w, http.StatusOK, map[string]any{"object": "list", "has_more": false, "data": []map[string]any{
				{"name": "BASE_URL", "secret": false, "value": "https://example.com"},
				{"name": "LOGIN_PASSWORD", "secret": true, "value": nil},
			}})
		case r.Method == http.MethodPut || r.Method == http.MethodDelete:
			writeJSON(w, http.StatusOK, map[string]any{"name": "BASE_URL", "secret": false, "value": "x"})
		default:
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed")
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(handler))
	t.Cleanup(srv.Close)
	ctx := context.Background()

	cached, err := New(Config{BaseURL: srv.URL + "/api/v1", APIKey: testKey + "a", BulkRead: BulkAuto})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for _, name := range []string{"BASE_URL", "LOGIN_PASSWORD", "BASE_URL", "LOGIN_PASSWORD"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := cached.GetVariable(ctx, name); err != nil {
				t.Errorf("GetVariable(%s): %v", name, err)
			}
		}()
	}
	wg.Wait()
	if n := lists.Load(); n != 1 {
		t.Errorf("4 concurrent reads listed the variables %d times, want once", n)
	}

	secret, err := cached.GetVariable(ctx, "LOGIN_PASSWORD")
	if err != nil || !secret.Secret || secret.Value != nil {
		t.Errorf("GetVariable(LOGIN_PASSWORD) = %+v, %v", secret, err)
	}
	if _, err := cached.GetVariable(ctx, "MISSING"); !IsNotFound(err) {
		t.Errorf("a name that is not in the list: %v, want a 404", err)
	}

	// A write makes the next read list again.
	value := "x"
	if _, err := cached.PutVariable(ctx, "BASE_URL", VariablePut{Value: &value}); err != nil {
		t.Fatal(err)
	}
	if _, err := cached.GetVariable(ctx, "BASE_URL"); err != nil {
		t.Fatal(err)
	}
	if err := cached.DeleteVariable(ctx, "BASE_URL"); err != nil {
		t.Fatal(err)
	}
	if _, err := cached.GetVariable(ctx, "BASE_URL"); err != nil {
		t.Fatal(err)
	}
	if n := lists.Load(); n != 3 {
		t.Errorf("the list was read %d times, want 3 (once, and once after each write)", n)
	}

	// Without bulk reads (a long-lived client) every read is fresh.
	fresh, err := New(Config{BaseURL: srv.URL + "/api/v1", APIKey: testKey + "b"})
	if err != nil {
		t.Fatal(err)
	}
	lists.Store(0)
	for range 2 {
		if _, err := fresh.GetVariable(ctx, "BASE_URL"); err != nil {
			t.Fatal(err)
		}
	}
	if n := lists.Load(); n != 2 {
		t.Errorf("a client without bulk reads listed %d times for 2 reads, want 2", n)
	}
}

// The bodies the API is strict about: what is omitted, what is null, what
// is an empty list, and the force parameter of a group delete.
func TestOrganizationRequestBodies(t *testing.T) {
	t.Parallel()
	type call struct {
		method, path, query string
		body                map[string]any
	}
	var mu sync.Mutex
	var calls []call
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, call{r.Method, r.URL.Path, r.URL.RawQuery, requestJSON(t, r)})
		mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"id": "x"})
	})
	ctx := context.Background()
	last := func() call {
		mu.Lock()
		defer mu.Unlock()
		return calls[len(calls)-1]
	}

	// Removing the description is null; emptying the monitors is [].
	if _, err := c.UpdateMaintenanceWindow(ctx, "w1", MaintenanceWindowUpdate{
		Description: Null[string](),
		MonitorIDs:  Value([]string{}),
		Enabled:     Value(false),
	}); err != nil {
		t.Fatal(err)
	}
	got := last()
	if got.method != http.MethodPatch || got.path != "/api/v1/maintenance-windows/w1" || len(got.body) != 3 {
		t.Errorf("window update = %+v", got)
	}
	if v, ok := got.body["description"]; !ok || v != nil {
		t.Errorf("description = %v, want null", got.body["description"])
	}
	if ids, ok := got.body["monitorIds"].([]any); !ok || len(ids) != 0 {
		t.Errorf("monitorIds = %v, want []", got.body["monitorIds"])
	}
	if got.body["enabled"] != false {
		t.Errorf("enabled = %v, want false", got.body["enabled"])
	}

	// A new window: only what was given, never `enabled`.
	if _, err := c.CreateMaintenanceWindow(ctx, MaintenanceWindowCreate{Name: "n", StartsAt: "2027-01-01T00:00:00Z", DurationMinutes: 30, MonitorTags: []string{"db"}}, "k"); err != nil {
		t.Fatal(err)
	}
	if got := last(); len(got.body) != 4 || got.body["durationMinutes"] != float64(30) {
		t.Errorf("window create body = %v", got.body)
	}

	if _, err := c.CompleteMaintenanceWindow(ctx, "w1"); err != nil {
		t.Fatal(err)
	}
	if got := last(); got.method != http.MethodPost || got.path != "/api/v1/maintenance-windows/w1/complete" || got.body != nil {
		t.Errorf("complete = %+v", got)
	}

	// A group delete forces only when asked to.
	if err := c.DeleteContactGroup(ctx, "g1", false); err != nil {
		t.Fatal(err)
	}
	if got := last(); got.method != http.MethodDelete || got.query != "" {
		t.Errorf("group delete = %+v", got)
	}
	if err := c.DeleteContactGroup(ctx, "g1", true); err != nil {
		t.Fatal(err)
	}
	if got := last(); got.query != "force=true" {
		t.Errorf("forced group delete query = %q", got.query)
	}

	// Emptying a report schedule sends both fields.
	if _, err := c.UpdateReportSchedule(ctx, ReportMonthly, ReportScheduleUpdate{Enabled: Value(false), Recipients: Value([]string{})}); err != nil {
		t.Fatal(err)
	}
	got = last()
	if got.path != "/api/v1/reports/schedules/monthly" || got.body["enabled"] != false {
		t.Errorf("schedule update = %+v", got)
	}
	if r, ok := got.body["recipients"].([]any); !ok || len(r) != 0 {
		t.Errorf("recipients = %v, want []", got.body["recipients"])
	}

	// A variable: a nil field is left out, which keeps what is stored.
	if _, err := c.PutVariable(ctx, "LOGIN_PASSWORD", VariablePut{}); err != nil {
		t.Fatal(err)
	}
	if got := last(); got.method != http.MethodPut || got.path != "/api/v1/variables/LOGIN_PASSWORD" || len(got.body) != 0 {
		t.Errorf("variable put = %+v", got)
	}
}

// Both report schedules come in one list; a plan keeps limits it has no
// field for.
func TestReportScheduleAndPlanDecoding(t *testing.T) {
	t.Parallel()
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/reports/schedules":
			writeJSON(w, http.StatusOK, map[string]any{"object": "list", "has_more": false, "data": []map[string]any{
				{"frequency": "weekly", "enabled": true, "recipients": []string{"a@example.com"}, "suppressed_recipients": []string{}},
				{"frequency": "monthly", "enabled": false, "recipients": []string{}},
			}})
		case "/api/v1/plan":
			writeJSON(w, http.StatusOK, map[string]any{
				"name":   "Pro",
				"limits": map[string]any{"max_monitors": 50, "a_limit_of_tomorrow": map[string]any{"x": 1}},
				"usage":  map[string]any{"monitors": 3},
			})
		}
	})
	ctx := context.Background()

	monthly, err := c.GetReportSchedule(ctx, ReportMonthly)
	if err != nil || monthly.Enabled || len(monthly.Recipients) != 0 {
		t.Errorf("monthly schedule = %+v, %v", monthly, err)
	}
	if _, err := c.GetReportSchedule(ctx, "daily"); !IsNotFound(err) {
		t.Errorf("a frequency the API does not list: %v, want a 404", err)
	}

	plan, err := c.GetPlan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Name != "Pro" || plan.Limits["max_monitors"] != float64(50) || plan.Usage["monitors"] != float64(3) {
		t.Errorf("plan = %+v", plan)
	}
	if _, ok := plan.Limits["a_limit_of_tomorrow"]; !ok {
		t.Error("an unknown limit was dropped")
	}
}
