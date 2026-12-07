// Package acctest is shared by the acceptance tests: the provider factory,
// the pre-check, names for test objects and an API client for what a test
// does outside Terraform (drift, verification, cleanup).
//
// Acceptance tests create real objects. They run only with TF_ACC=1 and
// read the API to use from the environment, never from this repository:
//
//	WATCHFOR_API_URL   root of a non-production API, e.g. a staging system
//	WATCHFOR_API_KEY   a key with the write scope for a dedicated test organization
//	WATCHFOR_API_KEY_READONLY (optional) a read-scope key of the same organization
//
// Every object a test creates has a name that starts with NamePrefix, which
// is what the sweepers delete, once it is old enough (see Sweepable).
package acctest

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/provider"
)

// NamePrefix starts the name of every object an acceptance test creates.
const NamePrefix = "tf-acc-"

// Environment variables the acceptance tests read.
const (
	EnvAPIURL         = "WATCHFOR_API_URL"
	EnvAPIKey         = "WATCHFOR_API_KEY"          //nolint:gosec // the name of an environment variable, not a credential
	EnvReadOnlyAPIKey = "WATCHFOR_API_KEY_READONLY" //nolint:gosec // the name of an environment variable, not a credential
	// EnvSweepMinAge overrides how old an object must be before a sweeper
	// deletes it: a Go duration such as "30m", or "0" for everything.
	EnvSweepMinAge = "WATCHFOR_SWEEP_MIN_AGE"
)

// sweepMinAge is longer than the longest test run. Runs on several CLIs
// share one test organization, and each sweeps when it ends: without an
// age limit the first run to finish would delete the objects of the others.
const sweepMinAge = 2 * time.Hour

// Sweepable reports whether a sweeper may delete an object created at
// createdAt (RFC 3339): it must be older than two hours, or than
// WATCHFOR_SWEEP_MIN_AGE. An object without a readable creation time is
// kept: leaving garbage is better than deleting what a running test owns.
func Sweepable(createdAt string) bool {
	minAge := sweepMinAge
	if v := os.Getenv(EnvSweepMinAge); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return false
		}
		minAge = d
	}
	created, err := time.Parse(time.RFC3339, createdAt)
	if err != nil {
		return false
	}
	return time.Since(created) >= minAge
}

// ProtoV6ProviderFactories runs the provider in the test process.
var ProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"watchfor": providerserver.NewProtocol6WithError(provider.New("test")()),
}

// PreCheck fails the test when the environment an acceptance test needs is
// missing. The production API is refused: these tests create and delete.
func PreCheck(t *testing.T) {
	t.Helper()
	if os.Getenv(EnvAPIKey) == "" {
		t.Fatalf("%s must be set for acceptance tests (a write key of a dedicated test organization)", EnvAPIKey)
	}
	url := os.Getenv(EnvAPIURL)
	if url == "" {
		t.Fatalf("%s must be set for acceptance tests: they never run against the default (production) API", EnvAPIURL)
	}
	if base, err := client.ParseBaseURL(url); err != nil {
		t.Fatalf("%s: %v", EnvAPIURL, err)
	} else if IsProductionHost(base.Hostname()) {
		t.Fatalf("%s points at the production API; acceptance tests must use a test system", EnvAPIURL)
	}
}

// IsProductionHost reports whether host is watchfor.io or one of its
// subdomains: anything there may be production, and tests and sweepers
// create and delete. Test systems live under other domains.
func IsProductionHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	return host == "watchfor.io" || strings.HasSuffix(host, ".watchfor.io")
}

// RandomName returns a unique object name: NamePrefix and ten random
// characters. Monitor names are limited to 50 characters; keep suffixes
// added to it short.
func RandomName() string {
	return NamePrefix + acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum)
}

// TimedName is RandomName for objects the API gives no creation time
// (on-call schedules, escalation policies): the name carries it, so that a
// sweeper can tell an abandoned object from one a running test owns. The
// form is NamePrefix, six characters of time (seconds since 1970 in base
// 36) and six random characters.
func TimedName() string {
	return NamePrefix + timeStamp(time.Now()) + strings.ToLower(acctest.RandStringFromCharSet(6, acctest.CharSetAlphaNum))
}

func timeStamp(t time.Time) string {
	stamp := strconv.FormatInt(t.Unix(), 36)
	return strings.Repeat("0", max(0, 6-len(stamp))) + stamp
}

var timedName = regexp.MustCompile(`^` + NamePrefix + `([0-9a-z]{6})[0-9a-z]{6}(-|$)`)

// SweepableName is Sweepable for an object named by TimedName, or by an
// example that the end-to-end test gave such a prefix (TimedName, a dash,
// the example's own name). Any other name is kept: a name from RandomName
// has ten characters, not twelve, and is never read as a time.
func SweepableName(name string) bool {
	m := timedName.FindStringSubmatch(name)
	if m == nil {
		return false
	}
	seconds, err := strconv.ParseInt(m[1], 36, 64)
	if err != nil {
		return false
	}
	return Sweepable(time.Unix(seconds, 0).UTC().Format(time.RFC3339))
}

var (
	membersOnce sync.Once
	members     []client.Member
	errMembers  error
)

// Members returns the members of the test organization, sorted by email
// address. On-call tests need people to put on call: the organization must
// have at least want of them.
func Members(t *testing.T, want int) []client.Member {
	t.Helper()
	c := Client(t)
	membersOnce.Do(func() {
		members, errMembers = c.ListMembers(context.Background())
		sort.Slice(members, func(i, j int) bool { return members[i].Email < members[j].Email })
	})
	if errMembers != nil {
		t.Fatalf("listing the members of the test organization: %v", errMembers)
	}
	if len(members) < want {
		t.Fatalf("the test organization has %d members; on-call tests need %d. Add members (people with an account) to it.", len(members), want)
	}
	return members
}

var (
	clientOnce sync.Once
	testClient *client.Client
	errClient  error
)

// Client returns an API client for the test organization. It shares the
// rate limiter with the provider under test, which runs in the same process
// with the same key.
func Client(t *testing.T) *client.Client {
	t.Helper()
	c, err := newClient()
	if err != nil {
		t.Fatalf("acceptance test API client: %v", err)
	}
	return c
}

// SweepClient is Client for sweepers, which have no *testing.T.
func SweepClient() (*client.Client, error) {
	return newClient()
}

func newClient() (*client.Client, error) {
	clientOnce.Do(func() {
		if os.Getenv(EnvAPIURL) == "" || os.Getenv(EnvAPIKey) == "" {
			errClient = fmt.Errorf("%s and %s must be set", EnvAPIURL, EnvAPIKey)
			return
		}
		// Sweepers delete: like PreCheck, never against production.
		base, err := client.ParseBaseURL(os.Getenv(EnvAPIURL))
		if err != nil {
			errClient = fmt.Errorf("%s: %w", EnvAPIURL, err)
			return
		}
		if IsProductionHost(base.Hostname()) {
			errClient = fmt.Errorf("%s points at the production API; tests and sweepers must use a test system", EnvAPIURL)
			return
		}
		testClient, errClient = client.New(client.Config{
			BaseURL:   os.Getenv(EnvAPIURL),
			APIKey:    os.Getenv(EnvAPIKey),
			UserAgent: "terraform-provider-watchfor/test (acceptance)",
		})
	})
	return testClient, errClient
}

var (
	locationsOnce sync.Once
	locations     []client.Location
	errLocations  error
)

// MonitoringLocationID returns the ID of a monitoring (non-browser)
// location of the test system.
func MonitoringLocationID(t *testing.T) string {
	t.Helper()
	return locationID(t, false)
}

// BrowserLocationID returns the ID of a browser location of the test
// system.
func BrowserLocationID(t *testing.T) string {
	t.Helper()
	return locationID(t, true)
}

func locationID(t *testing.T, browser bool) string {
	t.Helper()
	c := Client(t)
	locationsOnce.Do(func() {
		locations, errLocations = c.ListLocations(context.Background())
	})
	if errLocations != nil {
		t.Fatalf("listing locations: %v", errLocations)
	}
	// Prefer a location in Europe: the test system's main probers are there.
	var fallback string
	for _, loc := range locations {
		if loc.Browser != browser {
			continue
		}
		if loc.Region == "Europe" {
			return loc.ID
		}
		if fallback == "" {
			fallback = loc.ID
		}
	}
	if fallback == "" {
		t.Fatalf("the test system has no location with browser = %v", browser)
	}
	return fallback
}
