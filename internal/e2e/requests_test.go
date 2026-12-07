package e2e_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// bulkConfig is count monitors and a rule on every tenth of them. Heartbeat
// monitors are the strictest case for a bulk read: their ping_url must come
// from the listing too.
const bulkConfig = `
variable "name_prefix" {
  type = string
}

variable "monitors" {
  type = number
}

variable "bulk_read" {
  type    = string
  default = null
}

provider "watchfor" {
  bulk_read = var.bulk_read
}

resource "watchfor_heartbeat_monitor" "job" {
  count = var.monitors
  name  = "${var.name_prefix}job-${count.index}"

  settings {
    schedule_mode  = "period"
    period_seconds = 86400
    grace_seconds  = 3600
  }
}

resource "watchfor_alert_rule" "slow" {
  count      = ceil(var.monitors / 10)
  monitor_id = watchfor_heartbeat_monitor.job[count.index * 10].id
  name       = "Job ${count.index * 10} is slow"
  metric     = "heartbeat.duration_ms"
  operator   = ">"
  value      = "600000"
  severity   = "warning"
}
`

var (
	requestLine  = regexp.MustCompile(`WatchFor API request:.*`)
	logMethod    = regexp.MustCompile(`\bmethod=(\S+)`)
	logPath      = regexp.MustCompile(`\bpath=(\S+)`)
	logQuery     = regexp.MustCompile(`\bquery="?([^\s"]*)`)
	logStatus    = regexp.MustCompile(`\bstatus=(\d+)`)
	monitorPath  = regexp.MustCompile(`^/monitors/[0-9a-f-]{36}$`)
	rulePath     = regexp.MustCompile(`^/monitors/[0-9a-f-]{36}/alert-rules`)
	monitorsPath = "/monitors"
)

// requestCounts is what one CLI command made the provider send, read from
// the provider's debug log.
type requestCounts struct {
	total      int
	listPages  int // GET /monitors?include=… without ids: one page of the whole organization
	idBatches  int // GET /monitors?ids=…
	monitors   int // GET /monitors/{id}
	rules      int // GET /monitors/{id}/alert-rules…
	identity   int // GET /me: who the key belongs to, once per run
	plan       int // GET /plan: the size of the organization (bulk_read = "auto")
	other      []string
	writeCalls int
	// rateLimited are attempts the API answered 429 and the provider
	// repeated: a full window of the key (shared with the other tests of
	// the run), not a request the provider decided to send.
	rateLimited int
}

func countRequests(t *testing.T, logFile string) requestCounts {
	t.Helper()
	raw, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("reading the provider log: %v", err)
	}
	var c requestCounts
	for _, line := range requestLine.FindAllString(string(raw), -1) {
		method, path := logMethod.FindStringSubmatch(line), logPath.FindStringSubmatch(line)
		if method == nil || path == nil {
			t.Fatalf("a request line of the provider log has no method or path: %s", line)
		}
		query := ""
		if q := logQuery.FindStringSubmatch(line); q != nil {
			query = q[1]
		}
		if st := logStatus.FindStringSubmatch(line); st != nil && st[1] == "429" {
			c.rateLimited++
			continue
		}
		c.total++
		switch {
		case method[1] != "GET":
			c.writeCalls++
		case path[1] == monitorsPath && strings.Contains(query, "ids="):
			c.idBatches++
		case path[1] == monitorsPath && strings.Contains(query, "include="):
			c.listPages++
		case monitorPath.MatchString(path[1]):
			c.monitors++
		case rulePath.MatchString(path[1]):
			c.rules++
		case path[1] == "/me":
			c.identity++
		case path[1] == "/plan":
			c.plan++
		default:
			c.other = append(c.other, method[1]+" "+path[1])
		}
	}
	return c
}

// organizationMonitors counts the monitors of the test organization. Other
// tests share it, so the number is larger than what this test creates.
func organizationMonitors(t *testing.T) int {
	t.Helper()
	all, err := acctest.Client(t).ListMonitors(context.Background(), client.MonitorListOptions{})
	if err != nil {
		t.Fatalf("counting the monitors of the organization: %v", err)
	}
	return len(all)
}

// TestRefreshRequestCount measures, against the real API and with the real
// CLI, how many requests a refresh costs, with bulk_read = "organization"
// and with the default, "auto". The provider reads the monitors and alert
// rules of a plan in batches (pages of the organization's listing, or 100
// IDs per request), never one request per object. The only other request
// of a run is GET /me, which tells the provider what the key may do, and in
// "auto" GET /plan, which tells it the size of the organization.
//
// WATCHFOR_E2E_BULK_MONITORS sets the number of monitors (default 12; 190
// makes the listing three pages long on the test organization's plan).
func TestRefreshRequestCount(t *testing.T) {
	setup(t)
	monitors := 12
	if v := os.Getenv("WATCHFOR_E2E_BULK_MONITORS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			t.Fatalf("WATCHFOR_E2E_BULK_MONITORS=%q is not a positive number", v)
		}
		monitors = n
	}
	rules := (monitors + 9) / 10

	w := newWorkdir(t, map[string]string{"name_prefix": acctest.RandomName() + "-", "monitors": strconv.Itoa(monitors)})
	w.write("main.tf", bulkConfig)
	w.write("versions.tf", requiredProviders)
	w.apply()

	plan := func(mode string) (requestCounts, int, int) {
		t.Helper()
		before := organizationMonitors(t)
		logFile := filepath.Join(t.TempDir(), "provider.log")
		env := w.env
		w.env = append(append([]string{}, env...), "TF_LOG_PROVIDER=DEBUG", "TF_LOG_PATH="+logFile)
		if mode != "" {
			w.env = append(w.env, "TF_VAR_bulk_read="+mode)
		}
		out, code := w.run("plan", "-detailed-exitcode", "-no-color")
		w.env = env
		if code != 0 {
			t.Fatalf("the plan after apply (bulk_read %q) is not empty or failed (exit code %d):\n%s", mode, code, out)
		}
		after := organizationMonitors(t)
		got := countRequests(t, logFile)
		t.Logf("bulk_read %q: refresh of %d monitors and %d alert rules (organization: %d monitors): %d requests = %d listing pages, %d GET /me, %d GET /plan, %d ID batches, %d monitor reads, %d rule reads, %d writes, other %v; %d attempts answered 429 and repeated",
			mode, monitors, rules, after, got.total, got.listPages, got.identity, got.plan, got.idBatches, got.monitors, got.rules, got.writeCalls, got.other, got.rateLimited)
		if got.total == 0 {
			t.Fatal("the provider log has no request lines; the measurement did not work")
		}
		if got.monitors != 0 || got.rules != 0 {
			t.Errorf("bulk_read %q: the refresh read %d monitors and %d rule lists one by one; everything should come in batches", mode, got.monitors, got.rules)
		}
		if got.writeCalls != 0 {
			t.Errorf("bulk_read %q: a plan sent %d writes", mode, got.writeCalls)
		}
		if len(got.other) != 0 {
			t.Errorf("bulk_read %q: unexpected requests during a refresh: %v", mode, got.other)
		}
		if got.identity > 1 {
			t.Errorf("bulk_read %q: the provider asked who the key belongs to %d times in one run", mode, got.identity)
		}
		return got, min(before, after), max(before, after)
	}
	pages := func(n int) int { return (n + 99) / 100 }

	// The listing: one request per 100 monitors of the organization.
	got, smallest, largest := plan("organization")
	low, high := pages(smallest), pages(largest)
	if got.listPages < low || got.listPages > high {
		t.Errorf("the refresh took %d listing pages; an organization of %d–%d monitors is %d–%d pages of 100", got.listPages, smallest, largest, low, high)
	}
	// Monitors another test creates while the listing is read are fetched
	// by ID afterwards; this test's own are all in the listing.
	if got.idBatches != 0 || got.plan != 0 {
		t.Errorf("the refresh sent %d requests by ID and %d GET /plan; every monitor of the plan existed before the listing was read", got.idBatches, got.plan)
	}
	if limit := high + 1; got.total > limit {
		t.Errorf("the refresh sent %d requests, more than %s", got.total, fmt.Sprintf("%d listing pages and GET /me", high))
	}

	// The default: never more than the listing, a tenth of it, GET /plan,
	// GET /me and one read by ID that may come before the listing's first
	// page. In an organization of up to 100 monitors that is the first page
	// (and the read by ID before it when Terraform's first read came alone).
	got, _, largest = plan("")
	high = pages(largest)
	if got.listPages > high {
		t.Errorf("the refresh took %d listing pages; the organization is at most %d", got.listPages, high)
	}
	if got.plan > 1 {
		t.Errorf("the refresh asked for the size of the organization %d times", got.plan)
	}
	if limit := high + high/10 + 3; got.total > limit {
		t.Errorf("the refresh sent %d requests, more than %d (the listing of %d pages, a tenth of it, GET /plan, GET /me and one read by ID)", got.total, limit, high)
	}
	// A plan of most of the organization's monitors (the test organization
	// is shared, so this holds only when this test's monitors are most of it)
	// ends with the listing, not with a read by ID per -parallelism monitors.
	if largest <= monitors*2 && got.idBatches > high/10+1 {
		t.Errorf("the refresh sent %d requests by ID for a plan of most of the organization", got.idBatches)
	}
}
