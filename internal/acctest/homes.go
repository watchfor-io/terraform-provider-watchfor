package acctest

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// Homes for tests. Home Assistant registers a home and the provider never
// does, so the requests that create and delete one are here and not in
// internal/client.
//
// A plan has room for a few homes only, and test runs on several CLIs share
// one organization. RegisterHome waits for room; tests with a home are not
// parallel, so that one run needs one at a time.

// HomeCheck is a check of a test home.
type HomeCheck struct {
	Key    string `json:"key"`
	Origin string `json:"origin"`
	Group  string `json:"group"`
	Name   string `json:"name"`
}

// HomeChecks are the checks RegisterHome gives a home, by key: some of the
// presets of the integration, and one check somebody added.
var HomeChecks = []HomeCheck{
	{Key: "backups", Origin: "preset", Group: "system", Name: "Backups"},
	{Key: "batteries_low", Origin: "preset", Group: "batteries_low", Name: "Low batteries"},
	{Key: "leak", Origin: "preset", Group: "safety", Name: "Water leak"},
	{Key: "smoke_gas_co", Origin: "preset", Group: "safety", Name: "Smoke, gas and CO"},
	{Key: "watch_1", Origin: "watch", Group: "watches", Name: "Freezer door"},
	{Key: "zigbee", Origin: "preset", Group: "devices_offline", Name: "Zigbee coordinator"},
}

const (
	homeRoomWait = 10 * time.Minute
	homeRoomPoll = 15 * time.Second
)

// RegisterHome registers a home as Home Assistant does, with HomeChecks,
// and deletes it when the test ends.
func RegisterHome(t *testing.T, name string) *client.Home {
	t.Helper()
	PreCheck(t)
	instance := make([]byte, 32)
	if _, err := rand.Read(instance); err != nil {
		t.Fatal(err)
	}
	body := map[string]any{
		"platform": "home_assistant", "instance_id": hex.EncodeToString(instance), "name": name, "platform_version": "2026.12.1", "integration_version": "0.7.5",
		"time_zone": "Europe/Vilnius", "language": "en", "checks": HomeChecks,
	}
	// client.Home has no field for ping_url, the home's credential, which
	// only this answer carries: it is not kept.
	var home client.Home
	for deadline := time.Now().Add(homeRoomWait); ; time.Sleep(homeRoomPoll) {
		status, err := homeRequest(context.Background(), http.MethodPost, "/homes", body, &home)
		if err == nil {
			break
		}
		if status != http.StatusConflict || time.Now().After(deadline) {
			t.Fatalf("registering a test home: %v", err)
		}
	}
	t.Cleanup(func() {
		if err := DeleteHome(context.Background(), home.ID); err != nil {
			t.Errorf("a test home may be left behind (make sweep removes it): %v", err)
		}
	})
	return &home
}

// DeleteHome deletes a home, as its page in the dashboard does. A home that
// is already gone is not an error.
func DeleteHome(ctx context.Context, id string) error {
	status, err := homeRequest(ctx, http.MethodDelete, "/homes/"+id, nil, nil)
	if status == http.StatusNotFound {
		return nil
	}
	return err
}

// homeRequest sends one request, and sends it again after a 429: these
// requests do not go through the limiter that the provider in tests and
// Client share, so they find the budget of the key used up now and then.
func homeRequest(ctx context.Context, method, path string, body, out any) (int, error) {
	for deadline := time.Now().Add(homeRoomWait); ; {
		status, wait, err := sendHomeRequest(ctx, method, path, body, out)
		if status != http.StatusTooManyRequests || time.Now().Add(wait).After(deadline) {
			return status, err
		}
		time.Sleep(wait)
	}
}

// sendHomeRequest returns the status, and after a 429 how long to wait.
func sendHomeRequest(ctx context.Context, method, path string, body, out any) (int, time.Duration, error) {
	base, err := client.ParseBaseURL(os.Getenv(EnvAPIURL))
	if err != nil {
		return 0, 0, err
	}
	if IsProductionHost(base.Hostname()) {
		return 0, 0, fmt.Errorf("%s points at the production API; tests and sweepers must use a test system", EnvAPIURL)
	}
	var payload io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, 0, err
		}
		payload = bytes.NewReader(raw)
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(base.String(), "/")+path, payload) //nolint:gosec // the API the person running the tests names in the environment
	if err != nil {
		return 0, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+os.Getenv(EnvAPIKey))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req) //nolint:gosec // see above
	if err != nil {
		return 0, 0, fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= http.StatusBadRequest {
		var failure struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&failure)
		return resp.StatusCode, homeRetryAfter(resp), fmt.Errorf("%s %s returned %d: %s", method, path, resp.StatusCode, failure.Error.Message)
	}
	if out == nil {
		return resp.StatusCode, 0, nil
	}
	return resp.StatusCode, 0, json.NewDecoder(resp.Body).Decode(out)
}

// homeRetryAfter reads Retry-After, in seconds. Without one it is the
// interval homes are waited for.
func homeRetryAfter(resp *http.Response) time.Duration {
	if seconds, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	return homeRoomPoll
}
