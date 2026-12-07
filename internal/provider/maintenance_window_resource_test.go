package provider_test

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

const windowAddr = "watchfor_maintenance_window.test"

func init() {
	resource.AddTestSweepers("watchfor_maintenance_window", &resource.Sweeper{
		Name: "watchfor_maintenance_window",
		F:    sweepMaintenanceWindows,
	})
}

// sweepMaintenanceWindows deletes the test windows, ended ones included:
// they do not count toward the plan's limit, but they are leftovers.
func sweepMaintenanceWindows(_ string) error {
	c, err := acctest.SweepClient()
	if err != nil {
		return err
	}
	ctx := context.Background()
	windows, err := c.ListMaintenanceWindows(ctx)
	if err != nil {
		return fmt.Errorf("listing maintenance windows: %w", err)
	}
	var failed []string
	for _, w := range windows {
		if !strings.HasPrefix(w.Name, acctest.NamePrefix) || !acctest.Sweepable(w.CreatedAt) {
			continue
		}
		if err := c.DeleteMaintenanceWindow(ctx, w.ID); err != nil {
			failed = append(failed, fmt.Sprintf("%s (%s): %v", w.Name, w.ID, err))
		}
	}
	return sweepFailures("maintenance windows", failed)
}

func windowHCL(label string, lines ...string) string {
	return resourceHCL("watchfor_maintenance_window", label, lines...)
}

// apiTime is a timestamp the way the API writes it: UTC with milliseconds.
func apiTime(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

// offsetTime is the same moment written with a UTC offset and no fraction.
func offsetTime(t time.Time) string {
	return t.In(time.FixedZone("", 2*60*60)).Format(time.RFC3339)
}

// testAccCheckWindow runs check against the window as the API has it.
func testAccCheckWindow(t *testing.T, address string, check func(w *client.MaintenanceWindow) error) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		id, err := stateID(s, address)
		if err != nil {
			return err
		}
		window, err := acctest.Client(t).GetMaintenanceWindow(context.Background(), id)
		if err != nil {
			return err
		}
		return check(window)
	}
}

// The life of a one-off window: create with what the server defaults left
// out, import, the same moment in another spelling (no change), update in
// place, drift repaired, deleted outside Terraform and recreated, and a
// change the API cannot make (replacement).
func TestAccMaintenanceWindow_lifecycle(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	start := time.Now().Add(48 * time.Hour).Truncate(time.Second)
	later := start.Add(time.Hour)
	monitor := monitorHCL("heartbeat", `name = `+quote(name), "settings {\n    period_seconds = 3600\n  }")
	var id, monitorIDValue string

	created := func(startsAt string) string {
		return monitor + windowHCL("test",
			`name             = `+quote(name),
			`description      = "Database upgrade"`,
			`starts_at        = `+quote(startsAt),
			`duration_minutes = 30`,
			`monitor_tags     = [`+quote(name)+`, "db"]`,
		)
	}
	updated := func(extra ...string) string {
		return monitor + windowHCL("test", append([]string{
			`name             = ` + quote(name+" b"),
			`starts_at        = ` + quote(offsetTime(later)),
			`duration_minutes = 45`,
			`monitor_ids      = [watchfor_heartbeat_monitor.test.id]`,
			`suppress_alerts  = false`,
			`exclude_from_sla = false`,
			`enabled          = false`,
		}, extra...)...)
	}

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			testAccCheckMaintenanceWindowsDestroyed(t),
			testAccCheckMonitorsDestroyed(t),
		),
		Steps: []resource.TestStep{
			{
				Config: created(apiTime(start)),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(windowAddr, "name", name),
					resource.TestCheckResourceAttr(windowAddr, "starts_at", apiTime(start)),
					resource.TestCheckResourceAttr(windowAddr, "monitor_tags.#", "2"),
					resource.TestCheckNoResourceAttr(windowAddr, "monitor_ids"),
					resource.TestCheckNoResourceAttr(windowAddr, "recurrence_until"),
					// Left to the server.
					resource.TestCheckResourceAttr(windowAddr, "timezone", "UTC"),
					resource.TestCheckResourceAttr(windowAddr, "recurrence", "once"),
					resource.TestCheckResourceAttr(windowAddr, "suppress_alerts", "true"),
					resource.TestCheckResourceAttr(windowAddr, "exclude_from_sla", "true"),
					resource.TestCheckResourceAttr(windowAddr, "mark_maintenance", "true"),
					resource.TestCheckResourceAttr(windowAddr, "enabled", "true"),
					resource.TestCheckResourceAttr(windowAddr, "auto_publish", "false"),
					resource.TestCheckResourceAttr(windowAddr, "status_page_ids.#", "0"),
					resource.TestCheckResourceAttr(windowAddr, "on_destroy", "delete"),
					rememberID(windowAddr, &id),
					rememberID(monitorAddrOf("heartbeat"), &monitorIDValue),
					testAccCheckWindow(t, windowAddr, func(w *client.MaintenanceWindow) error {
						if w.Name != name || w.DurationMinutes != 30 || len(w.MonitorTags) != 2 || len(w.MonitorIDs) != 0 ||
							w.State != client.MaintenanceUpcoming || w.Description == nil || *w.Description != "Database upgrade" {
							return fmt.Errorf("API window = %+v", w)
						}
						return nil
					}),
				),
			},
			{
				ResourceName:      windowAddr,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				// The state of an imported window has the API's spelling of
				// the start. A configuration that writes the same moment
				// with an offset must not show a change.
				Config:          created(offsetTime(start)),
				ResourceName:    windowAddr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
			},
			{
				// The same for a window that is already in state.
				Config: created(offsetTime(start)),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				Config: updated(),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(windowAddr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					checkSameID(windowAddr, &id),
					resource.TestCheckResourceAttr(windowAddr, "starts_at", offsetTime(later)),
					resource.TestCheckNoResourceAttr(windowAddr, "description"),
					resource.TestCheckNoResourceAttr(windowAddr, "monitor_tags"),
					resource.TestCheckResourceAttr(windowAddr, "monitor_ids.#", "1"),
					resource.TestCheckResourceAttr(windowAddr, "enabled", "false"),
					testAccCheckWindow(t, windowAddr, func(w *client.MaintenanceWindow) error {
						if w.Name != name+" b" || w.StartsAt != apiTime(later) || w.DurationMinutes != 45 || w.Description != nil ||
							len(w.MonitorTags) != 0 || len(w.MonitorIDs) != 1 || w.MonitorIDs[0] != monitorIDValue ||
							w.SuppressAlerts || w.ExcludeFromSLA || w.Enabled {
							return fmt.Errorf("API window = %+v", w)
						}
						return nil
					}),
				),
			},
			{
				// Drift: the window is edited in the dashboard.
				PreConfig: func() {
					_, err := acctest.Client(t).UpdateMaintenanceWindow(context.Background(), id, client.MaintenanceWindowUpdate{
						Name:            client.Value(name + " drifted"),
						DurationMinutes: client.Value(int64(120)),
						MonitorTags:     client.Value([]string{"drift"}),
						Enabled:         client.Value(true),
					})
					if err != nil {
						t.Fatalf("changing the window outside Terraform: %v", err)
					}
				},
				Config: updated(),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(windowAddr, plancheck.ResourceActionUpdate)},
				},
				Check: testAccCheckWindow(t, windowAddr, func(w *client.MaintenanceWindow) error {
					if w.Name != name+" b" || w.DurationMinutes != 45 || len(w.MonitorTags) != 0 || w.Enabled {
						return fmt.Errorf("drift was not repaired: %+v", w)
					}
					return nil
				}),
			},
			{
				// Deleted outside Terraform: created again, switched off as
				// configured (a second request: the API creates it on).
				PreConfig: func() {
					if err := acctest.Client(t).DeleteMaintenanceWindow(context.Background(), id); err != nil {
						t.Fatalf("deleting the window outside Terraform: %v", err)
					}
				},
				Config: updated(),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(windowAddr, plancheck.ResourceActionCreate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					rememberID(windowAddr, &id),
					testAccCheckWindow(t, windowAddr, func(w *client.MaintenanceWindow) error {
						if w.Enabled {
							return fmt.Errorf("the recreated window is switched on")
						}
						return nil
					}),
				),
			},
			{
				// The API cannot change the time zone of a window.
				Config: updated(`timezone = "Europe/Vilnius"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(windowAddr, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(windowAddr, "timezone", "Europe/Vilnius"),
					func(s *terraform.State) error {
						newID, err := stateID(s, windowAddr)
						if err != nil {
							return err
						}
						if newID == id {
							return fmt.Errorf("the window was not replaced")
						}
						if _, err := acctest.Client(t).GetMaintenanceWindow(context.Background(), id); !client.IsNotFound(err) {
							return stillExists("the replaced window "+id, err)
						}
						return nil
					},
				),
			},
		},
	})
}

// A recurring window with everything the API fixes at creation, created
// switched off; every one of those attributes replaces the window.
func TestAccMaintenanceWindow_recurring(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	start := time.Now().Add(72 * time.Hour).Truncate(time.Second)
	until := start.Add(90 * 24 * time.Hour)
	var id string

	config := func(recurrence string, until time.Time, spell func(time.Time) string) string {
		return windowHCL("test",
			`name             = `+quote(name),
			`starts_at        = `+quote(spell(start)),
			`duration_minutes = 60`,
			`monitor_tags     = [`+quote(name)+`]`,
			`timezone         = "Europe/Vilnius"`,
			`recurrence       = `+quote(recurrence),
			`recurrence_until = `+quote(spell(until)),
			`mark_maintenance = false`,
			`enabled          = false`,
		)
	}

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMaintenanceWindowsDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config: config("weekly", until, apiTime),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(windowAddr, "recurrence", "weekly"),
					resource.TestCheckResourceAttr(windowAddr, "recurrence_until", apiTime(until)),
					resource.TestCheckResourceAttr(windowAddr, "enabled", "false"),
					rememberID(windowAddr, &id),
					testAccCheckWindow(t, windowAddr, func(w *client.MaintenanceWindow) error {
						if w.Recurrence != "weekly" || w.Timezone != "Europe/Vilnius" || w.MarkMaintenance || w.Enabled ||
							w.RecurrenceUntil == nil || *w.RecurrenceUntil != apiTime(until) || w.State != client.MaintenanceDisabled {
							return fmt.Errorf("API window = %+v", w)
						}
						return nil
					}),
				),
			},
			{
				ResourceName:      windowAddr,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				// Both timestamps in another spelling: nothing to do, and
				// above all no replacement.
				Config: config("weekly", until, offsetTime),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				Config: config("weekly", until.Add(24*time.Hour), apiTime),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(windowAddr, plancheck.ResourceActionDestroyBeforeCreate)},
				},
			},
			{
				Config: config("daily", until.Add(24*time.Hour), apiTime),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(windowAddr, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				Check: resource.TestCheckResourceAttr(windowAddr, "recurrence", "daily"),
			},
		},
	})
}

// on_destroy = "end": a running window is ended and kept, a recurring one
// is also switched off, one that has not started is deleted.
func TestAccMaintenanceWindow_endOnDestroy(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	running := time.Now().Add(-time.Minute).Truncate(time.Second)
	future := time.Now().Add(48 * time.Hour).Truncate(time.Second)
	ids := map[string]string{}

	window := func(label string, start time.Time, lines ...string) string {
		return windowHCL(label, append([]string{
			`name             = ` + quote(name+" "+label),
			`starts_at        = ` + quote(apiTime(start)),
			`duration_minutes = 60`,
			`monitor_tags     = [` + quote(name) + `]`,
			`on_destroy       = "end"`,
		}, lines...)...)
	}
	config := window("once", running) + window("daily", running, `recurrence = "daily"`) + window("later", future)

	t.Cleanup(func() {
		for label, id := range ids {
			if err := acctest.Client(t).DeleteMaintenanceWindow(context.Background(), id); err != nil {
				t.Errorf("deleting the %s window %s: %v", label, id, err)
			}
		}
	})
	get := func(label string) (*client.MaintenanceWindow, error) {
		return acctest.Client(t).GetMaintenanceWindow(context.Background(), ids[label])
	}

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: func(s *terraform.State) error {
					for _, label := range []string{"once", "daily", "later"} {
						id, err := stateID(s, "watchfor_maintenance_window."+label)
						if err != nil {
							return err
						}
						ids[label] = id
					}
					return nil
				},
			},
			{
				// Everything is removed from the configuration.
				Config: "data \"watchfor_organization\" \"current\" {}\n",
				Check: func(*terraform.State) error {
					once, err := get("once")
					if err != nil {
						return fmt.Errorf("the running one-off window was not kept: %w", err)
					}
					if once.State != client.MaintenanceEnded {
						return fmt.Errorf("the one-off window is %s, want ended", once.State)
					}
					daily, err := get("daily")
					if err != nil {
						return fmt.Errorf("the running recurring window was not kept: %w", err)
					}
					if daily.Enabled || daily.State != client.MaintenanceDisabled {
						return fmt.Errorf("the recurring window: enabled = %v, state = %s; want switched off", daily.Enabled, daily.State)
					}
					if _, err := get("later"); !client.IsNotFound(err) {
						return stillExists("the window that had not started", err)
					}
					delete(ids, "later")
					return nil
				},
			},
		},
	})
}

func TestAccMaintenanceWindow_validation(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	start := time.Now().Add(48 * time.Hour).Truncate(time.Second)
	base := []string{`name = ` + quote(name), `starts_at = ` + quote(apiTime(start)), `duration_minutes = 30`}
	with := func(lines ...string) string {
		return windowHCL("test", append(append([]string{}, base...), lines...)...)
	}
	tagged := `monitor_tags = ["db"]`

	cases := []struct {
		config string
		want   string
	}{
		{with(), `covers no monitor`},
		{with(`monitor_ids = []`, `monitor_tags = []`), `covers no monitor`},
		{with(tagged, `monitor_ids = ["shop"]`), `must be a UUID`},
		{with(tagged, `recurrence = "yearly"`), `Invalid Attribute Value Match`},
		{with(tagged, `on_destroy = "keep"`), `Invalid Attribute Value Match`},
		{with(tagged, `recurrence_until = "next spring"`), `Invalid RFC3339 String Value`},
		{windowHCL("test", `name = `+quote(name), `starts_at = "tomorrow"`, `duration_minutes = 30`, tagged), `Invalid RFC3339 String Value`},
		{windowHCL("test", `name = `+quote(name), `starts_at = `+quote(apiTime(start)), `duration_minutes = 1`, tagged), `Invalid Attribute Value`},
	}
	var steps []resource.TestStep
	for _, tc := range cases {
		steps = append(steps, resource.TestStep{Config: tc.config, PlanOnly: true, ExpectError: regexp.MustCompile(tc.want)})
	}
	steps = append(steps,
		// What only the API can judge comes back with its own message.
		resource.TestStep{
			Config:      with(tagged, `recurrence = "daily"`, `recurrence_until = `+quote(apiTime(start.Add(-time.Hour)))),
			ExpectError: regexp.MustCompile(`Could not create the maintenance window(?s).*400`),
		},
		resource.TestStep{
			Config:      with(tagged, `timezone = "Mars/Olympus_Mons"`),
			ExpectError: regexp.MustCompile(`Could not create the maintenance window(?s).*400`),
		},
		resource.TestStep{
			Config:      with(`monitor_ids = ["0b0f4a52-4a4c-4d54-9f43-3f0c2f0e7a11"]`),
			ExpectError: regexp.MustCompile(`Could not create the maintenance window(?s).*400.*0b0f4a52`),
		},
		resource.TestStep{
			ResourceName:  windowAddr,
			Config:        with(tagged),
			ImportState:   true,
			ImportStateId: "nightly",
			ExpectError:   regexp.MustCompile(`imported by its ID`),
		},
	)
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMaintenanceWindowsDestroyed(t),
		Steps:                    steps,
	})
}
