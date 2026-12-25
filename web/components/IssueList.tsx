"use client";

import type { KeyboardEvent, MouseEvent, ReactNode } from "react";

import { LIST_ORDER, STATUS_LABEL, plural, priorityLabel, rowState } from "@/lib/format";
import type { IssueRow, Member, Section, Status } from "@/lib/types";

import { Chevron, Mark, StopIcon } from "./bits";

// Which sections are open before anyone folds or unfolds one: live work is
// open, Backlog and Done are folded to a count.
const OPEN_BY_DEFAULT: Record<Status, boolean> = { in_review: true, in_progress: true, ready: true, backlog: false, done: false };

interface Props {
  base: string;
  sections: Section[];
  query: string;
  selected: string | null;
  members: Map<string, Member>;
  hasAgents: boolean;
  now: Date | null;
  unfold: Partial<Record<Status, boolean>>;
  onToggle: (status: Status, open: boolean) => void;
  onPick: (key: string) => void;
  onMore: (status: Status) => void;
  fault: string;
  foot: ReactNode;
}

export function IssueList(p: Props) {
  const by = new Map(p.sections.map((s) => [s.status, s]));
  const searching = p.query.trim() !== "";
  const nothing = searching && p.sections.every((s) => s.total === 0);

  // Arrow keys walk the section heads and rows; Home and End jump.
  const onKeyDown = (e: KeyboardEvent<HTMLElement>) => {
    if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(e.key) || e.altKey || e.ctrlKey || e.metaKey) return;
    const stops = Array.from(e.currentTarget.querySelectorAll<HTMLElement>(".row"));
    const at = stops.indexOf(document.activeElement as HTMLElement);
    if (at < 0) return;
    const to = e.key === "Home" ? 0 : e.key === "End" ? stops.length - 1 : at + (e.key === "ArrowDown" ? 1 : -1);
    if (to < 0 || to >= stops.length) return;
    e.preventDefault();
    stops[to]!.focus();
  };

  const pick = (key: string) => (e: MouseEvent) => {
    // Leave a click meant for a new tab or window to the browser.
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) return;
    e.preventDefault();
    p.onPick(key);
  };

  return (
    <nav className="list" aria-label="Issues" onKeyDown={onKeyDown}>
      {/* Phase 1 has nothing that waits on a person: proposals and questions
          arrive with the agents, in phase 2. The line is true, and it is
          where they will appear. */}
      <h2 className="needs">Nothing needs you</h2>
      {p.hasAgents && <p className="needs-note">Agents are carrying on with their work.</p>}

      {LIST_ORDER.map((status) => {
        const sec = by.get(status) ?? { status, total: 0, issues: [] };
        const open = p.unfold[status] ?? (searching ? sec.issues.length > 0 : OPEN_BY_DEFAULT[status]);
        const left = sec.total - sec.issues.length;
        return (
          <section key={status} aria-label={STATUS_LABEL[status]}>
            <h2 className="sechead">
              <button type="button" className="row sec" aria-expanded={open} onClick={() => p.onToggle(status, !open)}>
                <Chevron />
                <span>{STATUS_LABEL[status]}</span>
                <span className="count">
                  {sec.total.toLocaleString("en-GB")}
                  <span className="sr"> {sec.total === 1 ? "issue" : "issues"}</span>
                </span>
              </button>
            </h2>
            {open && sec.issues.map((row) => <Row key={row.key} row={row} p={p} onClick={pick(row.key)} />)}
            {open && left > 0 && (
              <p className="list-note">
                {status === "done" ? `${plural(left, "older issue", "older issues")}, by date. ` : `${plural(left, "more issue", "more issues")}. `}
                <button type="button" className="lnk" onClick={() => p.onMore(status)}>
                  Show {Math.min(left, 100).toLocaleString("en-GB")} more<span className="sr"> in {STATUS_LABEL[status]}</span>
                </button>
              </p>
            )}
          </section>
        );
      })}

      {nothing && (
        <p role="status" style={{ margin: "16px 16px 0" }}>
          No issue matches &ldquo;{p.query.trim()}&rdquo;.
        </p>
      )}
      {p.fault && (
        <p className="err" role="alert" style={{ margin: "16px 16px 0" }}>
          <StopIcon />
          {p.fault}
        </p>
      )}
      {p.foot}
    </nav>
  );
}

function Row({ row, p, onClick }: { row: IssueRow; p: Props; onClick: (e: MouseEvent) => void }) {
  const holder = row.assignee_id ? p.members.get(row.assignee_id) : undefined;
  const state = rowState(row, { holder, hasAgents: p.hasAgents, now: p.now });
  const hot = row.priority === "urgent" || row.priority === "high";
  // Nobody holds Backlog or finished work, so there is no empty mark to show.
  const showHolder = holder || row.status === "ready";
  return (
    <a className="row ir" href={`${p.base}/${row.key}`} data-key={row.key} aria-current={p.selected === row.key ? "true" : undefined} onClick={onClick}>
      <span className="k">{row.key}</span>
      <span className="t">{row.title}</span>
      <span className={hot ? "p hot" : "p"}>{row.priority ? priorityLabel(row.priority) : ""}</span>
      <span className="h">
        {showHolder && (
          <>
            <Mark member={holder} />
            <span className="name">{holder ? holder.name : "Nobody"}</span>
          </>
        )}
      </span>
      <span className={state.tone === "blocked" ? "s blocked" : "s"}>
        {state.tone === "blocked" && <StopIcon />}
        {state.text}
      </span>
    </a>
  );
}
