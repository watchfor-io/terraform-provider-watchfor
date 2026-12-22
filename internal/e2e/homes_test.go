package e2e_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// The provider never creates a home: Home Assistant does. An example that
// looks a home up by name, or selects homes by the start of their name,
// gets one registered by the test, under the name the copy of the example
// asks for.

var (
	homeByName    = regexp.MustCompile(`data "watchfor_home" "[a-z0-9_]+" \{\s*name\s*=\s*"([^"]+)"`)
	homesByPrefix = regexp.MustCompile(`startswith\(h\.name, "([^"]+)"\)`)
)

// uniqueHomePrefixes gives the name prefix an example selects homes by the
// prefix of this run.
func uniqueHomePrefixes(text, prefix string) string {
	return homesByPrefix.ReplaceAllString(text, `startswith(h.name, "`+prefix+`${1}")`)
}

// exampleHomes returns the names of the homes an example expects.
func exampleHomes(example string) []string {
	var names []string
	for _, m := range homeByName.FindAllStringSubmatch(example, -1) {
		names = append(names, m[1])
	}
	for _, m := range homesByPrefix.FindAllStringSubmatch(example, -1) {
		names = append(names, m[1]+"1")
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// registerExampleHomes registers the homes an example expects. They are
// deleted after the example is destroyed.
func registerExampleHomes(t *testing.T, example string) {
	t.Helper()
	for _, name := range exampleHomes(example) {
		acctest.RegisterHome(t, name)
	}
}

// TestAdoptHome is TestAdoptExisting for the two resources of a home, which
// no configuration can create: a home whose settings and alerting were
// changed elsewhere is adopted with generated configuration, the plan has
// nothing but the two imports, and after them it is empty. Terraform 1.14
// and later find the home with the list resource examples; other CLIs
// import by ID.
func TestAdoptHome(t *testing.T) {
	setup(t)
	ctx := context.Background()
	c := acctest.Client(t)
	prefix := acctest.TimedName() + "-"
	home := acctest.RegisterHome(t, prefix+"Rental 1")
	if _, err := c.UpdateHome(ctx, home.ID, client.HomeUpdate{QuietStart: client.Value("22:00"), QuietEnd: client.Value("07:00"), GoneSeverity: client.Value("off")}); err != nil {
		t.Fatal(err)
	}
	off, digest := false, "digest"
	if _, err := c.UpdateHomeAlerting(ctx, home.ID, client.HomeAlertingUpdate{
		Rows: []client.HomeAlertRow{{RowKey: "watches", HomeAlertSetting: client.HomeAlertSetting{ContactGroupIDs: []string{}}}},
		Overrides: []client.HomeCheckOverrideUpdate{
			{Key: "zigbee", HomeAlertSetting: client.HomeAlertSetting{Enabled: &off}},
			{Key: "leak", HomeAlertSetting: client.HomeAlertSetting{GoneSeverity: &digest, ContactGroupIDs: []string{}}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	types := []string{"watchfor_home_settings", "watchfor_home_alerting"}
	w := newWorkdir(t, nil)
	w.write("versions.tf", requiredProviders)
	if version := cliVersion(t); version.openTofu || version.before(1, 14) {
		var imports strings.Builder
		for _, typ := range types {
			fmt.Fprintf(&imports, "import {\n  to = %s.adopted\n  id = %q\n}\n\n", typ, home.ID)
		}
		w.write("imports.tf", imports.String())
		w.mustRun("plan", "-generate-config-out=generated.tf", "-no-color")
	} else {
		for _, typ := range types {
			example, err := os.ReadFile(filepath.Join(repoRoot(), "examples", "list-resources", typ, "list-resource.tfquery.hcl"))
			if err != nil {
				t.Fatal(err)
			}
			w.write(typ+".tfquery.hcl", pointFilters(string(example), prefix))
		}
		out := w.mustRun("query", "-no-color", "-json", "-generate-config-out=generated.tf")
		for _, typ := range types {
			if got := queryResults(t, out, typ); got != 1 {
				t.Errorf("the example found %d %s of this test, want 1:\n%s", got, typ, out)
			}
		}
	}
	generated, err := os.ReadFile(filepath.Join(w.dir, "generated.tf"))
	if err != nil {
		t.Fatalf("no configuration was generated: %v", err)
	}
	for text, want := range map[string]int{"check_override {": 2, `resource "watchfor_home_`: 2, "watches {": 1} {
		if got := strings.Count(string(generated), text); got != want {
			t.Errorf("the generated configuration has %d × %q, want %d:\n%s", got, text, want, generated)
		}
	}
	expectOnlyImports(t, w, len(types))
	w.mustRun("apply", "-auto-approve", "-no-color")
	w.expectNoChanges("after adopting the home")
}

// The guide's example applies cleanly when its filter selects no home at
// all, so the test must know that it registers one the filter selects.
func TestExampleHomeNames(t *testing.T) {
	guide, err := os.ReadFile(filepath.Join(repoRoot(), "examples", "guides", "homes", "main.tf"))
	if err != nil {
		t.Fatal(err)
	}
	if got := exampleHomes(uniqueHomePrefixes(string(guide), "x-")); len(got) != 1 || got[0] != "x-Rental 1" {
		t.Errorf("the guide's example gets the homes %q, want one x-Rental 1", got)
	}
	for _, dir := range []string{"data-sources/watchfor_home", "resources/watchfor_home_settings", "resources/watchfor_home_alerting"} {
		files, err := filepath.Glob(filepath.Join(repoRoot(), "examples", dir, "*e.tf"))
		if err != nil || len(files) != 1 {
			t.Fatalf("%s: %v, %v", dir, files, err)
		}
		example, err := os.ReadFile(files[0])
		if err != nil {
			t.Fatal(err)
		}
		if got := exampleHomes(nameLine.ReplaceAllString(string(example), "${1}x-")); len(got) != 1 || got[0] != "x-Cabin" {
			t.Errorf("%s gets the homes %q, want one x-Cabin", dir, got)
		}
	}
}
