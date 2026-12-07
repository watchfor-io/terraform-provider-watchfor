package e2e_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
)

// TestStatusPageImport creates a status page with components of every
// kind, their order and announcements, expects an empty plan, imports all
// of it into a second working directory with a configuration the CLI
// generates, and expects an empty plan there too.
//
// This is where the parts of these resources that the acceptance tests
// cannot reach are proven: single nested blocks in generated configuration,
// a password that is not imported and must not be removed by the generated
// configuration, and lists that are empty on the server.
func TestStatusPageImport(t *testing.T) {
	setup(t)
	config, err := os.ReadFile(filepath.Join("testdata", "status-page", "main.tf"))
	if err != nil {
		t.Fatal(err)
	}

	created := newWorkdir(t, map[string]string{"prefix": acctest.RandomName() + "-"})
	created.write("main.tf", string(config))
	created.write("versions.tf", requiredProviders)
	created.mustRun("validate", "-no-color")
	created.apply()
	created.expectNoChanges("after creating the status page")

	var ids map[string]string
	if err := json.Unmarshal([]byte(created.mustRun("output", "-json", "import_ids")), &ids); err != nil {
		t.Fatalf("reading the import IDs: %v", err)
	}
	// Everything but the monitor is imported.
	if want := strings.Count(string(config), "\nresource \"watchfor_status_page"); len(ids) != want {
		t.Fatalf("the configuration has %d status page resources but outputs %d import IDs", want, len(ids))
	}

	// A second working directory knows nothing but the IDs. Its state is
	// thrown away; the first one destroys the page.
	addresses := make([]string, 0, len(ids))
	for address := range ids {
		addresses = append(addresses, address)
	}
	sort.Strings(addresses)
	var imports strings.Builder
	for _, address := range addresses {
		fmt.Fprintf(&imports, "import {\n  to = %s\n  id = %q\n}\n\n", address, ids[address])
	}
	imported := newWorkdir(t, nil)
	imported.write("versions.tf", requiredProviders)
	imported.write("imports.tf", imports.String())
	imported.mustRun("plan", "-generate-config-out=generated.tf", "-no-color")
	raw, err := os.ReadFile(filepath.Join(imported.dir, "generated.tf"))
	if err != nil {
		t.Fatalf("no configuration was generated: %v", err)
	}
	generated := string(raw)
	for _, address := range addresses {
		typ, name, _ := strings.Cut(address, ".")
		if !strings.Contains(generated, fmt.Sprintf("resource %q %q", typ, name)) {
			t.Errorf("the generated configuration has no %s", address)
		}
	}
	// The password must not come back from the API into a generated file.
	if strings.Contains(generated, "tf-acc-not-a-real-secret") {
		t.Error("the generated configuration contains the password that was sent to the API")
	}
	// An external service is written as a block.
	if !strings.Contains(generated, "third_party {") {
		t.Errorf("the generated configuration has no third_party block:\n%s", generated)
	}

	imported.mustRun("apply", "-auto-approve", "-no-color")
	imported.expectNoChanges("after importing the status page with a generated configuration")

	// The generated configuration sets no password, and the import did not
	// manage one: the page must still have it.
	var state struct {
		Values struct {
			RootModule struct {
				Resources []struct {
					Address string         `json:"address"`
					Values  map[string]any `json:"values"`
				} `json:"resources"`
			} `json:"root_module"`
		} `json:"values"`
	}
	if err := json.Unmarshal([]byte(imported.mustRun("show", "-json")), &state); err != nil {
		t.Fatalf("reading the imported state: %v", err)
	}
	found := false
	for _, r := range state.Values.RootModule.Resources {
		if r.Address != "watchfor_status_page.page" {
			continue
		}
		found = true
		if r.Values["password_protected"] != true {
			t.Errorf("the imported page lost its password: password_protected = %v", r.Values["password_protected"])
		}
		if r.Values["password"] != nil || r.Values["password_wo_version"] != nil {
			t.Errorf("the import invented password attributes: %v, %v", r.Values["password"], r.Values["password_wo_version"])
		}
	}
	if !found {
		t.Error("the imported state has no watchfor_status_page.page")
	}
}
