package provider_test

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

const contactAddr = "watchfor_contact.test"

func init() {
	resource.AddTestSweepers("watchfor_contact", &resource.Sweeper{
		Name: "watchfor_contact",
		F:    sweepContacts,
		// Groups first: a group is then never left with half its members.
		Dependencies: []string{"watchfor_contact_group"},
	})
}

func sweepContacts(_ string) error {
	c, err := acctest.SweepClient()
	if err != nil {
		return err
	}
	ctx := context.Background()
	contacts, err := c.ListContacts(ctx)
	if err != nil {
		return fmt.Errorf("listing contacts: %w", err)
	}
	var failed []string
	for _, contact := range contacts {
		if !strings.HasPrefix(contact.Name, acctest.NamePrefix) || !acctest.Sweepable(contact.CreatedAt) {
			continue
		}
		if err := c.DeleteContact(ctx, contact.ID); err != nil {
			failed = append(failed, fmt.Sprintf("%s (%s): %v", contact.Name, contact.ID, err))
		}
	}
	return sweepFailures("contacts", failed)
}

func contactHCL(label string, lines ...string) string {
	return resourceHCL("watchfor_contact", label, lines...)
}

// testAccCheckContact runs check against the contact as the API has it.
func testAccCheckContact(t *testing.T, address string, check func(c *client.Contact) error) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		id, err := stateID(s, address)
		if err != nil {
			return err
		}
		contact, err := acctest.Client(t).GetContact(context.Background(), id)
		if err != nil {
			return err
		}
		return check(contact)
	}
}

// The life of one contact: create, import, update in place (including
// removing the phone number), drift repaired, deleted outside Terraform
// and recreated.
func TestAccContact_lifecycle(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	var id string

	created := contactHCL("test",
		`name  = `+quote(name),
		`email = `+quote(testEmail(name)),
		`phone = "+1 555 0100"`,
	)
	updated := contactHCL("test",
		`name  = `+quote(name+" b"),
		`email = `+quote(testEmail(name+"-b")),
	)

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckContactsDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config: created,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(contactAddr, "name", name),
					resource.TestCheckResourceAttr(contactAddr, "email", testEmail(name)),
					resource.TestCheckResourceAttr(contactAddr, "phone", "+1 555 0100"),
					rememberID(contactAddr, &id),
					testAccCheckContact(t, contactAddr, func(c *client.Contact) error {
						if c.Name != name || c.Email != testEmail(name) || c.Phone == nil || *c.Phone != "+1 555 0100" {
							return fmt.Errorf("API contact = %+v", c)
						}
						return nil
					}),
				),
			},
			{
				ResourceName:      contactAddr,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				// An import block with the same configuration is a no-op.
				ResourceName:    contactAddr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
			},
			{
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(contactAddr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					checkSameID(contactAddr, &id),
					resource.TestCheckNoResourceAttr(contactAddr, "phone"),
					testAccCheckContact(t, contactAddr, func(c *client.Contact) error {
						if c.Name != name+" b" || c.Email != testEmail(name+"-b") || c.Phone != nil {
							return fmt.Errorf("API contact = %+v", c)
						}
						return nil
					}),
				),
			},
			{
				// Drift: the contact is edited in the dashboard.
				PreConfig: func() {
					_, err := acctest.Client(t).UpdateContact(context.Background(), id, client.ContactUpdate{
						Name:  client.Value(name + " drifted"),
						Phone: client.Value("+44 20 7946 0000"),
					})
					if err != nil {
						t.Fatalf("changing the contact outside Terraform: %v", err)
					}
				},
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(contactAddr, plancheck.ResourceActionUpdate)},
				},
				Check: testAccCheckContact(t, contactAddr, func(c *client.Contact) error {
					if c.Name != name+" b" || c.Phone != nil {
						return fmt.Errorf("drift was not repaired: %+v", c)
					}
					return nil
				}),
			},
			{
				// Deleted outside Terraform: created again.
				PreConfig: func() {
					if err := acctest.Client(t).DeleteContact(context.Background(), id); err != nil {
						t.Fatalf("deleting the contact outside Terraform: %v", err)
					}
				},
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(contactAddr, plancheck.ResourceActionCreate)},
				},
				Check: resource.TestCheckResourceAttr(contactAddr, "name", name+" b"),
			},
		},
	})
}

func TestAccContact_validation(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	valid := []string{`name = ` + quote(name), `email = ` + quote(testEmail(name))}
	with := func(lines ...string) string { return contactHCL("test", lines...) }

	cases := []struct {
		config string
		want   string
	}{
		{with(`name = ""`, valid[1]), `Invalid Attribute Value Length`},
		{with(valid[0], `email = "not an address"`), `must be an email address`},
		{with(valid[0], valid[1], `phone = `+quote(strings.Repeat("1", 31))), `Invalid Attribute Value Length`},
		{with(valid[0]), `Missing required argument`},
	}
	var steps []resource.TestStep
	for _, tc := range cases {
		steps = append(steps, resource.TestStep{Config: tc.config, PlanOnly: true, ExpectError: regexp.MustCompile(tc.want)})
	}
	steps = append(steps,
		// What only the API can judge comes back with its own message.
		resource.TestStep{
			Config:      with(valid[0], valid[1], `phone = "call me"`),
			ExpectError: regexp.MustCompile(`Could not create the contact(?s).*400`),
		},
		// An address is unique whatever its letter case.
		resource.TestStep{
			Config: with(valid...) + contactHCL("twin", `name = `+quote(name+" twin"), `email = `+quote(strings.ToUpper(testEmail(name))),
				`depends_on = [watchfor_contact.test]`),
			ExpectError: regexp.MustCompile(`Could not create the contact(?s).*409`),
		},
		resource.TestStep{
			ResourceName:  contactAddr,
			Config:        with(valid...),
			ImportState:   true,
			ImportStateId: "jane",
			ExpectError:   regexp.MustCompile(`imported by its ID`),
		},
	)
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckContactsDestroyed(t),
		Steps:                    steps,
	})
}
