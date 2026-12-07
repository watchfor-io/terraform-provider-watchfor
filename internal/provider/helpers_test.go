package provider_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/monitortype"
)

func clientMonitorQuery(q string) client.MonitorListOptions {
	return client.MonitorListOptions{Query: q}
}

// testAccCheckMonitorsDestroyed is the CheckDestroy of every test that
// creates monitors: each one in the final state must be gone (404). Alert
// rules go with their monitor.
func testAccCheckMonitorsDestroyed(t *testing.T) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		c := acctest.Client(t)
		for name, rs := range s.RootModule().Resources {
			if !strings.HasPrefix(rs.Type, "watchfor_") || !strings.HasSuffix(rs.Type, "_monitor") {
				continue
			}
			_, err := c.GetMonitor(context.Background(), rs.Primary.ID)
			if err == nil {
				return fmt.Errorf("%s: monitor %s still exists", name, rs.Primary.ID)
			}
			if !client.IsNotFound(err) {
				return fmt.Errorf("%s: checking monitor %s: %w", name, rs.Primary.ID, err)
			}
		}
		return nil
	}
}

// monitorID returns the ID of a monitor resource in state.
func monitorID(s *terraform.State, address string) (string, error) {
	rs, ok := s.RootModule().Resources[address]
	if !ok {
		return "", fmt.Errorf("%s is not in state", address)
	}
	return rs.Primary.ID, nil
}

// testAccCheckMonitor runs check against the monitor as the API has it.
func testAccCheckMonitor(t *testing.T, address string, check func(m *client.Monitor, cfg map[string]any) error) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		id, err := monitorID(s, address)
		if err != nil {
			return err
		}
		m, err := acctest.Client(t).GetMonitor(context.Background(), id)
		if err != nil {
			return err
		}
		cfg, err := decodeConfig(m)
		if err != nil {
			return err
		}
		return check(m, cfg)
	}
}

// testAccCheckRule runs check against an alert rule as the API has it.
func testAccCheckRule(t *testing.T, address string, check func(r *client.AlertRule) error) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[address]
		if !ok {
			return fmt.Errorf("%s is not in state", address)
		}
		rule, err := acctest.Client(t).GetAlertRule(context.Background(), rs.Primary.Attributes["monitor_id"], rs.Primary.ID)
		if err != nil {
			return err
		}
		return check(rule)
	}
}

// ruleImportID builds the composite import ID of an alert rule.
func ruleImportID(address string) resource.ImportStateIdFunc {
	return func(s *terraform.State) (string, error) {
		rs, ok := s.RootModule().Resources[address]
		if !ok {
			return "", fmt.Errorf("%s is not in state", address)
		}
		return rs.Primary.Attributes["monitor_id"] + "/" + rs.Primary.ID, nil
	}
}

func decodeConfig(m *client.Monitor) (map[string]any, error) {
	return monitortype.DecodeConfig(m.Config)
}

func tfjsonPath(name string) tfjsonpath.Path { return tfjsonpath.New(name) }
