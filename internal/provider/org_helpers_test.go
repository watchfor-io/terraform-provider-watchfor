package provider_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// Helpers shared by the tests of the organization-level resources
// (contacts, contact groups, maintenance windows, variables, hosts, report
// schedules).

// resourceHCL renders `resource "<type>" "<label>" { … }` from attribute
// lines.
func resourceHCL(typ, label string, lines ...string) string {
	return fmt.Sprintf("resource %q %q {\n  %s\n}\n", typ, label, strings.Join(lines, "\n  "))
}

// testEmail returns an address for a test contact or recipient. It belongs
// to a mail sink that accepts and discards everything, and it carries the
// acceptance-test prefix so that sweepers recognize it.
func testEmail(name string) string {
	return "delivered+" + name + "@resend.dev"
}

// randomVariableName returns a unique variable name. Variable names are
// capital letters, digits and `_`, so the prefix is TF_ACC_ here.
func randomVariableName() string {
	return variableNamePrefix + strings.ToUpper(strings.TrimPrefix(acctest.RandomName(), acctest.NamePrefix))
}

// variableNamePrefix starts the name of every variable a test creates.
const variableNamePrefix = "TF_ACC_"

// stateID returns the ID of a resource in state.
func stateID(s *terraform.State, address string) (string, error) {
	rs, ok := s.RootModule().Resources[address]
	if !ok {
		return "", fmt.Errorf("%s is not in state", address)
	}
	return rs.Primary.ID, nil
}

// stateAttr returns an attribute of a resource in state.
func stateAttr(s *terraform.State, address, attribute string) (string, error) {
	rs, ok := s.RootModule().Resources[address]
	if !ok {
		return "", fmt.Errorf("%s is not in state", address)
	}
	return rs.Primary.Attributes[attribute], nil
}

// rememberID stores the ID of a resource for later steps.
func rememberID(address string, into *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		id, err := stateID(s, address)
		*into = id
		return err
	}
}

// checkSameID fails when a resource was replaced since rememberID.
func checkSameID(address string, want *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		id, err := stateID(s, address)
		if err != nil {
			return err
		}
		if id != *want {
			return fmt.Errorf("%s was replaced: ID %s, was %s", address, id, *want)
		}
		return nil
	}
}

// testAccCheckDestroyed is a CheckDestroy for one resource type: get must
// answer 404 for every resource of that type in the final state.
func testAccCheckDestroyed(typ string, get func(ctx context.Context, id string) error) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		for name, rs := range s.RootModule().Resources {
			// A data source of the same name reads objects the test does
			// not own (the default contact group).
			if rs.Type != typ || strings.HasPrefix(name, "data.") {
				continue
			}
			err := get(context.Background(), rs.Primary.ID)
			if err == nil {
				return fmt.Errorf("%s: %s %s still exists", name, typ, rs.Primary.ID)
			}
			if !client.IsNotFound(err) {
				return fmt.Errorf("%s: checking %s %s: %w", name, typ, rs.Primary.ID, err)
			}
		}
		return nil
	}
}

func testAccCheckContactsDestroyed(t *testing.T) resource.TestCheckFunc {
	return testAccCheckDestroyed("watchfor_contact", func(ctx context.Context, id string) error {
		_, err := acctest.Client(t).GetContact(ctx, id)
		return err
	})
}

func testAccCheckContactGroupsDestroyed(t *testing.T) resource.TestCheckFunc {
	return testAccCheckDestroyed("watchfor_contact_group", func(ctx context.Context, id string) error {
		_, err := acctest.Client(t).GetContactGroup(ctx, id)
		return err
	})
}

func testAccCheckMaintenanceWindowsDestroyed(t *testing.T) resource.TestCheckFunc {
	return testAccCheckDestroyed("watchfor_maintenance_window", func(ctx context.Context, id string) error {
		_, err := acctest.Client(t).GetMaintenanceWindow(ctx, id)
		return err
	})
}

func testAccCheckHostsDestroyed(t *testing.T) resource.TestCheckFunc {
	return testAccCheckDestroyed("watchfor_host", func(ctx context.Context, id string) error {
		_, err := acctest.Client(t).GetHost(ctx, id)
		return err
	})
}

// sweepFailures turns the objects a sweeper could not delete into its
// error.
func sweepFailures(what string, failed []string) error {
	if len(failed) == 0 {
		return nil
	}
	return fmt.Errorf("%s that could not be deleted:\n  %s", what, strings.Join(failed, "\n  "))
}

// stillExists is the error for an object that should be gone: err is what
// reading it answered, nil when it was found.
func stillExists(what string, err error) error {
	if err == nil {
		return fmt.Errorf("%s still exists", what)
	}
	return fmt.Errorf("checking that %s is gone: %w", what, err)
}
