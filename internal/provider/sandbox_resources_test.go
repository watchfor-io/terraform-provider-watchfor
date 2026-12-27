package provider_test

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// A plan has room for a few groups of sandboxes, and test runs on several
// CLIs share one organization: tests with a group are not parallel, so that
// one run needs one or two at a time.

const (
	sandboxGroupAddr = "watchfor_sandbox_group.test"
	sandboxKeyAddr   = "watchfor_sandbox_key.test"
)

func init() {
	resource.AddTestSweepers("watchfor_sandbox_group", &resource.Sweeper{
		Name: "watchfor_sandbox_group",
		F:    sweepSandboxGroups,
	})
}

// sweepSandboxGroups deletes groups with their keys and alert rules.
func sweepSandboxGroups(_ string) error {
	c, err := acctest.SweepClient()
	if err != nil {
		return err
	}
	ctx := context.Background()
	groups, err := c.ListSandboxGroups(ctx)
	if err != nil {
		return fmt.Errorf("listing groups of sandboxes: %w", err)
	}
	var failed []string
	for _, g := range groups {
		if !strings.HasPrefix(g.Name, acctest.NamePrefix) || !acctest.Sweepable(g.CreatedAt) {
			continue
		}
		if err := c.DeleteSandboxGroup(ctx, g.ID); err != nil {
			failed = append(failed, fmt.Sprintf("%s (%s): %v", g.Name, g.ID, err))
		}
	}
	return sweepFailures("groups of sandboxes", failed)
}

func sandboxGroupHCL(lines ...string) string {
	return resourceHCL("watchfor_sandbox_group", "test", lines...)
}

func testAccCheckSandboxGroupsDestroyed(t *testing.T) resource.TestCheckFunc {
	return testAccCheckDestroyed("watchfor_sandbox_group", func(ctx context.Context, id string) error {
		_, err := acctest.Client(t).GetSandboxGroup(ctx, id)
		return err
	})
}

// testAccCheckSandboxGroup runs check against the group and its working
// keys as the API has them.
func testAccCheckSandboxGroup(t *testing.T, check func(g *client.SandboxGroup, keys []client.SandboxKey) error) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		id, err := stateID(s, sandboxGroupAddr)
		if err != nil {
			return err
		}
		c := acctest.Client(t)
		group, err := c.GetSandboxGroup(context.Background(), id)
		if err != nil {
			return err
		}
		keys, err := c.ListSandboxKeys(context.Background(), id)
		if err != nil {
			return err
		}
		return check(group, keys)
	}
}

// The life of one group: created without a working key, imported, renamed
// and paused in place, put back after a change in the dashboard, replaced
// for another sandbox_provider, deleted outside Terraform and created again.
func TestAccSandboxGroup_lifecycle(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	var id string
	inPlace := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(sandboxGroupAddr, plancheck.ResourceActionUpdate)}}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckSandboxGroupsDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config: sandboxGroupHCL(`name = ` + quote(name)),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(sandboxGroupAddr, "name", name),
					resource.TestCheckResourceAttr(sandboxGroupAddr, "sandbox_provider", "other"),
					resource.TestCheckResourceAttr(sandboxGroupAddr, "paused", "false"),
					resource.TestCheckResourceAttrPair(sandboxGroupAddr, "monitor_id", sandboxGroupAddr, "id"),
					resource.TestCheckResourceAttrSet(sandboxGroupAddr, "created_at"),
					resource.TestMatchResourceAttr(sandboxGroupAddr, "dashboard_url", regexp.MustCompile(`^https?://.+/sandboxes/`)),
					rememberID(sandboxGroupAddr, &id),
					testAccCheckSandboxGroup(t, func(g *client.SandboxGroup, keys []client.SandboxKey) error {
						if g.Name != name || g.Paused || len(keys) != 0 {
							return fmt.Errorf("API group = %+v with the keys %+v, want no working key", g, keys)
						}
						return nil
					}),
				),
			},
			{
				ResourceName:      sandboxGroupAddr,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				ResourceName:    sandboxGroupAddr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
			},
			{
				Config:           sandboxGroupHCL(`name = `+quote(name+" b"), `paused = true`),
				ConfigPlanChecks: inPlace,
				Check: resource.ComposeAggregateTestCheckFunc(
					checkSameID(sandboxGroupAddr, &id),
					testAccCheckSandboxGroup(t, func(g *client.SandboxGroup, _ []client.SandboxKey) error {
						if g.Name != name+" b" || !g.Paused {
							return fmt.Errorf("API group = %+v", g)
						}
						return nil
					}),
				),
			},
			{
				// Renamed and resumed in the dashboard: put back.
				PreConfig: func() {
					if _, err := acctest.Client(t).UpdateSandboxGroup(context.Background(), id, client.SandboxGroupUpdate{Name: client.Value(name + " c"), Paused: client.Value(false)}); err != nil {
						t.Fatal(err)
					}
				},
				Config:           sandboxGroupHCL(`name = `+quote(name+" b"), `paused = true`),
				ConfigPlanChecks: inPlace,
				Check: testAccCheckSandboxGroup(t, func(g *client.SandboxGroup, _ []client.SandboxKey) error {
					if g.Name != name+" b" || !g.Paused {
						return fmt.Errorf("API group = %+v", g)
					}
					return nil
				}),
			},
			{
				// Left out, `paused` stays as it is and is not managed.
				Config: sandboxGroupHCL(`name = ` + quote(name+" b")),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectEmptyPlan(),
				}},
				Check: resource.TestCheckResourceAttr(sandboxGroupAddr, "paused", "true"),
			},
			{
				// Another provider is another group, here created paused.
				Config: sandboxGroupHCL(`name = `+quote(name+" b"), `sandbox_provider = "e2b"`, `paused = true`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(sandboxGroupAddr, plancheck.ResourceActionDestroyBeforeCreate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(sandboxGroupAddr, "sandbox_provider", "e2b"),
					rememberID(sandboxGroupAddr, &id),
					testAccCheckSandboxGroup(t, func(g *client.SandboxGroup, keys []client.SandboxKey) error {
						if g.Provider == nil || *g.Provider != "e2b" || !g.Paused || len(keys) != 0 {
							return fmt.Errorf("API group = %+v with the keys %+v", g, keys)
						}
						return nil
					}),
				),
			},
			{
				PreConfig: func() {
					if err := acctest.Client(t).DeleteSandboxGroup(context.Background(), id); err != nil {
						t.Fatal(err)
					}
				},
				Config: sandboxGroupHCL(`name = `+quote(name+" b"), `sandbox_provider = "e2b"`, `paused = false`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(sandboxGroupAddr, plancheck.ResourceActionCreate),
				}},
			},
		},
	})
}

// A key of a group: made once, imported without the key itself, replaced
// for every change, and made again after it was revoked in the dashboard.
func TestAccSandboxKey_lifecycle(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	var groupID, keyID, secret string

	config := func(lines ...string) string {
		return sandboxGroupHCL(`name = `+quote(name)) +
			resourceHCL("watchfor_sandbox_key", "test", append([]string{`group_id = watchfor_sandbox_group.test.id`}, lines...)...)
	}
	// newKey checks that the key is another one than before, and the only
	// one of the group that works.
	newKey := func(s *terraform.State) error {
		id, err := stateAttr(s, sandboxKeyAddr, "id")
		if err != nil {
			return err
		}
		now, err := stateAttr(s, sandboxKeyAddr, "key")
		if err != nil {
			return err
		}
		if id == keyID || now == secret || !strings.HasPrefix(now, "wfsk_"+id+"_") {
			return fmt.Errorf("key %s was not replaced, or is not the key of the ID %s", keyID, id)
		}
		keyID, secret = id, now
		return testAccCheckSandboxGroup(t, func(_ *client.SandboxGroup, keys []client.SandboxKey) error {
			if len(keys) != 1 || keys[0].ID != id {
				return fmt.Errorf("working keys = %+v, want %s alone", keys, id)
			}
			return nil
		})(s)
	}
	action := func(a plancheck.ResourceActionType) resource.ConfigPlanChecks {
		return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
			plancheck.ExpectResourceAction(sandboxGroupAddr, plancheck.ResourceActionNoop),
			plancheck.ExpectResourceAction(sandboxKeyAddr, a),
		}}
	}
	importID := func(s *terraform.State) (string, error) { return groupID + "/" + keyID, nil }

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckSandboxGroupsDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config: config(`name = "Backend"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(sandboxKeyAddr, "name", "Backend"),
					resource.TestCheckResourceAttrSet(sandboxKeyAddr, "created_at"),
					resource.TestCheckNoResourceAttr(sandboxKeyAddr, "rotation_triggers"),
					rememberID(sandboxGroupAddr, &groupID),
					newKey,
				),
			},
			{
				ResourceName:            sandboxKeyAddr,
				ImportState:             true,
				ImportStateIdFunc:       importID,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"key"}, // cannot be read back
			},
			{
				Config:           config(`name = "Production backend"`),
				ConfigPlanChecks: action(plancheck.ResourceActionDestroyBeforeCreate),
				Check:            newKey,
			},
			{
				// Two keys of one name may exist at the same time.
				Config:           config(`name = "Production backend"`, `rotation_triggers = { version = "2" }`, `lifecycle { create_before_destroy = true }`),
				ConfigPlanChecks: action(plancheck.ResourceActionCreateBeforeDestroy),
				Check:            newKey,
			},
			{
				PreConfig: func() {
					if err := acctest.Client(t).RevokeSandboxKey(context.Background(), groupID, keyID); err != nil {
						t.Fatal(err)
					}
				},
				Config:           config(`name = "Production backend"`, `rotation_triggers = { version = "2" }`),
				ConfigPlanChecks: action(plancheck.ResourceActionCreate),
				Check:            newKey,
			},
		},
	})
}

// Alert rules of a group: a default rule taken over and a new one, with the
// resource every monitor's rules have.
func TestAccSandboxGroup_alertRules(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	config := func(value string) string {
		return sandboxGroupHCL(`name = `+quote(name)) +
			resourceHCL("watchfor_alert_rule", "oom",
				`monitor_id        = watchfor_sandbox_group.test.monitor_id`, `adopt_system_rule = true`,
				`name = "Out of Memory"`, `metric = "sandbox.oom"`, `operator = ">="`, `value = `+quote(value), `severity = "critical"`) +
			resourceHCL("watchfor_alert_rule", "running",
				`monitor_id = watchfor_sandbox_group.test.monitor_id`,
				`name = "Too Many Running"`, `metric = "sandbox.running"`, `operator = ">="`, `value = "20"`, `severity = "warning"`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckSandboxGroupsDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config: config("2"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("watchfor_alert_rule.oom", "is_system", "true"),
					resource.TestCheckResourceAttr("watchfor_alert_rule.running", "is_system", "false"),
					testAccCheckRule(t, "watchfor_alert_rule.oom", func(r *client.AlertRule) error {
						if r.Value != "2" || r.Severity != "critical" || r.Metric != "metrics['sandbox.oom']" {
							return fmt.Errorf("API rule = %+v", r)
						}
						return nil
					}),
				),
			},
			{
				Config: config("3"),
				Check:  resource.TestCheckResourceAttr("watchfor_alert_rule.oom", "value", "3"),
			},
			{
				ResourceName:      "watchfor_alert_rule.running",
				ImportState:       true,
				ImportStateIdFunc: ruleImportID("watchfor_alert_rule.running"),
				ImportStateVerify: true,
				// The configuration's short form of metrics['sandbox.running'].
				ImportStateVerifyIgnore: []string{"metric"},
			},
		},
	})
}

func TestAccSandboxDataSources(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	config := sandboxGroupHCL(`name = `+quote(name), `sandbox_provider = "docker"`) +
		resourceHCL("watchfor_sandbox_key", "test", `group_id = watchfor_sandbox_group.test.id`, `name = "Backend"`) + `
data "watchfor_sandbox_group" "by_id" {
  id         = watchfor_sandbox_group.test.id
  depends_on = [watchfor_sandbox_key.test]
}

data "watchfor_sandbox_group" "by_name" {
  name       = watchfor_sandbox_group.test.name
  depends_on = [watchfor_sandbox_key.test]
}

data "watchfor_sandbox_groups" "all" {
  depends_on = [watchfor_sandbox_group.test]
}
`
	checks := []resource.TestCheckFunc{
		resource.TestCheckTypeSetElemAttrPair("data.watchfor_sandbox_groups.all", "ids.*", sandboxGroupAddr, "id"),
		resource.TestCheckTypeSetElemNestedAttrs("data.watchfor_sandbox_groups.all", "groups.*", map[string]string{"name": name, "sandbox_provider": "docker"}),
	}
	for _, address := range []string{"data.watchfor_sandbox_group.by_id", "data.watchfor_sandbox_group.by_name"} {
		checks = append(checks,
			resource.TestCheckResourceAttrPair(address, "id", sandboxGroupAddr, "id"),
			resource.TestCheckResourceAttr(address, "name", name),
			resource.TestCheckResourceAttr(address, "sandbox_provider", "docker"),
			resource.TestCheckResourceAttr(address, "running", "0"),
			resource.TestCheckResourceAttr(address, "last_24_hours.started", "0"),
			resource.TestCheckResourceAttr(address, "open_incidents.#", "0"),
			resource.TestCheckNoResourceAttr(address, "first_report_at"),
			resource.TestCheckResourceAttrSet(address, "report_interval_seconds"),
			resource.TestCheckResourceAttrSet(address, "keep_days"),
			resource.TestCheckResourceAttr(address, "keys.#", "1"),
			resource.TestCheckResourceAttrPair(address, "keys.0.id", sandboxKeyAddr, "id"),
		)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckSandboxGroupsDestroyed(t),
		Steps: []resource.TestStep{
			{Config: config, Check: resource.ComposeAggregateTestCheckFunc(checks...)},
			{Config: `data "watchfor_sandbox_group" "none" {
  name = ` + quote(name+" none") + `
}`, ExpectError: regexp.MustCompile(`Group of sandboxes not found`)},
		},
	})
}

func TestAccSandbox_validation(t *testing.T) {
	skipUnlessAcc(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: sandboxGroupHCL(`name = "tf-acc-x "`), PlanOnly: true, ExpectError: errorWith("Invalid name")},
			{Config: sandboxGroupHCL(`name = ` + quote(strings.Repeat("a", 81))), PlanOnly: true, ExpectError: errorWith("Got 81")},
			{Config: sandboxGroupHCL(`name = "tf-acc-x"`, `sandbox_provider = "fly"`), PlanOnly: true, ExpectError: errorWith("sandbox_provider")},
			{Config: resourceHCL("watchfor_sandbox_key", "test", `group_id = "agents"`, `name = "Backend"`), PlanOnly: true, ExpectError: errorWith("must be a UUID")},
			{Config: `data "watchfor_sandbox_group" "x" {}`, PlanOnly: true, ExpectError: errorWith("Exactly one of these attributes")},
		},
	})
}

// A name in use, in another letter case: the error has the ID to import.
func TestAccSandboxGroup_conflict(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckSandboxGroupsDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config: sandboxGroupHCL(`name = `+quote(name)) + resourceHCL("watchfor_sandbox_group", "second",
					`name       = `+quote(strings.ToUpper(name)), `depends_on = [watchfor_sandbox_group.test]`),
				ExpectError: errorWith("terraform import"),
			},
		},
	})
}
