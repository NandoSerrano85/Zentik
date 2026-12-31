// Keeps the list in step with a change the moment it is made, before the
// server has answered. No I/O, no React.

import { priorityRank } from "./format.ts";
import type { IssueRow, Section } from "./types.ts";

function before(a: IssueRow, b: IssueRow): boolean {
  if (a.status === "done") return a.status_changed_at > b.status_changed_at || (a.status_changed_at === b.status_changed_at && a.number > b.number);
  return priorityRank(a.priority) < priorityRank(b.priority) || (priorityRank(a.priority) === priorityRank(b.priority) && a.number < b.number);
}

// placeRow moves a changed issue to where it now belongs: out of the section
// it was in, into the one for its status, in that section's order. Counts
// follow. A row the list was not showing (filtered out by a search, or past
// the end of a long section) is only counted, not shown.
export function placeRow(sections: Section[], row: IssueRow, opts: { showNew: boolean }): Section[] {
  let wasShown = false;
  const without = sections.map((s) => {
    const k = s.issues.findIndex((i) => i.key === row.key);
    if (k < 0) return s;
    wasShown = true;
    return { ...s, total: s.total - 1, issues: s.issues.filter((i) => i.key !== row.key) };
  });
  if (!wasShown && !opts.showNew) return sections;
  return without.map((s) => {
    if (s.status !== row.status) return s;
    const at = s.issues.findIndex((i) => before(row, i));
    const issues = at < 0 ? [...s.issues, row] : [...s.issues.slice(0, at), row, ...s.issues.slice(at)];
    return { ...s, total: s.total + 1, issues };
  });
}

export function rowOf(issue: IssueRow): IssueRow {
  const { key, number, title, status, priority, assignee_id, blocked_by, hidden_blockers, claimed_by, waiting, version, created_at, updated_at, status_changed_at } = issue;
  return { key, number, title, status, priority, assignee_id, blocked_by, hidden_blockers, claimed_by, waiting, version, created_at, updated_at, status_changed_at };
}
