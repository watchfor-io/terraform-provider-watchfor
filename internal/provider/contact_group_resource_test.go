package provider_test

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

const groupAddr = "watchfor_contact_group.test"

func init() {
	resource.AddTestSweepers("watchfor_contact_group", &resource.Sweeper{
		Name: "watchfor_contact_group",
		F:    sweepContactGroups,
	})
}

// sweepContactGroups deletes the test groups even where a leftover monitor
// still uses them. The default group is never a test group.
func sweepContactGroups(_ string) error {
	c, err := acctest.SweepClient()
	if err != nil {
		return err
	}
	ctx := context.Background()
	groups, err := c.ListContactGroups(ctx)
	if err != nil {
		return fmt.Errorf("listing contact groups: %w", err)
	}
	var failed []string
	for _, g := range groups {
		if g.IsDefault || !strings.HasPrefix(g.Name, acctest.NamePrefix) || !acctest.Sweepable(g.CreatedAt) {
			continue
		}
		if err := c.DeleteContactGroup(ctx, g.ID, true); err != nil {
			failed = append(failed, fmt.Sprintf("%s (%s): %v", g.Name, g.ID, err))
		}
	}
	return sweepFailures("contact groups", failed)
}

func groupHCL(lines ...string) string {
	return resourceHCL("watchfor_contact_group", "test", lines...)
}

// groupContactsHCL is two contacts, `a` and `b`, for group tests.
func groupContactsHCL(name string) string {
	return contactHCL("a", `name = `+quote(name+" a"), `email = `+quote(testEmail(name+"-a"))) +
		contactHCL("b", `name = `+quote(name+" b"), `email = `+quote(testEmail(name+"-b")))
}

// testAccCheckGroup runs check against the group as the API has it.
func testAccCheckGroup(t *testing.T, address string, check func(g *client.ContactGroup) error) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		id, err := stateID(s, address)
		if err != nil {
			return err
		}
		group, err := acctest.Client(t).GetContactGroup(context.Background(), id)
		if err != nil {
			return err
		}
		return check(group)
	}
}

// The life of one group: create with a member, import, update in place
// (rename, description removed, a second member), members changed outside
// Terraform and put back, `contact_ids` removed (the group is emptied),
// deleted outside Terraform and recreated.
func TestAccContactGroup_lifecycle(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	contacts := groupContactsHCL(name)
	var id, contactA string

	created := contacts + groupHCL(
		`name        = `+quote(name),
		`description = "Who is paged at night"`,
		`contact_ids = [watchfor_contact.a.id]`,
	)
	updated := contacts + groupHCL(
		`name        = `+quote(name+" b"),
		`contact_ids = [watchfor_contact.a.id, watchfor_contact.b.id]`,
	)
	emptied := contacts + groupHCL(`name = `+quote(name+" b"))

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			testAccCheckContactGroupsDestroyed(t),
			testAccCheckContactsDestroyed(t),
		),
		Steps: []resource.TestStep{
			{
				Config: created,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(groupAddr, "name", name),
					resource.TestCheckResourceAttr(groupAddr, "description", "Who is paged at night"),
					resource.TestCheckResourceAttr(groupAddr, "contact_ids.#", "1"),
					resource.TestCheckResourceAttr(groupAddr, "force_destroy", "false"),
					resource.TestCheckResourceAttr(groupAddr, "is_default", "false"),
					rememberID(groupAddr, &id),
					rememberID("watchfor_contact.a", &contactA),
					testAccCheckGroup(t, groupAddr, func(g *client.ContactGroup) error {
						if g.Name != name || g.IsDefault || len(g.Members) != 1 || g.Members[0].ID != contactA {
							return fmt.Errorf("API group = %+v", g)
						}
						return nil
					}),
				),
			},
			{
				ResourceName:      groupAddr,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				// An import block with the same configuration is a no-op.
				ResourceName:    groupAddr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
			},
			{
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(groupAddr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					checkSameID(groupAddr, &id),
					resource.TestCheckNoResourceAttr(groupAddr, "description"),
					resource.TestCheckResourceAttr(groupAddr, "contact_ids.#", "2"),
					testAccCheckGroup(t, groupAddr, func(g *client.ContactGroup) error {
						if g.Name != name+" b" || g.Description != nil || len(g.Members) != 2 {
							return fmt.Errorf("API group = %+v", g)
						}
						return nil
					}),
				),
			},
			{
				// Drift: someone takes a contact out of the group and
				// renames it. The group owns its member list.
				PreConfig: func() {
					_, err := acctest.Client(t).UpdateContactGroup(context.Background(), id, client.ContactGroupUpdate{
						Name:       client.Value(name + " drifted"),
						ContactIDs: client.Value([]string{contactA}),
					})
					if err != nil {
						t.Fatalf("changing the group outside Terraform: %v", err)
					}
				},
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(groupAddr, plancheck.ResourceActionUpdate)},
				},
				Check: testAccCheckGroup(t, groupAddr, func(g *client.ContactGroup) error {
					if g.Name != name+" b" || len(g.Members) != 2 {
						return fmt.Errorf("drift was not repaired: %+v", g)
					}
					return nil
				}),
			},
			{
				// Without contact_ids the group has no members.
				Config: emptied,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(groupAddr, "contact_ids"),
					testAccCheckGroup(t, groupAddr, func(g *client.ContactGroup) error {
						if len(g.Members) != 0 {
							return fmt.Errorf("the group still has %d members", len(g.Members))
						}
						return nil
					}),
				),
			},
			{
				// Deleted outside Terraform: created again.
				PreConfig: func() {
					if err := acctest.Client(t).DeleteContactGroup(context.Background(), id, false); err != nil {
						t.Fatalf("deleting the group outside Terraform: %v", err)
					}
				},
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(groupAddr, plancheck.ResourceActionCreate)},
				},
				Check: resource.TestCheckResourceAttr(groupAddr, "contact_ids.#", "2"),
			},
		},
	})
}

// A group that a monitor notifies cannot be deleted, unless force_destroy
// says so. The monitor is created outside Terraform: inside one
// configuration Terraform would change the monitor first.
func TestAccContactGroup_forceDestroy(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	other := contactHCL("keep", `name = `+quote(name+" keep"), `email = `+quote(testEmail(name+"-keep")))
	var groupID, monitorID string

	t.Cleanup(func() {
		if monitorID != "" {
			if err := acctest.Client(t).DeleteMonitor(context.Background(), monitorID); err != nil {
				t.Errorf("deleting monitor %s: %v", monitorID, err)
			}
		}
	})
	usedBy := func() []string {
		m, err := acctest.Client(t).GetMonitor(context.Background(), monitorID)
		if err != nil {
			t.Fatalf("reading the monitor: %v", err)
		}
		cfg, err := decodeConfig(m)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		if list, ok := cfg["notificationGroupIds"].([]any); ok {
			for _, v := range list {
				if s, ok := v.(string); ok {
					ids = append(ids, s)
				}
			}
		}
		return ids
	}

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			testAccCheckContactGroupsDestroyed(t),
			testAccCheckContactsDestroyed(t),
		),
		Steps: []resource.TestStep{
			{
				Config: other + groupHCL(`name = `+quote(name)),
				Check:  rememberID(groupAddr, &groupID),
			},
			{
				PreConfig: func() {
					m, err := acctest.Client(t).CreateMonitor(context.Background(), client.MonitorCreate{
						Name:   name,
						Type:   "heartbeat",
						Config: map[string]any{"periodSeconds": 3600, "notificationGroupIds": []string{groupID}},
					}, client.NewIdempotencyKey())
					if err != nil {
						t.Fatalf("creating a monitor that uses the group: %v", err)
					}
					monitorID = m.ID
				},
				// The group is removed from the configuration.
				Config:      other,
				ExpectError: regexp.MustCompile(`(?s)The contact group is still in use.*force_destroy = true`),
			},
			{
				// force_destroy lives in the state: this changes nothing in
				// the API.
				Config: other + groupHCL(`name = `+quote(name), `force_destroy = true`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(groupAddr, plancheck.ResourceActionUpdate)},
				},
				Check: func(*terraform.State) error {
					if !slices.Contains(usedBy(), groupID) {
						return fmt.Errorf("the monitor no longer uses the group before it was destroyed")
					}
					return nil
				},
			},
			{
				Config: other,
				Check: func(*terraform.State) error {
					if _, err := acctest.Client(t).GetContactGroup(context.Background(), groupID); !client.IsNotFound(err) {
						return stillExists("the group", err)
					}
					if slices.Contains(usedBy(), groupID) {
						return fmt.Errorf("the monitor still refers to the deleted group")
					}
					return nil
				},
			},
		},
	})
}

func TestAccContactGroup_validation(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	cases := []struct {
		config string
		want   string
	}{
		{groupHCL(`name = ""`), `Invalid Attribute Value Length`},
		{groupHCL(`name = `+quote(name), `description = ""`), `Invalid Attribute Value Length`},
		{groupHCL(`name = `+quote(name), `contact_ids = ["jane"]`), `must be a UUID`},
	}
	var steps []resource.TestStep
	for _, tc := range cases {
		steps = append(steps, resource.TestStep{Config: tc.config, PlanOnly: true, ExpectError: regexp.MustCompile(tc.want)})
	}
	steps = append(steps,
		// A contact that does not exist: the API names it.
		resource.TestStep{
			Config:      groupHCL(`name = `+quote(name), `contact_ids = ["0b0f4a52-4a4c-4d54-9f43-3f0c2f0e7a11"]`),
			ExpectError: regexp.MustCompile(`Could not create the contact group(?s).*400.*0b0f4a52`),
		},
		// Names are unique; the error says how to take the group over.
		resource.TestStep{
			Config: groupHCL(`name = `+quote(name)) +
				resourceHCL("watchfor_contact_group", "twin", `name = `+quote(name), `depends_on = [watchfor_contact_group.test]`),
			ExpectError: regexp.MustCompile(`(?s)A contact group with this name exists.*terraform import`),
		},
		resource.TestStep{
			ResourceName:  groupAddr,
			Config:        groupHCL(`name = ` + quote(name)),
			ImportState:   true,
			ImportStateId: "on-call",
			ExpectError:   regexp.MustCompile(`imported by its ID`),
		},
	)
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckContactGroupsDestroyed(t),
		Steps:                    steps,
	})
}
