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

// The life of one status page: create with the server's defaults, import,
// update in place, a slug change (which moves the page without replacing
// it), drift repaired, deleted outside Terraform and recreated.
func TestAccStatusPage_lifecycle(t *testing.T) {
	skipUnlessAcc(t)
	slug := acctest.RandomName()
	moved := slug + "-moved"
	var id string

	created := pageHCL(slug)
	updated := hcl("resource", "watchfor_status_page", "test",
		`slug                   = `+quote(slug),
		`name                   = "Acceptance test page"`,
		`description            = "Managed by an acceptance test"`,
		`public                 = false`,
		`auto_publish_incidents = false`,
		`dim_untracked_days     = false`,
		`theme                  = "dark"`,
		`logo_position          = "center"`,
	)
	movedConfig := strings.Replace(updated, quote(slug), quote(moved), 1)
	withoutDescription := strings.Replace(movedConfig, `description            = "Managed by an acceptance test"`, "", 1)
	sameID := testAccCheckStatusPage(t, pageAddr, func(p *client.StatusPage) error {
		if p.ID != id {
			return fmt.Errorf("the page was replaced by an in-place change: %s, was %s", p.ID, id)
		}
		return nil
	})

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStatusPagesDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config: created,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr(pageAddr, "id", regexp.MustCompile(`^[0-9a-f-]{36}$`)),
					resource.TestCheckResourceAttr(pageAddr, "slug", slug),
					resource.TestMatchResourceAttr(pageAddr, "url", regexp.MustCompile(`^https://.+/`+slug+`$`)),
					resource.TestCheckResourceAttrSet(pageAddr, "created_at"),
					// Left to the server: known after apply, then stable.
					resource.TestCheckResourceAttr(pageAddr, "public", "true"),
					resource.TestCheckResourceAttr(pageAddr, "auto_publish_incidents", "true"),
					resource.TestCheckResourceAttr(pageAddr, "dim_untracked_days", "true"),
					resource.TestCheckResourceAttr(pageAddr, "theme", "auto"),
					resource.TestCheckResourceAttr(pageAddr, "logo_position", "left"),
					resource.TestCheckResourceAttr(pageAddr, "password_protected", "false"),
					resource.TestCheckNoResourceAttr(pageAddr, "description"),
					resource.TestCheckNoResourceAttr(pageAddr, "password"),
					idInto(pageAddr, &id),
				),
			},
			{
				ResourceName:      pageAddr,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				// An import block with the same configuration is a no-op.
				ResourceName:    pageAddr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
			},
			{
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(pageAddr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					sameID,
					resource.TestCheckResourceAttr(pageAddr, "theme", "dark"),
					testAccCheckStatusPage(t, pageAddr, func(p *client.StatusPage) error {
						if p.Name != "Acceptance test page" || p.Description == nil || *p.Description != "Managed by an acceptance test" ||
							p.Public || p.AutoPublishIncidents || p.DimUntrackedDays || p.Theme != "dark" || p.LogoPosition != "center" {
							return fmt.Errorf("API page = %+v", p)
						}
						return nil
					}),
				),
			},
			{
				// A new slug moves the page; it is the same page.
				Config: movedConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(pageAddr, plancheck.ResourceActionUpdate),
						plancheck.ExpectUnknownValue(pageAddr, tfjsonPath("url")),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					sameID,
					resource.TestCheckResourceAttr(pageAddr, "slug", moved),
					resource.TestMatchResourceAttr(pageAddr, "url", regexp.MustCompile(`/`+moved+`$`)),
					testAccCheckStatusPage(t, pageAddr, func(p *client.StatusPage) error {
						if p.Slug != moved || !strings.HasSuffix(p.URL, "/"+moved) {
							return fmt.Errorf("API page has slug %q and url %q", p.Slug, p.URL)
						}
						return nil
					}),
				),
			},
			{
				// Drift: the page is edited in the dashboard.
				PreConfig: func() {
					_, err := acctest.Client(t).UpdateStatusPage(context.Background(), id, client.StatusPageUpdate{
						Name:        client.Value("Renamed in the dashboard"),
						Description: client.Value("Changed in the dashboard"),
						Theme:       client.Value("light"),
						IsPublic:    client.Value(true),
					})
					if err != nil {
						t.Fatalf("changing the page outside Terraform: %v", err)
					}
				},
				Config: movedConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(pageAddr, plancheck.ResourceActionUpdate)},
				},
				Check: testAccCheckStatusPage(t, pageAddr, func(p *client.StatusPage) error {
					if p.Name != "Acceptance test page" || p.Description == nil || *p.Description != "Managed by an acceptance test" || p.Theme != "dark" || p.Public {
						return fmt.Errorf("drift was not repaired: %+v", p)
					}
					return nil
				}),
			},
			{
				// An attribute that leaves the configuration is removed on
				// the server.
				Config: withoutDescription,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(pageAddr, "description"),
					testAccCheckStatusPage(t, pageAddr, func(p *client.StatusPage) error {
						if p.Description != nil && *p.Description != "" {
							return fmt.Errorf("the description is still %q", *p.Description)
						}
						return nil
					}),
				),
			},
			{
				// Deleted outside Terraform: created again.
				PreConfig: func() {
					if err := acctest.Client(t).DeleteStatusPage(context.Background(), id); err != nil {
						t.Fatalf("deleting the page outside Terraform: %v", err)
					}
				},
				Config: withoutDescription,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(pageAddr, plancheck.ResourceActionCreate)},
				},
				Check: resource.TestCheckResourceAttr(pageAddr, "theme", "dark"),
			},
		},
	})
}

// The visitor password: stored or write-only, rotated by version, set again
// when it was removed outside Terraform, removed when it leaves the
// configuration, and left alone when Terraform never managed it.
func TestAccStatusPage_password(t *testing.T) {
	skipUnlessAcc(t)
	slug := acctest.RandomName()
	var id string
	protected := func(want bool) resource.TestCheckFunc {
		return testAccCheckStatusPage(t, pageAddr, func(p *client.StatusPage) error {
			if p.PasswordProtected != want {
				return fmt.Errorf("API password_protected = %v, want %v", p.PasswordProtected, want)
			}
			return nil
		})
	}
	writeOnly := func(value string, version int) string {
		return pageHCL(slug, `password_wo = `+quote(value), fmt.Sprintf(`password_wo_version = %d`, version))
	}

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStatusPagesDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config: pageHCL(slug, `password = "first-secret"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(pageAddr, "password", "first-secret"),
					resource.TestCheckResourceAttr(pageAddr, "password_protected", "true"),
					protected(true),
					idInto(pageAddr, &id),
				),
			},
			{
				// From the stored attribute to the write-only one.
				Config: writeOnly("second-secret", 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(pageAddr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(pageAddr, "password"),
					resource.TestCheckNoResourceAttr(pageAddr, "password_wo"),
					resource.TestCheckResourceAttr(pageAddr, "password_wo_version", "1"),
					resource.TestCheckResourceAttr(pageAddr, "password_protected", "true"),
					protected(true),
				),
			},
			{
				// A new value alone is not a change: the version is.
				Config: writeOnly("third-secret", 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				Config: writeOnly("third-secret", 2),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(pageAddr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(pageAddr, "password_wo_version", "2"),
			},
			{
				// The password is removed in the dashboard: the only drift
				// of a password the API shows. It is set again.
				PreConfig: func() {
					if _, err := acctest.Client(t).UpdateStatusPage(context.Background(), id, client.StatusPageUpdate{Password: client.Null[string]()}); err != nil {
						t.Fatalf("removing the password outside Terraform: %v", err)
					}
				},
				Config: writeOnly("third-secret", 2),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(pageAddr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(pageAddr, "password_protected", "true"),
					resource.TestCheckResourceAttr(pageAddr, "password_wo_version", "2"),
					protected(true),
				),
			},
			{
				// The password cannot be imported; whether one is set can.
				ResourceName:            pageAddr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"password", "password_wo", "password_wo_version"},
			},
			{
				// Out of the configuration: removed from the page.
				Config: pageHCL(slug),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(pageAddr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(pageAddr, "password_protected", "false"),
					resource.TestCheckNoResourceAttr(pageAddr, "password_wo_version"),
					protected(false),
				),
			},
			{
				// A password Terraform does not manage (set in the
				// dashboard, or there before an import) is left alone.
				PreConfig: func() {
					if _, err := acctest.Client(t).UpdateStatusPage(context.Background(), id, client.StatusPageUpdate{Password: client.Value("set-in-the-dashboard")}); err != nil {
						t.Fatalf("setting a password outside Terraform: %v", err)
					}
				},
				Config: pageHCL(slug),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(pageAddr, "password_protected", "true"),
					protected(true),
				),
			},
		},
	})
}

// Slugs are unique across all organizations and some are reserved. The
// error says so, and the page that holds the slug is not touched.
func TestAccStatusPage_slugNotAvailable(t *testing.T) {
	skipUnlessAcc(t)
	slug := acctest.RandomName()
	second := func(slug string) string {
		return hcl("resource", "watchfor_status_page", "second", `slug = `+quote(slug), `name = "Second page"`)
	}
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStatusPagesDestroyed(t),
		Steps: []resource.TestStep{
			{Config: pageHCL(slug)},
			{
				Config:      pageHCL(slug) + second(slug),
				ExpectError: errorWith("The slug is not available", "already taken", "unique across all WatchFor organizations"),
			},
			{
				Config:      pageHCL(slug) + second("status"),
				ExpectError: errorWith("The slug is not available", "reserved"),
			},
			{
				// Moving a page onto a taken slug fails the same way.
				Config: pageHCL(slug) + second(slug+"-b"),
			},
			{
				Config:      pageHCL(slug) + second(slug),
				ExpectError: errorWith("The slug is not available", "already taken"),
			},
		},
	})
}

func TestAccStatusPage_validation(t *testing.T) {
	skipUnlessAcc(t)
	slug := acctest.RandomName()
	cases := []struct {
		config string
		want   string
	}{
		{pageHCL("Acme"), `must be lowercase letters, digits and dashes`},
		{pageHCL("ab"), `Invalid Attribute Value Length`},
		{pageHCL("-acme"), `must be lowercase letters, digits and dashes`},
		{pageHCL("acme_status"), `must be lowercase letters, digits and dashes`},
		{pageHCL(slug, `theme = "blue"`), `Invalid Attribute Value Match`},
		{pageHCL(slug, `logo_position = "top"`), `Invalid Attribute Value Match`},
		{pageHCL(slug, `description = ""`), `Invalid Attribute Value Length`},
		{pageHCL(slug, `password = "short"`), `Invalid password length`},
		{pageHCL(slug, `password_wo = "short"`, `password_wo_version = 1`), `Invalid password length`},
		{pageHCL(slug, `password = "long-enough"`, `password_wo = "long-enough"`, `password_wo_version = 1`), `Invalid Attribute Combination`},
		{pageHCL(slug, `password_wo = "long-enough"`), `Invalid Attribute Combination`},
		{hcl("resource", "watchfor_status_page", "test", `slug = `+quote(slug), `name = ""`), `Invalid Attribute Value Length`},
	}
	var steps []resource.TestStep
	for _, tc := range cases {
		steps = append(steps, resource.TestStep{Config: tc.config, PlanOnly: true, ExpectError: regexp.MustCompile(tc.want)})
	}
	steps = append(steps, resource.TestStep{
		ResourceName:  pageAddr,
		Config:        pageHCL(slug),
		ImportState:   true,
		ImportStateId: slug,
		ExpectError:   errorWith("imported by its ID (a UUID), not by its slug"),
	})
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStatusPagesDestroyed(t),
		Steps:                    steps,
	})
}
