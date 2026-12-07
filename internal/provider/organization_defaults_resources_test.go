package provider_test

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// The tests of this file move the default notification channel and the
// default contact group of the test organization, and move them back.
// While they run, every other test that creates a monitor or a channel
// without naming a group gets the wrong one. They run only with
// WATCHFOR_ACC_ORGANIZATION_DEFAULTS=1, when nothing else uses the
// organization.
const envOrganizationDefaults = "WATCHFOR_ACC_ORGANIZATION_DEFAULTS"

func skipUnlessOrganizationDefaults(t *testing.T) {
	t.Helper()
	skipUnlessAcc(t)
	if os.Getenv(envOrganizationDefaults) == "" {
		t.Skipf("moves a default of the organization; set %s=1 to run it (when nothing else uses the organization)", envOrganizationDefaults)
	}
}

func TestAccDefaultNotificationChannel(t *testing.T) {
	skipUnlessOrganizationDefaults(t)
	ctx := context.Background()
	c := acctest.Client(t)
	const addr = "watchfor_default_notification_channel.test"

	defaultChannel := func() int64 {
		channels, err := c.ListNotificationChannels(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, ch := range channels {
			if ch.IsDefault {
				return ch.ID
			}
		}
		t.Fatal("the test organization has no default channel")
		return 0
	}
	original := defaultChannel()
	restore := func() {
		if _, err := c.UpdateNotificationChannel(ctx, original, client.NotificationChannelUpdate{IsDefault: client.Value(true)}); err != nil {
			t.Errorf("moving the default back to channel %d: %v", original, err)
		}
	}
	t.Cleanup(restore)

	name := acctest.RandomName()
	channel := func(label string) string {
		return "resource \"watchfor_notification_channel\" " + quote(label) + " {\n  name              = " + quote(name+"-"+label) +
			"\n  type              = \"ntfy\"\n  enabled           = false\n  contact_group_ids = []\n  ntfy {\n    topic = " + quote(name+"-"+label) + "\n  }\n}\n"
	}
	channels := channel("first") + channel("second")
	pointer := func(label string) string {
		return "resource \"watchfor_default_notification_channel\" \"test\" {\n  channel_id = watchfor_notification_channel." + label + ".id\n}\n"
	}
	isDefault := func(label string) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			id, err := channelID(s, "watchfor_notification_channel."+label)
			if err != nil {
				return err
			}
			if got := defaultChannel(); got != id {
				return fmt.Errorf("the default channel is %d, want %d (%s)", got, id, label)
			}
			return nil
		}
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckChannelsDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config: channels + pointer("first"),
				Check:  isDefault("first"),
			},
			{
				// The refresh after the apply sees the flag on the channel.
				Config: channels + pointer("first"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("watchfor_notification_channel.first", "is_default", "true"),
					resource.TestCheckResourceAttr("watchfor_notification_channel.second", "is_default", "false"),
				),
			},
			{
				ResourceName:                         addr,
				ImportState:                          true,
				ImportStateId:                        "default",
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "channel_id",
			},
			{
				ResourceName:  addr,
				Config:        channels + pointer("first"),
				ImportState:   true,
				ImportStateId: "500",
				ExpectError:   regexp.MustCompile(`fixed ID`),
			},
			{
				// Drift: someone makes another channel the default.
				PreConfig: restore,
				Config:    channels + pointer("first"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: isDefault("first"),
			},
			{
				// The default moves by pointing at another channel.
				Config: channels + pointer("second"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: isDefault("second"),
			},
			{
				// Destroying the pointer changes nothing in WatchFor.
				Config: channels,
				Check:  isDefault("second"),
			},
			{
				// The channel that is the default cannot be deleted.
				Config:      channel("first"),
				ExpectError: regexp.MustCompile(`(?s)The default channel cannot be deleted.*watchfor_default_notification_channel`),
			},
			{
				PreConfig: restore,
				Config:    channels,
			},
		},
	})
}

func TestAccDefaultContactGroup(t *testing.T) {
	skipUnlessOrganizationDefaults(t)
	ctx := context.Background()
	c := acctest.Client(t)
	const addr = "watchfor_default_contact_group.test"

	defaultGroup := func() string {
		groups, err := c.ListContactGroups(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range groups {
			if g.IsDefault {
				return g.ID
			}
		}
		t.Fatal("the test organization has no default contact group")
		return ""
	}
	original := defaultGroup()
	restore := func() {
		if _, err := c.UpdateContactGroup(ctx, original, client.ContactGroupUpdate{IsDefault: client.Value(true)}); err != nil {
			t.Errorf("moving the default back to group %s: %v", original, err)
		}
	}
	t.Cleanup(restore)

	name := acctest.RandomName()
	group := func(label string) string {
		// force_destroy: a monitor or channel that another test created
		// while this group was the default refers to it.
		return "resource \"watchfor_contact_group\" " + quote(label) + " {\n  name          = " + quote(name+"-"+label) + "\n  force_destroy = true\n}\n"
	}
	groups := group("first") + group("second")
	pointer := func(label string) string {
		return "resource \"watchfor_default_contact_group\" \"test\" {\n  contact_group_id = watchfor_contact_group." + label + ".id\n}\n"
	}
	isDefault := func(label string) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			id := s.RootModule().Resources["watchfor_contact_group."+label].Primary.ID
			if got := defaultGroup(); got != id {
				return fmt.Errorf("the default group is %s, want %s (%s)", got, id, label)
			}
			return nil
		}
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: groups + pointer("first"),
				Check:  isDefault("first"),
			},
			{
				Config: groups + pointer("first"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("watchfor_contact_group.first", "is_default", "true"),
					resource.TestCheckResourceAttr("watchfor_contact_group.second", "is_default", "false"),
				),
			},
			{
				ResourceName:                         addr,
				ImportState:                          true,
				ImportStateId:                        "default",
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "contact_group_id",
			},
			{
				PreConfig: restore,
				Config:    groups + pointer("first"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: isDefault("first"),
			},
			{
				Config: groups + pointer("second"),
				Check:  isDefault("second"),
			},
			{
				Config: groups,
				Check:  isDefault("second"),
			},
			{
				Config:      group("first"),
				ExpectError: regexp.MustCompile(`(?s)The default contact group cannot be deleted.*watchfor_default_contact_group`),
			},
			{
				PreConfig: restore,
				Config:    groups,
			},
		},
	})
}

// The monitor behind a host is not in the monitor listing, and GET
// /monitors/{id} does not know it; its alert rules exist. With bulk reads
// the provider must read such rules one by one instead of taking them for
// deleted.
func TestAccAlertRule_onHost(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	host := "resource \"watchfor_host\" \"test\" {\n  name = " + quote(name) + "\n}\n"
	rule := func(value string) string {
		return host + "resource \"watchfor_alert_rule\" \"disk\" {\n  monitor_id        = watchfor_host.test.monitor_id\n  adopt_system_rule = true\n" +
			"  name              = \"Disk Almost Full (Warning)\"\n  metric            = \"host.disk_pct_max\"\n  operator          = \">=\"\n  value             = " + quote(value) +
			"\n  severity          = \"warning\"\n}\n"
	}
	const addr = "watchfor_alert_rule.disk"
	stored := func(want string) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			rs := s.RootModule().Resources[addr]
			got, err := acctest.Client(t).GetAlertRule(context.Background(), rs.Primary.Attributes["monitor_id"], rs.Primary.ID)
			if err != nil {
				return err
			}
			if got.Value != want || !got.IsSystem {
				return fmt.Errorf("API rule = %+v, want the system rule with the value %s", got, want)
			}
			return nil
		}
	}

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: rule("75"), Check: stored("75")},
			{
				// The refresh: the rule is still there.
				Config: rule("75"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateVerify: true,
				// The import has the API's spelling of the metric.
				ImportStateVerifyIgnore: []string{"metric"},
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					rs := s.RootModule().Resources[addr]
					return rs.Primary.Attributes["monitor_id"] + "/" + rs.Primary.ID, nil
				},
			},
			{
				Config: rule("70"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: stored("70"),
			},
		},
	})
}
