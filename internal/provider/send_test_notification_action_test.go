package provider_test

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
)

// actionHCL is a channel whose creation triggers a test notification.
func actionHCL(name string, settings string) string {
	return `
resource "watchfor_notification_channel" "test" {
  name              = ` + quote(name) + `
  type              = "ntfy"
  contact_group_ids = []

  ` + settings + `

  lifecycle {
    action_trigger {
      events  = [after_create]
      actions = [action.watchfor_send_test_notification.test]
    }
  }
}

action "watchfor_send_test_notification" "test" {
  config {
    channel_id = watchfor_notification_channel.test.id
    severity   = "critical"
  }
}
`
}

// skipWithoutActions skips a test of an action where the CLI has none:
// Terraform before 1.14 (checked per test case, by version) and OpenTofu,
// whose version numbers say nothing about actions.
func skipWithoutActions(t *testing.T) {
	t.Helper()
	skipUnlessAcc(t)
	if strings.Contains(os.Getenv("TF_ACC_PROVIDER_HOST"), "opentofu") {
		t.Skip("OpenTofu has no actions")
	}
}

// The action sends a real test notification when the channel is created:
// the message arrives on a throwaway topic of the public ntfy server. A
// channel that cannot deliver fails the apply with the reason.
//
// Actions exist in Terraform 1.14 and later; the test is skipped on older
// versions and on OpenTofu.
func TestAccSendTestNotificationAction(t *testing.T) {
	skipWithoutActions(t)
	random := func() string { return strings.TrimPrefix(acctest.RandomName(), acctest.NamePrefix) }
	name, topic := acctest.RandomName(), "tf-acc-"+random()+random()+random()

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckChannelsDestroyed(t),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_14_0)},
		Steps: []resource.TestStep{
			{
				Config: actionHCL(name, settingsBlock("ntfy", `topic = `+quote(topic))),
				Check: func(*terraform.State) error {
					message, err := pollNtfy(topic, 30*time.Second)
					if err != nil {
						t.Skipf("the action ran, but the topic cannot be read from here: %v", err)
					}
					if message == "" {
						return fmt.Errorf("the action reported success, but no message arrived on the topic within 30 s")
					}
					if !strings.Contains(message, "TEST") {
						return fmt.Errorf("the message on the topic is not marked as a test: %q", message)
					}
					return nil
				},
			},
			{
				// Nothing is triggered by a run that changes nothing.
				Config:   actionHCL(name, settingsBlock("ntfy", `topic = `+quote(topic))),
				PlanOnly: true,
			},
		},
	})
}

func TestAccSendTestNotificationAction_notDelivered(t *testing.T) {
	skipWithoutActions(t)
	name := acctest.RandomName()
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckChannelsDestroyed(t),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_14_0)},
		Steps: []resource.TestStep{{
			// A server that does not exist: the delivery fails, the apply fails.
			Config:      actionHCL(name, settingsBlock("ntfy", `topic = `+quote(name), `server_url = "https://ntfy.invalid"`)),
			ExpectError: regexp.MustCompile(`The test notification was not delivered`),
		}},
	})
}
