"use client";

import { type FormEvent, useEffect, useRef, useState } from "react";

import { ApiError, call, messageOf } from "@/lib/client";
import type { Tellers } from "@/lib/history";
import { expiryPhrase, proposalAction, proposalHead, proposalLines, unfinishedHint, verdictWords } from "@/lib/proposals";
import type { Issue, Proposal, Verdict } from "@/lib/types";

import { ChangeLine, StopIcon } from "./bits";

interface Props {
  proposal: Proposal | null; // null once it is no longer waiting and was not decided here
  loading: boolean;
  mayDecide: boolean;
  agentOut: string; // why it can no longer be made, when its agent lost access
  decided: Verdict | null; // how it ended, when it was decided on this screen
  about: Issue | null; // the issue it would change, for context
  tellers: Tellers;
  now: Date | null;
  api: string; // this workspace's proposals, through the app's own door
  next: { label: string; go: () => void } | null;
  changeId: string; // the change this pane was opened for, waiting or not
  onDecided: (proposal: Proposal, verdict: Verdict) => void;
  onRefused: () => void; // a decision was refused: read again what waits
  onOpen: (key: string) => void;
  onBack: () => void;
}

// One waiting change: the exact lines that would be written, the agent's
// reason marked as unchecked, and one decision. There is no way to decide
// more than one at a time.
export function ChangePane(p: Props) {
  const [mode, setMode] = useState<"open" | "rejecting" | "sending">("open");
  const [note, setNote] = useState("");
  const [err, setErr] = useState("");
  const [fault, setFault] = useState("");
  const result = useRef<HTMLParagraphElement>(null);
  const noteField = useRef<HTMLTextAreaElement>(null);

  // A different change starts with nothing typed. A change that has just
  // left the inbox is not a different one: why it was refused stays said.
  useEffect(() => {
    setMode("open");
    setNote("");
    setErr("");
    setFault("");
  }, [p.changeId]);

  // Once decided, the keyboard is on the result, with the next item one Tab away.
  const wasDecided = useRef(false);
  useEffect(() => {
    if (p.decided && !wasDecided.current) result.current?.focus();
    wasDecided.current = !!p.decided;
  }, [p.decided]);

  useEffect(() => {
    if (mode === "rejecting") noteField.current?.focus();
  }, [mode]);

  if (!p.proposal) {
    return (
      <>
        <h2 id="pane-head" className="head" tabIndex={-1}>
          {p.loading ? "Loading the change" : "This change is no longer waiting"}
        </h2>
        {p.loading ? (
          <p className="sub" role="status">
            Loading what was proposed.
          </p>
        ) : (
          <>
            <p className="sub">It was decided, it expired, or the issue changed after it was proposed. Nothing is left to decide here.</p>
            {fault && (
              <p className="err" role="alert">
                <StopIcon />
                {fault}
              </p>
            )}
            <div className="actions">
              <button type="button" className="alt" onClick={p.onBack}>
                Back to the list
              </button>
            </div>
          </>
        )}
      </>
    );
  }

  const proposal = p.proposal;
  const agent = proposal.agent;
  const send = async (verb: "approve" | "reject", body?: { note: string }) => {
    setMode("sending");
    setFault("");
    try {
      p.onDecided(proposal, await call<Verdict>("POST", `${p.api}/${proposal.id}/${verb}`, body));
    } catch (e) {
      if (e instanceof ApiError && e.status === 401) return window.location.assign("/sign-in");
      setMode(verb === "reject" ? "rejecting" : "open");
      // The server's own words: it knows whether this was decided by
      // someone else, or approved and perhaps written. What can be done
      // next is read again, so no button offers what would be refused.
      setFault(messageOf(e));
      p.onRefused();
    }
  };
  const reject = (e: FormEvent) => {
    e.preventDefault();
    if (!note.trim()) {
      setErr(`Write a note first, so ${agent} knows what to do instead.`);
      noteField.current?.focus();
      return;
    }
    void send("reject", { note });
  };

  const half = unfinishedHint(proposal);
  // An approval that was already sent may have been written, so it can still
  // be finished.
  const out = proposal.unfinished === "approval" ? "" : p.agentOut;
  const told = p.decided ? verdictWords(proposal, p.decided, p.tellers) : null;
  const applied = p.decided?.status === "applied";
  let lines = proposalLines(proposal, p.tellers);
  if (p.decided) {
    // Decided: the amber drains. An applied line is part of the record; a
    // line that was not applied is gone, and the old value stands.
    lines = lines.filter((l) => l.kind !== "note").flatMap((l) => (l.kind === "pend" ? (applied ? [{ ...l, kind: "add" as const }] : []) : applied ? [l] : [{ ...l, kind: "ctx" as const }]));
    if (lines.length === 0) lines = [{ kind: "ctx", label: "Result", value: proposal.kind === "create" ? "No issue was created" : "Nothing was changed" }];
    if (p.decided.status === "rejected") lines.push({ kind: "note", label: `Your note to ${agent}`, value: p.decided.note ?? note });
  }

  return (
    <>
      <h2 id="pane-head" className="head" tabIndex={-1}>
        {proposalHead(proposal, p.tellers)}
      </h2>
      <p className="sub">
        {proposal.issue_title ? `${proposal.issue_title.replace(/\.$/, "")}. ` : ""}
        {p.decided ? "Decided just now." : p.now ? expiryPhrase(proposal.expires_at, p.now) : ""}
      </p>

      <div className={applied ? "block landing" : "block"} role="group" aria-label={p.decided ? "The change" : "The change that would be made"}>
        {lines.map((l, k) => (
          <ChangeLine key={k} line={l} />
        ))}
      </div>

      {!p.decided && mode !== "rejecting" && p.mayDecide && (
        <>
          <div className="actions">
            {proposal.unfinished !== "rejection" && !out && (
              <button type="button" className="go" disabled={mode === "sending"} onClick={() => void send("approve")}>
                {proposalAction(proposal, p.tellers)}
              </button>
            )}
            {proposal.unfinished !== "approval" && (
              <button type="button" className="lnk" disabled={mode === "sending"} onClick={() => (setMode("rejecting"), setFault(""))}>
                Reject with a note
              </button>
            )}
          </div>
          <p className="hint">{mode === "sending" ? "Sending your decision." : out ? `${out} Reject it, or have an owner give ${agent} its access back first.` : half || `If you reject, nothing changes and ${agent} gets your note.`}</p>
        </>
      )}
      {!p.decided && !p.mayDecide && <p className="hint">An approver on this team decides this. You can read it, and nothing here changes it.</p>}

      {!p.decided && mode === "rejecting" && (
        <form onSubmit={reject} noValidate>
          <div className="field">
            <label htmlFor="note">What should {agent} do instead?</label>
            <textarea
              ref={noteField}
              id="note"
              className="textarea"
              rows={3}
              maxLength={2000}
              value={note}
              onChange={(e) => (setNote(e.target.value), setErr(""))}
              aria-invalid={err ? true : undefined}
              aria-describedby={err ? "note-err" : undefined}
            />
            {err && (
              <p id="note-err" className="err" role="alert">
                {err}
              </p>
            )}
          </div>
          <div className="actions">
            <button type="submit" className="go">
              Reject and send
            </button>
            <button type="button" className="lnk" onClick={() => (setMode("open"), setErr(""), setFault(""))}>
              Go back
            </button>
          </div>
        </form>
      )}
      {fault && (
        <p className="err" role="alert" style={{ marginTop: 14 }}>
          <StopIcon />
          {fault}
        </p>
      )}

      {told && (
        <>
          <p ref={result} className="status-line" role="status" tabIndex={-1}>
            <strong style={{ fontWeight: 600 }}>{told.result}</strong> {told.told}
          </p>
          {p.next && (
            <div className="actions" style={{ marginTop: 12 }}>
              <button type="button" className="go" onClick={p.next.go}>
                {p.next.label}
              </button>
            </div>
          )}
        </>
      )}

      {proposal.issue && (
        <>
          <h3 className="about">About {proposal.issue}</h3>
          {p.about?.description && <p className="prose">{p.about.description}</p>}
          <button type="button" className="lnk" onClick={() => p.onOpen(proposal.issue!)}>
            Open {proposal.issue}
          </button>
        </>
      )}
    </>
  );
}
