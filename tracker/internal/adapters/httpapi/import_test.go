package httpapi_test

import (
	"encoding/csv"
	"fmt"
	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/jiracsv"
	"net/http"
	"strings"
	"testing"
	"time"
)

// jiraExport builds a Jira-style CSV of n rows. Every 40th row is broken in
// one of four ways; wantSkipped maps each such row to a word its reason
// must contain.
func jiraExport(n int) (file string, wantSkipped map[int]string) {
	var b strings.Builder
	w := csv.NewWriter(&b)
	w.Write([]string{"Summary", "Issue key", "Issue id", "Issue Type", "Status", "Status Category", "Priority", "Assignee", "Description", "Inward issue link (Blocks)"})
	statuses := [][2]string{{"To Do", "To Do"}, {"Selected for Development", "To Do"}, {"In Progress", "In Progress"}, {"In Review", "In Progress"}, {"Done", "Done"}, {"Awaiting QA", "In Progress"}}
	priorities := []string{"Highest", "High", "Medium", "Low", "Lowest", ""}
	wantSkipped = map[int]string{}
	for k := 1; k <= n; k++ {
		row := k + 1 // the header is row 1
		st := statuses[k%len(statuses)]
		rec := []string{fmt.Sprintf("Imported issue %d, with a comma", k), fmt.Sprintf("OLD-%d", k), fmt.Sprint(10000 + k), "Task", st[0], st[1], priorities[k%len(priorities)], "", "Line one\nline \"two\"", ""}
		if k%7 == 0 {
			rec[7] = "Ana R."
		}
		if k%11 == 0 {
			rec[7] = "Someone Who Left"
		}
		if k > 1 && k%13 == 0 {
			rec[9] = fmt.Sprintf("OLD-%d", k-1)
		}
		if k%40 == 0 {
			switch (k / 40) % 4 {
			case 0:
				rec[0] = "   "
				wantSkipped[row] = "no summary"
			case 1:
				rec[4], rec[5] = "Waiting on Legal", ""
				wantSkipped[row] = "Waiting on Legal"
			case 2:
				rec[1] = "OLD-1"
				wantSkipped[row] = "also on row 2"
			case 3:
				rec[0] = strings.Repeat("long ", 60)
				wantSkipped[row] = "too long"
			}
		}
		w.Write(rec)
	}
	w.Flush()
	return b.String(), wantSkipped
}

type note struct {
	row     int
	key     string
	message string
}

func notes(v any) []note {
	var out []note
	for _, n := range v.([]any) {
		m := n.(map[string]any)
		out = append(out, note{int(m["row"].(float64)), str(m["source_key"]), str(m["message"])})
	}
	return out
}

// Gate, phase 1: a 1,000-row Jira CSV imports, and the summary lists every
// row it skipped and why.
func TestAThousandRowJiraExportImports(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	tm.addMember("person", "Ana R.", "")
	tm.newIssue("Here before the import", nil)

	file, wantSkipped := jiraExport(1000)
	start := time.Now()
	r := tm.send("POST", tm.base+"/projects/CHK/imports/jira-csv", "text/csv", strings.NewReader(file))
	took := time.Since(start)
	if r.status != http.StatusOK {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	res := r.json(t)
	t.Logf("imported %v of %v rows in %s; %d skipped, %d warnings", res["imported"], res["total_rows"], took.Round(time.Millisecond), len(res["skipped"].([]any)), len(res["warnings"].([]any)))

	if res["total_rows"] != float64(1000) {
		t.Errorf("total_rows %v, want 1000", res["total_rows"])
	}
	skipped := notes(res["skipped"])
	if len(skipped) != len(wantSkipped) || len(wantSkipped) != 25 {
		t.Errorf("%d rows skipped, want %d", len(skipped), len(wantSkipped))
	}
	// Every skipped row is listed, with its own reason.
	for _, s := range skipped {
		want, ok := wantSkipped[s.row]
		if !ok {
			t.Errorf("row %d was skipped and should not have been: %s", s.row, s.message)
			continue
		}
		if !strings.Contains(s.message, want) {
			t.Errorf("row %d: reason %q does not say %q", s.row, s.message, want)
		}
		if !strings.HasSuffix(s.message, ".") {
			t.Errorf("row %d: reason %q is not a sentence", s.row, s.message)
		}
		delete(wantSkipped, s.row)
	}
	for row, want := range wantSkipped {
		t.Errorf("row %d should have been skipped (%s) and is not in the summary", row, want)
	}
	// Imported and skipped account for every row.
	if got := int(res["imported"].(float64)) + len(skipped); got != 1000 {
		t.Errorf("imported + skipped = %d, want 1000", got)
	}
	if res["imported"] != float64(975) || res["first_key"] != "CHK-2" || res["last_key"] != "CHK-976" {
		t.Errorf("imported %v as %v to %v, want 975 as CHK-2 to CHK-976", res["imported"], res["first_key"], res["last_key"])
	}

	// The issues are really there, in the right statuses.
	totals := map[string]float64{}
	sum := 0.0
	for _, s := range tm.must(http.StatusOK, "GET", tm.issues, nil)["sections"].([]any) {
		sec := s.(map[string]any)
		totals[str(sec["status"])] = sec["total"].(float64)
		sum += sec["total"].(float64)
	}
	if sum != 976 {
		t.Errorf("the project holds %v issues, want 976: %v", sum, totals)
	}
	for _, st := range []string{"backlog", "ready", "in_progress", "in_review", "done"} {
		if totals[st] < 100 {
			t.Errorf("only %v issues are %s: %v", totals[st], st, totals)
		}
	}

	// Spot checks. Row 2 is OLD-1: status To Do with no assignee.
	first := tm.issue("CHK-2")
	if first["title"] != "Imported issue 1, with a comma" || first["description"] != "Line one\nline \"two\"" || first["imported_from"] != "OLD-1" || first["priority"] != "high" {
		t.Errorf("CHK-2 is %v", first)
	}
	if e := history(first)[0]; e["kind"] != "imported" || e["actor_id"] != tm.me {
		t.Errorf("CHK-2's first history entry is %v", e)
	}
	// OLD-7 belongs to Ana; OLD-11 belonged to someone who is not a member.
	var ana, left, links, unknownPriority int
	for _, w := range notes(res["warnings"]) {
		switch {
		case strings.Contains(w.message, "Someone Who Left is not someone here"):
			left++
		case strings.Contains(w.message, "link was left out"):
			links++
		case strings.Contains(w.message, "priority"):
			unknownPriority++
		}
	}
	for _, i := range tm.must(http.StatusOK, "GET", tm.issues+"?q=ana&limit=200", nil)["sections"].([]any) {
		ana += int(i.(map[string]any)["total"].(float64))
	}
	if ana == 0 || left == 0 {
		t.Errorf("%d issues given to Ana, %d warnings about the missing member", ana, left)
	}
	// OLD-13 waits on OLD-12; both were imported, so the link came too.
	var found bool
	for _, i := range tm.must(http.StatusOK, "GET", tm.issues+"?q=Imported+issue+13,&limit=200", nil)["sections"].([]any) {
		for _, row := range i.(map[string]any)["issues"].([]any) {
			issue := tm.issue(str(row.(map[string]any)["key"]))
			if issue["imported_from"] == "OLD-13" {
				found = true
				if bl := issue["blockers"].([]any); len(bl) != 1 || !strings.HasPrefix(str(bl[0].(map[string]any)["title"]), "Imported issue 12,") {
					t.Errorf("OLD-13's blockers: %v", bl)
				}
			}
		}
	}
	if !found {
		t.Error("OLD-13 was not found after the import")
	}

	// Importing the same file again adds nothing, and says why for each row.
	again := tm.send("POST", tm.base+"/projects/CHK/imports/jira-csv", "text/csv", strings.NewReader(file)).json(t)
	if again["imported"] != float64(0) || len(again["skipped"].([]any)) != 1000 {
		t.Fatalf("second import: imported %v, skipped %d", again["imported"], len(again["skipped"].([]any)))
	}
	before := 0
	for _, s := range notes(again["skipped"]) {
		if strings.Contains(s.message, "imported before, as CHK-") {
			before++
		}
	}
	// The 975 imported rows, and the 6 that repeat OLD-1's key.
	if before != 981 {
		t.Errorf("%d rows said they were imported before, want 981", before)
	}
}

func TestAnImportThatCannotBeUsedChangesNothing(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	for name, file := range map[string]string{
		"empty":       "",
		"no summary":  "Issue key,Status\nOLD-1,Done\n",
		"header only": "Summary,Status\n",
	} {
		r := tm.send("POST", tm.base+"/projects/CHK/imports/jira-csv", "text/csv", strings.NewReader(file))
		if r.status != http.StatusUnprocessableEntity {
			t.Errorf("%s: status %d: %s", name, r.status, r.body)
		}
	}
	// Too many rows, or too many bytes: the whole file is refused.
	rows := "Summary,Status\n" + strings.Repeat("An issue,To Do\n", jiracsv.MaxRows+1)
	if r := tm.send("POST", tm.base+"/projects/CHK/imports/jira-csv", "text/csv", strings.NewReader(rows)); r.status != http.StatusUnprocessableEntity || !strings.Contains(string(r.body), "Nothing was imported") {
		t.Errorf("a file over the row limit: status %d: %.200s", r.status, r.body)
	}
	big := "Summary,Description\nAn issue," + strings.Repeat("x", 21<<20) + "\n"
	if r := tm.send("POST", tm.base+"/projects/CHK/imports/jira-csv", "text/csv", strings.NewReader(big)); r.status != http.StatusRequestEntityTooLarge {
		t.Errorf("a file over 20 MiB: status %d: %.200s", r.status, r.body)
	}
	if r := tm.send("POST", tm.base+"/projects/NOPE/imports/jira-csv", "text/csv", strings.NewReader("Summary,Status\nA,Done\n")); r.status != http.StatusNotFound {
		t.Errorf("import into a missing project: %d", r.status)
	}
	for _, s := range tm.must(http.StatusOK, "GET", tm.issues, nil)["sections"].([]any) {
		if n := s.(map[string]any)["total"]; n != float64(0) {
			t.Errorf("a refused import left %v issues behind", n)
		}
	}
}
