// Package e2e runs the provider the way a user does: a built binary, the
// real Terraform or OpenTofu CLI, and configurations from this repository.
//
// It covers what the resource acceptance tests cannot:
//
//   - every example under examples/ is applied, and the plan that follows
//     must be empty;
//   - a monitor of every type is created, the plan that follows must be
//     empty, and after importing all of them with a configuration generated
//     by `plan -generate-config-out` the plan must be empty again.
//
// The tests run only with TF_ACC=1, against the API named by
// WATCHFOR_API_URL with the key WATCHFOR_API_KEY (see internal/acctest).
// The CLI is TF_ACC_TERRAFORM_PATH, or `terraform` from PATH.
package e2e_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
)

const (
	requiredProviders = `terraform {
  required_providers {
    watchfor = {
      source = "watchfor-io/watchfor"
    }
  }
}
`
	commandTimeout = 15 * time.Minute
)

var (
	buildOnce sync.Once
	cliConfig string
	errBuild  error
)

// monitorResources matches the monitor resources of a configuration.
var monitorResources = regexp.MustCompile(`resource "watchfor_[a-z0-9_]+_monitor" "`)

// setup builds the provider once and returns the CLI configuration file
// that makes Terraform use that binary for watchfor-io/watchfor.
func setup(t *testing.T) string {
	t.Helper()
	if os.Getenv("TF_ACC") == "" {
		t.Skip("end-to-end test: set TF_ACC=1 and the WATCHFOR_* variables to run it")
	}
	acctest.PreCheck(t)
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "watchfor-e2e-")
		if err != nil {
			errBuild = err
			return
		}
		build := exec.Command("go", "build", "-o", filepath.Join(dir, "terraform-provider-watchfor"), ".")
		build.Dir = repoRoot()
		if out, err := build.CombinedOutput(); err != nil {
			errBuild = fmt.Errorf("building the provider: %w\n%s", err, out)
			return
		}
		cliConfig = filepath.Join(dir, "cli.tfrc")
		errBuild = os.WriteFile(cliConfig, []byte(fmt.Sprintf(
			"provider_installation {\n  dev_overrides {\n    \"watchfor-io/watchfor\" = %q\n  }\n  direct {}\n}\n", dir)), 0o600)
	})
	if errBuild != nil {
		t.Fatal(errBuild)
	}
	return cliConfig
}

func repoRoot() string {
	wd, err := os.Getwd()
	if err != nil {
		panic(err)
	}
	return filepath.Dir(filepath.Dir(wd))
}

// workdir is a directory with a configuration and the CLI to run in it.
type workdir struct {
	t   *testing.T
	dir string
	env []string
	// beforeDestroy, when set, runs before the configuration is destroyed
	// at the end of the test.
	beforeDestroy func()
}

func newWorkdir(t *testing.T, vars map[string]string) *workdir {
	t.Helper()
	cfg := setup(t)
	w := &workdir{t: t, dir: t.TempDir()}
	w.env = append(os.Environ(),
		"TF_CLI_CONFIG_FILE="+cfg,
		"TF_IN_AUTOMATION=1",
		"TF_INPUT=0",
		"CHECKPOINT_DISABLE=1",
	)
	for k, v := range vars {
		w.env = append(w.env, "TF_VAR_"+k+"="+v)
	}
	return w
}

func (w *workdir) write(name, content string) {
	w.t.Helper()
	if err := os.WriteFile(filepath.Join(w.dir, name), []byte(content), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

// run executes the CLI and returns its output and exit code.
func (w *workdir) run(args ...string) (string, int) {
	w.t.Helper()
	binary := os.Getenv("TF_ACC_TERRAFORM_PATH")
	if binary == "" {
		binary = "terraform"
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir, cmd.Env = w.dir, w.env
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return out.String(), 0
	case errors.As(err, &exit):
		return out.String(), exit.ExitCode()
	default:
		w.t.Fatalf("running %s %s: %v\n%s", binary, strings.Join(args, " "), err, out.String())
		return "", -1
	}
}

func (w *workdir) mustRun(args ...string) string {
	w.t.Helper()
	out, code := w.run(args...)
	if code != 0 {
		w.t.Fatalf("%s failed with exit code %d:\n%s", strings.Join(args, " "), code, out)
	}
	return out
}

// apply applies the configuration, registers its destruction and returns
// what the CLI printed.
func (w *workdir) apply() string {
	w.t.Helper()
	w.t.Cleanup(func() {
		if w.beforeDestroy != nil {
			w.beforeDestroy()
		}
		if out, code := w.run("destroy", "-auto-approve", "-no-color"); code != 0 {
			w.t.Errorf("destroy failed; objects may be left behind (make sweep removes them):\n%s", out)
		}
	})
	return w.mustRun("apply", "-auto-approve", "-no-color")
}

// expectNoChanges fails unless `plan` finds nothing to do. This is the
// property the whole provider is built around: what was applied, or
// imported, is what the configuration says.
func (w *workdir) expectNoChanges(when string) {
	w.t.Helper()
	out, code := w.run("plan", "-detailed-exitcode", "-no-color")
	switch code {
	case 0:
	case 2:
		w.t.Fatalf("the plan %s is not empty:\n%s", when, out)
	default:
		w.t.Fatalf("plan %s failed with exit code %d:\n%s", when, code, out)
	}
}

// expectNoResourceChanges is expectNoChanges for a configuration whose
// outputs show live data: the plan may change outputs, and nothing else.
func (w *workdir) expectNoResourceChanges(when string) {
	w.t.Helper()
	out, code := w.run("plan", "-detailed-exitcode", "-no-color", "-out=e2e.tfplan")
	switch code {
	case 0:
		return
	case 2:
	default:
		w.t.Fatalf("plan %s failed with exit code %d:\n%s", when, code, out)
	}
	var plan struct {
		ResourceChanges []struct {
			Address string `json:"address"`
			Change  struct {
				Actions []string `json:"actions"`
			} `json:"change"`
		} `json:"resource_changes"`
	}
	if err := json.Unmarshal([]byte(w.mustRun("show", "-json", "e2e.tfplan")), &plan); err != nil {
		w.t.Fatalf("reading the plan %s: %v", when, err)
	}
	for _, rc := range plan.ResourceChanges {
		if len(rc.Change.Actions) != 1 || (rc.Change.Actions[0] != "no-op" && rc.Change.Actions[0] != "read") {
			w.t.Fatalf("the plan %s changes %s (%v):\n%s", when, rc.Address, rc.Change.Actions, out)
		}
	}
}

var (
	variableStart = regexp.MustCompile(`(?m)^variable\s+"([a-z0-9_]+)"\s*\{`)
	defaultLine   = regexp.MustCompile(`(?m)^\s*default\s*=`)
	nameLine      = regexp.MustCompile(`(?m)^(\s*name\s*=\s*")`)
	nameFromKey   = regexp.MustCompile(`(?m)^(\s*name\s*=\s*)each\.key\s*$`)
	actionBlock   = regexp.MustCompile(`(?m)^action\s+"`)
)

// TestExamples applies every example of the documentation and expects the
// plan that follows to be empty.
//
// Examples are copied, never run in place. Two things are changed in the
// copy: object names get the acceptance-test prefix and a random part, so
// that anything left behind can be swept and two runs at the same time do
// not claim the same name, and variables without a default get a
// placeholder.
//
// An example with an action block runs only where the CLI has actions
// (Terraform 1.14 and later).
func TestExamples(t *testing.T) {
	setup(t)
	root := filepath.Join(repoRoot(), "examples")
	var dirs []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".tf" {
			return err
		}
		if dir := filepath.Dir(path); len(dirs) == 0 || dirs[len(dirs)-1] != dir {
			dirs = append(dirs, dir)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) == 0 {
		t.Fatal("no examples found")
	}
	sort.Strings(dirs)

	for _, dir := range dirs {
		rel, _ := filepath.Rel(root, dir)
		t.Run(filepath.ToSlash(rel), func(t *testing.T) {
			files, err := filepath.Glob(filepath.Join(dir, "*.tf"))
			if err != nil {
				t.Fatal(err)
			}
			if !runsAlone(t, files) {
				t.Parallel()
			}
			vars := map[string]string{}
			var all strings.Builder
			w := newWorkdir(t, nil)
			// The prefix carries the time: some objects have no creation
			// time in the API, and their sweepers read it from the name.
			prefix := acctest.TimedName() + "-"
			for _, file := range files {
				// import-by-string-id.tf is documentation for an import
				// block with a placeholder ID, not part of the example.
				if strings.HasPrefix(filepath.Base(file), "import") {
					continue
				}
				content, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				text := uniqueIdentities(nameLine.ReplaceAllString(string(content), "${1}"+prefix), prefix)
				// `name = each.key` (a for_each example): the same prefix. "$$"
				// is a literal dollar sign in a replacement.
				text = nameFromKey.ReplaceAllString(text, "${1}\""+prefix+"$${each.key}\"")
				text = uniqueStatusPageSlugs(text, prefix) // status_page_test.go
				text = uniqueHomePrefixes(text, prefix)    // homes_test.go
				for _, name := range variablesWithoutDefault(text) {
					vars[name] = placeholder(t, name)
				}
				w.write(filepath.Base(file), text)
				all.WriteString(text)
			}
			borrowOrganizationState(t, all.String())
			w.beforeDestroy = borrowOrganizationDefaults(t, all.String())
			if actionBlock.MatchString(all.String()) && !hasActions(t) {
				t.Skip("the example uses an action; this CLI has none (actions need Terraform 1.14 or later)")
			}
			if !strings.Contains(all.String(), "required_providers") {
				w.write("e2e_versions.tf", requiredProviders)
			}
			for k, v := range vars {
				w.env = append(w.env, "TF_VAR_"+k+"="+v)
			}

			w.mustRun("validate", "-no-color")
			registerExampleHomes(t, all.String()) // homes_test.go
			w.apply()
			if strings.HasPrefix(filepath.ToSlash(rel), "data-sources/") {
				// A data source example prints what the organization has,
				// and other runs change that while this one looks: its
				// outputs may differ from one plan to the next. Its
				// resources may not.
				w.expectNoResourceChanges("after applying the example")
			} else {
				w.expectNoChanges("after applying the example")
			}
		})
	}
}

// hasActions reports whether the CLI under test has actions: Terraform
// 1.14 and later. OpenTofu has none.
func hasActions(t *testing.T) bool {
	t.Helper()
	out, _ := newWorkdir(t, nil).run("version", "-json")
	var v struct {
		Version string `json:"terraform_version"`
	}
	if strings.Contains(out, "OpenTofu") || json.Unmarshal([]byte(out), &v) != nil {
		return false
	}
	var major, minor int
	if _, err := fmt.Sscanf(v.Version, "%d.%d.", &major, &minor); err != nil {
		return false
	}
	return major > 1 || (major == 1 && minor >= 14)
}

// runsAlone reports whether an example must not run next to the others.
// Such an example is not parallel: it runs to its end before the parallel
// ones start.
//
//   - An example with an on-call schedule: a plan allows a handful of
//     schedules, and the runs on every CLI share them.
//   - An example that moves a default of the organization: every monitor or
//     channel another example creates meanwhile would get that default, and
//     hold on to it when this example is destroyed.
//   - An example with a home or a group of sandboxes: a plan has room for a
//     few of each only.
func runsAlone(t *testing.T, files []string) bool {
	t.Helper()
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(content), `resource "watchfor_on_call_schedule"`) || strings.Contains(string(content), `resource "watchfor_default_`) ||
			strings.Contains(string(content), `resource "watchfor_sandbox_group"`) ||
			homeByName.Match(content) || homesByPrefix.Match(content) {
			return true
		}
	}
	return false
}

// isOpenTofu reports whether the CLI under test is OpenTofu.
func isOpenTofu(t *testing.T) bool {
	t.Helper()
	out, _ := newWorkdir(t, nil).run("version")
	return strings.Contains(out, "OpenTofu")
}

// variablesWithoutDefault returns the variables of a configuration that
// must be given a value. A variable block can contain braces of its own
// (an object type, a default), so its end is found by counting them.
func variablesWithoutDefault(config string) []string {
	var names []string
	for _, m := range variableStart.FindAllStringSubmatchIndex(config, -1) {
		name, body := config[m[2]:m[3]], config[m[1]:]
		depth, end := 1, len(body)
		for i, ch := range body {
			switch ch {
			case '{':
				depth++
			case '}':
				depth--
			}
			if depth == 0 {
				end = i
				break
			}
		}
		if !defaultLine.MatchString(body[:end]) {
			names = append(names, name)
		}
	}
	return names
}

// placeholder is the value an example's variable gets. The API checks the
// form of a private key, so that one is a real (throwaway) key.
func placeholder(t *testing.T, variable string) string {
	t.Helper()
	switch {
	case strings.Contains(variable, "private_key"):
	case strings.HasSuffix(variable, "_url"):
		// A delivery address is unique: the API refuses a second webhook
		// channel for the same URL, contact groups and severities.
		return "https://example.com/" + acctest.RandomName()
	case strings.HasSuffix(variable, "_topic"), strings.HasSuffix(variable, "_key"):
		return acctest.RandomName()
	case strings.HasSuffix(variable, "_emails"):
		// People who are on call: members of the test organization, as a
		// list in the JSON form Terraform takes from the environment.
		var emails []string
		for _, m := range acctest.Members(t, 3)[:3] {
			emails = append(emails, m.Email)
		}
		list, err := json.Marshal(emails)
		if err != nil {
			t.Fatal(err)
		}
		return string(list)
	default:
		return "tf-acc-example-value"
	}
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

// TestAllMonitorTypes creates a monitor of every type, expects an empty
// plan, imports all of them into a second working directory with a configuration
// Terraform generates, and expects an empty plan there too.
func TestAllMonitorTypes(t *testing.T) {
	setup(t)
	config, err := os.ReadFile(filepath.Join("testdata", "all-types", "main.tf"))
	if err != nil {
		t.Fatal(err)
	}

	vars := map[string]string{"name_prefix": acctest.RandomName() + "-"}
	// OpenTofu (seen with 1.13.11) cannot generate configuration for a map
	// of objects whose keys are URLs: `plan -generate-config-out` ends with
	// "Invalid expression". That is the CLI, not the provider; Terraform
	// writes the same state out correctly. The seo monitor is created
	// without `expect` there, so that every type is still imported.
	if isOpenTofu(t) {
		t.Log("OpenTofu: seo.expect is left out; its config generation fails on a map of objects keyed by URL")
		vars["map_of_objects"] = "false"
	}
	created := newWorkdir(t, vars)
	created.write("main.tf", string(config))
	created.write("versions.tf", requiredProviders)
	created.mustRun("validate", "-no-color")
	created.apply()
	created.expectNoChanges("after creating a monitor of every type")

	var ids map[string]string
	if err := json.Unmarshal([]byte(created.mustRun("output", "-json", "monitor_ids")), &ids); err != nil {
		t.Fatalf("reading the monitor IDs: %v", err)
	}
	if want := monitorResources.FindAllString(string(config), -1); len(ids) != len(want) {
		t.Fatalf("the configuration has %d monitors but outputs %d IDs", len(want), len(ids))
	}

	// A second working directory knows nothing but the IDs. Its state is thrown
	// away; the first one destroys the monitors.
	types := make([]string, 0, len(ids))
	for typ := range ids {
		types = append(types, typ)
	}
	sort.Strings(types)
	var imports strings.Builder
	for _, typ := range types {
		fmt.Fprintf(&imports, "import {\n  to = watchfor_%s_monitor.%s\n  id = %q\n}\n\n", typ, typ, ids[typ])
	}
	imported := newWorkdir(t, nil)
	imported.write("versions.tf", requiredProviders)
	imported.write("imports.tf", imports.String())
	imported.mustRun("plan", "-generate-config-out=generated.tf", "-no-color")
	generated, err := os.ReadFile(filepath.Join(imported.dir, "generated.tf"))
	if err != nil {
		t.Fatalf("no configuration was generated: %v", err)
	}
	for _, typ := range types {
		if !strings.Contains(string(generated), fmt.Sprintf("resource \"watchfor_%s_monitor\" %q", typ, typ)) {
			t.Errorf("the generated configuration has no monitor %q", typ)
		}
	}
	// Credentials must not come back from the API into a generated file.
	if strings.Contains(string(generated), "tf-acc-not-a-real-secret") {
		t.Error("the generated configuration contains a credential that was sent to the API")
	}
	imported.mustRun("apply", "-auto-approve", "-no-color")
	imported.expectNoChanges("after importing every monitor type with a generated configuration")
}

// TestAllChannelTypes is TestAllMonitorTypes for notification channels: a
// channel of every type is created, the plan that follows is empty, and
// after importing all of them with a generated configuration the plan is
// empty again.
//
// The import is the hard part for channels. The API never returns a
// credential and masks delivery addresses, so the generated configuration
// has neither, and must still be valid and change nothing.
func TestAllChannelTypes(t *testing.T) {
	setup(t)
	config, err := os.ReadFile(filepath.Join("testdata", "all-channel-types", "main.tf"))
	if err != nil {
		t.Fatal(err)
	}
	unique := strings.TrimPrefix(acctest.RandomName(), acctest.NamePrefix)
	created := newWorkdir(t, map[string]string{"name_prefix": acctest.RandomName() + "-", "unique": unique})
	created.write("main.tf", string(config))
	created.write("versions.tf", requiredProviders)
	created.mustRun("validate", "-no-color")
	// The channels are switched off and most deliver for no contact group.
	// The API says so with each of them, and the user must see it.
	if out := created.apply(); !strings.Contains(out, "Notification channel saved with a warning") {
		t.Errorf("the apply shows none of the API's warnings about channels that deliver nothing:\n%s", out)
	}
	created.expectNoChanges("after creating a channel of every type")

	var ids map[string]int64
	if err := json.Unmarshal([]byte(created.mustRun("output", "-json", "channel_ids")), &ids); err != nil {
		t.Fatalf("reading the channel IDs: %v", err)
	}
	if want := strings.Count(string(config), `resource "watchfor_notification_channel"`); len(ids) != want {
		t.Fatalf("the configuration has %d channels but outputs %d IDs", want, len(ids))
	}

	types := make([]string, 0, len(ids))
	for typ := range ids {
		types = append(types, typ)
	}
	sort.Strings(types)
	var imports strings.Builder
	for _, typ := range types {
		fmt.Fprintf(&imports, "import {\n  to = watchfor_notification_channel.%s\n  id = \"%d\"\n}\n\n", typ, ids[typ])
	}
	imported := newWorkdir(t, nil)
	imported.write("versions.tf", requiredProviders)
	imported.write("imports.tf", imports.String())
	imported.mustRun("plan", "-generate-config-out=generated.tf", "-no-color")
	generated, err := os.ReadFile(filepath.Join(imported.dir, "generated.tf"))
	if err != nil {
		t.Fatalf("no configuration was generated: %v", err)
	}
	for _, typ := range types {
		if !strings.Contains(string(generated), fmt.Sprintf("resource \"watchfor_notification_channel\" %q", typ)) {
			t.Errorf("the generated configuration has no channel %q", typ)
		}
	}
	// Neither a credential nor a delivery address comes back from the API.
	if strings.Contains(string(generated), "tf-acc-not-a-real-secret") {
		t.Error("the generated configuration contains a credential that was sent to the API")
	}
	for _, address := range []string{"gotify.example.com", "ntfy.example.com", "hooks.example.com"} {
		if strings.Contains(string(generated), address) {
			t.Errorf("the generated configuration contains the delivery address %s, which the API masks", address)
		}
	}
	imported.mustRun("apply", "-auto-approve", "-no-color")
	imported.expectNoChanges("after importing every channel type with a generated configuration")
}
