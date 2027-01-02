import assert from "node:assert/strict";
import { test } from "node:test";

import { claimLeft, dayPhrase, initials, parseCriteria, priorityAction, pullRequestPhrase, rowState, statusAction, suggestKey, untilPhrase, whenPhrase } from "../lib/format.ts";

test("marks: two letters for a person, letter and number for an agent", () => {
  assert.equal(initials("Ana R.", "person"), "AR");
  assert.equal(initials("Marcus T.", "person"), "MT");
  assert.equal(initials("priya", "person"), "PR");
  assert.equal(initials("  ", "person"), "");
  assert.equal(initials("builder-2", "agent"), "B2");
  assert.equal(initials("planner", "agent"), "PL");
});

test("buttons say the result", () => {
  assert.equal(priorityAction("high", "urgent"), "Raise to Urgent");
  assert.equal(priorityAction("high", "low"), "Lower to Low");
  assert.equal(priorityAction(null, "medium"), "Set to Medium");
  assert.equal(priorityAction("low", null), "Clear the priority");
  assert.equal(statusAction("ready"), "Mark it Ready");
  assert.equal(statusAction("done"), "Mark it Done");
});

test("days read as a teammate would say them", () => {
  const now = new Date(2026, 11, 25, 15, 0); // a Friday
  assert.equal(dayPhrase(new Date(2026, 11, 25, 0, 1), now), "today");
  assert.equal(dayPhrase(new Date(2026, 11, 24, 23, 59), now), "yesterday");
  assert.equal(dayPhrase(new Date(2026, 11, 21, 9, 0), now), "Monday");
  assert.equal(dayPhrase(new Date(2026, 11, 18, 9, 0), now), "18 Dec");
  assert.equal(dayPhrase(new Date(2025, 11, 18, 9, 0), now), "18 Dec 2025");
  assert.equal(whenPhrase(new Date(2026, 11, 25, 14, 59, 30), now), "just now");
  assert.equal(whenPhrase(new Date(2026, 11, 25, 9, 5), now), "today at 09:05");
  assert.equal(whenPhrase(new Date(2026, 11, 21, 16, 30), now), "Monday at 16:30");
});

test("a row's last column: blocked wins, then what the status means", () => {
  const now = new Date(2026, 11, 25, 15, 0);
  const at = new Date(2026, 11, 21, 9, 0).toISOString();
  const ana = { id: "a", name: "Ana R.", kind: "person" as const, role: "member" as const, projects: ["CHK"] };
  const base = { key: "CHK-1", assignee_id: null, blocked_by: [] as string[], status_changed_at: at };
  const ctx = { holder: undefined, hasAgents: false, now };

  assert.deepEqual(rowState({ ...base, status: "in_progress", blocked_by: ["CHK-139", "CHK-2"] }, ctx), { text: "Blocked by CHK-139 and 1 more", tone: "blocked" });
  assert.equal(rowState({ ...base, status: "done", blocked_by: ["CHK-139"] }, ctx).tone, "quiet");
  assert.equal(rowState({ ...base, status: "ready" }, ctx).text, "Open");
  assert.equal(rowState({ ...base, status: "ready" }, { ...ctx, hasAgents: true }).text, "Open to agents");
  assert.equal(rowState({ ...base, status: "ready" }, { ...ctx, holder: ana }).text, "Next for Ana");
  for (const lost of [{ role: "viewer" as const }, { projects: ["PAY"] }]) assert.equal(rowState({ ...base, status: "ready" }, { ...ctx, holder: { ...ana, ...lost } }).text, "Held by Ana, who cannot work on it");
  assert.equal(rowState({ ...base, status: "in_progress" }, ctx).text, "Started Monday");
  assert.equal(rowState({ ...base, status: "backlog" }, ctx).text, "");
  // Before the page knows the reader's clock, it shows no date at all.
  assert.equal(rowState({ ...base, status: "in_progress" }, { ...ctx, now: null }).text, "");
});

test("criteria are one per line, and keep their ticks", () => {
  const before = [{ text: "Going back keeps every field", done: true }];
  assert.deepEqual(parseCriteria("- Going back keeps every field\n\n  * The payment   tests pass \n", before), [
    { text: "Going back keeps every field", done: true },
    { text: "The payment tests pass", done: false },
  ]);
  assert.deepEqual(parseCriteria("  \n", before), []);
});

test("a project key is suggested from its name", () => {
  assert.equal(suggestKey("Checkout"), "CHE");
  assert.equal(suggestKey("Payments API"), "PA");
  assert.equal(suggestKey("9 lives"), "");
  assert.equal(suggestKey(""), "");
});

test("the claim meter: minutes left, and the share of thirty", () => {
  const now = new Date("2026-12-25T10:00:00Z");
  const at = (minutes: number) => new Date(now.getTime() + minutes * 60000).toISOString();
  assert.deepEqual(claimLeft(at(30), now), { text: "30 min left", share: 1 });
  assert.deepEqual(claimLeft(at(18), now), { text: "18 min left", share: 0.6 });
  assert.equal(claimLeft(at(17.2), now).text, "18 min left");
  assert.equal(claimLeft(at(0.2), now).text, "1 min left");
  assert.deepEqual(claimLeft(at(0), now), { text: "Out of time", share: 0 });
  assert.deepEqual(claimLeft(at(-5), now), { text: "Out of time", share: 0 });
  // A clock ahead of the server's never shows more than the whole claim.
  assert.deepEqual(claimLeft(at(45), now), { text: "30 min left", share: 1 });
  assert.deepEqual(claimLeft("not a time", now), { text: "Out of time", share: 0 });
});

test("a pull request says where it is and how it stands", () => {
  assert.equal(pullRequestPhrase({ repository: "acme/checkout", number: 12, state: "open" }), "acme/checkout#12, open");
  assert.equal(pullRequestPhrase({ repository: "acme/checkout", number: 12, state: "merged" }), "acme/checkout#12, merged");
  assert.equal(pullRequestPhrase({ repository: "acme/checkout", number: 12, state: "closed" }), "acme/checkout#12, closed without merging");
  assert.equal(pullRequestPhrase({ repository: "acme/checkout", number: 12 }), "acme/checkout#12");
});

test("when a link stops working", () => {
  const now = new Date(2027, 0, 1, 22, 30); // a Friday
  assert.equal(untilPhrase(new Date(2027, 0, 1, 23, 5), now), "today at 23:05");
  assert.equal(untilPhrase(new Date(2027, 0, 2, 0, 5), now), "tomorrow at 00:05");
  assert.equal(untilPhrase(new Date(2027, 0, 4, 9, 0), now), "Monday at 09:00");
});
