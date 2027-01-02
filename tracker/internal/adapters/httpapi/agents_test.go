package httpapi_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/httpapi"
	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/identity"
	"github.com/NandoSerrano85/Zentik/tracker/internal/app"
	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
)

// agentCalls gives one valid request for every route for agents, as the
// agent that holds CHK-4 after populate. The tests below fail when a route
// in httpapi.AgentRoutes has no entry here.
var agentCalls = map[string]request{
	"GET /v1/agent/me":                       {path: "/v1/agent/me"},
	"GET /v1/agent/ready":                    {path: "/v1/agent/ready"},
	"GET /v1/agent/issues":                   {path: "/v1/agent/issues?q=First"},
	"GET /v1/agent/issues/{issue}":           {path: "/v1/agent/issues/CHK-1"},
	"PUT /v1/agent/issues/{issue}/claim":     {path: "/v1/agent/issues/CHK-1/claim"},
	"DELETE /v1/agent/issues/{issue}/claim":  {path: "/v1/agent/issues/CHK-4/claim"},
	"POST /v1/agent/issues/{issue}/comments": {path: "/v1/agent/issues/CHK-4/comments", body: map[string]any{"text": "Planted"}},
	"POST /v1/agent/issues/{issue}/review":   {path: "/v1/agent/issues/CHK-4/review", body: map[string]any{"pull_request": "acme/checkout#7"}},
	"POST /v1/agent/issues/{issue}/question": {path: "/v1/agent/issues/CHK-4/question", body: map[string]any{"question": "Planted?"}},
	"POST /v1/agent/changes":                 {path: "/v1/agent/changes", body: map[string]any{"proposal_id": "chg_planted", "kind": "update", "issue": "CHK-1", "set": map[string]any{"priority": "urgent"}, "expect": map[string]any{"priority": "high"}}},
}

// holder is the MCP server acting for the agent populate gave the team.
func holder(tm *team) *client {
	tm.h.t.Helper()
	// An agent's subject is in no reply, by design; read it through the service.
	actor, err := tm.h.svc.ActorIn(tm.h.t.Context(), domain.Identity{Subject: tm.subject}, tm.slug)
	if err != nil {
		tm.h.t.Fatal(err)
	}
	v, err := tm.h.svc.Workspace(tm.h.t.Context(), actor)
	if err != nil {
		tm.h.t.Fatal(err)
	}
	for _, m := range v.Members {
		if m.Name == "builder-1" {
			return tm.h.mcpFor(m.Subject)
		}
	}
	tm.h.t.Fatal("populate did not add builder-1")
	return nil
}

func walkAgentRoutes(t *testing.T, each func(name string, rt httpapi.AgentRoute, rq request)) {
	t.Helper()
	routes := httpapi.AgentRoutes()
	for _, rt := range routes {
		name := rt.Method + " " + rt.Pattern
		rq, ok := agentCalls[name]
		if !ok {
			t.Errorf("%s: no test request. Add one to agentCalls.", name)
			continue
		}
		each(name, rt, rq)
	}
	if len(routes) != len(agentCalls) {
		t.Errorf("%d routes for agents, %d requests in agentCalls: remove the stale ones", len(routes), len(agentCalls))
	}
}

// Gate, phase 2: when 50 agents claim one issue at the same moment, exactly
// one succeeds.
func TestFiftyAgentsClaimOneIssueAndExactlyOneSucceeds(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	tm.newIssue("Wanted by everyone", map[string]any{"status": "ready"})
	const n = 50
	agents := make([]*client, n)
	for k := range agents {
		agents[k] = tm.agent(fmt.Sprintf("builder-%d", k))
	}
	replies := make([]reply, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for k, a := range agents {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			replies[k] = a.do("PUT", "/v1/agent/issues/CHK-1/claim", nil)
		}()
	}
	close(start)
	wg.Wait()

	won := -1
	for k, r := range replies {
		switch {
		case r.status == http.StatusOK && won < 0:
			won = k
		case r.status == http.StatusOK:
			t.Errorf("agents %d and %d both claimed the issue", won, k)
		case r.status != http.StatusConflict || r.errorCode() != "conflict":
			t.Errorf("agent %d: status %d, want 409: %s", k, r.status, r.body)
		}
	}
	if won < 0 {
		t.Fatal("no agent claimed the issue")
	}
	issue := tm.issue("CHK-1")
	if issue["status"] != "in_progress" || issue["claimed_by"] == nil {
		t.Errorf("after the race the issue is %v, claimed by %v", issue["status"], issue["claimed_by"])
	}
	claimed := 0
	for _, e := range history(issue) {
		if e["kind"] == "claimed" {
			claimed++
			if e["actor_id"] != issue["claimed_by"] {
				t.Errorf("history says %v claimed it, the issue says %v", e["actor_id"], issue["claimed_by"])
			}
		}
	}
	if claimed != 1 || issue["version"] != float64(2) {
		t.Errorf("history holds %d claims and the issue is at version %v; want 1 and 2", claimed, issue["version"])
	}
	// The winner holds it; every other agent holds nothing and may take
	// something else.
	tm.newIssue("The next one", map[string]any{"status": "ready"})
	for k, a := range agents {
		r := a.do("PUT", "/v1/agent/issues/CHK-2/claim", nil)
		if k == won && r.status != http.StatusConflict {
			t.Errorf("the winner took a second issue: %d %s", r.status, r.body)
		}
		if k != won && r.status == http.StatusOK {
			a.must(http.StatusOK, "DELETE", "/v1/agent/issues/CHK-2/claim", nil)
		}
	}
}

// One agent asking for two issues at the same moment gets one of them.
func TestAnAgentHoldsOneIssueAtOnceEvenWhenItAsksForTwoTogether(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	const n = 12
	for k := 0; k < n; k++ {
		tm.newIssue(fmt.Sprintf("Issue %d", k), map[string]any{"status": "ready"})
	}
	a := tm.agent("greedy")
	statuses := make([]int, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for k := 0; k < n; k++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			statuses[k] = a.do("PUT", fmt.Sprintf("/v1/agent/issues/CHK-%d/claim", k+1), nil).status
		}()
	}
	close(start)
	wg.Wait()
	ok := 0
	for _, s := range statuses {
		if s == http.StatusOK {
			ok++
		} else if s != http.StatusConflict {
			t.Errorf("a claim answered %d", s)
		}
	}
	if ok != 1 {
		t.Errorf("the agent holds %d issues, want exactly 1", ok)
	}
}

// Agents have one way in. Every route for agents refuses everyone but the
// MCP server: no token, a person's token, the agent's own token, another
// secret. And the MCP server can act only for an agent, never for a person.
func TestRoutesForAgentsAnswerOnlyToTheMCPServer(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	populate(tm)
	agent := holder(tm)
	ownToken, _ := identity.SignDev(secret, agent.subject, "builder-1", time.Hour)
	withAgent := map[string]string{httpapi.AgentHeader: agent.subject}
	before := snapshot(tm)

	callers := map[string]*client{
		"no credential":                 {h: h, headers: withAgent},
		"a person's sign-in":            {h: h, token: tm.token, headers: withAgent},
		"the agent's own sign-in":       {h: h, token: ownToken, headers: withAgent},
		"another secret":                {h: h, token: h.mcpSecret + "x", headers: withAgent},
		"a prefix of the secret":        {h: h, token: h.mcpSecret[:len(h.mcpSecret)-1], headers: withAgent},
		"the secret's hash":             {h: h, token: fmt.Sprintf("%x", httpapi.HashMCPSecret(h.mcpSecret)), headers: withAgent},
		"the secret as the agent's own": {h: h, token: ownToken, headers: map[string]string{httpapi.AgentHeader: h.mcpSecret}},
	}
	walkAgentRoutes(t, func(name string, rt httpapi.AgentRoute, rq request) {
		for who, c := range callers {
			if r := c.call(rt.Method, rq, tm.slug); r.status != http.StatusUnauthorized {
				t.Errorf("%s with %s: status %d, want 401: %s", name, who, r.status, r.body)
			}
		}
		// The MCP server itself, acting for nobody, for a person, and for
		// an agent that does not exist: there is nobody to act as.
		for who, subject := range map[string]string{"no agent named": "", "a person named as the agent": tm.subject, "an unknown agent": unique("ghost"), "a very long name": strings.Repeat("a", 300)} {
			c := &client{h: h, token: h.mcpSecret, headers: map[string]string{httpapi.AgentHeader: subject}}
			if r := c.call(rt.Method, rq, tm.slug); r.status != http.StatusNotFound {
				t.Errorf("%s by the MCP server with %s: status %d, want 404: %s", name, who, r.status, r.body)
			}
		}
	})
	if after := snapshot(tm); after != before {
		t.Errorf("a refused request changed the workspace.\nbefore:\n%s\nafter:\n%s", before, after)
	}

}

// Until the tracker is given the MCP server's secret, the routes for agents
// refuse everyone, whatever they present. An unset secret is never "open".
func TestWithNoSecretConfiguredTheRoutesForAgentsRefuseEveryone(t *testing.T) {
	h := newHarnessWithout(t)
	tm := h.team("Team")
	tm.newIssue("One", map[string]any{"status": "ready"})
	m := tm.addMember(domain.Agent, "builder-1", unique("agent"))
	withAgent := map[string]string{httpapi.AgentHeader: m.Subject}
	// The hash of nothing, as a token, would match a careless comparison
	// against an empty setting.
	empty := fmt.Sprintf("%x", httpapi.HashMCPSecret(""))
	walkAgentRoutes(t, func(name string, rt httpapi.AgentRoute, rq request) {
		for _, token := range []string{"", " ", empty, "anything-at-all-that-is-long-enough-000", tm.token} {
			c := &client{h: h, token: token, headers: withAgent}
			if r := c.call(rt.Method, rq, tm.slug); r.status != http.StatusUnauthorized {
				t.Errorf("%s with token %q and no secret configured: status %d, want 401", name, token, r.status)
			}
		}
	})
}

// An agent reaches its own workspace and no other. It cannot even name
// another: there is no workspace in any address or argument. This walks
// every route as an agent of one workspace and checks that nothing of the
// other is read or changed.
func TestRoutesForAgentsStayInTheAgentsWorkspace(t *testing.T) {
	h := newHarness(t)
	mine, theirs := h.team("Mine"), h.team("Theirs")
	populate(mine)
	populate(theirs)
	// Two issues that exist in their workspace only.
	theirs.newIssue("Private fifth", map[string]any{"status": "ready", "description": "Private to their workspace."})
	theirs.newIssue("Private sixth", map[string]any{"status": "ready"})
	before := snapshot(theirs)
	agent := holder(mine)
	approver := mine.client

	walkAgentRoutes(t, func(name string, rt httpapi.AgentRoute, rq request) {
		// The request as written works on the agent's own workspace. (Not
		// asserted for every route: some undo what another needs.)
		c := agent
		if rt.Approved {
			c = agent.approvedBy(approver)
		}
		r := c.call(rt.Method, rq, "")
		if strings.Contains(string(r.body), "Private fifth") || strings.Contains(string(r.body), "their workspace") {
			t.Errorf("%s returned the other workspace's data: %s", name, r.body)
		}
		// Aimed at an issue only they have, it finds nothing.
		if strings.Contains(rq.path, "CHK-") || rt.Approved {
			aimed := rq
			aimed.path = strings.NewReplacer("CHK-1", "CHK-6", "CHK-4", "CHK-6").Replace(rq.path)
			if body, ok := rq.body.(map[string]any); ok && rt.Approved {
				copied := map[string]any{}
				for k, v := range body {
					copied[k] = v
				}
				copied["issue"], copied["proposal_id"] = "CHK-6", "chg_aimed"
				aimed.body = copied
			}
			if r := c.call(rt.Method, aimed, ""); r.status != http.StatusNotFound {
				t.Errorf("%s aimed at their issue: status %d, want 404: %s", name, r.status, r.body)
			}
		}
	})
	// Their approver cannot approve for my agent, and my agent cannot be
	// handed their member as an assignee or their issue as a blocker.
	for what, body := range map[string]map[string]any{
		"assign to their member": {"proposal_id": "chg_x1", "kind": "update", "issue": "CHK-2", "set": map[string]any{"assignee_id": theirs.me}, "expect": map[string]any{"assignee_id": nil}},
		"block on their issue":   {"proposal_id": "chg_x2", "kind": "add_blocker", "issue": "CHK-2", "blocker": "CHK-6"},
		"create in a project":    {"proposal_id": "chg_x3", "kind": "create", "project": "NOPE", "set": map[string]any{"title": "Stray"}},
	} {
		if r := agent.approvedBy(approver).do("POST", "/v1/agent/changes", body); r.status < 400 {
			t.Errorf("%s: status %d: %s", what, r.status, r.body)
		}
	}
	if r := agent.approvedBy(theirs.client).do("POST", "/v1/agent/changes", map[string]any{"proposal_id": "chg_x4", "kind": "close", "issue": "CHK-2", "expect": map[string]any{"status": "ready"}}); r.status != http.StatusForbidden {
		t.Errorf("their approver approving for my agent: status %d, want 403: %s", r.status, r.body)
	}
	if after := snapshot(theirs); after != before {
		t.Errorf("the other workspace changed.\nbefore:\n%s\nafter:\n%s", before, after)
	}
	// An agent's sign-in belongs to one workspace: the same subject cannot
	// be added to a second.
	func() {
		defer func() { recover() }()
		actor, _ := h.svc.ActorIn(t.Context(), domain.Identity{Subject: theirs.subject}, theirs.slug)
		if _, _, err := h.svc.AddMember(t.Context(), actor, app.NewMember{Kind: domain.Agent, Name: "copy", Subject: agent.subject, AllProjects: true}); err == nil {
			t.Error("one agent sign-in was added to two workspaces")
		}
	}()
}

// The routine work an agent does with nobody's approval: take an issue,
// report on it, ask, hand it over. Each on its own issue only.
func TestAnAgentsRoutineWork(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	tm.newIssue("Blocker", map[string]any{"status": "in_progress"})                          // CHK-1
	tm.newIssue("Blocked", map[string]any{"status": "ready"})                                // CHK-2
	tm.newIssue("Open", map[string]any{"status": "ready", "priority": "high"})               // CHK-3
	tm.newIssue("Held by a person", map[string]any{"status": "ready", "assignee_id": tm.me}) // CHK-4
	tm.newIssue("Not ready", nil)                                                            // CHK-5
	tm.newIssue("Also open", map[string]any{"status": "ready"})                              // CHK-6
	tm.must(http.StatusOK, "PUT", tm.base+"/issues/CHK-2/blockers/CHK-1", nil)
	one, two := tm.agent("builder-1"), tm.agent("builder-2")

	ready := one.must(http.StatusOK, "GET", "/v1/agent/ready", nil)["issues"].([]any)
	var keys []string
	for _, r := range ready {
		keys = append(keys, r.(map[string]any)["key"].(string))
	}
	if got := strings.Join(keys, " "); got != "CHK-3 CHK-6" {
		t.Errorf("ready for agents: %s, want the unblocked, unheld, Ready ones, highest priority first: CHK-3 CHK-6", got)
	}
	for key, why := range map[string]string{"CHK-2": "blocked", "CHK-4": "held by a person", "CHK-5": "not Ready", "CHK-9": "missing"} {
		want := http.StatusConflict
		if key == "CHK-9" {
			want = http.StatusNotFound
		}
		if r := one.do("PUT", "/v1/agent/issues/"+key+"/claim", nil); r.status != want {
			t.Errorf("claiming an issue that is %s: status %d, want %d: %s", why, r.status, want, r.body)
		}
	}

	got := one.must(http.StatusOK, "PUT", "/v1/agent/issues/CHK-3/claim", nil)
	if got["status"] != "in_progress" || got["claim"] == nil {
		t.Fatalf("after a claim: status %v, claim %v", got["status"], got["claim"])
	}
	if r := one.do("PUT", "/v1/agent/issues/CHK-6/claim", nil); r.status != http.StatusConflict {
		t.Errorf("a second claim by the same agent: %d", r.status)
	}
	if r := two.do("PUT", "/v1/agent/issues/CHK-3/claim", nil); r.status != http.StatusConflict {
		t.Errorf("a claim on a held issue: %d", r.status)
	}

	// Only the holder may comment, ask, hand over or release.
	for name, c := range map[string]struct {
		method, path string
		body         any
	}{
		"comment": {"POST", "/v1/agent/issues/CHK-3/comments", map[string]any{"text": "Not mine"}},
		"ask":     {"POST", "/v1/agent/issues/CHK-3/question", map[string]any{"question": "Not mine?"}},
		"submit":  {"POST", "/v1/agent/issues/CHK-3/review", map[string]any{"pull_request": "acme/checkout#1"}},
		"release": {"DELETE", "/v1/agent/issues/CHK-3/claim", nil},
	} {
		if r := two.do(c.method, c.path, c.body); r.status != http.StatusForbidden {
			t.Errorf("%s on another agent's issue: status %d, want 403: %s", name, r.status, r.body)
		}
		// And on an issue nobody holds.
		if r := two.do(c.method, strings.Replace(c.path, "CHK-3", "CHK-6", 1), c.body); r.status != http.StatusForbidden {
			t.Errorf("%s on an unclaimed issue: status %d, want 403: %s", name, r.status, r.body)
		}
	}

	one.must(http.StatusCreated, "POST", "/v1/agent/issues/CHK-3/comments", map[string]any{"text": "Started on the form."})
	asked := one.must(http.StatusOK, "POST", "/v1/agent/issues/CHK-3/question", map[string]any{"question": "Keep the old layout on tablets?"})
	if q := asked["claim"].(map[string]any)["question"]; q != "Keep the old layout on tablets?" || asked["waiting"] != true {
		t.Errorf("after asking: question %v, waiting %v", q, asked["waiting"])
	}
	if r := one.do("POST", "/v1/agent/issues/CHK-3/question", map[string]any{"question": "And again?"}); r.status != http.StatusConflict {
		t.Errorf("a second question before an answer: %d", r.status)
	}
	if r := one.do("POST", "/v1/agent/issues/CHK-3/review", map[string]any{"pull_request": "acme/checkout#12"}); r.status != http.StatusConflict {
		t.Errorf("handing over while waiting on an answer: %d", r.status)
	}
	// The list shows who holds it and that it waits.
	for _, s := range tm.must(http.StatusOK, "GET", tm.issues+"?status=in_progress", nil)["sections"].([]any) {
		for _, r := range s.(map[string]any)["issues"].([]any) {
			if row := r.(map[string]any); row["key"] == "CHK-3" && (row["waiting"] != true || row["claimed_by"] == nil) {
				t.Errorf("the list row: waiting %v, claimed_by %v", row["waiting"], row["claimed_by"])
			}
		}
	}
	answered := tm.must(http.StatusOK, "POST", tm.base+"/issues/CHK-3/answer", map[string]any{"text": "Yes, keep it."})
	if answered["waiting"] != false || answered["claim"].(map[string]any)["question"] != nil {
		t.Errorf("after the answer: waiting %v, claim %v", answered["waiting"], answered["claim"])
	}
	if r := tm.do("POST", tm.base+"/issues/CHK-3/answer", map[string]any{"text": "Again"}); r.status != http.StatusConflict {
		t.Errorf("answering twice: %d", r.status)
	}

	for _, bad := range []string{"", "not a pull request", "https://evil.example/acme/checkout/pull/12", "https://github.com/acme/checkout/pull/0", "acme/../x#1", "https://github.com/acme/checkout/pull/12?x=1"} {
		if r := one.do("POST", "/v1/agent/issues/CHK-3/review", map[string]any{"pull_request": bad}); r.status != http.StatusUnprocessableEntity {
			t.Errorf("pull request %q: status %d, want 422", bad, r.status)
		}
	}
	done := one.must(http.StatusOK, "POST", "/v1/agent/issues/CHK-3/review", map[string]any{"pull_request": "https://github.com/acme/checkout/pull/12"})
	if done["status"] != "in_review" || done["claim"] != nil || len(done["pull_requests"].([]any)) != 1 {
		t.Errorf("after handing over: status %v, claim %v, pull requests %v", done["status"], done["claim"], done["pull_requests"])
	}
	var kinds []string
	for _, e := range history(done) {
		if e["type"] == "event" {
			kinds = append(kinds, str(e["kind"]))
		}
	}
	if got := strings.Join(kinds, " "); got != "created claimed asked answered submitted" {
		t.Errorf("history reads %q", got)
	}
	// The agent is free again, and the same pull request cannot be linked
	// to a second issue.
	one.must(http.StatusOK, "PUT", "/v1/agent/issues/CHK-6/claim", nil)
	if r := one.do("POST", "/v1/agent/issues/CHK-6/review", map[string]any{"pull_request": "acme/checkout#12"}); r.status != http.StatusConflict {
		t.Errorf("one pull request for two issues: %d %s", r.status, r.body)
	}
	released := one.must(http.StatusOK, "DELETE", "/v1/agent/issues/CHK-6/claim", nil)
	if released["status"] != "ready" || released["claim"] != nil {
		t.Errorf("after a release: status %v, claim %v", released["status"], released["claim"])
	}
}

// A person can take work back from an agent at once, and a person's own
// move or hand-over ends the claim too.
func TestAPersonTakesWorkBack(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	for k := 0; k < 3; k++ {
		tm.newIssue(fmt.Sprintf("Issue %d", k), map[string]any{"status": "ready"})
	}
	a := tm.agent("builder-1")

	a.must(http.StatusOK, "PUT", "/v1/agent/issues/CHK-1/claim", nil)
	back := tm.must(http.StatusOK, "DELETE", tm.base+"/issues/CHK-1/claim", nil)
	if back["status"] != "ready" || back["claim"] != nil {
		t.Errorf("after taking it back: status %v, claim %v", back["status"], back["claim"])
	}
	if r := tm.do("DELETE", tm.base+"/issues/CHK-1/claim", nil); r.status != http.StatusConflict {
		t.Errorf("taking back an unclaimed issue: %d", r.status)
	}
	if r := a.do("POST", "/v1/agent/issues/CHK-1/comments", map[string]any{"text": "Still mine?"}); r.status != http.StatusForbidden {
		t.Errorf("the agent commented after losing the issue: %d", r.status)
	}

	a.must(http.StatusOK, "PUT", "/v1/agent/issues/CHK-2/claim", nil)
	moved := tm.must(http.StatusOK, "PATCH", tm.base+"/issues/CHK-2", map[string]any{"version": 2, "status": "backlog"})
	if moved["claim"] != nil {
		t.Errorf("a person moved the issue to Backlog and the agent still holds it")
	}
	a.must(http.StatusOK, "PUT", "/v1/agent/issues/CHK-3/claim", nil)
	given := tm.must(http.StatusOK, "PATCH", tm.base+"/issues/CHK-3", map[string]any{"version": 2, "assignee_id": tm.me})
	if given["claim"] != nil {
		t.Errorf("a person took the issue and the agent still holds it")
	}
	// An edit that does not take the issue away leaves the claim alone.
	a.must(http.StatusOK, "PUT", "/v1/agent/issues/CHK-1/claim", nil)
	edited := tm.must(http.StatusOK, "PATCH", tm.base+"/issues/CHK-1", map[string]any{"version": 4, "priority": "low"})
	if edited["claim"] == nil {
		t.Errorf("changing the priority ended the agent's claim")
	}
}

// The second check: a risky change is refused unless a person who may
// approve is on record for it, even when the MCP server itself asks.
func TestARiskyChangeNeedsAnApproverOnRecord(t *testing.T) {
	h := newHarness(t)
	tm, other := h.team("Team"), h.team("Other")
	populate(tm)
	agent := holder(tm)
	plain := tm.person("Not an approver", false)
	named := tm.person("Named approver", true)
	expired, _ := identity.SignDev(secret, tm.subject, "", -time.Minute)
	agentToken, _ := identity.SignDev(secret, agent.subject, "", time.Hour)

	changes := map[string]map[string]any{
		"create":         {"kind": "create", "project": "CHK", "set": map[string]any{"title": "Proposed by an agent", "priority": "low"}},
		"close":          {"kind": "close", "issue": "CHK-3", "expect": map[string]any{"status": "backlog"}},
		"priority":       {"kind": "update", "issue": "CHK-1", "set": map[string]any{"priority": "urgent"}, "expect": map[string]any{"priority": "high"}},
		"description":    {"kind": "update", "issue": "CHK-2", "set": map[string]any{"description": "Rewritten."}, "expect": map[string]any{"description": ""}},
		"criteria":       {"kind": "update", "issue": "CHK-2", "set": map[string]any{"criteria": []map[string]any{{"text": "It works", "done": false}}}, "expect": map[string]any{"criteria": []any{}}},
		"assignee":       {"kind": "update", "issue": "CHK-2", "set": map[string]any{"assignee_id": tm.me}, "expect": map[string]any{"assignee_id": nil}},
		"add_blocker":    {"kind": "add_blocker", "issue": "CHK-3", "blocker": "CHK-1"},
		"remove_blocker": {"kind": "remove_blocker", "issue": "CHK-2", "blocker": "CHK-1"},
	}
	refusers := map[string]*client{
		"no approver":                   agent,
		"a person who may not approve":  agent.approvedBy(plain),
		"another workspace's approver":  agent.approvedBy(other.client),
		"the agent's own sign-in":       agent.approvedBy(&client{token: agentToken}),
		"an expired sign-in":            agent.approvedBy(&client{token: expired}),
		"the MCP server's own secret":   agent.approvedBy(&client{token: h.mcpSecret}),
		"a token that is not one":       agent.approvedBy(&client{token: "approved"}),
		"a person, by the people's API": nil, // filled in below
	}
	delete(refusers, "a person, by the people's API")
	before := snapshot(tm)
	n := 0
	for what, body := range changes {
		for who, c := range refusers {
			n++
			body["proposal_id"] = fmt.Sprintf("chg_refused_%d", n)
			if r := c.do("POST", "/v1/agent/changes", body); r.status != http.StatusForbidden || r.errorCode() != "forbidden" {
				t.Errorf("%s with %s: status %d, want 403: %s", what, who, r.status, r.body)
			}
		}
	}
	if after := snapshot(tm); after != before {
		t.Fatalf("a refused change was written.\nbefore:\n%s\nafter:\n%s", before, after)
	}

	// The same changes, approved, are written, and history names both the
	// agent and the approver.
	for _, what := range []string{"create", "close", "priority", "description", "criteria", "assignee", "add_blocker", "remove_blocker"} {
		body := changes[what]
		body["proposal_id"] = "chg_ok_" + what
		approver := tm.client
		if what == "priority" {
			approver = named
		}
		got := agent.approvedBy(approver).must(http.StatusOK, "POST", "/v1/agent/changes", body)
		hist := history(got)
		last := hist[len(hist)-1]
		if last["proposal_id"] != body["proposal_id"] || last["approver_id"] == nil || last["actor_id"] == last["approver_id"] {
			t.Errorf("%s: history records proposal %v, approver %v, actor %v", what, last["proposal_id"], last["approver_id"], last["actor_id"])
		}
		// Sending it again writes nothing more.
		r := agent.approvedBy(approver).do("POST", "/v1/agent/changes", body)
		if r.status < 400 {
			t.Errorf("%s applied twice: %d %s", what, r.status, r.body)
		}
	}
	if got := tm.issue("CHK-1"); got["priority"] != "urgent" {
		t.Errorf("the approved priority reads %v", got["priority"])
	}
	if got := tm.issue("CHK-3"); got["status"] != "done" {
		t.Errorf("the closed issue reads %v", got["status"])
	}
	if got := tm.issue("CHK-5"); got["title"] != "Proposed by an agent" || got["status"] != "backlog" {
		t.Errorf("the created issue reads %v, %v", got["title"], got["status"])
	}

	// What a proposal can never do, approved or not.
	for what, body := range map[string]map[string]any{
		"set the title":       {"kind": "update", "issue": "CHK-1", "set": map[string]any{"title": "Renamed"}, "expect": map[string]any{}},
		"set the status":      {"kind": "update", "issue": "CHK-1", "set": map[string]any{"status": "done"}},
		"set the version":     {"kind": "update", "issue": "CHK-1", "set": map[string]any{"version": 9}},
		"delete":              {"kind": "delete", "issue": "CHK-1"},
		"assign to an agent":  {"kind": "update", "issue": "CHK-2", "set": map[string]any{"assignee_id": tm.issue("CHK-4")["claimed_by"]}, "expect": map[string]any{"assignee_id": tm.me}},
		"create with a owner": {"kind": "create", "project": "CHK", "set": map[string]any{"title": "Held", "assignee_id": tm.me}},
		"change nothing":      {"kind": "update", "issue": "CHK-1", "set": map[string]any{"priority": "urgent"}, "expect": map[string]any{"priority": "urgent"}},
		"no proposal named":   {"kind": "close", "issue": "CHK-2", "expect": map[string]any{"status": "ready"}, "proposal_id": ""},
		"an odd proposal id":  {"kind": "close", "issue": "CHK-2", "expect": map[string]any{"status": "ready"}, "proposal_id": "chg 1; DROP"},
		// Something the kind does not take is refused whole, never dropped
		// while the rest is written.
		"set a title beside a field": {"kind": "update", "issue": "CHK-1", "set": map[string]any{"title": "Renamed", "priority": "low"}, "expect": map[string]any{"priority": "high"}},
		"close and set a title":      {"kind": "close", "issue": "CHK-2", "set": map[string]any{"title": "Renamed"}, "expect": map[string]any{"status": "ready"}},
		"block and set a field":      {"kind": "add_blocker", "issue": "CHK-1", "blocker": "CHK-2", "set": map[string]any{"priority": "low"}},
		"block and name a project":   {"kind": "add_blocker", "issue": "CHK-1", "blocker": "CHK-2", "project": "CHK"},
		"update and name a project":  {"kind": "update", "issue": "CHK-1", "project": "CHK", "set": map[string]any{"priority": "low"}, "expect": map[string]any{"priority": "high"}},
		"create and name an issue":   {"kind": "create", "project": "CHK", "issue": "CHK-1", "set": map[string]any{"title": "New"}},
	} {
		if _, ok := body["proposal_id"]; !ok {
			body["proposal_id"] = "chg_never_" + strings.ReplaceAll(what, " ", "_")
		}
		before := snapshot(tm)
		if r := agent.approvedBy(tm.client).do("POST", "/v1/agent/changes", body); r.status != http.StatusUnprocessableEntity {
			t.Errorf("a proposal to %s: status %d, want 422: %s", what, r.status, r.body)
		}
		if after := snapshot(tm); after != before {
			t.Errorf("a refused proposal to %s wrote something", what)
		}
	}
}

// The same approved proposal arrives twice at the same moment: two approvers
// press together, or a retry overtakes the first try. One writes it. The
// other is told it was already applied, by whom and to which issue. It is
// never told "void", which would say that nothing was written.
func TestAProposalSentTwiceAtOnceIsWrittenOnceAndTheOtherHearsApplied(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Checkout")
	tm.newIssue("One", map[string]any{"status": "ready", "priority": "high"})
	tm.newIssue("Two", map[string]any{"status": "ready"})
	second := tm.person("Second approver", true)
	agent := tm.agent("planner")
	approvers := []*client{agent.approvedBy(tm.client), agent.approvedBy(second)}
	priorities := []string{"urgent", "high"}
	updates := 0
	for round := range 40 {
		var body map[string]any
		switch round % 4 {
		case 0, 1: // the field goes back and forth, so each round is a real change
			body = map[string]any{"kind": "update", "issue": "CHK-1",
				"set": map[string]any{"priority": priorities[updates%2]}, "expect": map[string]any{"priority": priorities[(updates+1)%2]}}
			updates++
		case 2:
			body = map[string]any{"kind": "create", "project": "CHK", "set": map[string]any{"title": fmt.Sprintf("Made in round %d", round)}}
		case 3:
			kind := []string{"add_blocker", "remove_blocker"}[round/4%2]
			body = map[string]any{"kind": kind, "issue": "CHK-1", "blocker": "CHK-2"}
		}
		body["proposal_id"] = fmt.Sprintf("chg_twice_%d", round)
		replies := make([]reply, len(approvers))
		var wg sync.WaitGroup
		start := make(chan struct{})
		for k, as := range approvers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				replies[k] = as.do("POST", "/v1/agent/changes", body)
			}()
		}
		close(start)
		wg.Wait()
		wrote, heard := 0, 0
		var written string
		for _, r := range replies {
			switch {
			case r.status == http.StatusOK:
				wrote++
				written = r.json(t)["key"].(string)
			case r.status == http.StatusConflict && r.errorCode() == "conflict":
				heard++
			default:
				t.Fatalf("round %d (%v): answered %d %s", round, body["kind"], r.status, r.body)
			}
		}
		if wrote != 1 || heard != 1 {
			t.Fatalf("round %d (%v): %d wrote it and %d heard it was applied", round, body["kind"], wrote, heard)
		}
		for _, r := range replies {
			if r.status != http.StatusConflict {
				continue
			}
			told := r.json(t)["error"].(map[string]any)
			if told["field"] != "proposal_id" || told["issue"] != written || told["approved_by"] == nil {
				t.Fatalf("round %d: the one who heard was told %v, and %s was written", round, told, written)
			}
			// Who approved is whoever history says, not whoever asked second.
			last := lastEvent(t, tm, written)
			names := map[string]string{}
			for _, m := range tm.must(http.StatusOK, "GET", tm.base, nil)["members"].([]any) {
				names[m.(map[string]any)["id"].(string)] = m.(map[string]any)["name"].(string)
			}
			if told["approved_by"] != names[last["approver_id"].(string)] {
				t.Fatalf("round %d: told it was approved by %v, and history names %v", round, told["approved_by"], names[last["approver_id"].(string)])
			}
		}
	}
}

// lastEvent is the newest change in an issue's history.
func lastEvent(t *testing.T, tm *team, key string) map[string]any {
	t.Helper()
	var last map[string]any
	for _, entry := range tm.issue(key)["history"].([]any) {
		if e := entry.(map[string]any); e["type"] == "event" {
			last = e
		}
	}
	if last == nil {
		t.Fatalf("%s has no event in its history", key)
	}
	return last
}

// Gate, phase 2, on the tracker's side: editing a proposed field voids the
// proposal; adding a comment does not. The check and the write are one
// transaction, so no edit can slip between them.
func TestAProposalIsVoidOnceAFieldItTouchesChanges(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	tm.newIssue("One", map[string]any{"status": "ready", "priority": "high", "description": "As first written."})
	tm.newIssue("Two", map[string]any{"status": "ready"})
	agent := tm.agent("planner").approvedBy(tm.client)
	raise := func(id string) reply {
		return agent.do("POST", "/v1/agent/changes", map[string]any{"proposal_id": id, "kind": "update", "issue": "CHK-1",
			"set": map[string]any{"priority": "urgent"}, "expect": map[string]any{"priority": "high"}})
	}

	// A comment, and an edit to a field the proposal does not touch, leave
	// it standing.
	tm.must(http.StatusCreated, "POST", tm.base+"/issues/CHK-1/comments", map[string]any{"text": "Just a comment."})
	tm.must(http.StatusOK, "PATCH", tm.base+"/issues/CHK-1", map[string]any{"version": 1, "description": "Edited since."})
	if r := raise("chg_stands"); r.status != http.StatusOK {
		t.Fatalf("a comment and an unrelated edit voided the proposal: %d %s", r.status, r.body)
	}

	// Sent again, as after a lost answer, it is "already applied": not void,
	// though the field no longer reads as the proposal expects.
	if r := raise("chg_stands"); r.status != http.StatusConflict || r.errorCode() != "conflict" || !strings.Contains(string(r.body), `"field":"proposal_id"`) {
		t.Errorf("a proposal sent twice: %d %s", r.status, r.body)
	}

	// An edit to the proposed field voids it, even back and forth.
	tm.must(http.StatusOK, "PATCH", tm.base+"/issues/CHK-1", map[string]any{"version": 3, "priority": "low"})
	before := snapshot(tm)
	r := raise("chg_void")
	if r.status != http.StatusConflict || r.errorCode() != "void" {
		t.Errorf("the proposed field changed, yet: %d %s", r.status, r.body)
	}
	for what, body := range map[string]map[string]any{
		"description":     {"kind": "update", "issue": "CHK-1", "set": map[string]any{"description": "New."}, "expect": map[string]any{"description": "As first written."}},
		"status on close": {"kind": "close", "issue": "CHK-1", "expect": map[string]any{"status": "in_review"}},
		"no expectation":  {"kind": "update", "issue": "CHK-1", "set": map[string]any{"priority": "urgent"}},
		"blocker gone":    {"kind": "remove_blocker", "issue": "CHK-1", "blocker": "CHK-2"},
	} {
		body["proposal_id"] = "chg_void_" + strings.ReplaceAll(what, " ", "_")
		if r := agent.do("POST", "/v1/agent/changes", body); r.status != http.StatusConflict || r.errorCode() != "void" {
			t.Errorf("%s: status %d, want 409 void: %s", what, r.status, r.body)
		}
	}
	if after := snapshot(tm); after != before {
		t.Error("a void proposal was written")
	}
}

// Text an agent sends is untrusted, and limited like anyone else's.
func TestWhatAnAgentSendsIsLimited(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	tm.newIssue("One", map[string]any{"status": "ready"})
	a := tm.agent("builder-1")
	a.must(http.StatusOK, "PUT", "/v1/agent/issues/CHK-1/claim", nil)
	for what, c := range map[string]struct {
		path string
		body any
		want int
	}{
		"an empty comment":         {"/v1/agent/issues/CHK-1/comments", map[string]any{"text": "  "}, 422},
		"a comment that is long":   {"/v1/agent/issues/CHK-1/comments", map[string]any{"text": strings.Repeat("a", domain.MaxComment+1)}, 422},
		"a comment with controls":  {"/v1/agent/issues/CHK-1/comments", map[string]any{"text": "fine\x1b[2Jhidden"}, 422},
		"a question that is long":  {"/v1/agent/issues/CHK-1/question", map[string]any{"question": strings.Repeat("a", domain.MaxQuestion+1)}, 422},
		"an unknown field":         {"/v1/agent/issues/CHK-1/comments", map[string]any{"text": "ok", "as": "someone else"}, 422},
		"a body that is too large": {"/v1/agent/issues/CHK-1/comments", `{"text":"` + strings.Repeat("a", 2<<20) + `"}`, 413},
	} {
		if r := a.do("POST", c.path, c.body); r.status != c.want {
			t.Errorf("%s: status %d, want %d", what, r.status, c.want)
		}
	}
	for _, q := range []string{"limit=0x10", "limit=51", "limit=-1", "offset=-1", "offset=10001", "q=" + strings.Repeat("a", 101)} {
		if r := a.do("GET", "/v1/agent/issues?"+q, nil); r.status != http.StatusUnprocessableEntity {
			t.Errorf("search with %s: status %d, want 422", q[:min(len(q), 20)], r.status)
		}
	}
}

// A question must reach a person whatever page its issue is on. The list
// returns every issue whose agent waits on an answer beside the pages, so a
// screen that shows one page of a long section still shows the question.
func TestAQuestionIsListedHoweverFarDownItsIssueIs(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Checkout")
	for range 3 {
		tm.newIssue("Ahead of it", map[string]any{"status": "in_progress", "priority": "urgent"})
	}
	tm.newIssue("Asked about", map[string]any{"status": "ready", "priority": "low"})
	one := tm.agent("builder-1")
	one.must(http.StatusOK, "PUT", "/v1/agent/issues/CHK-4/claim", nil)

	keys := func(rows any) string {
		out := []string{}
		for _, row := range rows.([]any) {
			out = append(out, row.(map[string]any)["key"].(string))
		}
		return strings.Join(out, " ")
	}
	list := func(query string) (page, waiting string) {
		got := tm.must(http.StatusOK, "GET", tm.issues+query, nil)
		for _, s := range got["sections"].([]any) {
			if sec := s.(map[string]any); sec["status"] == "in_progress" {
				page = keys(sec["issues"])
			}
		}
		return page, keys(got["waiting"])
	}
	if _, waiting := list(""); waiting != "" {
		t.Fatalf("nothing was asked, and %q waits", waiting)
	}
	one.must(http.StatusOK, "POST", "/v1/agent/issues/CHK-4/question", map[string]any{"question": "Keep the old layout?"})
	// One page of two rows: the issue is not on it, and its question is still listed.
	for _, query := range []string{"?limit=2", "?status=in_progress&limit=2", "?limit=2&q=Ahead"} {
		if page, waiting := list(query); strings.Contains(page, "CHK-4") || waiting != "CHK-4" {
			t.Errorf("%s: the page holds %q and %q waits", query, page, waiting)
		}
	}
	// Another team's list says nothing of it.
	other := h.team("Billing")
	if got := other.must(http.StatusOK, "GET", other.issues, nil); len(got["waiting"].([]any)) != 0 {
		t.Errorf("another team is told of the question: %v", got["waiting"])
	}
	tm.must(http.StatusOK, "POST", tm.base+"/issues/CHK-4/answer", map[string]any{"text": "Yes."})
	if _, waiting := list("?limit=2"); waiting != "" {
		t.Errorf("answered, and %q still waits", waiting)
	}
}

// A claim lasts 30 minutes from the agent's last activity. Anything the
// agent does through the MCP server's routes starts the time again; nothing
// anyone else does extends it. When the time has passed the issue is Ready
// again with its history, the agent can no longer write to it, and another
// agent can take it.
func TestAClaimRunsOutUnlessItsAgentIsActive(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Checkout")
	tm.newIssue("One", map[string]any{"status": "ready"})
	first, second := tm.agent("builder-1"), tm.agent("builder-2")
	minutes := func(n int) { h.later(time.Duration(n) * time.Minute) }
	held := func(when string, by any) map[string]any {
		t.Helper()
		issue := tm.issue("CHK-1")
		if issue["claimed_by"] != by {
			t.Fatalf("%s: held by %v, want %v (status %v)", when, issue["claimed_by"], by, issue["status"])
		}
		return issue
	}
	claimed := first.must(http.StatusOK, "PUT", "/v1/agent/issues/CHK-1/claim", nil)
	me := claimed["claimed_by"]
	until, err := time.Parse(time.RFC3339Nano, claimed["claim"].(map[string]any)["expires_at"].(string))
	if left := time.Until(until); err != nil || left < 29*time.Minute || left > 31*time.Minute {
		t.Fatalf("a new claim runs for %v: %v", left, err)
	}

	// Each kind of activity renews: a write, a read of its issue, a list.
	for _, activity := range []func(){
		func() {
			first.must(http.StatusCreated, "POST", "/v1/agent/issues/CHK-1/comments", map[string]any{"text": "Still on it."})
		},
		func() { first.must(http.StatusOK, "GET", "/v1/agent/issues/CHK-1", nil) },
		func() { first.must(http.StatusOK, "GET", "/v1/agent/ready", nil) },
	} {
		// Twenty minutes after the one before. Had that one not renewed, the
		// claim would be forty minutes old here, and gone.
		minutes(20)
		activity()
		held("after activity", me)
	}

	// What other people and agents do extends nothing.
	minutes(5)
	tm.must(http.StatusCreated, "POST", tm.base+"/issues/CHK-1/comments", map[string]any{"text": "How is it going?"})
	second.must(http.StatusOK, "GET", "/v1/agent/issues/CHK-1", nil)
	minutes(24) // 29 minutes after its last activity
	held("a minute before the end", me)
	minutes(2)
	issue := held("after 31 minutes of nothing", nil)
	if issue["status"] != "ready" || issue["claim"] != nil {
		t.Fatalf("a run-out claim left the issue %v with claim %v", issue["status"], issue["claim"])
	}
	last := lastEvent(t, tm, "CHK-1")
	if last["kind"] != "expired" || last["actor_id"] != me {
		t.Fatalf("history ends with %v", last)
	}
	changes, _ := json.Marshal(last["changes"])
	if got := string(changes); got != fmt.Sprintf(`[{"field":"status","new":"ready","old":"in_progress"},{"field":"holder","new":null,"old":"%s"}]`, me) {
		t.Errorf("the line in history reads %s", got)
	}
	// History says when it ran out, not when somebody next looked.
	at, _ := time.Parse(time.RFC3339Nano, last["at"].(string))
	if ago := time.Now().Add(time.Duration(h.ahead.Load())).Sub(at); ago < 30*time.Second || ago > 90*time.Second {
		t.Errorf("history dates the end %v before now, want about a minute", ago)
	}
	// Seen again, nothing more is written.
	before := snapshot(tm)
	tm.issue("CHK-1")
	if after := snapshot(tm); after != before {
		t.Error("reading a run-out claim a second time wrote something")
	}

	// Coming back late does not bring the claim back.
	for what, r := range map[string]reply{
		"comment": first.do("POST", "/v1/agent/issues/CHK-1/comments", map[string]any{"text": "Back."}),
		"submit":  first.do("POST", "/v1/agent/issues/CHK-1/review", map[string]any{"pull_request": "acme/checkout#7"}),
		"ask":     first.do("POST", "/v1/agent/issues/CHK-1/question", map[string]any{"question": "Still mine?"}),
		"release": first.do("DELETE", "/v1/agent/issues/CHK-1/claim", nil),
	} {
		if r.status != http.StatusForbidden || !strings.Contains(string(r.body), "30 minutes") {
			t.Errorf("%s after the claim ran out: %d %s", what, r.status, r.body)
		}
	}
	held("after its late return", nil)

	// The next agent takes it, and sees what was said.
	taken := second.must(http.StatusOK, "PUT", "/v1/agent/issues/CHK-1/claim", nil)
	if taken["claimed_by"] == me || taken["status"] != "in_progress" {
		t.Fatalf("the second agent got %v", taken)
	}
	said, _ := json.Marshal(taken["history"])
	if !strings.Contains(string(said), "Still on it.") {
		t.Error("the next agent does not see what the first one wrote")
	}
	// And the first is free to take something else.
	tm.newIssue("Two", map[string]any{"status": "ready"})
	first.must(http.StatusOK, "PUT", "/v1/agent/issues/CHK-2/claim", nil)
}

// While an agent waits for a person's answer its claim does not run out,
// however long the answer takes. The time starts again from the answer.
func TestAClaimPausedForAQuestionDoesNotRunOut(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Checkout")
	tm.newIssue("One", map[string]any{"status": "ready"})
	agent := tm.agent("builder-1")
	claimed := agent.must(http.StatusOK, "PUT", "/v1/agent/issues/CHK-1/claim", nil)
	asked := agent.must(http.StatusOK, "POST", "/v1/agent/issues/CHK-1/question", map[string]any{"question": "Which table?"})
	if asked["claim"].(map[string]any)["expires_at"] != nil {
		t.Errorf("a paused claim shows an end: %v", asked["claim"])
	}
	h.later(49 * time.Hour)
	if issue := tm.issue("CHK-1"); issue["claimed_by"] != claimed["claimed_by"] || issue["waiting"] != true || issue["status"] != "in_progress" {
		t.Fatalf("after two days of waiting: %v held by %v, waiting %v", issue["status"], issue["claimed_by"], issue["waiting"])
	}
	answered := tm.must(http.StatusOK, "POST", tm.base+"/issues/CHK-1/answer", map[string]any{"text": "The orders table."})
	until, err := time.Parse(time.RFC3339Nano, answered["claim"].(map[string]any)["expires_at"].(string))
	now := time.Now().Add(time.Duration(h.ahead.Load()))
	if left := until.Sub(now); err != nil || left < 29*time.Minute || left > 31*time.Minute {
		t.Fatalf("after the answer the claim runs for %v: %v", left, err)
	}
	h.later(29 * time.Minute)
	if tm.issue("CHK-1")["claimed_by"] != claimed["claimed_by"] {
		t.Fatal("the claim ran out less than 30 minutes after the answer")
	}
	h.later(2 * time.Minute)
	if issue := tm.issue("CHK-1"); issue["claimed_by"] != nil || issue["status"] != "ready" {
		t.Fatalf("31 minutes after the answer: %v held by %v", issue["status"], issue["claimed_by"])
	}
}

// Many requests arrive at the moment a claim has run out. It is ended once:
// one line in history, one move to Ready, and exactly one of the agents that
// then ask for the issue gets it.
func TestARunOutClaimIsEndedOnceHoweverManyNotice(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Checkout")
	tm.newIssue("One", map[string]any{"status": "ready"})
	tm.agent("builder-0").must(http.StatusOK, "PUT", "/v1/agent/issues/CHK-1/claim", nil)
	var agents []*client
	for k := 1; k <= 20; k++ {
		agents = append(agents, tm.agent(fmt.Sprintf("builder-%d", k)))
	}
	h.later(31 * time.Minute)
	replies := make([]reply, len(agents))
	var wg sync.WaitGroup
	start := make(chan struct{})
	for k, a := range agents {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			replies[k] = a.do("PUT", "/v1/agent/issues/CHK-1/claim", nil)
		}()
	}
	close(start)
	wg.Wait()
	won := 0
	for k, r := range replies {
		switch {
		case r.status == http.StatusOK:
			won++
		case r.status != http.StatusConflict:
			t.Errorf("agent %d: %d %s", k, r.status, r.body)
		}
	}
	expired := 0
	for _, e := range history(tm.issue("CHK-1")) {
		if e["kind"] == "expired" {
			expired++
		}
	}
	if won != 1 || expired != 1 {
		t.Fatalf("%d agents took the issue and history holds %d run-out lines; want 1 and 1", won, expired)
	}
}

// An agent's request and whatever ends its claim take their locks in the
// same order, so neither is made to wait out the other and be refused. Each
// pair here races an agent's write against a person taking the issue back,
// or against GitHub reporting a merge. Whichever comes second may be
// refused for what it asks; neither may be told the tracker is busy.
func TestAnAgentsRequestAndTheEndOfItsClaimDoNotDeadlock(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Checkout")
	tm.link("CHK", repo)
	agent := tm.agent("builder-1")
	const pairs = 24
	for n := 1; n <= pairs; n++ {
		key := fmt.Sprintf("CHK-%d", n)
		tm.newIssue("An issue", map[string]any{"status": "ready"})
		agent.must(http.StatusOK, "PUT", "/v1/agent/issues/"+key+"/claim", nil)
		var mine, theirs reply
		var wg sync.WaitGroup
		start := make(chan struct{})
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			mine = agent.do("POST", "/v1/agent/issues/"+key+"/comments", map[string]any{"text": "Working on it."})
		}()
		go func() {
			defer wg.Done()
			<-start
			if n%2 == 0 {
				theirs = tm.do("DELETE", tm.base+"/issues/"+key+"/claim", nil)
				return
			}
			body, _ := json.Marshal(pull("closed", 500+n, key+": done", map[string]any{"state": "closed", "merged": true}))
			theirs = h.send(delivery{workspace: tm.id(), id: unique("delivery"), event: "pull_request", body: body})
		}()
		close(start)
		wg.Wait()
		for who, r := range map[string]reply{"the agent": mine, "what ended its claim": theirs} {
			if r.status == http.StatusServiceUnavailable || r.status >= 500 {
				t.Fatalf("pair %d, %s: %d %s", n, who, r.status, r.body)
			}
		}
		if mine.status != http.StatusCreated && mine.status != http.StatusForbidden {
			t.Fatalf("pair %d: the agent's comment answered %d %s", n, mine.status, mine.body)
		}
		if theirs.status != http.StatusOK {
			t.Fatalf("pair %d: ending the claim answered %d %s", n, theirs.status, theirs.body)
		}
		if got := tm.issue(key); got["claimed_by"] != nil {
			t.Fatalf("pair %d: the claim is still there", n)
		}
	}
}

// A person's approval arrives after the agent's claim ran out. The claim is
// ended before the approved change is weighed, so the change is checked
// against the issue as it now stands, back in Ready, and history keeps the
// order things happened in. The approval renews nothing: it is the person's
// act, not the agent's.
func TestAnApprovedChangeFindsARunOutClaimAlreadyEnded(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Checkout")
	tm.newIssue("Retry failed webhooks", map[string]any{"status": "ready"})
	agent := tm.agent("builder-1")
	agent.must(http.StatusOK, "PUT", "/v1/agent/issues/CHK-1/claim", nil)
	h.later(31 * time.Minute)
	// The proposal expects the issue to be Ready, which it is only once the
	// run-out claim has been ended.
	got := agent.approvedBy(tm.client).must(http.StatusOK, "POST", "/v1/agent/changes", map[string]any{
		"proposal_id": "chg_after_expiry", "kind": "close", "issue": "CHK-1", "expect": map[string]any{"status": "ready"}})
	if got["status"] != "done" || got["claimed_by"] != nil {
		t.Fatalf("after the approved change: %v held by %v", got["status"], got["claimed_by"])
	}
	var kinds []string
	for _, e := range history(got) {
		kinds = append(kinds, e["kind"].(string))
	}
	if order := strings.Join(kinds, " "); !strings.HasSuffix(order, "claimed expired changed") {
		t.Errorf("history reads %q; the claim's end comes before the change", order)
	}
}
