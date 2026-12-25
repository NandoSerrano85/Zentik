package httpapi_test

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"testing"

	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/httpapi"
)

func fields(v any) string {
	m, ok := v.(map[string]any)
	if !ok {
		return fmt.Sprintf("not an object: %T", v)
	}
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	return strings.Join(names, " ")
}

func first(v any) any {
	list, ok := v.([]any)
	if !ok || len(list) == 0 {
		return nil
	}
	return list[0]
}

// The web app reads these routes and field names today, and the MCP
// server's tracker adapter, in another repository, will read them from
// phase 2. Nothing checks the two repositories against each other, so this
// test is the tripwire on this side: a route or field that is renamed or
// removed fails here, and the change has to be made on purpose, in both
// places. Adding a field does not break a reader, but it fails here too, so
// that this list stays the whole contract.
func TestTheRoutesAndFieldsOtherProgramsReadStayPut(t *testing.T) {
	var routes []string
	for _, r := range httpapi.Routes() {
		routes = append(routes, r.Method+" "+r.Pattern)
	}
	wantRoutes := []string{
		"GET /v1/me",
		"POST /v1/workspaces",
		"GET /v1/workspaces/{workspace}",
		"POST /v1/workspaces/{workspace}/projects",
		"GET /v1/workspaces/{workspace}/projects/{project}/issues",
		"POST /v1/workspaces/{workspace}/projects/{project}/issues",
		"POST /v1/workspaces/{workspace}/projects/{project}/imports/jira-csv",
		"GET /v1/workspaces/{workspace}/issues/{issue}",
		"PATCH /v1/workspaces/{workspace}/issues/{issue}",
		"PUT /v1/workspaces/{workspace}/issues/{issue}/blockers/{blocker}",
		"DELETE /v1/workspaces/{workspace}/issues/{issue}/blockers/{blocker}",
		"POST /v1/workspaces/{workspace}/issues/{issue}/comments",
	}
	if got, want := strings.Join(routes, "\n"), strings.Join(wantRoutes, "\n"); got != want {
		t.Errorf("the routes changed.\ngot:\n%s\nwant:\n%s", got, want)
	}

	h := newHarness(t)
	tm := h.team("Team")
	tm.newIssue("The blocker", nil)
	tm.newIssue("The issue", map[string]any{"criteria": []map[string]any{{"text": "It works"}}, "priority": "high"})
	tm.must(http.StatusOK, "PUT", tm.base+"/issues/CHK-2/blockers/CHK-1", nil)
	tm.must(http.StatusCreated, "POST", tm.base+"/issues/CHK-2/comments", map[string]any{"text": "A comment"})
	tm.must(http.StatusOK, "PATCH", tm.base+"/issues/CHK-2", map[string]any{"version": 1, "status": "ready"})

	issue := tm.issue("CHK-2")
	var event, comment any
	for _, e := range history(issue) {
		if e["type"] == "comment" {
			comment = e
		} else if e["kind"] == "changed" {
			event = e
		}
	}
	list := tm.must(http.StatusOK, "GET", tm.issues+"?status=ready", nil)
	workspace := tm.must(http.StatusOK, "GET", tm.base, nil)
	me := tm.must(http.StatusOK, "GET", "/v1/me", nil)
	imported := tm.send("POST", tm.base+"/projects/CHK/imports/jira-csv", "text/csv", strings.NewReader("Summary,Issue key,Status\nOne,OLD-1,Done\n,OLD-2,Done\n")).json(t)
	refused := tm.patch("CHK-2", map[string]any{"version": 1, "status": "done"}).json(t)
	invalid := tm.patch("CHK-2", map[string]any{"version": issue["version"], "status": "blocked"}).json(t)

	const row = "assignee_id blocked_by created_at key number priority status status_changed_at title updated_at version"
	for name, c := range map[string]struct {
		got  any
		want string
	}{
		"an issue":                {issue, row + " blockers criteria description history imported_from"},
		"a criterion":             {first(issue["criteria"]), "done text"},
		"a blocker":               {first(issue["blockers"]), "key status title"},
		"a change in history":     {event, "actor_id at changes id kind type"},
		"one changed field":       {first(event.(map[string]any)["changes"]), "field new old"},
		"a comment in history":    {comment, "actor_id at id text type"},
		"the list":                {list, "sections"},
		"a section of the list":   {first(list["sections"]), "issues status total"},
		"a row of the list":       {first(first(list["sections"]).(map[string]any)["issues"]), row},
		"a workspace":             {workspace, "me members projects workspace"},
		"its name and address":    {workspace["workspace"], "name slug"},
		"a member":                {first(workspace["members"]), "id kind name"},
		"a project":               {first(workspace["projects"]), "key name"},
		"who I am":                {me, "name workspaces"},
		"one of my workspaces":    {first(me["workspaces"]), "member workspace"},
		"an import's summary":     {imported, "first_key imported last_key skipped total_rows warnings"},
		"a skipped row":           {first(imported["skipped"]), "message row source_key"},
		"a refusal":               {refused, "error"},
		"what a refusal says":     {refused["error"], "code message"},
		"a refusal about a field": {invalid["error"], "code field message"},
	} {
		want := strings.Fields(c.want)
		sort.Strings(want)
		if got := fields(c.got); got != strings.Join(want, " ") {
			t.Errorf("%s has fields [%s], want [%s]", name, got, c.want)
		}
	}

	// The values other programs branch on.
	if code := refused["error"].(map[string]any)["code"]; code != "stale" {
		t.Errorf("an edit on an old version is refused with code %v, want stale", code)
	}
	if e := invalid["error"].(map[string]any); e["code"] != "invalid" || e["field"] != "status" {
		t.Errorf("a status that is not one of the five is refused with %v", e)
	}
	if got := fmt.Sprintf("%v %v %v", issue["status"], issue["priority"], first(workspace["members"]).(map[string]any)["kind"]); got != "ready high person" {
		t.Errorf("status, priority and member kind read %q", got)
	}
}

// People may move an issue between any two of the five statuses: the arrows
// in the design describe what agents and GitHub do, not a limit on people.
// Whatever the order, the rules about blockers and history still hold.
func TestAnyStatusToAnyStatusKeepsTheRules(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	statuses := []string{"backlog", "ready", "in_progress", "in_review", "done"}

	tm.newIssue("The blocker", nil) // CHK-1
	issue := tm.newIssue("Moved about", nil)
	tm.must(http.StatusOK, "PUT", tm.base+"/issues/CHK-2/blockers/CHK-1", nil)
	version := tm.issue("CHK-2")["version"].(float64)
	events := len(history(tm.issue("CHK-2")))
	_ = issue

	blockedIn := func(key string) bool {
		for _, s := range tm.must(http.StatusOK, "GET", tm.issues, nil)["sections"].([]any) {
			for _, r := range s.(map[string]any)["issues"].([]any) {
				if row := r.(map[string]any); row["key"] == key {
					return len(row["blocked_by"].([]any)) > 0
				}
			}
		}
		t.Fatalf("%s is not in the list", key)
		return false
	}

	at := "backlog"
	for _, from := range statuses {
		for _, to := range statuses {
			for _, next := range []string{from, to} {
				if next == at {
					continue
				}
				got := tm.must(http.StatusOK, "PATCH", tm.base+"/issues/CHK-2", map[string]any{"version": version, "status": next})
				version++
				events++
				if got["status"] != next || got["version"] != version {
					t.Fatalf("%s to %s: status %v, version %v", at, next, got["status"], got["version"])
				}
				hist := history(got)
				if len(hist) != events {
					t.Fatalf("%s to %s: %d history entries, want %d", at, next, len(hist), events)
				}
				field, old, new := change(hist[len(hist)-1], 0)
				if field != "status" || old != at || new != next {
					t.Fatalf("%s to %s was recorded as %s: %v to %v", at, next, field, old, new)
				}
				// A move never drops the link to what blocks it.
				if n := len(got["blockers"].([]any)); n != 1 {
					t.Fatalf("%s to %s: %d blockers", at, next, n)
				}
				at = next
			}
		}
	}

	// The issue is blocked while its blocker is unfinished, wherever the
	// issue itself stands; and a blocker that reopens blocks again.
	if !blockedIn("CHK-2") {
		t.Error("the issue is not shown as blocked while its blocker is unfinished")
	}
	tm.must(http.StatusOK, "PATCH", tm.base+"/issues/CHK-1", map[string]any{"version": 1, "status": "done"})
	if blockedIn("CHK-2") {
		t.Error("the issue is still shown as blocked after its blocker finished")
	}
	tm.must(http.StatusOK, "PATCH", tm.base+"/issues/CHK-1", map[string]any{"version": 2, "status": "in_progress"})
	if !blockedIn("CHK-2") {
		t.Error("the issue is not blocked again after its blocker was reopened")
	}
	// A loop is refused whatever the statuses are.
	if r := tm.do("PUT", tm.base+"/issues/CHK-1/blockers/CHK-2", nil); r.status != http.StatusUnprocessableEntity {
		t.Errorf("a loop between a reopened and a finished issue: %d: %s", r.status, r.body)
	}
}
