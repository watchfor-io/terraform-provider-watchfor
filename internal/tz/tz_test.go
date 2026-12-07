package tz

import (
	"sort"
	"testing"
)

func TestLookup(t *testing.T) {
	tests := []struct {
		name      string
		result    int
		canonical string
	}{
		{"Europe/Vilnius", Exact, "Europe/Vilnius"},
		{"UTC", Exact, "UTC"},
		{"US/Eastern", Exact, "US/Eastern"}, // an alias name
		{"America/Argentina/Buenos_Aires", Exact, "America/Argentina/Buenos_Aires"},
		{"america/new_york", WrongCase, "America/New_York"},
		{"utc", WrongCase, "UTC"},
		{"Europe/Vilnus", Unknown, "Europe/Vilnius"},
		{"America/NewYork", Unknown, "America/New_York"},
		{"+02:00", Unknown, ""},
		{"Mars/Olympus_Mons", Unknown, ""},
		{"", Unknown, ""},
	}
	for _, tt := range tests {
		result, canonical := Lookup(tt.name)
		if result != tt.result || canonical != tt.canonical {
			t.Errorf("Lookup(%q) = %d, %q; want %d, %q", tt.name, result, canonical, tt.result, tt.canonical)
		}
	}
}

func TestNamesAreSortedAndPlausible(t *testing.T) {
	if !sort.StringsAreSorted(names) {
		t.Error("names is not sorted; Lookup searches it")
	}
	if len(names) < 400 {
		t.Errorf("%d names; the tz database has about 600", len(names))
	}
	if Source() == "" {
		t.Error("no source")
	}
}
