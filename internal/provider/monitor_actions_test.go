package provider_test

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// monitorActionsHCL is a monitor that is checked and paused when it is
// created, and resumed when its description changes. `paused` is left out
// of the configuration, so the actions' changes are not drift.
//
// Every action selects the monitor by tag: an action that refers to the
// resource whose action_trigger runs it is a reference cycle for Terraform
// 1.17 as soon as that resource changes. Selection by ID is covered by the
// error test and by the check_now example (triggered by terraform_data).
func monitorActionsHCL(name, tag, location, description string) string {
	return `
resource "watchfor_http_monitor" "test" {
  name        = ` + quote(name) + `
  target      = "https://example.com"
  description = ` + quote(description) + `
  tags        = [` + quote(tag) + `]
  locations   = [` + quote(location) + `]

  lifecycle {
    action_trigger {
      events  = [after_create]
      actions = [action.watchfor_check_now.test, action.watchfor_pause_monitors.test]
    }
    action_trigger {
      events  = [after_update]
      actions = [action.watchfor_resume_monitors.test]
    }
  }
}

action "watchfor_check_now" "test" {
  config {
    tag             = ` + quote(tag) + `
    wait_for_result = true
    timeout_seconds = 120
  }
}

action "watchfor_pause_monitors" "test" {
  config {
    tag = ` + quote(tag) + `
  }
}

action "watchfor_resume_monitors" "test" {
  config {
    tag = ` + quote(tag) + `
  }
}
`
}

func testAccCheckMonitorActive(t *testing.T, want bool) resource.TestCheckFunc {
	return testAccCheckMonitor(t, "watchfor_http_monitor.test", func(m *client.Monitor, _ map[string]any) error {
		if m.Active != want {
			return fmt.Errorf("monitor %s: active = %v, want %v", m.ID, m.Active, want)
		}
		return nil
	})
}

// The monitor actions against the API: a check right after the create that
// must reach example.com, a pause by tag, a resume by tag. The plan after
// each step is empty: actions change the monitor, not its configuration.
func TestAccMonitorActions(t *testing.T) {
	skipWithoutActions(t)
	name := acctest.RandomName()
	tag := strings.ToLower(strings.TrimPrefix(acctest.RandomName(), acctest.NamePrefix))
	location := acctest.MonitoringLocationID(t)

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMonitorsDestroyed(t),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_14_0)},
		Steps: []resource.TestStep{
			{
				Config: monitorActionsHCL(name, tag, location, "created"),
				Check:  testAccCheckMonitorActive(t, false),
			},
			{
				Config: monitorActionsHCL(name, tag, location, "changed"),
				Check:  testAccCheckMonitorActive(t, true),
			},
		},
	})
}

// A tag that no monitor has is an error, not a run that does nothing; so is
// an ID the organization has no monitor with. Exactly one of monitor_ids
// and tag is accepted.
func TestAccMonitorActions_errors(t *testing.T) {
	skipWithoutActions(t)
	name := acctest.RandomName()
	unused := strings.ToLower(strings.TrimPrefix(acctest.RandomName(), acctest.NamePrefix))
	// Each step creates a monitor of its own: an after_create action runs
	// only when the resource is created.
	trigger := func(address, action string) string {
		return `
resource "watchfor_heartbeat_monitor" "` + address + `" {
  name = ` + quote(name+"-"+address) + `

  lifecycle {
    action_trigger {
      events  = [after_create]
      actions = [` + action + `]
    }
  }
}
`
	}
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMonitorsDestroyed(t),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_14_0)},
		Steps: []resource.TestStep{
			{
				Config: trigger("both", "action.watchfor_pause_monitors.test") + `
action "watchfor_pause_monitors" "test" {
  config {
    monitor_ids = [watchfor_heartbeat_monitor.both.id]
    tag         = "x"
  }
}
`,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`(?s)monitor_ids.*tag|tag.*monitor_ids`),
			},
			{
				Config: trigger("tagged", "action.watchfor_pause_monitors.test") + `
action "watchfor_pause_monitors" "test" {
  config {
    tag = ` + quote(unused) + `
  }
}
`,
				ExpectError: regexp.MustCompile(`No monitor has this tag`),
			},
			{
				Config: trigger("unknown", "action.watchfor_resume_monitors.test") + `
action "watchfor_resume_monitors" "test" {
  config {
    monitor_ids = [watchfor_heartbeat_monitor.unknown.id, "00000000-0000-4000-8000-000000000000"]
  }
}
`,
				ExpectError: regexp.MustCompile(`Monitors not found`),
			},
		},
	})
}

// A window that has started is ended by the action; the plan afterwards is
// empty. Triggered again on a window that no longer runs, the action warns
// and does not fail.
func TestAccCompleteMaintenanceWindowAction(t *testing.T) {
	skipWithoutActions(t)
	name := acctest.RandomName()
	// Started a moment ago: the API counts it as running at once.
	start := time.Now().UTC().Add(-30 * time.Second).Truncate(time.Second).Format(time.RFC3339)
	config := func(description string) string {
		return `
resource "watchfor_heartbeat_monitor" "test" {
  name = ` + quote(name) + `
}

resource "watchfor_maintenance_window" "test" {
  name             = ` + quote(name) + `
  description      = ` + quote(description) + `
  starts_at        = ` + quote(start) + `
  duration_minutes = 60
  monitor_ids      = [watchfor_heartbeat_monitor.test.id]

  lifecycle {
    action_trigger {
      events  = [after_create, after_update]
      actions = [action.watchfor_complete_maintenance_window.test]
    }
  }
}

action "watchfor_complete_maintenance_window" "test" {
  config {
    maintenance_window_id = watchfor_maintenance_window.test.id
  }
}
`
	}
	windowState := func(want string) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			rs, ok := s.RootModule().Resources["watchfor_maintenance_window.test"]
			if !ok {
				return fmt.Errorf("watchfor_maintenance_window.test is not in the state")
			}
			w, err := acctest.Client(t).GetMaintenanceWindow(context.Background(), rs.Primary.ID)
			if err != nil {
				return err
			}
			if w.State != want {
				return fmt.Errorf("window %s: state %q, want %q", w.ID, w.State, want)
			}
			return nil
		}
	}
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             resource.ComposeTestCheckFunc(testAccCheckMaintenanceWindowsDestroyed(t), testAccCheckMonitorsDestroyed(t)),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_14_0)},
		Steps: []resource.TestStep{
			{
				Config: config("deploy"),
				Check:  windowState(client.MaintenanceEnded),
			},
			{
				// Ended already: a warning, the apply succeeds.
				Config: config("deploy, second run"),
				Check:  windowState(client.MaintenanceEnded),
			},
		},
	})
}
