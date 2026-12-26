package github

import (
	"strings"
	"testing"

	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
)

// key is made at run time: no secret is written in this repository.
func key(t *testing.T) []byte {
	t.Helper()
	return []byte(strings.Repeat(t.Name(), 4))[:40]
}

func TestSigned(t *testing.T) {
	secret, body := key(t), []byte(`{"action":"opened"}`)
	good := Sign(secret, body)
	if !strings.HasPrefix(good, "sha256=") || len(good) != 7+64 {
		t.Fatalf("a signature reads %q", good)
	}
	if !Signed(secret, body, good) {
		t.Fatal("the right signature was refused")
	}
	other := append([]byte{}, secret...)
	other[0] ^= 1
	for what, c := range map[string]struct {
		secret, body []byte
		header       string
	}{
		"another body":               {secret, []byte(`{"action":"closed"}`), good},
		"another secret":             {other, body, good},
		"no header":                  {secret, body, ""},
		"no prefix":                  {secret, body, strings.TrimPrefix(good, "sha256=")},
		"another prefix":             {secret, body, "sha1=" + strings.TrimPrefix(good, "sha256=")},
		"upper-case prefix":          {secret, body, "SHA256=" + strings.TrimPrefix(good, "sha256=")},
		"cut short":                  {secret, body, good[:len(good)-2]},
		"with more after it":         {secret, body, good + "00"},
		"not hex":                    {secret, body, "sha256=" + strings.Repeat("g", 64)},
		"only the prefix":            {secret, body, "sha256="},
		"no secret":                  {nil, body, Sign(nil, body)},
		"a secret that is too short": {secret[:MinSecret-1], body, Sign(secret[:MinSecret-1], body)},
	} {
		if Signed(c.secret, c.body, c.header) {
			t.Errorf("%s: taken as signed", what)
		}
	}
}

func TestParse(t *testing.T) {
	const opened = `{"action":"opened","pull_request":{"number":12,"state":"open","merged":false,"draft":false,
		"title":"CHK-1: retry","body":"Closes CHK-7","updated_at":"2026-12-25T10:00:00Z","head":{"ref":"chk-1-retry","repo":{"full_name":"Acme/Checkout"}}},
		"repository":{"full_name":"Acme/Checkout"},"sender":{"login":"octocat"}}`
	ev, err := Parse("pull_request", []byte(opened))
	if err != nil || ev == nil {
		t.Fatalf("%v, %v", ev, err)
	}
	// The description is not among the texts: a key there links nothing.
	if ev.Action != domain.PullOpened || ev.Repository != "acme/checkout" || ev.Number != 12 || ev.State != "open" || ev.Draft || ev.FromFork ||
		ev.Login != "octocat" || strings.Join(ev.Texts, "|") != "CHK-1: retry|chk-1-retry" || ev.UpdatedAt.UTC().Format("2006-01-02T15:04:05Z") != "2026-12-25T10:00:00Z" {
		t.Errorf("read as %+v", ev)
	}
	with := func(old, new string) string {
		if !strings.Contains(opened, old) {
			t.Fatalf("the sample has no %q", old)
		}
		return strings.Replace(opened, old, new, 1)
	}
	review := func(state, association string) string {
		return with(`"action":"opened"`, `"action":"submitted","review":{"state":"`+state+`","author_association":"`+association+`"}`)
	}
	is := func(action string) func(*domain.PullRequestEvent) bool {
		return func(e *domain.PullRequestEvent) bool { return e.Action == action }
	}
	for what, c := range map[string]struct {
		event, body string
		check       func(*domain.PullRequestEvent) bool
	}{
		"reopened":                   {"pull_request", with(`"action":"opened"`, `"action":"reopened"`), is(domain.PullOpened)},
		"ready for review":           {"pull_request", with(`"action":"opened"`, `"action":"ready_for_review"`), is(domain.PullOpened)},
		"a draft":                    {"pull_request", with(`"draft":false`, `"draft":true`), func(e *domain.PullRequestEvent) bool { return e.Action == domain.PullOpened && e.Draft }},
		"edited":                     {"pull_request", with(`"action":"opened"`, `"action":"edited"`), is(domain.PullEdited)},
		"closed, unmerged":           {"pull_request", with(`"action":"opened","pull_request":{"number":12,"state":"open"`, `"action":"closed","pull_request":{"number":12,"state":"closed"`), func(e *domain.PullRequestEvent) bool { return e.Action == domain.PullClosed && e.State == "closed" }},
		"merged":                     {"pull_request", with(`"action":"opened","pull_request":{"number":12,"state":"open","merged":false`, `"action":"closed","pull_request":{"number":12,"state":"closed","merged":true`), func(e *domain.PullRequestEvent) bool { return e.Action == domain.PullClosed && e.State == "merged" }},
		"edited after it was merged": {"pull_request", with(`"action":"opened","pull_request":{"number":12,"state":"open","merged":false`, `"action":"edited","pull_request":{"number":12,"state":"closed","merged":true`), func(e *domain.PullRequestEvent) bool { return e.Action == domain.PullEdited && e.State == "merged" }},
		"from a fork":                {"pull_request", with(`"head":{"ref":"chk-1-retry","repo":{"full_name":"Acme/Checkout"}}`, `"head":{"ref":"chk-1-retry","repo":{"full_name":"stranger/checkout"}}`), func(e *domain.PullRequestEvent) bool { return e.FromFork }},
		"from a fork now gone":       {"pull_request", with(`"repo":{"full_name":"Acme/Checkout"}}}`, `"repo":null}}`), func(e *domain.PullRequestEvent) bool { return e.FromFork }},
		"an odd login":               {"pull_request", with(`"login":"octocat"`, `"login":"<b>octocat</b>"`), func(e *domain.PullRequestEvent) bool { return e.Login == "" }},
		// Anything else about a pull request says how it stands, no more.
		"labelled":    {"pull_request", with(`"action":"opened"`, `"action":"labeled"`), is(domain.PullOther)},
		"new commits": {"pull_request", with(`"action":"opened"`, `"action":"synchronize"`), is(domain.PullOther)},
		// A review that asks for changes counts from someone with a say in
		// the repository, and from nobody else.
		"changes requested by the owner":      {"pull_request_review", review("CHANGES_REQUESTED", "OWNER"), is(domain.PullChangesRequested)},
		"changes requested by a member":       {"pull_request_review", review("changes_requested", "MEMBER"), is(domain.PullChangesRequested)},
		"changes requested by a collaborator": {"pull_request_review", review("changes_requested", "COLLABORATOR"), is(domain.PullChangesRequested)},
		"changes requested by a passer-by":    {"pull_request_review", review("changes_requested", "NONE"), is(domain.PullOther)},
		"changes requested by a contributor":  {"pull_request_review", review("changes_requested", "CONTRIBUTOR"), is(domain.PullOther)},
		"changes requested by a first-timer":  {"pull_request_review", review("changes_requested", "FIRST_TIME_CONTRIBUTOR"), is(domain.PullOther)},
		"changes requested, in lower case":    {"pull_request_review", review("changes_requested", "member"), is(domain.PullOther)},
		"changes requested by nobody named":   {"pull_request_review", with(`"action":"opened"`, `"action":"submitted","review":{"state":"changes_requested"}`), is(domain.PullOther)},
		"an approving review":                 {"pull_request_review", review("approved", "OWNER"), is(domain.PullOther)},
		"a review dismissed":                  {"pull_request_review", with(`"action":"opened"`, `"action":"dismissed","review":{"state":"changes_requested","author_association":"OWNER"}`), is(domain.PullOther)},
		"a review with no state":              {"pull_request_review", with(`"action":"opened"`, `"action":"submitted"`), is(domain.PullOther)},
		"a review named as a pull request":    {"pull_request", review("changes_requested", "OWNER"), is(domain.PullOther)},
		"an opening named as a review":        {"pull_request_review", opened, is(domain.PullOther)},
	} {
		ev, err := Parse(c.event, []byte(c.body))
		if err != nil || ev == nil || !c.check(ev) {
			t.Errorf("%s: read as %+v, %v", what, ev, err)
		}
	}
	// What is not about a pull request is nothing, and no error.
	for what, c := range map[string][2]string{
		"a ping":                {"ping", `{"zen":"Keep it logically awesome."}`},
		"a push":                {"push", opened},
		"an event with no name": {"", opened},
		"a comment":             {"issue_comment", opened},
	} {
		if ev, err := Parse(c[0], []byte(c[1])); ev != nil || err != nil {
			t.Errorf("%s: read as %+v, %v", what, ev, err)
		}
	}
	// What is not a delivery GitHub would send is refused.
	for what, body := range map[string]string{
		"not JSON":                     `<xml/>`,
		"an array":                     `[]`,
		"no pull request":              `{"action":"opened","repository":{"full_name":"acme/checkout"}}`,
		"a number below one":           with(`"number":12`, `"number":0`),
		"a number in a string":         with(`"number":12`, `"number":"12"`),
		"no repository":                with(`"repository":{"full_name":"Acme/Checkout"}`, `"repository":{}`),
		"a repository that is not one": with(`"repository":{"full_name":"Acme/Checkout"}`, `"repository":{"full_name":"../../etc"}`),
		"no time on the pull request":  with(`"updated_at":"2026-12-25T10:00:00Z",`, ``),
		"a time that is not one":       with(`"updated_at":"2026-12-25T10:00:00Z"`, `"updated_at":"yesterday"`),
	} {
		if ev, err := Parse("pull_request", []byte(body)); err == nil || ev != nil {
			t.Errorf("%s: read as %+v", what, ev)
		}
	}
}

func TestWorkspaceSecret(t *testing.T) {
	server := key(t)
	a, b := "0b0e1a52-6f0c-4c5e-9a53-0c1d2e3f4a5b", "0b0e1a52-6f0c-4c5e-9a53-0c1d2e3f4a5c"
	one, again, other := WorkspaceSecret(server, a), WorkspaceSecret(server, a), WorkspaceSecret(server, b)
	if len(one) != 64 || len(one) < MinSecret || string(one) != string(again) {
		t.Fatalf("a workspace's secret reads %q, then %q", one, again)
	}
	if string(one) == string(other) || strings.Contains(string(one), string(server)) {
		t.Error("two workspaces share a secret, or it holds the server's")
	}
	changed := append([]byte{}, server...)
	changed[0] ^= 1
	if string(WorkspaceSecret(changed, a)) == string(one) {
		t.Error("the workspace's secret does not depend on the server's")
	}
	// With no server secret, or one too short, there is none, and nothing
	// is signed with it.
	for _, weak := range [][]byte{nil, {}, server[:MinSecret-1]} {
		if got := WorkspaceSecret(weak, a); got != nil || Signed(got, []byte("{}"), Sign(got, []byte("{}"))) {
			t.Errorf("a server secret of %d bytes gives %q", len(weak), got)
		}
	}
	body := []byte(`{"action":"opened"}`)
	if !Signed(one, body, Sign(one, body)) || Signed(other, body, Sign(one, body)) || Signed(one, body, Sign(server, body)) {
		t.Error("a delivery is checked against the wrong secret")
	}
}
