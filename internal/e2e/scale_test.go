package e2e_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/stubapi"
)

// TestScaleWithStub measures Terraform and the provider with many monitors
// against an in-memory stand-in for the API (internal/stubapi): no request
// limit, no network, so what is measured is the CLI and the provider.
//
// One organization-sized configuration, the pattern the "Large
// organizations" guide recommends: one watchfor_http_monitor per site from one
// map, the status codes and the alerting numbers on the monitor, no
// resource that refers to another per instance. Steps: create a tenth; add
// the rest (the measured create); plan them all (the measured refresh, which
// must find nothing to change).
//
// Runs only with WATCHFOR_SCALE=1: it is slow and memory-hungry; opt-in.
// WATCHFOR_SCALE_N sets the total (default 5,000); WATCHFOR_SCALE_FIRST,
// how many the first apply creates (default a tenth); WATCHFOR_SCALE_OUT, a
// file the result table is appended to; WATCHFOR_SCALE_SEED, a directory
// that keeps the created monitors for the next run (scale_seed_test.go);
// WATCHFOR_SCALE_CREATE_PROBE, a number of creates whose plan and first
// write are measured in an empty state.
func TestScaleWithStub(t *testing.T) {
	if os.Getenv("WATCHFOR_SCALE") == "" {
		t.Skip("scale test: set WATCHFOR_SCALE=1 (and TF_ACC_TERRAFORM_PATH) to run it")
	}
	total := 5000
	if v := os.Getenv("WATCHFOR_SCALE_N"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 10 {
			t.Fatalf("WATCHFOR_SCALE_N=%q is not a number of at least 10", v)
		}
		total = n
	}
	first := total / 10
	if v := os.Getenv("WATCHFOR_SCALE_FIRST"); v != "" {
		// Create this many in the first apply; all of them skips the
		// second create.
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > total {
			t.Fatalf("WATCHFOR_SCALE_FIRST=%q is not a number between 1 and the total", v)
		}
		first = n
	}

	stub := stubapi.New()
	srv := httptest.NewServer(stub.Handler())
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	bin := filepath.Join(dir, "plugins")
	build := exec.Command("go", "build", "-o", filepath.Join(bin, "terraform-provider-watchfor"), ".")
	build.Dir = repoRoot()
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the provider: %v\n%s", err, out)
	}
	cliConfig := filepath.Join(dir, "cli.tfrc")
	if err := os.WriteFile(cliConfig, []byte(fmt.Sprintf(
		"provider_installation {\n  dev_overrides {\n    \"watchfor-io/watchfor\" = %q\n  }\n  direct {}\n}\n", bin)), 0o600); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(dir, "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "main.tf"), []byte(scaleConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	cli := os.Getenv("TF_ACC_TERRAFORM_PATH")
	if cli == "" {
		cli = "terraform"
	}
	env := append(os.Environ(),
		"TF_CLI_CONFIG_FILE="+cliConfig, "TF_IN_AUTOMATION=1", "TF_INPUT=0", "CHECKPOINT_DISABLE=1",
		"WATCHFOR_API_URL="+srv.URL+"/api/v1",
		"WATCHFOR_API_KEY=wf_live_0123456789abcdef0123456789abcdef01234567",
	)
	version := strings.SplitN(strings.TrimSpace(mustOutput(t, cli, "version")), "\n", 2)[0]

	var rows []string
	step := func(label string, n int, expectChanges bool, args ...string) {
		t.Helper()
		writesBefore := stub.FirstWrite.Load()
		stub.FirstWrite.Store(0)
		start := time.Now()
		m, out, code := measure(t, work, env, cli, append(args, "-var", "n="+strconv.Itoa(n))...)
		elapsed := time.Since(start)
		if code != 0 && (!expectChanges || code != 2) {
			t.Fatalf("%s failed with exit code %d:\n%s", label, code, tail(out, 40))
		}
		if !expectChanges && code == 2 {
			t.Fatalf("%s: the plan is not empty:\n%s", label, tail(out, 40))
		}
		firstWrite := "-"
		if fw := stub.FirstWrite.Load(); fw != 0 {
			firstWrite = time.Unix(0, fw).Sub(start).Round(time.Second).String()
		} else if writesBefore != 0 {
			stub.FirstWrite.Store(writesBefore)
		}
		row := fmt.Sprintf("| %s | %s | %d | %s | %s | %d MB | %d MB | %d MB |",
			version, label, stub.Len(), elapsed.Round(time.Second), firstWrite, m.cli>>20, m.provider>>20, m.total>>20)
		rows = append(rows, row)
		t.Log(row)
	}
	if seed := newScaleSeed(); seed.exists() {
		seed.load(t, stub, work, version)
	} else {
		step("create "+strconv.Itoa(first), first, false, "apply", "-auto-approve", "-no-color")
		if first < total {
			step("create "+strconv.Itoa(total-first)+" more", total, false, "apply", "-auto-approve", "-no-color")
		}
		seed.save(t, stub, work)
	}
	step("plan "+strconv.Itoa(total)+", nothing to change", total, false, "plan", "-detailed-exitcode", "-no-color")

	// WATCHFOR_SCALE_CREATE_PROBE=N: in an empty state, the plan that
	// creates N monitors, and how long an apply of N takes to send its
	// first create (the apply is interrupted right after it).
	if v := os.Getenv("WATCHFOR_SCALE_CREATE_PROBE"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			t.Fatalf("WATCHFOR_SCALE_CREATE_PROBE=%q is not a positive number", v)
		}
		probe := filepath.Join(dir, "probe")
		if err := os.MkdirAll(probe, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(probe, "main.tf"), []byte(scaleConfig), 0o600); err != nil {
			t.Fatal(err)
		}
		vars := []string{"-var", "n=" + strconv.Itoa(n)}
		start := time.Now()
		m, out, code := measure(t, probe, env, cli, append([]string{"plan", "-detailed-exitcode", "-no-color"}, vars...)...)
		if code != 2 {
			t.Fatalf("the plan creating %d did not plan changes (exit %d):\n%s", n, code, tail(out, 40))
		}
		rows = append(rows, fmt.Sprintf("| %s | plan %d creates | %d | %s | - | %d MB | %d MB | %d MB |",
			version, n, n, time.Since(start).Round(time.Second), m.cli>>20, m.provider>>20, m.total>>20))
		t.Log(rows[len(rows)-1])

		stub.FirstWrite.Store(0)
		start = time.Now()
		m, out, _ = measureUntil(t, probe, env, cli, func() bool { return stub.FirstWrite.Load() != 0 },
			append([]string{"apply", "-auto-approve", "-no-color"}, vars...)...)
		fw := stub.FirstWrite.Load()
		if fw == 0 {
			t.Fatalf("the apply of %d sent no create:\n%s", n, tail(out, 40))
		}
		rows = append(rows, fmt.Sprintf("| %s | apply %d creates, until the first | %d | %s | %s | %d MB | %d MB | %d MB |",
			version, n, n, time.Since(start).Round(time.Second), time.Unix(0, fw).Sub(start).Round(100*time.Millisecond), m.cli>>20, m.provider>>20, m.total>>20))
		t.Log(rows[len(rows)-1])
	}

	table := "| CLI | Step | Monitors | Wall | First write | CLI peak RSS | Provider peak RSS | Together |\n| --- | --- | --- | --- | --- | --- | --- | --- |\n" +
		strings.Join(rows, "\n") + "\n"
	t.Log("\n" + table)
	if out := os.Getenv("WATCHFOR_SCALE_OUT"); out != "" {
		f, err := os.OpenFile(out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(strings.Join(rows, "\n") + "\n"); err != nil {
			t.Fatal(err)
		}
	}
}

const scaleConfig = `
terraform {
  required_providers {
    watchfor = {
      source = "watchfor-io/watchfor"
    }
  }
}

variable "n" {
  type = number
}

locals {
  # range() makes at most 1,024 values: thousands of blocks of 1,000.
  index = [for p in setproduct(range(ceil(var.n / 1000)), range(1000)) : p[0] * 1000 + p[1] if p[0] * 1000 + p[1] < var.n]
  sites = { for i in local.index : format("site-%05d", i) => format("https://site-%05d.example.com/", i) }
}

resource "watchfor_http_monitor" "site" {
  for_each = local.sites

  name                   = each.key
  target                 = each.value
  locations              = ["00000000-0000-4000-8000-0000000010c1"]
  tags                   = ["scale"]
  confirmation_threshold = 2

  settings {
    timeout_seconds       = 20
    accepted_status_codes = ["2xx", "3xx", "401"]
  }
}
`

type peaks struct{ cli, provider, total int64 }

// measure runs the CLI and samples the resident memory of it and of the
// provider process it starts, every 200 ms.
func measure(t *testing.T, dir string, env []string, cli string, args ...string) (peaks, string, int) {
	t.Helper()
	return measureUntil(t, dir, env, cli, nil, args...)
}

// measureUntil is measure that interrupts the CLI (as Ctrl-C does) as soon
// as stop reports true; nil never stops it.
func measureUntil(t *testing.T, dir string, env []string, cli string, stop func() bool, args ...string) (peaks, string, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, cli, args...)
	cmd.Dir, cmd.Env = dir, env
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var p peaks
	var mu sync.Mutex
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
			}
			cliRSS := rss(cmd.Process.Pid)
			var providerRSS int64
			for _, child := range descendants(cmd.Process.Pid) {
				if strings.Contains(cmdline(child), "terraform-provider-watchfor") {
					providerRSS += rss(child)
				}
			}
			mu.Lock()
			p.cli = max(p.cli, cliRSS)
			p.provider = max(p.provider, providerRSS)
			p.total = max(p.total, cliRSS+providerRSS)
			mu.Unlock()
			if stop != nil && stop() {
				_ = cmd.Process.Signal(os.Interrupt)
				stop = nil
			}
		}
	}()
	err := cmd.Wait()
	close(done)
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("running %s: %v", cli, err)
		}
		code = exitErr.ExitCode()
	}
	mu.Lock()
	defer mu.Unlock()
	return p, out.String(), code
}

func rss(pid int) int64 {
	f, err := os.Open(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return 0
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		if v, ok := strings.CutPrefix(s.Text(), "VmRSS:"); ok {
			kb, _ := strconv.ParseInt(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "kB")), 10, 64)
			return kb << 10
		}
	}
	return 0
}

func cmdline(pid int) string {
	b, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	return string(bytes.ReplaceAll(b, []byte{0}, []byte{' '}))
}

// descendants lists the processes below pid.
func descendants(pid int) []int {
	entries, _ := os.ReadDir("/proc")
	parent := map[int]int{}
	for _, e := range entries {
		child, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		// pid (comm) state ppid …; comm may contain spaces.
		fields := strings.Fields(string(b[bytes.LastIndexByte(b, ')')+1:]))
		if len(fields) > 1 {
			ppid, _ := strconv.Atoi(fields[1])
			parent[child] = ppid
		}
	}
	var out []int
	for child := range parent {
		for p := parent[child]; p != 0; p = parent[p] {
			if p == pid {
				out = append(out, child)
				break
			}
			if _, known := parent[p]; !known {
				break
			}
		}
	}
	return out
}

func mustOutput(t *testing.T, name string, args ...string) string {
	t.Helper()
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return string(out)
}

func tail(s string, lines int) string {
	all := strings.Split(s, "\n")
	if len(all) > lines {
		all = all[len(all)-lines:]
	}
	return strings.Join(all, "\n")
}
