package provider_test

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
)

// Filters by tag and by name prefix; the result is sorted by name.
func TestAccMonitorsDataSource(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	tag := strings.ToLower(strings.TrimPrefix(acctest.RandomName(), acctest.NamePrefix))
	config := `
resource "watchfor_heartbeat_monitor" "b" {
  name   = ` + quote(name+"-b") + `
  tags   = [` + quote(tag) + `]
}

resource "watchfor_heartbeat_monitor" "a" {
  name   = ` + quote(name+"-a") + `
  tags   = [` + quote(tag) + `, "other"]
  paused = true
}

data "watchfor_monitors" "tagged" {
  tag        = ` + quote(tag) + `
  depends_on = [watchfor_heartbeat_monitor.a, watchfor_heartbeat_monitor.b]
}

data "watchfor_monitors" "prefix" {
  name_prefix = ` + quote(name+"-a") + `
  type        = "heartbeat"
  depends_on  = [watchfor_heartbeat_monitor.a, watchfor_heartbeat_monitor.b]
}
`
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMonitorsDestroyed(t),
		Steps: []resource.TestStep{{
			Config: config,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.watchfor_monitors.tagged", "monitors.#", "2"),
				resource.TestCheckResourceAttr("data.watchfor_monitors.tagged", "monitors.0.name", name+"-a"),
				resource.TestCheckResourceAttr("data.watchfor_monitors.tagged", "monitors.0.paused", "true"),
				resource.TestCheckResourceAttr("data.watchfor_monitors.tagged", "monitors.0.tags.#", "2"),
				resource.TestCheckResourceAttr("data.watchfor_monitors.tagged", "monitors.1.name", name+"-b"),
				resource.TestCheckResourceAttr("data.watchfor_monitors.tagged", "monitors.1.paused", "false"),
				resource.TestCheckResourceAttrPair("data.watchfor_monitors.tagged", "ids.0", "watchfor_heartbeat_monitor.a", "id"),
				resource.TestCheckResourceAttr("data.watchfor_monitors.prefix", "ids.#", "1"),
				resource.TestCheckResourceAttrPair("data.watchfor_monitors.prefix", "monitors.0.id", "watchfor_heartbeat_monitor.a", "id"),
			),
		}},
	})
}
