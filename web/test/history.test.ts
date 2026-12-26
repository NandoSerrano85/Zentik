import assert from "node:assert/strict";
import { test } from "node:test";

import { tell } from "../lib/history.ts";
import type { HistoryEntry, Member } from "../lib/types.ts";

const members = new Map<string, Member>([
  ["me", { id: "me", name: "Ana R.", kind: "person" }],
  ["mt", { id: "mt", name: "Marcus T.", kind: "person" }],
  ["b2", { id: "b2", name: "builder-2", kind: "agent" }],
]);
const t = { me: "me", members };
const event = (actor: string, kind: string, changes: HistoryEntry["changes"] = []): HistoryEntry => ({ type: "event", id: "e1", actor_id: actor, kind, changes, at: "2026-12-25T10:00:00Z" });

test("a change reads as a removed line and an added line", () => {
  const told = tell(event("mt", "changed", [{ field: "priority", old: "high", new: "urgent" }]), t);
  assert.equal(told.who, "Marcus T. raised the priority");
  assert.deepEqual(told.lines, [
    { kind: "del", label: "Priority", value: "High" },
    { kind: "add", label: "Priority", value: "Urgent" },
  ]);
});

test("the reader is You", () => {
  assert.equal(tell(event("me", "created"), t).who, "You wrote this issue");
  assert.equal(tell({ type: "comment", id: "c", actor_id: "me", text: "Steps one and two work.", at: "" }, t).who, "You commented");
});

test("starting an issue is one act with two lines changed", () => {
  const told = tell(event("me", "changed", [{ field: "assignee", old: null, new: "me" }, { field: "status", old: "ready", new: "in_progress" }]), t);
  assert.equal(told.who, "You started it");
  assert.deepEqual(told.lines.map((l) => `${l.kind} ${l.label}: ${l.value}`), ["del Held by: Nobody", "add Held by: Ana R.", "del Status: Ready", "add Status: In progress"]);
});

test("status moves use the team's words", () => {
  const move = (to: string) => tell(event("mt", "changed", [{ field: "status", old: "backlog", new: to }]), t).who;
  assert.equal(move("ready"), "Marcus T. marked it Ready");
  assert.equal(move("in_review"), "Marcus T. moved it to In review");
  assert.equal(move("done"), "Marcus T. marked it Done");
  assert.equal(move("backlog"), "Marcus T. moved it back to Backlog");
});

test("holders: took it, gave it, handed it back; agents are named as agents", () => {
  const hold = (old: string | null, next: string | null) => tell(event("me", "changed", [{ field: "assignee", old, new: next }]), t);
  assert.equal(hold(null, "me").who, "You took it");
  assert.equal(hold("me", "mt").who, "You gave it to Marcus T.");
  assert.equal(hold("me", null).who, "You handed it back");
  assert.equal(hold("b2", null).lines[0]!.value, "builder-2, agent");
  assert.equal(hold("gone", null).lines[0]!.value, "Someone who has left");
});

test("ticking a criterion shows only that criterion", () => {
  const before = [{ text: "Going back keeps every field", done: false }, { text: "Tests pass", done: false }];
  const after = [{ text: "Going back keeps every field", done: true }, { text: "Tests pass", done: false }];
  const told = tell(event("me", "changed", [{ field: "criteria", old: before, new: after }]), t);
  assert.equal(told.who, "You marked a criterion met");
  assert.deepEqual(told.lines.map((l) => l.value), ["Going back keeps every field, not met", "Going back keeps every field, met"]);
});

test("rewriting criteria shows what left and what arrived", () => {
  const told = tell(event("me", "changed", [{ field: "criteria", old: [{ text: "Old", done: true }, { text: "Kept", done: false }], new: [{ text: "Kept", done: false }, { text: "New", done: false }] }]), t);
  assert.equal(told.who, "You changed the acceptance criteria");
  assert.deepEqual(told.lines, [{ kind: "del", label: "Criterion", value: "Old" }, { kind: "add", label: "Criterion", value: "New" }]);
});

test("blockers and imports", () => {
  assert.deepEqual(tell(event("me", "blocker_added", [{ field: "blockers", old: null, new: "CHK-139" }]), t), { who: "You marked it blocked", lines: [{ kind: "add", label: "Blocked by", value: "CHK-139" }], text: "" });
  assert.deepEqual(tell(event("me", "blocker_removed", [{ field: "blockers", old: "CHK-139", new: null }]), t).lines, [{ kind: "del", label: "Blocked by", value: "CHK-139" }]);
  assert.equal(tell(event("me", "imported", [{ field: "imported_from", old: null, new: "OLD-7" }]), t).who, "You imported this from Jira");
});

test("several unrelated changes at once are counted, not guessed at", () => {
  const told = tell(event("mt", "changed", [{ field: "title", old: "A", new: "B" }, { field: "priority", old: null, new: "low" }, { field: "status", old: "backlog", new: "ready" }]), t);
  assert.equal(told.who, "Marcus T. made 3 changes");
  assert.equal(told.lines.length, 6);
  assert.equal(tell(event("mt", "changed", [{ field: "title", old: "A", new: "B" }, { field: "description", old: "", new: "C" }]), t).who, "Marcus T. edited the text");
});

test("a claim that ran out is told in the agent's name", () => {
  const told = tell(event("b2", "expired", [{ field: "status", old: "in_progress", new: "ready" }, { field: "holder", old: "b2", new: null }]), t);
  assert.equal(told.who, "builder-2\u2019s claim ran out");
  assert.deepEqual(told.lines.map((l) => `${l.kind} ${l.label}: ${l.value}`), ["del Status: In progress", "add Status: Ready", "del Held by: builder-2, agent", "add Held by: Nobody"]);
});

test("what GitHub reported names GitHub, and nobody in the workspace", () => {
  const from = (kind: string, login: string | undefined, changes: HistoryEntry["changes"] = []): HistoryEntry => ({ type: "event", id: "e1", actor_id: null, github_login: login, kind, changes, at: "2026-12-25T10:00:00Z" });
  const opened = tell(from("pull_request_opened", "octocat", [{ field: "pull_request", old: null, new: "acme/checkout#12" }, { field: "status", old: "in_progress", new: "in_review" }, { field: "holder", old: "b2", new: null }]), t);
  assert.equal(opened.who, "octocat, on GitHub, opened a pull request");
  assert.deepEqual(opened.lines.map((l) => `${l.kind} ${l.label}: ${l.value}`), [
    "add Pull request: acme/checkout#12",
    "del Status: In progress",
    "add Status: In review",
    "del Held by: builder-2, agent",
    "add Held by: Nobody",
  ]);
  const merged = tell(from("pull_request_merged", "octocat", [{ field: "pull_request", old: "acme/checkout#12, open", new: "acme/checkout#12, merged" }, { field: "status", old: "in_review", new: "done" }]), t);
  assert.equal(merged.who, "octocat, on GitHub, merged the pull request");
  assert.deepEqual(merged.lines.map((l) => `${l.kind} ${l.label}: ${l.value}`), ["del Pull request: acme/checkout#12, open", "add Pull request: acme/checkout#12, merged", "del Status: In review", "add Status: Done"]);
  assert.equal(tell(from("pull_request_closed", "octocat"), t).who, "octocat, on GitHub, closed the pull request without merging it");
  assert.equal(tell(from("changes_requested", "dependabot[bot]"), t).who, "dependabot[bot], on GitHub, asked for changes");
  // GitHub did not say who, or a member happens to share the login: it is still not a member.
  // Where the tracker does not know who did it, nobody is named.
  assert.equal(tell(from("pull_request_opened", undefined), t).who, "GitHub reported a pull request");
  assert.equal(tell(from("pull_request_merged", undefined), t).who, "GitHub reported the pull request merged");
  assert.equal(tell(from("pull_request_closed", undefined), t).who, "GitHub reported the pull request closed, not merged");
  assert.equal(tell(from("changes_requested", undefined), t).who, "A reviewer on GitHub asked for changes");
  assert.equal(tell(from("pull_request_merged", "me"), t).who, "me, on GitHub, merged the pull request");
});
