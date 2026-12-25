import assert from "node:assert/strict";
import { test } from "node:test";

import { placeRow } from "../lib/list.ts";
import type { IssueRow, Section, Status } from "../lib/types.ts";

const row = (n: number, status: Status, priority: IssueRow["priority"] = null, at = "2026-12-25T10:00:00Z"): IssueRow => ({
  key: `CHK-${n}`, number: n, title: `Issue ${n}`, status, priority, assignee_id: null, blocked_by: [], version: 1, created_at: at, updated_at: at, status_changed_at: at,
});
const sections = (): Section[] => [
  { status: "backlog", total: 2, issues: [row(1, "backlog", "high"), row(2, "backlog", "low")] },
  { status: "ready", total: 2, issues: [row(3, "ready", "urgent"), row(4, "ready", "low")] },
  { status: "in_progress", total: 0, issues: [] },
  { status: "in_review", total: 0, issues: [] },
  { status: "done", total: 9, issues: [row(5, "done", null, "2026-12-24T10:00:00Z")] },
];
const keys = (s: Section[], status: Status) => s.find((x) => x.status === status)!.issues.map((i) => i.key).join(" ");
const total = (s: Section[], status: Status) => s.find((x) => x.status === status)!.total;

test("a moved issue leaves one section and joins another, in priority order", () => {
  const next = placeRow(sections(), row(2, "ready", "medium"), { showNew: false });
  assert.equal(keys(next, "backlog"), "CHK-1");
  assert.equal(total(next, "backlog"), 1);
  assert.equal(keys(next, "ready"), "CHK-3 CHK-2 CHK-4");
  assert.equal(total(next, "ready"), 3);
});

test("a finished issue goes to the top of Done", () => {
  const next = placeRow(sections(), row(3, "done", "urgent", "2026-12-25T12:00:00Z"), { showNew: false });
  assert.equal(keys(next, "done"), "CHK-3 CHK-5");
  assert.equal(total(next, "done"), 10);
  assert.equal(total(next, "ready"), 1);
});

test("a change of priority re-sorts within the section", () => {
  const next = placeRow(sections(), row(4, "ready", "urgent"), { showNew: false });
  assert.equal(keys(next, "ready"), "CHK-3 CHK-4");
  assert.equal(total(next, "ready"), 2);
});

test("a new issue is added; an issue the list was not showing is left alone", () => {
  assert.equal(keys(placeRow(sections(), row(9, "backlog", "medium"), { showNew: true }), "backlog"), "CHK-1 CHK-9 CHK-2");
  const untouched = sections();
  assert.equal(placeRow(untouched, row(9, "backlog"), { showNew: false }), untouched);
});

test("the input is not changed in place", () => {
  const start = sections();
  placeRow(start, row(2, "ready"), { showNew: false });
  assert.equal(keys(start, "backlog"), "CHK-1 CHK-2");
});
