package provider_test

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// A component backed by monitors, by ID and by tag: create, import, update
// in place (including lists that leave the configuration, which must be
// emptied on the server), drift, deleted outside Terraform, and destroy
// while the page stays.
func TestAccStatusPageComponent_lifecycle(t *testing.T) {
	skipUnlessAcc(t)
	slug := acctest.RandomName()
	tag := "tfacc:" + slug[len(acctest.NamePrefix):]
	base := pageHCL(slug) + ruleMonitorHCL(t, slug, `tags = [`+quote(tag)+`]`)
	var pageID, componentID string

	created := base + componentHCL("test",
		`name         = "API"`,
		`description  = "Public REST API"`,
		`display_mode = "expanded"`,
		`monitor_ids  = [watchfor_http_monitor.test.id]`,
		`monitor_tags = [`+quote(tag)+`, "tfacc:unused"]`,
	)
	updated := base + componentHCL("test",
		`name         = "API and webhooks"`,
		`display_mode = "collapsible_group"`,
		`public_cause = "cause"`,
		`monitor_tags = [`+quote(tag)+`]`,
	)

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStatusPagesDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config: created,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(componentAddr, "name", "API"),
					resource.TestCheckResourceAttr(componentAddr, "display_mode", "expanded"),
					resource.TestCheckResourceAttr(componentAddr, "monitor_ids.#", "1"),
					resource.TestCheckResourceAttr(componentAddr, "monitor_tags.#", "2"),
					resource.TestCheckResourceAttrPair(componentAddr, "status_page_id", pageAddr, "id"),
					// Left to the server.
					resource.TestCheckResourceAttr(componentAddr, "public_cause", "hidden"),
					resource.TestCheckResourceAttr(componentAddr, "game_details", "hidden"),
					resource.TestCheckNoResourceAttr(componentAddr, "third_party"),
					idInto(pageAddr, &pageID),
					idInto(componentAddr, &componentID),
					testAccCheckComponent(t, componentAddr, func(c *client.StatusPageComponent) error {
						if c.Name != "API" || c.Description == nil || *c.Description != "Public REST API" || c.DisplayMode != "expanded" ||
							len(c.MonitorIDs) != 1 || len(c.MonitorTags) != 2 || c.ThirdParty != nil {
							return fmt.Errorf("API component = %+v", c)
						}
						return nil
					}),
				),
			},
			{
				ResourceName:      componentAddr,
				ImportState:       true,
				ImportStateIdFunc: childImportID(componentAddr),
				ImportStateVerify: true,
			},
			{
				// An import block with the same configuration is a no-op.
				ResourceName:      componentAddr,
				ImportState:       true,
				ImportStateKind:   resource.ImportBlockWithID,
				ImportStateIdFunc: childImportID(componentAddr),
			},
			{
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(componentAddr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(componentAddr, "description"),
					resource.TestCheckNoResourceAttr(componentAddr, "monitor_ids"),
					resource.TestCheckResourceAttr(componentAddr, "monitor_tags.#", "1"),
					testAccCheckComponent(t, componentAddr, func(c *client.StatusPageComponent) error {
						if c.ID != componentID {
							return fmt.Errorf("the component was replaced by an in-place change")
						}
						if c.Name != "API and webhooks" || (c.Description != nil && *c.Description != "") || c.DisplayMode != "collapsible_group" ||
							c.PublicCause != "cause" || len(c.MonitorIDs) != 0 || !slices.Equal(c.MonitorTags, []string{tag}) {
							return fmt.Errorf("API component = %+v", c)
						}
						return nil
					}),
				),
			},
			{
				// Drift: the component is edited in the dashboard.
				PreConfig: func() {
					_, err := acctest.Client(t).UpdateStatusPageComponent(context.Background(), pageID, componentID, client.StatusPageComponentUpdate{
						Name:        client.Value("Renamed in the dashboard"),
						DisplayMode: client.Value("rolled_up"),
						MonitorTags: client.Value([]string{"tfacc:other"}),
					})
					if err != nil {
						t.Fatalf("changing the component outside Terraform: %v", err)
					}
				},
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(componentAddr, plancheck.ResourceActionUpdate)},
				},
				Check: testAccCheckComponent(t, componentAddr, func(c *client.StatusPageComponent) error {
					if c.Name != "API and webhooks" || c.DisplayMode != "collapsible_group" || !slices.Equal(c.MonitorTags, []string{tag}) {
						return fmt.Errorf("drift was not repaired: %+v", c)
					}
					return nil
				}),
			},
			{
				// Deleted outside Terraform: created again.
				PreConfig: func() {
					if err := acctest.Client(t).DeleteStatusPageComponent(context.Background(), pageID, componentID); err != nil {
						t.Fatalf("deleting the component outside Terraform: %v", err)
					}
				},
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(componentAddr, plancheck.ResourceActionCreate),
						plancheck.ExpectResourceAction(pageAddr, plancheck.ResourceActionNoop),
					},
				},
				Check: resource.TestCheckResourceAttr(componentAddr, "name", "API and webhooks"),
			},
			{
				// Removing the resource removes the component; the page stays.
				Config: base,
				Check: testAccCheckStatusPage(t, pageAddr, func(p *client.StatusPage) error {
					if len(p.Components) != 0 {
						return fmt.Errorf("the page still has %d components", len(p.Components))
					}
					return nil
				}),
			},
		},
	})
}

// A component that mirrors an external service: the whole service, some of
// its components, another service, and the change to monitors and back.
func TestAccStatusPageComponent_thirdParty(t *testing.T) {
	skipUnlessAcc(t)
	slug := acctest.RandomName()
	page := pageHCL(slug)
	thirdParty := func(want *client.StatusPageThirdParty, tags ...string) resource.TestCheckFunc {
		return testAccCheckComponent(t, componentAddr, func(c *client.StatusPageComponent) error {
			switch {
			case want == nil && c.ThirdParty != nil:
				return fmt.Errorf("the component still mirrors %+v", c.ThirdParty)
			case want != nil && (c.ThirdParty == nil || c.ThirdParty.ServiceSlug != want.ServiceSlug):
				return fmt.Errorf("API third_party = %+v, want %+v", c.ThirdParty, want)
			case want != nil:
				got := slices.Sorted(slices.Values(c.ThirdParty.Components))
				if !slices.Equal(got, want.Components) {
					return fmt.Errorf("API third_party.components = %v, want %v", got, want.Components)
				}
			}
			if !slices.Equal(c.MonitorTags, tags) && (len(c.MonitorTags) != 0 || len(tags) != 0) {
				return fmt.Errorf("API monitor_tags = %v, want %v", c.MonitorTags, tags)
			}
			return nil
		})
	}

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStatusPagesDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config: page + componentHCL("test", `name = "GitHub"`, `third_party { service_slug = "github" }`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(componentAddr, "third_party.service_slug", "github"),
					resource.TestCheckNoResourceAttr(componentAddr, "third_party.components"),
					resource.TestCheckNoResourceAttr(componentAddr, "monitor_ids"),
					thirdParty(&client.StatusPageThirdParty{ServiceSlug: "github"}),
				),
			},
			{
				Config: page + componentHCL("test", `name = "GitHub"`,
					"third_party {\n    service_slug = \"github\"\n    components   = [\"Git Operations\", \"API Requests\"]\n  }"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(componentAddr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(componentAddr, "third_party.components.#", "2"),
					thirdParty(&client.StatusPageThirdParty{ServiceSlug: "github", Components: []string{"API Requests", "Git Operations"}}),
				),
			},
			{
				ResourceName:      componentAddr,
				ImportState:       true,
				ImportStateIdFunc: childImportID(componentAddr),
				ImportStateVerify: true,
			},
			{
				// Another service, and its overall status again.
				Config: page + componentHCL("test", `name = "Cloudflare"`, `third_party { service_slug = "cloudflare" }`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(componentAddr, plancheck.ResourceActionUpdate)},
				},
				Check: thirdParty(&client.StatusPageThirdParty{ServiceSlug: "cloudflare"}),
			},
			{
				// With component names again, so that the next step has
				// something the API would keep behind the scenes.
				Config: page + componentHCL("test", `name = "Cloudflare"`,
					"third_party {\n    service_slug = \"cloudflare\"\n    components   = [\"CDN/Cache\"]\n  }"),
				Check: thirdParty(&client.StatusPageThirdParty{ServiceSlug: "cloudflare", Components: []string{"CDN/Cache"}}),
			},
			{
				// From a service to monitors.
				Config: page + componentHCL("test", `name = "Edge"`, `monitor_tags = ["tfacc:edge"]`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(componentAddr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(componentAddr, "third_party"),
					thirdParty(nil, "tfacc:edge"),
				),
			},
			{
				// And back: the names of the earlier service must not
				// return with the new one.
				Config: page + componentHCL("test", `name = "GitHub"`, `third_party { service_slug = "github" }`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(componentAddr, "monitor_tags"),
					thirdParty(&client.StatusPageThirdParty{ServiceSlug: "github"}),
				),
			},
		},
	})
}

func TestAccStatusPageComponent_validation(t *testing.T) {
	skipUnlessAcc(t)
	page := pageHCL(acctest.RandomName())
	component := func(lines ...string) string {
		return page + componentHCL("test", append([]string{`name = "c"`}, lines...)...)
	}
	cases := []struct {
		config string
		want   string
	}{
		{component(`third_party { service_slug = "github" }`, `monitor_tags = ["prod"]`), `Invalid Attribute Combination`},
		{component(`third_party { service_slug = "github" }`, `monitor_ids = []`), `Invalid Attribute Combination`},
		{component("third_party {\n    service_slug = \"github\"\n    components   = []\n  }"), `Invalid Attribute Value`},
		// A block: a misspelled argument is an error, not a silently ignored name.
		{component("third_party {\n    service_slug = \"github\"\n    componets    = [\"Actions\"]\n  }"), `Unsupported argument`},
		{component(`third_party {}`), `service_slug`},
		{component(`monitor_tags = ["Prod"]`), `as\s+tags\s+of\s+monitors\s+are`},
		{component(`monitor_ids = ["m-1"]`), `must be a UUID`},
		{component(`display_mode = "tabs"`), `Invalid Attribute Value Match`},
		{component(`public_cause = "everything"`), `Invalid Attribute Value Match`},
		{component(`game_details = "all"`), `Invalid Attribute Value Match`},
		{component(`description = ""`), `Invalid Attribute Value Length`},
		{hcl("resource", "watchfor_status_page_component", "test", `status_page_id = "acme"`, `name = "c"`), `must be a UUID`},
	}
	var steps []resource.TestStep
	for _, tc := range cases {
		steps = append(steps, resource.TestStep{Config: tc.config, PlanOnly: true, ExpectError: regexp.MustCompile(tc.want)})
	}
	// What only the API can judge comes back with its own message.
	steps = append(steps,
		resource.TestStep{
			Config:      component(`third_party { service_slug = "no-such-service" }`),
			ExpectError: errorWith("Could not create the status page component", "400", "unknown service"),
		},
		resource.TestStep{
			Config:      component(`monitor_ids = ["0b0f4a52-4a4c-4d54-9f43-3f0c2f0e7a11"]`),
			ExpectError: errorWith("Could not create the status page component", "400", "unknown monitor"),
		},
		resource.TestStep{
			ResourceName:  componentAddr,
			Config:        component(),
			ImportState:   true,
			ImportStateId: "0b0f4a52-4a4c-4d54-9f43-3f0c2f0e7a11",
			ExpectError:   regexp.MustCompile(`<status_page_id>/<component_id>`),
		},
	)
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStatusPagesDestroyed(t),
		Steps:                    steps,
	})
}
