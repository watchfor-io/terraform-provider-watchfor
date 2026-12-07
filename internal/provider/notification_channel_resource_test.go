package provider_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/provider"
)

const channelAddr = "watchfor_notification_channel.test"

func init() {
	resource.AddTestSweepers("watchfor_notification_channel", &resource.Sweeper{
		Name: "watchfor_notification_channel",
		F: func(string) error {
			c, err := acctest.SweepClient()
			if err != nil {
				return err
			}
			ctx := context.Background()
			channels, err := c.ListNotificationChannels(ctx)
			if err != nil {
				return fmt.Errorf("listing notification channels: %w", err)
			}
			var failed []string
			for _, ch := range channels {
				// The default channel cannot be deleted; a test that made
				// one of its own the default moves the flag back itself.
				if !strings.HasPrefix(ch.Name, acctest.NamePrefix) || ch.IsDefault || !acctest.Sweepable(ch.CreatedAt) {
					continue
				}
				if err := c.DeleteNotificationChannel(ctx, ch.ID); err != nil {
					failed = append(failed, fmt.Sprintf("%s (%d): %v", ch.Name, ch.ID, err))
				}
			}
			if len(failed) > 0 {
				return fmt.Errorf("notification channels that could not be deleted:\n  %s", strings.Join(failed, "\n  "))
			}
			return nil
		},
	})
}

// channelHCL renders a watchfor_notification_channel.test resource from
// attribute lines and blocks.
func channelHCL(lines ...string) string {
	return "resource \"watchfor_notification_channel\" \"test\" {\n  " + strings.Join(lines, "\n  ") + "\n}\n"
}

func testAccCheckChannelsDestroyed(t *testing.T) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		c := acctest.Client(t)
		for name, rs := range s.RootModule().Resources {
			if rs.Type != "watchfor_notification_channel" {
				continue
			}
			id, err := strconv.ParseInt(rs.Primary.ID, 10, 64)
			if err != nil {
				return fmt.Errorf("%s: ID %q is not a number", name, rs.Primary.ID)
			}
			if _, err := c.GetNotificationChannel(context.Background(), id); err == nil {
				return fmt.Errorf("%s: notification channel %d still exists", name, id)
			} else if !client.IsNotFound(err) {
				return fmt.Errorf("%s: checking notification channel %d: %w", name, id, err)
			}
		}
		return nil
	}
}

// channelID returns the ID of a channel resource in state.
func channelID(s *terraform.State, address string) (int64, error) {
	rs, ok := s.RootModule().Resources[address]
	if !ok {
		return 0, fmt.Errorf("%s is not in state", address)
	}
	return strconv.ParseInt(rs.Primary.ID, 10, 64)
}

// testAccCheckChannel runs check against the channel as the API has it.
func testAccCheckChannel(t *testing.T, address string, check func(ch *client.NotificationChannel, cfg map[string]any) error) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		id, err := channelID(s, address)
		if err != nil {
			return err
		}
		ch, err := acctest.Client(t).GetNotificationChannel(context.Background(), id)
		if err != nil {
			return err
		}
		var cfg map[string]any
		if err := json.Unmarshal(ch.Config, &cfg); err != nil {
			return err
		}
		return check(ch, cfg)
	}
}

// The life of one channel: create, import, update in place (settings,
// routing, severities, switched off), drift repaired, deleted outside
// Terraform and recreated.
func TestAccNotificationChannel_lifecycle(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	var id int64

	created := channelHCL(
		`name = `+quote(name),
		`type = "ntfy"`,
		settingsBlock("ntfy", `topic = `+quote(name+"-a"), `server_url = "https://ntfy.example.com"`, `token = "tk_first"`),
	)
	updated := channelHCL(
		`name              = `+quote(name+"-2"),
		`type              = "ntfy"`,
		`severity_filter   = ["critical"]`,
		`contact_group_ids = []`,
		`enabled           = false`,
		settingsBlock("ntfy", `topic = `+quote(name+"-b"), `server_url = "https://ntfy.example.com"`, `token = "tk_first"`),
	)

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckChannelsDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config: created,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr(channelAddr, "id", regexp.MustCompile(`^[1-9][0-9]*$`)),
					resource.TestCheckResourceAttr(channelAddr, "name", name),
					resource.TestCheckResourceAttr(channelAddr, "ntfy.topic", name+"-a"),
					resource.TestCheckResourceAttr(channelAddr, "ntfy.server_url", "https://ntfy.example.com"),
					resource.TestCheckResourceAttr(channelAddr, "ntfy.token", "tk_first"),
					// Left to the server.
					resource.TestCheckResourceAttr(channelAddr, "enabled", "true"),
					resource.TestCheckResourceAttr(channelAddr, "is_default", "false"),
					resource.TestCheckResourceAttr(channelAddr, "severity_filter.#", "2"),
					resource.TestCheckResourceAttr(channelAddr, "contact_group_ids.#", "1"), // the default group
					resource.TestCheckResourceAttrSet(channelAddr, "created_at"),
					func(s *terraform.State) error {
						var err error
						id, err = channelID(s, channelAddr)
						return err
					},
					testAccCheckChannel(t, channelAddr, func(ch *client.NotificationChannel, cfg map[string]any) error {
						if ch.Name != name || ch.Type != "ntfy" || !ch.Enabled || cfg["topic"] != name+"-a" {
							return fmt.Errorf("API channel = %+v, config %v", ch, cfg)
						}
						// The API never returns the address or the token.
						if cfg["server_url"] != "__redacted__" || cfg["token"] != "__redacted__" {
							return fmt.Errorf("API config is not masked: %v", cfg)
						}
						return nil
					}),
				),
			},
			{
				// Import reads what the API returns: masks for the address,
				// nothing for the credential.
				ResourceName:            channelAddr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"ntfy"},
			},
			{
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(channelAddr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(channelAddr, "enabled", "false"),
					resource.TestCheckResourceAttr(channelAddr, "contact_group_ids.#", "0"),
					resource.TestCheckResourceAttr(channelAddr, "severity_filter.#", "1"),
					testAccCheckChannel(t, channelAddr, func(ch *client.NotificationChannel, cfg map[string]any) error {
						if ch.ID != id {
							return fmt.Errorf("the channel was replaced by an in-place change")
						}
						if ch.Name != name+"-2" || ch.Enabled || len(ch.ContactGroupIDs) != 0 || len(ch.SeverityFilter) != 1 || cfg["topic"] != name+"-b" {
							return fmt.Errorf("API channel = %+v, config %v", ch, cfg)
						}
						return nil
					}),
				),
			},
			{
				// Drift: the channel is edited in the dashboard. Name and
				// severities are repaired; the topic is a credential, never
				// read, so its change outside Terraform is not seen (the
				// resource documentation says so) and stays.
				PreConfig: func() {
					topic := name + "-edited"
					_, err := acctest.Client(t).UpdateNotificationChannel(context.Background(), id, client.NotificationChannelUpdate{
						Name:           client.Value(name + "-edited"),
						SeverityFilter: client.Value([]string{"critical", "warning"}),
						Config:         map[string]*string{"topic": &topic},
					})
					if err != nil {
						t.Fatalf("changing the channel outside Terraform: %v", err)
					}
				},
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(channelAddr, plancheck.ResourceActionUpdate)},
				},
				Check: testAccCheckChannel(t, channelAddr, func(ch *client.NotificationChannel, cfg map[string]any) error {
					if ch.Name != name+"-2" || len(ch.SeverityFilter) != 1 {
						return fmt.Errorf("drift was not repaired: %+v, config %v", ch, cfg)
					}
					if cfg["topic"] != name+"-edited" {
						return fmt.Errorf("the topic, a credential, was written although it did not change in the configuration: %v", cfg)
					}
					return nil
				}),
			},
			{
				// Deleted outside Terraform: the next apply creates it again.
				PreConfig: func() {
					if err := acctest.Client(t).DeleteNotificationChannel(context.Background(), id); err != nil {
						t.Fatalf("deleting the channel outside Terraform: %v", err)
					}
				},
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(channelAddr, plancheck.ResourceActionCreate)},
				},
			},
			{
				// The API cannot change a channel's type.
				Config: channelHCL(`name = `+quote(name+"-2"), `type = "telegram"`, settingsBlock("telegram", `chat_id = "123456789"`)),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(channelAddr, plancheck.ResourceActionReplace)},
				},
			},
		},
	})
}

// A channel of every type: created, plan empty, imported, plan still
// empty. Addresses carry the test's random name: the API refuses a second
// webhook channel for the same URL, contact groups and severities.
func TestAccNotificationChannel_types(t *testing.T) {
	skipUnlessAcc(t)
	unique := func() string { return strings.TrimPrefix(acctest.RandomName(), acctest.NamePrefix) }

	cases := map[string]func(u string) []string{
		"email": func(string) []string { return nil },
		"slack": func(u string) []string {
			return []string{settingsBlock("slack", `webhook_url = "https://hooks.slack.com/services/T000/B000/`+u+`"`)}
		},
		"discord": func(u string) []string {
			return []string{settingsBlock("discord", `webhook_url = "https://discord.com/api/webhooks/1/`+u+`"`, `username = "WatchFor"`, `avatar_url = "https://example.com/avatar.png"`)}
		},
		"telegram": func(string) []string { return []string{settingsBlock("telegram", `chat_id = "-1001234567890"`)} },
		"teams": func(u string) []string {
			return []string{settingsBlock("teams", `webhook_url = "https://prod-00.westeurope.logic.azure.com/workflows/`+u+`"`)}
		},
		"googlechat": func(u string) []string {
			return []string{settingsBlock("googlechat", `webhook_url = "https://chat.googleapis.com/v1/spaces/`+u+`/messages"`)}
		},
		"mattermost": func(u string) []string {
			return []string{settingsBlock("mattermost", `webhook_url = "https://mattermost.example.com/hooks/`+u+`"`, `channel = "town-square"`, `username = "WatchFor"`)}
		},
		"rocketchat": func(u string) []string {
			return []string{settingsBlock("rocketchat", `webhook_url = "https://rocketchat.example.com/hooks/`+u+`"`, `channel = "#alerts"`)}
		},
		"ntfy": func(u string) []string { return []string{settingsBlock("ntfy", `topic = "tf-acc-`+u+`"`)} },
		"gotify": func(u string) []string {
			return []string{settingsBlock("gotify", `server_url = "https://gotify.example.com/`+u+`"`, `app_token = "A`+u+`"`)}
		},
		"pushover": func(u string) []string {
			return []string{settingsBlock("pushover", `app_token = "a`+u+`"`, `user_key = "u`+u+`"`)}
		},
		"pushbullet": func(u string) []string { return []string{settingsBlock("pushbullet", `api_key = "o.`+u+`"`)} },
		"pagerduty": func(u string) []string {
			return []string{settingsBlock("pagerduty", `routing_key = "0123456789abcdef0123456789abcdef"`, `region = "eu"`)}
		},
		"opsgenie": func(u string) []string {
			return []string{settingsBlock("opsgenie", `api_key = "`+u+`"`, `region = "us"`)}
		},
		"webhook": func(u string) []string {
			return []string{settingsBlock("webhook", `url = "https://example.com/hooks/`+u+`"`, `secret = "s3cret"`)}
		},
		"zapier": func(u string) []string {
			return []string{settingsBlock("zapier", `webhook_url = "https://hooks.zapier.com/hooks/catch/1/`+u+`"`)}
		},
	}

	for typ, blocks := range cases {
		t.Run(typ, func(t *testing.T) {
			name := acctest.RandomName()
			config := channelHCL(append([]string{`name = ` + quote(name), `type = ` + quote(typ), `enabled = false`}, blocks(unique())...)...)
			resource.ParallelTest(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
				CheckDestroy:             testAccCheckChannelsDestroyed(t),
				Steps: []resource.TestStep{
					{Config: config, Check: resource.TestCheckResourceAttr(channelAddr, "type", typ)},
					{ResourceName: channelAddr, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{typ}},
					{Config: config, PlanOnly: true},
				},
			})
		})
	}
}

// Credentials of a channel: stored and write-only, and the rule that a new
// delivery address needs the credential again, which the provider satisfies
// by itself, also when the credential is write-only.
func TestAccNotificationChannel_secrets(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	config := func(url, secretLines string) string {
		return channelHCL(`name = `+quote(name), `type = "webhook"`, `enabled = false`,
			"webhook {\n    url = "+quote(url)+"\n    "+secretLines+"\n  }")
	}
	first, second := "https://example.com/hooks/"+name+"-1", "https://example.com/hooks/"+name+"-2"
	stored := func(want any) resource.TestCheckFunc {
		return testAccCheckChannel(t, channelAddr, func(_ *client.NotificationChannel, cfg map[string]any) error {
			if cfg["secret"] != want {
				return fmt.Errorf("API secret = %v, want %v", cfg["secret"], want)
			}
			return nil
		})
	}

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckChannelsDestroyed(t),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		Steps: []resource.TestStep{
			{
				Config: config(first, "secret_wo         = \"first\"\n    secret_wo_version = 1"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(channelAddr, "webhook.secret"),
					resource.TestCheckNoResourceAttr(channelAddr, "webhook.secret_wo"),
					resource.TestCheckResourceAttr(channelAddr, "webhook.secret_wo_version", "1"),
					stored("__redacted__"),
				),
			},
			{
				// A new address. The API refuses it unless the credential is
				// sent with it; the version did not change.
				Config: config(second, "secret_wo         = \"first\"\n    secret_wo_version = 1"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(channelAddr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(channelAddr, "webhook.url", second),
					stored("__redacted__"),
				),
			},
			{
				// Rotation: the version is what sends a write-only value.
				Config: config(second, "secret_wo         = \"rotated\"\n    secret_wo_version = 2"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(channelAddr, plancheck.ResourceActionUpdate)},
				},
			},
			{
				// The stored (sensitive) form.
				Config: config(second, `secret = "in-state"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(channelAddr, "webhook.secret", "in-state"),
					resource.TestCheckNoResourceAttr(channelAddr, "webhook.secret_wo_version"),
				),
			},
			{
				// The secret of a webhook is optional: removing it removes it.
				Config: config(second, ""),
				Check:  stored(nil),
			},
		},
	})
}

// A credential the type cannot be without: needed to create the channel,
// and not removable once the configuration has set it.
func TestAccNotificationChannel_requiredCredential(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	config := func(lines ...string) string {
		return channelHCL(`name = `+quote(name), `type = "slack"`, `enabled = false`, settingsBlock("slack", lines...))
	}
	with := config(`webhook_url_wo = "https://hooks.slack.com/services/T000/B000/`+name+`"`, `webhook_url_wo_version = 1`)

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckChannelsDestroyed(t),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		Steps: []resource.TestStep{
			{Config: channelHCL(`name = `+quote(name), `type = "slack"`), PlanOnly: true, ExpectError: regexp.MustCompile(`Missing channel credential`)},
			{Config: with},
			{Config: config(), PlanOnly: true, ExpectError: regexp.MustCompile(`A channel credential cannot be removed`)},
			{Config: channelHCL(`name = `+quote(name), `type = "slack"`, `enabled = false`), PlanOnly: true, ExpectError: regexp.MustCompile(`A channel credential cannot be removed`)},
			{Config: with, PlanOnly: true},
		},
	})
}

func TestAccNotificationChannel_validation(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	ntfy := []string{`name = ` + quote(name), `type = "ntfy"`}

	cases := []struct {
		label  string
		config string
		want   string
	}{
		{"settings of another type", channelHCL(append(ntfy, settingsBlock("ntfy", `topic = "t"`), settingsBlock("telegram", `chat_id = "1"`))...), `Settings do not match the channel type`},
		{"missing settings block", channelHCL(`name = `+quote(name), `type = "telegram"`), `Missing channel settings`},
		{"missing required setting", channelHCL(`name = `+quote(name), `type = "telegram"`, "telegram {\n  }"), `Missing channel setting`},
		{"missing credential", channelHCL(`name = `+quote(name), `type = "slack"`, "slack {\n  }"), `Missing channel credential`},
		// The topic is the ntfy channel's credential: no block is a missing credential.
		{"missing credential, no block", channelHCL(ntfy...), `(?s)Missing channel credential.*needs\s+` + "`topic`"},
		{"misspelled argument", channelHCL(append(ntfy, settingsBlock("ntfy", `topic = "t"`, `serverUrl = "https://ntfy.example.com"`))...), `Unsupported argument`},
		{"email with settings", channelHCL(`name = `+quote(name), `type = "email"`, settingsBlock("ntfy", `topic = "t"`)), `email.\s+channel\s+has\s+no\s+settings`},
		{"email without a group", channelHCL(`name = `+quote(name), `type = "email"`, `contact_group_ids = []`), `An email channel needs a contact group`},
		{"unknown type", channelHCL(`name = `+quote(name), `type = "pager"`), `Invalid Attribute Value Match`},
		{"empty severity filter", channelHCL(append(ntfy, `severity_filter = []`, settingsBlock("ntfy", `topic = "t"`))...), `Invalid Attribute Value`},
		{"unknown severity", channelHCL(append(ntfy, `severity_filter = ["info"]`, settingsBlock("ntfy", `topic = "t"`))...), `Invalid Attribute Value Match`},
		{"unknown region", channelHCL(`name = `+quote(name), `type = "pagerduty"`, settingsBlock("pagerduty", `routing_key = "k"`, `region = "apac"`)), `Invalid Attribute Value Match`},
		{"stored and write-only credential together", channelHCL(`name = `+quote(name), `type = "slack"`,
			settingsBlock("slack", `webhook_url = "https://hooks.slack.com/a"`, `webhook_url_wo = "https://hooks.slack.com/b"`, `webhook_url_wo_version = 1`)), `Invalid Attribute Combination`},
	}
	var steps []resource.TestStep
	for _, tc := range cases {
		steps = append(steps, resource.TestStep{Config: tc.config, PlanOnly: true, ExpectError: regexp.MustCompile(tc.want)})
	}

	valid := channelHCL(append(ntfy, `enabled = false`, settingsBlock("ntfy", `topic = `+quote(name)))...)
	twin := strings.Replace(valid, `"watchfor_notification_channel" "test"`, `"watchfor_notification_channel" "twin"`, 1)
	// Two webhook channels for one URL. The second waits for the first, so
	// that it is the one that is refused.
	webhook := func(label, channelName string) string {
		dependsOn := ""
		if label == "twin" {
			dependsOn = "\n  depends_on = [watchfor_notification_channel.hook]"
		}
		return "resource \"watchfor_notification_channel\" " + quote(label) + " {\n  name = " + quote(channelName) + "\n  type = \"webhook\"\n  enabled = false" + dependsOn +
			"\n  webhook {\n    url = \"https://example.com/hooks/" + name + "\"\n  }\n}\n"
	}
	steps = append(steps,
		// What only the API can judge comes back with its message.
		resource.TestStep{
			Config:      channelHCL(`name = `+quote(name), `type = "webhook"`, settingsBlock("webhook", `url = "http://169.254.169.254/latest/meta-data/"`)),
			ExpectError: regexp.MustCompile(`(?s)Could not create the notification channel.*400`),
		},
		resource.TestStep{Config: valid},
		// A second channel of the same type and name (case ignored).
		resource.TestStep{
			Config:      valid + strings.Replace(twin, quote(name), quote(strings.ToUpper(name)), 1),
			ExpectError: regexp.MustCompile(`(?s)conflicts with an existing one.*already\s+exists.*terraform\s+import`),
		},
		// A second webhook channel for the same URL, contact groups and
		// severities.
		resource.TestStep{
			Config:      valid + webhook("hook", name+"-hook-a") + webhook("twin", name+"-hook-b"),
			ExpectError: regexp.MustCompile(`(?s)conflicts with an existing one.*duplicate\s+of.*notify\s+twice`),
		},
		resource.TestStep{
			ResourceName:  channelAddr,
			Config:        valid,
			ImportState:   true,
			ImportStateId: "five-hundred",
			ExpectError:   regexp.MustCompile(`whole\s+number`),
		},
		resource.TestStep{Config: valid},
	)
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckChannelsDestroyed(t),
		Steps:                    steps,
	})
}

// A real delivery: a channel to a throwaway topic on the public ntfy
// server, one test notification through the API, and the message on the
// topic.
//
// It depends on two things outside this repository: the test system must be
// able to reach ntfy.sh, and so must the machine that runs the test. A
// delivery that WatchFor reports as failed is a test failure; a topic that
// cannot be read from here is a skip.
func TestAccNotificationChannel_delivery(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	// The topic is the only secret of a public ntfy topic: 32 random characters.
	topic := "tf-acc-" + strings.TrimPrefix(acctest.RandomName(), acctest.NamePrefix) + strings.TrimPrefix(acctest.RandomName(), acctest.NamePrefix) + strings.TrimPrefix(acctest.RandomName(), acctest.NamePrefix)

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckChannelsDestroyed(t),
		Steps: []resource.TestStep{{
			// No contact group: only the test notification reaches the topic.
			Config: channelHCL(`name = `+quote(name), `type = "ntfy"`, `contact_group_ids = []`, settingsBlock("ntfy", `topic = `+quote(topic))),
			Check: func(s *terraform.State) error {
				id, err := channelID(s, channelAddr)
				if err != nil {
					return err
				}
				result, err := acctest.Client(t).TestNotificationChannel(context.Background(), id, "warning")
				if err != nil {
					return fmt.Errorf("sending the test notification: %w", err)
				}
				if !result.OK {
					reason := "no reason given"
					if result.Error != nil {
						reason = *result.Error
					}
					return fmt.Errorf("WatchFor could not deliver the test notification: %s", reason)
				}
				message, err := pollNtfy(topic, 30*time.Second)
				if err != nil {
					t.Skipf("the test notification was accepted, but the topic cannot be read from here: %v", err)
				}
				if message == "" {
					return fmt.Errorf("WatchFor reported the test as delivered, but no message arrived on the topic within 30 s")
				}
				t.Logf("delivered: %q", message)
				return nil
			},
		}},
	})
}

// pollNtfy returns the title or text of the first message on a topic of the
// public ntfy server, "" when none arrives in time, and an error when the
// server cannot be reached.
func pollNtfy(topic string, wait time.Duration) (string, error) {
	deadline := time.Now().Add(wait)
	for {
		req, err := http.NewRequest(http.MethodGet, "https://ntfy.sh/"+topic+"/json?poll=1&since=10m", nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("User-Agent", "terraform-provider-watchfor/test")
		resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
		if err != nil {
			return "", err
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		if err != nil {
			return "", err
		}
		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("ntfy.sh answered %s", resp.Status)
		}
		for _, line := range strings.Split(string(body), "\n") {
			var event struct {
				Event   string `json:"event"`
				Title   string `json:"title"`
				Message string `json:"message"`
			}
			if json.Unmarshal([]byte(line), &event) == nil && event.Event == "message" {
				return strings.TrimSpace(event.Title + " " + event.Message), nil
			}
		}
		if time.Now().After(deadline) {
			return "", nil
		}
		time.Sleep(3 * time.Second)
	}
}

func TestAccNotificationChannelDataSources(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	const byID, byName, list, defaults = "data.watchfor_notification_channel.by_id", "data.watchfor_notification_channel.by_name",
		"data.watchfor_notification_channels.ntfy", "data.watchfor_notification_channels.default"

	channel := channelHCL(`name = `+quote(name), `type = "ntfy"`, `enabled = false`, `severity_filter = ["critical"]`,
		settingsBlock("ntfy", `topic = `+quote(name), `token = "tk_secret"`))
	lookups := `
data "watchfor_notification_channel" "by_id" {
  id = watchfor_notification_channel.test.id
}

data "watchfor_notification_channel" "by_name" {
  name       = ` + quote(name) + `
  type       = "ntfy"
  depends_on = [watchfor_notification_channel.test]
}

data "watchfor_notification_channels" "ntfy" {
  type       = "ntfy"
  depends_on = [watchfor_notification_channel.test]
}

data "watchfor_notification_channels" "default" {
  is_default = true
}
`
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckChannelsDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config:      "data \"watchfor_notification_channel\" \"x\" {}\n",
				ExpectError: regexp.MustCompile(`Missing Attribute Configuration|Invalid Attribute Combination`),
			},
			{
				Config: channel + lookups,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(byID, "id", channelAddr, "id"),
					resource.TestCheckResourceAttrPair(byName, "id", channelAddr, "id"),
					resource.TestCheckResourceAttr(byID, "name", name),
					resource.TestCheckResourceAttr(byID, "type", "ntfy"),
					resource.TestCheckResourceAttr(byID, "enabled", "false"),
					resource.TestCheckResourceAttr(byID, "is_default", "false"),
					resource.TestCheckResourceAttr(byID, "severity_filter.#", "1"),
					resource.TestCheckResourceAttr(byID, "contact_group_ids.#", "1"),
					resource.TestCheckResourceAttrPair(byID, "created_at", channelAddr, "created_at"),
					// Settings as the API returns them: the credential masked,
					// the keys the server derives left out.
					resource.TestCheckResourceAttr(byID, "config_json", `{"token":"__redacted__","topic":"`+name+`"}`),
					resource.TestCheckResourceAttr(defaults, "ids.#", "1"),
					resource.TestCheckResourceAttr(defaults, "channels.0.is_default", "true"),
					func(s *terraform.State) error {
						id, err := channelID(s, channelAddr)
						if err != nil {
							return err
						}
						attrs := s.RootModule().Resources[list].Primary.Attributes
						for key, value := range attrs {
							if strings.HasPrefix(key, "ids.") && value == strconv.FormatInt(id, 10) {
								return nil
							}
						}
						return fmt.Errorf("the list of ntfy channels does not contain channel %d", id)
					},
				),
			},
			{
				Config:      channel + "data \"watchfor_notification_channel\" \"missing\" {\n  name = " + quote(name+"-none") + "\n}\n",
				ExpectError: regexp.MustCompile(`(?s)Notification channel not found.*must\s+match\s+exactly`),
			},
			{
				Config:      channel + "data \"watchfor_notification_channel\" \"wrong\" {\n  id   = watchfor_notification_channel.test.id\n  type = \"slack\"\n}\n",
				ExpectError: regexp.MustCompile(`another type`),
			},
			{
				Config: channel,
			},
		},
	})
}

// The table of channel settings is written by hand (the API has no schema
// for them). The API does name the settings of a type when it refuses an
// unknown one, and that sentence is compared with the table here: a setting
// added, removed or made required on the server fails this test. Nothing is
// created: every request is refused.
func TestAccChannelTypesMatchTheAPI(t *testing.T) {
	skipUnlessAcc(t)
	takes := regexp.MustCompile(`takes(?:: (.+?)\.| no settings\.)\s*$`)
	settingsOf := map[string][]string{}
	for _, typ := range provider.ChannelTypes() {
		for _, f := range typ.Fields {
			name := f.Key
			if f.Required {
				name += " (required)"
			}
			settingsOf[typ.Name] = append(settingsOf[typ.Name], name)
		}
	}
	c := acctest.Client(t)
	for _, typ := range provider.ChannelTypeNames() {
		_, err := c.CreateNotificationChannel(context.Background(), client.NotificationChannelCreate{
			Name: acctest.RandomName(), Type: typ, Config: map[string]string{"tf_acc_no_such_setting": "1"},
		}, client.NewIdempotencyKey())
		if err == nil {
			t.Fatalf("%s: the API accepted an unknown setting; a channel was created and must be deleted by hand", typ)
		}
		var apiErr *client.APIError
		if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: want a 400 that names the settings, got: %v", typ, err)
			continue
		}
		match := takes.FindStringSubmatch(apiErr.Message)
		if match == nil {
			t.Errorf("%s: the API no longer lists the settings of a type in this error; the table cannot be checked: %s", typ, apiErr.Message)
			continue
		}
		var got []string
		if match[1] != "" {
			got = strings.Split(match[1], ", ")
		}
		want := append([]string(nil), settingsOf[typ]...)
		sort.Strings(got)
		sort.Strings(want)
		if strings.Join(got, ", ") != strings.Join(want, ", ") {
			t.Errorf("%s: the API takes [%s], the provider's table has [%s]", typ, strings.Join(got, ", "), strings.Join(want, ", "))
		}
	}
}
