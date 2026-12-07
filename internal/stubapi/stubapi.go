// Package stubapi is an in-memory stand-in for the part of the WatchFor API
// that a configuration of many monitors uses: GET /me, GET /plan (the number
// of monitors, which the provider's bulk read asks for), monitors (create,
// read, bulk read, update, delete) and their default alert rules. It exists
// to measure Terraform and the provider at a scale the real API's request
// limit makes impractical to test against (internal/e2e scale_test.go), and
// it answers like the API in what the provider reads: the stored request,
// server defaults for what the request left out, config and alert rules in
// bulk answers, cursors.
//
// It is not a fake for correctness tests of the API's rules; acceptance
// tests run against a real API.
package stubapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// OrganizationID is the organization every key belongs to.
const OrganizationID = "00000000-0000-4000-8000-00000000a11d"

// Server is the stub. Use Handler with an HTTP server on a loopback address.
type Server struct {
	mu       sync.Mutex
	monitors map[string]*monitor
	order    []string // creation order, for stable pages
	next     uint64

	// Counters, for the measurements.
	Requests   atomic.Int64
	Creates    atomic.Int64
	FirstWrite atomic.Int64 // unix nanoseconds of the first write; 0 before
}

type monitor struct {
	ID, Name, Type, Target, Status, SchedulingStrategy, CreatedAt string
	Description                                                   *string
	IntervalSeconds                                               int64
	Active                                                        bool
	Locations, Tags, RequiredCaps                                 []string
	Config                                                        map[string]any
	PingURL                                                       *string
	AlertRules                                                    []rule
}

type rule struct {
	ID                    string   `json:"id"`
	MonitorID             string   `json:"monitor_id"`
	Name                  string   `json:"name"`
	Metric                string   `json:"metric"`
	Operator              string   `json:"operator"`
	Value                 string   `json:"value"`
	Severity              string   `json:"severity"`
	FailureThreshold      int64    `json:"failure_threshold"`
	MinFailedProbes       int64    `json:"min_failed_probes"`
	DurationWindowSeconds int64    `json:"duration_window_seconds"`
	Regions               []string `json:"regions"`
	Enabled               bool     `json:"enabled"`
	IsSystem              bool     `json:"is_system"`
}

// New returns an empty stub.
func New() *Server {
	return &Server{monitors: map[string]*monitor{}}
}

// Len is the number of monitors.
func (s *Server) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.monitors)
}

func (s *Server) newID() string {
	s.next++
	return fmt.Sprintf("00000000-0000-4000-8000-%012x", s.next)
}

// Handler serves the API under /api/v1.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.Requests.Add(1)
		// A limit no configuration reaches: the measurement is of
		// Terraform and the provider, not of the API's limiter.
		w.Header().Set("X-RateLimit-Limit", "1000000")
		w.Header().Set("X-RateLimit-Remaining", "999999")
		w.Header().Set("Content-Type", "application/json")
		path := strings.TrimPrefix(r.URL.Path, "/api/v1")
		parts := strings.Split(strings.Trim(path, "/"), "/")
		switch {
		case path == "/me":
			writeJSON(w, http.StatusOK, map[string]any{
				"organization": map[string]any{"id": OrganizationID, "name": "Stub", "slug": "stub"},
				"scope":        "write",
			})
		case path == "/plan":
			writeJSON(w, http.StatusOK, map[string]any{
				"object": "plan", "name": "Stub", "limits": map[string]any{"max_monitors": -1},
				"usage": map[string]any{"monitors": s.Len()},
			})
		case path == "/monitors" && r.Method == http.MethodPost:
			s.create(w, r)
		case path == "/monitors" && r.Method == http.MethodGet:
			s.list(w, r)
		case len(parts) == 2 && parts[0] == "monitors" && r.Method == http.MethodGet:
			s.withMonitor(w, parts[1], func(m *monitor) { writeJSON(w, http.StatusOK, s.view(m, false)) })
		case len(parts) == 2 && parts[0] == "monitors" && r.Method == http.MethodPatch:
			s.update(w, r, parts[1])
		case len(parts) == 2 && parts[0] == "monitors" && r.Method == http.MethodDelete:
			s.markWrite()
			s.mu.Lock()
			delete(s.monitors, parts[1])
			s.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
		case len(parts) == 3 && parts[0] == "monitors" && parts[2] == "alert-rules" && r.Method == http.MethodGet:
			s.withMonitor(w, parts[1], func(m *monitor) {
				writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": m.AlertRules, "has_more": false})
			})
		default:
			writeError(w, http.StatusNotFound, "not_found", "the stub does not serve "+r.Method+" "+path)
		}
	})
}

func (s *Server) markWrite() {
	s.FirstWrite.CompareAndSwap(0, time.Now().UnixNano())
}

func (s *Server) withMonitor(w http.ResponseWriter, id string, f func(*monitor)) {
	s.mu.Lock()
	m, ok := s.monitors[id]
	s.mu.Unlock()
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "monitor not found")
		return
	}
	f(m)
}

type createBody struct {
	Name               string         `json:"name"`
	Type               string         `json:"type"`
	Target             *string        `json:"target"`
	Interval           *int64         `json:"interval"`
	Locations          []string       `json:"locations"`
	SchedulingStrategy *string        `json:"schedulingStrategy"`
	Tags               []string       `json:"tags"`
	Description        *string        `json:"description"`
	Config             map[string]any `json:"config"`
	IsPaused           *bool          `json:"isPaused"`
}

func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	s.markWrite()
	s.Creates.Add(1)
	var in createBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	m := &monitor{
		Name: in.Name, Type: in.Type, Description: in.Description,
		IntervalSeconds: 300, Active: true, Status: "unknown", SchedulingStrategy: "roundrobin",
		Locations: in.Locations, Tags: in.Tags, Config: in.Config, RequiredCaps: []string{},
		CreatedAt: time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
	}
	if in.Target != nil {
		m.Target = *in.Target
	}
	if in.Interval != nil {
		m.IntervalSeconds = *in.Interval
	}
	if in.SchedulingStrategy != nil {
		m.SchedulingStrategy = *in.SchedulingStrategy
	}
	if in.IsPaused != nil && *in.IsPaused {
		m.Active = false
	}
	if m.Locations == nil {
		m.Locations = []string{}
	}
	if m.Tags == nil {
		m.Tags = []string{}
	}
	if m.Config == nil {
		m.Config = map[string]any{}
	}
	s.mu.Lock()
	m.ID = s.newID()
	m.AlertRules = s.defaultRules(m)
	s.monitors[m.ID] = m
	s.order = append(s.order, m.ID)
	s.mu.Unlock()
	writeJSON(w, http.StatusCreated, s.view(m, false))
}

// defaultRules are the default rules of an HTTP monitor, with the accepted
// status codes of the config in the status rule, as the API creates them.
func (s *Server) defaultRules(m *monitor) []rule {
	if m.Type != "http" {
		return []rule{}
	}
	status := `["2xx", "3xx"]`
	if codes, ok := m.Config["acceptedStatusCodes"].([]any); ok && len(codes) > 0 {
		b, _ := json.Marshal(codes)
		status = string(b)
	}
	threshold := int64(3)
	if n, ok := m.Config["confirmationThreshold"].(float64); ok {
		threshold = int64(n)
	}
	mk := func(name, metric, op, value string) rule {
		return rule{
			ID: s.newID(), MonitorID: m.ID, Name: name, Metric: metric, Operator: op, Value: value,
			Severity: "critical", FailureThreshold: threshold, MinFailedProbes: 1, Regions: []string{}, Enabled: true, IsSystem: true,
		}
	}
	return []rule{
		mk("Availability Check", "success", "==", "false"),
		mk("Unexpected Status Code", "status_code", "not_in_groups", status),
	}
}

func (s *Server) update(w http.ResponseWriter, r *http.Request, id string) {
	s.markWrite()
	var in map[string]json.RawMessage
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	s.mu.Lock()
	m, ok := s.monitors[id]
	if !ok {
		s.mu.Unlock()
		writeError(w, http.StatusNotFound, "not_found", "monitor not found")
		return
	}
	for key, raw := range in {
		switch key {
		case "name":
			_ = json.Unmarshal(raw, &m.Name)
		case "target":
			_ = json.Unmarshal(raw, &m.Target)
		case "description":
			_ = json.Unmarshal(raw, &m.Description)
		case "interval":
			_ = json.Unmarshal(raw, &m.IntervalSeconds)
		case "locations":
			_ = json.Unmarshal(raw, &m.Locations)
		case "tags":
			_ = json.Unmarshal(raw, &m.Tags)
		case "config":
			var patch map[string]any
			_ = json.Unmarshal(raw, &patch)
			for k, v := range patch {
				if v == nil {
					delete(m.Config, k)
				} else {
					m.Config[k] = v
				}
			}
		}
	}
	view := s.view(m, false)
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, view)
}

// view is a monitor as the API returns it; with include, the bulk form.
func (s *Server) view(m *monitor, include bool) map[string]any {
	out := map[string]any{
		"id": m.ID, "object": "monitor", "name": m.Name, "type": m.Type, "target": m.Target,
		"description": m.Description, "interval_seconds": m.IntervalSeconds, "active": m.Active,
		"status": m.Status, "scheduling_strategy": m.SchedulingStrategy, "locations": m.Locations,
		"tags": m.Tags, "config": m.Config, "required_capabilities": m.RequiredCaps,
		"ping_url": m.PingURL, "created_at": m.CreatedAt,
	}
	if include {
		out["alert_rules"] = m.AlertRules
	}
	return out
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	include := q.Get("include") != ""
	s.mu.Lock()
	defer s.mu.Unlock()
	if ids := q.Get("ids"); ids != "" {
		var data []map[string]any
		for _, id := range strings.Split(ids, ",") {
			if m, ok := s.monitors[id]; ok {
				data = append(data, s.view(m, include))
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": nonNil(data), "has_more": false})
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	start := 0
	if c := q.Get("cursor"); c != "" {
		start, _ = strconv.Atoi(c)
	}
	// Newest first, as the API lists.
	ids := make([]string, 0, len(s.order))
	for i := len(s.order) - 1; i >= 0; i-- {
		if _, ok := s.monitors[s.order[i]]; ok {
			ids = append(ids, s.order[i])
		}
	}
	tag, typ, search := q.Get("tag"), q.Get("type"), q.Get("q")
	if tag != "" || typ != "" || search != "" {
		filtered := ids[:0]
		for _, id := range ids {
			m := s.monitors[id]
			if (typ == "" || m.Type == typ) && (search == "" || strings.Contains(m.Name, search)) && (tag == "" || slices.Contains(m.Tags, tag)) {
				filtered = append(filtered, id)
			}
		}
		ids = filtered
	}
	end := min(start+limit, len(ids))
	data := make([]map[string]any, 0, max(end-start, 0))
	for _, id := range ids[min(start, end):end] {
		data = append(data, s.view(s.monitors[id], include))
	}
	page := map[string]any{"object": "list", "data": data, "has_more": end < len(ids)}
	if end < len(ids) {
		page["next_cursor"] = strconv.Itoa(end)
	}
	writeJSON(w, http.StatusOK, page)
}

func nonNil(data []map[string]any) []map[string]any {
	if data == nil {
		return []map[string]any{}
	}
	return data
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

// snapshot is what Save writes and Load reads.
type snapshot struct {
	Monitors map[string]*monitor `json:"monitors"`
	Order    []string            `json:"order"`
	Next     uint64              `json:"next"`
}

// Save writes the stub's monitors to a file, for a later Load: a scale
// measurement that needs thousands of existing monitors then does not have
// to create them first.
func (s *Server) Save(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := json.Marshal(snapshot{Monitors: s.monitors, Order: s.order, Next: s.next})
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

// Load replaces the stub's monitors with those of a file written by Save.
func (s *Server) Load(path string) error {
	data, err := os.ReadFile(path) //nolint:gosec // a path the test chose (WATCHFOR_SCALE_SEED)
	if err != nil {
		return err
	}
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.monitors, s.order, s.next = snap.Monitors, snap.Order, snap.Next
	return nil
}
