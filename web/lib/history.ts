// Turns an issue's history into the Review notation: who did what, and the
// change as a removed line and an added line.

import { PRIORITY_LABEL, STATUS_LABEL, priorityRank } from "./format.ts";
import type { Change, Criterion, HistoryEntry, Member, Priority, Status } from "./types.ts";

export interface Line {
  // "pend" is a value an agent proposed and nobody has decided on yet;
  // "note" is words attached to the line above, such as an agent's reason.
  kind: "ctx" | "del" | "add" | "pend" | "note";
  label: string;
  value: string;
}

export interface Told {
  who: string; // "You started it", "Ana R. marked it Ready"
  lines: Line[];
  text: string; // a comment's words
}

export interface Tellers {
  me: string; // the reader's member id
  members: Map<string, Member>;
}

export function nameOf(id: unknown, t: Tellers): string {
  if (typeof id !== "string" || !id) return "Nobody";
  const m = t.members.get(id);
  if (!m) return "Someone who has left";
  return m.kind === "agent" ? `${m.name}, agent` : m.name;
}

function isCriteria(v: unknown): v is Criterion[] {
  return Array.isArray(v) && v.every((c) => c && typeof c === "object" && typeof (c as Criterion).text === "string");
}

function onlyTicks(a: Criterion[], b: Criterion[]): boolean {
  return a.length === b.length && a.every((c, k) => c.text === b[k]!.text);
}

const pair = (label: string, old: string, next: string): Line[] => [
  { kind: "del", label, value: old },
  { kind: "add", label, value: next },
];

export function linesFor(c: Change, t: Tellers): Line[] {
  switch (c.field) {
    case "status":
      return pair("Status", STATUS_LABEL[c.old as Status] ?? String(c.old), STATUS_LABEL[c.new as Status] ?? String(c.new));
    case "priority":
      return pair("Priority", c.old ? PRIORITY_LABEL[c.old as Priority] ?? String(c.old) : "Not set", c.new ? PRIORITY_LABEL[c.new as Priority] ?? String(c.new) : "Not set");
    case "assignee":
    case "holder":
      return pair("Held by", nameOf(c.old, t), nameOf(c.new, t));
    case "pull_request":
      return c.old ? pair("Pull request", String(c.old), String(c.new)) : [{ kind: "add", label: "Pull request", value: String(c.new) }];
    case "question":
    case "answer":
      return []; // told as words, not as a change
    case "title":
      return pair("Title", String(c.old ?? ""), String(c.new ?? ""));
    case "description":
      return pair("Description", String(c.old ?? "") || "None", String(c.new ?? "") || "None");
    case "criteria": {
      const before = isCriteria(c.old) ? c.old : [];
      const after = isCriteria(c.new) ? c.new : [];
      if (onlyTicks(before, after)) {
        return after.flatMap((cr, k) =>
          cr.done === before[k]!.done ? [] : pair("Criterion", `${cr.text}, ${before[k]!.done ? "met" : "not met"}`, `${cr.text}, ${cr.done ? "met" : "not met"}`),
        );
      }
      const was = new Set(before.map((x) => x.text));
      const is = new Set(after.map((x) => x.text));
      return [
        ...before.filter((x) => !is.has(x.text)).map((x): Line => ({ kind: "del", label: "Criterion", value: x.text })),
        ...after.filter((x) => !was.has(x.text)).map((x): Line => ({ kind: "add", label: "Criterion", value: x.text })),
      ];
    }
    case "blockers":
      return c.new ? [{ kind: "add", label: "Blocked by", value: String(c.new) }] : [{ kind: "del", label: "Blocked by", value: String(c.old) }];
    case "imported_from":
      return [{ kind: "add", label: "Jira key", value: String(c.new) }];
  }
  return pair(c.field, String(c.old ?? ""), String(c.new ?? ""));
}

// What a set of changes amounts to, in the words a teammate would use.
function verb(changes: Change[], actor: string, t: Tellers): string {
  const by = new Map(changes.map((c) => [c.field, c]));
  const status = by.get("status");
  const who = by.get("assignee");
  if (status && changes.length <= 2 && (changes.length === 1 || who)) {
    if (status.new === "in_progress" && (!who || who.new === actor)) return "started it";
    if (changes.length === 1) {
      switch (status.new as Status) {
        case "backlog":
          return "moved it back to Backlog";
        case "ready":
          return "marked it Ready";
        case "in_progress":
          return "started it";
        case "in_review":
          return "moved it to In review";
        case "done":
          return "marked it Done";
      }
    }
  }
  if (changes.length === 1) {
    const c = changes[0]!;
    switch (c.field) {
      case "priority":
        if (!c.new) return "cleared the priority";
        if (!c.old) return "set the priority";
        return priorityRank(c.new as Priority) < priorityRank(c.old as Priority) ? "raised the priority" : "lowered the priority";
      case "assignee":
        if (!c.new) return "handed it back";
        if (c.new === actor) return "took it";
        return `gave it to ${nameOf(c.new, t)}`;
      case "title":
        return "changed the title";
      case "description":
        return c.old ? "changed the description" : "wrote the description";
      case "criteria": {
        const before = isCriteria(c.old) ? c.old : [];
        const after = isCriteria(c.new) ? c.new : [];
        if (onlyTicks(before, after)) {
          const flipped = after.filter((cr, k) => cr.done !== before[k]!.done);
          if (flipped.length === 1) return flipped[0]!.done ? "marked a criterion met" : "marked a criterion not met";
          return "updated the criteria";
        }
        return "changed the acceptance criteria";
      }
    }
  }
  const text = changes.every((c) => c.field === "title" || c.field === "description" || c.field === "criteria");
  return text ? "edited the text" : `made ${changes.length} changes`;
}

export function tell(e: HistoryEntry, t: Tellers): Told {
  const actor = e.actor_id ? t.members.get(e.actor_id) : undefined;
  const name = e.actor_id === t.me ? "You" : actor ? actor.name : "Someone who has left";
  // What GitHub reported has no member behind it. The login is GitHub's
  // name for whoever did the thing there, and nobody in this workspace.
  // The tracker keeps it only where it knows who that was. Where it does
  // not (a pull request retitled or reopened, or news it heard late) the
  // line says what GitHub reported and names nobody.
  const by = e.github_login ? `${e.github_login}, on GitHub,` : null;
  if (e.type === "comment") return { who: `${name} commented`, lines: [], text: e.text ?? "" };
  const changes = e.changes ?? [];
  const lines = changes.flatMap((c) => linesFor(c, t));
  switch (e.kind) {
    case "created":
      return { who: `${name} wrote this issue`, lines: [], text: "" };
    case "imported":
      return { who: `${name} imported this from Jira`, lines, text: "" };
    case "blocker_added":
      return { who: `${name} marked it blocked${e.approver_id ? `, approved by ${e.approver_id === t.me ? "you" : nameOf(e.approver_id, t)}` : ""}`, lines, text: "" };
    case "blocker_removed":
      return { who: `${name} removed a blocker`, lines, text: "" };
    case "claimed":
      return { who: `${name} claimed it`, lines, text: "" };
    case "released":
      return { who: `${name} let it go`, lines, text: "" };
    case "taken_back":
      return { who: `${name} took it back`, lines, text: "" };
    case "submitted":
      return { who: `${name} handed it over for review`, lines, text: "" };
    case "expired":
      return { who: `${name}\u2019s claim ran out`, lines, text: "" };
    case "pull_request_opened":
      return { who: by ? `${by} opened a pull request` : "GitHub reported a pull request", lines, text: "" };
    case "pull_request_merged":
      return { who: by ? `${by} merged the pull request` : "GitHub reported the pull request merged", lines, text: "" };
    case "pull_request_closed":
      return { who: by ? `${by} closed the pull request without merging it` : "GitHub reported the pull request closed, not merged", lines, text: "" };
    case "changes_requested":
      return { who: by ? `${by} asked for changes` : "A reviewer on GitHub asked for changes", lines, text: "" };
    case "asked":
      return { who: `${name} asked a question`, lines: [], text: String(changes[0]?.new ?? "") };
    case "answered":
      return { who: `${name} answered`, lines: [], text: String(changes[0]?.new ?? "") };
  }
  // A change an agent proposed names the person who approved it.
  const approved = e.approver_id ? `, approved by ${e.approver_id === t.me ? "you" : nameOf(e.approver_id, t)}` : "";
  return { who: `${name} ${verb(changes, e.actor_id ?? "", t)}${approved}`, lines, text: "" };
}
