package e2e_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
)

// TestOnCallImport is the import round trip for on-call: a schedule with
// every kind of layer, a policy with every kind of target and the contact
// group that starts it are created, the plan that follows is empty, and
// after importing them with a generated configuration the plan is empty
// again.
//
// What makes this the hard case: layers, steps and targets are ordered
// blocks, and the generated configuration must come out in the same order,
// without the values the API fills in by itself.
func TestOnCallImport(t *testing.T) {
	setup(t)
	config, err := os.ReadFile(filepath.Join("testdata", "on-call", "main.tf"))
	if err != nil {
		t.Fatal(err)
	}
	var memberIDs []string
	for _, m := range acctest.Members(t, 3)[:3] {
		memberIDs = append(memberIDs, m.ID)
	}
	members, err := json.Marshal(memberIDs)
	if err != nil {
		t.Fatal(err)
	}

	created := newWorkdir(t, map[string]string{"name_prefix": acctest.TimedName() + "-", "member_ids": string(members)})
	created.write("main.tf", string(config))
	created.write("versions.tf", requiredProviders)
	created.mustRun("validate", "-no-color")
	created.apply()
	created.expectNoChanges("after creating the on-call objects")

	var ids map[string]string
	if err := json.Unmarshal([]byte(created.mustRun("output", "-json", "ids")), &ids); err != nil {
		t.Fatalf("reading the IDs: %v", err)
	}

	// A second working directory knows nothing but the IDs. Its state is
	// thrown away; the first one destroys the objects.
	imported := newWorkdir(t, nil)
	imported.write("versions.tf", requiredProviders)
	imported.write("imports.tf", fmt.Sprintf(`import {
  to = watchfor_on_call_schedule.primary
  id = %q
}

import {
  to = watchfor_escalation_policy.critical
  id = %q
}

import {
  to = watchfor_contact_group.team
  id = %q
}
`, ids["schedule"], ids["policy"], ids["group"]))
	imported.mustRun("plan", "-generate-config-out=generated.tf", "-no-color")
	generated, err := os.ReadFile(filepath.Join(imported.dir, "generated.tf"))
	if err != nil {
		t.Fatalf("no configuration was generated: %v", err)
	}
	text := string(generated)
	for _, want := range []string{
		`resource "watchfor_on_call_schedule" "primary"`,
		`resource "watchfor_escalation_policy" "critical"`,
		`timezone`, `America/Argentina/Buenos_Aires`,
		`layer {`, `restrictions {`, `step {`, `target {`,
		`escalation_policy_id`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the generated configuration has no %s:\n%s", want, text)
		}
	}
	if got := strings.Count(text, "layer {"); got != 3 {
		t.Errorf("the generated configuration has %d layer blocks, want 3", got)
	}
	// The layers come out in the order they were written.
	if weekly, custom := strings.Index(text, `"weekly"`), strings.Index(text, `"custom"`); weekly < 0 || custom < weekly {
		t.Errorf("the generated layers are not in the order of the schedule:\n%s", text)
	}
	imported.mustRun("apply", "-auto-approve", "-no-color")
	imported.expectNoChanges("after importing the on-call objects with a generated configuration")
}
