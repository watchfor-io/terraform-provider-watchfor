package provider_test

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/catalog"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

const ruleAddr = "watchfor_alert_rule.test"

// ruleMonitorHCL is a paused http monitor for rule tests: its rules exist
// and can be changed, and no check ever runs.
func ruleMonitorHCL(t *testing.T, name string, extra ...string) string {
	t.Helper()
	return monitorHCL("http", append([]string{
		`name      = ` + quote(name),
		`target    = "https://watchfor.io"`,
		`locations = [` + quote(acctest.MonitoringLocationID(t)) + `]`,
		`paused    = true`,
	}, extra...)...)
}

// ruleHCL renders a rule of the HTTP monitor of ruleMonitorHCL.
func ruleHCL(lines ...string) string {
	return ruleOfHCL(monitorAddr, lines...)
}

// ruleOfHCL renders a rule of the monitor at the given address.
func ruleOfHCL(monitor string, lines ...string) string {
	out := "resource \"watchfor_alert_rule\" \"test\" {\n  monitor_id = " + monitor + ".id\n"
	for _, l := range lines {
		out += "  " + l + "\n"
	}
	return out + "}\n"
}

// A rule of one's own: create, import, update, drift, deleted outside
// Terraform, and destroy while the monitor stays.
func TestAccAlertRule_lifecycle(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	monitor := ruleMonitorHCL(t, name)
	var monitorIDValue, ruleID string

	created := monitor + ruleHCL(
		`name     = "Slow response"`,
		`metric   = "response_time"`,
		`operator = ">"`,
		`value    = "2000"`,
		`severity = "warning"`,
	)
	updated := monitor + ruleHCL(
		`name              = "Very slow response"`,
		`metric            = "response_time"`,
		`operator          = ">="`,
		`value             = "5000"`,
		`severity          = "warning"`,
		`failure_threshold = 5`,
		`duration_window   = 120`,
		`regions           = ["europe"]`,
		`enabled           = false`,
	)

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMonitorsDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config: created,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(ruleAddr, "name", "Slow response"),
					resource.TestCheckResourceAttr(ruleAddr, "severity", "warning"),
					resource.TestCheckResourceAttr(ruleAddr, "value", "2000"),
					// Left to the server.
					resource.TestCheckResourceAttr(ruleAddr, "enabled", "true"),
					resource.TestCheckResourceAttr(ruleAddr, "min_failed_probes", "1"),
					resource.TestCheckResourceAttr(ruleAddr, "failure_threshold", "3"),
					resource.TestCheckResourceAttr(ruleAddr, "duration_window", "0"),
					resource.TestCheckResourceAttr(ruleAddr, "is_system", "false"),
					resource.TestCheckResourceAttr(ruleAddr, "adopt_system_rule", "false"),
					resource.TestCheckResourceAttrSet(ruleAddr, "contact_group_id"),
					resource.TestCheckNoResourceAttr(ruleAddr, "regions"),
					func(s *terraform.State) error {
						rs := s.RootModule().Resources[ruleAddr]
						monitorIDValue, ruleID = rs.Primary.Attributes["monitor_id"], rs.Primary.ID
						return nil
					},
				),
			},
			{
				ResourceName:      ruleAddr,
				ImportState:       true,
				ImportStateIdFunc: ruleImportID(ruleAddr),
				ImportStateVerify: true,
			},
			{
				// An import block with the same configuration is a no-op:
				// nothing about a rule is write-only or a subset.
				ResourceName:      ruleAddr,
				ImportState:       true,
				ImportStateKind:   resource.ImportBlockWithID,
				ImportStateIdFunc: ruleImportID(ruleAddr),
			},
			{
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(ruleAddr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(ruleAddr, "enabled", "false"),
					resource.TestCheckResourceAttr(ruleAddr, "regions.#", "1"),
					testAccCheckRule(t, ruleAddr, func(r *client.AlertRule) error {
						if r.ID != ruleID {
							return fmt.Errorf("the rule was replaced by an in-place change")
						}
						if r.Name != "Very slow response" || r.Operator != ">=" || r.Value != "5000" || r.FailureThreshold != 5 ||
							r.DurationWindowSeconds != 120 || r.Enabled || len(r.Regions) != 1 {
							return fmt.Errorf("API rule = %+v", r)
						}
						return nil
					}),
				),
			},
			{
				// Drift: the rule is edited in the dashboard.
				PreConfig: func() {
					_, err := acctest.Client(t).UpdateAlertRule(context.Background(), monitorIDValue, ruleID, client.AlertRuleUpdate{
						Value:   client.Value("9999"),
						Enabled: client.Value(true),
						Regions: client.Value([]string{}),
					})
					if err != nil {
						t.Fatalf("changing the rule outside Terraform: %v", err)
					}
				},
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(ruleAddr, plancheck.ResourceActionUpdate)},
				},
				Check: testAccCheckRule(t, ruleAddr, func(r *client.AlertRule) error {
					if r.Value != "5000" || r.Enabled || len(r.Regions) != 1 {
						return fmt.Errorf("drift was not repaired: %+v", r)
					}
					return nil
				}),
			},
			{
				// Deleted outside Terraform: created again.
				PreConfig: func() {
					if err := acctest.Client(t).DeleteAlertRule(context.Background(), monitorIDValue, ruleID); err != nil {
						t.Fatalf("deleting the rule outside Terraform: %v", err)
					}
				},
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(ruleAddr, plancheck.ResourceActionCreate)},
				},
				Check: resource.TestCheckResourceAttr(ruleAddr, "enabled", "false"),
			},
			{
				// Removing the resource deletes the rule; the monitor stays.
				Config: monitor,
				Check: func(s *terraform.State) error {
					rules, err := acctest.Client(t).ListAlertRules(context.Background(), monitorIDValue)
					if err != nil {
						return err
					}
					for _, r := range rules {
						if !r.IsSystem {
							return fmt.Errorf("rule %q (%s) is still on the monitor", r.Name, r.ID)
						}
					}
					return nil
				},
			},
		},
	})
}

// The default rules of a monitor: creating a second rule for their metric
// is a conflict that the error explains; adopt_system_rule takes the rule
// over; destroying the resource switches the rule off.
func TestAccAlertRule_systemRule(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	monitor := ruleMonitorHCL(t, name)
	var monitorIDValue, ruleID string

	availability := func(extra ...string) string {
		return monitor + ruleHCL(append([]string{
			`name     = "Site is down"`,
			`metric   = "success"`,
			`operator = "=="`,
			`value    = "false"`,
		}, extra...)...)
	}

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMonitorsDestroyed(t),
		Steps: []resource.TestStep{
			{
				// Without adopt_system_rule: the slot is taken.
				Config:      availability(),
				ExpectError: regexp.MustCompile(`(?s)already has a rule for this metric.*adopt_system_rule = true`),
			},
			{
				// http monitors have no default rule for response_time.
				Config:      monitor + ruleHCL(`name = "x"`, `metric = "response_time"`, `operator = ">"`, `value = "1"`, `adopt_system_rule = true`),
				ExpectError: regexp.MustCompile(`(?s)No system rule to adopt.*Availability Check`),
			},
			{
				Config: availability(`adopt_system_rule = true`, `failure_threshold = 2`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(ruleAddr, "is_system", "true"),
					resource.TestCheckResourceAttr(ruleAddr, "name", "Site is down"),
					resource.TestCheckResourceAttr(ruleAddr, "failure_threshold", "2"),
					resource.TestCheckResourceAttr(ruleAddr, "severity", "critical"),
					func(s *terraform.State) error {
						rs := s.RootModule().Resources[ruleAddr]
						monitorIDValue, ruleID = rs.Primary.Attributes["monitor_id"], rs.Primary.ID
						rules, err := acctest.Client(t).ListAlertRules(context.Background(), monitorIDValue)
						if err != nil {
							return err
						}
						// Adopted, not added: every rule is still a default
						// (system) rule, one for the metric, and the monitor
						// has exactly the catalog's default rules that apply
						// to its settings (some depend on one, such as
						// "Blocked by bot protection").
						cat := catalog.Get()
						httpType, _ := cat.Lookup("http")
						m, err := acctest.Client(t).GetMonitor(context.Background(), monitorIDValue)
						if err != nil {
							return err
						}
						var cfg map[string]any
						if err := json.Unmarshal(m.Config, &cfg); err != nil {
							return err
						}
						applicable := 0
						for _, d := range httpType.DefaultAlertRules {
							if !d.AppliesTo(cfg) {
								continue
							}
							applicable++
							if !slices.ContainsFunc(rules, func(r client.AlertRule) bool { return cat.SameMetric(r.Metric, d.Metric) }) {
								return fmt.Errorf("the monitor has no rule for the catalog's default rule %q (%s)", d.Name, d.Metric)
							}
						}
						if len(rules) != applicable {
							return fmt.Errorf("the monitor has %d rules, want the %d default rules that apply to its settings", len(rules), applicable)
						}
						availability := 0
						for _, r := range rules {
							if !r.IsSystem {
								return fmt.Errorf("the monitor has a rule that is not a default rule: %q (%s)", r.Name, r.Metric)
							}
							if cat.SameMetric(r.Metric, "success") {
								availability++
							}
						}
						if availability != 1 {
							return fmt.Errorf("the monitor has %d rules for the metric success, want the one default rule", availability)
						}
						return nil
					},
					testAccCheckRule(t, ruleAddr, func(r *client.AlertRule) error {
						if !r.IsSystem || r.Name != "Site is down" || r.FailureThreshold != 2 || !r.Enabled {
							return fmt.Errorf("API rule = %+v", r)
						}
						return nil
					}),
				),
			},
			{
				ResourceName:      ruleAddr,
				ImportState:       true,
				ImportStateIdFunc: ruleImportID(ruleAddr),
				ImportStateVerify: true,
			},
			{
				// A system rule in state must stay adopted: without the
				// flag, destroying it would look like a delete.
				Config:      availability(`failure_threshold = 2`),
				ExpectError: regexp.MustCompile(`This is a system rule`),
				PlanOnly:    true,
			},
			{
				Config: availability(`adopt_system_rule = true`, `failure_threshold = 4`, `enabled = true`),
				Check:  resource.TestCheckResourceAttr(ruleAddr, "failure_threshold", "4"),
			},
			{
				// Destroying the resource cannot delete a system rule: it
				// is switched off and stays on the monitor.
				Config: monitor,
				Check: func(*terraform.State) error {
					rule, err := acctest.Client(t).GetAlertRule(context.Background(), monitorIDValue, ruleID)
					if err != nil {
						return fmt.Errorf("the system rule is gone: %w", err)
					}
					if rule.Enabled {
						return fmt.Errorf("the system rule is still switched on after its resource was destroyed")
					}
					return nil
				},
			},
		},
	})
}

// The API stores `ns.name` as `metrics['ns.name']`. The configuration's
// spelling must not show as a change, on apply or after an import.
func TestAccAlertRule_metricSpelling(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	config := monitorHCL("heartbeat", `name = `+quote(name), "settings {\n    period_seconds = 3600\n  }") +
		ruleOfHCL(monitorAddrOf("heartbeat"),
			`name     = "Job ran too long"`,
			`metric   = "heartbeat.duration_ms"`,
			`operator = ">"`,
			`value    = "60000"`,
			`severity = "warning"`,
		)
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMonitorsDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(ruleAddr, "metric", "heartbeat.duration_ms"),
					testAccCheckRule(t, ruleAddr, func(r *client.AlertRule) error {
						if r.Metric != "metrics['heartbeat.duration_ms']" {
							return fmt.Errorf("API metric = %q", r.Metric)
						}
						return nil
					}),
				),
			},
			{
				// State after import has the API's spelling; the plan with
				// the configuration's spelling is still a no-op.
				ResourceName:      ruleAddr,
				ImportState:       true,
				ImportStateKind:   resource.ImportBlockWithID,
				ImportStateIdFunc: ruleImportID(ruleAddr),
			},
		},
	})
}

func TestAccAlertRule_validation(t *testing.T) {
	skipUnlessAcc(t)
	monitor := ruleMonitorHCL(t, acctest.RandomName())
	rule := func(lines ...string) string {
		return monitor + ruleHCL(append([]string{`name = "r"`, `metric = "response_time"`, `operator = ">"`, `value = "1"`}, lines...)...)
	}
	cases := []struct {
		config string
		want   string
	}{
		{rule(`severity = "fatal"`), `Invalid Attribute Value Match`},
		{rule(`failure_threshold = 0`), `Invalid Attribute Value`},
		{rule(`regions = ["mars"]`), `Invalid Attribute Value Match`},
		{rule(`contact_group_id = "ops"`), `must be a UUID`},
		{"resource \"watchfor_alert_rule\" \"test\" {\n  monitor_id = \"m-1\"\n  name = \"r\"\n  metric = \"success\"\n  operator = \"==\"\n  value = \"false\"\n}\n", `must be a UUID`},
	}
	var steps []resource.TestStep
	for _, tc := range cases {
		steps = append(steps, resource.TestStep{Config: tc.config, PlanOnly: true, ExpectError: regexp.MustCompile(tc.want)})
	}
	// What only the API can judge comes back with its own message.
	steps = append(steps,
		resource.TestStep{
			Config:      monitor + ruleHCL(`name = "r"`, `metric = "no_such_metric"`, `operator = ">"`, `value = "1"`),
			ExpectError: regexp.MustCompile(`Could not create the alert rule(?s).*400`),
		},
		resource.TestStep{
			ResourceName:  ruleAddr,
			Config:        rule(),
			ImportState:   true,
			ImportStateId: "not-a-composite-id",
			ExpectError:   regexp.MustCompile(`<monitor_id>/<rule_id>`),
		},
	)
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMonitorsDestroyed(t),
		Steps:                    steps,
	})
}
