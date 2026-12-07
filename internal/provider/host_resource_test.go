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

const hostAddr = "watchfor_host.test"

func init() {
	resource.AddTestSweepers("watchfor_host", &resource.Sweeper{
		Name: "watchfor_host",
		F:    sweepHosts,
	})
}

func sweepHosts(_ string) error {
	c, err := acctest.SweepClient()
	if err != nil {
		return err
	}
	ctx := context.Background()
	hosts, err := c.ListHosts(ctx, "")
	if err != nil {
		return fmt.Errorf("listing hosts: %w", err)
	}
	var failed []string
	for _, h := range hosts {
		if !strings.HasPrefix(h.Name, acctest.NamePrefix) || !acctest.Sweepable(h.CreatedAt) {
			continue
		}
		if err := c.DeleteHost(ctx, h.ID); err != nil {
			failed = append(failed, fmt.Sprintf("%s (%s): %v", h.Name, h.ID, err))
		}
	}
	return sweepFailures("hosts", failed)
}

func hostHCL(lines ...string) string {
	return resourceHCL("watchfor_host", "test", lines...)
}

// testAccCheckHost runs check against the host as the API has it.
func testAccCheckHost(t *testing.T, address string, check func(h *client.Host) error) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		id, err := stateID(s, address)
		if err != nil {
			return err
		}
		host, err := acctest.Client(t).GetHost(context.Background(), id)
		if err != nil {
			return err
		}
		return check(host)
	}
}

// The life of one host: create (the token arrives once), a maintenance
// window on its monitor, import (no token), rotation in place by
// rotation_triggers, rename (replacement: the API cannot change a host),
// removed outside Terraform and recreated.
func TestAccHost_lifecycle(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	var id, token string

	host := func(hostName string, lines ...string) string {
		return hostHCL(append([]string{`name = ` + quote(hostName), `description = "Database server"`}, lines...)...)
	}
	window := windowHCL("host",
		`name             = `+quote(name),
		`starts_at        = "2031-01-01T00:00:00Z"`,
		`duration_minutes = 30`,
		`monitor_ids      = [watchfor_host.test.monitor_id]`,
	)
	rememberToken := func(s *terraform.State) error {
		var err error
		token, err = stateAttr(s, hostAddr, "token")
		return err
	}
	tokenChanged := func(s *terraform.State) error {
		now, err := stateAttr(s, hostAddr, "token")
		if err != nil {
			return err
		}
		if now == "" || now == token {
			return fmt.Errorf("the token was not rotated")
		}
		token = now
		return nil
	}

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			testAccCheckHostsDestroyed(t),
			testAccCheckMaintenanceWindowsDestroyed(t),
		),
		Steps: []resource.TestStep{
			{
				Config: host(name) + window,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(hostAddr, "name", name),
					resource.TestCheckResourceAttr(hostAddr, "description", "Database server"),
					resource.TestMatchResourceAttr(hostAddr, "token", regexp.MustCompile(`^wfh_.{20,}$`)),
					resource.TestCheckResourceAttrSet(hostAddr, "monitor_id"),
					resource.TestCheckResourceAttrSet(hostAddr, "created_at"),
					resource.TestCheckNoResourceAttr(hostAddr, "rotation_triggers"),
					// The host's monitor is accepted where a monitor is.
					resource.TestCheckResourceAttrPair("watchfor_maintenance_window.host", "monitor_ids.0", hostAddr, "monitor_id"),
					rememberID(hostAddr, &id),
					rememberToken,
					testAccCheckHost(t, hostAddr, func(h *client.Host) error {
						if h.Name != name || h.Description == nil || *h.Description != "Database server" || h.Status != "never" || h.Token != nil {
							return fmt.Errorf("API host = %+v", h)
						}
						return nil
					}),
				),
			},
			{
				// The token cannot be read back.
				ResourceName:            hostAddr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"token"},
			},
			{
				Config: host(name, `rotation_triggers = { version = "1" }`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(hostAddr, plancheck.ResourceActionUpdate),
						plancheck.ExpectUnknownValue(hostAddr, tfjsonPath("token")),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(checkSameID(hostAddr, &id), tokenChanged),
			},
			{
				Config: host(name, `rotation_triggers = { version = "2" }`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(hostAddr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(checkSameID(hostAddr, &id), tokenChanged),
			},
			{
				// A rename replaces the host: new ID, new token.
				Config: host(name+"-b", `rotation_triggers = { version = "2" }`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(hostAddr, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					tokenChanged,
					func(s *terraform.State) error {
						newID, err := stateID(s, hostAddr)
						if err != nil {
							return err
						}
						if newID == id {
							return fmt.Errorf("the host was not replaced")
						}
						if _, err := acctest.Client(t).GetHost(context.Background(), id); !client.IsNotFound(err) {
							return stillExists("the replaced host "+id, err)
						}
						id = newID
						return nil
					},
				),
			},
			{
				// Removed outside Terraform: added again.
				PreConfig: func() {
					if err := acctest.Client(t).DeleteHost(context.Background(), id); err != nil {
						t.Fatalf("removing the host outside Terraform: %v", err)
					}
				},
				Config: host(name+"-b", `rotation_triggers = { version = "2" }`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(hostAddr, plancheck.ResourceActionCreate)},
				},
				Check: tokenChanged,
			},
		},
	})
}

// An imported host has no token, and its plan is empty all the same;
// adding rotation_triggers is what issues one.
func TestAccHost_import(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	var id string
	t.Cleanup(func() {
		if id != "" {
			if err := acctest.Client(t).DeleteHost(context.Background(), id); err != nil {
				t.Errorf("removing host %s: %v", id, err)
			}
		}
	})
	importID := func(*terraform.State) (string, error) { return id, nil }

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckHostsDestroyed(t),
		Steps: []resource.TestStep{
			{
				PreConfig: func() {
					h, err := acctest.Client(t).CreateHost(context.Background(), client.HostCreate{Name: name}, client.NewIdempotencyKey())
					if err != nil {
						t.Fatalf("adding a host outside Terraform: %v", err)
					}
					id = h.ID
				},
				Config:             hostHCL(`name = ` + quote(name)),
				ResourceName:       hostAddr,
				ImportState:        true,
				ImportStateIdFunc:  importID,
				ImportStatePersist: true,
			},
			{
				Config: hostHCL(`name = ` + quote(name)),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckNoResourceAttr(hostAddr, "token"),
			},
			{
				Config: hostHCL(`name = `+quote(name), `rotation_triggers = { imported = "now" }`),
				Check: resource.ComposeAggregateTestCheckFunc(
					checkSameID(hostAddr, &id),
					resource.TestMatchResourceAttr(hostAddr, "token", regexp.MustCompile(`^wfh_.{20,}$`)),
				),
			},
		},
	})
}

func TestAccHost_validation(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	cases := []struct {
		config string
		want   string
	}{
		{hostHCL(`name = "-db1"`), `must be letters, digits`},
		{hostHCL(`name = "db 1"`), `must be letters, digits`},
		{hostHCL(`name = ` + quote(strings.Repeat("a", 254))), `Invalid Attribute Value Length`},
		{hostHCL(`name = `+quote(name), `description = `+quote(strings.Repeat("a", 501))), `Invalid Attribute Value Length`},
	}
	var steps []resource.TestStep
	for _, tc := range cases {
		steps = append(steps, resource.TestStep{Config: tc.config, PlanOnly: true, ExpectError: regexp.MustCompile(tc.want)})
	}
	steps = append(steps,
		// Names are unique; the error gives the ID to import.
		resource.TestStep{
			Config: hostHCL(`name = `+quote(name)) +
				resourceHCL("watchfor_host", "twin", `name = `+quote(name), `depends_on = [watchfor_host.test]`),
			ExpectError: regexp.MustCompile(`(?s)A host with this name exists.*terraform import <address>\s+[0-9a-f]{8}-`),
		},
		resource.TestStep{
			ResourceName:  hostAddr,
			Config:        hostHCL(`name = ` + quote(name)),
			ImportState:   true,
			ImportStateId: "db1",
			ExpectError:   regexp.MustCompile(`imported by its ID`),
		},
	)
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckHostsDestroyed(t),
		Steps:                    steps,
	})
}
