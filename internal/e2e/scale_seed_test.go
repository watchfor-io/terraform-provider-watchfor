package e2e_test

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/stubapi"
)

// scaleSeed lets several scale runs share one set of existing monitors:
// WATCHFOR_SCALE_SEED names a directory. The first run creates the monitors
// as usual and saves the stub's data and the state there; a later run loads
// both and measures only the plan with nothing to change. Creating many
// thousands of monitors takes a long time on Terraform's side (its per-resource
// work grows with the size of the state), which the plan measurement does
// not need.
type scaleSeed struct{ dir string }

func newScaleSeed() *scaleSeed {
	dir := os.Getenv("WATCHFOR_SCALE_SEED")
	if dir == "" {
		return nil
	}
	return &scaleSeed{dir: dir}
}

func (s *scaleSeed) exists() bool {
	if s == nil {
		return false
	}
	_, errState := os.Stat(filepath.Join(s.dir, "terraform.tfstate"))
	_, errStub := os.Stat(filepath.Join(s.dir, "stub.json"))
	return errState == nil && errStub == nil
}

// load fills the stub and writes the state into work, marked as written by
// the CLI about to run (state format 4 is the same for every CLI tested;
// only the version check differs).
func (s *scaleSeed) load(t *testing.T, stub *stubapi.Server, work, cliVersion string) {
	t.Helper()
	if err := stub.Load(filepath.Join(s.dir, "stub.json")); err != nil {
		t.Fatal(err)
	}
	state, err := os.ReadFile(filepath.Join(s.dir, "terraform.tfstate"))
	if err != nil {
		t.Fatal(err)
	}
	version := regexp.MustCompile(`v(\d+\.\d+\.\d+)`).FindStringSubmatch(cliVersion)
	if version == nil {
		t.Fatalf("no version in %q", cliVersion)
	}
	state = regexp.MustCompile(`"terraform_version": "[^"]*"`).ReplaceAll(state, []byte(`"terraform_version": "`+version[1]+`"`))
	if err := os.WriteFile(filepath.Join(work, "terraform.tfstate"), state, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (s *scaleSeed) save(t *testing.T, stub *stubapi.Server, work string) {
	t.Helper()
	if s == nil {
		return
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := stub.Save(filepath.Join(s.dir, "stub.json")); err != nil {
		t.Fatal(err)
	}
	state, err := os.ReadFile(filepath.Join(work, "terraform.tfstate"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.dir, "terraform.tfstate"), state, 0o600); err != nil {
		t.Fatal(err)
	}
}
