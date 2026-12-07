package provider_test

import (
	"fmt"
	"strconv"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
)

func TestAccLocationsDataSource(t *testing.T) {
	skipUnlessAcc(t)
	const all, monitoring, browser, none = "data.watchfor_locations.all", "data.watchfor_locations.monitoring", "data.watchfor_locations.browser", "data.watchfor_locations.none"

	count := func(s *terraform.State, address string) (int, error) {
		rs, ok := s.RootModule().Resources[address]
		if !ok {
			return 0, fmt.Errorf("%s is not in state", address)
		}
		return strconv.Atoi(rs.Primary.Attributes["ids.#"])
	}

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: `
data "watchfor_locations" "all" {}

data "watchfor_locations" "monitoring" {
  browser = false
}

data "watchfor_locations" "browser" {
  browser    = true
  capability = "chromium"
}

data "watchfor_locations" "none" {
  region       = "europe"
  country_code = "zz"
}
`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(monitoring, "locations.0.browser", "false"),
				resource.TestCheckResourceAttr(browser, "locations.0.browser", "true"),
				resource.TestCheckResourceAttrSet(monitoring, "locations.0.name"),
				resource.TestCheckResourceAttrSet(monitoring, "locations.0.region"),
				resource.TestCheckResourceAttrSet(monitoring, "locations.0.country_code"),
				resource.TestCheckResourceAttrPair(monitoring, "ids.0", monitoring, "locations.0.id"),
				resource.TestCheckResourceAttr(none, "ids.#", "0"),
				resource.TestCheckResourceAttr(none, "locations.#", "0"),
				func(s *terraform.State) error {
					nAll, err := count(s, all)
					if err != nil {
						return err
					}
					nMonitoring, _ := count(s, monitoring)
					nBrowser, _ := count(s, browser)
					if nMonitoring == 0 || nBrowser == 0 || nMonitoring+nBrowser > nAll {
						return fmt.Errorf("all = %d, monitoring = %d, browser = %d", nAll, nMonitoring, nBrowser)
					}
					return nil
				},
			),
		}},
	})
}
