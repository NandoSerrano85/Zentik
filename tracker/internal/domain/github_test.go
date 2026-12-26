package domain

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestIssueKeysIn(t *testing.T) {
	for text, want := range map[string][]KeyRef{
		"CHK-12: retry":                  {{"CHK", 12}},
		"chk-12-retry-with-backoff":      {{"CHK", 12}},
		"fix/CHK-12":                     {{"CHK", 12}},
		"Fixes (CHK-12), then PAY-3.":    {{"CHK", 12}, {"PAY", 3}},
		"CHK-1 CHK-2,CHK-3":              {{"CHK", 1}, {"CHK", 2}, {"CHK", 3}},
		"CHK-1 and chk-1 again":          {{"CHK", 1}},
		"A2B-7":                          {{"A2B", 7}},
		"XCHK-12":                        {{"XCHK", 12}},
		"CHK-12x":                        nil,
		"CHK-0":                          nil,
		"CHK-012":                        nil,
		"CHK12":                          nil,
		"CHK -12":                        nil,
		"C-12":                           nil, // a key has two characters or more
		"2CHK-12":                        nil, // and starts with a letter
		"ABCDEFGHIJK-1":                  nil, // and has ten at most
		"CHK-1234567890":                 nil, // no number is that long
		"":                               nil,
		"utf-8 and sha-256 and CHK-9":    {{"UTF", 8}, {"SHA", 256}, {"CHK", 9}},
		"https://example.test/CHK-4/x-1": {{"CHK", 4}},
	} {
		if got := IssueKeysIn(text); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %v, want %v", text, got, want)
		}
	}

	// Only so many keys are taken from one text, and only so much of it is read.
	var many strings.Builder
	for n := 1; n <= 3*MaxKeysIn; n++ {
		fmt.Fprintf(&many, "CHK-%d ", n)
	}
	if got := IssueKeysIn(many.String()); len(got) != MaxKeysIn || got[0] != (KeyRef{"CHK", 1}) {
		t.Errorf("%d keys taken from a text naming %d; want the first %d", len(got), 3*MaxKeysIn, MaxKeysIn)
	}
	if got := IssueKeysIn(strings.Repeat("x", maxKeyText) + " CHK-1"); got != nil {
		t.Errorf("a key past the first %d bytes was read: %v", maxKeyText, got)
	}
	if got := IssueKeysIn(strings.Repeat("x ", maxKeyText/2-3) + "CHK-1"); len(got) != 1 {
		t.Errorf("a key that ends inside the first %d bytes was not read", maxKeyText)
	}
	// A text built to make a careless pattern slow is still read at once.
	IssueKeysIn(strings.Repeat("AB-", maxKeyText))
	IssueKeysIn(strings.Repeat("A", maxKeyText))
}

func TestParseRepository(t *testing.T) {
	for give, want := range map[string]string{
		"acme/checkout":       "acme/checkout",
		" Acme/Checkout.API ": "acme/checkout.api",
		"a/b":                 "a/b",
		"acme-co/check_out-2": "acme-co/check_out-2",
	} {
		if got, err := ParseRepository(give); err != nil || got != want {
			t.Errorf("%q: %q, %v; want %q", give, got, err, want)
		}
	}
	for _, give := range []string{"", "acme", "/checkout", "acme/", "acme/check out", "acme/checkout/pulls", "-acme/checkout", "acme/..", "acme/.",
		"https://github.com/acme/checkout", "acme/checkout#12", "acme/" + strings.Repeat("x", 101), strings.Repeat("a", 40) + "/x", "acme/check\nout", "acme/';--"} {
		if got, err := ParseRepository(give); err == nil {
			t.Errorf("%q was read as %q", give, got)
		}
	}
}

func TestGitHubLogin(t *testing.T) {
	for give, want := range map[string]string{
		"octocat": "octocat", "dependabot[bot]": "dependabot[bot]", "a-b-9": "a-b-9",
		"": "", "-octocat": "", "octo cat": "", "<script>": "", "octocat[admin]": "", strings.Repeat("a", 40): "", "octo\ncat": "",
	} {
		if got := GitHubLogin(give); got != want {
			t.Errorf("%q: %q, want %q", give, got, want)
		}
	}
}
