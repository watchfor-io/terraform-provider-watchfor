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

const variableAddr = "watchfor_variable.test"

func init() {
	resource.AddTestSweepers("watchfor_variable", &resource.Sweeper{
		Name: "watchfor_variable",
		F:    sweepVariables,
		// Monitors first: a leftover check then never runs without the
		// variable it reads.
		Dependencies: []string{"watchfor_monitors"},
	})
}

func sweepVariables(_ string) error {
	c, err := acctest.SweepClient()
	if err != nil {
		return err
	}
	ctx := context.Background()
	variables, err := c.ListVariables(ctx)
	if err != nil {
		return fmt.Errorf("listing variables: %w", err)
	}
	var failed []string
	for _, v := range variables {
		// A variable has no creation time; the last change is the closest
		// the API has. A test changes its variables within minutes.
		if !strings.HasPrefix(v.Name, variableNamePrefix) || !acctest.Sweepable(v.UpdatedAt) {
			continue
		}
		if err := c.DeleteVariable(ctx, v.Name); err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", v.Name, err))
		}
	}
	return sweepFailures("variables", failed)
}

func variableHCL(lines ...string) string {
	return resourceHCL("watchfor_variable", "test", lines...)
}

// testAccCheckVariable runs check against the variable as the API has it.
func testAccCheckVariable(t *testing.T, name string, check func(v *client.Variable) error) resource.TestCheckFunc {
	return func(*terraform.State) error {
		v, err := acctest.Client(t).GetVariable(context.Background(), name)
		if err != nil {
			return err
		}
		return check(v)
	}
}

// testAccCheckVariablesDestroyed is the CheckDestroy of the variable
// tests. A variable has no ID: its name is what the API is asked for.
func testAccCheckVariablesDestroyed(t *testing.T) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		for address, rs := range s.RootModule().Resources {
			if rs.Type != "watchfor_variable" {
				continue
			}
			name := rs.Primary.Attributes["name"]
			_, err := acctest.Client(t).GetVariable(context.Background(), name)
			if err == nil {
				return fmt.Errorf("%s: variable %s still exists", address, name)
			}
			if !client.IsNotFound(err) {
				return fmt.Errorf("%s: checking variable %s: %w", address, name, err)
			}
		}
		return nil
	}
}

func plainValue(want string) func(v *client.Variable) error {
	return func(v *client.Variable) error {
		if v.Secret || v.Value == nil || *v.Value != want {
			return fmt.Errorf("API variable = %+v, want the plain value %q", v, want)
		}
		return nil
	}
}

func isSecret(v *client.Variable) error {
	if !v.Secret || v.Value != nil {
		return fmt.Errorf("API variable = %+v, want a secret without a value", v)
	}
	return nil
}

// The life of a plain variable: create, import, update in place, drift
// repaired, deleted outside Terraform and recreated, turned into a secret,
// and renamed (replacement).
func TestAccVariable_lifecycle(t *testing.T) {
	skipUnlessAcc(t)
	name := randomVariableName()
	plain := func(value string) string {
		return variableHCL(`name  = `+quote(name), `value = `+quote(value))
	}

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckVariablesDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config: plain("  https://staging.example.com  "),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(variableAddr, "name", name),
					// Left to the server: a new variable is plain.
					resource.TestCheckResourceAttr(variableAddr, "secret", "false"),
					// Stored as written, surrounding spaces included.
					resource.TestCheckResourceAttr(variableAddr, "value", "  https://staging.example.com  "),
					testAccCheckVariable(t, name, plainValue("  https://staging.example.com  ")),
				),
			},
			{
				ResourceName:                         variableAddr,
				ImportState:                          true,
				ImportStateId:                        name,
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "name",
			},
			{
				// An import block with the same configuration is a no-op:
				// the value of a plain variable is read back.
				ResourceName:    variableAddr,
				ImportState:     true,
				ImportStateId:   name,
				ImportStateKind: resource.ImportBlockWithID,
			},
			{
				Config: plain("https://www.example.com"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(variableAddr, plancheck.ResourceActionUpdate)},
				},
				Check: testAccCheckVariable(t, name, plainValue("https://www.example.com")),
			},
			{
				// Drift: the value is edited in the dashboard.
				PreConfig: func() {
					value := "https://drifted.example.com"
					if _, err := acctest.Client(t).PutVariable(context.Background(), name, client.VariablePut{Value: &value}); err != nil {
						t.Fatalf("changing the variable outside Terraform: %v", err)
					}
				},
				Config: plain("https://www.example.com"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(variableAddr, plancheck.ResourceActionUpdate)},
				},
				Check: testAccCheckVariable(t, name, plainValue("https://www.example.com")),
			},
			{
				// Deleted outside Terraform: created again.
				PreConfig: func() {
					if err := acctest.Client(t).DeleteVariable(context.Background(), name); err != nil {
						t.Fatalf("deleting the variable outside Terraform: %v", err)
					}
				},
				Config: plain("https://www.example.com"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(variableAddr, plancheck.ResourceActionCreate)},
				},
				Check: testAccCheckVariable(t, name, plainValue("https://www.example.com")),
			},
			{
				// Plain → secret, in place.
				Config: variableHCL(`name = `+quote(name), `secret = true`, `value_wo = "tf-acc-not-a-real-secret"`, `value_wo_version = 1`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(variableAddr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(variableAddr, "secret", "true"),
					resource.TestCheckNoResourceAttr(variableAddr, "value"),
					testAccCheckVariable(t, name, isSecret),
				),
			},
			{
				// The name is the identity: a new name is a new variable.
				Config: variableHCL(`name = `+quote(name+"_B"), `secret = true`, `value_wo = "tf-acc-not-a-real-secret"`, `value_wo_version = 1`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(variableAddr, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckVariable(t, name+"_B", isSecret),
					func(*terraform.State) error {
						if _, err := acctest.Client(t).GetVariable(context.Background(), name); !client.IsNotFound(err) {
							return stillExists("the variable with the old name", err)
						}
						return nil
					},
				),
			},
		},
	})
}

// A secret: the write-only value never reaches the state, is sent again
// only when its version changes, and survives an import; the stored
// attribute works too; secret → plain needs the value and gets it.
func TestAccVariable_secret(t *testing.T) {
	skipUnlessAcc(t)
	name := randomVariableName()
	writeOnly := func(value string, version int) string {
		return variableHCL(`name = `+quote(name), `secret = true`, `value_wo = `+quote(value), fmt.Sprintf(`value_wo_version = %d`, version))
	}
	// The API never returns a secret, so what was sent is proven the only
	// way there is: by turning the secret into a plain variable outside
	// Terraform is not possible either (that needs the value). The tests
	// below therefore assert requests through state and plan actions.
	notInState := func(secret string) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			for address, rs := range s.RootModule().Resources {
				for k, v := range rs.Primary.Attributes {
					if strings.Contains(v, secret) {
						return fmt.Errorf("%s.%s holds the write-only value", address, k)
					}
				}
			}
			return nil
		}
	}

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckVariablesDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config: writeOnly("tf-acc-not-a-real-secret-1", 1),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(variableAddr, "secret", "true"),
					resource.TestCheckResourceAttr(variableAddr, "value_wo_version", "1"),
					resource.TestCheckNoResourceAttr(variableAddr, "value_wo"),
					resource.TestCheckNoResourceAttr(variableAddr, "value"),
					notInState("tf-acc-not-a-real-secret-1"),
					testAccCheckVariable(t, name, isSecret),
				),
			},
			{
				// A new value with the same version is not a change.
				Config: writeOnly("tf-acc-not-a-real-secret-2", 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				Config: writeOnly("tf-acc-not-a-real-secret-2", 2),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(variableAddr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(variableAddr, "value_wo_version", "2"),
					notInState("tf-acc-not-a-real-secret-2"),
					testAccCheckVariable(t, name, isSecret),
				),
			},
			{
				// Neither the value nor its version can be imported.
				ResourceName:                         variableAddr,
				ImportState:                          true,
				ImportStateId:                        name,
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "name",
				ImportStateVerifyIgnore:              []string{"value_wo", "value_wo_version"},
			},
			{
				// The stored attribute instead of the write-only one.
				Config: variableHCL(`name = `+quote(name), `secret = true`, `value = "tf-acc-not-a-real-secret-3"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(variableAddr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(variableAddr, "value", "tf-acc-not-a-real-secret-3"),
					resource.TestCheckNoResourceAttr(variableAddr, "value_wo_version"),
					testAccCheckVariable(t, name, isSecret),
				),
			},
			{
				// Secret → plain: the API wants the value again, and what
				// it then returns is what the configuration says.
				Config: variableHCL(`name = `+quote(name), `secret = false`, `value = "tf-acc-not-a-real-secret-3"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(variableAddr, plancheck.ResourceActionUpdate)},
				},
				Check: testAccCheckVariable(t, name, plainValue("tf-acc-not-a-real-secret-3")),
			},
		},
	})
}

// PUT creates or replaces. A create must not replace a variable Terraform
// does not manage.
func TestAccVariable_exists(t *testing.T) {
	skipUnlessAcc(t)
	name := randomVariableName()
	t.Cleanup(func() {
		if err := acctest.Client(t).DeleteVariable(context.Background(), name); err != nil {
			t.Errorf("deleting variable %s: %v", name, err)
		}
	})
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckVariablesDestroyed(t),
		Steps: []resource.TestStep{
			{
				PreConfig: func() {
					value := "made in the dashboard"
					if _, err := acctest.Client(t).PutVariable(context.Background(), name, client.VariablePut{Value: &value}); err != nil {
						t.Fatalf("creating the variable outside Terraform: %v", err)
					}
				},
				Config:      variableHCL(`name = `+quote(name), `value = "from terraform"`),
				ExpectError: regexp.MustCompile(`(?s)The variable exists.*terraform import`),
			},
			{
				// It was not touched, and it can be taken over.
				Config:             variableHCL(`name = `+quote(name), `value = "made in the dashboard"`),
				ResourceName:       variableAddr,
				ImportState:        true,
				ImportStateId:      name,
				ImportStatePersist: true,
			},
			{
				Config: variableHCL(`name = `+quote(name), `value = "made in the dashboard"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: testAccCheckVariable(t, name, plainValue("made in the dashboard")),
			},
		},
	})
}

func TestAccVariable_validation(t *testing.T) {
	skipUnlessAcc(t)
	name := randomVariableName()
	named := `name = ` + quote(name)
	cases := []struct {
		config string
		want   string
	}{
		{variableHCL(`name = "login-email"`, `value = "x"`), `must be capital letters`},
		{variableHCL(`name = "1ST"`, `value = "x"`), `must be capital letters`},
		{variableHCL(named), `The variable has no value`},
		{variableHCL(named, `value = ""`), `Invalid Attribute Value Length`},
		{variableHCL(named, `value = "x"`, `secret = true`, `value_wo = "y"`, `value_wo_version = 1`), `Invalid Attribute Combination`},
		{variableHCL(named, `secret = true`, `value_wo = "y"`), `Invalid Attribute Combination`},
		{variableHCL(named, `value_wo = "y"`, `value_wo_version = 1`), "`value_wo` is for secrets"},
		{variableHCL(named, `secret = false`, `value_wo = "y"`, `value_wo_version = 1`), "`value_wo` is for secrets"},
	}
	var steps []resource.TestStep
	for _, tc := range cases {
		steps = append(steps, resource.TestStep{Config: tc.config, PlanOnly: true, ExpectError: regexp.MustCompile(tc.want)})
	}
	steps = append(steps,
		// What only the API can judge comes back with its own message.
		resource.TestStep{
			Config:      variableHCL(`name = "NODE_OPTIONS"`, `value = "x"`),
			ExpectError: regexp.MustCompile(`Could not create variable NODE_OPTIONS(?s).*400.*reserved`),
		},
		resource.TestStep{
			Config:      variableHCL(named, `value = "   "`),
			ExpectError: regexp.MustCompile(`Could not create variable(?s).*400`),
		},
		resource.TestStep{
			ResourceName:  variableAddr,
			Config:        variableHCL(named, `value = "x"`),
			ImportState:   true,
			ImportStateId: "login email",
			ExpectError:   regexp.MustCompile(`imported by its name`),
		},
	)
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckVariablesDestroyed(t),
		Steps:                    steps,
	})
}
