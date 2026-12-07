package provider_test

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

const (
	pageAddr         = "watchfor_status_page.test"
	componentAddr    = "watchfor_status_page_component.test"
	orderAddr        = "watchfor_status_page_component_order.test"
	announcementAddr = "watchfor_status_page_announcement.test"
)

// Status pages are swept by slug: it is the one field of a page a test
// cannot forget to prefix, because the e2e tests rewrite it and acceptance
// tests build it from acctest.RandomName. Only pages acctest.Sweepable
// allows are deleted, so a sweep leaves the pages of a run that is still
// going alone. Components and announcements go with their page.
func init() {
	resource.AddTestSweepers("watchfor_status_page", &resource.Sweeper{
		Name: "watchfor_status_page",
		F:    sweepStatusPages,
	})
}

func sweepStatusPages(_ string) error {
	c, err := acctest.SweepClient()
	if err != nil {
		return err
	}
	ctx := context.Background()
	pages, err := c.ListStatusPages(ctx)
	if err != nil {
		return fmt.Errorf("listing status pages: %w", err)
	}
	var failed []string
	for _, p := range pages {
		if !strings.HasPrefix(p.Slug, acctest.NamePrefix) || !acctest.Sweepable(p.CreatedAt) {
			continue
		}
		if err := c.DeleteStatusPage(ctx, p.ID); err != nil {
			failed = append(failed, fmt.Sprintf("%s (%s): %v", p.Slug, p.ID, err))
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("status pages that could not be deleted:\n  %s", strings.Join(failed, "\n  "))
	}
	return nil
}

// hcl renders one block from attribute lines.
func hcl(kind, typ, name string, lines ...string) string {
	return fmt.Sprintf("%s %q %q {\n  %s\n}\n", kind, typ, name, strings.Join(lines, "\n  "))
}

// pageHCL renders watchfor_status_page.test.
func pageHCL(slug string, lines ...string) string {
	return hcl("resource", "watchfor_status_page", "test", append([]string{`slug = ` + quote(slug), `name = ` + quote(slug)}, lines...)...)
}

// componentHCL renders a component of watchfor_status_page.test.
func componentHCL(name string, lines ...string) string {
	return hcl("resource", "watchfor_status_page_component", name, append([]string{`status_page_id = watchfor_status_page.test.id`}, lines...)...)
}

// testAccCheckStatusPagesDestroyed is the CheckDestroy of every test that
// creates status pages: each page in the final state must be gone (404),
// and so must every monitor. Components and announcements go with their
// page.
func testAccCheckStatusPagesDestroyed(t *testing.T) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		c := acctest.Client(t)
		for name, rs := range s.RootModule().Resources {
			if rs.Type != "watchfor_status_page" {
				continue
			}
			_, err := c.GetStatusPage(context.Background(), rs.Primary.ID)
			if err == nil {
				return fmt.Errorf("%s: status page %s still exists", name, rs.Primary.ID)
			}
			if !client.IsNotFound(err) {
				return fmt.Errorf("%s: checking status page %s: %w", name, rs.Primary.ID, err)
			}
		}
		return testAccCheckMonitorsDestroyed(t)(s)
	}
}

func stateResource(s *terraform.State, address string) (*terraform.ResourceState, error) {
	rs, ok := s.RootModule().Resources[address]
	if !ok {
		return nil, fmt.Errorf("%s is not in state", address)
	}
	return rs, nil
}

// idInto stores the ID of a resource in state for later steps.
func idInto(address string, into *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, err := stateResource(s, address)
		if err != nil {
			return err
		}
		*into = rs.Primary.ID
		return nil
	}
}

// testAccCheckStatusPage runs check against the page as the API has it,
// with its components in display order.
func testAccCheckStatusPage(t *testing.T, address string, check func(p *client.StatusPage) error) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, err := stateResource(s, address)
		if err != nil {
			return err
		}
		page, err := acctest.Client(t).GetStatusPage(context.Background(), rs.Primary.ID)
		if err != nil {
			return err
		}
		return check(page)
	}
}

// testAccCheckComponent runs check against a component as the API has it.
func testAccCheckComponent(t *testing.T, address string, check func(c *client.StatusPageComponent) error) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, err := stateResource(s, address)
		if err != nil {
			return err
		}
		component, err := acctest.Client(t).GetStatusPageComponent(context.Background(), rs.Primary.Attributes["status_page_id"], rs.Primary.ID)
		if err != nil {
			return err
		}
		return check(component)
	}
}

// testAccCheckAnnouncement runs check against an announcement as the API
// has it.
func testAccCheckAnnouncement(t *testing.T, address string, check func(a *client.Announcement) error) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, err := stateResource(s, address)
		if err != nil {
			return err
		}
		announcement, err := acctest.Client(t).GetAnnouncement(context.Background(), rs.Primary.Attributes["status_page_id"], rs.Primary.ID)
		if err != nil {
			return err
		}
		return check(announcement)
	}
}

// testAccCheckComponentOrder compares the names of the page's components,
// in display order, with want.
func testAccCheckComponentOrder(t *testing.T, want ...string) resource.TestCheckFunc {
	return testAccCheckStatusPage(t, pageAddr, func(p *client.StatusPage) error {
		got := make([]string, 0, len(p.Components))
		for _, c := range p.Components {
			got = append(got, c.Name)
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			return fmt.Errorf("the page shows its components as %v, want %v", got, want)
		}
		return nil
	})
}

// childImportID builds the import ID of a child of a status page:
// <status_page_id>/<id>.
func childImportID(address string) resource.ImportStateIdFunc {
	return func(s *terraform.State) (string, error) {
		rs, err := stateResource(s, address)
		if err != nil {
			return "", err
		}
		return rs.Primary.Attributes["status_page_id"] + "/" + rs.Primary.ID, nil
	}
}

// errorWith matches an error message that has the given phrases in this
// order. The CLI wraps messages at word boundaries, so the words of a
// phrase may be separated by any whitespace.
func errorWith(phrases ...string) *regexp.Regexp {
	parts := make([]string, 0, len(phrases))
	for _, phrase := range phrases {
		words := strings.Fields(phrase)
		for i, w := range words {
			words[i] = regexp.QuoteMeta(w)
		}
		parts = append(parts, strings.Join(words, `\s+`))
	}
	return regexp.MustCompile(`(?s)` + strings.Join(parts, `.*`))
}
