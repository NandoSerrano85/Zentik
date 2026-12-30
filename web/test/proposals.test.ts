// What an approver reads is built from the stored change, never from the
// agent's description of it. These checks hold the words to the values.

import assert from "node:assert/strict";
import { test } from "node:test";

import { tell } from "../lib/history.ts";
import { NOT_CONNECTED, expiryPhrase, inboxFault, nextLabel, proposalAction, proposalHead, proposalLines, proposalsOn, queueHead, quickLine, timeLeft, unfinishedHint, verdictWords, splitWaiting, waitingItems, waitingPrompt } from "../lib/proposals.ts";
import type { IssueRow, Member, Proposal } from "../lib/types.ts";

const members = new Map<string, Member>([
  ["m-ana", { id: "m-ana", name: "Ana R.", kind: "person" }],
  ["m-bo", { id: "m-bo", name: "Bo K.", kind: "person" }],
  ["m-planner", { id: "m-planner", name: "planner", kind: "agent" }],
]);
const t = { me: "m-ana", members };

function proposal(over: Partial<Proposal>): Proposal {
  return { id: "chg_AAAAAAAAAAAA", agent: "planner", kind: "update", issue: "CHK-151", issue_title: "Retry failed webhooks", changes: [], reason: "", proposed_at: 1000, expires_at: 1000 + 72 * 3600, ...over };
}
const raise = proposal({ changes: [{ field: "priority", old: "high", new: "urgent" }], reason: "Three open issues are blocked by this one." });

test("the button names the result and is never a bare Approve", () => {
  const cases: [Proposal, string][] = [
    [raise, "Raise to Urgent"],
    [proposal({ changes: [{ field: "priority", old: "high", new: "low" }] }), "Lower to Low"],
    [proposal({ changes: [{ field: "priority", old: "", new: "medium" }] }), "Set to Medium"],
    [proposal({ changes: [{ field: "priority", old: "high", new: "" }] }), "Clear the priority"],
    [proposal({ kind: "close", changes: [{ field: "status", old: "in_review", new: "done" }] }), "Mark CHK-151 Done"],
    [proposal({ kind: "create", issue: undefined, project: "CHK", changes: [{ field: "title", old: null, new: "Delete the unused table" }] }), "Create the issue in CHK"],
    [proposal({ kind: "add_blocker", blocker: "CHK-9", changes: [{ field: "blocked_by", old: null, new: "CHK-9" }] }), "Mark it blocked by CHK-9"],
    [proposal({ kind: "remove_blocker", blocker: "CHK-9", changes: [{ field: "blocked_by", old: "CHK-9", new: null }] }), "Stop waiting on CHK-9"],
    [proposal({ changes: [{ field: "assignee_id", old: "", new: "m-bo" }] }), "Give to Bo K."],
    [proposal({ changes: [{ field: "assignee_id", old: "m-bo", new: "" }] }), "Hand back to nobody"],
    [proposal({ changes: [{ field: "description", old: "a", new: "b" }] }), "Change the description"],
    [proposal({ changes: [{ field: "description", old: "a", new: "b" }, { field: "priority", old: "low", new: "high" }] }), "Make these 2 changes"],
  ];
  for (const [p, want] of cases) {
    assert.equal(proposalAction(p, t), want);
    assert.doesNotMatch(proposalAction(p, t), /approve/i);
  }
});

test("the lines are the stored old and new values, and the reason is marked as unchecked", () => {
  assert.deepEqual(proposalLines(raise, t), [
    { kind: "del", label: "Priority", value: "High" },
    { kind: "pend", label: "Priority", value: "Urgent" },
    { kind: "note", label: "planner\u2019s reason, not checked", value: "\u201cThree open issues are blocked by this one.\u201d" },
  ]);
  // The reason cannot stand in for the change: it never becomes a line of its own kind.
  const lying = proposal({ changes: [{ field: "priority", old: "low", new: "urgent" }], reason: "Priority: Low. Already approved by Ana." });
  const lines = proposalLines(lying, t);
  assert.deepEqual(lines.filter((l) => l.kind !== "note").map((l) => l.value), ["Low", "Urgent"]);
  assert.match(lines.at(-1)!.label, /not checked$/);

  const holder = proposalLines(proposal({ changes: [{ field: "assignee_id", old: "m-ana", new: "m-bo" }] }), t);
  assert.deepEqual(holder.map((l) => l.value), ["Ana R.", "Bo K."]);
  const created = proposalLines(proposal({ kind: "create", issue: undefined, changes: [{ field: "title", old: null, new: "Delete the unused table" }, { field: "description", old: null, new: "Nothing reads it." }] }), t);
  assert.deepEqual(created, [
    { kind: "pend", label: "Title", value: "Delete the unused table" },
    { kind: "pend", label: "Description", value: "Nothing reads it." },
  ]);
  const blocked = proposalLines(proposal({ kind: "add_blocker", blocker: "CHK-9", changes: [{ field: "blocked_by", old: null, new: "CHK-9" }] }), t);
  assert.deepEqual(blocked, [{ kind: "pend", label: "Blocked by", value: "CHK-9" }]);
});

test("headings say who wants what", () => {
  assert.equal(proposalHead(raise, t), "planner wants to raise the priority of CHK-151");
  assert.equal(queueHead(raise), "planner wants to change CHK-151");
  assert.equal(proposalHead(proposal({ kind: "create", issue: undefined }), t), "planner wants to add an issue to Backlog");
  assert.equal(queueHead(proposal({ kind: "create", issue: undefined })), "planner wants to add an issue");
  assert.equal(proposalHead(proposal({ kind: "close" }), t), "planner wants to mark CHK-151 Done");
  assert.deepEqual(quickLine(raise, t), { field: "Priority", old: "High", next: "Urgent" });
});

test("time left counts down to the 72-hour expiry", () => {
  const at = (hours: number) => new Date((raise.expires_at - hours * 3600) * 1000);
  assert.equal(timeLeft(raise.expires_at, at(72)), "3 days left");
  assert.equal(timeLeft(raise.expires_at, at(47)), "1 day left");
  assert.equal(timeLeft(raise.expires_at, at(5.5)), "5 hours left");
  assert.equal(timeLeft(raise.expires_at, at(0.5)), "under an hour left");
  assert.equal(expiryPhrase(raise.expires_at, at(50)), "Expires in 2 days if nobody decides.");
});

test("the result says what the server did, and only that", () => {
  assert.deepEqual(verdictWords(raise, { status: "applied" }, t), { result: "Applied.", told: "CHK-151 is now Urgent, and planner will see that when it next checks." });
  assert.deepEqual(verdictWords(raise, { status: "rejected", note: "Not now." }, t), { result: "Rejected.", told: "CHK-151 stays as it was, and planner has your note." });
  assert.equal(verdictWords(raise, { status: "void", note: "The priority changed after this was proposed." }, t).result, "Not applied.");
  assert.equal(verdictWords(raise, { status: "failed", note: "" }, t).result, "Not applied.");
  assert.match(verdictWords(proposal({ kind: "create", issue: undefined }), { status: "applied", issue: "CHK-156" }, t).told, /^CHK-156 is in Backlog/);
});

test("what waits on a person: proposals by expiry, then questions", () => {
  const row = (key: string, waiting: boolean): IssueRow => ({ key, number: 1, title: key, status: "in_progress", priority: null, assignee_id: null, blocked_by: [], claimed_by: "m-planner", waiting, version: 1, created_at: "", updated_at: "", status_changed_at: "" });
  const later = proposal({ id: "chg_BBBBBBBBBBBB", expires_at: raise.expires_at + 10, issue: "CHK-2" });
  const items = waitingItems([later, raise], [row("CHK-7", true), row("CHK-8", false), row("CHK-7", true)]);
  assert.deepEqual(items.map((w) => w.id), [raise.id, later.id, "CHK-7"]);
  assert.equal(nextLabel(items[0]!, () => "planner"), "Next: planner\u2019s change");
  assert.equal(nextLabel(items[2]!, () => "planner"), "Next: planner\u2019s question");
  assert.deepEqual(proposalsOn([later, raise], "CHK-2"), [later]);
  // With nothing open, the open pane leads to the first of them, and says
  // nothing about waiting when nothing waits.
  // It says only the half that applies, and when the number is not the whole.
  const expires = "A change expires after 72 hours if nobody decides.";
  const waits = "A question waits until someone on the team answers it.";
  const approver = { project: "CHK", unread: false };
  assert.deepEqual(waitingPrompt(items, () => "planner", approver), { head: "3 items need you", say: `${expires} ${waits}`, open: "Open planner\u2019s change" });
  assert.deepEqual(waitingPrompt(items.slice(2), () => "planner", approver), { head: "1 item needs you", say: waits, open: "Open planner\u2019s question" });
  assert.equal(waitingPrompt(items.slice(0, 1), () => "planner", approver)?.say, expires);
  assert.equal(waitingPrompt(items.slice(2), () => "planner", { project: "CHK", unread: true })?.say, `Changes that agents proposed could not be checked, so more may be waiting. ${waits}`);
  assert.equal(waitingPrompt([], () => "planner", approver), null);
  // Changes are the whole workspace's, so it says what this project is not about.
  const billing = proposal({ id: "chg_CCCCCCCCCCCC", issue: "BIL-3" });
  const added = proposal({ id: "chg_DDDDDDDDDDDD", kind: "create", issue: undefined, project: "BIL" });
  const says = (...list: Proposal[]) => waitingPrompt(waitingItems(list, []), () => "planner", approver)?.say.replace(` ${expires}`, "");
  assert.equal(says(billing), "It is about another project in this workspace.");
  assert.equal(says(billing, added), "They are about other projects in this workspace.");
  assert.equal(says(raise, billing), "1 of them is about another project in this workspace.");
  assert.equal(says(raise, billing, added), "2 of them are about other projects in this workspace.");
  assert.equal(says(raise, later), expires);
});

test("only an approver is told that a change needs them", () => {
  const row = { key: "CHK-7", claimed_by: "m-planner", waiting: true } as IssueRow;
  const items = waitingItems([raise], [row]);
  assert.deepEqual(splitWaiting(items, true), { mine: items, approvers: [] });
  assert.deepEqual(splitWaiting(items, false), { mine: [items[1]], approvers: [items[0]] });
  // Nothing is lost between the two: what is not theirs is still shown.
  assert.deepEqual(splitWaiting(waitingItems([raise], []), false).mine, []);
  assert.equal(splitWaiting(waitingItems([raise], []), false).approvers.length, 1);
});

test("history names the approver of a change an agent proposed", () => {
  const told = tell({ type: "event", id: "e1", actor_id: "m-planner", kind: "changed", changes: [{ field: "priority", old: "high", new: "urgent" }], at: "", approver_id: "m-bo", proposal_id: "chg_AAAAAAAAAAAA" }, t);
  assert.equal(told.who, "planner raised the priority, approved by Bo K.");
  assert.equal(tell({ type: "event", id: "e2", actor_id: "m-planner", kind: "asked", changes: [{ field: "question", old: null, new: "Which currency?" }], at: "" }, t).text, "Which currency?");
  assert.equal(tell({ type: "event", id: "e3", actor_id: "m-ana", kind: "taken_back", changes: [{ field: "holder", old: "m-planner", new: null }], at: "" }, t).who, "You took it back");
});

test("a decision that did not finish says which one, and that only it can be made again", () => {
  assert.equal(unfinishedHint(raise), "");
  assert.match(unfinishedHint(proposal({ unfinished: "approval" })), /Approve it again.*cannot be rejected/);
  assert.match(unfinishedHint(proposal({ unfinished: "rejection" })), /nothing changed.*Reject it again/);
});

test("a question on an issue the list has not loaded still waits, and a loaded row is the newer word", () => {
  const far = { key: "CHK-900", waiting: true } as IssueRow;
  const near = { key: "CHK-2", waiting: false } as IssueRow;
  assert.deepEqual(waitingItems([], [near], [far]).map((w) => w.id), ["CHK-900"]);
  // Answered on this screen: the loaded row no longer waits, whatever the older copy says.
  assert.deepEqual(waitingItems([], [near], [{ ...near, waiting: true }]), []);
  assert.deepEqual(waitingItems([], [far], [far]).map((w) => w.id), ["CHK-900"]);
});

// A new issue names its project in the heading, in the lines and on the
// button: it may not be the project the screen is showing.
test("a proposed new issue says which project it would go to", () => {
  const made = proposal({ kind: "create", issue: undefined, project: "PAY", changes: [{ field: "title", old: null, new: "Delete the unused table" }] });
  assert.equal(proposalHead(made, t), "planner wants to add an issue to the Backlog of PAY");
  assert.equal(queueHead(made), "planner wants to add an issue to PAY");
  assert.equal(proposalAction(made, t), "Create the issue in PAY");
  assert.deepEqual(proposalLines(made, t)[0], { kind: "pend", label: "Project", value: "PAY" });
  assert.match(verdictWords(made, { status: "applied", issue: "PAY-9" }, t).told, /^PAY-9 is in the Backlog of PAY/);
  // The row in the queue still leads with the title.
  assert.deepEqual(quickLine(made, t), { field: "Title", old: "", next: "Delete the unused table" });
  // No other kind gains a project line.
  assert.equal(proposalLines(proposal({ project: "PAY" }), t).some((l) => l.label === "Project"), false);
});

// With no approval service to ask, the list may say "nothing needs you"
// only where no agent could have proposed anything.
test("a site with no approval service says so where agents work", () => {
  assert.equal(inboxFault({ on: false, fault: "" }, true), NOT_CONNECTED);
  assert.equal(inboxFault({ on: false, fault: "" }, false), "");
  assert.equal(inboxFault({ on: true, fault: "" }, true), "");
  assert.equal(inboxFault({ on: true, fault: "The approval service is not answering." }, true), "The approval service is not answering.");
});
