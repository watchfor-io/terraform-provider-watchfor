package provider_test

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

const scheduleAddr = "watchfor_report_schedule.test"

// envReportSchedules opts in to the tests that change the report
// schedules of the test organization.
const envReportSchedules = "WATCHFOR_ACC_REPORT_SCHEDULES"

func init() {
	resource.AddTestSweepers("watchfor_report_schedule", &resource.Sweeper{
		Name: "watchfor_report_schedule",
		F:    sweepReportSchedules,
	})
}

// sweepReportSchedules takes the test recipients out of both schedules. A
// schedule cannot be deleted; one that is left without recipients is off.
//
// A schedule has no timestamp, so acctest.Sweepable cannot say whether a
// running test owns it. The sweeper therefore acts only when the sweep was
// asked to delete everything (WATCHFOR_SWEEP_MIN_AGE=0); the tests put the
// schedules back themselves.
func sweepReportSchedules(_ string) error {
	if !sweepsEverything() {
		return nil
	}
	c, err := acctest.SweepClient()
	if err != nil {
		return err
	}
	ctx := context.Background()
	schedules, err := c.ListReportSchedules(ctx)
	if err != nil {
		return fmt.Errorf("listing report schedules: %w", err)
	}
	var failed []string
	for _, s := range schedules {
		keep := []string{}
		for _, r := range s.Recipients {
			if !strings.Contains(strings.ToLower(r), acctest.NamePrefix) {
				keep = append(keep, r)
			}
		}
		if len(keep) == len(s.Recipients) {
			continue
		}
		update := client.ReportScheduleUpdate{Recipients: client.Value(keep), Enabled: client.Value(s.Enabled && len(keep) > 0)}
		if _, err := c.UpdateReportSchedule(ctx, s.Frequency, update); err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", s.Frequency, err))
		}
	}
	return sweepFailures("report schedules", failed)
}

// sweepsEverything reports whether the sweep was started with
// WATCHFOR_SWEEP_MIN_AGE=0.
func sweepsEverything() bool {
	minAge, err := time.ParseDuration(os.Getenv(acctest.EnvSweepMinAge))
	return err == nil && minAge == 0
}

func scheduleHCL(lines ...string) string {
	return resourceHCL("watchfor_report_schedule", "test", lines...)
}

// keepReportSchedules puts both schedules of the test organization back
// the way they were when the test ends. They are the organization's own
// settings: a test borrows them.
func keepReportSchedules(t *testing.T) {
	t.Helper()
	before, err := acctest.Client(t).ListReportSchedules(context.Background())
	if err != nil {
		t.Fatalf("reading the report schedules: %v", err)
	}
	t.Cleanup(func() {
		for _, s := range before {
			recipients := s.Recipients
			if recipients == nil {
				recipients = []string{}
			}
			_, err := acctest.Client(t).UpdateReportSchedule(context.Background(), s.Frequency, client.ReportScheduleUpdate{
				Enabled:    client.Value(s.Enabled),
				Recipients: client.Value(recipients),
			})
			if err != nil {
				t.Errorf("restoring the %s report schedule: %v", s.Frequency, err)
			}
		}
	})
}

// testAccCheckSchedule compares a schedule as the API has it.
func testAccCheckSchedule(t *testing.T, frequency string, enabled bool, recipients ...string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		s, err := acctest.Client(t).GetReportSchedule(context.Background(), frequency)
		if err != nil {
			return err
		}
		got := append([]string{}, s.Recipients...)
		sort.Strings(got)
		want := append([]string{}, recipients...)
		sort.Strings(want)
		if s.Enabled != enabled || !slices.Equal(got, want) {
			return fmt.Errorf("API %s schedule = %+v, want enabled = %v, recipients = %v", frequency, s, enabled, want)
		}
		return nil
	}
}

// The life of a schedule. It is a singleton: creating takes it over,
// destroying switches it off and empties it, and changing the frequency
// moves the resource to the other schedule.
//
// Every organization has one schedule per frequency, and this test uses
// both: it cannot run next to another run of itself in the same
// organization. It is opt-in, WATCHFOR_ACC_REPORT_SCHEDULES=1, on one leg
// of the test matrix, and it is not parallel.
func TestAccReportSchedule_lifecycle(t *testing.T) {
	skipUnlessAcc(t)
	if os.Getenv(envReportSchedules) == "" {
		t.Skipf("changes the organization's report schedules; set %s=1 to run it (one run at a time)", envReportSchedules)
	}
	keepReportSchedules(t)
	name := acctest.RandomName()
	a, b := testEmail(name+"-a"), testEmail(name+"-b")

	config := func(frequency string, enabled bool, recipients ...string) string {
		quoted := make([]string, len(recipients))
		for i, r := range recipients {
			quoted[i] = quote(r)
		}
		return scheduleHCL(
			`frequency  = `+quote(frequency),
			fmt.Sprintf(`enabled    = %v`, enabled),
			`recipients = [`+strings.Join(quoted, ", ")+`]`,
		)
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		// Destroyed means: off, and nobody on the list.
		CheckDestroy: testAccCheckSchedule(t, client.ReportMonthly, false),
		Steps: []resource.TestStep{
			{
				Config: config(client.ReportWeekly, true, a, b),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(scheduleAddr, "frequency", "weekly"),
					resource.TestCheckResourceAttr(scheduleAddr, "enabled", "true"),
					resource.TestCheckResourceAttr(scheduleAddr, "recipients.#", "2"),
					testAccCheckSchedule(t, client.ReportWeekly, true, a, b),
				),
			},
			{
				ResourceName:                         scheduleAddr,
				ImportState:                          true,
				ImportStateId:                        client.ReportWeekly,
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "frequency",
			},
			{
				// An import block with the same configuration is a no-op.
				ResourceName:    scheduleAddr,
				ImportState:     true,
				ImportStateId:   client.ReportWeekly,
				ImportStateKind: resource.ImportBlockWithID,
			},
			{
				// Off, with a recipient kept on the list.
				Config: config(client.ReportWeekly, false, a),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(scheduleAddr, plancheck.ResourceActionUpdate)},
				},
				Check: testAccCheckSchedule(t, client.ReportWeekly, false, a),
			},
			{
				// Drift: switched on and re-addressed in the dashboard.
				PreConfig: func() {
					_, err := acctest.Client(t).UpdateReportSchedule(context.Background(), client.ReportWeekly, client.ReportScheduleUpdate{
						Enabled:    client.Value(true),
						Recipients: client.Value([]string{b}),
					})
					if err != nil {
						t.Fatalf("changing the schedule outside Terraform: %v", err)
					}
				},
				Config: config(client.ReportWeekly, false, a),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(scheduleAddr, plancheck.ResourceActionUpdate)},
				},
				Check: testAccCheckSchedule(t, client.ReportWeekly, false, a),
			},
			{
				// Off and empty is a valid schedule.
				Config: config(client.ReportWeekly, false),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(scheduleAddr, "recipients.#", "0"),
					testAccCheckSchedule(t, client.ReportWeekly, false),
				),
			},
			{
				Config: config(client.ReportWeekly, true, a, b),
				Check:  testAccCheckSchedule(t, client.ReportWeekly, true, a, b),
			},
			{
				// The other frequency is the other schedule: the weekly one
				// is "destroyed" (off, empty), the monthly one taken over.
				Config: config(client.ReportMonthly, true, a),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(scheduleAddr, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckSchedule(t, client.ReportWeekly, false),
					testAccCheckSchedule(t, client.ReportMonthly, true, a),
				),
			},
		},
	})
}

func TestAccReportSchedule_validation(t *testing.T) {
	skipUnlessAcc(t)
	cases := []struct {
		config string
		want   string
	}{
		{scheduleHCL(`frequency = "daily"`, `enabled = false`, `recipients = []`), `Invalid Attribute Value Match`},
		{scheduleHCL(`frequency = "weekly"`, `enabled = true`, `recipients = []`), `needs a recipient`},
		{scheduleHCL(`frequency = "weekly"`, `enabled = true`, `recipients = ["ops"]`), `must be an email address`},
		{scheduleHCL(`frequency = "weekly"`, `enabled = true`,
			`recipients = ["a@example.com", "b@example.com", "c@example.com", "d@example.com", "e@example.com", "f@example.com"]`), `Invalid Attribute Value`},
		{scheduleHCL(`frequency = "weekly"`, `recipients = ["a@example.com"]`), `Missing required argument`},
	}
	var steps []resource.TestStep
	for _, tc := range cases {
		steps = append(steps, resource.TestStep{Config: tc.config, PlanOnly: true, ExpectError: regexp.MustCompile(tc.want)})
	}
	steps = append(steps, resource.TestStep{
		ResourceName:  scheduleAddr,
		Config:        scheduleHCL(`frequency = "weekly"`, `enabled = false`, `recipients = []`),
		ImportState:   true,
		ImportStateId: "daily",
		ExpectError:   regexp.MustCompile(`imported by its frequency`),
	})
	// Plan-only steps and a refused import: nothing is written.
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps:                    steps,
	})
}
