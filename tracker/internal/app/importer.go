package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
	"github.com/NandoSerrano85/Zentik/tracker/internal/ports"
)

// ImportRow is one issue read from another tracker's export, already mapped
// onto the five statuses and four priorities by the adapter that read it.
type ImportRow struct {
	Row         int    // row in the file, counting the header as row 1
	SourceKey   string // the issue's key where it came from; may be empty
	Title       string
	Description string
	Status      domain.Status
	Priority    domain.Priority
	Assignee    string   // a display name, matched to a member by name
	BlockedBy   []string // source keys of issues this one waits on
}

// ImportNote says something about one row: why it was skipped, or what was
// left out of it.
type ImportNote struct {
	Row       int    `json:"row"`
	SourceKey string `json:"source_key"`
	Message   string `json:"message"`
}

// ImportFile is a parsed export: the rows that can be imported, and the rows
// the adapter already had to give up on.
type ImportFile struct {
	TotalRows int
	Rows      []ImportRow
	Skipped   []ImportNote
	Warnings  []ImportNote
}

type ImportResult struct {
	TotalRows int          `json:"total_rows"`
	Imported  int          `json:"imported"`
	FirstKey  string       `json:"first_key,omitempty"`
	LastKey   string       `json:"last_key,omitempty"`
	Skipped   []ImportNote `json:"skipped"`
	Warnings  []ImportNote `json:"warnings"`
}

// Import stores every row it can and reports every row it could not, with
// the reason. It is one transaction: either the whole file's good rows are
// stored, or none are.
func (s *Service) Import(ctx context.Context, a Actor, projectKey string, f ImportFile) (ImportResult, error) {
	res := ImportResult{TotalRows: f.TotalRows, Skipped: append([]ImportNote{}, f.Skipped...), Warnings: append([]ImportNote{}, f.Warnings...)}
	err := s.write(ctx, a, func(tx ports.Tx) error {
		p, err := tx.ProjectByKey(strings.ToUpper(projectKey))
		if err != nil {
			return err
		}
		members, err := tx.Members()
		if err != nil {
			return err
		}
		people := map[string]string{}
		for _, m := range members {
			if m.MayHold(p.Key) {
				people[strings.ToLower(m.Name)] = m.ID
			}
		}
		before, err := tx.ImportedIssues(p.ID)
		if err != nil {
			return err
		}

		type accepted struct {
			row   ImportRow
			issue domain.Issue
		}
		var keep []accepted
		seen := map[string]int{}
		for _, r := range f.Rows {
			skip := func(format string, args ...any) {
				res.Skipped = append(res.Skipped, ImportNote{Row: r.Row, SourceKey: r.SourceKey, Message: fmt.Sprintf(format, args...)})
			}
			warn := func(format string, args ...any) {
				res.Warnings = append(res.Warnings, ImportNote{Row: r.Row, SourceKey: r.SourceKey, Message: fmt.Sprintf(format, args...)})
			}
			title, err := domain.CleanTitle(r.Title)
			if err != nil {
				skip("%s", rowReason(err, "It has no summary, and an issue needs a title."))
				continue
			}
			desc, err := domain.CleanDescription(stripControl(r.Description))
			if err != nil {
				skip("%s", rowReason(err, ""))
				continue
			}
			if r.SourceKey != "" {
				if first, dup := seen[r.SourceKey]; dup {
					skip("Its key, %s, is also on row %d. Only that row was imported.", r.SourceKey, first)
					continue
				}
				if n, dup := before[r.SourceKey]; dup {
					skip("It was imported before, as %s.", domain.IssueKey(p.Key, n))
					continue
				}
				seen[r.SourceKey] = r.Row
			}
			issue := domain.Issue{
				WorkspaceID: a.Workspace.ID, ProjectID: p.ID, ProjectKey: p.Key,
				Title: title, Description: desc, Criteria: []domain.Criterion{},
				Status: r.Status, Priority: r.Priority, Version: 1, ImportedFrom: r.SourceKey,
			}
			if name := strings.TrimSpace(r.Assignee); name != "" {
				if id, ok := people[strings.ToLower(name)]; ok {
					issue.AssigneeID = id
				} else {
					warn("%s is not someone here who can work on issues in this project, so the issue was left with nobody.", name)
				}
			}
			keep = append(keep, accepted{row: r, issue: issue})
		}

		if len(keep) > 0 {
			first, err := tx.AllocateNumbers(p.ID, len(keep))
			if err != nil {
				return err
			}
			now := s.now()
			ids := map[string]string{} // source key to the new issue's id
			for k := range keep {
				it := &keep[k].issue
				it.Number = first + k
				it.CreatedAt, it.UpdatedAt, it.StatusChangedAt = now, now, now
				stored, err := tx.InsertIssue(*it)
				if err != nil {
					return err
				}
				*it = stored
				ev := domain.Event{IssueID: stored.ID, ActorID: a.Member.ID, Kind: domain.EventImported, At: now}
				if stored.ImportedFrom != "" {
					ev.Changes = []domain.Change{{Field: "imported_from", Old: nil, New: stored.ImportedFrom}}
					ids[stored.ImportedFrom] = stored.ID
				}
				if err := tx.InsertEvent(ev); err != nil {
					return err
				}
			}
			if err := tx.LockBlockers(); err != nil {
				return err
			}
			for _, k := range keep {
				for _, src := range k.row.BlockedBy {
					note := func(format string, args ...any) {
						res.Warnings = append(res.Warnings, ImportNote{Row: k.row.Row, SourceKey: k.row.SourceKey, Message: fmt.Sprintf(format, args...)})
					}
					blockerID, ok := ids[src]
					if !ok {
						note("It is blocked by %s, which was not imported from this file, so that link was left out.", src)
						continue
					}
					if blockerID == k.issue.ID {
						continue
					}
					loop, err := tx.WaitsOn(blockerID, k.issue.ID)
					if err != nil {
						return err
					}
					if loop {
						note("It is blocked by %s, which also waits on it, so that link was left out.", src)
						continue
					}
					if _, err := tx.AddBlocker(k.issue.ID, blockerID); err != nil {
						return err
					}
				}
			}
			res.Imported = len(keep)
			res.FirstKey = keep[0].issue.Key()
			res.LastKey = keep[len(keep)-1].issue.Key()
		}
		return nil
	})
	if err != nil {
		return ImportResult{}, err
	}
	return res, nil
}

func rowReason(err error, emptyTitle string) string {
	de, ok := err.(*domain.Error)
	if !ok {
		return err.Error()
	}
	if de.Field == "title" && emptyTitle != "" && strings.HasPrefix(de.Message, "Give the issue") {
		return emptyTitle
	}
	if strings.HasPrefix(de.Message, "Shorten") {
		switch de.Field {
		case "title":
			return "Its summary is too long. " + de.Message
		case "description":
			return "Its description is too long. " + de.Message
		}
	}
	if de.Field == "description" {
		return "Its description could not be read as text."
	}
	return de.Message
}

// stripControl removes characters that cannot be seen from imported text,
// keeping line breaks and tabs. Exports from older trackers often carry them.
func stripControl(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
			return -1
		}
		return r
	}, strings.ReplaceAll(s, "\r\n", "\n"))
}
