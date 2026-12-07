package provider_test

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/catalog"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// monitorAddr is the address of the HTTP monitor most tests use.
const monitorAddr = "watchfor_http_monitor.test"

// monitorAddrOf is the address of the monitor of a type that monitorHCL
// renders.
func monitorAddrOf(typ string) string { return "watchfor_" + typ + "_monitor.test" }

// skipUnlessAcc skips before a test touches the API to prepare its
// configuration; resource.Test would skip only later.
func skipUnlessAcc(t *testing.T) {
	t.Helper()
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC=1 and the WATCHFOR_* variables to run it")
	}
	acctest.PreCheck(t)
}

// monitorHCL renders the monitor resource of a type, named test, from
// attribute lines.
func monitorHCL(typ string, lines ...string) string {
	return "resource \"watchfor_" + typ + "_monitor\" \"test\" {\n  " + strings.Join(lines, "\n  ") + "\n}\n"
}

func quote(s string) string { return fmt.Sprintf("%q", s) }

// settingsBlock renders a block of settings: `settings` of a monitor, the
// type's block of a notification channel.
func settingsBlock(name string, args ...string) string {
	return name + " {\n    " + strings.Join(args, "\n    ") + "\n  }"
}

// The life of one monitor: create, import, update in place (including
// removing a setting, which must reset it on the server), drift repaired,
// deleted outside Terraform and recreated, and a move to another type (a
// delete and a create: the API cannot change a monitor's type).
func TestAccMonitor_lifecycle(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	loc := acctest.MonitoringLocationID(t)
	var id string

	base := []string{
		`target    = "https://watchfor.io"`,
		`locations = [` + quote(loc) + `]`,
	}
	created := monitorHCL("http", append(base,
		`name        = `+quote(name),
		`interval    = 300`,
		`tags        = ["tf-acc", "team:web"]`,
		`description = "Created by an acceptance test"`,
		`settings {
    method           = "GET"
    timeout_seconds  = 10
    follow_redirects = false
    request_headers = [
      { key = "X-Probe", value = "terraform" },
      { key = "Accept", value = "text/html" },
    ]
  }`)...)
	updated := monitorHCL("http", append(base,
		`name     = `+quote(name+"-2"),
		`interval = 600`,
		`tags     = ["tf-acc"]`,
		`settings {
    method          = "HEAD"
    timeout_seconds = 12.5
    request_headers = [
      { key = "X-Probe", value = "terraform-2" },
    ]
  }`)...)

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMonitorsDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config: created,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr(monitorAddr, "id", regexp.MustCompile(`^[0-9a-f-]{36}$`)),
					resource.TestCheckResourceAttr(monitorAddr, "name", name),
					resource.TestCheckResourceAttr(monitorAddr, "interval", "300"),
					resource.TestCheckResourceAttr(monitorAddr, "tags.#", "2"),
					resource.TestCheckResourceAttr(monitorAddr, "settings.method", "GET"),
					resource.TestCheckResourceAttr(monitorAddr, "settings.timeout_seconds", "10"),
					resource.TestCheckResourceAttr(monitorAddr, "settings.follow_redirects", "false"),
					resource.TestCheckResourceAttr(monitorAddr, "settings.request_headers.#", "2"),
					// Left to the server: known after apply, then stable.
					resource.TestCheckResourceAttr(monitorAddr, "scheduling_strategy", "roundrobin"),
					resource.TestCheckResourceAttr(monitorAddr, "paused", "false"),
					resource.TestCheckResourceAttr(monitorAddr, "notification_group_ids.#", "1"),
					resource.TestCheckResourceAttrSet(monitorAddr, "created_at"),
					resource.TestCheckNoResourceAttr(monitorAddr, "ping_url"),
					// Not set, so not tracked, although the server has a value.
					resource.TestCheckNoResourceAttr(monitorAddr, "settings.auth_type"),
					resource.TestCheckNoResourceAttr(monitorAddr, "settings.ip_version"),
					func(s *terraform.State) error {
						var err error
						id, err = monitorID(s, monitorAddr)
						return err
					},
					testAccCheckMonitor(t, monitorAddr, func(m *client.Monitor, cfg map[string]any) error {
						if m.Name != name || m.IntervalSeconds != 300 || !m.Active {
							return fmt.Errorf("API monitor = %+v", m)
						}
						if cfg["followRedirects"] != false || fmt.Sprint(cfg["timeoutSeconds"]) != "10" {
							return fmt.Errorf("API config = %v", cfg)
						}
						return nil
					}),
				),
			},
			{
				// Import reads everything the server has, so the settings
				// object differs from the subset the configuration wrote.
				ResourceName:            monitorAddr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"settings"},
			},
			{
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(monitorAddr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(monitorAddr, "name", name+"-2"),
					resource.TestCheckResourceAttr(monitorAddr, "interval", "600"),
					resource.TestCheckResourceAttr(monitorAddr, "tags.#", "1"),
					resource.TestCheckNoResourceAttr(monitorAddr, "description"),
					resource.TestCheckResourceAttr(monitorAddr, "settings.method", "HEAD"),
					resource.TestCheckResourceAttr(monitorAddr, "settings.timeout_seconds", "12.5"),
					resource.TestCheckNoResourceAttr(monitorAddr, "settings.follow_redirects"),
					resource.TestCheckResourceAttr(monitorAddr, "settings.request_headers.#", "1"),
					func(s *terraform.State) error {
						got, err := monitorID(s, monitorAddr)
						if err == nil && got != id {
							err = fmt.Errorf("the monitor was replaced (%s → %s) by an in-place change", id, got)
						}
						return err
					},
					testAccCheckMonitor(t, monitorAddr, func(m *client.Monitor, cfg map[string]any) error {
						if m.Description != nil && *m.Description != "" {
							return fmt.Errorf("description was not cleared: %q", *m.Description)
						}
						// Removing the attribute hands the setting back to the
						// server: the key is gone (or back at its default).
						if v, ok := cfg["followRedirects"]; ok && v != true {
							return fmt.Errorf("followRedirects = %v after the attribute was removed, want it unset or the default true", v)
						}
						return nil
					}),
				),
			},
			{
				// Drift: someone edits the monitor in the dashboard.
				PreConfig: func() {
					_, err := acctest.Client(t).UpdateMonitor(context.Background(), id, client.MonitorUpdate{
						Name:   client.Value(name + "-edited"),
						Tags:   client.Value([]string{"tf-acc", "manual"}),
						Config: map[string]any{"method": "POST", "ipVersion": "ip4"},
					})
					if err != nil {
						t.Fatalf("changing the monitor outside Terraform: %v", err)
					}
				},
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(monitorAddr, plancheck.ResourceActionUpdate)},
				},
				Check: testAccCheckMonitor(t, monitorAddr, func(m *client.Monitor, cfg map[string]any) error {
					if m.Name != name+"-2" || len(m.Tags) != 1 || cfg["method"] != "HEAD" {
						return fmt.Errorf("drift was not repaired: name %q tags %v method %v", m.Name, m.Tags, cfg["method"])
					}
					// ip_version is not in the configuration: not managed, left alone.
					if cfg["ipVersion"] != "ip4" {
						return fmt.Errorf("an unmanaged setting was changed: ipVersion = %v", cfg["ipVersion"])
					}
					return nil
				}),
			},
			{
				// Deleted outside Terraform: the next apply creates it again.
				PreConfig: func() {
					if err := acctest.Client(t).DeleteMonitor(context.Background(), id); err != nil {
						t.Fatalf("deleting the monitor outside Terraform: %v", err)
					}
				},
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(monitorAddr, plancheck.ResourceActionCreate)},
				},
				Check: func(s *terraform.State) error {
					got, err := monitorID(s, monitorAddr)
					if err == nil && got == id {
						err = fmt.Errorf("the deleted monitor %s is still in state", id)
					}
					return err
				},
			},
			{
				// Another type is another resource: the HTTP monitor is
				// deleted and a TCP monitor created.
				Config: monitorHCL("tcp",
					`name      = `+quote(name+"-2"),
					`target    = "watchfor.io:443"`,
					`locations = [`+quote(loc)+`]`,
					settingsBlock("settings", `tls = true`),
				),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(monitorAddr, plancheck.ResourceActionDestroy),
						plancheck.ExpectResourceAction(monitorAddrOf("tcp"), plancheck.ResourceActionCreate),
					},
				},
				Check: resource.TestCheckResourceAttr(monitorAddrOf("tcp"), "settings.tls", "true"),
			},
		},
	})
}

// One apply and one import per type, for the types whose settings exercise
// a different part of the conversion. The test framework fails a step when
// the plan after its apply is not empty, which is the point of these.
func TestAccMonitor_types(t *testing.T) {
	skipUnlessAcc(t)
	loc := quote(acctest.MonitoringLocationID(t))

	cases := map[string]struct {
		typ    string
		lines  []string
		ignore []string
		checks []resource.TestCheckFunc
	}{
		"http_keyword": {
			typ: "http",
			lines: []string{`target = "https://watchfor.io"`, `locations = [` + loc + `]`,
				`settings {
    keyword_value            = "WatchFor"
    keyword_mode             = "contains"
    keyword_pattern_type     = "text"
    keyword_case_insensitive = true
    expiry_reminder_days     = [14, 3]
  }`},
			ignore: []string{"settings"},
		},
		"api": {
			typ: "api",
			lines: []string{`target = "https://watchfor.io/api/v1/meta/monitor-types"`, `locations = [` + loc + `]`, `paused = true`,
				`settings {
    method       = "POST"
    request_body = jsonencode({ ping = true })
    request_headers = [
      { key = "Content-Type", value = "application/json" },
      { key = "Authorization", value = "Bearer tf-acc-literal-token" },
    ]
    assertions = [
      { source = "status_code", operator = "eq", value = "200" },
      { source = "json_body", property = "$.object", operator = "eq", value = "list" },
      { source = "header", property = "content-type", operator = "exists" },
    ]
    extractions = [
      { name = "has_more", path = "$.has_more" },
    ]
  }`},
			ignore: []string{"settings"},
		},
		"heartbeat": {
			typ: "heartbeat",
			lines: []string{`settings {
    schedule_mode  = "period"
    period_seconds = 3600
    grace_seconds  = 600
  }`},
			ignore: []string{"settings"},
			checks: []resource.TestCheckFunc{
				// The ping path carries the token: only the sensitive ping_url has it.
				resource.TestMatchResourceAttr(monitorAddrOf("heartbeat"), "ping_url", regexp.MustCompile(`^https://.+/p/`)),
			},
		},
		"ssl": {
			typ: "ssl",
			lines: []string{`target = "watchfor.io"`, `interval = 3600`, `locations = [` + loc + `]`,
				`settings {
    port                 = 443
    expiry_reminder_days = [30, 7, 1]
  }`},
			ignore: []string{"settings"},
		},
		"dns": {
			typ: "dns",
			lines: []string{`target = "watchfor.io"`, `locations = [` + loc + `]`,
				`settings {
    query_type      = "MX"
    capture_records = true
    resolver        = "1.1.1.1"
  }`},
			ignore: []string{"settings"},
		},
		"tcp": {
			typ:    "tcp",
			lines:  []string{`target = "watchfor.io:443"`, `locations = [` + loc + `]`, settingsBlock("settings", `tls = true`, `timeout_seconds = 5`)},
			ignore: []string{"settings"},
		},
		"icmp": {
			typ:    "icmp",
			lines:  []string{`target = "watchfor.io"`, `locations = [` + loc + `]`, settingsBlock("settings", `count = 3`, `packet_size = 64`)},
			ignore: []string{"settings"},
		},
		"no_settings_object": {
			typ:   "http",
			lines: []string{`target = "https://watchfor.io"`, `locations = [` + loc + `]`},
			// Import fills the object the configuration does not have.
			ignore: []string{"settings"},
		},
	}

	for label, tc := range cases {
		t.Run(label, func(t *testing.T) {
			name := acctest.RandomName()
			config := monitorHCL(tc.typ, append([]string{`name = ` + quote(name)}, tc.lines...)...)
			addr := monitorAddrOf(tc.typ)
			checks := append([]resource.TestCheckFunc{resource.TestCheckResourceAttr(addr, "name", name)}, tc.checks...)
			resource.ParallelTest(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
				CheckDestroy:             testAccCheckMonitorsDestroyed(t),
				Steps: []resource.TestStep{
					{Config: config, Check: resource.ComposeAggregateTestCheckFunc(checks...)},
					{ResourceName: addr, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: tc.ignore},
					// A refresh after the import step must still leave nothing to do.
					{Config: config, PlanOnly: true},
				},
			})
		})
	}
}

// Credentials: the stored (sensitive) attribute, the write-only attribute
// with its version, and re-sending the credential when the host changes.
func TestAccMonitor_secrets(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	loc := quote(acctest.MonitoringLocationID(t))

	config := func(target, secretLines string) string {
		return monitorHCL("http",
			`name      = `+quote(name),
			`target    = `+quote(target),
			`locations = [`+loc+`]`,
			`paused    = true`,
			`settings {
    auth_type     = "basic"
    auth_username = "probe"
    `+secretLines+`
  }`)
	}
	stored := func(want string) resource.TestCheckFunc {
		return testAccCheckMonitor(t, monitorAddr, func(_ *client.Monitor, cfg map[string]any) error {
			if got := fmt.Sprint(cfg["authPassword"]); got != want {
				return fmt.Errorf("API authPassword = %s, want %s", got, want)
			}
			return nil
		})
	}

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMonitorsDestroyed(t),
		// Write-only attributes need Terraform 1.11.
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		Steps: []resource.TestStep{
			{
				Config: config("https://watchfor.io", `auth_password = "first-secret"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(monitorAddr, "settings.auth_password", "first-secret"),
					stored("[redacted]"),
				),
			},
			{
				// The secret is never read back: import has none, and the
				// next plan with the configuration's secret is an update.
				ResourceName:            monitorAddr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"settings"},
			},
			{
				Config: config("https://watchfor.io", `auth_password = "second-secret"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(monitorAddr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(monitorAddr, "settings.auth_password", "second-secret"),
			},
			{
				// Move to the write-only attribute: nothing of it in state.
				Config: config("https://watchfor.io", "auth_password_wo         = \"third-secret\"\n    auth_password_wo_version = 1"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(monitorAddr, "settings.auth_password"),
					resource.TestCheckNoResourceAttr(monitorAddr, "settings.auth_password_wo"),
					resource.TestCheckResourceAttr(monitorAddr, "settings.auth_password_wo_version", "1"),
					stored("[redacted]"),
				),
			},
			{
				// A new value alone is not a change (it is not stored);
				// the version is what triggers sending it.
				Config: config("https://watchfor.io", "auth_password_wo         = \"fourth-secret\"\n    auth_password_wo_version = 2"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(monitorAddr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(monitorAddr, "settings.auth_password_wo_version", "2"),
			},
			{
				// A new host: the API refuses the change unless the
				// credential comes with it, so the provider sends it again.
				Config: config("https://www.watchfor.io", "auth_password_wo         = \"fourth-secret\"\n    auth_password_wo_version = 2"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(monitorAddr, "target", "https://www.watchfor.io"),
					stored("[redacted]"),
				),
			},
			{
				// Removing the secret removes it on the server.
				Config: monitorHCL("http",
					`name      = `+quote(name),
					`target    = "https://www.watchfor.io"`,
					`locations = [`+loc+`]`,
					`paused    = true`,
					settingsBlock("settings", `auth_type = "none"`)),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(monitorAddr, "settings.auth_password_wo_version"),
					testAccCheckMonitor(t, monitorAddr, func(_ *client.Monitor, cfg map[string]any) error {
						if v, ok := cfg["authPassword"]; ok && v != "" && v != nil {
							return fmt.Errorf("the password is still stored: authPassword = %v", v)
						}
						return nil
					}),
				),
			},
		},
	})
}

// paused, and the alerting attributes every type has: set, changed, removed.
func TestAccMonitor_pauseAndAlerting(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	base := []string{
		`name      = ` + quote(name),
		`target    = "https://watchfor.io"`,
		`locations = [` + quote(acctest.MonitoringLocationID(t)) + `]`,
	}
	alerting := func(cfg map[string]any, key string) string { return fmt.Sprint(cfg[key]) }

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMonitorsDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config: monitorHCL("http", append(base,
					`paused                  = true`,
					`confirmation_threshold  = 5`,
					`duration_window         = 120`,
					`repeat_interval_seconds = 7200`,
					`notification_group_ids  = []`)...),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(monitorAddr, "paused", "true"),
					resource.TestCheckResourceAttr(monitorAddr, "notification_group_ids.#", "0"),
					testAccCheckMonitor(t, monitorAddr, func(m *client.Monitor, cfg map[string]any) error {
						if m.Active {
							return fmt.Errorf("the monitor was created running, want paused")
						}
						if alerting(cfg, "confirmationThreshold") != "5" || alerting(cfg, "durationWindow") != "120" || alerting(cfg, "repeatIntervalSeconds") != "7200" {
							return fmt.Errorf("API alerting config = %v", cfg)
						}
						return nil
					}),
				),
			},
			{
				Config: monitorHCL("http", append(base,
					`paused                 = false`,
					`confirmation_threshold = 2`)...),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(monitorAddr, "paused", "false"),
					resource.TestCheckResourceAttr(monitorAddr, "confirmation_threshold", "2"),
					resource.TestCheckNoResourceAttr(monitorAddr, "duration_window"),
					// Left out now: the list keeps what the monitor has.
					resource.TestCheckResourceAttr(monitorAddr, "notification_group_ids.#", "0"),
					testAccCheckMonitor(t, monitorAddr, func(m *client.Monitor, cfg map[string]any) error {
						if !m.Active {
							return fmt.Errorf("the monitor is still paused")
						}
						if _, ok := cfg["durationWindow"]; ok {
							return fmt.Errorf("durationWindow was not removed: %v", cfg["durationWindow"])
						}
						if _, ok := cfg["repeatIntervalSeconds"]; ok {
							return fmt.Errorf("repeatIntervalSeconds was not removed: %v", cfg["repeatIntervalSeconds"])
						}
						return nil
					}),
				),
			},
			{
				// paused left out keeps the monitor as it is.
				Config: monitorHCL("http", base...),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(monitorAddr, "paused", "false"),
					resource.TestCheckNoResourceAttr(monitorAddr, "confirmation_threshold"),
				),
			},
		},
	})
}

// config_json: what it refuses. Every key the API accepts for an HTTP
// monitor is an attribute of this provider version, so there is no key to
// send through it here; the way a key the provider does not know is merged,
// tracked and removed is unit-tested (TestMonitorFromAPISubsetAndImport,
// TestConfigJSONChanges). A key the monitor type does not use is dropped by
// the API, which the provider reports, removing the monitor again.
func TestAccMonitor_configJSON(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	base := []string{
		`name      = ` + quote(name),
		`target    = "https://watchfor.io"`,
		`locations = [` + quote(acctest.MonitoringLocationID(t)) + `]`,
		`paused    = true`,
	}

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMonitorsDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config:      monitorHCL("http", append(base, `config_json = jsonencode({ timeoutSeconds = 5 })`)...),
				ExpectError: regexp.MustCompile(`"timeoutSeconds" is the\s+` + "`" + `settings.timeout_seconds` + "`" + `\s+attribute`),
			},
			{
				Config:      monitorHCL("http", append(base, `config_json = jsonencode({ acceptedStatusCodes = ["2xx"] })`)...),
				ExpectError: regexp.MustCompile("`settings.accepted_status_codes`"),
			},
			{
				Config:      monitorHCL("http", append(base, `config_json = jsonencode({ confirmationThreshold = 2 })`)...),
				ExpectError: regexp.MustCompile("`confirmation_threshold`"),
			},
			{
				Config:      monitorHCL("http", append(base, `config_json = jsonencode(["not", "an", "object"])`)...),
				ExpectError: regexp.MustCompile(`must be a JSON object`),
			},
			{
				// A key the monitor type does not use: the API drops it, the
				// provider refuses and removes the monitor again.
				Config:      monitorHCL("http", append(base, `config_json = jsonencode({ noSuchSetting = true })`)...),
				ExpectError: regexp.MustCompile(`do not use the key\(s\) noSuchSetting`),
			},
			{
				Config: monitorHCL("http", base...),
				Check: func(*terraform.State) error {
					found, err := acctest.Client(t).ListMonitors(context.Background(), client.MonitorListOptions{Query: name})
					if err != nil {
						return err
					}
					if len(found) != 1 {
						return fmt.Errorf("%d monitors named %s exist, want 1: the refused create left one behind", len(found), name)
					}
					return nil
				},
			},
		},
	})
}

// accepted_status_codes: written into the default status rule on create,
// and the rule follows a change.
func TestAccMonitor_acceptedStatusCodes(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	config := func(codes string) string {
		return monitorHCL("http",
			`name      = `+quote(name),
			`target    = "https://watchfor.io"`,
			`locations = [`+quote(acctest.MonitoringLocationID(t))+`]`,
			`paused    = true`,
			settingsBlock("settings", `accepted_status_codes = `+codes))
	}
	stored := func(want string) resource.TestCheckFunc {
		return testAccCheckMonitor(t, monitorAddr, func(_ *client.Monitor, cfg map[string]any) error {
			if got := fmt.Sprint(cfg["acceptedStatusCodes"]); got != want {
				return fmt.Errorf("API acceptedStatusCodes = %s, want %s", got, want)
			}
			return nil
		})
	}
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMonitorsDestroyed(t),
		Steps: []resource.TestStep{
			{Config: config(`["2xx", "301"]`), Check: stored("[2xx 301]")},
			{ResourceName: monitorAddr, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"settings"}},
			{Config: config(`["2xx", "401"]`), Check: stored("[2xx 401]")},
		},
	})
}

// bot_protection_as_warning: left out, the API turns it on for a new
// monitor (and adds the "Blocked by bot protection" warning rule), but not
// when accepted_status_codes accepts 403; set, it is stored as configured.
// Left out, it is not tracked, so neither shows as a change.
func TestAccMonitor_botProtectionAsWarning(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	loc := quote(acctest.MonitoringLocationID(t))
	config := func(setting string) string {
		var settings string
		if setting != "" {
			settings = "\n  " + settingsBlock("settings", setting)
		}
		return monitorHCL("http",
			`name      = `+quote(name),
			`target    = "https://watchfor.io"`,
			`locations = [`+loc+`]`,
			`paused    = true`+settings) + `
resource "watchfor_http_monitor" "accepts_403" {
  name      = "` + name + `-403"
  target    = "https://watchfor.io"
  locations = [` + loc + `]
  paused    = true
  settings {
    accepted_status_codes = ["2xx", "3xx", "403"]
  }
}
`
	}
	stored := func(address string, want bool, wantRule bool) resource.TestCheckFunc {
		return testAccCheckMonitor(t, address, func(m *client.Monitor, cfg map[string]any) error {
			if got, _ := cfg["botProtectionAsWarning"].(bool); got != want {
				return fmt.Errorf("%s: API botProtectionAsWarning = %v, want %v", address, cfg["botProtectionAsWarning"], want)
			}
			rules, err := acctest.Client(t).ListAlertRules(context.Background(), m.ID)
			if err != nil {
				return err
			}
			hasRule := slices.ContainsFunc(rules, func(r client.AlertRule) bool {
				return r.IsSystem && catalog.Get().SameMetric(r.Metric, "http.bot_blocked")
			})
			if wantRule && !hasRule {
				return fmt.Errorf("%s: the monitor has no \"Blocked by bot protection\" rule", address)
			}
			return nil
		})
	}
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMonitorsDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config: config(""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(monitorAddr, "settings.bot_protection_as_warning"),
					stored(monitorAddr, true, true),
					stored("watchfor_http_monitor.accepts_403", false, false),
				),
			},
			{Config: config(`bot_protection_as_warning = false`), Check: stored(monitorAddr, false, false)},
			{Config: config(`bot_protection_as_warning = true`), Check: stored(monitorAddr, true, true)},
		},
	})
}

// What the provider refuses before any monitor is created.
func TestAccMonitor_validation(t *testing.T) {
	skipUnlessAcc(t)
	name := quote(acctest.RandomName())
	loc := `[` + quote(acctest.MonitoringLocationID(t)) + `]`
	http := []string{`name = ` + name, `target = "https://watchfor.io"`, `locations = ` + loc}
	settings := func(args ...string) string { return settingsBlock("settings", args...) }

	cases := []struct {
		label  string
		config string
		want   string
	}{
		{"settings of another type", monitorHCL("http", append(http, settingsBlock("dns", `query_type = "A"`))...), `Unsupported block type`},
		{"an argument of another type", monitorHCL("http", append(http, settings(`query_type = "A"`))...), `Unsupported argument`},
		{"the settings block twice", monitorHCL("http", append(http, settings(`method = "GET"`), settings(`method = "POST"`))...), `Duplicate settings block|Too many settings blocks|only one block|Only one block`},
		{"missing target", monitorHCL("http", `name = `+name, `locations = `+loc), `"target" is required`},
		{"missing locations", monitorHCL("http", `name = `+name, `target = "https://watchfor.io"`), `"locations" is required`},
		{"no locations", monitorHCL("http", `name = `+name, `target = "https://watchfor.io"`, `locations = []`), `set must contain at least 1 elements`},
		{"locations of a type WatchFor places", monitorHCL("ports", `name = `+name, `target = "watchfor.io"`, `locations = `+loc, settings(`open = ["443"]`, `authorized = true`)), `Invalid Configuration for Read-Only Attribute|Computed attributes cannot be set`},
		{"unknown type", "resource \"watchfor_carrier_pigeon_monitor\" \"test\" {\n  name = " + name + "\n}\n", `Invalid resource type`},
		{"enum value", monitorHCL("http", append(http, settings(`method = "FETCH"`))...), `Invalid Attribute Value Match`},
		{"wrong attribute type", monitorHCL("http", append(http, settings(`timeout_seconds = "soon"`))...), `Incorrect attribute value type|a number is required`},
		{"misspelled argument", monitorHCL("http", append(http, settings(`timeoutSeconds = 5`))...), `Unsupported argument`},
		{"settings written as an attribute", monitorHCL("http", append(http, `settings = { method = "GET" }`)...), `Unsupported argument`},
		{"number out of range", monitorHCL("http", append(http, settings(`timeout_seconds = 500`))...), `Invalid Attribute Value`},
		{"too many set elements", monitorHCL("http", append(http, settings(`expiry_reminder_days = [1, 2, 3, 4, 5, 6]`))...), `Invalid Attribute Value`},
		{"no accepted status codes", monitorHCL("http", append(http, settings(`accepted_status_codes = []`))...), `set must contain at least 1\s+elements`},
		{"uppercase tag", monitorHCL("http", append(http, `tags = ["Prod"]`)...), `lowercase letters`},
		{"name too long", monitorHCL("http", `name = "`+strings.Repeat("x", 51)+`"`, `target = "https://watchfor.io"`, `locations = `+loc), `string length must be between 1 and 50`},
		{"location is not an ID", monitorHCL("http", `name = `+name, `target = "https://watchfor.io"`, `locations = ["frankfurt"]`), `must be a UUID`},
		{"heartbeat with a target", monitorHCL("heartbeat", `name = `+name, `target = "/p/mine"`), `Unsupported argument`},
		{"stored and write-only secret together", monitorHCL("http", append(http, settings(`auth_password = "a"`, `auth_password_wo = "b"`, `auth_password_wo_version = 1`))...), `Invalid Attribute Combination`},
		{"write-only secret without a version", monitorHCL("http", append(http, settings(`auth_password_wo = "b"`))...), `Invalid Attribute Combination`},
		{"header with both values", monitorHCL("http", append(http, settings(`request_headers = [{ key = "X-Token", value = "a", value_wo = "b", value_wo_version = 1 }]`))...), `Invalid Attribute Combination`},
		{"header without a value", monitorHCL("http", append(http, settings(`request_headers = [{ key = "X-Token" }]`))...), `Invalid Attribute Combination`},
		{"write-only header value without a version", monitorHCL("http", append(http, settings(`request_headers = [{ key = "X-Token", value_wo = "b" }]`))...), `Invalid Attribute Combination`},
	}

	var steps []resource.TestStep
	for _, tc := range cases {
		steps = append(steps, resource.TestStep{Config: tc.config, PlanOnly: true, ExpectError: regexp.MustCompile(tc.want)})
	}
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		Steps:                    steps,
	})
}

// The API replaces a browser location by the city's monitoring location for
// types that do not run in a browser. Storing that would differ from the
// configuration forever, so the create fails and leaves nothing behind.
func TestAccMonitor_substitutedLocation(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	browser := acctest.BrowserLocationID(t)

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMonitorsDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config:      monitorHCL("http", `name = `+quote(name), `target = "https://watchfor.io"`, `locations = [`+quote(browser)+`]`),
				ExpectError: regexp.MustCompile(`(?s)did not store the monitor as configured.*locations: configured`),
			},
			{
				Config: monitorHCL("http", `name = `+quote(name), `target = "https://watchfor.io"`, `locations = [`+quote(acctest.MonitoringLocationID(t))+`]`),
				Check: func(*terraform.State) error {
					found, err := acctest.Client(t).ListMonitors(context.Background(), client.MonitorListOptions{Query: name})
					if err != nil {
						return err
					}
					if len(found) != 1 {
						return fmt.Errorf("%d monitors named %s exist, want 1: the failed create left one behind", len(found), name)
					}
					return nil
				},
			},
		},
	})
}

// A heartbeat monitor's schedule changes in place, and a rename touches
// nothing else: the resource has no interval or target that could follow
// the schedule or the token.
func TestAccMonitor_heartbeatSchedule(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	addr := monitorAddrOf("heartbeat")
	config := func(name string, period int) string {
		return monitorHCL("heartbeat", `name = `+quote(name),
			fmt.Sprintf("settings {\n    period_seconds = %d\n    grace_seconds  = 300\n  }", period))
	}
	var id string
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMonitorsDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config: config(name, 600),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "settings.period_seconds", "600"),
					resource.TestCheckNoResourceAttr(addr, "interval"),
					resource.TestCheckNoResourceAttr(addr, "target"),
					rememberID(addr, &id),
				),
			},
			{
				Config: config(name, 1800),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: testAccCheckMonitor(t, addr, func(m *client.Monitor, cfg map[string]any) error {
					if m.ID != id || fmt.Sprint(cfg["periodSeconds"]) != "1800" {
						return fmt.Errorf("monitor %s period %v, want %s with 1800", m.ID, cfg["periodSeconds"], id)
					}
					return nil
				}),
			},
			{
				// A rename: the ping URL stays known, nothing else changes.
				Config: config(name+"-b", 1800),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate),
						plancheck.ExpectSensitiveValue(addr, tfjsonPath("ping_url")),
					},
				},
				Check: resource.TestCheckResourceAttr(addr, "name", name+"-b"),
			},
		},
	})
}
