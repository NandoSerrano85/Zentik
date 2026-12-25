package jiracsv

import (
	"strings"
	"testing"

	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
)

func TestParseMapsStatusesAndPriorities(t *testing.T) {
	in := "\xef\xbb\xbfSummary,Issue key,Status,Status Category,Priority,Assignee,Description\r\n" +
		"Retry webhooks,PAY-1,To Do,To Do,Highest,Ana R.,\"Line one\nline two\"\r\n" +
		"Show tax,PAY-2,Selected for Development,To Do,Medium,,\r\n" +
		"Split form,PAY-3,In Progress,In Progress,High,Nobody Known,\r\n" +
		"Code review,PAY-4,In Review,In Progress,Low,,\r\n" +
		"Shipped,PAY-5,Closed,Done,Trivial,,\r\n" +
		"Odd workflow,PAY-6,Awaiting Legal,In Progress,,,\r\n"
	f, err := Parse(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if f.TotalRows != 6 || len(f.Rows) != 6 || len(f.Skipped) != 0 {
		t.Fatalf("total %d, rows %d, skipped %+v", f.TotalRows, len(f.Rows), f.Skipped)
	}
	want := []struct {
		st domain.Status
		p  domain.Priority
	}{
		{domain.Backlog, domain.Urgent}, {domain.Ready, domain.Medium}, {domain.InProgress, domain.High},
		{domain.InReview, domain.Low}, {domain.Done, domain.Low}, {domain.InProgress, domain.NoPriority},
	}
	for i, w := range want {
		if f.Rows[i].Status != w.st || f.Rows[i].Priority != w.p {
			t.Errorf("row %d: %s, %q; want %s, %q", f.Rows[i].Row, f.Rows[i].Status, f.Rows[i].Priority, w.st, w.p)
		}
	}
	if f.Rows[0].Row != 2 || f.Rows[0].Description != "Line one\nline two" || f.Rows[0].Assignee != "Ana R." {
		t.Errorf("first row: %+v", f.Rows[0])
	}
}

func TestParseSkipsRowsAndSaysWhy(t *testing.T) {
	in := "Summary,Issue key,Status,Priority\n" +
		"Fine,PAY-1,Done,Low\n" +
		"No such status,PAY-2,Awaiting Legal,Low\n" +
		"No status at all,PAY-3,,Low\n" +
		"Too few fields,PAY-4\n" +
		"\n" +
		"Odd priority,PAY-5,Done,P0\n" +
		"Bad key,not a key,Done,Low\n"
	f, err := Parse(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if f.TotalRows != 6 || len(f.Rows) != 2 {
		t.Fatalf("total %d, rows %d: %+v", f.TotalRows, len(f.Rows), f.Rows)
	}
	reasons := map[int]string{}
	for _, s := range f.Skipped {
		reasons[s.Row] = s.Message
	}
	for row, part := range map[int]string{3: "Awaiting Legal", 4: "no status", 5: "2 fields where the header has 4", 7: "not a Jira key"} {
		if !strings.Contains(reasons[row], part) {
			t.Errorf("row %d: reason %q does not mention %q", row, reasons[row], part)
		}
	}
	if len(f.Warnings) != 1 || f.Warnings[0].Row != 6 || !strings.Contains(f.Warnings[0].Message, "P0") {
		t.Errorf("warnings: %+v", f.Warnings)
	}
}

func TestParseReadsRepeatedBlockerColumns(t *testing.T) {
	in := "Summary,Issue key,Status,Inward issue link (Blocks),Inward issue link (Blocks),Outward issue link (Blocks)\n" +
		"Waits on two,PAY-3,To Do,PAY-1,pay-2,PAY-9\n"
	f, err := Parse(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(f.Rows[0].BlockedBy, ",")
	if got != "PAY-1,PAY-2" {
		t.Fatalf("blocked by %q", got)
	}
}

func TestParseRefusesFilesItCannotUse(t *testing.T) {
	for name, in := range map[string]string{
		"empty":      "  \n",
		"no summary": "Issue key,Status\nPAY-1,Done\n",
		"no rows":    "Summary,Status\n",
	} {
		if _, err := Parse(strings.NewReader(in)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestParseBoundsTheWorkOneFileCanAskFor(t *testing.T) {
	rows := func(n int) string {
		var b strings.Builder
		b.WriteString("Summary,Status\n")
		for i := 0; i < n; i++ {
			b.WriteString("An issue,Done\n")
		}
		return b.String()
	}
	if f, err := Parse(strings.NewReader(rows(MaxRows))); err != nil || len(f.Rows) != MaxRows {
		t.Errorf("a file at the row limit: %d rows, %v", len(f.Rows), err)
	}
	if _, err := Parse(strings.NewReader(rows(MaxRows + 1))); err == nil || !strings.Contains(err.Error(), "Nothing was imported") {
		t.Errorf("a file over the row limit: %v", err)
	}

	wide := "Summary" + strings.Repeat(",x", MaxColumns) + "\nAn issue\n"
	if _, err := Parse(strings.NewReader(wide)); err == nil || !strings.Contains(err.Error(), "columns") {
		t.Errorf("a header over the column limit: %v", err)
	}
	// A single row wider than the limit is skipped; the others are kept.
	f, err := Parse(strings.NewReader("Summary,Status\nKept,Done\nWide" + strings.Repeat(",x", MaxColumns) + "\n"))
	if err != nil || len(f.Rows) != 1 || len(f.Skipped) != 1 || f.Skipped[0].Row != 3 {
		t.Errorf("one wide row: rows %d, skipped %v, %v", len(f.Rows), f.Skipped, err)
	}
}

// Jira exports are opened in spreadsheets, where a cell starting with = runs
// as a formula. Zentik never runs or re-exports them: such text is kept as
// the text it is.
func TestParseKeepsFormulaLookingTextAsText(t *testing.T) {
	f, err := Parse(strings.NewReader("Summary,Description,Status\n\"=HYPERLINK(\"\"http://x\"\",\"\"y\"\")\",\"+1+1\",Done\n@SUM(A1),-2,Done\n"))
	if err != nil || len(f.Rows) != 2 {
		t.Fatalf("rows %d, %v", len(f.Rows), err)
	}
	if f.Rows[0].Title != `=HYPERLINK("http://x","y")` || f.Rows[0].Description != "+1+1" || f.Rows[1].Title != "@SUM(A1)" {
		t.Errorf("formula-looking text was altered: %+v", f.Rows)
	}
}
