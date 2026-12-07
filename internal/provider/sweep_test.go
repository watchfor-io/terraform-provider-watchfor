package provider_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
)

// TestMain enables the sweepers: `go test ./internal/provider -sweep=all`
// (make sweep) deletes what interrupted acceptance tests left behind.
//
// A sweeper lives next to its resource's tests and registers itself in an
// init function, so adding one touches no shared file. It deletes only what
// acctest.Sweepable allows: test runs on several CLIs share an organization,
// and a sweep must not delete the objects of a run that is still going. Order comes from the
// Dependencies field. Alert rules need no sweeper: they are deleted with
// their monitor.
func TestMain(m *testing.M) {
	resource.TestMain(m)
}

func init() {
	resource.AddTestSweepers("watchfor_monitors", &resource.Sweeper{
		Name: "watchfor_monitors",
		F:    sweepMonitors,
	})
}

func sweepMonitors(_ string) error {
	c, err := acctest.SweepClient()
	if err != nil {
		return err
	}
	ctx := context.Background()
	monitors, err := c.ListMonitors(ctx, clientMonitorQuery(acctest.NamePrefix))
	if err != nil {
		return fmt.Errorf("listing monitors: %w", err)
	}
	var failed []string
	for _, m := range monitors {
		// The query matches the target too; only names decide.
		if !strings.HasPrefix(m.Name, acctest.NamePrefix) {
			continue
		}
		// The listing has no creation time; the monitor itself has.
		created := m.CreatedAt
		if created == "" {
			full, err := c.GetMonitor(ctx, m.ID)
			if err != nil {
				failed = append(failed, fmt.Sprintf("%s (%s): %v", m.Name, m.ID, err))
				continue
			}
			created = full.CreatedAt
		}
		if !acctest.Sweepable(created) {
			continue
		}
		if err := c.DeleteMonitor(ctx, m.ID); err != nil {
			failed = append(failed, fmt.Sprintf("%s (%s): %v", m.Name, m.ID, err))
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("monitors that could not be deleted:\n  %s", strings.Join(failed, "\n  "))
	}
	return nil
}
