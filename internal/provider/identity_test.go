package provider_test

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
)

var uuidValue = knownvalue.StringRegexp(regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`))

// Every kind of identity against the API: a UUID (monitor, contact), a
// child with its parent (alert rule), a whole number (notification
// channel), a name (variable). Each is stored with the organization, and
// each resource can be imported by its identity alone (Terraform 1.12 and
// later, OpenTofu 1.12 and later).
func TestAccResourceIdentity(t *testing.T) {
	skipUnlessAcc(t)
	name, variable := acctest.RandomName(), randomVariableName()
	config := `
resource "watchfor_heartbeat_monitor" "test" {
  name = ` + quote(name) + `
}

resource "watchfor_alert_rule" "test" {
  monitor_id        = watchfor_heartbeat_monitor.test.id
  name              = "Late"
  metric            = "heartbeat.missed"
  operator          = ">="
  value             = "1"
  severity          = "critical"
  adopt_system_rule = true
}

resource "watchfor_contact" "test" {
  name  = ` + quote(name) + `
  email = ` + quote("delivered+"+name+"@resend.dev") + `
}

resource "watchfor_notification_channel" "test" {
  name              = ` + quote(name) + `
  type              = "ntfy"
  enabled           = false
  contact_group_ids = []

  ntfy {
    topic = ` + quote(name) + `
  }
}

resource "watchfor_variable" "test" {
  name  = ` + quote(variable) + `
  value = "plain"
}
`
	// The import plans against this configuration. A monitor and a rule
	// written with fewer settings than the server has plan to reset the
	// others after an import (subset semantics, see the importing guide);
	// for them the plan may not be empty. Neither is it for the channel:
	// its ntfy topic is a credential, never read, so the import leaves it
	// out of the state and the configuration that sets it plans one update
	// that sends it. The end-to-end test TestAdoptExisting imports by
	// identity with generated configuration, and that plan is empty.
	identityImport := func(address string, resets bool) resource.TestStep {
		return resource.TestStep{
			Config:             config,
			ResourceName:       address,
			ImportState:        true,
			ImportStateKind:    resource.ImportBlockWithResourceIdentity,
			ExpectNonEmptyPlan: resets,
		}
	}
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy: resource.ComposeTestCheckFunc(
			testAccCheckMonitorsDestroyed(t), testAccCheckContactsDestroyed(t), testAccCheckChannelsDestroyed(t), testAccCheckVariablesDestroyed(t)),
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_12_0)},
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectIdentity("watchfor_heartbeat_monitor.test", map[string]knownvalue.Check{
						"id": uuidValue, "organization_id": uuidValue,
					}),
					statecheck.ExpectIdentityValueMatchesState("watchfor_heartbeat_monitor.test", tfjsonpath.New("id")),
					statecheck.ExpectIdentity("watchfor_alert_rule.test", map[string]knownvalue.Check{
						"id": uuidValue, "monitor_id": uuidValue, "organization_id": uuidValue,
					}),
					statecheck.ExpectIdentityValueMatchesState("watchfor_alert_rule.test", tfjsonpath.New("monitor_id")),
					statecheck.ExpectIdentityValueMatchesState("watchfor_contact.test", tfjsonpath.New("id")),
					statecheck.ExpectIdentity("watchfor_notification_channel.test", map[string]knownvalue.Check{
						"id": knownvalue.NotNull(), "organization_id": uuidValue,
					}),
					statecheck.ExpectIdentityValueMatchesState("watchfor_notification_channel.test", tfjsonpath.New("id")),
					statecheck.ExpectIdentity("watchfor_variable.test", map[string]knownvalue.Check{
						"name": knownvalue.StringExact(variable), "organization_id": uuidValue,
					}),
				},
			},
			identityImport("watchfor_heartbeat_monitor.test", true),
			identityImport("watchfor_alert_rule.test", true),
			identityImport("watchfor_contact.test", false),
			identityImport("watchfor_notification_channel.test", true),
			identityImport("watchfor_variable.test", false),
		},
	})
}
