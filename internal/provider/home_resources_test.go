package provider_test

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// Acceptance tests of watchfor_home_settings, watchfor_home_alerting and
// the homes data sources. A test registers its home as Home Assistant does
// (acctest.RegisterHome). The tests are not parallel: a plan has room for a
// few homes only.

func init() {
	resource.AddTestSweepers("watchfor_home", &resource.Sweeper{Name: "watchfor_home", F: sweepHomes})
}

func sweepHomes(_ string) error {
	c, err := acctest.SweepClient()
	if err != nil {
		return err
	}
	ctx := context.Background()
	homes, err := c.ListHomes(ctx)
	if err != nil {
		return fmt.Errorf("listing homes: %w", err)
	}
	var failed []string
	for _, h := range homes {
		if !strings.HasPrefix(h.Name, acctest.NamePrefix) || !acctest.Sweepable(h.CreatedAt) {
			continue
		}
		if err := acctest.DeleteHome(ctx, h.ID); err != nil {
			failed = append(failed, fmt.Sprintf("%s (%s): %v", h.Name, h.ID, err))
		}
	}
	return sweepFailures("homes", failed)
}

const (
	homeSettingsAddr = "watchfor_home_settings.test"
	homeAlertingAddr = "watchfor_home_alerting.test"
)

func homeSettingsHCL(home *client.Home, lines ...string) string {
	return resourceHCL("watchfor_home_settings", "test", append([]string{"home_id = " + quote(home.ID)}, lines...)...)
}

func homeAlertingHCL(home *client.Home, lines ...string) string {
	return resourceHCL("watchfor_home_alerting", "test", append([]string{"home_id = " + quote(home.ID)}, lines...)...)
}

// checkHome runs check against the home as the API has it.
func checkHome(t *testing.T, id string, check func(h *client.Home) error) resource.TestCheckFunc {
	return func(*terraform.State) error {
		h, err := acctest.Client(t).GetHome(context.Background(), id)
		if err != nil {
			return err
		}
		return check(h)
	}
}

// homeAlertingOf renders a home's alerting for comparison: the row of
// every key in rows, and every override, as "key: field=value …".
func homeAlertingOf(t *testing.T, id string, rows ...string) (string, error) {
	a, err := acctest.Client(t).GetHomeAlerting(context.Background(), id)
	if err != nil {
		return "", err
	}
	var out []string
	for _, r := range a.Rows {
		if slices.Contains(rows, r.RowKey) {
			out = append(out, "row "+r.RowKey+": "+settingString(r.HomeAlertSetting))
		}
	}
	for _, c := range a.Checks {
		if c.Override != nil {
			out = append(out, "check "+c.Key+": "+settingString(*c.Override))
		}
	}
	slices.Sort(out)
	return strings.Join(out, "\n"), nil
}

func settingString(s client.HomeAlertSetting) string {
	var out []string
	if s.Enabled != nil {
		out = append(out, fmt.Sprintf("enabled=%v", *s.Enabled))
	}
	if s.Urgency != nil {
		out = append(out, "urgency="+*s.Urgency)
	}
	if s.ContactGroupIDs != nil {
		out = append(out, fmt.Sprintf("groups=%d", len(s.ContactGroupIDs)))
	}
	if s.QuietHours != nil {
		out = append(out, fmt.Sprintf("quiet_hours=%v", *s.QuietHours))
	}
	if s.GoneSeverity != nil {
		out = append(out, "gone_severity="+*s.GoneSeverity)
	}
	return strings.Join(out, " ")
}

func checkHomeAlerting(t *testing.T, id string, rows []string, want ...string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		got, err := homeAlertingOf(t, id, rows...)
		if err != nil {
			return err
		}
		if expected := strings.Join(want, "\n"); got != expected {
			return fmt.Errorf("the alerting of the home is\n%s\nwant\n%s", got, expected)
		}
		return nil
	}
}

var (
	expectNoPlan     = resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}
	homeImportConfig = func(step resource.TestStep) resource.TestStep {
		step.ImportState = true
		step.ImportStateKind = resource.ImportBlockWithID
		return step
	}
)

func expectUpdateOf(address string) resource.ConfigPlanChecks {
	return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate)}}
}

func TestAccHomeSettings_lifecycle(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	home := acctest.RegisterHome(t, name)
	ctx := context.Background()
	change := func(in client.HomeUpdate) func() {
		return func() {
			if _, err := acctest.Client(t).UpdateHome(ctx, home.ID, in); err != nil {
				t.Fatal(err)
			}
		}
	}
	first := homeSettingsHCL(home, `name = `+quote(name+" cabin"), `silence_seconds = 600`, `quiet_start = "22:00"`, `quiet_end = "07:00"`)
	paused := homeSettingsHCL(home, `quiet_start = ""`, `quiet_end = ""`, `gone_severity = "digest"`, `digest_time = "09:30"`, `paused = true`)
	resumed := homeSettingsHCL(home, `paused = false`)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: first,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(homeSettingsAddr, "id", home.ID),
					// Left to the home, and read from it.
					resource.TestCheckResourceAttr(homeSettingsAddr, "digest_time", home.DigestTime),
					resource.TestCheckResourceAttr(homeSettingsAddr, "gone_severity", home.GoneSeverity),
					resource.TestCheckResourceAttr(homeSettingsAddr, "paused", "false"),
					checkHome(t, home.ID, func(h *client.Home) error {
						if h.Name != name+" cabin" || h.SilenceSeconds != 600 || h.QuietStart == nil || *h.QuietStart != "22:00" || h.QuietEnd == nil || *h.QuietEnd != "07:00" {
							return fmt.Errorf("home = %+v", h)
						}
						return nil
					}),
				),
			},
			{
				ResourceName: homeSettingsAddr, ImportState: true, ImportStateId: home.ID, ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "home_id",
			},
			// Imported into a configuration that sets a part of the
			// settings, nothing is left to do.
			homeImportConfig(resource.TestStep{Config: first, ResourceName: homeSettingsAddr, ImportStateId: home.ID}),
			{
				// What the configuration does not set is not a difference.
				PreConfig:        change(client.HomeUpdate{DigestTime: client.Value("10:15")}),
				Config:           first,
				ConfigPlanChecks: expectNoPlan,
			},
			{
				// What it sets is drift, and is put back.
				PreConfig:        change(client.HomeUpdate{SilenceSeconds: client.Value(int64(900))}),
				Config:           first,
				ConfigPlanChecks: expectUpdateOf(homeSettingsAddr),
				Check: checkHome(t, home.ID, func(h *client.Home) error {
					if h.SilenceSeconds != 600 || h.DigestTime != "10:15" {
						return fmt.Errorf("silence_seconds = %d, digest_time = %s; want 600 and 10:15", h.SilenceSeconds, h.DigestTime)
					}
					return nil
				}),
			},
			{
				Config:           paused,
				ConfigPlanChecks: expectUpdateOf(homeSettingsAddr),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(homeSettingsAddr, "name", name+" cabin"),
					resource.TestCheckResourceAttr(homeSettingsAddr, "quiet_start", ""),
					checkHome(t, home.ID, func(h *client.Home) error {
						if h.QuietStart != nil || h.QuietEnd != nil || h.GoneSeverity != "digest" || h.DigestTime != "09:30" || !h.Paused() || h.SilenceSeconds != 600 {
							return fmt.Errorf("home = %+v", h)
						}
						return nil
					}),
				),
			},
			{ResourceName: homeSettingsAddr, ImportState: true, ImportStateId: home.ID, ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "home_id"},
			{
				// Arguments that are removed are handed back as they are.
				Config: homeSettingsHCL(home), ConfigPlanChecks: expectNoPlan,
				Check: resource.TestCheckResourceAttr(homeSettingsAddr, "paused", "true"),
			},
			{
				Config:           resumed,
				ConfigPlanChecks: expectUpdateOf(homeSettingsAddr),
				Check: checkHome(t, home.ID, func(h *client.Home) error {
					if h.Paused() || h.GoneSeverity != "digest" {
						return fmt.Errorf("state = %s, gone_severity = %s; want a home that is not paused, and digest", h.State, h.GoneSeverity)
					}
					return nil
				}),
			},
			{
				// Destroying the resource leaves the home as it is.
				Config: `data "watchfor_home" "test" { id = ` + quote(home.ID) + " }\n",
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.watchfor_home.test", "name", name+" cabin"),
					resource.TestCheckResourceAttr("data.watchfor_home.test", "digest_time", "09:30"),
				),
			},
			{Config: resumed},
			{
				// The home is deleted: the resource leaves the state, and
				// cannot be created again.
				PreConfig: func() {
					if err := acctest.DeleteHome(ctx, home.ID); err != nil {
						t.Fatal(err)
					}
				},
				RefreshState:       true,
				ExpectNonEmptyPlan: true,
			},
			{Config: resumed, ExpectError: regexp.MustCompile(`(?s)Home not found.*Terraform cannot\s+create a home`)},
		},
	})
}

func TestAccHomeSettings_validation(t *testing.T) {
	skipUnlessAcc(t)
	home := &client.Home{ID: "0b0f6a41-0000-4000-8000-000000000000"}
	var steps []resource.TestStep
	for config, want := range map[string]string{
		homeSettingsHCL(home, `quiet_start = "22:00"`):                      `quiet_end`,
		homeSettingsHCL(home, `quiet_start = "22:00"`, `quiet_end = ""`):    `Half a quiet window`,
		homeSettingsHCL(home, `quiet_start = "7:00"`, `quiet_end = "8:00"`): `Invalid time of day`,
		homeSettingsHCL(home, `silence_seconds = 60`):                       `between 120 and 86400`,
		homeSettingsHCL(home, `gone_severity = "info"`):                     `Invalid Attribute Value Match`,
		homeSettingsHCL(home, `name = ""`):                                  `Invalid Attribute Value Length`,
		homeSettingsHCL(home, `silence = 600`):                              `Unsupported argument`,
		homeSettingsHCL(&client.Home{ID: "cabin"}):                          `Invalid ID`,
	} {
		steps = append(steps, resource.TestStep{Config: config, PlanOnly: true, ExpectError: regexp.MustCompile(want)})
	}
	resource.ParallelTest(t, resource.TestCase{ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories, Steps: steps})
}

func TestAccHomeAlerting_lifecycle(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	home := acctest.RegisterHome(t, name)
	ctx := context.Background()
	c := acctest.Client(t)
	change := func(in client.HomeAlertingUpdate) func() {
		return func() {
			if _, err := c.UpdateHomeAlerting(ctx, home.ID, in); err != nil {
				t.Fatal(err)
			}
		}
	}
	digest, critical, off := "digest", "critical", false
	groups := resourceHCL("watchfor_contact_group", "family", `name = `+quote(name+" family"), `force_destroy = true`) +
		resourceHCL("watchfor_contact_group", "neighbor", `name = `+quote(name+" neighbor"), `force_destroy = true`)
	rows := []string{"safety", "batteries_low"}

	const (
		safety = `safety {
    urgency           = "critical"
    contact_group_ids = [watchfor_contact_group.family.id, watchfor_contact_group.neighbor.id]
  }`
		batteries = `batteries_low {
    enabled = false
  }`
	)
	first := groups + homeAlertingHCL(home, safety, batteries,
		`check_override {
    key         = "zigbee"
    urgency     = "critical"
    quiet_hours = false
  }`,
		`check_override {
    key               = "watch_1"
    contact_group_ids = [watchfor_contact_group.neighbor.id]
  }`)
	// zigbee loses a field, watch_1 its block.
	second := groups + homeAlertingHCL(home, safety, batteries,
		`check_override {
    key     = "zigbee"
    urgency = "critical"
  }`)
	last := groups + homeAlertingHCL(home, safety, `checks_without_override = ["leak", "zigbee"]`)

	const safetyRow = "row safety: enabled=true urgency=critical groups=2 quiet_hours="
	quiet := func() string {
		a, err := c.GetHomeAlerting(ctx, home.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range a.Rows {
			if r.RowKey == "safety" && r.QuietHours != nil {
				return fmt.Sprint(*r.QuietHours)
			}
		}
		t.Fatal("the home has no safety row")
		return ""
	}()
	batteriesRow := func() string {
		text, err := homeAlertingOf(t, home.ID, "batteries_low")
		if err != nil {
			t.Fatal(err)
		}
		return strings.Replace(text, "enabled=true", "enabled=false", 1)
	}()

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: first,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(homeAlertingAddr, "id", home.ID),
					resource.TestCheckResourceAttr(homeAlertingAddr, "safety.enabled", "true"),
					resource.TestCheckResourceAttr(homeAlertingAddr, "safety.contact_group_ids.#", "2"),
					resource.TestCheckNoResourceAttr(homeAlertingAddr, "system.enabled"),
					resource.TestCheckResourceAttr(homeAlertingAddr, "check_override.#", "2"),
					checkHomeAlerting(t, home.ID, rows, "check watch_1: groups=1", "check zigbee: urgency=critical quiet_hours=false", batteriesRow, safetyRow+quiet),
				),
			},
			{
				// What the configuration does not set is not a difference: a
				// row without a block, a check without one, and a field of a
				// check that has one.
				PreConfig: change(client.HomeAlertingUpdate{
					Rows: []client.HomeAlertRow{{RowKey: "system", HomeAlertSetting: client.HomeAlertSetting{Urgency: &digest}}},
					Overrides: []client.HomeCheckOverrideUpdate{
						{Key: "leak", HomeAlertSetting: client.HomeAlertSetting{Enabled: &off}},
						{Key: "zigbee", HomeAlertSetting: client.HomeAlertSetting{GoneSeverity: &critical}},
					},
				}),
				Config:           first,
				ConfigPlanChecks: expectNoPlan,
			},
			{
				// A field and a block less. What others set stays.
				Config:           second,
				ConfigPlanChecks: expectUpdateOf(homeAlertingAddr),
				Check:            checkHomeAlerting(t, home.ID, rows, "check leak: enabled=false", "check zigbee: urgency=critical gone_severity=critical", batteriesRow, safetyRow+quiet),
			},
			{
				// Drift of a row and of a check.
				PreConfig: change(client.HomeAlertingUpdate{
					Rows:      []client.HomeAlertRow{{RowKey: "safety", HomeAlertSetting: client.HomeAlertSetting{ContactGroupIDs: []string{}}}},
					Overrides: []client.HomeCheckOverrideUpdate{{Key: "zigbee", Clear: true}},
				}),
				Config:           second,
				ConfigPlanChecks: expectUpdateOf(homeAlertingAddr),
				Check:            checkHomeAlerting(t, home.ID, rows, "check leak: enabled=false", "check zigbee: urgency=critical", batteriesRow, safetyRow+quiet),
			},
			{
				// A row block is removed (the row stays as it is), and the
				// overrides that are named are cleared.
				Config:           last,
				ConfigPlanChecks: expectUpdateOf(homeAlertingAddr),
				Check: resource.ComposeAggregateTestCheckFunc(
					checkHomeAlerting(t, home.ID, rows, batteriesRow, safetyRow+quiet),
					resource.TestCheckNoResourceAttr(homeAlertingAddr, "batteries_low.enabled"),
				),
			},
			{
				PreConfig:        change(client.HomeAlertingUpdate{Overrides: []client.HomeCheckOverrideUpdate{{Key: "leak", HomeAlertSetting: client.HomeAlertSetting{Urgency: &digest}}}}),
				Config:           last,
				ConfigPlanChecks: expectUpdateOf(homeAlertingAddr),
				Check:            checkHomeAlerting(t, home.ID, rows, batteriesRow, safetyRow+quiet),
			},
			{
				Config:      groups + homeAlertingHCL(home, "check_override {\n    key     = \"not_there\"\n    enabled = false\n  }"),
				ExpectError: regexp.MustCompile(`(?s)Not checks of this home.*not_there.*watch_1`),
			},
			{
				// Destroying the resource leaves the alerting as it is.
				Config: groups,
				Check:  checkHomeAlerting(t, home.ID, rows, batteriesRow, safetyRow+quiet),
			},
			{Config: last},
			{
				PreConfig: func() {
					if err := acctest.DeleteHome(ctx, home.ID); err != nil {
						t.Fatal(err)
					}
				},
				RefreshState:       true,
				ExpectNonEmptyPlan: true,
			},
			{Config: last, ExpectError: regexp.MustCompile(`(?s)Home not found.*Terraform cannot\s+create a home`)},
		},
	})
}

// A contact group that a home tells is in use. Destroying the alerting
// leaves the rows as they are, so the group needs force_destroy.
func TestAccHomeAlerting_groupInUse(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	home := acctest.RegisterHome(t, name)
	group := func(lines ...string) string {
		return resourceHCL("watchfor_contact_group", "test", append([]string{`name = ` + quote(name)}, lines...)...)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: group() + homeAlertingHCL(home, "safety {\n    contact_group_ids = [watchfor_contact_group.test.id]\n  }")},
			{Config: homeSettingsHCL(home), ExpectError: regexp.MustCompile(`The contact group is still in use`)},
			{Config: group(`force_destroy = true`)},
			{
				Config: homeSettingsHCL(home),
				Check: func(*terraform.State) error {
					got, err := homeAlertingOf(t, home.ID, "safety")
					if err == nil && !strings.Contains(got, "groups=0") {
						err = fmt.Errorf("safety still tells a deleted group: %s", got)
					}
					return err
				},
			},
		},
	})
}

func TestAccHomeAlerting_validation(t *testing.T) {
	skipUnlessAcc(t)
	home := &client.Home{ID: "0b0f6a41-0000-4000-8000-000000000000"}
	override := func(lines ...string) string {
		return "check_override {\n    " + strings.Join(lines, "\n    ") + "\n  }"
	}
	var steps []resource.TestStep
	for config, want := range map[string]string{
		homeAlertingHCL(home, "safety {}"):                                                                                  `Empty block`,
		homeAlertingHCL(home, "safety {\n    urgancy = \"critical\"\n  }"):                                                  `Unsupported argument`,
		homeAlertingHCL(home, "safety {\n    urgency = \"info\"\n  }"):                                                      `Invalid Attribute Value Match`,
		homeAlertingHCL(home, "safety {\n    contact_group_ids = [\"family\"]\n  }"):                                        `Invalid ID`,
		homeAlertingHCL(home, "alarm {\n    enabled = true\n  }"):                                                           `Unsupported block type`,
		homeAlertingHCL(home, override(`key = "leak"`)):                                                                     `Empty override`,
		homeAlertingHCL(home, override(`enabled = true`)):                                                                   `Missing required argument`,
		homeAlertingHCL(home, override(`key = "Water leak"`, `enabled = true`)):                                             `(?s)must\s+be\s+the\s+key\s+of\s+a\s+check`,
		homeAlertingHCL(home, override(`key = "leak"`, `enabled = true`), override(`key = "leak"`, `urgency = "critical"`)): `Several overrides of one check`,
		homeAlertingHCL(home, override(`key = "leak"`, `enabled = true`), `checks_without_override = ["leak"]`):             `Conflicting settings of one check`,
		homeAlertingHCL(home, override(`key = "leak"`, `silence = 5`)):                                                      `Unsupported argument`,
	} {
		steps = append(steps, resource.TestStep{Config: config, PlanOnly: true, ExpectError: regexp.MustCompile(want)})
	}
	resource.ParallelTest(t, resource.TestCase{ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories, Steps: steps})
}

// An import of the alerting has every row and every override; both
// resources import by identity. The home waits for room in the plan or for
// its first report: neither matters for its settings.
func TestAccHome_import(t *testing.T) {
	skipUnlessAcc(t)
	home := acctest.RegisterHome(t, acctest.RandomName())
	var rows []string
	for _, row := range []string{"unreachable", "safety", "devices_offline", "batteries_low", "batteries_critical", "system", "watches"} {
		rows = append(rows, row+" {\n    enabled = true\n  }")
	}
	config := homeSettingsHCL(home, `gone_severity = "warning"`) + homeAlertingHCL(home, append(rows, "check_override {\n    key           = \"leak\"\n    gone_severity = \"critical\"\n  }")...)
	identity := func(address string) resource.TestStep {
		return resource.TestStep{Config: config, ResourceName: address, ImportState: true, ImportStateKind: resource.ImportBlockWithResourceIdentity}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_12_0)},
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectIdentity(homeSettingsAddr, map[string]knownvalue.Check{"home_id": knownvalue.StringExact(home.ID), "organization_id": uuidValue}),
					statecheck.ExpectIdentity(homeAlertingAddr, map[string]knownvalue.Check{"home_id": knownvalue.StringExact(home.ID), "organization_id": uuidValue}),
				},
			},
			{ResourceName: homeAlertingAddr, ImportState: true, ImportStateId: home.ID, ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "home_id"},
			homeImportConfig(resource.TestStep{Config: config, ResourceName: homeAlertingAddr, ImportStateId: home.ID}),
			identity(homeSettingsAddr),
			identity(homeAlertingAddr),
			{ResourceName: homeAlertingAddr, ImportState: true, ImportStateId: "cabin", ExpectError: regexp.MustCompile(`Invalid import ID`)},
		},
	})
}

func TestAccHomeDataSources(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	home := acctest.RegisterHome(t, name)
	const byID, byName = "data.watchfor_home.by_id", "data.watchfor_home.by_name"
	config := `
data "watchfor_home" "by_id" {
  id = ` + quote(home.ID) + `
}

data "watchfor_home" "by_name" {
  name = ` + quote(name) + `
}

data "watchfor_homes" "all" {}

output "listed" {
  value = one([for h in data.watchfor_homes.all.homes : h.monitor_id if h.name == ` + quote(name) + `])
}

output "in_ids" {
  value = contains(data.watchfor_homes.all.ids, ` + quote(home.ID) + `)
}
`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: `data "watchfor_home" "x" { name = ` + quote(name+" x") + " }\n", ExpectError: regexp.MustCompile(`Home not found`)},
			{Config: `data "watchfor_home" "x" { id = "0b0f6a41-0000-4000-8000-000000000000" }` + "\n", ExpectError: regexp.MustCompile(`Home not found`)},
			{Config: `data "watchfor_home" "x" {}` + "\n", ExpectError: regexp.MustCompile(`Missing Attribute Configuration`)},
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(byID, "name", name),
					resource.TestCheckResourceAttr(byID, "platform", "home_assistant"),
					resource.TestCheckResourceAttr(byID, "platform_version", "2026.12.1"),
					resource.TestCheckResourceAttr(byID, "time_zone", "Europe/Vilnius"),
					resource.TestCheckNoResourceAttr(byID, "quiet_start"),
					resource.TestCheckResourceAttr(byID, "checks.#", fmt.Sprint(len(acctest.HomeChecks))),
					resource.TestCheckResourceAttr(byID, "checks.0.key", "backups"),
					resource.TestCheckResourceAttr(byID, "checks.0.group", "system"),
					resource.TestCheckResourceAttr(byID, "checks.4.origin", "watch"),
					resource.TestCheckResourceAttrPair(byName, "id", byID, "id"),
					resource.TestCheckResourceAttrPair(byName, "checks.#", byID, "checks.#"),
					resource.TestCheckOutput("listed", home.MonitorID),
					resource.TestCheckOutput("in_ids", "true"),
				),
			},
		},
	})
}
