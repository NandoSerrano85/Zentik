package httpapi_test

import (
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"testing"
)

func change(e map[string]any, k int) (field string, old, new any) {
	c := e["changes"].([]any)[k].(map[string]any)
	return c["field"].(string), c["old"], c["new"]
}

// Gate, phase 1, API half: a person can create, move, block and finish an
// issue. The history records each change as an old value beside a new one.
func TestAnIssueFromCreationToDone(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")

	created := tm.newIssue("  Split the payment\nform into steps ", map[string]any{
		"description": "Customers abandon the form on phones.",
		"criteria":    []map[string]any{{"text": "Going back keeps every field"}, {"text": "  "}, {"text": "The payment tests still pass"}},
	})
	if created["key"] != "CHK-1" || created["title"] != "Split the payment form into steps" || created["status"] != "backlog" || created["priority"] != nil {
		t.Fatalf("created %v", created)
	}
	if n := len(created["criteria"].([]any)); n != 2 {
		t.Fatalf("%d criteria, want the 2 that had text", n)
	}
	blocker := tm.newIssue("Rotate the keys", map[string]any{"status": "in_progress"})

	// Move: backlog to ready, then started by me.
	tm.must(http.StatusOK, "PATCH", tm.base+"/issues/CHK-1", map[string]any{"version": 1, "status": "ready", "priority": "high"})
	started := tm.must(http.StatusOK, "PATCH", tm.base+"/issues/CHK-1", map[string]any{"version": 2, "status": "in_progress", "assignee_id": tm.me})
	if started["status"] != "in_progress" || started["assignee_id"] != tm.me || started["version"] != float64(3) {
		t.Fatalf("started %v", started)
	}

	// Block, and see it in the list.
	blocked := tm.must(http.StatusOK, "PUT", tm.base+"/issues/CHK-1/blockers/"+str(blocker["key"]), nil)
	if got := fmt.Sprint(blocked["blocked_by"]); got != "[CHK-2]" {
		t.Fatalf("blocked_by %s", got)
	}
	// Adding the same blocker again changes nothing and writes no event.
	again := tm.must(http.StatusOK, "PUT", tm.base+"/issues/CHK-1/blockers/chk-2", nil)
	if len(history(again)) != len(history(blocked)) {
		t.Error("adding a blocker twice wrote a second event")
	}
	// The blocker finishing unblocks it, without removing the link.
	tm.must(http.StatusOK, "PATCH", tm.base+"/issues/CHK-2", map[string]any{"version": 1, "status": "done"})
	unblocked := tm.issue("CHK-1")
	if len(unblocked["blocked_by"].([]any)) != 0 || len(unblocked["blockers"].([]any)) != 1 {
		t.Fatalf("after the blocker finished: blocked_by %v, blockers %v", unblocked["blocked_by"], unblocked["blockers"])
	}

	// Tick a criterion, comment, finish.
	tm.must(http.StatusOK, "PATCH", tm.base+"/issues/CHK-1", map[string]any{"version": 3, "criteria": []map[string]any{{"text": "Going back keeps every field", "done": true}, {"text": "The payment tests still pass"}}})
	tm.must(http.StatusCreated, "POST", tm.base+"/issues/CHK-1/comments", map[string]any{"text": "Steps one and two work."})
	tm.must(http.StatusOK, "PATCH", tm.base+"/issues/CHK-1", map[string]any{"version": 4, "status": "in_review"})
	done := tm.must(http.StatusOK, "PATCH", tm.base+"/issues/CHK-1", map[string]any{"version": 5, "status": "done"})
	if done["status"] != "done" || done["version"] != float64(6) {
		t.Fatalf("done %v", done)
	}

	hist := history(done)
	var kinds []string
	for _, e := range hist {
		if e["type"] == "comment" {
			kinds = append(kinds, "comment")
		} else {
			kinds = append(kinds, str(e["kind"]))
		}
		if e["actor_id"] != tm.me {
			t.Errorf("history entry by %v, want me", e["actor_id"])
		}
	}
	if got, want := strings.Join(kinds, " "), "created changed changed blocker_added changed comment changed changed"; got != want {
		t.Fatalf("history is %q, want %q", got, want)
	}
	if f, o, n := change(hist[1], 0); f != "status" || o != "backlog" || n != "ready" {
		t.Errorf("first move recorded as %s: %v to %v", f, o, n)
	}
	if f, o, n := change(hist[1], 1); f != "priority" || o != nil || n != "high" {
		t.Errorf("priority recorded as %s: %v to %v", f, o, n)
	}
	if f, o, n := change(hist[2], 0); f != "assignee" || o != nil || n != tm.me {
		t.Errorf("start recorded as %s: %v to %v", f, o, n)
	}
	if f, o, n := change(hist[3], 0); f != "blockers" || o != nil || n != "CHK-2" {
		t.Errorf("block recorded as %s: %v to %v", f, o, n)
	}
	if hist[5]["text"] != "Steps one and two work." {
		t.Errorf("comment is %v", hist[5]["text"])
	}

	// The list shows it under Done, with the count.
	list := tm.must(http.StatusOK, "GET", tm.issues, nil)["sections"].([]any)
	if len(list) != 5 {
		t.Fatalf("%d sections, want the five statuses", len(list))
	}
	last := list[4].(map[string]any)
	if last["status"] != "done" || last["total"] != float64(2) {
		t.Errorf("done section: %v", last)
	}

	// Unblocking by hand removes the link and says so.
	removed := tm.must(http.StatusOK, "DELETE", tm.base+"/issues/CHK-1/blockers/CHK-2", nil)
	hist = history(removed)
	if f, o, n := change(hist[len(hist)-1], 0); f != "blockers" || o != "CHK-2" || n != nil || len(removed["blockers"].([]any)) != 0 {
		t.Errorf("unblock recorded as %s: %v to %v", f, o, n)
	}
}

func TestAnEditBasedOnAnOldVersionWritesNothing(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	tm.newIssue("Original", nil)
	tm.must(http.StatusOK, "PATCH", tm.base+"/issues/CHK-1", map[string]any{"version": 1, "priority": "low"})

	r := tm.patch("CHK-1", map[string]any{"version": 1, "title": "Overwritten", "priority": "urgent"})
	if r.status != http.StatusConflict || r.errorCode() != "stale" {
		t.Fatalf("status %d %s, want 409 stale", r.status, r.body)
	}
	got := tm.issue("CHK-1")
	if got["title"] != "Original" || got["priority"] != "low" || got["version"] != float64(2) || len(history(got)) != 2 {
		t.Errorf("the stale edit left a mark: %v", got)
	}
}

func TestAnEditThatChangesNothingWritesNothing(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	tm.newIssue("Same", map[string]any{"priority": "low"})
	got := tm.must(http.StatusOK, "PATCH", tm.base+"/issues/CHK-1", map[string]any{"version": 1, "title": " Same ", "priority": "low", "assignee_id": nil})
	if got["version"] != float64(1) || len(history(got)) != 1 {
		t.Errorf("version %v, %d history entries", got["version"], len(history(got)))
	}
}

func TestRefusedInputSaysWhatToDo(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	tm.newIssue("An issue", nil)
	tm.addMember("agent", "builder-1", unique("agent"))
	members := tm.must(http.StatusOK, "GET", tm.base, nil)["members"].([]any)
	var agentID string
	for _, m := range members {
		if m.(map[string]any)["kind"] == "agent" {
			agentID = str(m.(map[string]any)["id"])
		}
	}

	cases := []struct {
		name, method, path string
		body               any
		status             int
		field              string
	}{
		{"no title", "POST", tm.issues, map[string]any{"title": "   "}, 422, "title"},
		{"a sixth status", "POST", tm.issues, map[string]any{"title": "T", "status": "blocked"}, 422, "status"},
		{"a fifth priority", "POST", tm.issues, map[string]any{"title": "T", "priority": "critical"}, 422, "priority"},
		{"a title of 256 characters", "POST", tm.issues, map[string]any{"title": strings.Repeat("x", 256)}, 422, "title"},
		{"an unknown field", "POST", tm.issues, map[string]any{"title": "T", "labels": []string{"x"}}, 422, ""},
		{"not JSON", "POST", tm.issues, "title=T", 422, ""},
		{"two objects", "POST", tm.issues, `{"title":"T"}{"title":"U"}`, 422, ""},
		{"no version", "PATCH", tm.base + "/issues/CHK-1", map[string]any{"title": "T"}, 422, "version"},
		{"a sixth status on edit", "PATCH", tm.base + "/issues/CHK-1", map[string]any{"version": 1, "status": "blocked"}, 422, "status"},
		{"a null title", "PATCH", tm.base + "/issues/CHK-1", map[string]any{"version": 1, "title": nil}, 422, "title"},
		{"an unknown field on edit", "PATCH", tm.base + "/issues/CHK-1", map[string]any{"version": 1, "sprint": 4}, 422, "sprint"},
		{"handed to an agent", "PATCH", tm.base + "/issues/CHK-1", map[string]any{"version": 1, "assignee_id": agentID}, 422, "assignee_id"},
		{"handed to nobody known", "PATCH", tm.base + "/issues/CHK-1", map[string]any{"version": 1, "assignee_id": "00000000-0000-4000-8000-000000000000"}, 422, "assignee_id"},
		{"handed to something that is not an id", "PATCH", tm.base + "/issues/CHK-1", map[string]any{"version": 1, "assignee_id": "'; DROP TABLE issues; --"}, 422, "assignee_id"},
		{"an empty comment", "POST", tm.base + "/issues/CHK-1/comments", map[string]any{"text": " \n "}, 422, "text"},
		{"a comment with an escape sequence", "POST", tm.base + "/issues/CHK-1/comments", map[string]any{"text": "red \x1b[31m text"}, 422, "text"},
		{"blocked by itself", "PUT", tm.base + "/issues/CHK-1/blockers/CHK-1", nil, 422, "blocker"},
		{"blocked by a missing issue", "PUT", tm.base + "/issues/CHK-1/blockers/CHK-99", nil, 404, ""},
		{"a key that is not a key", "GET", tm.base + "/issues/CHK-1%27%20OR%201=1", nil, 404, ""},
		{"a missing project", "GET", tm.base + "/projects/NOPE/issues", nil, 404, ""},
		{"a bad project key", "POST", tm.base + "/projects", map[string]any{"key": "c", "name": "Short"}, 422, "key"},
		{"a project key twice", "POST", tm.base + "/projects", map[string]any{"key": "chk", "name": "Again"}, 409, "key"},
		{"a bad list status", "GET", tm.issues + "?status=open", nil, 422, "status"},
		{"a bad list limit", "GET", tm.issues + "?limit=5000", nil, 422, "limit"},
		{"an address that does not exist", "GET", "/v1/nothing", nil, 404, ""},
	}
	for _, c := range cases {
		r := tm.do(c.method, c.path, c.body)
		if r.status != c.status {
			t.Errorf("%s: status %d, want %d: %s", c.name, r.status, c.status, r.body)
			continue
		}
		e := r.json(t)["error"].(map[string]any)
		if c.field != "" && e["field"] != c.field {
			t.Errorf("%s: field %v, want %q", c.name, e["field"], c.field)
		}
		if msg := str(e["message"]); len(msg) < 10 || !strings.HasSuffix(msg, ".") || strings.Contains(msg, "DROP") || strings.Contains(msg, "SQLSTATE") {
			t.Errorf("%s: message %q is not a sentence a person can act on", c.name, msg)
		}
	}
	if got := tm.issue("CHK-1"); got["version"] != float64(1) {
		t.Errorf("a refused request changed the issue: %v", got)
	}
}

func TestBlockersCannotFormALoop(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	for _, title := range []string{"A", "B", "C"} {
		tm.newIssue(title, nil)
	}
	tm.must(http.StatusOK, "PUT", tm.base+"/issues/CHK-2/blockers/CHK-1", nil) // B waits on A
	tm.must(http.StatusOK, "PUT", tm.base+"/issues/CHK-3/blockers/CHK-2", nil) // C waits on B
	for _, path := range []string{"/issues/CHK-1/blockers/CHK-2", "/issues/CHK-1/blockers/CHK-3"} {
		r := tm.do("PUT", tm.base+path, nil)
		if r.status != http.StatusUnprocessableEntity {
			t.Errorf("PUT %s closed a loop: %d %s", path, r.status, r.body)
		}
	}
	if n := len(tm.issue("CHK-1")["blockers"].([]any)); n != 0 {
		t.Errorf("CHK-1 has %d blockers", n)
	}
}

// When many people save the same version at once, exactly one wins, and the
// rest are told nothing was saved.
func TestOfManyEditsToOneVersionExactlyOneWins(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	tm.newIssue("Contended", nil)

	const n = 24
	statuses := make([]int, n)
	var wg sync.WaitGroup
	for k := 0; k < n; k++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses[k] = tm.patch("CHK-1", map[string]any{"version": 1, "title": fmt.Sprintf("Writer %d", k)}).status
		}()
	}
	wg.Wait()
	won, stale := 0, 0
	for _, s := range statuses {
		switch s {
		case http.StatusOK:
			won++
		case http.StatusConflict:
			stale++
		}
	}
	got := tm.issue("CHK-1")
	if won != 1 || stale != n-1 || got["version"] != float64(2) || len(history(got)) != 2 {
		t.Fatalf("%d won, %d stale, version %v, %d history entries", won, stale, got["version"], len(history(got)))
	}
}

func TestIssuesCreatedAtOnceGetDifferentKeys(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	const n = 30
	keys := make([]string, n)
	var wg sync.WaitGroup
	for k := 0; k < n; k++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := tm.do("POST", tm.issues, map[string]any{"title": fmt.Sprintf("Issue %d", k)})
			if r.status == http.StatusCreated {
				keys[k] = str(r.json(t)["key"])
			}
		}()
	}
	wg.Wait()
	nums := map[string]bool{}
	for _, k := range keys {
		nums[k] = true
	}
	if len(nums) != n || !nums["CHK-1"] || !nums[fmt.Sprintf("CHK-%d", n)] || nums[""] {
		sort.Strings(keys)
		t.Fatalf("keys are not CHK-1 to CHK-%d, each once: %v", n, keys)
	}
}

func TestTwoLoopsAddedAtOnceCannotBothLand(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	tm.newIssue("A", nil)
	tm.newIssue("B", nil)
	for round := 0; round < 10; round++ {
		var wg sync.WaitGroup
		statuses := make([]int, 2)
		for k, path := range []string{"/issues/CHK-1/blockers/CHK-2", "/issues/CHK-2/blockers/CHK-1"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				statuses[k] = tm.do("PUT", tm.base+path, nil).status
			}()
		}
		wg.Wait()
		if statuses[0]+statuses[1] != http.StatusOK+http.StatusUnprocessableEntity {
			t.Fatalf("round %d: statuses %v; one should be accepted and the other refused with a reason", round, statuses)
		}
		a, b := len(tm.issue("CHK-1")["blockers"].([]any)), len(tm.issue("CHK-2")["blockers"].([]any))
		if a+b != 1 {
			t.Fatalf("round %d: CHK-1 has %d blockers and CHK-2 has %d; exactly one link should exist", round, a, b)
		}
		tm.do("DELETE", tm.base+"/issues/CHK-1/blockers/CHK-2", nil)
		tm.do("DELETE", tm.base+"/issues/CHK-2/blockers/CHK-1", nil)
	}
}

func TestFindAndPaging(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	ana := tm.addMember("person", "Ana R.", "")
	tm.newIssue("Log the reason for each refund", map[string]any{"status": "ready", "priority": "medium", "assignee_id": ana.ID})
	tm.newIssue("Retry failed webhooks", map[string]any{"status": "ready", "priority": "urgent"})
	tm.newIssue("100% of refunds_fail", map[string]any{"status": "ready", "priority": "low"})
	for k := 0; k < 9; k++ {
		tm.newIssue(fmt.Sprintf("Finished %d", k), map[string]any{"status": "done"})
	}

	find := func(q string) (keys []string, totals map[string]float64) {
		t.Helper()
		totals = map[string]float64{}
		for _, s := range tm.must(http.StatusOK, "GET", tm.issues+"?q="+url.QueryEscape(q), nil)["sections"].([]any) {
			sec := s.(map[string]any)
			totals[str(sec["status"])] = sec["total"].(float64)
			for _, i := range sec["issues"].([]any) {
				keys = append(keys, str(i.(map[string]any)["key"]))
			}
		}
		return keys, totals
	}
	for q, want := range map[string]string{
		"refund":    "CHK-1 CHK-3",
		"REFUND":    "CHK-1 CHK-3",
		"chk-2":     "CHK-2",
		"ana":       "CHK-1",
		"urgent":    "CHK-2",
		"person":    "CHK-1",
		"100%":      "CHK-3",
		"refunds_":  "CHK-3",
		"%":         "CHK-3",
		"_":         "CHK-3",
		"no-such":   "",
		"';--":      "",
		"webhooks ": "CHK-2",
	} {
		keys, _ := find(q)
		if got := strings.Join(keys, " "); got != want {
			t.Errorf("find %q: got %q, want %q", q, got, want)
		}
	}
	// Ready is ordered by priority; Done shows the latest few with the full count.
	keys, totals := find("")
	if got := strings.Join(keys[:3], " "); got != "CHK-2 CHK-1 CHK-3" {
		t.Errorf("ready order %q, want urgent, medium, low", got)
	}
	if totals["done"] != 9 || len(keys) != 3+6 {
		t.Errorf("done total %v, %d rows shown in all, want 9 and 3 ready + 6 done", totals["done"], len(keys))
	}
	more := tm.must(http.StatusOK, "GET", tm.issues+"?status=done&offset=6&limit=50", nil)["sections"].([]any)
	if len(more) != 1 || len(more[0].(map[string]any)["issues"].([]any)) != 3 {
		t.Errorf("the next page of done: %v", more)
	}
}
