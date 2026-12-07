// Package tz knows the names of the IANA time zones, so that a
// configuration with a misspelled zone fails at plan time and not in the
// middle of an apply.
//
// The WatchFor API takes zone names in their exact spelling: it loads the
// zone by name, and "america/new_york" is not a name. The standard library
// cannot check that (on a file system that ignores case it finds the zone
// anyway), so the names are a generated list. The list is as new as the Go
// release the provider was built with; see Lookup for what that means for a
// zone added to the tz database later.
package tz

import (
	"sort"
	"strings"
)

//go:generate go run ./gen

var byLowerCase = func() map[string]string {
	m := make(map[string]string, len(names))
	for _, n := range names {
		m[strings.ToLower(n)] = n
	}
	return m
}()

// Result of a lookup.
const (
	// Exact: the name is a zone, spelled as the tz database spells it.
	Exact = iota
	// WrongCase: the name is a zone in another letter case.
	WrongCase
	// Unknown: no zone has this name in the provider's copy of the tz
	// database. A zone added to the database after this provider was built
	// is unknown too; such additions are rare (about one a year).
	Unknown
)

// Lookup says whether name is a time zone name. For WrongCase, canonical is
// the right spelling; for Unknown it is the closest name when there is an
// obvious one, else "".
func Lookup(name string) (result int, canonical string) {
	i := sort.SearchStrings(names, name)
	if i < len(names) && names[i] == name {
		return Exact, name
	}
	if c, ok := byLowerCase[strings.ToLower(name)]; ok {
		return WrongCase, c
	}
	return Unknown, closest(name)
}

// Source says where the list comes from, for error messages.
func Source() string { return source }

// closest returns the zone name within a small edit distance of name, when
// exactly one name is that close.
func closest(name string) string {
	lower := strings.ToLower(name)
	const tooFar = 3
	best, bestDistance, ties := "", tooFar, 0
	for _, n := range names {
		// One past the best so far: a name as close as the best is a tie.
		d := distance(lower, strings.ToLower(n), bestDistance+1)
		switch {
		case d < bestDistance:
			best, bestDistance, ties = n, d, 1
		case d == bestDistance && best != "":
			ties++
		}
	}
	if ties != 1 {
		return ""
	}
	return best
}

// distance is the edit distance of a and b, or limit when it is limit or
// more.
func distance(a, b string, limit int) int {
	if d := len(a) - len(b); d >= limit || -d >= limit {
		return limit
	}
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		rowMin := cur[0]
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			rowMin = min(rowMin, cur[j])
		}
		if rowMin >= limit {
			return limit
		}
		prev = cur
	}
	return min(prev[len(b)], limit)
}
