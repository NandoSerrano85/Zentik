package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/httpapi"
	"github.com/NandoSerrano85/Zentik/tracker/internal/app"
	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
	"github.com/NandoSerrano85/Zentik/tracker/internal/ports"
)

// least names the least role each workspace route answers to. A route with
// no line here fails, so a new one cannot ship without saying who it is for.
var least = map[string]domain.Role{
	"GET /v1/workspaces/{workspace}":                                      domain.RoleViewer,
	"GET /v1/workspaces/{workspace}/people":                               domain.RoleOwner,
	"POST /v1/workspaces/{workspace}/people":                              domain.RoleOwner,
	"PATCH /v1/workspaces/{workspace}/people/{member}":                    domain.RoleOwner,
	"POST /v1/workspaces/{workspace}/people/{member}/link":                domain.RoleOwner,
	"GET /v1/workspaces/{workspace}/people/{member}/history":              domain.RoleOwner,
	"POST /v1/workspaces/{workspace}/projects":                            domain.RoleOwner,
	"GET /v1/workspaces/{workspace}/projects/{project}/issues":            domain.RoleViewer,
	"POST /v1/workspaces/{workspace}/projects/{project}/issues":           domain.RoleMember,
	"POST /v1/workspaces/{workspace}/projects/{project}/imports/jira-csv": domain.RoleMember,
	"GET /v1/workspaces/{workspace}/issues/{issue}":                       domain.RoleViewer,
	"PATCH /v1/workspaces/{workspace}/issues/{issue}":                     domain.RoleMember,
	"GET /v1/workspaces/{workspace}/proposals/{proposal}":                 domain.RoleApprover,
	"PUT /v1/workspaces/{workspace}/issues/{issue}/blockers/{blocker}":    domain.RoleMember,
	"DELETE /v1/workspaces/{workspace}/issues/{issue}/blockers/{blocker}": domain.RoleMember,
	"POST /v1/workspaces/{workspace}/issues/{issue}/comments":             domain.RoleMember,
	"DELETE /v1/workspaces/{workspace}/issues/{issue}/claim":              domain.RoleMember,
	"POST /v1/workspaces/{workspace}/issues/{issue}/answer":               domain.RoleMember,
}

var rising = []domain.Role{domain.RoleViewer, domain.RoleMember, domain.RoleApprover, domain.RoleOwner}

func TestEveryRouteAnswersToTheRolesItIsFor(t *testing.T) {
	h := newHarness(t)
	for _, rt := range httpapi.Routes() {
		if !rt.Scoped {
			continue
		}
		name := rt.Method + " " + rt.Pattern
		need, ok := least[name]
		if !ok {
			t.Errorf("%s: say in least which roles it answers to", name)
			continue
		}
		t.Run(name, func(t *testing.T) {
			for k, role := range rising {
				tm := h.team("Team")
				populate(tm)
				c := tm.with("Somebody", role)
				c.must(http.StatusOK, "GET", tm.base, nil) // their first time, which is on record
				before := snapshot(tm)
				r := c.call(rt.Method, calls[name], tm.slug)
				if k >= slices.Index(rising, need) {
					if r.status < 200 || r.status > 299 {
						t.Errorf("as %s: status %d, want it to work: %s", role, r.status, r.body)
					}
					continue
				}
				if r.status != http.StatusForbidden || r.errorCode() != "forbidden" {
					t.Errorf("as %s: status %d, want 403: %s", role, r.status, r.body)
				}
				// Refused before anything is asked of the database, in words
				// that say what would help.
				want := "An owner of the workspace can change your role"
				if need == domain.RoleOwner {
					want = "Only an owner"
				}
				if !strings.Contains(string(r.body), want) {
					t.Errorf("as %s: told %s, want it to say %q", role, r.body, want)
				}
				if snapshot(tm) != before {
					t.Errorf("as %s: a refused request changed the workspace", role)
				}
			}
		})
	}
}

// Words that are in the hidden project and nowhere else.
var secrets = []string{"PAY", "Payroll", "Salary", "salary"}

func tells(body []byte) string {
	for _, s := range secrets {
		if strings.Contains(string(body), s) {
			return s
		}
	}
	return ""
}

// twoProjects gives a team a second project, PAY, whose issues touch those
// of CHK in every way there is: each waits on one of the other, an agent
// holds one and has asked about it, and history names keys on both sides.
func twoProjects(h *harness) *team {
	tm := h.team("Team")
	populate(tm)
	tm.must(http.StatusCreated, "POST", tm.base+"/projects", map[string]any{"key": "PAY", "name": "Payroll"})
	for _, title := range []string{"Salary review", "Salary bands", "Salary export"} {
		tm.must(http.StatusCreated, "POST", tm.base+"/projects/PAY/issues", map[string]any{"title": title, "status": "ready", "description": "About salary."})
	}
	tm.must(http.StatusOK, "PUT", tm.base+"/issues/CHK-3/blockers/PAY-1", nil) // stays
	tm.must(http.StatusOK, "PUT", tm.base+"/issues/PAY-1/blockers/CHK-1", nil) // stays
	tm.must(http.StatusOK, "PUT", tm.base+"/issues/CHK-1/blockers/PAY-3", nil) // comes and goes
	tm.must(http.StatusOK, "DELETE", tm.base+"/issues/CHK-1/blockers/PAY-3", nil)
	a := tm.agent("payroll-agent")
	a.must(http.StatusOK, "PUT", "/v1/agent/issues/PAY-2/claim", nil)
	a.must(http.StatusOK, "POST", "/v1/agent/issues/PAY-2/question", map[string]any{"question": "Whose salary?"})
	return tm
}

// Every route that names a project or an issue, asked for one the caller
// cannot open, answers exactly as it does for one that is not there.
func TestAHiddenProjectAnswersLikeOneThatIsNotThere(t *testing.T) {
	h := newHarness(t)
	tm := twoProjects(h)
	before := snapshot(tm) + string(tm.do("GET", tm.base+"/issues/PAY-1", nil).body) + string(tm.do("GET", tm.base+"/issues/PAY-2", nil).body)
	hidden := strings.NewReplacer("/projects/CHK", "/projects/PAY", "/issues/CHK-4", "/issues/PAY-2", "/issues/CHK-", "/issues/PAY-", "/blockers/CHK-", "/blockers/PAY-")
	missing := strings.NewReplacer("/projects/CHK", "/projects/GONE", "/issues/CHK-4", "/issues/GONE-2", "/issues/CHK-", "/issues/GONE-", "/blockers/CHK-", "/blockers/GONE-")
	same := func(name string, got, ghost reply) {
		t.Helper()
		if got.status != http.StatusNotFound || got.errorCode() != "not_found" {
			t.Errorf("%s: status %d, want 404: %s", name, got.status, got.body)
		}
		if a, b := strings.ReplaceAll(string(got.body), "PAY-", "GONE-"), string(ghost.body); a != b || got.status != ghost.status {
			t.Errorf("%s: a hidden project and a missing one answer differently:\n%s\n%s", name, a, b)
		}
	}
	tried := 0
	for _, role := range []domain.Role{domain.RoleViewer, domain.RoleMember, domain.RoleApprover} {
		c := tm.with("Limited "+string(role), role, "CHK")
		for _, rt := range httpapi.Routes() {
			name := rt.Method + " " + rt.Pattern
			if !strings.Contains(rt.Pattern, "{project}") && !strings.Contains(rt.Pattern, "{issue}") || slices.Index(rising, least[name]) > slices.Index(rising, role) {
				continue
			}
			tried++
			rq, ghost := calls[name], calls[name]
			rq.path, ghost.path = hidden.Replace(rq.path), missing.Replace(ghost.path)
			same(string(role)+": "+name, c.call(rt.Method, rq, tm.slug), c.call(rt.Method, ghost, tm.slug))
		}
	}
	if tried < 20 {
		t.Errorf("only %d requests tried", tried)
	}
	// One end of a link is not enough.
	c := tm.with("One end", domain.RoleMember, "CHK")
	for _, path := range []string{"/issues/CHK-1/blockers/PAY-1", "/issues/PAY-1/blockers/CHK-1"} {
		same("PUT "+path, c.do("PUT", tm.base+path, nil), c.do("PUT", tm.base+strings.ReplaceAll(path, "PAY", "GONE"), nil))
	}
	// An agent held to CHK, on every route for agents.
	m := tm.add(app.NewMember{Kind: domain.Agent, Name: "limited-agent", Subject: unique("agent"), Projects: []string{"CHK"}})
	agent := h.mcpFor(m.Subject)
	walkAgentRoutes(t, func(name string, rt httpapi.AgentRoute, rq request) {
		if !strings.Contains(rt.Pattern, "{issue}") {
			return
		}
		key := rq.path[strings.Index(rq.path, "CHK-"):][:5]
		same("agent: "+name, agent.do(rt.Method, strings.ReplaceAll(rq.path, key, "PAY-1"), rq.body), agent.do(rt.Method, strings.ReplaceAll(rq.path, key, "GONE-1"), rq.body))
	})
	same("agent: ready in it", agent.do("GET", "/v1/agent/ready?project=PAY", nil), agent.do("GET", "/v1/agent/ready?project=GONE", nil))

	after := snapshot(tm) + string(tm.do("GET", tm.base+"/issues/PAY-1", nil).body) + string(tm.do("GET", tm.base+"/issues/PAY-2", nil).body)
	// Only people were added.
	for _, key := range []string{"/issues/CHK-", "/issues/PAY-"} {
		if strings.Count(before, key) != strings.Count(after, key) {
			t.Error("a refused request changed something")
		}
	}
	if got := tm.issue("PAY-1"); got["version"] != float64(1) || got["title"] != "Salary review" {
		t.Errorf("PAY-1 changed: %v", got)
	}
}

// Whatever a limited person or agent reads, nothing in it names the hidden
// project, its issues or their titles. What waits on hidden work still says
// that it waits.
func TestNothingReadNamesAHiddenProject(t *testing.T) {
	h := newHarness(t)
	tm := twoProjects(h)
	m := tm.add(app.NewMember{Kind: domain.Agent, Name: "limited-agent", Subject: unique("agent"), Projects: []string{"CHK"}})
	agent := h.mcpFor(m.Subject)

	// The owner is shown it, so what follows proves something.
	if tells(tm.do("GET", tm.base+"/issues/CHK-3", nil).body) == "" || tells(tm.do("GET", tm.base+"/issues/CHK-1", nil).body) == "" {
		t.Fatal("the owner is not shown the links to PAY either")
	}
	paths := func(c *client) []string {
		if c == agent {
			return []string{"/v1/agent/me", "/v1/agent/ready", "/v1/agent/issues", "/v1/agent/issues?q=salary", "/v1/agent/issues?q=PAY", "/v1/agent/issues/CHK-1", "/v1/agent/issues/CHK-2", "/v1/agent/issues/CHK-3", "/v1/agent/issues/CHK-4"}
		}
		return []string{"/v1/me", tm.base, tm.issues, tm.issues + "?q=salary", tm.issues + "?q=PAY", tm.issues + "?status=ready", tm.base + "/issues/CHK-1", tm.base + "/issues/CHK-2", tm.base + "/issues/CHK-3", tm.base + "/issues/CHK-4"}
	}
	readers := map[string]*client{"agent": agent}
	for _, role := range []domain.Role{domain.RoleViewer, domain.RoleMember, domain.RoleApprover} {
		readers[string(role)] = tm.with("Limited "+string(role), role, "CHK")
	}
	for who, c := range readers {
		for _, path := range paths(c) {
			r := c.do("GET", path, nil)
			if r.status != http.StatusOK {
				t.Errorf("%s: GET %s: %d %s", who, path, r.status, r.body)
			}
			if word := tells(r.body); word != "" {
				t.Errorf("%s: GET %s tells of the hidden project (%s): %s", who, path, word, r.body)
			}
		}
		base := tm.base + "/issues/"
		if c == agent {
			base = "/v1/agent/issues/"
		}
		waits := c.must(http.StatusOK, "GET", base+"CHK-3", nil)
		if waits["hidden_blockers"] != float64(1) || len(waits["blocked_by"].([]any)) != 0 {
			t.Errorf("%s: CHK-3 waits on hidden work and says blocked_by %v, hidden_blockers %v", who, waits["blocked_by"], waits["hidden_blockers"])
		}
		was := c.must(http.StatusOK, "GET", base+"CHK-1", nil)
		if was["hidden_blockers"] != float64(0) {
			t.Errorf("%s: CHK-1 waits on nothing now and says hidden_blockers %v", who, was["hidden_blockers"])
		}
		n := 0
		for _, e := range history(was) {
			raw, _ := json.Marshal(e["changes"])
			n += strings.Count(string(raw), domain.HiddenIssue)
		}
		if n != 2 {
			t.Errorf("%s: history of CHK-1 mentions an issue they cannot open %d times, want 2 (added, removed)", who, n)
		}
	}
	// The list says it too, and a link inside CHK is told as ever.
	c := readers["viewer"]
	for _, sec := range c.must(http.StatusOK, "GET", tm.issues, nil)["sections"].([]any) {
		for _, row := range sec.(map[string]any)["issues"].([]any) {
			r := row.(map[string]any)
			if r["key"] == "CHK-3" && r["hidden_blockers"] != float64(1) || r["key"] == "CHK-2" && str(r["blocked_by"]) != "[CHK-1]" {
				t.Errorf("a row of the list: %v", r)
			}
		}
	}

	// Work that waits on hidden work is not open to an agent.
	tm.must(http.StatusOK, "PATCH", tm.base+"/issues/CHK-3", map[string]any{"version": 1, "status": "ready"})
	if ready := agent.do("GET", "/v1/agent/ready", nil); strings.Contains(string(ready.body), "CHK-3") || !strings.Contains(string(ready.body), "CHK-1") {
		t.Errorf("ready for agents: %s", ready.body)
	}
	r := agent.do("PUT", "/v1/agent/issues/CHK-3/claim", nil)
	if r.status != http.StatusConflict || tells(r.body) != "" || !strings.Contains(string(r.body), "a project you cannot open") {
		t.Errorf("an agent claimed work that waits on hidden work: %d %s", r.status, r.body)
	}
	tm.must(http.StatusOK, "PATCH", tm.base+"/issues/PAY-1", map[string]any{"version": 1, "status": "done"})
	if ready := agent.do("GET", "/v1/agent/ready", nil); !strings.Contains(string(ready.body), "CHK-3") {
		t.Errorf("once the hidden work is done: %s", ready.body)
	}
	// A loop through a hidden issue is refused without naming it.
	tm.must(http.StatusOK, "PUT", tm.base+"/issues/PAY-3/blockers/CHK-2", nil)
	tm.must(http.StatusOK, "PUT", tm.base+"/issues/CHK-3/blockers/PAY-3", nil)
	r = readers["member"].do("PUT", tm.base+"/issues/CHK-2/blockers/CHK-3", nil)
	if r.status != http.StatusUnprocessableEntity || tells(r.body) != "" {
		t.Errorf("a loop through a hidden issue: %d %s", r.status, r.body)
	}
}

func people(tm *team, c *client) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, p := range c.must(http.StatusOK, "GET", tm.base+"/people", nil)["people"].([]any) {
		p := p.(map[string]any)
		out[str(p["name"])] = p
	}
	return out
}

func accessHistory(tm *team, member, query string) []any {
	tm.h.t.Helper()
	return tm.must(http.StatusOK, "GET", tm.base+"/people/"+member+"/history"+query, nil)["history"].([]any)
}

func TestAnOwnerManagesWhoIsHere(t *testing.T) {
	h := newHarness(t)
	tm := twoProjects(h)
	bo := h.as(unique("sub"))

	// Added with one project, Bo sees that one.
	added := tm.must(http.StatusCreated, "POST", tm.base+"/people", map[string]any{"name": " Bo  Lind ", "sign_in": bo.subject, "role": "member", "projects": []string{"chk", "CHK"}})
	if added["name"] != "Bo Lind" || added["role"] != "member" || str(added["projects"]) != "[CHK]" || added["all_projects"] != false || added["sign_in"] != bo.subject {
		t.Errorf("added: %v", added)
	}
	id := str(added["id"])
	change := func(version int, body map[string]any) reply {
		body["version"] = version
		return tm.do("PATCH", tm.base+"/people/"+id, body)
	}
	seen := func() string {
		keys := []string{}
		for _, p := range bo.must(http.StatusOK, "GET", tm.base, nil)["projects"].([]any) {
			keys = append(keys, str(p.(map[string]any)["key"]))
		}
		return strings.Join(keys, " ")
	}
	if got := seen(); got != "CHK" {
		t.Errorf("Bo sees %q, want CHK", got)
	}
	bo.must(http.StatusCreated, "POST", tm.base+"/issues/CHK-1/comments", map[string]any{"text": "Hello"})

	// Each change is in force on the next request.
	if r := change(1, map[string]any{"all_projects": false, "projects": []string{"PAY", "CHK"}}); r.status != http.StatusOK {
		t.Fatalf("opening a second project: %d %s", r.status, r.body)
	}
	if got := seen(); got != "CHK PAY" {
		t.Errorf("Bo sees %q, want CHK PAY", got)
	}
	if r := change(2, map[string]any{"role": "viewer", "all_projects": false, "projects": []string{"PAY"}}); r.status != http.StatusOK {
		t.Fatalf("a new role and one project: %d %s", r.status, r.body)
	}
	if got := seen(); got != "PAY" {
		t.Errorf("Bo sees %q, want PAY", got)
	}
	if r := bo.do("POST", tm.base+"/issues/PAY-1/comments", map[string]any{"text": "Hello"}); r.status != http.StatusForbidden {
		t.Errorf("a viewer commented: %d %s", r.status, r.body)
	}

	// What the owner was looking at has changed since.
	if r := change(1, map[string]any{"role": "owner", "all_projects": true}); r.status != http.StatusConflict || r.errorCode() != "stale" {
		t.Errorf("a change on an old version: %d %s", r.status, r.body)
	}
	// The same again is no change, and leaves no line.
	if r := change(3, map[string]any{"role": "viewer"}); r.status != http.StatusOK || r.json(t)["version"] != float64(3) {
		t.Errorf("no change: %d %s", r.status, r.body)
	}

	// Ended: gone at once, and everything they wrote stays, with their name.
	if r := change(3, map[string]any{"ended": true}); r.status != http.StatusOK {
		t.Fatalf("ending access: %d %s", r.status, r.body)
	}
	if r := bo.do("GET", tm.base, nil); r.status != http.StatusNotFound {
		t.Errorf("Bo still reads the workspace: %d %s", r.status, r.body)
	}
	if n := len(bo.must(http.StatusOK, "GET", "/v1/me", nil)["workspaces"].([]any)); n != 0 {
		t.Errorf("Bo is still in %d workspaces", n)
	}
	named := false
	for _, m := range tm.must(http.StatusOK, "GET", tm.base, nil)["members"].([]any) {
		m := m.(map[string]any)
		named = named || m["id"] == id && m["name"] == "Bo Lind" && m["ended"] == true && len(m["projects"].([]any)) == 0
	}
	if !named {
		t.Error("the members no longer name Bo, whom history names")
	}
	if r := change(4, map[string]any{"role": "member"}); r.status != http.StatusConflict {
		t.Errorf("changing access that ended: %d %s", r.status, r.body)
	}
	if r := tm.do("POST", tm.base+"/people", map[string]any{"name": "Bo again", "sign_in": bo.subject, "role": "member", "all_projects": true}); r.status != http.StatusConflict {
		t.Errorf("adding the same sign-in again: %d %s", r.status, r.body)
	}
	if r := change(4, map[string]any{"ended": false}); r.status != http.StatusOK {
		t.Fatalf("giving access back: %d %s", r.status, r.body)
	}
	if got := seen(); got != "PAY" {
		t.Errorf("after access was given back Bo sees %q, want PAY", got)
	}

	// All of it is on record, with who did it.
	var lines []string
	bos := accessHistory(tm, id, "")
	slices.Reverse(bos) // newest first
	for k, e := range bos {
		if e.(map[string]any)["number"] != float64(k+1) {
			t.Errorf("change %d is numbered %v", k+1, e)
		}
		e := e.(map[string]any)
		if e["actor_id"] != tm.me {
			t.Errorf("a change to access is not in the owner's name: %v", e)
		}
		line := str(e["kind"])
		for _, c := range e["changes"].([]any) {
			c := c.(map[string]any)
			line += "; " + str(c["field"]) + " " + str(c["old"]) + " > " + str(c["new"])
		}
		lines = append(lines, line)
	}
	want := []string{
		"added; role <nil> > member; projects <nil> > CHK",
		"changed; projects CHK > CHK, PAY",
		"changed; role member > viewer; projects CHK, PAY > PAY",
		"ended",
		"restored; role <nil> > viewer; projects <nil> > PAY",
	}
	if !slices.Equal(lines, want) {
		t.Errorf("history of access:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	if first := people(tm, tm.client)["Team owner"]; first["role"] != "owner" || first["all_projects"] != true || len(accessHistory(tm, tm.me, "")) != 1 {
		t.Errorf("whoever made the workspace: %v", first)
	}
}

func TestWhatIsSaidOfAPersonIsLimited(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	base := func(over map[string]any) map[string]any {
		m := map[string]any{"name": unique("Name"), "sign_in": unique("sub"), "role": "member", "all_projects": true}
		for k, v := range over {
			if v == nil {
				delete(m, k)
			} else {
				m[k] = v
			}
		}
		return m
	}
	for what, c := range map[string]struct {
		over  map[string]any
		field string
	}{
		"no role":                    {map[string]any{"role": nil}, "role"},
		"a role that is not one":     {map[string]any{"role": "admin"}, "role"},
		"an agent":                   {map[string]any{"kind": "agent", "role": nil}, ""},
		"no sign-in":                 {map[string]any{"sign_in": nil}, "sign_in"},
		"a sign-in with a space":     {map[string]any{"sign_in": "a b"}, "sign_in"},
		"a sign-in nobody can see":   {map[string]any{"sign_in": "a\u200bb"}, "sign_in"},
		"a sign-in with a line end":  {map[string]any{"sign_in": "a\nb"}, "sign_in"},
		"a very long sign-in":        {map[string]any{"sign_in": strings.Repeat("a", 256)}, "sign_in"},
		"a sign-in with a filler":    {map[string]any{"sign_in": "a\u3164b"}, "sign_in"},
		"a sign-in with a blank":     {map[string]any{"sign_in": "a\u2800b"}, "sign_in"},
		"a sign-in with a joiner":    {map[string]any{"sign_in": "a\u034fb"}, "sign_in"},
		"a name with nothing in it":  {map[string]any{"name": "a\x00b"}, "name"},
		"a name that shows nothing":  {map[string]any{"name": "\u3164"}, "name"},
		"no name":                    {map[string]any{"name": "  "}, "name"},
		"a very long name":           {map[string]any{"name": strings.Repeat("a", 500)}, "name"},
		"no projects":                {map[string]any{"all_projects": false}, "projects"},
		"a project that is not here": {map[string]any{"all_projects": false, "projects": []string{"CHK", "GONE"}}, "projects"},
		"every project and some":     {map[string]any{"projects": []string{"CHK"}}, "projects"},
		"an owner of one project":    {map[string]any{"role": "owner", "all_projects": false, "projects": []string{"CHK"}}, "projects"},
	} {
		r := tm.do("POST", tm.base+"/people", base(c.over))
		var got struct{ Error struct{ Field string } }
		json.Unmarshal(r.body, &got)
		if r.status != http.StatusUnprocessableEntity || got.Error.Field != c.field {
			t.Errorf("%s: status %d about %q, want 422 about %q: %s", what, r.status, got.Error.Field, c.field, r.body)
		}
	}
	bo := tm.must(http.StatusCreated, "POST", tm.base+"/people", base(nil))
	for what, body := range map[string]map[string]any{
		"no version":                {"role": "viewer"},
		"projects without the word": {"version": 1, "projects": []string{"CHK"}},
		"ended with something else": {"version": 1, "ended": true, "role": "viewer"},
		"a sign-in with a space":    {"version": 1, "sign_in": "an other"},
		"no sign-in":                {"version": 1, "sign_in": ""},
		"a sign-in, and an ending":  {"version": 1, "sign_in": "another", "ended": true},
		"an owner with one project": {"version": 1, "role": "owner", "all_projects": false, "projects": []string{"CHK"}},
	} {
		if r := tm.do("PATCH", tm.base+"/people/"+str(bo["id"]), body); r.status != http.StatusUnprocessableEntity {
			t.Errorf("changing access with %s: %d %s", what, r.status, r.body)
		}
	}
	for _, id := range []string{"00000000-0000-4000-8000-000000000000", "not-an-id", "%27"} {
		if r := tm.do("PATCH", tm.base+"/people/"+id, map[string]any{"version": 1, "ended": true}); r.status != http.StatusNotFound {
			t.Errorf("changing the access of %s: %d %s", id, r.status, r.body)
		}
		if r := tm.do("GET", tm.base+"/people/"+id+"/history", nil); r.status != http.StatusNotFound {
			t.Errorf("the history of %s: %d %s", id, r.status, r.body)
		}
	}
	if n := len(people(tm, tm.client)); n != 2 {
		t.Errorf("%d people after refusals, want 2", n)
	}
}

func TestTheLastOwnerStays(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	path := tm.base + "/people/" + tm.me
	for what, body := range map[string]map[string]any{"another role": {"version": 1, "role": "member"}, "ending": {"version": 1, "ended": true}} {
		if r := tm.do("PATCH", path, body); r.status != http.StatusConflict || !strings.Contains(string(r.body), "at least one owner") {
			t.Errorf("the only owner, %s: %d %s", what, r.status, r.body)
		}
	}
	// One who is named and has never signed in does not count: the name may
	// have been typed wrong.
	second := tm.with("Second", domain.RoleOwner)
	if r := tm.do("PATCH", path, map[string]any{"version": 1, "ended": true}); r.status != http.StatusConflict || !strings.Contains(string(r.body), "has signed in") {
		t.Errorf("leaving the workspace to one who never signed in: %d %s", r.status, r.body)
	}
	// With a second, either may go, and both at once may not.
	second.must(http.StatusOK, "GET", tm.base, nil)
	theirs := tm.base + "/people/" + str(people(tm, tm.client)["Second"]["id"])
	var wg sync.WaitGroup
	got := make([]reply, 2)
	for k, c := range []struct {
		by   *client
		path string
	}{{tm.client, path}, {second, theirs}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[k] = c.by.do("PATCH", c.path, map[string]any{"version": 1, "role": "viewer"})
		}()
	}
	wg.Wait()
	if (got[0].status == http.StatusOK) == (got[1].status == http.StatusOK) {
		t.Errorf("both owners stepped down at once: %d %s and %d %s", got[0].status, got[0].body, got[1].status, got[1].body)
	}
	left, gone := tm.client, second
	if got[0].status == http.StatusOK {
		left, gone = second, tm.client
	}
	if r := gone.do("GET", tm.base+"/people", nil); r.status != http.StatusForbidden {
		t.Errorf("who stepped down still manages people: %d %s", r.status, r.body)
	}
	left.must(http.StatusOK, "GET", tm.base+"/people", nil)
}

// An agent that loses a project, or its access, does not go on holding an
// issue there, not even one paused on a question, which never runs out.
func TestAnAgentThatLosesAccessLetsGo(t *testing.T) {
	h := newHarness(t)
	for what, c := range map[string]struct {
		change map[string]any
		after  int
	}{
		"loses the project": {map[string]any{"version": 1, "all_projects": false, "projects": []string{"CHK"}}, http.StatusNotFound},
		"ends":              {map[string]any{"version": 1, "ended": true}, http.StatusNotFound},
		"keeps the project": {map[string]any{"version": 1, "all_projects": false, "projects": []string{"PAY"}}, http.StatusOK},
	} {
		t.Run(what, func(t *testing.T) {
			tm := twoProjects(h)
			a := people(tm, tm.client)["payroll-agent"]
			tm.must(http.StatusOK, "PATCH", tm.base+"/people/"+str(a["id"]), c.change)
			issue := tm.issue("PAY-2")
			if c.after == http.StatusOK {
				if issue["claimed_by"] != a["id"] {
					t.Errorf("the agent let go of an issue it can still open: %v", issue["claimed_by"])
				}
			} else {
				if issue["claimed_by"] != nil || issue["status"] != "ready" {
					t.Errorf("PAY-2 is %v, held by %v, want Ready and nobody", issue["status"], issue["claimed_by"])
				}
				if e := lastEvent(t, tm, "PAY-2"); e["kind"] != "taken_back" || e["actor_id"] != tm.me {
					t.Errorf("history says %v", e)
				}
			}
			if r := h.mcpFor(str(a["sign_in"])).do("GET", "/v1/agent/issues/PAY-2", nil); r.status != c.after {
				t.Errorf("the agent reads PAY-2: %d %s", r.status, r.body)
			}
		})
	}
}

// An issue is handed only to somebody who can open it and work on it.
func TestAnIssueIsHandedToSomebodyWhoCanWorkOnIt(t *testing.T) {
	h := newHarness(t)
	tm := twoProjects(h)
	tm.with("Limited", domain.RoleMember, "CHK")
	tm.with("Watcher", domain.RoleViewer)
	tm.with("Left", domain.RoleMember)
	all := people(tm, tm.client)
	tm.must(http.StatusOK, "PATCH", tm.base+"/people/"+str(all["Left"]["id"]), map[string]any{"version": 1, "ended": true})
	for _, c := range []struct {
		name, issue string
		may         bool
	}{{"Limited", "CHK-1", true}, {"Limited", "PAY-1", false}, {"Watcher", "CHK-1", false}, {"Left", "CHK-1", false}, {"builder-1", "CHK-1", false}} {
		version := tm.issue(c.issue)["version"]
		r := tm.patch(c.issue, map[string]any{"version": version, "assignee_id": all[c.name]["id"]})
		if c.may != (r.status == http.StatusOK) || !c.may && r.status != http.StatusUnprocessableEntity {
			t.Errorf("handing %s to %s: %d %s", c.issue, c.name, r.status, r.body)
		}
	}
	// An import matches names the same way.
	res := tm.send("POST", tm.base+"/projects/PAY/imports/jira-csv", "text/csv", strings.NewReader("Summary,Issue key,Status,Assignee\nOne,A-1,Done,Limited\nTwo,A-2,Done,Watcher\nThree,A-3,Done,Team owner\n")).json(t)
	if len(res["warnings"].([]any)) != 2 || tm.issue("PAY-4")["assignee_id"] != nil || tm.issue("PAY-6")["assignee_id"] != tm.me {
		t.Errorf("an import: %v", res)
	}
}

// The tracker's own check of an approval, whatever the MCP server did.
func TestAnApproverDecidesOnlyWhereTheyCanLook(t *testing.T) {
	h := newHarness(t)
	tm := twoProjects(h)
	agent := tm.agent("planner")
	limited := tm.with("Limited approver", domain.RoleApprover, "CHK")
	n := 0
	send := func(c *client, body map[string]any) reply {
		n++
		body["proposal_id"] = unique("chg")
		return agent.approvedBy(c).do("POST", "/v1/agent/changes", body)
	}
	low := func(issue string) map[string]any {
		return map[string]any{"kind": "update", "issue": issue, "set": map[string]any{"priority": "low"}, "expect": map[string]any{"priority": nil}}
	}
	for what, body := range map[string]map[string]any{
		"an update in PAY":       low("PAY-1"),
		"an update, stale":       {"kind": "update", "issue": "PAY-1", "set": map[string]any{"priority": "low"}, "expect": map[string]any{"priority": "urgent"}},
		"a new issue in PAY":     {"kind": "create", "project": "pay", "set": map[string]any{"title": "New"}},
		"a link from CHK to PAY": {"kind": "add_blocker", "issue": "CHK-2", "blocker": "PAY-1"},
		"a link from PAY to CHK": {"kind": "add_blocker", "issue": "PAY-3", "blocker": "CHK-2"},
		"a link to take away":    {"kind": "remove_blocker", "issue": "CHK-3", "blocker": "PAY-1"},
	} {
		r := send(limited, body)
		if r.status != http.StatusForbidden || tells(r.body) != "" {
			t.Errorf("%s approved by somebody who cannot open PAY: %d %s", what, r.status, r.body)
		}
	}
	if r := send(limited, low("CHK-3")); r.status != http.StatusOK {
		t.Errorf("an update in CHK approved by the same person: %d %s", r.status, r.body)
	}
	// A proposal already applied in PAY: its issue and approver are not told.
	body := low("PAY-1")
	body["proposal_id"] = "chg_applied_in_pay"
	if r := agent.approvedBy(tm.client).do("POST", "/v1/agent/changes", body); r.status != http.StatusOK {
		t.Fatalf("%d %s", r.status, r.body)
	}
	if r := agent.approvedBy(limited).do("POST", "/v1/agent/changes", body); r.status != http.StatusForbidden || tells(r.body) != "" {
		t.Errorf("asked again by somebody who cannot open PAY: %d %s", r.status, r.body)
	}
	// Whether it was written can be asked without an agent's name. It is not
	// said to somebody who cannot open PAY, who is told what everybody is told
	// of a proposal nobody has written.
	asked := func(c *client, id string) string {
		t.Helper()
		r := c.do("GET", tm.base+"/proposals/"+id, nil)
		if r.status != http.StatusOK {
			t.Fatalf("%d %s", r.status, r.body)
		}
		return strings.TrimSpace(string(r.body))
	}
	if got := asked(tm.client, "chg_applied_in_pay"); !regexp.MustCompile(`^{"approved_by":"[^"]+","issue":"PAY-1","written":true}$`).MatchString(got) {
		t.Errorf("a proposal that was written: %s", got)
	}
	never := asked(tm.client, "chg_never_written")
	if got := asked(limited, "chg_applied_in_pay"); got != never || got != `{"written":false}` {
		t.Errorf("to somebody who cannot open PAY it answers %s, and of one never written %s", got, never)
	}
	if r := tm.do("GET", tm.base+"/proposals/not%20an%20id", nil); r.status != http.StatusUnprocessableEntity {
		t.Errorf("an id that is not one: %d %s", r.status, r.body)
	}
	// An owner closes PAY to the agent. What was written is still found by
	// whoever opens PAY, and nothing new is.
	planner := people(tm, tm.client)["planner"]
	tm.must(http.StatusOK, "PATCH", tm.base+"/people/"+str(planner["id"]), map[string]any{"version": planner["version"], "all_projects": false, "projects": []string{"CHK"}})
	if r := agent.approvedBy(tm.client).do("POST", "/v1/agent/changes", body); r.status != http.StatusConflict || !strings.Contains(string(r.body), `"issue":"PAY-1"`) {
		t.Errorf("a change that was written, after the agent lost its project: %d %s", r.status, r.body)
	}
	if r := agent.approvedBy(limited).do("POST", "/v1/agent/changes", body); r.status != http.StatusForbidden || tells(r.body) != "" {
		t.Errorf("the same, asked by somebody who cannot open PAY: %d %s", r.status, r.body)
	}
	if r := send(tm.client, low("PAY-3")); r.status != http.StatusNotFound {
		t.Errorf("a new change for an agent that lost its project: %d %s", r.status, r.body)
	}
	// Once their access ends or their role is lowered, their token approves
	// nothing, though it has hours left.
	id := str(people(tm, tm.client)["Limited approver"]["id"])
	tm.must(http.StatusOK, "PATCH", tm.base+"/people/"+id, map[string]any{"version": 1, "role": "member"})
	if r := send(limited, low("CHK-2")); r.status != http.StatusForbidden {
		t.Errorf("approved by somebody who is a member now: %d %s", r.status, r.body)
	}
	tm.must(http.StatusOK, "PATCH", tm.base+"/people/"+id, map[string]any{"version": 2, "role": "approver"})
	tm.must(http.StatusOK, "PATCH", tm.base+"/people/"+id, map[string]any{"version": 3, "ended": true})
	if r := send(limited, low("CHK-2")); r.status != http.StatusForbidden {
		t.Errorf("approved by somebody whose access ended: %d %s", r.status, r.body)
	}
}

// Somebody who only reads may be the one whose request ends a claim that ran
// out. The issue returns to Ready in the agent's name, and one in a project
// they cannot open is left for those who can.
func TestAViewersRequestEndsARunOutClaim(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	tm.newIssue("First", map[string]any{"status": "ready"})
	tm.must(http.StatusCreated, "POST", tm.base+"/projects", map[string]any{"key": "PAY", "name": "Payroll"})
	tm.must(http.StatusCreated, "POST", tm.base+"/projects/PAY/issues", map[string]any{"title": "Salary", "status": "ready"})
	one, two := tm.agent("one"), tm.agent("two")
	one.must(http.StatusOK, "PUT", "/v1/agent/issues/CHK-1/claim", nil)
	two.must(http.StatusOK, "PUT", "/v1/agent/issues/PAY-1/claim", nil)
	viewer := tm.with("Viewer", domain.RoleViewer, "CHK")
	h.later(domain.ClaimLength + time.Minute)
	got := viewer.must(http.StatusOK, "GET", tm.base+"/issues/CHK-1", nil)
	if e := history(got)[len(history(got))-1]; got["status"] != "ready" || got["claimed_by"] != nil || e["kind"] != "expired" {
		t.Errorf("a viewer sees CHK-1 %v, held by %v, last entry %v", got["status"], got["claimed_by"], e)
	}
	held := false
	err := h.store.InWorkspace(context.Background(), workspaceID(h, tm), tm.subject, func(tx ports.Tx) error {
		issue, err := tx.IssueByKey("PAY", 1, false)
		if err != nil {
			return err
		}
		c, err := tx.ClaimOn(issue.ID)
		held = c != nil
		return err
	})
	if err != nil || !held {
		t.Errorf("a claim in a project the viewer cannot open: still there %v, error %v", held, err)
	}
	if got := tm.issue("PAY-1"); got["status"] != "ready" || got["claimed_by"] != nil {
		t.Errorf("the owner sees PAY-1 %v, held by %v", got["status"], got["claimed_by"])
	}
}

func workspaceID(h *harness, tm *team) string {
	h.t.Helper()
	a, err := h.svc.ActorIn(context.Background(), domain.Identity{Subject: tm.subject}, tm.slug)
	if err != nil {
		h.t.Fatal(err)
	}
	return a.Workspace.ID
}

// What one workspace says of a sign-in decides nothing in another. An owner
// can name anybody's identifier, and may know it: the start page shows it to
// be sent to an owner.
func TestOneWorkspaceDoesNotDecideAnothersSignIn(t *testing.T) {
	h := newHarness(t)
	mine, theirs := h.team("Mine"), h.team("Theirs")
	populate(mine)
	populate(theirs)

	// Nobody can be named as an agent on the page.
	bo := mine.with("Bo", domain.RoleMember)
	if r := theirs.do("POST", theirs.base+"/people", map[string]any{"kind": "agent", "name": "Planted", "sign_in": bo.subject, "all_projects": true}); r.status != http.StatusUnprocessableEntity {
		t.Errorf("an owner named an agent on the page: %d %s", r.status, r.body)
	}
	// Even where it was done by whoever runs the server, Bo is let in here,
	// and there is refused as an agent is.
	theirs.addMember(domain.Agent, "Planted", bo.subject)
	bo.must(http.StatusOK, "GET", mine.base, nil)
	if n := len(bo.must(http.StatusOK, "GET", "/v1/me", nil)["workspaces"].([]any)); n != 1 {
		t.Errorf("Bo is in %d workspaces, want 1", n)
	}
	if r := bo.do("GET", theirs.base, nil); r.status != http.StatusNotFound {
		t.Errorf("an agent opened its workspace as a person: %d %s", r.status, r.body)
	}

	// The other way round: an agent of ours, named as a person there.
	agent := mine.agent("ours")
	theirs.must(http.StatusCreated, "POST", theirs.base+"/people", map[string]any{"name": "Ours", "sign_in": agent.subject, "role": "approver", "all_projects": true})
	me := agent.must(http.StatusOK, "GET", "/v1/agent/me", nil)
	if got := me["workspace"].(map[string]any)["slug"]; got != mine.slug {
		t.Errorf("our agent works in %v, want %s", got, mine.slug)
	}
	agent.must(http.StatusOK, "PUT", "/v1/agent/issues/CHK-1/claim", nil)
	if r := h.as(agent.subject).do("GET", mine.base, nil); r.status != http.StatusNotFound {
		t.Errorf("our agent opened our workspace as a person: %d %s", r.status, r.body)
	}
}

// An owner puts right an identifier that was typed wrong, until it is used.
func TestASignInTypedWrongIsPutRight(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	bo, wrong := h.as(unique("sub")), unique("wrong")
	added := tm.must(http.StatusCreated, "POST", tm.base+"/people", map[string]any{"name": "Bo", "sign_in": wrong, "role": "member", "all_projects": true})
	path := tm.base + "/people/" + str(added["id"])
	if added["signed_in"] != false {
		t.Errorf("Bo has signed in already: %v", added)
	}
	if r := bo.do("GET", tm.base, nil); r.status != http.StatusNotFound {
		t.Fatalf("Bo is in before the identifier is right: %d", r.status)
	}
	// Somebody else's stays somebody else's, and it is said of the right field.
	r := tm.do("PATCH", path, map[string]any{"version": 1, "sign_in": tm.subject})
	if field := r.json(t)["error"].(map[string]any)["field"]; r.status != http.StatusConflict || field != "sign_in" {
		t.Errorf("giving Bo the owner's identifier: %d %s", r.status, r.body)
	}
	changed := tm.must(http.StatusOK, "PATCH", path, map[string]any{"version": 1, "sign_in": bo.subject})
	if changed["sign_in"] != bo.subject || changed["version"] != float64(2) || changed["role"] != "member" {
		t.Errorf("put right: %v", changed)
	}
	last := accessHistory(tm, str(added["id"]), "")[0].(map[string]any)
	if last["kind"] != "changed" || str(last["changes"]) != str([]any{map[string]any{"field": "sign_in", "old": wrong, "new": bo.subject}}) {
		t.Errorf("history says %v", last)
	}
	bo.must(http.StatusOK, "GET", tm.base, nil)
	if got := people(tm, tm.client)["Bo"]; got["signed_in"] != true {
		t.Errorf("Bo has opened the workspace, and it is not on record: %v", got)
	}
	if r := tm.do("PATCH", path, map[string]any{"version": 2, "sign_in": unique("another")}); r.status != http.StatusConflict {
		t.Errorf("changing an identifier that was used: %d %s", r.status, r.body)
	}
	bo.must(http.StatusOK, "GET", tm.base, nil)

	// Two people cannot have one name or one identifier, and each is said.
	for field, over := range map[string]map[string]any{
		"name":    {"name": "BO", "sign_in": unique("sub")},
		"sign_in": {"name": "Cam", "sign_in": bo.subject},
	} {
		over["role"], over["all_projects"] = "viewer", true
		r := tm.do("POST", tm.base+"/people", over)
		if got := r.json(t)["error"].(map[string]any)["field"]; r.status != http.StatusConflict || got != field {
			t.Errorf("a %s somebody has: %d about %v", field, r.status, got)
		}
	}
	// An agent's is not changed here.
	agent := tm.addMember(domain.Agent, "helper", unique("agent"))
	if r := tm.do("PATCH", tm.base+"/people/"+agent.ID, map[string]any{"version": 1, "sign_in": "another"}); r.status != http.StatusUnprocessableEntity {
		t.Errorf("changing an agent's sign-in: %d %s", r.status, r.body)
	}
}

// Somebody who approved through the MCP server has acted here, though they
// never opened the web app: what they are called stays theirs.
func TestApprovingIsSigningIn(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	populate(tm)
	approver := tm.with("Approver", domain.RoleApprover)
	id := str(people(tm, tm.client)["Approver"]["id"])
	agent := tm.agent("helper").approvedBy(approver)
	agent.must(http.StatusOK, "POST", "/v1/agent/changes", map[string]any{"proposal_id": "chg_first", "kind": "update", "issue": "CHK-1",
		"set": map[string]any{"priority": "low"}, "expect": map[string]any{"priority": "high"}})
	if people(tm, tm.client)["Approver"]["signed_in"] != true {
		t.Error("somebody who approved a change with their own sign-in is shown as never having come in")
	}
	if r := tm.do("PATCH", tm.base+"/people/"+id, map[string]any{"version": 1, "sign_in": "another"}); r.status != http.StatusConflict {
		t.Errorf("the identifier of somebody who approved a change was changed: %d %s", r.status, r.body)
	}
}

// The history of access comes in pages, newest first, and one person's at a
// time.
func TestTheHistoryOfAccessComesInPages(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	bo := tm.must(http.StatusCreated, "POST", tm.base+"/people", map[string]any{"name": "Bo", "sign_in": unique("sub"), "role": "member", "all_projects": true})
	path := tm.base + "/people/" + str(bo["id"])
	for v := 1; v <= app.AccessPage+1; v++ {
		tm.must(http.StatusOK, "PATCH", path, map[string]any{"version": v, "role": []string{"member", "viewer"}[v%2]})
	}
	for _, p := range tm.must(http.StatusOK, "GET", tm.base+"/people", nil)["people"].([]any) {
		if _, has := p.(map[string]any)["history"]; has {
			t.Error("the list of people carries everybody's history")
		}
	}
	first := tm.must(http.StatusOK, "GET", path+"/history", nil)
	list := first["history"].([]any)
	oldest := list[len(list)-1].(map[string]any)["number"]
	if len(list) != app.AccessPage || first["more"] != true || list[0].(map[string]any)["number"] != float64(app.AccessPage+2) || oldest != float64(3) {
		t.Errorf("the first page: %d changes, down to %v, more %v", len(list), oldest, first["more"])
	}
	rest := tm.must(http.StatusOK, "GET", path+"/history?before="+str(oldest), nil)
	if list := rest["history"].([]any); len(list) != 2 || rest["more"] != false || list[1].(map[string]any)["kind"] != "added" {
		t.Errorf("the rest: %v", rest)
	}
	for _, q := range []string{"?before=0", "?before=-1", "?before=x", "?before=99999999999999999999"} {
		if r := tm.do("GET", path+"/history"+q, nil); r.status != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d %s", q, r.status, r.body)
		}
	}
}

// Entries in an issue's history are numbered within it, so that they tell
// nothing of how much happens elsewhere.
func TestHistoryIsNumberedWithinItsIssue(t *testing.T) {
	h := newHarness(t)
	busy, tm := h.team("Busy"), h.team("Team")
	populate(tm)
	populate(busy)
	tm.newIssue("Quiet", nil)
	tm.must(http.StatusOK, "PATCH", tm.base+"/issues/CHK-5", map[string]any{"version": 1, "priority": "low"})
	var ids []string
	for _, e := range history(tm.issue("CHK-5")) {
		ids = append(ids, str(e["id"]))
	}
	if !slices.Equal(ids, []string{"e1", "e2"}) {
		t.Errorf("entries are numbered %v, want e1 and e2", ids)
	}
}
