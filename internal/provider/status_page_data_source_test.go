package provider_test

import (
	"fmt"
	"regexp"
	"strconv"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
)

// One page read by ID and by slug, with its components in display order,
// and the list of all pages.
func TestAccStatusPageDataSources(t *testing.T) {
	skipUnlessAcc(t)
	slug := acctest.RandomName()
	const byID, bySlug, all = "data.watchfor_status_page.by_id", "data.watchfor_status_page.by_slug", "data.watchfor_status_pages.all"

	config := pageHCL(slug, `description = "Read by a data source"`, `theme = "light"`, `password_wo = "long-enough"`, `password_wo_version = 1`) +
		componentHCL("api", `name = "API"`, `monitor_tags = ["tfacc:api"]`, `display_mode = "expanded"`) +
		componentHCL("github", `name = "GitHub"`, "third_party {\n    service_slug = \"github\"\n    components   = [\"Git Operations\"]\n  }") +
		hcl("resource", "watchfor_status_page_component_order", "test",
			`status_page_id = watchfor_status_page.test.id`,
			`component_ids  = [watchfor_status_page_component.github.id, watchfor_status_page_component.api.id]`) +
		// The data sources read after the order is set.
		hcl("data", "watchfor_status_page", "by_id", `id = watchfor_status_page_component_order.test.status_page_id`) +
		hcl("data", "watchfor_status_page", "by_slug", `slug = watchfor_status_page.test.slug`, `depends_on = [watchfor_status_page_component_order.test]`) +
		hcl("data", "watchfor_status_pages", "all", `depends_on = [watchfor_status_page.test]`)

	var checks []resource.TestCheckFunc
	for _, ds := range []string{byID, bySlug} {
		checks = append(checks,
			resource.TestCheckResourceAttrPair(ds, "id", pageAddr, "id"),
			resource.TestCheckResourceAttrPair(ds, "url", pageAddr, "url"),
			resource.TestCheckResourceAttrPair(ds, "created_at", pageAddr, "created_at"),
			resource.TestCheckResourceAttr(ds, "slug", slug),
			resource.TestCheckResourceAttr(ds, "name", slug),
			resource.TestCheckResourceAttr(ds, "description", "Read by a data source"),
			resource.TestCheckResourceAttr(ds, "theme", "light"),
			resource.TestCheckResourceAttr(ds, "public", "true"),
			resource.TestCheckResourceAttr(ds, "password_protected", "true"),
			resource.TestCheckResourceAttr(ds, "has_logo", "false"),
			resource.TestCheckResourceAttrSet(ds, "updated_at"),
			// In display order: GitHub first.
			resource.TestCheckResourceAttr(ds, "component_ids.#", "2"),
			resource.TestCheckResourceAttrPair(ds, "component_ids.0", "watchfor_status_page_component.github", "id"),
			resource.TestCheckResourceAttrPair(ds, "component_ids.1", "watchfor_status_page_component.api", "id"),
			resource.TestCheckResourceAttr(ds, "components.0.name", "GitHub"),
			resource.TestCheckResourceAttr(ds, "components.0.third_party.service_slug", "github"),
			resource.TestCheckResourceAttr(ds, "components.0.third_party.components.#", "1"),
			resource.TestCheckResourceAttr(ds, "components.0.monitor_tags.#", "0"),
			resource.TestCheckResourceAttr(ds, "components.1.name", "API"),
			resource.TestCheckResourceAttr(ds, "components.1.display_mode", "expanded"),
			resource.TestCheckResourceAttr(ds, "components.1.monitor_tags.#", "1"),
			resource.TestCheckNoResourceAttr(ds, "components.1.third_party.service_slug"),
		)
	}
	checks = append(checks, func(s *terraform.State) error {
		// Other tests create pages at the same time: this one must be in
		// the list, with the same values, and the list sorted by slug.
		rs, err := stateResource(s, all)
		if err != nil {
			return err
		}
		n, _ := strconv.Atoi(rs.Primary.Attributes["status_pages.#"])
		found, previous := false, ""
		for i := range n {
			prefix := fmt.Sprintf("status_pages.%d.", i)
			got := rs.Primary.Attributes[prefix+"slug"]
			if got < previous {
				return fmt.Errorf("status_pages is not sorted by slug: %q after %q", got, previous)
			}
			previous = got
			if got != slug {
				continue
			}
			found = true
			if rs.Primary.Attributes[prefix+"theme"] != "light" || rs.Primary.Attributes[prefix+"password_protected"] != "true" ||
				rs.Primary.Attributes[prefix+"id"] != rs.Primary.Attributes[fmt.Sprintf("ids.%d", i)] {
				return fmt.Errorf("status_pages.%d = %v", i, rs.Primary.Attributes)
			}
		}
		if !found {
			return fmt.Errorf("the list of %d status pages does not have %s", n, slug)
		}
		return nil
	})

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStatusPagesDestroyed(t),
		// The steps that fail come first: the test ends with a configuration
		// that can be destroyed.
		Steps: []resource.TestStep{
			{
				Config:      hcl("data", "watchfor_status_page", "missing", `slug = `+quote(slug+"-none")),
				ExpectError: errorWith("Status page not found", "no status page with the slug"),
			},
			{
				Config:      hcl("data", "watchfor_status_page", "missing", `id = "0b0f4a52-4a4c-4d54-9f43-3f0c2f0e7a11"`),
				ExpectError: errorWith("Status page not found", "no status page with the ID"),
			},
			{
				Config:      hcl("data", "watchfor_status_page", "both", `id = "0b0f4a52-4a4c-4d54-9f43-3f0c2f0e7a11"`, `slug = "acme"`),
				ExpectError: regexp.MustCompile(`Missing Attribute Configuration|Invalid Attribute Combination`),
			},
			{
				Config:      hcl("data", "watchfor_status_page", "neither"),
				ExpectError: regexp.MustCompile(`Missing Attribute Configuration|Invalid Attribute Combination`),
			},
			{Config: config, Check: resource.ComposeAggregateTestCheckFunc(checks...)},
		},
	})
}

// The catalog of external services, filtered, and one service by slug and
// by name with its component names.
func TestAccThirdPartyServiceDataSources(t *testing.T) {
	skipUnlessAcc(t)
	const all, developer, none = "data.watchfor_third_party_services.all", "data.watchfor_third_party_services.developer", "data.watchfor_third_party_services.none"
	const bySlug, byName = "data.watchfor_third_party_service.by_slug", "data.watchfor_third_party_service.by_name"

	count := func(s *terraform.State, address string) (int, error) {
		rs, err := stateResource(s, address)
		if err != nil {
			return 0, err
		}
		return strconv.Atoi(rs.Primary.Attributes["slugs.#"])
	}

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      hcl("data", "watchfor_third_party_service", "missing", `slug = "no-such-service"`),
				ExpectError: errorWith("Third-party service not found", "no service with the slug"),
			},
			{
				Config:      hcl("data", "watchfor_third_party_service", "missing", `name = "No Such Service"`),
				ExpectError: errorWith("Third-party service not found", "no service named"),
			},
			{
				Config:      hcl("data", "watchfor_third_party_service", "both", `slug = "github"`, `name = "GitHub"`),
				ExpectError: regexp.MustCompile(`Missing Attribute Configuration|Invalid Attribute Combination`),
			},
			{
				Config: hcl("data", "watchfor_third_party_services", "all") +
					hcl("data", "watchfor_third_party_services", "developer", `category = "developer"`) +
					hcl("data", "watchfor_third_party_services", "none", `category = "no such category"`) +
					hcl("data", "watchfor_third_party_service", "by_slug", `slug = "github"`) +
					hcl("data", "watchfor_third_party_service", "by_name", `name = "github"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(none, "slugs.#", "0"),
					resource.TestCheckResourceAttr(none, "services.#", "0"),
					resource.TestCheckResourceAttrPair(all, "slugs.0", all, "services.0.slug"),
					resource.TestCheckResourceAttrSet(all, "services.0.name"),
					resource.TestCheckResourceAttrSet(all, "services.0.status_page_url"),
					func(s *terraform.State) error {
						nAll, err := count(s, all)
						if err != nil {
							return err
						}
						nDeveloper, _ := count(s, developer)
						if nDeveloper == 0 || nDeveloper >= nAll {
							return fmt.Errorf("all = %d, developer = %d", nAll, nDeveloper)
						}
						rs, _ := stateResource(s, developer)
						hasGitHub := false
						for i := range nDeveloper {
							if got := rs.Primary.Attributes[fmt.Sprintf("services.%d.category", i)]; got != "Developer" {
								return fmt.Errorf("the developer filter returned a service of category %q", got)
							}
							hasGitHub = hasGitHub || rs.Primary.Attributes[fmt.Sprintf("slugs.%d", i)] == "github"
						}
						if !hasGitHub {
							return fmt.Errorf("github is not among the developer services")
						}
						return nil
					},
					resource.TestCheckResourceAttr(bySlug, "name", "GitHub"),
					resource.TestCheckResourceAttr(bySlug, "category", "Developer"),
					resource.TestMatchResourceAttr(bySlug, "status_page_url", regexp.MustCompile(`^https://`)),
					resource.TestCheckResourceAttrSet(bySlug, "components.#"),
					// A name finds the same service, whatever its case.
					resource.TestCheckResourceAttr(byName, "slug", "github"),
					resource.TestCheckResourceAttr(byName, "name", "GitHub"),
					resource.TestCheckResourceAttrPair(byName, "components.#", bySlug, "components.#"),
				),
			},
		},
	})
}
