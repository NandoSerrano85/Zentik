package domain

import (
	"strings"
	"testing"
	"time"
)

func TestParseIssueKey(t *testing.T) {
	cases := []struct {
		in   string
		key  string
		n    int
		want bool
	}{
		{"CHK-146", "CHK", 146, true},
		{" chk-7 ", "CHK", 7, true},
		{"A1-1", "A1", 1, true},
		{"CHK-0", "", 0, false},
		{"CHK-01", "", 0, false},
		{"CHK", "", 0, false},
		{"-5", "", 0, false},
		{"C-5", "", 0, false},
		{"CHK-5; DROP TABLE issues", "", 0, false},
		{"CHK-99999999999", "", 0, false},
	}
	for _, c := range cases {
		key, n, ok := ParseIssueKey(c.in)
		if ok != c.want || key != c.key || n != c.n {
			t.Errorf("ParseIssueKey(%q) = %q, %d, %v; want %q, %d, %v", c.in, key, n, ok, c.key, c.n, c.want)
		}
	}
}

func TestCleanTitle(t *testing.T) {
	got, err := CleanTitle("  Split the\n payment   form ")
	if err != nil || got != "Split the payment form" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := CleanTitle(" \n "); err == nil {
		t.Error("an empty title was accepted")
	}
	if _, err := CleanTitle(strings.Repeat("é", MaxTitle)); err != nil {
		t.Errorf("a title of exactly %d characters was refused: %v", MaxTitle, err)
	}
	if _, err := CleanTitle(strings.Repeat("é", MaxTitle+1)); err == nil {
		t.Error("a title one character too long was accepted")
	}
}

func TestCleanDescriptionRefusesControlCharacters(t *testing.T) {
	if _, err := CleanDescription("fine\n\tindented"); err != nil {
		t.Errorf("line breaks and tabs were refused: %v", err)
	}
	for _, bad := range []string{"a\x00b", "a\x1b[31mb", "a\u0085b"} {
		if _, err := CleanDescription(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestCleanCriteriaDropsEmptyLines(t *testing.T) {
	got, err := CleanCriteria([]Criterion{{Text: " one "}, {Text: "  "}, {Text: "two", Done: true}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Text != "one" || !got[1].Done {
		t.Fatalf("got %+v", got)
	}
}

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"Checkout team":   "checkout-team",
		"  Ünïcode & Co ": "n-code-co",
		"---":             "",
		"A":               "a",
	}
	for in, want := range cases {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
	if got := Slugify(strings.Repeat("ab ", 40)); len(got) > 40 || !ValidSlug(got) {
		t.Errorf("a long name gave the slug %q", got)
	}
}

func TestApplyRecordsOldBesideNew(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	i := Issue{Title: "Old", Status: Ready, Priority: High, Version: 3}
	title, status, prio, who := "New", InProgress, Urgent, "m1"
	changes, err := i.Apply(Patch{Title: &title, Status: &status, Priority: &prio, AssigneeID: &who}, now)
	if err != nil {
		t.Fatal(err)
	}
	want := []Change{
		{"title", "Old", "New"},
		{"assignee", nil, "m1"},
		{"status", "ready", "in_progress"},
		{"priority", "high", "urgent"},
	}
	if len(changes) != len(want) {
		t.Fatalf("got %d changes, want %d: %+v", len(changes), len(want), changes)
	}
	for k := range want {
		if changes[k] != want[k] {
			t.Errorf("change %d = %+v, want %+v", k, changes[k], want[k])
		}
	}
	if i.Version != 4 || !i.StatusChangedAt.Equal(now) || !i.UpdatedAt.Equal(now) {
		t.Errorf("version %d, status changed %v, updated %v", i.Version, i.StatusChangedAt, i.UpdatedAt)
	}
}

func TestApplyWithNothingNewKeepsTheVersion(t *testing.T) {
	i := Issue{Title: "Same", Status: Ready, Version: 3}
	title, status := " Same ", Ready
	changes, err := i.Apply(Patch{Title: &title, Status: &status}, time.Now())
	if err != nil || len(changes) != 0 || i.Version != 3 {
		t.Fatalf("changes %+v, version %d, err %v", changes, i.Version, err)
	}
}

func TestApplyRefusesAStatusOutsideTheFive(t *testing.T) {
	i := Issue{Title: "T", Status: Ready, Version: 1}
	bad := Status("blocked")
	if _, err := i.Apply(Patch{Status: &bad}, time.Now()); err == nil {
		t.Fatal("a sixth status was accepted")
	}
	if i.Status != Ready || i.Version != 1 {
		t.Fatalf("the issue changed anyway: %+v", i)
	}
}

// People choose by a name whom to trust, so one that looks like another must
// be that other, and one that shows nothing is refused.
func TestCleanNameTakesOnlyWhatCanBeSeen(t *testing.T) {
	for in, want := range map[string]string{
		"  Ana \t Ruiz\n":      "Ana Ruiz",
		"Ana\u00a0Ruiz":        "Ana Ruiz",
		"Jose\u0301":           "José", // one letter and an accent, as one
		"José":                 "José",
		"李雷":                   "李雷",
		"O’Neil-Šmíd (QA)":     "O’Neil-Šmíd (QA)",
		"علی‌رضا":              "علی‌رضا", // a joiner that is part of the name
		"क्‍ष":                 "क्‍ष",
		"র\u200d্যাচেল":        "র\u200d্যাচেল", // the one that Bengali writes between ra and ya
		"builder-1 \U0001F527": "builder-1 \U0001F527",
	} {
		if got, err := CleanName("name", "them", in); err != nil || got != want {
			t.Errorf("CleanName(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for what, in := range map[string]string{
		"nothing": " \n ", "a null": "a\x00b", "an escape": "\x1b[2Jbuilder", "a bell": "a\ab", "a byte that is no letter": "a\xffb",
		"a space of no width": "A\u200bna", "a turn of direction": "\u202eanA", "a filler": "\u3164", "a blank pattern": "\u2800",
		"a joiner between Latin letters": "A\u200dna", "a joiner at the end": "علی\u200c", "the other at the end": "राम\u200d",
		"a joiner before a space": "علی\u200c رضا", "a joiner between two scripts": "علی\u200cna", "a joiner after a letter that never joins": "داد\u200cرس",
		"a joiner that changes nothing": "علی\u200dرضا", "a joiner before another script": "क्\u200dna", "a joiner before a space in Hindi": "राम्\u200d क",
		"a joiner twice": "علی\u200c\u200cرضا", "only an accent": "\u0301", "a note with no head": "\U0001D159", "a blank hieroglyph": "\U00013441",
		"a joiner at the start": "\u200cAna", "a grapheme joiner": "A\u034fna",
		"a mark for the byte order": "\ufeffAna", "a soft hyphen": "A\u00adna", "a tag": "Ana\U000E0041", "a selector": "A\ufe0fna", "too much": strings.Repeat("a", MaxName+1),
	} {
		if got, err := CleanName("name", "them", in); err == nil {
			t.Errorf("a name with %s was taken: %q", what, got)
		}
	}
}

func TestCleanSubjectCountsCharacters(t *testing.T) {
	if _, err := CleanSubject("sign_in", strings.Repeat("é", MaxSubject)); err != nil {
		t.Errorf("an identifier of exactly %d characters was refused: %v", MaxSubject, err)
	}
	if _, err := CleanSubject("sign_in", strings.Repeat("é", MaxSubject+1)); err == nil {
		t.Error("an identifier one character too long was taken")
	}
}
