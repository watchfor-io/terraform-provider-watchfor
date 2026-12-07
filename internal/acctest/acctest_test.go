package acctest

import (
	"testing"
	"time"
)

func TestSweepable(t *testing.T) {
	stamp := func(age time.Duration) string {
		return time.Now().Add(-age).UTC().Format("2006-01-02T15:04:05.000Z")
	}
	tests := []struct {
		name    string
		minAge  string // WATCHFOR_SWEEP_MIN_AGE
		created string
		want    bool
	}{
		{"an object of a run that may still be going", "", stamp(10 * time.Minute), false},
		{"an object older than any run", "", stamp(3 * time.Hour), true},
		{"everything, on request", "0", stamp(time.Second), true},
		{"a shorter age", "5m", stamp(10 * time.Minute), true},
		{"a shorter age, younger object", "5m", stamp(time.Minute), false},
		{"no creation time", "0", "", false},
		{"an unreadable age keeps everything", "soon", stamp(3 * time.Hour), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(EnvSweepMinAge, tt.minAge)
			if got := Sweepable(tt.created); got != tt.want {
				t.Errorf("Sweepable(%q) with %s=%q = %v, want %v", tt.created, EnvSweepMinAge, tt.minAge, got, tt.want)
			}
		})
	}
}

func TestTimedNames(t *testing.T) {
	name := TimedName()
	if len(name) != len(NamePrefix)+12 {
		t.Errorf("TimedName() = %q, want the prefix and 12 characters", name)
	}
	t.Setenv(EnvSweepMinAge, "")
	if SweepableName(name) {
		t.Errorf("%q was just made and is sweepable", name)
	}
	old := NamePrefix + timeStamp(time.Now().Add(-3*time.Hour)) + "abc123-Primary rotation"
	if !SweepableName(old) {
		t.Errorf("%q is three hours old and is not sweepable", old)
	}
	t.Setenv(EnvSweepMinAge, "0")
	for _, other := range []string{"Primary", NamePrefix, NamePrefix + "Website", NamePrefix + "zzzzzzzzzz", RandomName(), RandomName() + "-Website"} {
		if SweepableName(other) {
			t.Errorf("%q has no time in it and is sweepable", other)
		}
	}
	t.Setenv(EnvSweepMinAge, "0")
	if !SweepableName(name) {
		t.Errorf("%q is not sweepable with %s=0", name, EnvSweepMinAge)
	}
}

func TestIsProductionHost(t *testing.T) {
	t.Parallel()
	for host, want := range map[string]bool{
		"watchfor.io":             true,
		"WatchFor.io":             true,
		"watchfor.io.":            true,
		"api.watchfor.io":         true,
		"eu.api.watchfor.io":      true,
		"staging.example.com":     false,
		"notwatchfor.io":          false,
		"watchfor.io.example.com": false,
		"localhost":               false,
		"127.0.0.1":               false,
	} {
		if got := IsProductionHost(host); got != want {
			t.Errorf("IsProductionHost(%q) = %v, want %v", host, got, want)
		}
	}
}
