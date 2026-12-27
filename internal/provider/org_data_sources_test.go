package provider_test

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
)

// The three ways to find one contact group, and the list of all of them.
func TestAccContactGroupDataSources(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	const byDefault, byName, byID, all = "data.watchfor_contact_group.default", "data.watchfor_contact_group.by_name",
		"data.watchfor_contact_group.by_id", "data.watchfor_contact_groups.all"

	config := groupContactsHCL(name) + groupHCL(
		`name        = `+quote(name),
		`description = "Data source test"`,
		`contact_ids = [watchfor_contact.a.id, watchfor_contact.b.id]`,
	) + `
data "watchfor_contact_group" "default" {
  default = true
}

data "watchfor_contact_group" "by_name" {
  name       = ` + quote(name) + `
  depends_on = [watchfor_contact_group.test]
}

data "watchfor_contact_group" "by_id" {
  id = watchfor_contact_group.test.id
}

data "watchfor_contact_groups" "all" {
  depends_on = [watchfor_contact_group.test]
}
`
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			testAccCheckContactGroupsDestroyed(t),
			testAccCheckContactsDestroyed(t),
		),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(byDefault, "is_default", "true"),
					resource.TestCheckResourceAttrSet(byDefault, "id"),
					resource.TestCheckResourceAttrSet(byDefault, "name"),
					resource.TestCheckResourceAttrSet(byDefault, "member_count"),

					resource.TestCheckResourceAttrPair(byName, "id", groupAddr, "id"),
					resource.TestCheckResourceAttr(byName, "description", "Data source test"),
					resource.TestCheckResourceAttr(byName, "is_default", "false"),
					resource.TestCheckResourceAttr(byName, "member_count", "2"),
					resource.TestCheckResourceAttr(byName, "contact_ids.#", "2"),
					// Sorted by name: "<name> a" before "<name> b".
					resource.TestCheckResourceAttr(byName, "members.0.name", name+" a"),
					resource.TestCheckResourceAttr(byName, "members.0.email", testEmail(name+"-a")),
					resource.TestCheckResourceAttrPair(byName, "members.1.id", "watchfor_contact.b", "id"),

					resource.TestCheckResourceAttr(byID, "name", name),
					resource.TestCheckResourceAttr(byID, "member_count", "2"),

					resource.TestCheckTypeSetElemNestedAttrs(all, "groups.*", map[string]string{"name": name, "is_default": "false", "member_count": "2"}),
					resource.TestCheckTypeSetElemNestedAttrs(all, "groups.*", map[string]string{"is_default": "true"}),
					func(s *terraform.State) error {
						ids, err := stateAttr(s, all, "ids.#")
						if err != nil {
							return err
						}
						groups, _ := stateAttr(s, all, "groups.#")
						if n, _ := strconv.Atoi(ids); n < 2 || ids != groups {
							return fmt.Errorf("ids.# = %s, groups.# = %s; want the same number, at least 2", ids, groups)
						}
						return nil
					},
				),
			},
		},
	})
}

// What the single-group data source refuses. A separate test: these
// configurations cannot be planned, and the test framework destroys with
// the configuration of the last step.
func TestAccContactGroupDataSource_errors(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      `data "watchfor_contact_group" "missing" { name = ` + quote(name+" nobody") + ` }`,
				ExpectError: regexp.MustCompile(`(?s)Contact group not found.*no contact group named`),
			},
			{
				Config:      `data "watchfor_contact_group" "missing" { id = "0b0f4a52-4a4c-4d54-9f43-3f0c2f0e7a11" }`,
				ExpectError: regexp.MustCompile(`(?s)Contact group not found.*0b0f4a52`),
			},
			{
				Config:      `data "watchfor_contact_group" "none" {}`,
				ExpectError: regexp.MustCompile(`(?s)Missing Attribute Configuration.*Exactly one of these attributes must be configured`),
			},
			{
				Config:      "data \"watchfor_contact_group\" \"two\" {\n  name    = \"x\"\n  default = true\n}",
				ExpectError: regexp.MustCompile(`Invalid Attribute Combination`),
			},
			{
				Config:      `data "watchfor_contact_group" "no" { default = false }`,
				ExpectError: regexp.MustCompile("`default = false` selects nothing"),
			},
			{
				Config:      `data "watchfor_hosts" "bad" { status = "up" }`,
				ExpectError: regexp.MustCompile(`Invalid Attribute Value Match`),
			},
		},
	})
}

// The plan's limits and usage, and a precondition written with them.
func TestAccPlanDataSource(t *testing.T) {
	skipUnlessAcc(t)
	const plan = "data.watchfor_plan.current"
	contacts := func(needed int) string {
		return fmt.Sprintf(`
data "watchfor_plan" "current" {}

locals {
  limit = data.watchfor_plan.current.limits.max_contacts
  free  = local.limit == -1 ? 1000000 : local.limit - data.watchfor_plan.current.usage.contacts
}

resource "terraform_data" "guard" {
  lifecycle {
    precondition {
      condition     = local.free >= %d
      error_message = "The plan has room for ${local.free} more contacts."
    }
  }
}
`, needed)
	}
	positive := regexp.MustCompile(`^[1-9][0-9]*$`)
	number := regexp.MustCompile(`^-?[0-9]+$`)

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: contacts(1),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(plan, "name"),
					resource.TestMatchResourceAttr(plan, "limits.max_monitors", number),
					resource.TestMatchResourceAttr(plan, "limits.max_contacts", number),
					resource.TestMatchResourceAttr(plan, "limits.max_maintenance_windows", number),
					resource.TestMatchResourceAttr(plan, "limits.max_hosts", number),
					resource.TestMatchResourceAttr(plan, "limits.min_interval_seconds", positive),
					resource.TestMatchResourceAttr(plan, "limits.api_requests_per_minute", positive),
					resource.TestMatchResourceAttr(plan, "limits.allow_postmortems", regexp.MustCompile(`^(true|false)$`)),
					resource.TestMatchResourceAttr(plan, "limits.allowed_strategies.#", positive),
					resource.TestMatchResourceAttr(plan, "limits.min_interval_seconds_by_type.http", positive),
					// Every organization has its owner as a contact, a
					// default contact group and a member.
					resource.TestMatchResourceAttr(plan, "usage.contacts", positive),
					resource.TestMatchResourceAttr(plan, "usage.contact_groups", positive),
					resource.TestMatchResourceAttr(plan, "usage.members", positive),
					resource.TestMatchResourceAttr(plan, "limits.max_homes", number),
					resource.TestMatchResourceAttr(plan, "limits.max_sandbox_groups", number),
					resource.TestMatchResourceAttr(plan, "limits.max_running_sandboxes", number),
					resource.TestMatchResourceAttr(plan, "limits.sandbox_report_interval_seconds", positive),
					resource.TestMatchResourceAttr(plan, "limits.sandbox_keep_days", positive),
					resource.TestMatchResourceAttr(plan, "limits.allow_city_selection", regexp.MustCompile(`^(true|false)$`)),
					resource.TestMatchResourceAttr(plan, "usage.sandbox_groups", number),
					resource.TestMatchResourceAttr(plan, "usage.running_sandboxes", number),
					resource.TestMatchResourceAttr(plan, "ai_agent.enabled", regexp.MustCompile(`^(true|false)$`)),
					resource.TestMatchResourceAttr(plan, "ai_agent.credits_left", number),
					resource.TestMatchResourceAttr(plan, "ai_agent.plan_credits", number),
					resource.TestMatchResourceAttr(plan, "usage.monitors", number),
					resource.TestMatchResourceAttr(plan, "usage.hosts", number),
				),
			},
			{
				// More than any plan has: the plan stops before an apply.
				Config:      contacts(2000000),
				ExpectError: regexp.MustCompile(`The plan has room for`),
			},
		},
	})
}

func TestAccOrganizationDataSource(t *testing.T) {
	skipUnlessAcc(t)
	me, err := acctest.Client(t).Me(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	const org = "data.watchfor_organization.current"
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: `data "watchfor_organization" "current" {}`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(org, "id", me.Organization.ID),
				resource.TestCheckResourceAttr(org, "name", me.Organization.Name),
				resource.TestCheckResourceAttr(org, "slug", me.Organization.Slug),
				resource.TestCheckResourceAttr(org, "scope", "write"),
			),
		}},
	})
}

func TestAccHostsDataSource(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	const never, online = "data.watchfor_hosts.never", "data.watchfor_hosts.online"
	config := hostHCL(`name = `+quote(name), `description = "Data source test"`) + `
data "watchfor_hosts" "never" {
  status     = "never"
  depends_on = [watchfor_host.test]
}

data "watchfor_hosts" "online" {
  status     = "online"
  depends_on = [watchfor_host.test]
}
`
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckHostsDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					// No agent runs for a test host: it has never reported.
					resource.TestCheckTypeSetElemNestedAttrs(never, "hosts.*", map[string]string{
						"name":        name,
						"description": "Data source test",
						"status":      "never",
						"tags.#":      "0",
					}),
					resource.TestCheckTypeSetElemAttrPair(never, "ids.*", hostAddr, "id"),
					resource.TestCheckTypeSetElemAttrPair(never, "hosts.*.monitor_id", hostAddr, "monitor_id"),
					func(s *terraform.State) error {
						rs := s.RootModule().Resources[online]
						for k, v := range rs.Primary.Attributes {
							if v == name {
								return fmt.Errorf("%s lists the test host as online (%s)", online, k)
							}
						}
						// The token must never come out of a data source.
						token, err := stateAttr(s, hostAddr, "token")
						if err != nil {
							return err
						}
						for k, v := range s.RootModule().Resources[never].Primary.Attributes {
							if v == token {
								return fmt.Errorf("%s exposes the host token in %s", never, k)
							}
						}
						return nil
					},
				),
			},
		},
	})
}
