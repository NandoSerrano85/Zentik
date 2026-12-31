package httpapi_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/github"
	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
)

// An approver adds a person, chooses whether they are one too, and that
// person can then open the workspace and do what the role allows.
func TestAnApproverAddsPeople(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	for _, approver := range []bool{false, true} {
		sub := unique("sub")
		got := tm.must(http.StatusCreated, "POST", tm.base+"/members", map[string]any{"name": "  Bo " + sub, "subject": " " + sub + " ", "approver": approver})
		if got["name"] != "Bo "+sub || got["kind"] != "person" || got["approver"] != approver {
			t.Errorf("added %v", got)
		}
		bo := h.as(sub)
		me := bo.must(http.StatusOK, "GET", tm.base, nil)["me"].(map[string]any)
		if me["id"] != got["id"] {
			t.Errorf("they sign in as %v, not as the member just added", me)
		}
		want := http.StatusForbidden
		if approver {
			want = http.StatusOK
		}
		if r := bo.do("GET", tm.base+"/settings", nil); r.status != want {
			t.Errorf("approver %v reads the settings: %d, want %d", approver, r.status, want)
		}
	}
}

// Whoever could name an approver without being one could give themselves a
// say over what agents change. So nobody but an approver does any of this,
// and a refused request leaves nothing behind.
func TestOnlyAnApproverSetsUpTheWorkspace(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	tm.link("CHK", repo)
	plain := tm.person("Plain", false)
	before := snapshot(tm)
	secret := string(github.WorkspaceSecret(h.githubSecret, tm.id()))
	own := unique("sub")
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"GET", "/settings", nil},
		{"POST", "/members", map[string]any{"name": "Me again", "subject": own, "approver": true}},
		{"POST", "/members", map[string]any{"name": "Just a member", "subject": own, "approver": false}},
		{"PUT", "/projects/CHK/repository", map[string]any{"repository": "mine/mine"}},
		{"PUT", "/projects/CHK/repository", map[string]any{"repository": ""}},
		{"GET", "/webhook-secret", nil},
	} {
		r := plain.do(c.method, tm.base+c.path, c.body)
		if r.status != http.StatusForbidden || r.errorCode() != "forbidden" {
			t.Errorf("%s %s by someone who is not an approver: %d: %s", c.method, c.path, r.status, r.body)
		}
		if strings.Contains(string(r.body), secret) || strings.Contains(string(r.body), repo) {
			t.Errorf("%s %s: the refusal says what it should not: %s", c.method, c.path, r.body)
		}
	}
	if after := snapshot(tm); after != before {
		t.Errorf("a refused request changed the workspace.\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

// Anyone who signs in can make a workspace and be its approver. If they
// could add an agent there, they could name somebody else's sign-in as one,
// and that person would be refused everywhere as an agent.
func TestNobodyAddsAnAgentFromTheWeb(t *testing.T) {
	h := newHarness(t)
	victim, attacker := h.team("Victim"), h.team("Attacker")
	for _, body := range []string{
		`{"name":"x","subject":"` + victim.subject + `","kind":"agent"}`,
		`{"name":"x","subject":"` + victim.subject + `","approver":false,"Kind":"agent"}`,
		`{"name":"x","subject":"` + victim.subject + `"}{"kind":"agent"}`,
	} {
		if r := attacker.do("POST", attacker.base+"/members", body); r.status != http.StatusUnprocessableEntity {
			t.Errorf("%s: status %d, want 422: %s", body, r.status, r.body)
		}
	}
	// As a person they can be named, and lose nothing by it.
	attacker.must(http.StatusCreated, "POST", attacker.base+"/members", map[string]any{"name": "Victim", "subject": victim.subject})
	victim.must(http.StatusOK, "GET", victim.base, nil)
	victim.must(http.StatusOK, "GET", victim.base+"/settings", nil)
	for _, m := range attacker.must(http.StatusOK, "GET", attacker.base, nil)["members"].([]any) {
		if m.(map[string]any)["kind"] != "person" {
			t.Errorf("an agent was added from the web: %v", m)
		}
	}
}

func TestAPersonAddedWronglyIsRefusedWithTheField(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	tm.must(http.StatusCreated, "POST", tm.base+"/members", map[string]any{"name": "Bo", "subject": "bo-" + tm.slug})
	for name, c := range map[string]struct {
		body   map[string]any
		status int
		field  string
	}{
		"no name":          {map[string]any{"name": " ", "subject": "x"}, 422, "name"},
		"no sign-in":       {map[string]any{"name": "Al", "subject": " "}, 422, "subject"},
		"sign-in left out": {map[string]any{"name": "Al"}, 422, "subject"},
		"two words":        {map[string]any{"name": "Al", "subject": "a b"}, 422, "subject"},
		"the same name":    {map[string]any{"name": "BO", "subject": "other-" + tm.slug}, 409, "name"},
		"the same sign-in": {map[string]any{"name": "Al", "subject": "bo-" + tm.slug}, 409, "subject"},
	} {
		r := tm.do("POST", tm.base+"/members", c.body)
		e, _ := r.json(t)["error"].(map[string]any)
		if r.status != c.status || e["field"] != c.field {
			t.Errorf("%s: status %d, field %v, want %d and %s: %s", name, r.status, e["field"], c.status, c.field, r.body)
		}
	}
	if n := len(tm.must(http.StatusOK, "GET", tm.base, nil)["members"].([]any)); n != 2 {
		t.Errorf("%d members after the refusals, want 2", n)
	}
}

// What the settings say is enough to connect GitHub: a delivery sent to the
// address they give, signed with the secret they give, is taken.
func TestLinkingARepositoryFromTheWeb(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	linkOf := func() any {
		return first(tm.must(http.StatusOK, "GET", tm.base+"/settings", nil)["projects"]).(map[string]any)["repository"]
	}
	if got := linkOf(); got != nil {
		t.Fatalf("a new project is linked to %v", got)
	}
	got := tm.must(http.StatusOK, "PUT", tm.base+"/projects/chk/repository", map[string]any{"repository": " Acme/Checkout "})
	if got["repository"] != repo || linkOf() != repo {
		t.Errorf("linked to %v, stored as %v", got["repository"], linkOf())
	}

	webhook := tm.must(http.StatusOK, "GET", tm.base+"/settings", nil)["webhook"].(map[string]any)
	secret := tm.must(http.StatusOK, "GET", tm.base+"/webhook-secret", nil)["secret"].(string)
	if webhook["on"] != true || webhook["path"] != "/v1/github/"+tm.id() {
		t.Errorf("the webhook reads %v", webhook)
	}
	key := tm.held("Retry")
	body := []byte(`{"action":"opened","pull_request":{"number":7,"state":"open","merged":false,"draft":false,"title":"` + key + `","updated_at":"2026-12-25T10:00:00Z","head":{"ref":"x","repo":{"full_name":"acme/checkout"}}},"repository":{"full_name":"acme/checkout"},"sender":{"login":"octocat"}}`)
	r := h.send(delivery{workspace: strings.TrimPrefix(webhook["path"].(string), "/v1/github/"), id: unique("delivery"), event: "pull_request", body: body, signature: github.Sign([]byte(secret), body)})
	if r.status != http.StatusOK || r.json(t)["changed"] != true {
		t.Errorf("a delivery made from what the settings say: %d: %s", r.status, r.body)
	}

	for _, bad := range []any{"checkout", "https://github.com/acme/checkout", "acme/..", map[string]any{}} {
		if r := tm.do("PUT", tm.base+"/projects/CHK/repository", map[string]any{"repository": bad}); r.status != http.StatusUnprocessableEntity {
			t.Errorf("linking to %v: %d: %s", bad, r.status, r.body)
		}
	}
	// A request that forgot the field must not unlink.
	if r := tm.do("PUT", tm.base+"/projects/CHK/repository", map[string]any{}); r.status != http.StatusUnprocessableEntity {
		t.Errorf("no repository named: %d: %s", r.status, r.body)
	}
	if r := tm.do("PUT", tm.base+"/projects/NOPE/repository", map[string]any{"repository": repo}); r.status != http.StatusNotFound {
		t.Errorf("a project that is not there: %d: %s", r.status, r.body)
	}
	if linkOf() != repo {
		t.Errorf("a refused request changed the link to %v", linkOf())
	}
	tm.must(http.StatusOK, "PUT", tm.base+"/projects/CHK/repository", map[string]any{"repository": ""})
	if linkOf() != nil {
		t.Errorf("still linked to %v", linkOf())
	}
}

func TestAServerThatDoesNotHearGitHubSaysSo(t *testing.T) {
	h := newHarnessWithout(t)
	tm := h.team("Team")
	if on := tm.must(http.StatusOK, "GET", tm.base+"/settings", nil)["webhook"].(map[string]any)["on"]; on != false {
		t.Errorf("on is %v", on)
	}
	if r := tm.do("GET", tm.base+"/webhook-secret", nil); r.status != http.StatusNotFound {
		t.Errorf("a secret that is not there: %d: %s", r.status, r.body)
	}
}

// The secret is this workspace's own, and the agents' door does not lead to
// any of this.
func TestTheWebhookSecretIsTheWorkspacesOwn(t *testing.T) {
	h := newHarness(t)
	a, b := h.team("A"), h.team("B")
	sa := a.must(http.StatusOK, "GET", a.base+"/webhook-secret", nil)["secret"]
	sb := b.must(http.StatusOK, "GET", b.base+"/webhook-secret", nil)["secret"]
	if sa == sb || sa == string(h.githubSecret) {
		t.Error("two workspaces share a secret, or are shown the server's own")
	}
	agent := unique("agent")
	a.addMember(domain.Agent, "builder-1", agent)
	for _, c := range []*client{h.as(agent), h.mcpFor(agent)} {
		if r := c.do("GET", a.base+"/webhook-secret", nil); r.status != http.StatusForbidden && r.status != http.StatusUnauthorized {
			t.Errorf("an agent asks for the secret: %d", r.status)
		}
	}
}
