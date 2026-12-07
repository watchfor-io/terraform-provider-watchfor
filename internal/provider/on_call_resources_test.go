package provider_test

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// The on-call tests are not parallel. A plan allows a handful of on-call
// schedules, the test organization is shared by the runs on every CLI, and
// tests that run one after the other hold one or two schedules at a time.

const (
	onCallScheduleAddr = "watchfor_on_call_schedule.test"
	policyAddr         = "watchfor_escalation_policy.test"
	overrideAddr       = "watchfor_on_call_override.test"
)

func init() {
	resource.AddTestSweepers("watchfor_escalation_policy", &resource.Sweeper{
		Name: "watchfor_escalation_policy",
		F: func(string) error {
			c, err := acctest.SweepClient()
			if err != nil {
				return err
			}
			ctx := context.Background()
			policies, err := c.ListEscalationPolicies(ctx)
			if err != nil {
				return fmt.Errorf("listing escalation policies: %w", err)
			}
			var failed []string
			for _, p := range policies {
				// A policy has no creation time in the API; its name has.
				if !acctest.SweepableName(p.Name) {
					continue
				}
				if err := c.DeleteEscalationPolicy(ctx, p.ID, true); err != nil {
					failed = append(failed, fmt.Sprintf("%s (%d): %v", p.Name, p.ID, err))
				}
			}
			if len(failed) > 0 {
				return fmt.Errorf("escalation policies that could not be deleted:\n  %s", strings.Join(failed, "\n  "))
			}
			return nil
		},
	})
	resource.AddTestSweepers("watchfor_on_call_schedule", &resource.Sweeper{
		Name:         "watchfor_on_call_schedule",
		Dependencies: []string{"watchfor_escalation_policy"},
		F: func(string) error {
			c, err := acctest.SweepClient()
			if err != nil {
				return err
			}
			ctx := context.Background()
			schedules, err := c.ListOnCallSchedules(ctx)
			if err != nil {
				return fmt.Errorf("listing on-call schedules: %w", err)
			}
			var failed []string
			for _, s := range schedules {
				if !acctest.SweepableName(s.Name) {
					continue
				}
				// Overrides go with their schedule.
				if _, err := c.DeleteOnCallSchedule(ctx, s.ID, true); err != nil {
					failed = append(failed, fmt.Sprintf("%s (%d): %v", s.Name, s.ID, err))
				}
			}
			if len(failed) > 0 {
				return fmt.Errorf("on-call schedules that could not be deleted:\n  %s", strings.Join(failed, "\n  "))
			}
			return nil
		},
	})
}

// memberIDs returns the IDs of n members of the test organization.
func memberIDs(t *testing.T, n int) []string {
	t.Helper()
	members := acctest.Members(t, n)
	ids := make([]string, n)
	for i := range ids {
		ids[i] = members[i].ID
	}
	return ids
}

func quoteAll(values []string) string {
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = quote(v)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// onCallScheduleHCL renders watchfor_on_call_schedule.test from attribute lines.
func onCallScheduleHCL(lines ...string) string {
	return "resource \"watchfor_on_call_schedule\" \"test\" {\n  " + strings.Join(lines, "\n  ") + "\n}\n"
}

// layerHCL is one `layer` block.
func layerHCL(lines ...string) string {
	return "layer {\n    " + strings.Join(lines, "\n    ") + "\n  }"
}

func layersHCL(layers ...string) string {
	return strings.Join(layers, "\n  ")
}

// weeklyLayer is the simplest layer: a weekly rotation of the participants.
func weeklyLayer(participants []string) string {
	return layerHCL(`rotation = "weekly"`, `handoff_time = "09:00"`, `anchor_date = "2026-11-30"`, `participant_ids = `+quoteAll(participants))
}

// fixtureSchedule creates a schedule through the API, outside Terraform,
// for tests of what refers to a schedule. It is deleted when the test ends.
func fixtureSchedule(t *testing.T, participants []string) *client.OnCallSchedule {
	t.Helper()
	c := acctest.Client(t)
	handoff := "09:00"
	schedule, err := c.CreateOnCallSchedule(context.Background(), client.OnCallScheduleCreate{
		Name:     acctest.TimedName(),
		Timezone: "UTC",
		Layers:   []client.OnCallLayerInput{{Rotation: "weekly", HandoffTime: &handoff, AnchorDate: "2026-11-30", Participants: participants}},
	}, client.NewIdempotencyKey())
	if err != nil {
		t.Fatalf("creating a schedule for the test: %v", err)
	}
	t.Cleanup(func() {
		if _, err := c.DeleteOnCallSchedule(context.Background(), schedule.ID, true); err != nil {
			t.Errorf("deleting the schedule of the test (%d): %v", schedule.ID, err)
		}
	})
	return schedule
}

func integerID(s *terraform.State, address string) (int64, error) {
	rs, ok := s.RootModule().Resources[address]
	if !ok {
		return 0, fmt.Errorf("%s is not in state", address)
	}
	return strconv.ParseInt(rs.Primary.Attributes["id"], 10, 64)
}

func testAccCheckOnCallDestroyed(t *testing.T) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		c := acctest.Client(t)
		ctx := context.Background()
		for name, rs := range s.RootModule().Resources {
			id, _ := strconv.ParseInt(rs.Primary.Attributes["id"], 10, 64)
			var err error
			switch rs.Type {
			case "watchfor_on_call_schedule":
				_, err = c.GetOnCallSchedule(ctx, id)
			case "watchfor_escalation_policy":
				_, err = c.GetEscalationPolicy(ctx, id)
			default:
				continue
			}
			if err == nil {
				return fmt.Errorf("%s: %s %d still exists", name, rs.Type, id)
			}
			if !client.IsNotFound(err) {
				return fmt.Errorf("%s: checking %s %d: %w", name, rs.Type, id, err)
			}
		}
		return nil
	}
}

// ── watchfor_on_call_schedule ───────────────────────────────────────────────

func TestAccOnCallSchedule_lifecycle(t *testing.T) {
	skipUnlessAcc(t)
	members := memberIDs(t, 3)
	name := acctest.TimedName()
	var id int64

	created := onCallScheduleHCL(
		`name     = `+quote(name),
		`timezone = "Europe/Vilnius"`,
		layersHCL(
			layerHCL(`rotation = "weekly"`, `handoff_time = "09:30"`, `anchor_date = "2026-11-30"`, `participant_ids = `+quoteAll(members)),
			layerHCL(`rotation = "custom"`, `interval_days = 3`, `handoff_time = "18:00"`, `anchor_date = "2026-12-01"`,
				`participant_ids = `+quoteAll([]string{members[2], members[0]}),
				"restrictions {\n      start = \"18:00\"\n      end   = \"08:00\"\n      days  = [6, 7]\n    }"),
		),
	)
	updated := onCallScheduleHCL(
		`name     = `+quote(name+"-2"),
		`timezone = "America/New_York"`,
		`enabled  = false`,
		layersHCL(
			// The order of the participants is the rotation.
			layerHCL(`rotation = "daily"`, `handoff_time = "08:00"`, `anchor_date = "2026-12-01"`, `participant_ids = `+quoteAll([]string{members[1], members[0]}),
				"restrictions {\n      days = [1, 2, 3, 4, 5]\n    }"),
		),
	)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckOnCallDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config: created,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr(onCallScheduleAddr, "id", regexp.MustCompile(`^[1-9][0-9]*$`)),
					resource.TestCheckResourceAttr(onCallScheduleAddr, "enabled", "true"), // left to the server
					resource.TestCheckResourceAttr(onCallScheduleAddr, "layer.#", "2"),
					resource.TestCheckResourceAttr(onCallScheduleAddr, "layer.0.participant_ids.0", members[0]),
					resource.TestCheckNoResourceAttr(onCallScheduleAddr, "layer.0.interval_days"),
					resource.TestCheckResourceAttr(onCallScheduleAddr, "layer.1.interval_days", "3"),
					resource.TestCheckResourceAttr(onCallScheduleAddr, "layer.1.restrictions.days.#", "2"),
					resource.TestCheckResourceAttr(onCallScheduleAddr, "force_destroy", "false"),
					func(s *terraform.State) error {
						var err error
						if id, err = integerID(s, onCallScheduleAddr); err != nil {
							return err
						}
						got, err := acctest.Client(t).GetOnCallSchedule(context.Background(), id)
						if err != nil {
							return err
						}
						if got.Name != name || got.Timezone != "Europe/Vilnius" || !got.Enabled || len(got.Layers) != 2 {
							return fmt.Errorf("API schedule = %+v", got)
						}
						first, second := got.Layers[0], got.Layers[1]
						if first.Rotation != "weekly" || first.HandoffTime != "09:30" || first.AnchorDate != "2026-11-30" ||
							strings.Join(first.ParticipantIDs, ",") != strings.Join(members, ",") || first.Restrictions != nil {
							return fmt.Errorf("API layer 0 = %+v", first)
						}
						if second.Rotation != "custom" || second.IntervalDays != 3 || second.Restrictions == nil ||
							*second.Restrictions.Start != "18:00" || *second.Restrictions.End != "08:00" || len(second.Restrictions.Days) != 2 {
							return fmt.Errorf("API layer 1 = %+v", second)
						}
						return nil
					},
				),
			},
			{ResourceName: onCallScheduleAddr, ImportState: true, ImportStateVerify: true},
			{
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(onCallScheduleAddr, plancheck.ResourceActionUpdate)},
				},
				Check: func(s *terraform.State) error {
					got, err := acctest.Client(t).GetOnCallSchedule(context.Background(), id)
					if err != nil {
						return fmt.Errorf("the schedule was replaced by an in-place change: %w", err)
					}
					if got.Name != name+"-2" || got.Timezone != "America/New_York" || got.Enabled || len(got.Layers) != 1 ||
						got.Layers[0].Rotation != "daily" || strings.Join(got.Layers[0].ParticipantIDs, ",") != members[1]+","+members[0] {
						return fmt.Errorf("API schedule = %+v", got)
					}
					return nil
				},
			},
			{
				// Drift: the schedule is edited in the dashboard.
				PreConfig: func() {
					handoff := "10:00"
					_, err := acctest.Client(t).UpdateOnCallSchedule(context.Background(), id, client.OnCallScheduleUpdate{
						Name:    client.Value(name + "-edited"),
						Enabled: client.Value(true),
						Layers:  []client.OnCallLayerInput{{Rotation: "weekly", HandoffTime: &handoff, AnchorDate: "2026-12-01", Participants: members[:1]}},
					}, false)
					if err != nil {
						t.Fatalf("changing the schedule outside Terraform: %v", err)
					}
				},
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(onCallScheduleAddr, plancheck.ResourceActionUpdate)},
				},
				Check: func(*terraform.State) error {
					got, err := acctest.Client(t).GetOnCallSchedule(context.Background(), id)
					if err != nil {
						return err
					}
					if got.Name != name+"-2" || got.Enabled || got.Layers[0].Rotation != "daily" || len(got.Layers[0].ParticipantIDs) != 2 {
						return fmt.Errorf("drift was not repaired: %+v", got)
					}
					return nil
				},
			},
			{
				// Deleted outside Terraform: the next apply creates it again.
				PreConfig: func() {
					if _, err := acctest.Client(t).DeleteOnCallSchedule(context.Background(), id, false); err != nil {
						t.Fatalf("deleting the schedule outside Terraform: %v", err)
					}
				},
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(onCallScheduleAddr, plancheck.ResourceActionCreate)},
				},
			},
		},
	})
}

func TestAccOnCallSchedule_validation(t *testing.T) {
	skipUnlessAcc(t)
	members := memberIDs(t, 2)
	name := acctest.TimedName()
	schedule := func(timezone string, layers ...string) string {
		return onCallScheduleHCL(`name = `+quote(name), `timezone = `+quote(timezone), layersHCL(layers...))
	}
	layer := func(lines ...string) string {
		base := map[string]string{"rotation": `"weekly"`, "handoff_time": `"09:00"`, "anchor_date": `"2026-11-30"`, "participant_ids": quoteAll(members)}
		var extra []string
		for _, l := range lines {
			key, value, _ := strings.Cut(l, " = ")
			if _, known := base[key]; known {
				base[key] = value
			} else {
				extra = append(extra, l)
			}
		}
		out := []string{"rotation = " + base["rotation"], "handoff_time = " + base["handoff_time"], "anchor_date = " + base["anchor_date"], "participant_ids = " + base["participant_ids"]}
		return layerHCL(append(out, extra...)...)
	}
	six := []string{layer(), layer(), layer(), layer(), layer(), layer()}

	cases := []struct {
		label  string
		config string
		want   string
	}{
		{"time zone in the wrong case", schedule("america/new_york", layer()), `(?s)wrong letter case.*America/New_York`},
		{"misspelled time zone", schedule("Europe/Vilnus", layer()), `(?s)Unknown time zone.*Did you mean\s+"Europe/Vilnius"`},
		{"offset as time zone", schedule("+02:00", layer()), `Unknown time zone`},
		{"custom rotation without an interval", schedule("UTC", layer(`rotation = "custom"`)), `Missing interval of a custom rotation`},
		{"interval with a weekly rotation", schedule("UTC", layer(`interval_days = 7`)), `interval_days is for custom rotations`},
		{"interval out of range", schedule("UTC", layer(`rotation = "custom"`, `interval_days = 91`)), `Invalid Attribute Value`},
		{"unknown rotation", schedule("UTC", layer(`rotation = "monthly"`)), `Invalid Attribute Value Match`},
		{"handoff time without a leading zero", schedule("UTC", layer(`handoff_time = "9:00"`)), `Invalid time of day`},
		{"a date that does not exist", schedule("UTC", layer(`anchor_date = "2026-02-30"`)), `Invalid date`},
		{"a participant twice", schedule("UTC", layer(`participant_ids = `+quoteAll([]string{members[0], members[0]}))), `(?i)duplicate`},
		{"no participants", schedule("UTC", layer(`participant_ids = []`)), `Invalid Attribute Value`},
		{"member ID in upper case", schedule("UTC", layer(`participant_ids = `+quoteAll([]string{strings.ToUpper(members[0])}))), `Member ID in upper case`},
		{"member ID that is no UUID", schedule("UTC", layer(`participant_ids = ["alex@example.com"]`)), `Invalid member ID`},
		{"empty restrictions", schedule("UTC", layer("restrictions {\n}")), `Empty restrictions`},
		{"restriction start without end", schedule("UTC", layer("restrictions {\n start = \"18:00\"\n}")), `Invalid Attribute Combination`},
		{"weekday out of range", schedule("UTC", layer("restrictions {\n days = [0, 8]\n}")), `Invalid Attribute Value`},
		{"misspelled block in a layer", schedule("UTC", layer("restriction {\n days = [6, 7]\n}")), `Unsupported block type`},
		{"six layers", schedule("UTC", six...), `Invalid Attribute Value`},
		{"no layers", onCallScheduleHCL(`name = `+quote(name), `timezone = "UTC"`), `Invalid Block`},
		{"misspelled argument in a layer", schedule("UTC", layer(`handoffTime = "09:00"`)), `Unsupported argument`},
	}
	var steps []resource.TestStep
	for _, tc := range cases {
		steps = append(steps, resource.TestStep{Config: tc.config, PlanOnly: true, ExpectError: regexp.MustCompile(tc.want)})
	}
	steps = append(steps,
		// What only the API can judge comes back with its message: a
		// participant who is not a member of the organization.
		resource.TestStep{
			Config:      schedule("UTC", layer(`participant_ids = ["00000000-0000-4000-8000-000000000001"]`)),
			ExpectError: regexp.MustCompile(`(?s)Could not create the on-call schedule.*400.*member`),
		},
		resource.TestStep{
			ResourceName:  onCallScheduleAddr,
			Config:        schedule("UTC", layer()),
			ImportState:   true,
			ImportStateId: "forty",
			ExpectError:   regexp.MustCompile(`whole\s+number`),
		},
	)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckOnCallDestroyed(t),
		Steps:                    steps,
	})
}

// A schedule that an escalation policy outside the configuration pages:
// switching it off and deleting it are refused, and happen only when the
// configuration says so.
func TestAccOnCallSchedule_force(t *testing.T) {
	skipUnlessAcc(t)
	members := memberIDs(t, 1)
	name := acctest.TimedName()
	c := acctest.Client(t)
	ctx := context.Background()
	var policyID int64
	t.Cleanup(func() {
		if policyID != 0 {
			if err := c.DeleteEscalationPolicy(ctx, policyID, true); err != nil {
				t.Errorf("deleting the policy of the test (%d): %v", policyID, err)
			}
		}
	})
	config := func(extra ...string) string {
		return onCallScheduleHCL(append([]string{`name = ` + quote(name), `timezone = "UTC"`, layersHCL(weeklyLayer(members))}, extra...)...)
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckOnCallDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config: config(),
				Check: func(s *terraform.State) error {
					id, err := integerID(s, onCallScheduleAddr)
					if err != nil {
						return err
					}
					// A policy that Terraform does not know pages the schedule.
					policy, err := c.CreateEscalationPolicy(ctx, client.EscalationPolicyCreate{
						Name:  acctest.TimedName(),
						Steps: []client.EscalationStepInput{{Targets: []client.EscalationTargetInput{{Type: client.EscalationTargetSchedule, ScheduleID: &id}}}},
					}, client.NewIdempotencyKey())
					if err != nil {
						return err
					}
					policyID = policy.ID
					return nil
				},
			},
			{
				Config:      config(`enabled = false`),
				ExpectError: regexp.MustCompile(`(?s)The on-call schedule is still paged.*force_disable`),
			},
			{
				Config: config(`enabled = false`, `force_disable = true`),
				Check:  resource.TestCheckResourceAttr(onCallScheduleAddr, "enabled", "false"),
			},
			{
				// Destroy without force_destroy: refused, with the way out.
				Config:      "# nothing\n",
				ExpectError: regexp.MustCompile(`(?s)The on-call schedule is still paged.*force_destroy`),
			},
			{
				// force_destroy lives in the state: it is applied first.
				Config: config(`enabled = false`, `force_disable = true`, `force_destroy = true`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(onCallScheduleAddr, plancheck.ResourceActionUpdate)},
				},
			},
		},
	})
}

// ── watchfor_on_call_override ───────────────────────────────────────────────

func overrideHCL(scheduleID int64, memberID, from, until string) string {
	return fmt.Sprintf("resource \"watchfor_on_call_override\" \"test\" {\n  schedule_id = %d\n  member_id   = %q\n  from        = %q\n  until       = %q\n}\n",
		scheduleID, memberID, from, until)
}

func TestAccOnCallOverride_lifecycle(t *testing.T) {
	skipUnlessAcc(t)
	members := memberIDs(t, 2)
	// The first member is always on call; the override puts the second there.
	schedule := fixtureSchedule(t, members[:1])
	c := acctest.Client(t)
	ctx := context.Background()

	vilnius := time.FixedZone("", 2*60*60)
	start := time.Now().Add(24 * time.Hour).Truncate(time.Hour)
	from, until := start.In(vilnius).Format(time.RFC3339), start.Add(8*time.Hour).In(vilnius).Format(time.RFC3339)
	fromUTC, untilUTC := start.UTC().Format(time.RFC3339), start.Add(8*time.Hour).UTC().Format(time.RFC3339)
	longer := start.Add(10 * time.Hour).UTC().Format(time.RFC3339)
	var id int64

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      overrideHCL(schedule.ID, members[1], untilUTC, fromUTC),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`The override ends before it starts`),
			},
			{
				Config:      overrideHCL(schedule.ID, members[1], fromUTC, start.Add(91*24*time.Hour).UTC().Format(time.RFC3339)),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`longer than 90 days`),
			},
			{
				Config:      overrideHCL(schedule.ID, members[1], "2020-01-01T00:00:00Z", "2020-01-02T00:00:00Z"),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`The override has already ended`),
			},
			{
				// Written with an offset; the API answers in UTC with milliseconds.
				Config: overrideHCL(schedule.ID, members[1], from, until),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(overrideAddr, "from", from),
					resource.TestCheckResourceAttr(overrideAddr, "until", until),
					func(s *terraform.State) error {
						var err error
						if id, err = integerID(s, overrideAddr); err != nil {
							return err
						}
						got, err := c.FindOnCallOverride(ctx, schedule.ID, id)
						if err != nil {
							return err
						}
						if got == nil {
							return fmt.Errorf("the API does not list override %d", id)
						}
						stored, _ := time.Parse(time.RFC3339, got.From)
						if got.User.ID != members[1] || !stored.Equal(start) {
							return fmt.Errorf("API override = %+v", got)
						}
						return nil
					},
				),
			},
			{
				// The same moments, written in UTC: not a change.
				Config: overrideHCL(schedule.ID, members[1], fromUTC, untilUTC),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				ResourceName:      overrideAddr,
				ImportState:       true,
				ImportStateIdFunc: func(*terraform.State) (string, error) { return fmt.Sprintf("%d/%d", schedule.ID, id), nil },
				ImportStateVerify: true,
				// The import has the API's spelling of the two moments.
				ImportStateVerifyIgnore: []string{"from", "until"},
			},
			{
				// An override cannot be changed: a new end replaces it.
				Config: overrideHCL(schedule.ID, members[1], fromUTC, longer),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(overrideAddr, plancheck.ResourceActionReplace)},
				},
			},
			{
				// A second override for the same time.
				Config: overrideHCL(schedule.ID, members[1], fromUTC, longer) +
					strings.Replace(overrideHCL(schedule.ID, members[1], fromUTC, untilUTC), `"test"`, `"twin"`, 1),
				ExpectError: regexp.MustCompile(`(?s)The period already has an override.*terraform\s+import`),
			},
			{
				// Deleted before its end, outside Terraform: created again.
				PreConfig: func() {
					schedule, err := c.GetOnCallSchedule(ctx, schedule.ID)
					if err != nil || len(schedule.Overrides) != 1 {
						t.Fatalf("reading the override of the schedule: %v, %+v", err, schedule)
					}
					if err := c.DeleteOnCallOverride(ctx, schedule.ID, schedule.Overrides[0].ID); err != nil {
						t.Fatalf("deleting the override outside Terraform: %v", err)
					}
				},
				Config: overrideHCL(schedule.ID, members[1], fromUTC, longer),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(overrideAddr, plancheck.ResourceActionCreate)},
				},
			},
			{
				ResourceName:  overrideAddr,
				Config:        overrideHCL(schedule.ID, members[1], fromUTC, longer),
				ImportState:   true,
				ImportStateId: "44",
				ExpectError:   regexp.MustCompile(`<schedule_id>/<override_id>`),
			},
		},
	})
}

// An override that has ended is gone from the API. It must stay in the
// state without a difference, and its destruction must succeed.
//
// The test waits for a real override to end, which takes a little over a
// minute.
func TestAccOnCallOverride_ended(t *testing.T) {
	skipUnlessAcc(t)
	members := memberIDs(t, 2)
	schedule := fixtureSchedule(t, members[:1])

	from := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	end := time.Now().Add(70 * time.Second)
	config := overrideHCL(schedule.ID, members[1], from, end.UTC().Format(time.RFC3339))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: config},
			{
				PreConfig: func() {
					time.Sleep(time.Until(end) + 5*time.Second)
					got, err := acctest.Client(t).GetOnCallSchedule(context.Background(), schedule.ID)
					if err != nil {
						t.Fatal(err)
					}
					if len(got.Overrides) != 0 {
						t.Fatalf("the override has ended and the API still lists it: %+v", got.Overrides)
					}
				},
				// Refresh and plan: nothing to do, and nothing is created again.
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttr(overrideAddr, "member_id", members[1]),
			},
			// The destroy at the end of the test deletes an override the
			// API no longer has, and must succeed.
		},
	})
}

// ── watchfor_escalation_policy ──────────────────────────────────────────────

func policyHCL(lines ...string) string {
	return "resource \"watchfor_escalation_policy\" \"test\" {\n  " + strings.Join(lines, "\n  ") + "\n}\n"
}

func stepsHCL(steps ...string) string {
	return strings.Join(steps, "\n  ")
}

// stepHCL is one `step` block; a target is the body of a `target` block.
func stepHCL(wait int, targets ...string) string {
	out := fmt.Sprintf("step {\n    wait_minutes = %d\n", wait)
	for _, target := range targets {
		out += "    target {\n      " + strings.Join(strings.Split(target, ", "), "\n      ") + "\n    }\n"
	}
	return out + "  }"
}

func TestAccEscalationPolicy_lifecycle(t *testing.T) {
	skipUnlessAcc(t)
	members := memberIDs(t, 2)
	schedule := fixtureSchedule(t, members[:1])
	name := acctest.TimedName()
	c := acctest.Client(t)
	ctx := context.Background()
	var id int64

	channel := "resource \"watchfor_notification_channel\" \"pager\" {\n  name              = " + quote(name) + "\n  type              = \"ntfy\"\n" +
		"  enabled           = false\n  contact_group_ids = []\n  ntfy {\n    topic = " + quote(name) + "\n  }\n}\n"
	scheduleTarget := fmt.Sprintf("schedule_id = %d", schedule.ID)
	memberTarget := "member_id = " + quote(members[1])
	const channelTarget = "channel_id = watchfor_notification_channel.pager.id"

	created := channel + policyHCL(`name = `+quote(name), `repeat_count = 2`,
		stepsHCL(stepHCL(0, scheduleTarget), stepHCL(10, memberTarget, channelTarget)))
	updated := channel + policyHCL(`name = `+quote(name+"-2"),
		// The order of the steps is the order they run in.
		stepsHCL(stepHCL(5, memberTarget), stepHCL(15, scheduleTarget), stepHCL(30, channelTarget)))
	withoutSchedule := channel + policyHCL(`name = `+quote(name+"-2"),
		stepsHCL(stepHCL(5, memberTarget), stepHCL(30, channelTarget)))

	read := func() (*client.EscalationPolicy, error) { return c.GetEscalationPolicy(ctx, id) }
	kinds := func(p *client.EscalationPolicy) string {
		var out []string
		for _, s := range p.Steps {
			step := strconv.FormatInt(s.WaitMinutes, 10) + ":"
			for _, t := range s.Targets {
				step += t.Type + " "
			}
			out = append(out, strings.TrimSpace(step))
		}
		return strings.Join(out, " | ")
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckOnCallDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config:      policyHCL(`name = `+quote(name), stepsHCL(stepHCL(0, fmt.Sprintf("schedule_id = %d, member_id = %q", schedule.ID, members[0])))),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`A target pages exactly one thing`),
			},
			{
				Config:      policyHCL(`name = `+quote(name), stepsHCL(stepHCL(0, ""))),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`A target pages exactly one thing`),
			},
			{
				Config:      policyHCL(`name = `+quote(name), stepsHCL(stepHCL(1441, memberTarget))),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Invalid Attribute Value`),
			},
			{
				// A target the API does not know.
				Config:      policyHCL(`name = `+quote(name), stepsHCL(stepHCL(0, "schedule_id = 2147483000"))),
				ExpectError: regexp.MustCompile(`(?s)Could not create the escalation policy.*400`),
			},
			{
				Config: created,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(policyAddr, "repeat_count", "2"),
					resource.TestCheckResourceAttr(policyAddr, "step.#", "2"),
					resource.TestCheckResourceAttr(policyAddr, "step.1.target.#", "2"),
					resource.TestCheckResourceAttr(policyAddr, "step.0.target.0.schedule_id", strconv.FormatInt(schedule.ID, 10)),
					resource.TestCheckNoResourceAttr(policyAddr, "step.0.target.0.member_id"),
					func(s *terraform.State) error {
						var err error
						if id, err = integerID(s, policyAddr); err != nil {
							return err
						}
						got, err := read()
						if err != nil {
							return err
						}
						if got.Name != name || got.RepeatCount != 2 || kinds(got) != "0:oncall | 10:user channel" {
							return fmt.Errorf("API policy = %+v (%s)", got, kinds(got))
						}
						return nil
					},
				),
			},
			{ResourceName: policyAddr, ImportState: true, ImportStateVerify: true},
			{
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(policyAddr, plancheck.ResourceActionUpdate)},
				},
				Check: func(*terraform.State) error {
					got, err := read()
					if err != nil {
						return fmt.Errorf("the policy was replaced by an in-place change: %w", err)
					}
					// repeat_count was left out: it keeps its value.
					if got.Name != name+"-2" || got.RepeatCount != 2 || kinds(got) != "5:user | 15:oncall | 30:channel" {
						return fmt.Errorf("API policy = %+v (%s)", got, kinds(got))
					}
					return nil
				},
			},
			{
				// Drift: the steps are edited in the dashboard.
				PreConfig: func() {
					_, err := c.UpdateEscalationPolicy(ctx, id, client.EscalationPolicyUpdate{
						Name:  client.Value(name + "-edited"),
						Steps: []client.EscalationStepInput{{WaitMinutes: 1, Targets: []client.EscalationTargetInput{{Type: client.EscalationTargetMember, UserID: &members[0]}}}},
					})
					if err != nil {
						t.Fatalf("changing the policy outside Terraform: %v", err)
					}
				},
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(policyAddr, plancheck.ResourceActionUpdate)},
				},
				Check: func(*terraform.State) error {
					got, err := read()
					if err != nil {
						return err
					}
					if got.Name != name+"-2" || kinds(got) != "5:user | 15:oncall | 30:channel" {
						return fmt.Errorf("drift was not repaired: %+v (%s)", got, kinds(got))
					}
					return nil
				},
			},
			{
				// The schedule a step pages is deleted outside Terraform.
				// The step stays and pages nobody; that must show as a
				// difference, not as a policy that looks intact.
				PreConfig: func() {
					if _, err := c.DeleteOnCallSchedule(ctx, schedule.ID, true); err != nil {
						t.Fatalf("deleting the schedule outside Terraform: %v", err)
					}
				},
				RefreshState:       true,
				ExpectNonEmptyPlan: true,
				Check:              resource.TestCheckResourceAttr(policyAddr, "step.1.target.#", "0"),
			},
			{
				// Applying the configuration that still names the schedule:
				// the API saves the step as it is, and the provider says
				// that it pages nobody.
				Config:      updated,
				ExpectError: regexp.MustCompile(`(?s)pages something that no longer exists.*step 2: on-call schedule`),
			},
			{
				Config: withoutSchedule,
				Check: func(*terraform.State) error {
					got, err := read()
					if err != nil {
						return err
					}
					if kinds(got) != "5:user | 30:channel" {
						return fmt.Errorf("API policy = %s", kinds(got))
					}
					return nil
				},
			},
			{
				// Deleted outside Terraform: the next apply creates it again.
				PreConfig: func() {
					if err := c.DeleteEscalationPolicy(ctx, id, false); err != nil {
						t.Fatalf("deleting the policy outside Terraform: %v", err)
					}
				},
				Config: withoutSchedule,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(policyAddr, plancheck.ResourceActionCreate)},
				},
			},
		},
	})
}

// A contact group starts a policy through escalation_policy_id. Destroying
// both works without force (the group is detached first); a group outside
// the configuration makes the destroy of the policy fail until
// force_destroy says otherwise.
func TestAccContactGroup_escalationPolicy(t *testing.T) {
	skipUnlessAcc(t)
	members := memberIDs(t, 1)
	name := acctest.TimedName()
	c := acctest.Client(t)
	ctx := context.Background()
	const groupAddr = "watchfor_contact_group.test"

	policy := func(extra ...string) string {
		return policyHCL(append([]string{`name = ` + quote(name), stepsHCL(stepHCL(0, "member_id = "+quote(members[0])))}, extra...)...)
	}
	group := func(lines ...string) string {
		return "resource \"watchfor_contact_group\" \"test\" {\n  name = " + quote(name) + "\n  " + strings.Join(lines, "\n  ") + "\n}\n"
	}
	stored := func(want bool) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			g, err := c.GetContactGroup(ctx, s.RootModule().Resources[groupAddr].Primary.ID)
			if err != nil {
				return err
			}
			policyID, err := integerID(s, policyAddr)
			if err != nil {
				return err
			}
			switch {
			case want && (g.EscalationPolicyID == nil || *g.EscalationPolicyID != policyID):
				return fmt.Errorf("API group has policy %v, want %d", g.EscalationPolicyID, policyID)
			case !want && g.EscalationPolicyID != nil:
				return fmt.Errorf("API group has policy %d, want none", *g.EscalationPolicyID)
			}
			return nil
		}
	}
	var outsideGroup string
	t.Cleanup(func() {
		if outsideGroup != "" {
			if err := c.DeleteContactGroup(ctx, outsideGroup, true); err != nil {
				t.Errorf("deleting the group of the test (%s): %v", outsideGroup, err)
			}
		}
	})

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckOnCallDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config: policy() + group(`escalation_policy_id = watchfor_escalation_policy.test.id`),
				Check:  stored(true),
			},
			{ResourceName: groupAddr, ImportState: true, ImportStateVerify: true},
			{
				// Removing the attribute detaches the group.
				Config: policy() + group(),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(groupAddr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(stored(false), resource.TestCheckNoResourceAttr(groupAddr, "escalation_policy_id")),
			},
			{
				Config: policy() + group(`escalation_policy_id = watchfor_escalation_policy.test.id`),
				Check: resource.ComposeAggregateTestCheckFunc(stored(true), func(s *terraform.State) error {
					// A second group, outside Terraform, uses the policy too.
					policyID, err := integerID(s, policyAddr)
					if err != nil {
						return err
					}
					g, err := c.CreateContactGroup(ctx, client.ContactGroupCreate{Name: acctest.RandomName(), EscalationPolicyID: &policyID}, client.NewIdempotencyKey())
					if err != nil {
						return err
					}
					outsideGroup = g.ID
					return nil
				}),
			},
			{
				// Destroying both: the group of the configuration is
				// detached first, the other one still uses the policy.
				Config:      "# nothing\n",
				ExpectError: regexp.MustCompile(`(?s)The escalation policy is still in use.*force_destroy`),
			},
			{
				Config: policy(`force_destroy = true`),
			},
		},
	})
}

// ── Data sources ────────────────────────────────────────────────────────────

func TestAccOnCallDataSources(t *testing.T) {
	skipUnlessAcc(t)
	all := acctest.Members(t, 2)
	members := memberIDs(t, 2)
	name := acctest.TimedName()

	config := onCallScheduleHCL(`name = `+quote(name), `timezone = "UTC"`, layersHCL(weeklyLayer(members[:1]))) +
		policyHCL(`name = `+quote(name), stepsHCL(stepHCL(0, "schedule_id = watchfor_on_call_schedule.test.id", "member_id = "+quote(members[1])))) + `
data "watchfor_member" "first" {
  email = ` + quote(strings.ToUpper(all[0].Email)) + `
}

data "watchfor_members" "all" {}

data "watchfor_members" "owners" {
  role = "owner"
}

data "watchfor_on_call_schedule" "by_id" {
  id = watchfor_on_call_schedule.test.id
}

data "watchfor_on_call_schedule" "by_name" {
  name       = ` + quote(name) + `
  depends_on = [watchfor_on_call_schedule.test]
}

data "watchfor_on_call_schedules" "all" {
  depends_on = [watchfor_on_call_schedule.test]
}

data "watchfor_escalation_policy" "by_id" {
  id = watchfor_escalation_policy.test.id
}

data "watchfor_escalation_policy" "by_name" {
  name       = ` + quote(name) + `
  depends_on = [watchfor_escalation_policy.test]
}

data "watchfor_escalation_policies" "all" {
  depends_on = [watchfor_escalation_policy.test]
}
`
	contains := func(address, prefix, want string) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			for key, value := range s.RootModule().Resources[address].Primary.Attributes {
				if strings.HasPrefix(key, prefix) && value == want {
					return nil
				}
			}
			return fmt.Errorf("%s has no %s* with the value %s", address, prefix, want)
		}
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckOnCallDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config:      "data \"watchfor_member\" \"nobody\" {\n  email = \"nobody-" + strings.ToLower(name) + "@example.com\"\n}\n",
				ExpectError: regexp.MustCompile(`(?s)Member not found.*not\s+a\s+member`),
			},
			{
				Config:      "data \"watchfor_on_call_schedule\" \"x\" {}\n",
				ExpectError: regexp.MustCompile(`Missing Attribute Configuration|Invalid Attribute Combination`),
			},
			{
				Config:      "data \"watchfor_escalation_policy\" \"x\" {\n  name = " + quote(name+"-none") + "\n}\n",
				ExpectError: regexp.MustCompile(`Escalation policy not found`),
			},
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					// An address in another letter case finds the member.
					resource.TestCheckResourceAttr("data.watchfor_member.first", "id", all[0].ID),
					resource.TestCheckResourceAttr("data.watchfor_member.first", "role", all[0].Role),
					resource.TestCheckResourceAttrSet("data.watchfor_member.first", "joined_at"),
					contains("data.watchfor_members.all", "ids.", members[1]),
					resource.TestCheckResourceAttr("data.watchfor_members.owners", "ids.#", "1"),

					resource.TestCheckResourceAttrPair("data.watchfor_on_call_schedule.by_id", "id", onCallScheduleAddr, "id"),
					resource.TestCheckResourceAttrPair("data.watchfor_on_call_schedule.by_name", "id", onCallScheduleAddr, "id"),
					resource.TestCheckResourceAttr("data.watchfor_on_call_schedule.by_id", "timezone", "UTC"),
					resource.TestCheckResourceAttr("data.watchfor_on_call_schedule.by_id", "layers.0.participant_ids.0", members[0]),
					// Who is on call now: the only participant.
					resource.TestCheckResourceAttr("data.watchfor_on_call_schedule.by_id", "on_call.member_id", members[0]),
					resource.TestCheckResourceAttrSet("data.watchfor_on_call_schedule.by_id", "on_call.until"),
					resource.TestCheckResourceAttr("data.watchfor_on_call_schedule.by_id", "overrides.#", "0"),
					func(s *terraform.State) error {
						id := s.RootModule().Resources[onCallScheduleAddr].Primary.Attributes["id"]
						return contains("data.watchfor_on_call_schedules.all", "ids.", id)(s)
					},

					resource.TestCheckResourceAttrPair("data.watchfor_escalation_policy.by_id", "id", policyAddr, "id"),
					resource.TestCheckResourceAttrPair("data.watchfor_escalation_policy.by_name", "id", policyAddr, "id"),
					resource.TestCheckResourceAttr("data.watchfor_escalation_policy.by_id", "steps.0.targets.#", "2"),
					resource.TestCheckResourceAttr("data.watchfor_escalation_policy.by_id", "steps.0.targets.0.exists", "true"),
					resource.TestCheckResourceAttr("data.watchfor_escalation_policy.by_id", "steps.0.targets.0.name", name),
					resource.TestCheckResourceAttr("data.watchfor_escalation_policy.by_id", "contact_group_ids.#", "0"),
					func(s *terraform.State) error {
						id := s.RootModule().Resources[policyAddr].Primary.Attributes["id"]
						return contains("data.watchfor_escalation_policies.all", "ids.", id)(s)
					},
				),
			},
		},
	})
}
