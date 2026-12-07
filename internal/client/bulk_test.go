package client

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// bulkServer is a fake API. With bulk set it implements
// GET /monitors?include=config,alert_rules (paged) and ?ids=… as the API
// documents them; without, it refuses the parameters like an API that
// predates them.
type bulkServer struct {
	bulk bool
	// rulesPerMonitor is how many alert rules every monitor has.
	rulesPerMonitor int

	mu sync.Mutex
	// monitors that exist: id → type.
	monitors map[string]string
	// hosts are the monitors behind hosts: they have alert rules, and
	// neither the listing nor GET /monitors/{id} knows them.
	hosts       map[string]bool
	listCalls   int   // paged listings (the prefetch)
	idCalls     int   // reads by id
	idCounts    []int // ids per read by id
	singleCalls int   // GET /monitors/{id}
	ruleCalls   int   // GET …/alert-rules…
	planCalls   int   // GET /plan
}

func newBulkServer(bulk bool, monitors int) *bulkServer {
	s := &bulkServer{bulk: bulk, rulesPerMonitor: 1, monitors: map[string]string{}}
	for i := range monitors {
		s.monitors[fmt.Sprintf("m%03d", i)] = "http"
	}
	return s
}

func (s *bulkServer) handler(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1")
	q := r.URL.Query()
	switch {
	case path == "/plan":
		s.mu.Lock()
		s.planCalls++
		n := len(s.monitors)
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"object": "plan", "name": "Custom", "limits": map[string]any{}, "usage": map[string]any{"monitors": n}})
	case path == "/monitors" && r.Method == http.MethodGet:
		ids, byID := q["ids"]
		s.mu.Lock()
		if byID {
			s.idCalls++
			s.idCounts = append(s.idCounts, len(strings.Split(ids[0], ",")))
		} else {
			s.listCalls++
		}
		all := make([]string, 0, len(s.monitors))
		for id := range s.monitors {
			all = append(all, id)
		}
		s.mu.Unlock()
		if !s.bulk {
			writeError(w, http.StatusBadRequest, "invalid_request", "Unknown query parameters: ids, include. GET /monitors accepts limit, cursor, q, type, status, tag.")
			return
		}
		sort.Strings(all)

		var selected []string
		hasMore := false
		var next any
		if byID {
			for _, id := range strings.Split(ids[0], ",") {
				if _, ok := s.typeOf(id); ok {
					selected = append(selected, id)
				}
			}
		} else {
			limit, _ := strconv.Atoi(q.Get("limit"))
			start, _ := strconv.Atoi(q.Get("cursor"))
			end := min(start+limit, len(all))
			selected = all[start:end]
			if end < len(all) {
				hasMore, next = true, strconv.Itoa(end)
			}
		}
		data := []map[string]any{}
		for _, id := range selected {
			typ, _ := s.typeOf(id)
			item := s.monitorJSON(id, typ)
			rules := []map[string]any{}
			for n := range s.rulesPerMonitor {
				rules = append(rules, map[string]any{"id": fmt.Sprintf("rule-%s-%d", id, n), "monitor_id": id, "name": "Rule", "metric": "success", "is_system": true, "enabled": true})
			}
			item["alert_rules"] = rules
			data = append(data, item)
		}
		writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data, "has_more": hasMore, "next_cursor": next})
	case strings.Contains(path, "/alert-rules"):
		parts := strings.Split(path, "/")
		s.mu.Lock()
		s.ruleCalls++
		_, isMonitor := s.monitors[parts[2]]
		isHost := s.hosts[parts[2]]
		s.mu.Unlock()
		if !isMonitor && !isHost {
			writeError(w, http.StatusNotFound, "not_found", "Monitor not found")
			return
		}
		rule := map[string]any{"id": parts[len(parts)-1], "monitor_id": parts[2], "name": "single"}
		if strings.HasSuffix(path, "/alert-rules") {
			writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": []any{map[string]any{"id": "rule-" + parts[2] + "-0", "monitor_id": parts[2], "name": "single"}}, "has_more": false})
			return
		}
		writeJSON(w, http.StatusOK, rule)
	case strings.HasPrefix(path, "/monitors/"):
		id := strings.TrimPrefix(path, "/monitors/")
		if r.Method == http.MethodGet {
			s.mu.Lock()
			s.singleCalls++
			s.mu.Unlock()
		}
		typ, ok := s.typeOf(id)
		if !ok {
			writeError(w, http.StatusNotFound, "not_found", "Monitor not found")
			return
		}
		writeJSON(w, http.StatusOK, s.monitorJSON(id, typ))
	default:
		writeError(w, http.StatusNotFound, "not_found", "no such route")
	}
}

func (s *bulkServer) typeOf(id string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	typ, ok := s.monitors[id]
	return typ, ok
}

func (s *bulkServer) add(id, typ string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.monitors[id] = typ
}

func (s *bulkServer) monitorJSON(id, typ string) map[string]any {
	return map[string]any{"id": id, "name": "monitor " + id, "type": typ, "active": true, "config": map[string]any{"timeoutSeconds": 30}}
}

// counts returns the requests so far: listings, reads by id, single
// monitor GETs, single rule GETs.
func (s *bulkServer) counts() (list, byID, single, rules int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listCalls, s.idCalls, s.singleCalls, s.ruleCalls
}

func newBulkClient(t *testing.T, s *bulkServer, mode BulkReadMode) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(s.handler))
	t.Cleanup(srv.Close)
	c, err := New(Config{BaseURL: srv.URL + "/api/v1", APIKey: testKey, BulkRead: mode})
	if err != nil {
		t.Fatal(err)
	}
	forgetSessionOnCleanup(t, c)
	forgetSessionOnCleanup(t, c)
	// The limiter must not shape these tests.
	c.session.limiter.setCeiling(0)
	c.session.limiter.mu.Lock()
	c.session.limiter.configure(100000)
	c.session.limiter.mu.Unlock()
	return c
}

// waitForListing waits until the listing of the organization has ended. A
// read is answered as soon as the page with its monitor has arrived; the
// listing goes on in the background.
func waitForListing(t *testing.T, c *Client) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		c.bulk.mu.Lock()
		state := c.bulk.listing
		c.bulk.mu.Unlock()
		if state != listingRunning {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the listing did not end")
		}
		time.Sleep(time.Millisecond)
	}
}

// A refresh the way Terraform does it: every monitor and every alert rule
// read once, ten reads at a time. 250 monitors with two rules each are 750
// reads; they must cost ⌈250/100⌉ = 3 requests.
func TestBulkPrefetchServesAWholeRefresh(t *testing.T) {
	t.Parallel()
	s := newBulkServer(true, 250)
	s.rulesPerMonitor = 2
	c := newBulkClient(t, s, BulkOrganization)
	ctx := context.Background()

	type read func() error
	var reads []read
	for id := range s.monitors {
		reads = append(reads, func() error {
			m, err := c.GetMonitor(ctx, id)
			if err == nil && (m.ID != id || m.Name != "monitor "+id || len(m.Config) == 0) {
				err = fmt.Errorf("GetMonitor(%s) = %+v", id, m)
			}
			return err
		})
		for n := range 2 {
			ruleID := fmt.Sprintf("rule-%s-%d", id, n)
			reads = append(reads, func() error {
				rule, err := c.GetAlertRule(ctx, id, ruleID)
				if err == nil && (rule.ID != ruleID || rule.MonitorID != id) {
					err = fmt.Errorf("GetAlertRule(%s) = %+v", ruleID, rule)
				}
				return err
			})
		}
	}
	if len(reads) != 750 {
		t.Fatalf("%d reads, want 750", len(reads))
	}

	work := make(chan read)
	var wg sync.WaitGroup
	var failures atomic.Int32
	for range 10 { // Terraform's default -parallelism
		wg.Add(1)
		go func() {
			defer wg.Done()
			for r := range work {
				if err := r(); err != nil {
					failures.Add(1)
					t.Error(err)
				}
			}
		}()
	}
	for _, r := range reads {
		work <- r
	}
	close(work)
	wg.Wait()
	if failures.Load() > 0 {
		t.FailNow()
	}

	list, byID, single, rules := s.counts()
	if list != 3 {
		t.Errorf("the refresh took %d listing requests, want 3 (⌈250/100⌉)", list)
	}
	if byID != 0 || single != 0 || rules != 0 {
		t.Errorf("the refresh also sent %d reads by id, %d monitor GETs and %d rule GETs; want none", byID, single, rules)
	}

	// One read at a time (-parallelism=1) costs the same.
	one := newBulkClient(t, s, BulkOrganization)
	for id := range s.monitors {
		if _, err := one.GetMonitor(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	if again, _, _, _ := s.counts(); again != list+3 {
		t.Errorf("a serial refresh took %d listing requests, want 3", again-list)
	}
}

func TestBulkReadMissingObjects(t *testing.T) {
	t.Parallel()
	s := newBulkServer(true, 1)
	c := newBulkClient(t, s, BulkOrganization)
	ctx := context.Background()

	if _, err := c.GetMonitor(ctx, "gone"); !IsNotFound(err) {
		t.Errorf("GetMonitor of a missing monitor: %v, want a 404", err)
	}
	if _, err := c.GetAlertRule(ctx, "gone", "rule"); !IsNotFound(err) {
		t.Errorf("GetAlertRule of a missing monitor: %v, want a 404", err)
	}
	if _, err := c.GetAlertRule(ctx, "m000", "no-such-rule"); !IsNotFound(err) {
		t.Errorf("GetAlertRule of a missing rule: %v, want a 404", err)
	}
	if _, err := c.ListAlertRules(ctx, "gone"); !IsNotFound(err) {
		t.Errorf("ListAlertRules of a missing monitor: %v, want a 404", err)
	}
	list, byID, single, rules := s.counts()
	if list != 1 || byID != 1 {
		t.Errorf("%d listings and %d reads by id, want 1 and 1 (the missing monitor is asked for by id once, then remembered)", list, byID)
	}
	// What no bulk answer has is not taken for deleted: the API is asked
	// about the object itself. The rule of the monitor that exists is
	// answered from the bulk read.
	if single != 1 || rules != 2 {
		t.Errorf("%d single monitor reads and %d single rule reads, want 1 and 2", single, rules)
	}
}

// The monitor behind a host has alert rules, and neither the listing, nor
// the read by id, nor GET /monitors/{id} knows it. Its rules must be read,
// not reported deleted.
func TestBulkReadFallsBackForWhatTheListingDoesNotShow(t *testing.T) {
	t.Parallel()
	s := newBulkServer(true, 150)
	s.hosts = map[string]bool{"host-monitor": true}
	c := newBulkClient(t, s, BulkOrganization)
	ctx := context.Background()

	// A refresh: monitors of the listing and the rules of the host.
	for range 3 {
		rule, err := c.GetAlertRule(ctx, "host-monitor", "agent-silent")
		if err != nil {
			t.Fatalf("GetAlertRule of a host's monitor: %v", err)
		}
		if rule.ID != "agent-silent" || rule.MonitorID != "host-monitor" {
			t.Errorf("rule = %+v", rule)
		}
	}
	if rules, err := c.ListAlertRules(ctx, "host-monitor"); err != nil || len(rules) != 1 {
		t.Errorf("ListAlertRules of a host's monitor: %v, %v", rules, err)
	}
	if _, err := c.GetMonitor(ctx, "m000"); err != nil {
		t.Errorf("GetMonitor of a listed monitor: %v", err)
	}
	// The monitor itself is what the API says it is: not a monitor.
	if _, err := c.GetMonitor(ctx, "host-monitor"); !IsNotFound(err) {
		t.Errorf("GetMonitor of a host's monitor: %v, want the API's 404", err)
	}

	list, byID, single, rules := s.counts()
	if list != 2 || byID != 1 {
		t.Errorf("%d listings and %d reads by id, want 2 and 1 (the id is asked for by id once)", list, byID)
	}
	if rules != 4 || single != 1 {
		t.Errorf("%d single rule reads and %d single monitor reads, want 4 and 1", rules, single)
	}

	// A write to the monitor's rules forgets that it was not listed.
	if _, err := c.UpdateAlertRule(ctx, "host-monitor", "agent-silent", AlertRuleUpdate{Enabled: Value(false)}); err != nil {
		t.Fatalf("UpdateAlertRule: %v", err)
	}
	if _, err := c.GetAlertRule(ctx, "host-monitor", "agent-silent"); err != nil {
		t.Fatalf("GetAlertRule after a write: %v", err)
	}
	if _, byIDAfter, _, _ := s.counts(); byIDAfter != 2 {
		t.Errorf("%d reads by id after a write, want 2", byIDAfter)
	}
}

// A monitor created after the prefetch (by this apply, or by someone else)
// is not in the prefetched set. It must be found, not reported missing.
func TestBulkReadFindsMonitorsCreatedAfterThePrefetch(t *testing.T) {
	t.Parallel()
	s := newBulkServer(true, 3)
	c := newBulkClient(t, s, BulkOrganization)
	ctx := context.Background()
	if _, err := c.GetMonitor(ctx, "m000"); err != nil {
		t.Fatal(err)
	}
	s.add("new", "http")
	rules, err := c.ListAlertRules(ctx, "new")
	if err != nil || len(rules) != 1 {
		t.Fatalf("ListAlertRules of a new monitor = %v, %v", rules, err)
	}
	if list, byID, single, _ := s.counts(); list != 1 || byID != 1 || single != 0 {
		t.Errorf("%d listings, %d reads by id, %d single GETs; want 1, 1, 0", list, byID, single)
	}
}

func TestBulkReadInvalidatedByWrites(t *testing.T) {
	t.Parallel()
	s := newBulkServer(true, 2)
	c := newBulkClient(t, s, BulkOrganization)
	ctx := context.Background()

	for _, id := range []string{"m000", "m001"} {
		if _, err := c.GetMonitor(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	_, before, _, _ := s.counts()
	if before != 0 {
		t.Fatalf("%d reads by id before any write, want 0", before)
	}

	writes := []func() error{
		func() error { _, err := c.UpdateMonitor(ctx, "m000", MonitorUpdate{Name: Value("x")}); return err },
		func() error { _, err := c.SetMonitorPaused(ctx, "m000", true); return err },
		func() error {
			_, err := c.UpdateAlertRule(ctx, "m000", "rule-m000-0", AlertRuleUpdate{Enabled: Value(false)})
			return err
		},
		func() error { _, err := c.CreateAlertRule(ctx, "m000", AlertRuleCreate{Name: "r"}, "k"); return err },
		func() error { return c.DeleteAlertRule(ctx, "m000", "rule-m000-0") },
		func() error { return c.DeleteMonitor(ctx, "m000") },
	}
	for i, write := range writes {
		_ = write() // the fake answers writes loosely; only the cache matters here
		if _, err := c.GetMonitor(ctx, "m000"); err != nil {
			t.Fatalf("read after write %d: %v", i, err)
		}
		_, after, _, _ := s.counts()
		if after != before+1 {
			t.Fatalf("write %d did not drop the monitor from the cache (%d reads by id, want %d)", i, after, before+1)
		}
		before = after
	}
	// The other monitor was not touched and is still cached.
	if _, err := c.GetMonitor(ctx, "m001"); err != nil {
		t.Fatal(err)
	}
	if list, after, _, _ := s.counts(); after != before || list != 1 {
		t.Error("a write to one monitor dropped another from the cache")
	}
}

// An answer that was requested before a write must not be stored after it.
func TestBulkStoreSkipsMonitorsWrittenSince(t *testing.T) {
	t.Parallel()
	c := newBulkClient(t, newBulkServer(true, 0), BulkOrganization)
	b := c.bulk
	since := b.currentEpoch()
	b.invalidate("written")
	b.store(map[string]*bulkEntry{"written": {monitor: &Monitor{ID: "written"}}, "untouched": {monitor: &Monitor{ID: "untouched"}}}, since)
	if _, stale := b.cache["written"]; stale {
		t.Error("an answer older than the write was stored")
	}
	if _, ok := b.cache["untouched"]; !ok {
		t.Error("an unrelated monitor was not stored")
	}
	// A request that started after the write is stored.
	b.store(map[string]*bulkEntry{"written": {monitor: &Monitor{ID: "written"}}}, b.currentEpoch())
	if _, ok := b.cache["written"]; !ok {
		t.Error("a fresh answer was not stored")
	}
}

func TestBulkReadByIDSplitsLargeBatches(t *testing.T) {
	t.Parallel()
	s := newBulkServer(true, 250)
	c := newBulkClient(t, s, BulkOrganization)
	ctx := context.Background()
	if _, err := c.GetMonitor(ctx, "m000"); err != nil {
		t.Fatal(err)
	}
	waitForListing(t, c)
	// Everything changed: every monitor has to be read again, by id.
	for id := range s.monitors {
		c.bulk.invalidate(id)
	}

	var wg sync.WaitGroup
	for id := range s.monitors {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.GetMonitor(ctx, id); err != nil {
				t.Errorf("GetMonitor(%s): %v", id, err)
			}
		}()
	}
	wg.Wait()

	s.mu.Lock()
	defer s.mu.Unlock()
	total := 0
	for _, n := range s.idCounts {
		if n > bulkMaxIDs {
			t.Errorf("a request carried %d ids, the API takes %d", n, bulkMaxIDs)
		}
		total += n
	}
	if total != 250 || s.singleCalls != 0 {
		t.Errorf("%d ids in reads by id and %d single GETs, want 250 and 0", total, s.singleCalls)
	}
	if s.idCalls > 6 {
		t.Errorf("250 monitors took %d reads by id", s.idCalls)
	}
}

func TestBulkReadFallsBackOnAnOlderAPI(t *testing.T) {
	t.Parallel()
	s := newBulkServer(false, 3)
	c := newBulkClient(t, s, BulkOrganization)
	ctx := context.Background()

	for range 2 {
		for id := range s.monitors {
			m, err := c.GetMonitor(ctx, id)
			if err != nil || m.ID != id {
				t.Fatalf("GetMonitor(%s) = %+v, %v", id, m, err)
			}
		}
	}
	rule, err := c.GetAlertRule(ctx, "m000", "r9")
	if err != nil || rule.Name != "single" {
		t.Fatalf("GetAlertRule = %+v, %v", rule, err)
	}
	if _, err := c.GetMonitor(ctx, "gone"); !IsNotFound(err) {
		t.Errorf("GetMonitor of a missing monitor: %v, want a 404", err)
	}

	list, byID, single, rules := s.counts()
	if list != 1 || byID != 0 {
		t.Errorf("%d listings and %d reads by id on an API without bulk reads, want exactly 1 attempt", list, byID)
	}
	if single != 7 || rules != 1 {
		t.Errorf("%d monitor GETs and %d rule GETs, want 7 and 1", single, rules)
	}

	// A second client of the same key (the next Terraform command in the
	// same process) does not try again.
	other, err := New(Config{BaseURL: c.baseURL.String(), APIKey: testKey, BulkRead: BulkOrganization})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.GetMonitor(ctx, "m000"); err != nil {
		t.Fatal(err)
	}
	if again, _, _, _ := s.counts(); again != 1 {
		t.Errorf("the session forgot that the API has no bulk reads (%d attempts)", again)
	}
}

// An answer that has the right status but not what `include` asked for must
// not be turned into state.
func TestBulkReadRejectsAnAnswerWithoutIncludes(t *testing.T) {
	t.Parallel()
	var listCalls, singleCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/monitors") {
			listCalls.Add(1)
			// The short summary: no config, no alert_rules.
			writeJSON(w, http.StatusOK, map[string]any{"data": []map[string]any{{"id": "m1", "name": "summary"}}, "has_more": false})
			return
		}
		singleCalls.Add(1)
		writeJSON(w, http.StatusOK, map[string]any{"id": "m1", "name": "full", "config": map[string]any{}})
	}))
	t.Cleanup(srv.Close)
	c, err := New(Config{BaseURL: srv.URL + "/api/v1", APIKey: testKey, BulkRead: BulkOrganization})
	if err != nil {
		t.Fatal(err)
	}
	forgetSessionOnCleanup(t, c)
	for range 3 {
		m, err := c.GetMonitor(context.Background(), "m1")
		if err != nil || m.Name != "full" {
			t.Fatalf("GetMonitor = %+v, %v", m, err)
		}
	}
	if listCalls.Load() != 1 || singleCalls.Load() != 3 {
		t.Errorf("%d bulk attempts and %d single GETs, want 1 and 3", listCalls.Load(), singleCalls.Load())
	}
}

// A listing that says "more" without a cursor is used as far as it goes;
// what it lacks is read by id, and nothing is reported missing because of it.
func TestBulkPrefetchTruncated(t *testing.T) {
	t.Parallel()
	var listCalls, idCalls atomic.Int32
	item := func(id string) map[string]any {
		return map[string]any{"id": id, "name": id, "type": "http", "config": map[string]any{}, "alert_rules": []any{}}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ids := r.URL.Query().Get("ids"); ids != "" {
			idCalls.Add(1)
			writeJSON(w, http.StatusOK, map[string]any{"data": []map[string]any{item(ids)}, "has_more": false})
			return
		}
		listCalls.Add(1)
		writeJSON(w, http.StatusOK, map[string]any{"data": []map[string]any{item("first")}, "has_more": true})
	}))
	t.Cleanup(srv.Close)
	c, err := New(Config{BaseURL: srv.URL + "/api/v1", APIKey: testKey, BulkRead: BulkOrganization})
	if err != nil {
		t.Fatal(err)
	}
	forgetSessionOnCleanup(t, c)
	for _, id := range []string{"first", "second"} {
		m, err := c.GetMonitor(context.Background(), id)
		if err != nil || m.ID != id {
			t.Fatalf("GetMonitor(%s) = %+v, %v", id, m, err)
		}
	}
	if listCalls.Load() != 1 || idCalls.Load() != 1 {
		t.Errorf("%d listings and %d reads by id, want 1 and 1", listCalls.Load(), idCalls.Load())
	}
}

func TestBulkReadOffByDefault(t *testing.T) {
	t.Parallel()
	s := newBulkServer(true, 1)
	c := newBulkClient(t, s, BulkOff)
	for range 2 {
		if _, err := c.GetMonitor(context.Background(), "m000"); err != nil {
			t.Fatal(err)
		}
	}
	if list, byID, single, _ := s.counts(); list != 0 || byID != 0 || single != 2 {
		t.Errorf("%d listings, %d reads by id, %d single GETs; want 0, 0, 2", list, byID, single)
	}
}

// A heartbeat's ping_url is state. A bulk item without it is read again.
func TestBulkReadHeartbeatWithoutPingURL(t *testing.T) {
	t.Parallel()
	s := newBulkServer(true, 0)
	s.add("hb", "heartbeat")
	c := newBulkClient(t, s, BulkOrganization)
	if _, err := c.GetMonitor(context.Background(), "hb"); err != nil {
		t.Fatal(err)
	}
	if list, _, single, _ := s.counts(); list != 1 || single != 1 {
		t.Errorf("%d listings and %d single GETs, want 1 and 1", list, single)
	}
}

// A configuration with a few monitors of a large organization reads only
// its own, by id, and never lists the organization.
func TestBulkReadByIDOnlySkipsThePrefetch(t *testing.T) {
	t.Parallel()
	s := newBulkServer(true, 1000)
	srv := httptest.NewServer(http.HandlerFunc(s.handler))
	t.Cleanup(srv.Close)
	c, err := New(Config{BaseURL: srv.URL + "/api/v1", APIKey: testKey, BulkRead: BulkByID})
	if err != nil {
		t.Fatal(err)
	}
	forgetSessionOnCleanup(t, c)
	c.session.limiter.setCeiling(0)
	c.session.limiter.mu.Lock()
	c.session.limiter.configure(100000)
	c.session.limiter.mu.Unlock()

	ctx := context.Background()
	var wg sync.WaitGroup
	var failed atomic.Int64
	for _, id := range []string{"m001", "m002", "m003", "m004", "m005"} {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if m, err := c.GetMonitor(ctx, id); err != nil || m.ID != id {
				failed.Add(1)
			}
		}()
		go func() {
			defer wg.Done()
			if _, err := c.ListAlertRules(ctx, id); err != nil {
				failed.Add(1)
			}
		}()
	}
	wg.Wait()
	if n := failed.Load(); n > 0 {
		t.Fatalf("%d reads failed", n)
	}
	list, byID, single, rules := s.counts()
	if list != 0 {
		t.Errorf("listed the organization %d times, want 0", list)
	}
	if byID == 0 || byID > 2 || single != 0 || rules != 0 {
		t.Errorf("by id %d, single %d, rules %d; want 1–2 reads by id and nothing else", byID, single, rules)
	}
}

// A monitor leaves the cache when its read takes it: a second read of it in
// the same command is a request of its own, and its rules are still served
// from the cache.
func TestBulkReadReleasesAMonitorAfterItsRead(t *testing.T) {
	t.Parallel()
	s := newBulkServer(true, 3)
	s.rulesPerMonitor = 1
	c := newBulkClient(t, s, BulkOrganization)
	ctx := context.Background()
	var id string
	for id = range s.monitors {
		break
	}

	first, err := c.GetMonitor(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	c.bulk.mu.Lock()
	entry := c.bulk.cache[id]
	c.bulk.mu.Unlock()
	if entry == nil || entry.monitor != nil {
		t.Fatalf("after the read the cache holds %+v, want the entry without its monitor", entry)
	}
	if _, err := c.GetAlertRule(ctx, id, "rule-"+id+"-0"); err != nil {
		t.Fatalf("the rule of a read monitor: %v", err)
	}
	second, err := c.GetMonitor(ctx, id)
	if err != nil || second.ID != first.ID {
		t.Fatalf("the second read: %+v, %v", second, err)
	}
	list, byID, single, rules := s.counts()
	if list != 1 || byID != 0 || single != 1 || rules != 0 {
		t.Errorf("requests: %d listings, %d by id, %d monitor GETs, %d rule GETs; want 1, 0, 1, 0", list, byID, single, rules)
	}
}

// refreshLike reads ids the way Terraform refreshes a state: parallelism
// reads at a time, each worker taking the next resource as soon as its read
// is answered. Every monitor is read, and every tenth one also has an alert
// rule that is read.
func refreshLike(t *testing.T, c *Client, ids []string, parallelism int) {
	t.Helper()
	ctx := context.Background()
	work := make(chan func() error)
	var wg sync.WaitGroup
	var failures atomic.Int32
	for range parallelism {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for read := range work {
				if err := read(); err != nil {
					if failures.Add(1) < 5 {
						t.Error(err)
					}
				}
			}
		}()
	}
	for i, id := range ids {
		work <- func() error {
			m, err := c.GetMonitor(ctx, id)
			if err == nil && m.ID != id {
				err = fmt.Errorf("GetMonitor(%s) returned %s", id, m.ID)
			}
			return err
		}
		if i%10 == 0 {
			work <- func() error {
				_, err := c.GetAlertRule(ctx, id, "rule-"+id+"-0")
				return err
			}
		}
	}
	close(work)
	wg.Wait()
	if failures.Load() > 0 {
		t.FailNow()
	}
}

// bulkIDs returns n ids of the fake server's monitors, spread over the
// whole organization.
func bulkIDs(s *bulkServer, n int) []string {
	all := make([]string, 0, len(s.monitors))
	for id := range s.monitors {
		all = append(all, id)
	}
	sort.Strings(all)
	step := max(len(all)/n, 1)
	var out []string
	for i := 0; i < len(all) && len(out) < n; i += step {
		out = append(out, all[i])
	}
	return out
}

// What a refresh costs in BulkAuto, the provider's default, against the cheapest of the two ways to read (by id: about
// N/parallelism requests; the listing: ⌈M/100⌉). A small or targeted plan
// in a large organization pays for its own monitors; a plan of most of the
// organization pays the listing and at most a tenth of it on top.
func TestBulkAutoRequestCounts(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name         string
		organization int // M
		read         int // N
		parallelism  int
		// Upper bounds, and the exact number of listing pages.
		listPages, maxByID, plan int
	}{
		// A -target of one monitor: one request in any organization.
		{name: "one monitor of a large organization", organization: 8000, read: 1, parallelism: 10, listPages: 0, maxByID: 1, plan: 0},
		// A small state in a large organization: its own monitors by id,
		// plus the probe (the listing's first page) and the size.
		{name: "a small plan in a large organization", organization: 8000, read: 50, parallelism: 10, listPages: 1, maxByID: 8, plan: 1},
		// Most of the organization: the listing (80 pages, the probe is
		// the first) and at most a tenth of it by id before.
		{name: "most of a large organization", organization: 8000, read: 7200, parallelism: 10, listPages: 80, maxByID: 8, plan: 1},
		{name: "all of a large organization", organization: 8000, read: 8000, parallelism: 10, listPages: 80, maxByID: 8, plan: 1},
		// An organization of up to 100 monitors: the probe is everything.
		{name: "all of a one-page organization", organization: 60, read: 60, parallelism: 10, listPages: 1, maxByID: 0, plan: 0},
		{name: "one monitor of a one-page organization", organization: 60, read: 1, parallelism: 10, listPages: 0, maxByID: 1, plan: 0},
		// A few pages: the budget for reads by id is zero, so the probe
		// and the size lead straight to the listing.
		{name: "all of a three-page organization", organization: 250, read: 250, parallelism: 10, listPages: 3, maxByID: 0, plan: 1},
		// One read at a time (-parallelism=1): every read by id carries one
		// monitor, and the budget still caps them.
		{name: "a plan read one at a time", organization: 8000, read: 300, parallelism: 1, listPages: 80, maxByID: 8, plan: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newBulkServer(true, tc.organization)
			c := newBulkClient(t, s, BulkAuto)
			refreshLike(t, c, bulkIDs(s, tc.read), tc.parallelism)
			waitForListing(t, c)

			list, byID, single, rules := s.counts()
			s.mu.Lock()
			plan, idCounts := s.planCalls, slices.Clone(s.idCounts)
			s.mu.Unlock()
			t.Logf("%d of %d monitors, -parallelism=%d: %d requests = %d listing pages, %d by id (ids per request %v), %d GET /plan",
				tc.read, tc.organization, tc.parallelism, list+byID+plan+single+rules, list, byID, idCounts, plan)
			if list != tc.listPages {
				t.Errorf("%d listing pages, want %d", list, tc.listPages)
			}
			if byID > tc.maxByID {
				t.Errorf("%d reads by id, want at most %d", byID, tc.maxByID)
			}
			if plan != tc.plan {
				t.Errorf("%d GET /plan, want %d", plan, tc.plan)
			}
			if single != 0 || rules != 0 {
				t.Errorf("%d monitor GETs and %d rule GETs, want none", single, rules)
			}
			// Never more than the listing costs today, and a tenth of it.
			if pages := (tc.organization + 99) / 100; list+byID+plan > pages+pages/10+2 {
				t.Errorf("%d requests, more than the listing (%d pages) and a tenth of it", list+byID+plan, pages)
			}
		})
	}
}

// A small plan in a large organization reads by id, and the reads by id
// carry about -parallelism monitors each.
func TestBulkAutoSmallPlanReadsByID(t *testing.T) {
	t.Parallel()
	s := newBulkServer(true, 8000)
	c := newBulkClient(t, s, BulkAuto)
	refreshLike(t, c, bulkIDs(s, 50), 10)
	s.mu.Lock()
	defer s.mu.Unlock()
	total := 0
	for _, n := range s.idCounts {
		total += n
	}
	// The probe may have answered a monitor or two; the rest came by id.
	if total < 45 || total > 50 {
		t.Errorf("%d monitors read by id, want 45–50", total)
	}
}

// In an apply, the monitors the client created are read by id (the rules
// that adopt a default rule list the monitor's rules) and never start the
// listing of the organization.
func TestBulkAutoCreatedMonitorsNeverStartTheListing(t *testing.T) {
	t.Parallel()
	s := newBulkServer(true, 5000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/monitors") {
			id := fmt.Sprintf("new%04d", len(s.monitors))
			s.add(id, "http")
			writeJSON(w, http.StatusCreated, s.monitorJSON(id, "http"))
			return
		}
		s.handler(w, r)
	}))
	t.Cleanup(srv.Close)
	c, err := New(Config{BaseURL: srv.URL + "/api/v1", APIKey: testKey, BulkRead: BulkAuto})
	if err != nil {
		t.Fatal(err)
	}
	forgetSessionOnCleanup(t, c)
	c.session.limiter.setCeiling(0)
	c.session.limiter.mu.Lock()
	c.session.limiter.configure(100000)
	c.session.limiter.mu.Unlock()

	ctx := context.Background()
	for range 30 {
		m, err := c.CreateMonitor(ctx, MonitorCreate{Name: "x", Type: "http"}, NewIdempotencyKey())
		if err != nil {
			t.Fatal(err)
		}
		if rules, err := c.ListAlertRules(ctx, m.ID); err != nil || len(rules) != 1 {
			t.Fatalf("ListAlertRules of a new monitor = %v, %v", rules, err)
		}
	}
	list, byID, _, _ := s.counts()
	if list != 0 || byID != 30 || s.planCalls != 0 {
		t.Errorf("%d listing pages, %d reads by id, %d GET /plan; want 0, 30, 0", list, byID, s.planCalls)
	}
}

// A list resource reads the objects it found one at a time. Prefetching
// them reads 100 per request, and the reads cost nothing more.
func TestPrefetchMonitors(t *testing.T) {
	t.Parallel()
	for _, mode := range []BulkReadMode{BulkAuto, BulkByID} {
		t.Run(string(mode), func(t *testing.T) {
			t.Parallel()
			s := newBulkServer(true, 1000)
			c := newBulkClient(t, s, mode)
			ids := bulkIDs(s, 250)
			ids = append(ids, ids[0], "gone")
			c.PrefetchMonitors(context.Background(), ids)
			list, byID, _, _ := s.counts()
			if list != 0 || byID != 3 {
				t.Fatalf("prefetching 251 monitors: %d listing pages and %d reads by id, want 0 and 3", list, byID)
			}
			for _, id := range ids[:250] {
				if _, err := c.ListAlertRules(context.Background(), id); err != nil {
					t.Fatal(err)
				}
				if _, err := c.GetMonitor(context.Background(), id); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := c.GetMonitor(context.Background(), "gone"); !IsNotFound(err) {
				t.Errorf("GetMonitor of a monitor that is gone: %v, want a 404", err)
			}
			list, byID, single, rules := s.counts()
			if list != 0 || byID != 3 || single != 1 || rules != 0 || s.planCalls != 0 {
				t.Errorf("after the reads: %d listing pages, %d by id, %d monitor GETs, %d rule GETs, %d GET /plan; want 0, 3, 1, 0, 0", list, byID, single, rules, s.planCalls)
			}
		})
	}
	// In BulkOrganization the listing answers them: nothing is prefetched.
	s := newBulkServer(true, 300)
	c := newBulkClient(t, s, BulkOrganization)
	c.PrefetchMonitors(context.Background(), bulkIDs(s, 50))
	if list, byID, _, _ := s.counts(); list != 0 || byID != 0 {
		t.Errorf("BulkOrganization prefetched: %d listing pages, %d reads by id", list, byID)
	}
}

// The listing answers a read as soon as the page with its monitor has
// arrived, not when the last page has: Terraform's work on the monitors
// read so far overlaps with the rest of the listing.
func TestBulkListingAnswersReadsAsPagesArrive(t *testing.T) {
	t.Parallel()
	s := newBulkServer(true, 300)
	release := make(chan struct{})
	var pages atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("cursor") {
			// Every page after the first waits until the test lets it go.
			<-release
		}
		pages.Add(1)
		s.handler(w, r)
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	c, err := New(Config{BaseURL: srv.URL + "/api/v1", APIKey: testKey, BulkRead: BulkOrganization})
	if err != nil {
		t.Fatal(err)
	}
	forgetSessionOnCleanup(t, c)
	c.session.limiter.setCeiling(0)
	c.session.limiter.mu.Lock()
	c.session.limiter.configure(100000)
	c.session.limiter.mu.Unlock()

	// The fake lists in id order: m000…m099 are on the first page.
	done := make(chan error, 1)
	go func() {
		_, err := c.GetMonitor(context.Background(), "m042")
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the read of a monitor on the first page waited for the whole listing")
	}
	if n := pages.Load(); n > 2 {
		t.Errorf("%d pages were requested, want the first (and the second on its way)", n)
	}
}

// When requests wait for the rate limit, a read by id takes its turn first
// and is put together afterwards: the reads that arrive while it waits
// travel with it. Terraform comes back with the next read some time after
// an answer (here 40 ms, longer than the window); without this, every
// request would carry a read or two.
func TestBulkByIDBatchesFillWhileWaitingForTheLimit(t *testing.T) {
	t.Parallel()
	s := newBulkServer(true, 1000)
	srv := httptest.NewServer(http.HandlerFunc(s.handler))
	t.Cleanup(srv.Close)
	c, err := New(Config{BaseURL: srv.URL + "/api/v1", APIKey: testKey, BulkRead: BulkByID})
	if err != nil {
		t.Fatal(err)
	}
	forgetSessionOnCleanup(t, c)
	// About one request every 100 ms, the burst already spent.
	c.session.limiter.setCeiling(0)
	c.session.limiter.mu.Lock()
	c.session.limiter.configure(612)
	c.session.limiter.bucket.ReserveN(time.Now(), maxBurst)
	c.session.limiter.mu.Unlock()

	ctx := context.Background()
	ids := bulkIDs(s, 100)
	work := make(chan string)
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range work {
				if _, err := c.GetMonitor(ctx, id); err != nil {
					t.Error(err)
				}
				time.Sleep(40 * time.Millisecond)
			}
		}()
	}
	for _, id := range ids {
		work <- id
	}
	close(work)
	wg.Wait()

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.idCalls > 14 {
		t.Errorf("100 reads at -parallelism=10 took %d requests (ids per request %v), want about 10", s.idCalls, s.idCounts)
	}
}

// A bulk read that is requested after a write has dropped the monitor from
// the cache, and answered before the write lands, holds the old state. It
// must not answer reads after the write: here the new rule would be "not
// found" for the rest of the command.
func TestBulkReadDuringAWrite(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	rules := []map[string]any{{"id": "r0", "monitor_id": "m1", "name": "Old", "metric": "success", "is_system": true, "enabled": true}}
	posted, release := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/api/v1")
		switch {
		case path == "/monitors" && r.Method == http.MethodGet:
			mu.Lock()
			current := slices.Clone(rules)
			mu.Unlock()
			item := map[string]any{"id": "m1", "name": "m1", "type": "http", "config": map[string]any{"timeoutSeconds": 30}, "alert_rules": current}
			writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": []any{item}, "has_more": false})
		case path == "/monitors/m1/alert-rules" && r.Method == http.MethodPost:
			close(posted)
			<-release // the write lands only after the read below was answered
			rule := map[string]any{"id": "r-new", "monitor_id": "m1", "name": "New", "metric": "response_time", "enabled": true}
			mu.Lock()
			rules = append(rules, rule)
			mu.Unlock()
			writeJSON(w, http.StatusCreated, rule)
		case strings.HasPrefix(path, "/monitors/m1/alert-rules/"):
			id := strings.TrimPrefix(path, "/monitors/m1/alert-rules/")
			mu.Lock()
			defer mu.Unlock()
			for _, rule := range rules {
				if rule["id"] == id {
					writeJSON(w, http.StatusOK, rule)
					return
				}
			}
			writeError(w, http.StatusNotFound, "not_found", "Alert rule not found")
		default:
			writeError(w, http.StatusNotFound, "not_found", "no such route")
		}
	}))
	t.Cleanup(srv.Close)
	c, err := New(Config{BaseURL: srv.URL + "/api/v1", APIKey: testKey, BulkRead: BulkByID})
	if err != nil {
		t.Fatal(err)
	}
	forgetSessionOnCleanup(t, c)
	c.session.limiter.setCeiling(0)
	c.session.limiter.mu.Lock()
	c.session.limiter.configure(100000)
	c.session.limiter.mu.Unlock()
	ctx := context.Background()

	created := make(chan error, 1)
	go func() {
		_, err := c.CreateAlertRule(ctx, "m1", AlertRuleCreate{Name: "New"}, NewIdempotencyKey())
		created <- err
	}()
	<-posted
	// The write is on its way: a read by id answers with the old rules.
	if before, err := c.ListAlertRules(ctx, "m1"); err != nil || len(before) != 1 {
		t.Fatalf("rules while the write is on its way: %v, %v", before, err)
	}
	close(release)
	if err := <-created; err != nil {
		t.Fatal(err)
	}
	rule, err := c.GetAlertRule(ctx, "m1", "r-new")
	if err != nil || rule.ID != "r-new" {
		t.Fatalf("the rule created by the write: %+v, %v (an answer from before the write was used)", rule, err)
	}
}

// A credential the API does not let use the bulk read (401, 403 on
// include=) switches the bulk read off for the session, as an API without
// it does (400): the reads go one by one and carry the API's own answers.
func TestBulkReadOffWhenRefused(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			t.Parallel()
			var bulkCalls, singleCalls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Has("include") {
					bulkCalls.Add(1)
					writeError(w, status, "forbidden", "not allowed")
					return
				}
				singleCalls.Add(1)
				writeJSON(w, http.StatusOK, map[string]any{"id": "m1", "name": "m1", "config": map[string]any{}})
			}))
			t.Cleanup(srv.Close)
			c, err := New(Config{BaseURL: srv.URL + "/api/v1", APIKey: testKey, BulkRead: BulkOrganization})
			if err != nil {
				t.Fatal(err)
			}
			forgetSessionOnCleanup(t, c)
			for range 3 {
				if _, err := c.GetMonitor(context.Background(), "m1"); err != nil {
					t.Fatal(err)
				}
			}
			if bulkCalls.Load() != 1 || singleCalls.Load() != 3 {
				t.Errorf("%d bulk attempts and %d single GETs, want 1 and 3", bulkCalls.Load(), singleCalls.Load())
			}
		})
	}
}
