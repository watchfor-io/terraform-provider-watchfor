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

func announcementHCL(lines ...string) string {
	return hcl("resource", "watchfor_status_page_announcement", "test", append([]string{`status_page_id = watchfor_status_page.test.id`}, lines...)...)
}

// testAccCheckAnnouncementGone expects the announcement to be off the page:
// the API answers 404 for a removed announcement.
func testAccCheckAnnouncementGone(t *testing.T, pageID, id *string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		_, err := acctest.Client(t).GetAnnouncement(context.Background(), *pageID, *id)
		if client.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("checking announcement %s: %w", *id, err)
		}
		return fmt.Errorf("announcement %s is still on the page", *id)
	}
}

// An announcement: publish, import, edit in place, an update posted
// elsewhere (not drift), an edit made elsewhere (drift), a new opening
// message (replacement), removed outside Terraform, and destroy.
func TestAccStatusPageAnnouncement_lifecycle(t *testing.T) {
	skipUnlessAcc(t)
	slug := acctest.RandomName()
	base := pageHCL(slug) + componentHCL("test", `name = "Exports"`)
	var pageID, id string

	created := base + announcementHCL(
		`title                  = "Exports are delayed"`,
		`body                   = "We are moving export storage. Exports can take up to an hour."`,
		`affected_component_ids = [watchfor_status_page_component.test.id]`,
	)
	updated := base + announcementHCL(
		`title    = "Exports are delayed until Friday"`,
		`body     = "We are moving export storage. Exports can take up to an hour."`,
		`severity = "major"`,
	)
	reworded := strings.Replace(updated, "up to an hour", "up to two hours", 1)

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStatusPagesDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config: created,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(announcementAddr, "title", "Exports are delayed"),
					resource.TestCheckResourceAttr(announcementAddr, "affected_component_ids.#", "1"),
					resource.TestCheckResourceAttrSet(announcementAddr, "created_at"),
					// Left to the server.
					resource.TestCheckResourceAttr(announcementAddr, "initial_status", "investigating"),
					resource.TestCheckResourceAttr(announcementAddr, "severity", "minor"),
					resource.TestCheckNoResourceAttr(announcementAddr, "affected_monitor_ids"),
					resource.TestCheckNoResourceAttr(announcementAddr, "resolve_on_destroy"),
					idInto(pageAddr, &pageID),
					idInto(announcementAddr, &id),
					testAccCheckAnnouncement(t, announcementAddr, func(a *client.Announcement) error {
						if a.Type != "incident" || a.Status != "investigating" || a.Severity != "minor" || len(a.AffectedComponentIDs) != 1 ||
							len(a.Updates) != 1 || a.Updates[0].Body != a.Body || a.SourceIncidentID != nil {
							return fmt.Errorf("API announcement = %+v", a)
						}
						return nil
					}),
				),
			},
			{
				ResourceName:      announcementAddr,
				ImportState:       true,
				ImportStateIdFunc: childImportID(announcementAddr),
				ImportStateVerify: true,
			},
			{
				// An import block with the same configuration is a no-op.
				ResourceName:      announcementAddr,
				ImportState:       true,
				ImportStateKind:   resource.ImportBlockWithID,
				ImportStateIdFunc: childImportID(announcementAddr),
			},
			{
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(announcementAddr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(announcementAddr, "affected_component_ids"),
					testAccCheckAnnouncement(t, announcementAddr, func(a *client.Announcement) error {
						if a.ID != id {
							return fmt.Errorf("the announcement was replaced by an in-place change")
						}
						if a.Title != "Exports are delayed until Friday" || a.Severity != "major" || len(a.AffectedComponentIDs) != 0 || len(a.Updates) != 1 {
							return fmt.Errorf("API announcement = %+v", a)
						}
						return nil
					}),
				),
			},
			{
				// Someone posts an update in the dashboard. That is how an
				// announcement is meant to move on; it is not drift.
				PreConfig: func() {
					if _, err := acctest.Client(t).PostAnnouncementUpdate(context.Background(), pageID, id, "Half of the data is moved.", "monitoring"); err != nil {
						t.Fatalf("posting an update outside Terraform: %v", err)
					}
				},
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(announcementAddr, "initial_status", "investigating"),
					testAccCheckAnnouncement(t, announcementAddr, func(a *client.Announcement) error {
						if a.Status != "monitoring" || len(a.Updates) != 2 {
							return fmt.Errorf("API announcement = %+v", a)
						}
						return nil
					}),
				),
			},
			{
				// Drift: the notice itself is edited in the dashboard.
				PreConfig: func() {
					_, err := acctest.Client(t).UpdateAnnouncement(context.Background(), pageID, id, client.AnnouncementUpdate{
						Title:    client.Value("Edited in the dashboard"),
						Severity: client.Value("critical"),
					})
					if err != nil {
						t.Fatalf("editing the announcement outside Terraform: %v", err)
					}
				},
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(announcementAddr, plancheck.ResourceActionUpdate)},
				},
				Check: testAccCheckAnnouncement(t, announcementAddr, func(a *client.Announcement) error {
					if a.Title != "Exports are delayed until Friday" || a.Severity != "major" || len(a.Updates) != 2 {
						return fmt.Errorf("drift was not repaired, or the timeline was touched: %+v", a)
					}
					return nil
				}),
			},
			{
				// The opening message cannot be edited: a new one is a new
				// announcement, and the old one leaves the page.
				Config: reworded,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(announcementAddr, plancheck.ResourceActionReplace)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckAnnouncementGone(t, &pageID, &id),
					idInto(announcementAddr, &id),
					testAccCheckAnnouncement(t, announcementAddr, func(a *client.Announcement) error {
						if !strings.Contains(a.Body, "two hours") || len(a.Updates) != 1 || a.Status != "investigating" {
							return fmt.Errorf("API announcement = %+v", a)
						}
						return nil
					}),
				),
			},
			{
				// Removed outside Terraform: published again.
				PreConfig: func() {
					if err := acctest.Client(t).DeleteAnnouncement(context.Background(), pageID, id); err != nil {
						t.Fatalf("removing the announcement outside Terraform: %v", err)
					}
				},
				Config: reworded,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(announcementAddr, plancheck.ResourceActionCreate)},
				},
				Check: idInto(announcementAddr, &id),
			},
			{
				// Without resolve_on_destroy, destroying the resource
				// removes the announcement from the page.
				Config: base,
				Check:  testAccCheckAnnouncementGone(t, &pageID, &id),
			},
		},
	})
}

// resolve_on_destroy: destroying the resource closes the announcement with
// a last message and leaves it in the history, exactly once.
func TestAccStatusPageAnnouncement_resolveOnDestroy(t *testing.T) {
	skipUnlessAcc(t)
	slug := acctest.RandomName()
	page := pageHCL(slug)
	var pageID, id string
	announcement := func(lines ...string) string {
		return page + announcementHCL(append([]string{
			`title          = "Deploying a new version"`,
			`body           = "Requests can fail for a few seconds."`,
			`initial_status = "monitoring"`,
			`severity       = "critical"`,
		}, lines...)...)
	}
	closing := "resolve_on_destroy {\n    body = \"The deployment is complete.\"\n  }"

	// closed checks the announcement after its resource is gone.
	closed := func(wantEntries int, wantLast string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			a, err := acctest.Client(t).GetAnnouncement(context.Background(), pageID, id)
			if err != nil {
				return fmt.Errorf("the announcement left the page instead of being closed: %w", err)
			}
			if a.Status != "resolved" || a.ResolvedAt == nil || len(a.Updates) != wantEntries || a.Updates[len(a.Updates)-1].Body != wantLast {
				return fmt.Errorf("API announcement = %+v", a)
			}
			return nil
		}
	}

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStatusPagesDestroyed(t),
		Steps: []resource.TestStep{
			{
				Config: announcement(),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(announcementAddr, "initial_status", "monitoring"),
					resource.TestCheckResourceAttr(announcementAddr, "severity", "critical"),
					idInto(pageAddr, &pageID),
					idInto(announcementAddr, &id),
				),
			},
			{
				// Adding resolve_on_destroy changes state only: nothing is
				// posted.
				Config: announcement(closing),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(announcementAddr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(announcementAddr, "resolve_on_destroy.body", "The deployment is complete."),
					testAccCheckAnnouncement(t, announcementAddr, func(a *client.Announcement) error {
						if a.Status != "monitoring" || len(a.Updates) != 1 {
							return fmt.Errorf("API announcement = %+v", a)
						}
						return nil
					}),
				),
			},
			{
				// It is not in the API, so it is not imported.
				ResourceName:            announcementAddr,
				ImportState:             true,
				ImportStateIdFunc:       childImportID(announcementAddr),
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"resolve_on_destroy"},
			},
			{
				Config: page,
				Check:  closed(2, "The deployment is complete."),
			},
			{
				// A second one, which someone resolves by hand before the
				// pipeline gets to it.
				Config: announcement(closing),
				Check:  idInto(announcementAddr, &id),
			},
			{
				PreConfig: func() {
					if _, err := acctest.Client(t).PostAnnouncementUpdate(context.Background(), pageID, id, "Rolled back.", "resolved"); err != nil {
						t.Fatalf("resolving the announcement outside Terraform: %v", err)
					}
				},
				Config: page,
				// Already resolved: left as it is, no second closing entry.
				Check: closed(2, "Rolled back."),
			},
			{
				// Opened as resolved: a notice for the history only.
				Config: page + announcementHCL(
					`title          = "Storage was moved"`,
					`body           = "Export storage was moved on 1 December without interruption."`,
					`initial_status = "resolved"`,
					closing,
				),
				Check: resource.ComposeAggregateTestCheckFunc(
					idInto(announcementAddr, &id),
					testAccCheckAnnouncement(t, announcementAddr, func(a *client.Announcement) error {
						if a.Status != "resolved" || a.ResolvedAt == nil || len(a.Updates) != 1 {
							return fmt.Errorf("API announcement = %+v", a)
						}
						return nil
					}),
				),
			},
			{
				Config: page,
				Check:  closed(1, "Export storage was moved on 1 December without interruption."),
			},
		},
	})
}

func TestAccStatusPageAnnouncement_validation(t *testing.T) {
	skipUnlessAcc(t)
	slug := acctest.RandomName()
	page := pageHCL(slug)
	announcement := func(lines ...string) string {
		return page + announcementHCL(append([]string{`title = "t"`, `body = "b"`}, lines...)...)
	}
	otherPage := hcl("resource", "watchfor_status_page", "other", `slug = `+quote(slug+"-b"), `name = "Other page"`) +
		hcl("resource", "watchfor_status_page_component", "foreign", `status_page_id = watchfor_status_page.other.id`, `name = "foreign"`)
	cases := []struct {
		config string
		want   string
	}{
		{announcement(`initial_status = "scheduled"`), `Invalid Attribute Value Match`},
		{announcement(`severity = "low"`), `Invalid Attribute Value Match`},
		{announcement(`affected_component_ids = ["c-1"]`), `must be a UUID`},
		{announcement(`affected_monitor_ids = ["m-1"]`), `must be a UUID`},
		{announcement(`resolve_on_destroy {}`), `body`},
		{announcement(`resolve_on_destroy { body = "" }`), `Invalid Attribute Value Length`},
		{page + announcementHCL(`title = ""`, `body = "b"`), `Invalid Attribute Value Length`},
		{page + announcementHCL(`title = "t"`, `body = ""`), `Invalid Attribute Value Length`},
	}
	var steps []resource.TestStep
	for _, tc := range cases {
		steps = append(steps, resource.TestStep{Config: tc.config, PlanOnly: true, ExpectError: regexp.MustCompile(tc.want)})
	}
	steps = append(steps,
		resource.TestStep{
			// A component of another page: the API refuses it.
			Config:      otherPage + announcement(`affected_component_ids = [watchfor_status_page_component.foreign.id]`),
			ExpectError: errorWith("Could not publish the status page announcement", "400", "not components of this status page"),
		},
		resource.TestStep{
			ResourceName:  announcementAddr,
			Config:        announcement(),
			ImportState:   true,
			ImportStateId: "0b0f4a52-4a4c-4d54-9f43-3f0c2f0e7a11",
			ExpectError:   regexp.MustCompile(`<status_page_id>/<announcement_id>`),
		},
	)
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckStatusPagesDestroyed(t),
		Steps:                    steps,
	})
}
