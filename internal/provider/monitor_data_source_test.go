package provider_test

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
)

func TestAccMonitorDataSource(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	loc := quote(acctest.MonitoringLocationID(t))
	const byID, byName, heartbeat = "data.watchfor_monitor.by_id", "data.watchfor_monitor.by_name", "data.watchfor_monitor.heartbeat"

	monitors := monitorHCL("http",
		`name        = `+quote(name),
		`target      = "https://watchfor.io"`,
		`locations   = [`+loc+`]`,
		`paused      = true`,
		`tags        = ["tf-acc"]`,
		`description = "Read by a data source"`,
		settingsBlock("settings", `method = "HEAD"`),
	) + `
resource "watchfor_heartbeat_monitor" "job" {
  name = ` + quote(name+"-job") + `
  settings {
    period_seconds = 3600
  }
}
`
	lookups := `
data "watchfor_monitor" "by_id" {
  id = watchfor_http_monitor.test.id
}

data "watchfor_monitor" "by_name" {
  name       = ` + quote(name) + `
  depends_on = [watchfor_http_monitor.test]
}

data "watchfor_monitor" "heartbeat" {
  id = watchfor_heartbeat_monitor.job.id
}

output "method" {
  value = jsondecode(data.watchfor_monitor.by_id.config_json).method
}
`
	twin := strings.Replace(monitorHCL("tcp",
		`name      = `+quote(name),
		`target    = "watchfor.io:443"`,
		`locations = [`+loc+`]`,
		`paused    = true`,
	), `"watchfor_tcp_monitor" "test"`, `"watchfor_tcp_monitor" "twin"`, 1)

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMonitorsDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config:      "data \"watchfor_monitor\" \"x\" {}\n",
				ExpectError: regexp.MustCompile(`Missing Attribute Configuration|Invalid Attribute Combination`),
			},
			{
				Config:      "data \"watchfor_monitor\" \"x\" {\n  id   = \"00000000-0000-4000-8000-000000000000\"\n  name = \"x\"\n}\n",
				ExpectError: regexp.MustCompile(`Invalid Attribute Combination`),
			},
			{
				Config: monitors + lookups,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(byID, "id", monitorAddr, "id"),
					resource.TestCheckResourceAttrPair(byName, "id", monitorAddr, "id"),
					resource.TestCheckResourceAttr(byID, "name", name),
					resource.TestCheckResourceAttr(byID, "type", "http"),
					resource.TestCheckResourceAttr(byID, "target", "https://watchfor.io"),
					resource.TestCheckResourceAttr(byID, "paused", "true"),
					resource.TestCheckResourceAttr(byID, "status", "paused"),
					resource.TestCheckResourceAttr(byID, "status_reason", "paused"),
					resource.TestCheckResourceAttr(byID, "tags.#", "1"),
					resource.TestCheckResourceAttr(byID, "description", "Read by a data source"),
					resource.TestCheckResourceAttr(byID, "locations.#", "1"),
					resource.TestCheckResourceAttr(byID, "notification_group_ids.#", "1"),
					resource.TestCheckResourceAttrPair(byID, "interval", monitorAddr, "interval"),
					resource.TestCheckResourceAttrPair(byID, "created_at", monitorAddr, "created_at"),
					resource.TestCheckResourceAttrSet(byID, "updated_at"),
					resource.TestCheckNoResourceAttr(byID, "ping_url"),
					// The whole server-side config, defaults included.
					resource.TestCheckOutput("method", "HEAD"),
					resource.TestMatchResourceAttr(byID, "config_json", regexp.MustCompile(`"timeoutSeconds":30`)),
					resource.TestCheckResourceAttrPair(heartbeat, "ping_url", "watchfor_heartbeat_monitor.job", "ping_url"),
					resource.TestCheckNoResourceAttr(heartbeat, "target"),
					resource.TestCheckResourceAttr(heartbeat, "locations.#", "0"),
				),
			},
			{
				Config:      monitors + "data \"watchfor_monitor\" \"missing\" {\n  name = " + quote(name+"-no-such-monitor") + "\n}\n",
				ExpectError: regexp.MustCompile(`(?s)Monitor not found.*must match exactly`),
			},
			{
				Config:      monitors + "data \"watchfor_monitor\" \"missing\" {\n  id = \"00000000-0000-4000-8000-000000000000\"\n}\n",
				ExpectError: regexp.MustCompile(`Monitor not found`),
			},
			{
				// Names are not unique in WatchFor: two monitors, one name.
				Config: monitors + twin +
					"data \"watchfor_monitor\" \"ambiguous\" {\n  name       = " + quote(name) + "\n  depends_on = [watchfor_http_monitor.test, watchfor_tcp_monitor.twin]\n}\n",
				ExpectError: regexp.MustCompile(`(?s)Several monitors have this name.*instead`),
			},
			{
				// A valid configuration last: the test's destroy uses it.
				Config: monitors,
			},
		},
	})
}

func TestAccMonitorTypesDataSource(t *testing.T) {
	skipUnlessAcc(t)
	const all, http = "data.watchfor_monitor_types.all", "data.watchfor_monitor_types.http"

	// argumentOf finds a config key of the first type in state and returns
	// the argument the provider maps it to.
	argumentOf := func(s *terraform.State, key string) (string, bool) {
		attrs := s.RootModule().Resources[http].Primary.Attributes
		for name, value := range attrs {
			if strings.HasPrefix(name, "types.0.config_keys.") && strings.HasSuffix(name, ".key") && value == key {
				argument, ok := attrs[strings.TrimSuffix(name, ".key")+".argument"]
				return argument, ok
			}
		}
		return "", false
	}

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
data "watchfor_monitor_types" "all" {}

data "watchfor_monitor_types" "http" {
  type = "http"
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr(all, "ids.#", regexp.MustCompile(`^[3-9][0-9]$`)),
					resource.TestCheckResourceAttrPair(all, "ids.#", all, "types.#"),
					resource.TestCheckResourceAttr(http, "ids.#", "1"),
					resource.TestCheckResourceAttr(http, "ids.0", "http"),
					resource.TestCheckResourceAttr(http, "types.0.type", "http"),
					resource.TestCheckResourceAttrSet(http, "types.0.label"),
					resource.TestCheckResourceAttrSet(http, "types.0.target_format"),
					resource.TestCheckResourceAttr(http, "types.0.alert_metrics.0.metric", "success"),
					resource.TestCheckResourceAttr(http, "types.0.default_alert_rules.0.name", "Availability Check"),
					resource.TestCheckNoResourceAttr(http, "types.0.default_alert_rules.0.requires_config.key"),
					// The rule a setting decides on carries its condition.
					resource.TestCheckTypeSetElemNestedAttrs(http, "types.0.default_alert_rules.*", map[string]string{
						"metric":                   "metrics['http.bot_blocked']",
						"requires_config.key":      "botProtectionAsWarning",
						"requires_config.argument": "settings.bot_protection_as_warning",
						"requires_config.equals":   "true",
					}),
					func(s *terraform.State) error {
						for key, want := range map[string]string{
							"timeoutSeconds":        "settings.timeout_seconds",
							"authPassword":          "settings.auth_password",
							"confirmationThreshold": "confirmation_threshold",
						} {
							if got, ok := argumentOf(s, key); !ok || got != want {
								return fmt.Errorf("config key %s maps to %q, want %q", key, got, want)
							}
						}
						return nil
					},
				),
			},
			{
				Config:      "data \"watchfor_monitor_types\" \"x\" {\n  type = \"carrier_pigeon\"\n}\n",
				ExpectError: regexp.MustCompile(`(?s)Unknown monitor type.*http`),
			},
		},
	})
}
