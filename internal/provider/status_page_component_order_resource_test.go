package provider_test

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// orderConfig renders a page, one component per name (in alphabetical
// order, so that the order of the blocks says nothing), and the order
// resource listing `listed`.
func orderConfig(slug string, components, listed []string) string {
	var b strings.Builder
	b.WriteString(pageHCL(slug))
	for _, name := range components {
		b.WriteString(componentHCL(name, `name = `+quote(name)))
	}
	if len(listed) > 0 {
		refs := make([]string, 0, len(listed))
		for _, name := range listed {
			refs = append(refs, "    watchfor_status_page_component."+name+".id,")
		}
		b.WriteString(hcl("resource", "watchfor_status_page_component_order", "test",
			`status_page_id = watchfor_status_page.test.id`,
			"component_ids = [\n"+strings.Join(refs, "\n")+"\n  ]"))
	}
	return b.String()
}

func noop(names ...string) []plancheck.PlanCheck {
	checks := make([]plancheck.PlanCheck, 0, len(names))
	for _, name := range names {
		checks = append(checks, plancheck.ExpectResourceAction("watchfor_status_page_component."+name, plancheck.ResourceActionNoop))
	}
	return checks
}

// The order of a page: set at creation, imported, changed; a component
// that is added changes nothing but itself and the list; a component that
// is not listed keeps its place and is never drift; a reorder made outside
// Terraform is.
func TestAccStatusPageComponentOrder_lifecycle(t *testing.T) {
	skipUnlessAcc(t)
	slug := acctest.RandomName()
	abc := []string{"a", "b", "c"}
	abcd := []string{"a", "b", "c", "d"}
	var pageID string
	ids := map[string]string{} // component name → ID

	// reorderOutside sets the complete order of the page by component name.
	reorderOutside := func(names ...string) {
		t.Helper()
		order := make([]string, 0, len(names))
		for _, name := range names {
			order = append(order, ids[name])
		}
		if _, err := acctest.Client(t).ReorderStatusPageComponents(context.Background(), pageID, order); err != nil {
			t.Fatalf("reordering outside Terraform: %v", err)
		}
	}
	remember := testAccCheckStatusPage(t, pageAddr, func(p *client.StatusPage) error {
		pageID = p.ID
		for _, c := range p.Components {
			ids[c.Name] = c.ID
		}
		return nil
	})

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStatusPagesDestroyed(t),
		Steps: []resource.TestStep{
			{
				// Three components created at the same time, and their order.
				Config: orderConfig(slug, abc, []string{"c", "a", "b"}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(orderAddr, "component_ids.#", "3"),
					resource.TestCheckResourceAttrPair(orderAddr, "id", pageAddr, "id"),
					resource.TestCheckResourceAttrPair(orderAddr, "component_ids.0", "watchfor_status_page_component.c", "id"),
					testAccCheckComponentOrder(t, "c", "a", "b"),
					remember,
				),
			},
			{
				ResourceName:      orderAddr,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				ResourceName:    orderAddr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
			},
			{
				Config: orderConfig(slug, abc, []string{"b", "c", "a"}),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: append(noop(abc...), plancheck.ExpectResourceAction(orderAddr, plancheck.ResourceActionUpdate)),
				},
				Check: testAccCheckComponentOrder(t, "b", "c", "a"),
			},
			{
				// A component that is not listed: nothing else changes, and
				// it goes where the API puts a new component, last.
				Config: orderConfig(slug, abcd, []string{"b", "c", "a"}),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: append(noop(abc...),
						plancheck.ExpectResourceAction(orderAddr, plancheck.ResourceActionNoop),
						plancheck.ExpectResourceAction("watchfor_status_page_component.d", plancheck.ResourceActionCreate)),
				},
				Check: resource.ComposeAggregateTestCheckFunc(testAccCheckComponentOrder(t, "b", "c", "a", "d"), remember),
			},
			{
				// Listing it in the middle changes the list and nothing else.
				Config: orderConfig(slug, abcd, []string{"b", "d", "c", "a"}),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: append(noop(abcd...), plancheck.ExpectResourceAction(orderAddr, plancheck.ResourceActionUpdate)),
				},
				Check: testAccCheckComponentOrder(t, "b", "d", "c", "a"),
			},
			{
				// Drift: the components are dragged around in the dashboard.
				PreConfig: func() { reorderOutside("a", "c", "d", "b") },
				Config:    orderConfig(slug, abcd, []string{"b", "d", "c", "a"}),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: append(noop(abcd...), plancheck.ExpectResourceAction(orderAddr, plancheck.ResourceActionUpdate)),
				},
				Check: testAccCheckComponentOrder(t, "b", "d", "c", "a"),
			},
			{
				// A component added in the dashboard, anywhere on the page,
				// is not drift.
				PreConfig: func() {
					x, err := acctest.Client(t).CreateStatusPageComponent(context.Background(), pageID,
						client.StatusPageComponentCreate{Name: "x"}, client.NewIdempotencyKey())
					if err != nil {
						t.Fatalf("adding a component outside Terraform: %v", err)
					}
					ids["x"] = x.ID
					reorderOutside("b", "x", "d", "c", "a")
				},
				Config: orderConfig(slug, abcd, []string{"b", "d", "c", "a"}),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: testAccCheckComponentOrder(t, "b", "x", "d", "c", "a"),
			},
			{
				// A new order moves the listed components only: the one
				// that is not listed keeps the second place.
				Config: orderConfig(slug, abcd, []string{"a", "c", "d", "b"}),
				Check:  testAccCheckComponentOrder(t, "a", "x", "c", "d", "b"),
			},
			{
				// A component leaves the configuration and the list in one
				// apply.
				Config: orderConfig(slug, []string{"a", "b", "d"}, []string{"d", "a", "b"}),
				Check:  testAccCheckComponentOrder(t, "d", "x", "a", "b"),
			},
			{
				// Destroying the order resource leaves the order as it is.
				Config: orderConfig(slug, []string{"a", "b", "d"}, nil),
				Check:  testAccCheckComponentOrder(t, "d", "x", "a", "b"),
			},
		},
	})
}

func TestAccStatusPageComponentOrder_validation(t *testing.T) {
	skipUnlessAcc(t)
	slug := acctest.RandomName()
	order := func(list string) string {
		return pageHCL(slug) + componentHCL("a", `name = "a"`) +
			hcl("resource", "watchfor_status_page_component_order", "test", `status_page_id = watchfor_status_page.test.id`, `component_ids = `+list)
	}
	otherPage := hcl("resource", "watchfor_status_page", "other", `slug = `+quote(slug+"-b"), `name = "Other page"`) +
		hcl("resource", "watchfor_status_page_component", "foreign", `status_page_id = watchfor_status_page.other.id`, `name = "foreign"`)

	steps := []resource.TestStep{
		{Config: order(`[]`), PlanOnly: true, ExpectError: regexp.MustCompile(`Invalid Attribute Value`)},
		{Config: order(`["not-an-id"]`), PlanOnly: true, ExpectError: regexp.MustCompile(`must be a UUID`)},
		{
			Config:      order(`["0b0f4a52-4a4c-4d54-9f43-3f0c2f0e7a11", "0b0f4a52-4a4c-4d54-9f43-3f0c2f0e7a11"]`),
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(`(?i)duplicate`),
		},
		{
			// A component of another page cannot be ordered here.
			Config:      otherPage + order(`[watchfor_status_page_component.a.id, watchfor_status_page_component.foreign.id]`),
			ExpectError: errorWith("Not components of this status page", "has no component with these IDs"),
		},
		{
			ResourceName:  orderAddr,
			Config:        order(`[watchfor_status_page_component.a.id]`),
			ImportState:   true,
			ImportStateId: slug,
			ExpectError:   errorWith("imported by the ID of the status page"),
		},
	}
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStatusPagesDestroyed(t),
		Steps:                    steps,
	})
}

// Two pages in one configuration: each order resource reads and writes only
// its own page, also when both run at the same time.
func TestAccStatusPageComponentOrder_twoPagesAtOnce(t *testing.T) {
	skipUnlessAcc(t)
	slug := acctest.RandomName()
	page := func(name string) string {
		return hcl("resource", "watchfor_status_page", name, `slug = `+quote(slug+"-"+name), `name = `+quote(name)) +
			hcl("resource", "watchfor_status_page_component", name+"_1", `status_page_id = watchfor_status_page.`+name+`.id`, `name = "one"`) +
			hcl("resource", "watchfor_status_page_component", name+"_2", `status_page_id = watchfor_status_page.`+name+`.id`, `name = "two"`) +
			hcl("resource", "watchfor_status_page_component_order", name, `status_page_id = watchfor_status_page.`+name+`.id`,
				fmt.Sprintf("component_ids = [watchfor_status_page_component.%[1]s_2.id, watchfor_status_page_component.%[1]s_1.id]", name))
	}
	check := func(name string) resource.TestCheckFunc {
		return testAccCheckStatusPage(t, "watchfor_status_page."+name, func(p *client.StatusPage) error {
			if len(p.Components) != 2 || p.Components[0].Name != "two" || p.Components[1].Name != "one" {
				return fmt.Errorf("page %s shows %+v", name, p.Components)
			}
			return nil
		})
	}
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStatusPagesDestroyed(t),
		Steps: []resource.TestStep{{
			Config: page("x") + page("y"),
			Check:  resource.ComposeAggregateTestCheckFunc(check("x"), check("y")),
		}},
	})
}
