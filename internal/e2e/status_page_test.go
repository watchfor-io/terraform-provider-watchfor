package e2e_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
)

var (
	blockHeader = regexp.MustCompile(`^(resource|data)\s+"([a-z0-9_]+)"`)
	slugLine    = regexp.MustCompile(`^(\s*slug\s*=\s*")([a-z0-9-]+)"`)
	nameValue   = regexp.MustCompile(`^(\s*name\s*=\s*")`)
)

// uniqueStatusPageSlugs makes the status pages of an example creatable on a
// shared test system. It is applied to the copy of an example, after the
// names got prefix, the random prefix of this run of the example:
//
//   - The slug of a status page is unique across all organizations, so
//     `slug = "acme"` can be created once. Every literal slug of a status
//     page (resource or data source) gets the same prefix as the names, so
//     that references between the blocks of an example still match and two
//     runs do not collide. The prefix starts with acctest.NamePrefix, which
//     is what the status page sweeper looks for.
//   - `name` of a watchfor_third_party_service data source is a lookup in
//     WatchFor's catalog, not the name of an object the example creates:
//     the prefix the name rewrite put there is taken off again.
func uniqueStatusPageSlugs(text, prefix string) string {
	lines := strings.Split(text, "\n")
	block := ""
	for i, line := range lines {
		if m := blockHeader.FindStringSubmatch(line); m != nil {
			block = m[1] + " " + m[2]
		} else if strings.HasPrefix(line, "}") {
			block = ""
		}
		switch block {
		case "resource watchfor_status_page", "data watchfor_status_page":
			lines[i] = slugLine.ReplaceAllString(line, "${1}"+prefix+"${2}\"")
		case "data watchfor_third_party_service":
			if loc := nameValue.FindStringIndex(line); loc != nil && strings.HasPrefix(line[loc[1]:], prefix) {
				lines[i] = line[:loc[1]] + line[loc[1]+len(prefix):]
			}
		}
	}
	return strings.Join(lines, "\n")
}

func TestUniqueStatusPageSlugs(t *testing.T) {
	prefix := acctest.RandomName() + "-"
	if !strings.HasPrefix(prefix, acctest.NamePrefix) || len(prefix+"acme-partners-status") > 50 {
		t.Fatalf("prefix %q: must start with %q and leave room for a slug of at most 50 characters", prefix, acctest.NamePrefix)
	}
	// The example as TestExamples hands it over: names already prefixed.
	in := strings.ReplaceAll(`resource "watchfor_status_page" "main" {
  slug = "acme"
  name = "PREFIXAcme status"
}

data "watchfor_status_page" "main" {
  slug = "acme"
}

data "watchfor_status_page" "ref" {
  slug = watchfor_status_page.main.slug
}

resource "watchfor_status_page_component" "github" {
  name = "PREFIXGitHub"
  third_party {
    service_slug = "github"
  }
}

data "watchfor_third_party_service" "github" {
  slug = "github"
}

data "watchfor_third_party_service" "stripe" {
  name = "PREFIXStripe"
}
`, "PREFIX", prefix)

	out := uniqueStatusPageSlugs(in, prefix)
	want := strings.NewReplacer(
		`slug = "acme"`, `slug = "`+prefix+`acme"`,
		`name = "`+prefix+`Stripe"`, `name = "Stripe"`,
	).Replace(in)
	if out != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
	if strings.Count(out, prefix+"acme") != 2 || !strings.Contains(out, `slug = "github"`) || !strings.Contains(out, `"`+prefix+`GitHub"`) {
		t.Errorf("unexpected rewrite:\n%s", out)
	}
}
