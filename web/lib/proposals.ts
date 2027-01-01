// Words for what an agent proposed, built from the stored change the MCP
// server lists: who wants what, the exact lines, and what a button would
// do. Nothing here reads the agent's own description of its change; the
// reason is carried as a note and labelled as unchecked. No I/O, no React.

import { PRIORITY_LABEL, STATUS_LABEL, priorityAction } from "./format.ts";
import { type Line, type Tellers, linesFor, nameOf } from "./history.ts";
import type { Change, Inbox, IssueRow, Priority, Proposal, Status, Verdict } from "./types.ts";

// The MCP server names two fields its own way.
function asHistory(c: Change): Change {
  if (c.field === "assignee_id") return { ...c, field: "assignee" };
  if (c.field === "blocked_by") return { ...c, field: "blockers" };
  return c;
}

const only = (p: Proposal): Change | null => (p.changes.length === 1 ? p.changes[0]! : null);

function priorityVerb(c: Change): string {
  return priorityAction((c.old as Priority | null) || null, (c.new as Priority | null) || null);
}

// "planner wants to raise the priority of CHK-151".
export function proposalHead(p: Proposal, t: Tellers): string {
  const on = p.issue ?? "an issue";
  switch (p.kind) {
    case "create":
      return `${p.agent} wants to add an issue to ${inProject(p)}`;
    case "close":
      return `${p.agent} wants to mark ${on} Done`;
    case "add_blocker":
      return `${p.agent} wants to mark ${on} blocked by ${p.blocker ?? "another issue"}`;
    case "remove_blocker":
      return `${p.agent} wants ${on} to stop waiting on ${p.blocker ?? "another issue"}`;
  }
  const c = only(p);
  if (c?.field === "priority") {
    const verb = !c.new ? "clear" : !c.old ? "set" : priorityVerb(c).startsWith("Raise") ? "raise" : "lower";
    return `${p.agent} wants to ${verb} the priority of ${on}`;
  }
  if (c?.field === "assignee_id") return c.new ? `${p.agent} wants to give ${on} to ${nameOf(c.new, t)}` : `${p.agent} wants to hand ${on} back to nobody`;
  if (c?.field === "description") return `${p.agent} wants to change the description of ${on}`;
  if (c?.field === "criteria") return `${p.agent} wants to change the acceptance criteria of ${on}`;
  return `${p.agent} wants to change ${on}`;
}

// "the Backlog of CHK", from the project the proposal itself names.
function inProject(p: Proposal): string {
  return p.project ? `the Backlog of ${p.project}` : "Backlog";
}

// Why the list cannot say "nothing needs you": the inbox could not be read,
// or this site has no approval service to ask while agents work in the
// team. Agents propose through the MCP server whether or not this site can
// show it, so silence here would hide changes that wait on a person.
export const NOT_CONNECTED = "This site is not connected to the approval service, so changes that agents propose cannot be shown or decided here. Ask whoever runs Zentik to set it up.";
export function inboxFault(inbox: Pick<Inbox, "on" | "fault">, hasAgents: boolean): string {
  if (inbox.fault) return inbox.fault;
  return !inbox.on && hasAgents ? NOT_CONNECTED : "";
}

// The short head of a row in the queue: "planner wants to change CHK-151".
export function queueHead(p: Proposal): string {
  if (p.kind === "create") return `${p.agent} wants to add an issue${p.project ? ` to ${p.project}` : ""}`;
  return `${p.agent} wants to change ${p.issue ?? "an issue"}`;
}

// The primary button says the result, never a bare "Approve".
export function proposalAction(p: Proposal, t: Tellers): string {
  switch (p.kind) {
    case "create":
      return p.project ? `Create the issue in ${p.project}` : "Create the issue";
    case "close":
      return `Mark ${p.issue ?? "it"} Done`;
    case "add_blocker":
      return `Mark it blocked by ${p.blocker ?? "that issue"}`;
    case "remove_blocker":
      return `Stop waiting on ${p.blocker ?? "that issue"}`;
  }
  const c = only(p);
  if (c?.field === "priority") return priorityVerb(c);
  if (c?.field === "assignee_id") return c.new ? `Give to ${nameOf(c.new, t)}` : "Hand back to nobody";
  if (c?.field === "description") return "Change the description";
  if (c?.field === "criteria") return "Change the acceptance criteria";
  return p.changes.length === 1 ? "Make this change" : `Make these ${p.changes.length} changes`;
}

// The change as lines: old value removed, new value proposed, and the
// agent's reason beneath, marked as its own words.
export function proposalLines(p: Proposal, t: Tellers): Line[] {
  const lines = p.changes.flatMap((c) => {
    const told = linesFor(asHistory(c), t).map((l): Line => (l.kind === "add" ? { ...l, kind: "pend" } : l));
    // A new issue has no old values to strike out.
    return p.kind === "create" ? told.filter((l) => l.kind !== "del") : told;
  });
  // Where a new issue would go is part of the change: it may not be the
  // project this screen is showing.
  if (p.kind === "create" && p.project) lines.unshift({ kind: "pend", label: "Project", value: p.project });
  if (p.reason.trim()) lines.push({ kind: "note", label: `${p.agent}\u2019s reason, not checked`, value: `\u201c${p.reason.trim()}\u201d` });
  return lines;
}

// One line for the queue: the field, what it reads now and what it would read.
export function quickLine(p: Proposal, t: Tellers): { field: string; old: string; next: string } {
  // The row's head already names the project of a new issue.
  const lines = proposalLines(p, t).filter((l) => !(p.kind === "create" && l.label === "Project"));
  const next = lines.find((l) => l.kind === "pend");
  const old = lines.find((l) => l.kind === "del" && l.label === next?.label) ?? (next ? undefined : lines.find((l) => l.kind === "del"));
  const more = p.changes.length - 1;
  const cut = (s: string) => (s.length > 80 ? `${s.slice(0, 79)}\u2026` : s);
  return { field: (next ?? old)?.label ?? "", old: cut(old?.value ?? ""), next: cut(next?.value ?? "") + (more > 0 && p.kind !== "create" ? `, and ${more} more` : "") };
}

// "2 days left", "5 hours left", "under an hour left".
export function timeLeft(expiresAt: number, now: Date): string {
  const hours = (expiresAt * 1000 - now.getTime()) / 3_600_000;
  if (hours < 1) return "under an hour left";
  if (hours < 24) return `${Math.floor(hours)} ${Math.floor(hours) === 1 ? "hour" : "hours"} left`;
  const days = Math.floor(hours / 24);
  return `${days} ${days === 1 ? "day" : "days"} left`;
}

export function expiryPhrase(expiresAt: number, now: Date): string {
  const left = timeLeft(expiresAt, now);
  return left.startsWith("under") ? "Expires within the hour if nobody decides." : `Expires in ${left.replace(" left", "")} if nobody decides.`;
}

// What happened, in the reader's words, once the server has answered.
export function verdictWords(p: Proposal, v: Verdict, t: Tellers): { result: string; told: string } {
  const on = p.issue ?? "the issue";
  if (v.status === "rejected") {
    return { result: "Rejected.", told: `${p.kind === "create" ? "Nothing was created" : `${on} stays as it was`}, and ${p.agent} has your note.` };
  }
  if (v.status === "void") {
    return { result: "Not applied.", told: `${v.note || "The issue changed after this was proposed."} ${p.agent} must propose again.` };
  }
  if (v.status === "failed") {
    return { result: "Not applied.", told: v.note || "The tracker refused the change. Nothing was written." };
  }
  const c = only(p);
  let now = `${on} was changed`;
  if (p.kind === "create") now = `${v.issue ?? "The new issue"} is in ${inProject(p)}`;
  else if (p.kind === "close") now = `${on} is now Done`;
  else if (p.kind === "add_blocker") now = `${on} now waits on ${p.blocker}`;
  else if (p.kind === "remove_blocker") now = `${on} no longer waits on ${p.blocker}`;
  else if (c?.field === "priority") now = c.new ? `${on} is now ${PRIORITY_LABEL[c.new as Priority] ?? c.new}` : `${on} has no priority now`;
  else if (c?.field === "assignee_id") now = c.new ? `${nameOf(c.new, t)} now holds ${on}` : `Nobody holds ${on} now`;
  else if (c?.field === "status") now = `${on} is now ${STATUS_LABEL[c.new as Status] ?? c.new}`;
  return { result: "Applied.", told: `${now}, and ${p.agent} will see that when it next checks.` };
}

// Everything that waits on a person, in the order it is offered: proposals
// first (they expire), soonest to expire first, then questions.
export type Waiting = { kind: "change"; id: string; proposal: Proposal } | { kind: "question"; id: string; row: IssueRow };

// asked is what the tracker says waits on an answer, whatever page each
// issue is on. A row the list has loaded is newer than its copy in asked,
// so the loaded one decides whether that issue still waits.
export function waitingItems(proposals: Proposal[], rows: IssueRow[], asked: IssueRow[] = []): Waiting[] {
  const changes = [...proposals].sort((a, b) => a.expires_at - b.expires_at || a.id.localeCompare(b.id)).map((p): Waiting => ({ kind: "change", id: p.id, proposal: p }));
  const seen = new Set<string>();
  const loaded = new Set(rows.map((r) => r.key));
  const questions = [...rows, ...asked.filter((r) => !loaded.has(r.key))]
    .filter((r) => r.waiting && !seen.has(r.key) && seen.add(r.key))
    .map((r): Waiting => ({ kind: "question", id: r.key, row: r }));
  return [...changes, ...questions];
}

// "Needs you" holds only what this person can act on. Anyone who may edit
// can answer a question; only an approver decides a change, so for anybody
// else the changes are listed apart, as waiting for one. A viewer can do
// neither: a question shows on its own row, and is not said to need them.
export function splitWaiting(items: Waiting[], mayDecide: boolean, mayEdit = true): { mine: Waiting[]; approvers: Waiting[] } {
  if (mayDecide) return { mine: items, approvers: [] };
  return { mine: mayEdit ? items.filter((w) => w.kind === "question") : [], approvers: items.filter((w) => w.kind === "change") };
}

// Whose it is and what it is, for a button that opens it.
function waitingName(w: Waiting, agents: (id: string) => string): string {
  if (w.kind === "question") return `${agents(w.row.claimed_by ?? "")}\u2019s question`;
  return `${w.proposal.agent}\u2019s ${w.proposal.kind === "create" ? "new issue" : "change"}`;
}

export function nextLabel(w: Waiting, agents: (id: string) => string): string {
  return `Next: ${waitingName(w, agents)}`;
}

// The project a waiting item is about: the one in its issue's key, or for a
// new issue the one it would be added to.
function projectOf(w: Waiting): string {
  const key = w.kind === "question" ? w.row.key : (w.proposal.issue ?? "");
  return key ? key.slice(0, key.lastIndexOf("-")) : ((w.kind === "change" && w.proposal.project) || "");
}

export interface WaitingPrompt {
  head: string;
  say: string;
  open: string;
}

// What the open pane says when nothing is open and something waits: how
// much, what becomes of it, and a button to the first of it, in the order of
// the list. It is given only what this person can act on. A change does not
// wait for ever; a question does. When the changes could not be
// read, the number is not the whole, and it says so. Changes are those of the
// whole workspace, so it says which of them this project is not about.
export function waitingPrompt(items: Waiting[], agents: (id: string) => string, { project, unread }: { project: string; unread: boolean }): WaitingPrompt | null {
  if (items.length === 0) return null;
  const say = [];
  const away = items.filter((w) => projectOf(w) !== project).length;
  if (away === items.length) say.push(away === 1 ? "It is about another project in this workspace." : "They are about other projects in this workspace.");
  else if (away > 0) say.push(`${away.toLocaleString("en-GB")} of them ${away === 1 ? "is about another project" : "are about other projects"} in this workspace.`);
  if (unread) say.push("Changes that agents proposed could not be checked, so more may be waiting.");
  if (items.some((w) => w.kind === "change")) say.push("A change expires after 72 hours if nobody decides.");
  if (items.some((w) => w.kind === "question")) say.push("A question waits until someone on the team answers it.");
  return {
    head: items.length === 1 ? "1 item needs you" : `${items.length.toLocaleString("en-GB")} items need you`,
    say: say.join(" "),
    open: `Open ${waitingName(items[0]!, agents)}`,
  };
}

// The proposals that would change one issue, for its row and its own page.
export function proposalsOn(proposals: Proposal[], key: string): Proposal[] {
  return proposals.filter((p) => p.issue === key);
}

// What to say about a decision that was taken and never settled. The server
// refuses the other decision, so the screen does not offer it.
export function unfinishedHint(p: Proposal): string {
  if (p.unfinished === "approval") return "This was approved, and the write did not finish. Approve it again to finish it. It cannot be rejected now, because it may have been written.";
  if (p.unfinished === "rejection") return "A rejection of this did not finish, so nothing changed. Reject it again with a note.";
  return "";
}
