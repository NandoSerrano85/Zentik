// Words and dates, as the Review design writes them. No I/O, no React.

import { mayHold, projectOf } from "./access.ts";
import type { IssueRow, Member, Priority, Status } from "./types.ts";

export const STATUSES: Status[] = ["backlog", "ready", "in_progress", "in_review", "done"];

// The list reads top to bottom: what is closest to finished comes first.
export const LIST_ORDER: Status[] = ["in_review", "in_progress", "ready", "backlog", "done"];

export const STATUS_LABEL: Record<Status, string> = {
  backlog: "Backlog",
  ready: "Ready",
  in_progress: "In progress",
  in_review: "In review",
  done: "Done",
};

export const PRIORITIES: Priority[] = ["urgent", "high", "medium", "low"];

export const PRIORITY_LABEL: Record<Priority, string> = {
  urgent: "Urgent",
  high: "High",
  medium: "Medium",
  low: "Low",
};

const PRIORITY_RANK: Record<Priority, number> = { urgent: 0, high: 1, medium: 2, low: 3 };

export function priorityRank(p: Priority | null): number {
  return p ? PRIORITY_RANK[p] : 4;
}

export function priorityLabel(p: Priority | null): string {
  return p ? PRIORITY_LABEL[p] : "Not set";
}

// The button that changes a priority says the result: "Raise to Urgent".
export function priorityAction(from: Priority | null, to: Priority | null): string {
  if (!to) return "Clear the priority";
  if (!from) return `Set to ${PRIORITY_LABEL[to]}`;
  return `${priorityRank(to) < priorityRank(from) ? "Raise" : "Lower"} to ${PRIORITY_LABEL[to]}`;
}

export function statusAction(to: Status): string {
  switch (to) {
    case "backlog":
      return "Move back to Backlog";
    case "ready":
      return "Mark it Ready";
    case "in_progress":
      return "Move to In progress";
    case "in_review":
      return "Move to In review";
    case "done":
      return "Mark it Done";
  }
}

// Two letters for a mark. People: first letters of the first two words.
// Agents: first letter and trailing number, so builder-2 is B2.
export function initials(name: string, kind: Member["kind"]): string {
  const clean = name.trim();
  if (!clean) return "";
  if (kind === "agent") {
    const digit = clean.match(/(\d)\D*$/);
    const first = clean[0]!.toUpperCase();
    return digit ? first + digit[1] : (first + (clean[1] ?? "")).toUpperCase();
  }
  const words = clean.split(/\s+/).map((w) => w.replace(/[^\p{L}\p{N}]/gu, "")).filter(Boolean);
  if (words.length === 0) return "";
  if (words.length === 1) return words[0]!.slice(0, 2).toUpperCase();
  return (words[0]![0]! + words[1]![0]!).toUpperCase();
}

export function firstName(name: string): string {
  return name.trim().split(/\s+/)[0] ?? name;
}

const DAYS = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

function startOfDay(d: Date): number {
  return new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
}

// "today", "yesterday", "Monday", "12 Dec" or "12 Dec 2025", in local time.
export function dayPhrase(at: Date, now: Date): string {
  const days = Math.round((startOfDay(now) - startOfDay(at)) / 86_400_000);
  if (days <= 0) return "today";
  if (days === 1) return "yesterday";
  if (days < 7) return DAYS[at.getDay()]!;
  const date = `${at.getDate()} ${MONTHS[at.getMonth()]}`;
  return at.getFullYear() === now.getFullYear() ? date : `${date} ${at.getFullYear()}`;
}

// "just now", "today at 15:02", "Monday at 09:10", "12 Dec at 09:10".
export function whenPhrase(at: Date, now: Date): string {
  if (Math.abs(now.getTime() - at.getTime()) < 60_000) return "just now";
  const hh = String(at.getHours()).padStart(2, "0");
  const mm = String(at.getMinutes()).padStart(2, "0");
  return `${dayPhrase(at, now)} at ${hh}:${mm}`;
}

export interface RowState {
  text: string;
  tone: "plain" | "quiet" | "blocked";
}

// When something within the week will stop: "today at 14:05", "tomorrow at
// 14:05" or "Monday at 14:05".
export function untilPhrase(at: Date, now: Date): string {
  const days = Math.round((startOfDay(at) - startOfDay(now)) / 86_400_000);
  const time = `${String(at.getHours()).padStart(2, "0")}:${String(at.getMinutes()).padStart(2, "0")}`;
  return `${days <= 0 ? "today" : days === 1 ? "tomorrow" : DAYS[at.getDay()]} at ${time}`;
}

// The last column of a list row: the one thing worth knowing about the
// issue right now. Blocked wins over everything else.
export function rowState(
  row: Pick<IssueRow, "key" | "status" | "assignee_id" | "blocked_by" | "hidden_blockers" | "status_changed_at" | "waiting">,
  ctx: { holder: Member | undefined; hasAgents: boolean; now: Date | null },
): RowState {
  const hidden = row.hidden_blockers ?? 0;
  if (row.blocked_by.length === 0 && hidden > 0 && row.status !== "done") return { text: "Blocked by work you cannot open", tone: "blocked" };
  if (row.blocked_by.length > 0 && row.status !== "done") {
    const more = row.blocked_by.length - 1 + hidden;
    return { text: `Blocked by ${row.blocked_by[0]}${more > 0 ? ` and ${more} more` : ""}`, tone: "blocked" };
  }
  const since = ctx.now ? dayPhrase(new Date(row.status_changed_at), ctx.now) : "";
  switch (row.status) {
    case "backlog":
      return { text: "", tone: "quiet" };
    case "ready":
      if (ctx.holder?.kind === "person" && !mayHold(ctx.holder, projectOf(row.key))) return { text: `Held by ${firstName(ctx.holder.name)}, who cannot work on it`, tone: "quiet" };
      if (ctx.holder) return { text: `Next for ${firstName(ctx.holder.name)}`, tone: "quiet" };
      return { text: ctx.hasAgents ? "Open to agents" : "Open", tone: "quiet" };
    case "in_progress":
      if (row.waiting) return { text: "Paused for an answer", tone: "quiet" };
      return { text: since ? `Started ${since}` : "", tone: "quiet" };
    case "in_review":
      return { text: since ? `In review since ${since}` : "", tone: "quiet" };
    case "done":
      return { text: since ? `Finished ${since}` : "", tone: "quiet" };
  }
}

// How a holder reads in the fields block: "Ana R.", "builder-2, agent",
// "Nobody".
export function holderPhrase(holder: Member | undefined, status: Status, hasAgents: boolean, project: string): string {
  if (!holder) return status === "ready" && hasAgents ? "Nobody, open to agents" : "Nobody";
  if (holder.ended) return `${holder.name}, whose access has ended`;
  if (holder.kind === "person" && !mayHold(holder, project)) return `${holder.name}, who can no longer work on it`;
  return holder.kind === "agent" ? `${holder.name}, agent` : holder.name;
}

// Splits what a person typed into a criteria field: one criterion per line.
// Ticks are kept for lines whose text did not change.
export function parseCriteria(text: string, before: { text: string; done: boolean }[]): { text: string; done: boolean }[] {
  const done = new Map(before.map((c) => [c.text, c.done]));
  return text
    .split("\n")
    .map((line) => line.replace(/^\s*[-*•]\s+/, "").replace(/\s+/g, " ").trim())
    .filter(Boolean)
    .map((line) => ({ text: line, done: done.get(line) ?? false }));
}

// A project key suggested from its name: "Checkout" gives CHE, "Payments
// API" gives PA.
export function suggestKey(name: string): string {
  const words = name.toUpperCase().replace(/[^A-Z0-9 ]/g, "").split(/\s+/).filter(Boolean);
  if (words.length === 0) return "";
  const key = words.length === 1 ? words[0]!.slice(0, 3) : words.map((w) => w[0]).join("").slice(0, 5);
  return /^[A-Z]/.test(key) && key.length >= 2 ? key : "";
}

export function plural(n: number, one: string, many: string): string {
  return `${n.toLocaleString("en-GB")} ${n === 1 ? one : many}`;
}

// How long an agent's claim has left, for the claim meter: the words, and
// the share of the 30 minutes that remains.
export const CLAIM_MINUTES = 30;

export function claimLeft(expiresAt: string, now: Date): { text: string; share: number } {
  const ms = new Date(expiresAt).getTime() - now.getTime();
  if (!(ms > 0)) return { text: "Out of time", share: 0 };
  const minutes = Math.min(CLAIM_MINUTES, Math.ceil(ms / 60000));
  return { text: `${minutes} min left`, share: Math.min(1, ms / (CLAIM_MINUTES * 60000)) };
}

// A pull request as a line of text: where it is, and how it stands.
export function pullRequestPhrase(pr: { repository: string; number: number; state?: string }): string {
  const state = pr.state === "merged" ? ", merged" : pr.state === "closed" ? ", closed without merging" : pr.state === "open" ? ", open" : "";
  return `${pr.repository}#${pr.number}${state}`;
}
