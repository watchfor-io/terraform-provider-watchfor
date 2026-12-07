package provider_test

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
)

// Import into a configuration written by hand that sets only some settings.
// Three HTTP monitors: one on the server's defaults with no
// settings block, two with settings changed from the defaults that the
// configuration names and nothing else. The plan of each import must be a
// pure import: settings at their default are not imported, so leaving them
// out of the configuration is no difference, and nothing is sent.
//
// Before: every key the server returned was imported, the configuration's
// missing keys planned as resets, and each import cost a PATCH.
func TestAccMonitor_importIntoHandWrittenConfig(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	loc := quote(acctest.MonitoringLocationID(t))
	config := `
resource "watchfor_http_monitor" "defaults" {
  name      = ` + quote(name+"-a") + `
  target    = "https://example.com"
  locations = [` + loc + `]
  paused    = true
}

resource "watchfor_http_monitor" "slow" {
  name      = ` + quote(name+"-b") + `
  target    = "https://example.com"
  locations = [` + loc + `]
  paused    = true

  settings {
    timeout_seconds  = 20
    follow_redirects = false
  }
}

resource "watchfor_http_monitor" "head" {
  name      = ` + quote(name+"-c") + `
  target    = "https://example.com"
  locations = [` + loc + `]
  paused    = true

  settings {
    method = "HEAD"
  }
}
`
	importStep := func(address string) resource.TestStep {
		return resource.TestStep{
			Config:          config,
			ResourceName:    address,
			ImportState:     true,
			ImportStateKind: resource.ImportBlockWithID,
		}
	}
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMonitorsDestroyed(t),
		Steps: []resource.TestStep{
			{Config: config},
			importStep("watchfor_http_monitor.defaults"),
			importStep("watchfor_http_monitor.slow"),
			importStep("watchfor_http_monitor.head"),
		},
	})
}
