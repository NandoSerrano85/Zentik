package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/httpapi"
	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/identity"
	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
)

// request is one call against a workspace, written with {ws} where the
// workspace's address goes.
type request struct {
	path string
	body any
	csv  string
	// byLink sends it where people sign in with passkeys.
	byLink bool
}

// calls gives one valid request for every workspace route. The tests below
// fail when a route in httpapi.Routes has no entry here, so a new endpoint
// cannot ship without being tried from outside its workspace.
var calls = map[string]request{
	"GET /v1/workspaces/{workspace}":                                      {path: "{ws}"},
	"GET /v1/workspaces/{workspace}/people":                               {path: "{ws}/people"},
	"POST /v1/workspaces/{workspace}/people":                              {path: "{ws}/people", body: map[string]any{"name": "Planted", "sign_in": "planted", "role": "owner", "all_projects": true}},
	"PATCH /v1/workspaces/{workspace}/people/{member}":                    {path: "{ws}/people/{member}", body: map[string]any{"version": 1, "ended": true}},
	"POST /v1/workspaces/{workspace}/people/{member}/link":                {path: "{ws}/people/{member}/link", body: map[string]any{"version": 1}, byLink: true},
	"GET /v1/workspaces/{workspace}/people/{member}/history":              {path: "{ws}/people/{member}/history"},
	"POST /v1/workspaces/{workspace}/projects":                            {path: "{ws}/projects", body: map[string]any{"key": "NEW", "name": "Planted"}},
	"GET /v1/workspaces/{workspace}/projects/{project}/issues":            {path: "{ws}/projects/CHK/issues"},
	"POST /v1/workspaces/{workspace}/projects/{project}/issues":           {path: "{ws}/projects/CHK/issues", body: map[string]any{"title": "Planted"}},
	"POST /v1/workspaces/{workspace}/projects/{project}/imports/jira-csv": {path: "{ws}/projects/CHK/imports/jira-csv", csv: "Summary,Issue key,Status\nPlanted,OLD-1,Done\n"},
	"GET /v1/workspaces/{workspace}/issues/{issue}":                       {path: "{ws}/issues/CHK-1"},
	"PATCH /v1/workspaces/{workspace}/issues/{issue}":                     {path: "{ws}/issues/CHK-1", body: map[string]any{"version": 1, "title": "Planted", "status": "done"}},
	"GET /v1/workspaces/{workspace}/proposals/{proposal}":                 {path: "{ws}/proposals/chg_planted"},
	"PUT /v1/workspaces/{workspace}/issues/{issue}/blockers/{blocker}":    {path: "{ws}/issues/CHK-1/blockers/CHK-3"},
	"DELETE /v1/workspaces/{workspace}/issues/{issue}/blockers/{blocker}": {path: "{ws}/issues/CHK-2/blockers/CHK-1"},
	"POST /v1/workspaces/{workspace}/issues/{issue}/comments":             {path: "{ws}/issues/CHK-1/comments", body: map[string]any{"text": "Planted"}},
	"DELETE /v1/workspaces/{workspace}/issues/{issue}/claim":              {path: "{ws}/issues/CHK-4/claim"},
	"POST /v1/workspaces/{workspace}/issues/{issue}/answer":               {path: "{ws}/issues/CHK-4/answer", body: map[string]any{"text": "Planted"}},
}

func (c *client) call(method string, rq request, slug string) reply {
	path := strings.ReplaceAll(rq.path, "{ws}", "/v1/workspaces/"+slug)
	member := c.h.colleague[slug]
	if member == "" {
		member = "00000000-0000-4000-8000-000000000000"
	}
	path = strings.ReplaceAll(path, "{member}", member)
	if rq.byLink {
		h := *c.h
		h.handler = h.byLink
		c = &client{h: &h, subject: c.subject, token: c.token, headers: c.headers}
	}
	if rq.csv != "" {
		return c.send(method, path, "text/csv", strings.NewReader(rq.csv))
	}
	return c.do(method, path, rq.body)
}

// populate gives a team four issues, a blocker, a comment, and an agent
// that holds the fourth issue and waits on a question, so every route has
// something to read or change.
func populate(tm *team) {
	tm.newIssue("First", map[string]any{"status": "ready", "priority": "high", "description": "Private to this workspace."})
	tm.newIssue("Second", map[string]any{"status": "ready"})
	tm.newIssue("Third", nil)
	tm.newIssue("Fourth", map[string]any{"status": "ready"})
	tm.must(http.StatusOK, "PUT", tm.base+"/issues/CHK-2/blockers/CHK-1", nil)
	tm.must(http.StatusCreated, "POST", tm.base+"/issues/CHK-1/comments", map[string]any{"text": "A private comment."})
	tm.h.colleague[tm.slug] = tm.addMember(domain.Person, "Colleague", unique("sub")).ID
	builder := tm.agent("builder-1")
	builder.must(http.StatusOK, "PUT", "/v1/agent/issues/CHK-4/claim", nil)
	builder.must(http.StatusOK, "POST", "/v1/agent/issues/CHK-4/question", map[string]any{"question": "A private question?"})
}

// snapshot reads everything a workspace's own member can see.
func snapshot(tm *team) string {
	var b strings.Builder
	for _, path := range []string{tm.base, tm.base + "/people", tm.issues, tm.base + "/issues/CHK-1", tm.base + "/issues/CHK-2", tm.base + "/issues/CHK-3", tm.base + "/issues/CHK-4", tm.base + "/issues/CHK-5", tm.base + "/issues/CHK-6"} {
		r := tm.do("GET", path, nil)
		b.WriteString(path + " " + str(r.status) + " " + string(r.body) + "\n")
	}
	return b.String()
}

// Gate, phase 1: tests that try to read or change another workspace's data
// fail to, on every endpoint.
func TestEveryRouteRefusesAnotherWorkspace(t *testing.T) {
	h := newHarness(t)
	mine, theirs := h.team("Mine"), h.team("Theirs")
	populate(mine)
	populate(theirs)
	before := snapshot(theirs)

	scoped := 0
	for _, rt := range httpapi.Routes() {
		if !rt.Scoped {
			continue
		}
		scoped++
		name := rt.Method + " " + rt.Pattern
		rq, ok := calls[name]
		if !ok {
			t.Errorf("%s: no cross-workspace test. Add a request for it to calls.", name)
			continue
		}
		t.Run(name, func(t *testing.T) {
			// The same request works for a member, so the refusal below
			// is about the workspace and not a malformed request.
			own := h.team("Own")
			populate(own)
			if r := own.call(rt.Method, rq, own.slug); r.status < 200 || r.status > 299 {
				t.Fatalf("the request fails even for a member: %d %s", r.status, r.body)
			}
			r := mine.call(rt.Method, rq, theirs.slug)
			if r.status != http.StatusNotFound || r.errorCode() != "not_found" {
				t.Errorf("status %d, want 404: %s", r.status, r.body)
			}
			if strings.Contains(string(r.body), "Private") || strings.Contains(string(r.body), "private") {
				t.Errorf("the refusal carries the other workspace's data: %s", r.body)
			}
			// A workspace that does not exist answers the same way, so the
			// reply does not say which addresses are taken.
			ghost := mine.call(rt.Method, rq, "no-such-workspace")
			if ghost.status != r.status || string(ghost.body) != string(r.body) {
				t.Errorf("another workspace and a missing one answer differently:\n%s\n%s", r.body, ghost.body)
			}
		})
	}
	if scoped != len(calls) {
		t.Errorf("%d workspace routes, %d requests in calls: remove the stale ones", scoped, len(calls))
	}
	if after := snapshot(theirs); after != before {
		t.Errorf("the other workspace changed.\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

// Two workspaces may use the same project key and so the same issue keys.
// Each must only ever reach its own.
func TestTheSameKeyInTwoWorkspacesStaysApart(t *testing.T) {
	h := newHarness(t)
	mine, theirs := h.team("Mine"), h.team("Theirs")
	mine.newIssue("Mine alone", nil)
	theirs.newIssue("Theirs alone", nil)
	theirs.newIssue("Theirs too", nil)

	if got := mine.issue("CHK-1")["title"]; got != "Mine alone" {
		t.Errorf("CHK-1 in my workspace is %q", got)
	}
	if r := mine.do("GET", mine.base+"/issues/CHK-2", nil); r.status != http.StatusNotFound {
		t.Errorf("CHK-2 exists only in the other workspace, yet I got %d: %s", r.status, r.body)
	}
	if r := mine.do("PUT", mine.base+"/issues/CHK-1/blockers/CHK-2", nil); r.status != http.StatusNotFound {
		t.Errorf("blocking my issue on theirs: %d: %s", r.status, r.body)
	}
	if r := mine.patch("CHK-1", map[string]any{"version": 1, "assignee_id": theirs.me}); r.status != http.StatusUnprocessableEntity {
		t.Errorf("handing my issue to their member: %d: %s", r.status, r.body)
	}
	if r := mine.do("POST", mine.issues, map[string]any{"title": "Stray", "assignee_id": theirs.me}); r.status != http.StatusUnprocessableEntity {
		t.Errorf("creating an issue held by their member: %d: %s", r.status, r.body)
	}
	if got := theirs.issue("CHK-1"); got["title"] != "Theirs alone" || got["assignee_id"] != nil || got["version"] != float64(1) {
		t.Errorf("their CHK-1 changed: %v", got)
	}
}

func TestMeListsOnlyMyWorkspaces(t *testing.T) {
	h := newHarness(t)
	mine, theirs := h.team("Mine"), h.team("Theirs")
	got := mine.must(http.StatusOK, "GET", "/v1/me", nil)
	list := got["workspaces"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["workspace"].(map[string]any)["slug"] != mine.slug {
		t.Errorf("me lists %v", list)
	}
	// Taking their address is refused, and tells me nothing but that.
	r := mine.do("POST", "/v1/workspaces", map[string]any{"name": "Squatter", "slug": theirs.slug})
	if r.status != http.StatusConflict || strings.Contains(string(r.body), "Theirs") {
		t.Errorf("creating a workspace at their address: %d: %s", r.status, r.body)
	}
	if n := len(theirs.must(http.StatusOK, "GET", theirs.base, nil)["members"].([]any)); n != 1 {
		t.Errorf("their workspace now has %d members", n)
	}
}

func TestEveryRouteNeedsASignIn(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	populate(tm)

	expired, _ := identity.SignDev(secret, tm.subject, "", -time.Minute)
	wrongSecret, _ := identity.SignDev("another-secret-that-is-long-enough-456", tm.subject, "", time.Hour)
	unsigned, _ := jwt.NewWithClaims(jwt.SigningMethodNone, jwt.MapClaims{
		"iss": identity.DevIssuer, "aud": identity.DevAudience, "sub": tm.subject, "exp": time.Now().Add(time.Hour).Unix(),
	}).SignedString(jwt.UnsafeAllowNoneSignatureType)
	sign := func(claims jwt.MapClaims) string {
		s, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
		return s
	}
	exp := time.Now().Add(time.Hour).Unix()
	tokens := map[string]string{
		"no token":       "",
		"not a token":    "hello",
		"expired":        expired,
		"wrong secret":   wrongSecret,
		"unsigned":       unsigned,
		"wrong issuer":   sign(jwt.MapClaims{"iss": "someone-else", "aud": identity.DevAudience, "sub": tm.subject, "exp": exp}),
		"wrong audience": sign(jwt.MapClaims{"iss": identity.DevIssuer, "aud": "another-service", "sub": tm.subject, "exp": exp}),
		"no expiry":      sign(jwt.MapClaims{"iss": identity.DevIssuer, "aud": identity.DevAudience, "sub": tm.subject}),
		"no subject":     sign(jwt.MapClaims{"iss": identity.DevIssuer, "aud": identity.DevAudience, "exp": exp}),
	}
	before := snapshot(tm)
	for _, rt := range httpapi.Routes() {
		rq := calls[rt.Method+" "+rt.Pattern]
		if !rt.Scoped {
			rq = request{path: rt.Pattern, body: map[string]any{"name": "Planted"}}
		}
		for name, token := range tokens {
			c := &client{h: h, token: token}
			r := c.call(rt.Method, rq, tm.slug)
			if r.status != http.StatusUnauthorized {
				t.Errorf("%s %s with %s: status %d, want 401: %s", rt.Method, rt.Pattern, name, r.status, r.body)
			}
		}
	}
	if after := snapshot(tm); after != before {
		t.Error("a refused request changed the workspace")
	}
}

// Gate, phase 2, already held: an agent's login is refused by the tracker
// API directly. Agents have one way in, the MCP server.
func TestAnAgentsLoginIsRefused(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	populate(tm)
	subject := unique("agent")
	tm.addMember(domain.Agent, "builder-2", subject)
	agent := h.as(subject)

	before := snapshot(tm)
	for _, rt := range httpapi.Routes() {
		rq := calls[rt.Method+" "+rt.Pattern]
		if !rt.Scoped {
			rq = request{path: rt.Pattern, body: map[string]any{"name": "Agent's own"}}
		}
		r := agent.call(rt.Method, rq, tm.slug)
		if r.status != http.StatusForbidden || r.errorCode() != "forbidden" {
			t.Errorf("%s %s as an agent: status %d, want 403: %s", rt.Method, rt.Pattern, r.status, r.body)
		}
	}
	if after := snapshot(tm); after != before {
		t.Error("an agent's refused request changed the workspace")
	}
}
