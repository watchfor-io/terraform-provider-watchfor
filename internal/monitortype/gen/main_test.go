package main

import "testing"

func TestExpandOrg(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"the org's monitors":                     "the organization's monitors",
		"one per org.":                           "one per organization.",
		"org. Next sentence":                     "organization. Next sentence",
		"a zone such as zen.spamhaus.org":        "a zone such as zen.spamhaus.org",
		"a zone such as zen.spamhaus.org. Then":  "a zone such as zen.spamhaus.org. Then",
		"see https://example.org/status for it":  "see https://example.org/status for it",
		"the repo org/repo and the org":          "the repo org/repo and the organization",
		"mail admin@example.org about the org":   "mail admin@example.org about the organization",
		"organization and orgs stay as they are": "organization and orgs stay as they are",
		"ORG is not the short form, org is":      "ORG is not the short form, organization is",
	}
	for in, want := range cases {
		if got := expandOrg(in); got != want {
			t.Errorf("expandOrg(%q) = %q, want %q", in, got, want)
		}
	}
}
