// Package jiracsv reads a CSV exported from Jira and maps each row onto
// Zentik's five statuses and four priorities.
package jiracsv

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/NandoSerrano85/Zentik/tracker/internal/app"
	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
)

// statusByName maps the status names Jira's stock workflows use. A name that
// is not here falls back to Jira's own status category.
var statusByName = map[string]domain.Status{
	"backlog": domain.Backlog, "to do": domain.Backlog, "todo": domain.Backlog, "open": domain.Backlog,
	"new": domain.Backlog, "reopened": domain.Backlog,
	"ready": domain.Ready, "selected for development": domain.Ready, "ready for development": domain.Ready, "ready for dev": domain.Ready,
	"in progress": domain.InProgress, "in development": domain.InProgress, "doing": domain.InProgress,
	"in review": domain.InReview, "code review": domain.InReview, "review": domain.InReview, "under review": domain.InReview,
	"done": domain.Done, "closed": domain.Done, "resolved": domain.Done, "complete": domain.Done, "completed": domain.Done,
}

var statusByCategory = map[string]domain.Status{
	"to do": domain.Backlog, "new": domain.Backlog,
	"in progress": domain.InProgress, "indeterminate": domain.InProgress,
	"done": domain.Done, "complete": domain.Done,
}

var priorityByName = map[string]domain.Priority{
	"highest": domain.Urgent, "blocker": domain.Urgent, "critical": domain.Urgent, "urgent": domain.Urgent,
	"high": domain.High, "major": domain.High,
	"medium": domain.Medium, "normal": domain.Medium,
	"low": domain.Low, "lowest": domain.Low, "minor": domain.Low, "trivial": domain.Low,
}

// Limits on one file. A Jira export with every field has a few hundred
// columns; these leave room and still bound the work one request can ask for.
// The HTTP adapter bounds the bytes.
const (
	MaxRows    = 10000
	MaxColumns = 2000
)

var sourceKeyRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*-[0-9]+$`)

// Parse reads the whole export. It returns an error only when the file as a
// whole cannot be used; a row that cannot be used is listed under Skipped
// with the reason, and the rest are still read.
func Parse(r io.Reader) (app.ImportFile, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return app.ImportFile{}, err
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if len(bytes.TrimSpace(data)) == 0 {
		return app.ImportFile{}, domain.Invalidf("file", "The file is empty. Export the issues from Jira as CSV and send that file.")
	}

	cr := csv.NewReader(bytes.NewReader(data))
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	header, err := cr.Read()
	if err != nil {
		return app.ImportFile{}, domain.Invalidf("file", "The first row could not be read as CSV. Export the issues from Jira as CSV and send that file.")
	}
	if len(header) > MaxColumns {
		return app.ImportFile{}, domain.Invalidf("file", "The file has %d columns, and an import takes at most %d. In Jira, export fewer fields.", len(header), MaxColumns)
	}
	// Jira repeats a column once per value for fields that hold several,
	// such as links, so one name can map to many positions.
	cols := map[string][]int{}
	for i, h := range header {
		name := strings.ToLower(strings.TrimSpace(h))
		cols[name] = append(cols[name], i)
	}
	if len(cols["summary"]) == 0 {
		return app.ImportFile{}, domain.Invalidf("file", "The file has no Summary column, so the issues have no titles. In Jira, export with the Summary field included.")
	}

	var out app.ImportFile
	row := 1
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		row++
		if err != nil {
			out.TotalRows++
			out.Skipped = append(out.Skipped, app.ImportNote{Row: row, Message: "It could not be read as CSV: " + csvReason(err) + "."})
			continue
		}
		if blank(rec) {
			row-- // a blank line is not a row
			continue
		}
		out.TotalRows++
		// Refuse the whole file, not the rows past the limit: a partial
		// import that looks complete is worse than none.
		if out.TotalRows > MaxRows {
			return app.ImportFile{}, domain.Invalidf("file", "The file has more than %d rows. Nothing was imported. Split the export in Jira and import each part.", MaxRows)
		}
		if len(rec) > MaxColumns {
			out.Skipped = append(out.Skipped, app.ImportNote{Row: row, Message: fmt.Sprintf("It has %d values, and a row takes at most %d.", len(rec), MaxColumns)})
			continue
		}
		get := func(name string) string {
			for _, i := range cols[name] {
				if i < len(rec) && strings.TrimSpace(rec[i]) != "" {
					return strings.TrimSpace(rec[i])
				}
			}
			return ""
		}
		all := func(name string) []string {
			var vs []string
			for _, i := range cols[name] {
				if i < len(rec) && strings.TrimSpace(rec[i]) != "" {
					vs = append(vs, strings.TrimSpace(rec[i]))
				}
			}
			return vs
		}

		key := get("issue key")
		if key != "" && !sourceKeyRE.MatchString(key) {
			out.Skipped = append(out.Skipped, app.ImportNote{Row: row, Message: "Its issue key is not a Jira key such as ABC-123."})
			continue
		}
		key = strings.ToUpper(key)
		skip := func(format string, args ...any) {
			out.Skipped = append(out.Skipped, app.ImportNote{Row: row, SourceKey: key, Message: fmt.Sprintf(format, args...)})
		}
		if len(rec) != len(header) {
			skip("It has %d fields where the header has %d, so its columns cannot be trusted.", len(rec), len(header))
			continue
		}

		statusName := get("status")
		status, ok := statusByName[strings.ToLower(statusName)]
		if !ok {
			status, ok = statusByCategory[strings.ToLower(get("status category"))]
		}
		if !ok {
			if statusName == "" {
				skip("It has no status, so it cannot be placed in one of the five.")
			} else {
				skip("Its status, “%s”, does not match any of the five, and the file gives no status category to fall back on.", clip(statusName, 60))
			}
			continue
		}

		r := app.ImportRow{Row: row, SourceKey: key, Title: get("summary"), Description: get("description"), Status: status, Assignee: get("assignee")}
		if p := get("priority"); p != "" {
			if mapped, ok := priorityByName[strings.ToLower(p)]; ok {
				r.Priority = mapped
			} else {
				out.Warnings = append(out.Warnings, app.ImportNote{Row: row, SourceKey: key, Message: fmt.Sprintf("Its priority, “%s”, is not one Zentik has, so the priority was left unset.", clip(p, 60))})
			}
		}
		for _, k := range all("inward issue link (blocks)") {
			if sourceKeyRE.MatchString(k) {
				r.BlockedBy = append(r.BlockedBy, strings.ToUpper(k))
			}
		}
		out.Rows = append(out.Rows, r)
	}
	if out.TotalRows == 0 {
		return app.ImportFile{}, domain.Invalidf("file", "The file has a header and no rows. There is nothing to import.")
	}
	return out, nil
}

func blank(rec []string) bool {
	for _, f := range rec {
		if strings.TrimSpace(f) != "" {
			return false
		}
	}
	return true
}

func csvReason(err error) string {
	var pe *csv.ParseError
	if errors.As(err, &pe) {
		switch {
		case errors.Is(pe.Err, csv.ErrQuote), errors.Is(pe.Err, csv.ErrBareQuote):
			return "a quotation mark is not closed"
		}
	}
	return "the row is malformed"
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
