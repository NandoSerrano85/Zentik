"use client";

import type { KeyboardEvent, MouseEvent, ReactNode } from "react";

import { LIST_ORDER, STATUS_LABEL, plural, priorityLabel, rowState } from "@/lib/format";
import type { Tellers } from "@/lib/history";
import { type Waiting, queueHead, quickLine, timeLeft } from "@/lib/proposals";
import type { IssueRow, Member, Proposal, Section, Status } from "@/lib/types";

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
  waiting: Waiting[]; // what this person can act on: proposals, then questions
  forApprover: Waiting[]; // proposals, for someone who may not decide them
  inboxFault: string; // why proposals could not be read, if they could not
  pending: Map<string, Proposal[]>; // waiting proposals, by the issue they would change
  tellers: Tellers;
  selectedChange: string | null;
  onPickChange: (id: string) => void;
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

  const queued = (w: Waiting) => (w.kind === "change" ? <ChangeRow key={w.id} proposal={w.proposal} p={p} /> : <QuestionRow key={w.id} row={w.row} p={p} onClick={pick(w.row.key)} />);

  return (
    <nav className="list" aria-label="Issues" onKeyDown={onKeyDown}>
      {/* The top of the list is what waits on this person, and it says so
          when nothing does. What only an approver can decide comes after it,
          for someone who is not one. When nothing waits on anybody, nothing
          on the screen is amber. */}
      {p.waiting.length > 0 ? (
        <section aria-labelledby="needs-head">
          <h2 className="needs" id="needs-head">
            Needs you
            <span className="count">
              {p.waiting.length.toLocaleString("en-GB")}
              <span className="sr"> {p.waiting.length === 1 ? "item" : "items"}</span>
            </span>
          </h2>
          {p.waiting.map(queued)}
        </section>
      ) : p.inboxFault ? (
        <h2 className="needs">Could not check what needs you</h2>
      ) : (
        <>
          <h2 className="needs">Nothing needs you</h2>
          {p.hasAgents && p.forApprover.length === 0 && <p className="needs-note">Agents are carrying on with their work.</p>}
        </>
      )}
      {p.inboxFault && (
        <p className="err" role="alert" style={{ margin: "0 16px 8px" }}>
          <StopIcon />
          {p.inboxFault}
        </p>
      )}

      {p.forApprover.length > 0 && (
        <section aria-labelledby="approver-head">
          <h2 className="needs theirs" id="approver-head">
            Waiting for an approver
            <span className="count">
              {p.forApprover.length.toLocaleString("en-GB")}
              <span className="sr"> {p.forApprover.length === 1 ? "item" : "items"}</span>
            </span>
          </h2>
          {p.forApprover.map(queued)}
        </section>
      )}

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

// A proposed change in the queue: who, how long is left, and the change.
function ChangeRow({ proposal, p }: { proposal: Proposal; p: Props }) {
  const quick = quickLine(proposal, p.tellers);
  return (
    <a
      className="row qr"
      href={`${p.base}/change/${proposal.id}`}
      data-item={proposal.id}
      aria-current={p.selectedChange === proposal.id ? "true" : undefined}
      onClick={(e) => {
        if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) return;
        e.preventDefault();
        p.onPickChange(proposal.id);
      }}
    >
      <Mark member={{ id: "", name: proposal.agent, kind: "agent" }} />
      <span className="qh">{queueHead(proposal)}</span>
      <span className="when">{p.now ? timeLeft(proposal.expires_at, p.now) : ""}</span>
      <span className="what">
        {quick.field && <span className="f">{quick.field}</span>}
        {quick.old && (
          <s>
            <span className="sr">Old value: </span>
            {quick.old}
          </s>
        )}
        {quick.next && (
          <span className="nx">
            <span className="sign" aria-hidden="true">
              +{" "}
            </span>
            <span className="sr">Proposed value: </span>
            {quick.next}
          </span>
        )}
      </span>
    </a>
  );
}

// An agent's question in the queue. It opens the issue, where the question
// is shown and answered.
function QuestionRow({ row, p, onClick }: { row: IssueRow; p: Props; onClick: (e: MouseEvent) => void }) {
  const agent = row.claimed_by ? p.members.get(row.claimed_by) : undefined;
  return (
    <a className="row qr" href={`${p.base}/${row.key}`} data-item={row.key} aria-current={p.selected === row.key ? "true" : undefined} onClick={onClick}>
      <Mark member={agent ?? { id: "", name: "?", kind: "agent" }} />
      <span className="qh">
        {agent?.name ?? "An agent"} has a question on {row.key}
      </span>
      <span className="when">Paused</span>
      <span className="what">
        <span className="f">{row.title}</span>
      </span>
    </a>
  );
}

function Row({ row, p, onClick }: { row: IssueRow; p: Props; onClick: (e: MouseEvent) => void }) {
  // An agent holds an issue by claiming it; a person by being assigned.
  const holder = p.members.get(row.claimed_by ?? row.assignee_id ?? "");
  const state = rowState(row, { holder, hasAgents: p.hasAgents, now: p.now });
  const proposed = p.pending.get(row.key)?.length ?? 0;
  const chip = row.waiting ? "Question waiting" : proposed > 1 ? `${proposed} changes waiting` : proposed === 1 ? "Change waiting" : "";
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
        {chip ? (
          <span className="chip">{chip}</span>
        ) : (
          <>
            {state.tone === "blocked" && <StopIcon />}
            {state.text}
          </>
        )}
      </span>
    </a>
  );
}
