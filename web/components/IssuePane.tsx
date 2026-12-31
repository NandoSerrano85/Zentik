"use client";

import { type FormEvent, useEffect, useRef, useState } from "react";

import { projectOf } from "@/lib/access";
import { PRIORITIES, STATUSES, STATUS_LABEL, claimLeft, holderPhrase, parseCriteria, plural, priorityAction, priorityLabel, pullRequestPhrase, statusAction, whenPhrase } from "@/lib/format";
import { type Line, tell } from "@/lib/history";
import { proposalLines } from "@/lib/proposals";
import type { Criterion, Issue, IssueRow, Member, Priority, Proposal, Status } from "@/lib/types";

import { ChangeLine, Mark, StopIcon, begun } from "./bits";

export type Patch = Partial<Pick<Issue, "title" | "description" | "criteria" | "status" | "priority" | "assignee_id">>;

interface Props {
  issue: Issue | null;
  row: IssueRow | null; // what the list knows, shown until the rest arrives
  issueKey: string;
  gone: boolean;
  me: Member;
  members: Map<string, Member>;
  edits: boolean; // this person may change issues, not only read them
  people: Member[]; // whom this issue can be given to
  hasAgents: boolean;
  now: Date | null;
  fault: string;
  onOpen: (key: string) => void;
  onPatch: (patch: Patch, said: string, whenRefused?: () => void) => void;
  onBlock: (key: string) => Promise<string | null>;
  onUnblock: (key: string) => Promise<string | null>;
  onComment: (text: string, whenRefused: () => void) => void;
  pending: Proposal[]; // changes agents proposed to this issue, not yet decided
  onReview: (id: string) => void;
  onTakeBack: () => void;
  onAnswer: (text: string) => Promise<string | null>; // null once the tracker has recorded it
  next: { label: string; go: () => void } | null; // the next thing that waits on a person
}

type Editing = null | "status" | "holder" | "priority" | "blockers" | "text";

// The single most likely next move, named by its result.
function nextStep(issue: IssueRow, me: Member, hasAgents: boolean): { label: string; patch: Patch; hint: string; said: string } | null {
  switch (issue.status) {
    case "backlog":
      return { label: "Mark it Ready", patch: { status: "ready" }, said: "Marked Ready.", hint: hasAgents ? "It joins the queue that people and agents take work from." : "It joins the queue the team takes work from." };
    case "ready":
      if (issue.assignee_id && issue.assignee_id !== me.id) return null;
      return { label: "Start it", patch: { status: "in_progress", assignee_id: me.id }, said: "Started. It is yours.", hint: "It becomes yours and moves to In progress." };
    case "in_progress":
      return { label: "Move to In review", patch: { status: "in_review" }, said: "Moved to In review.", hint: "" };
    case "in_review":
      return { label: "Mark it Done", patch: { status: "done" }, said: "Marked Done.", hint: "" };
    case "done":
      return null;
  }
}

export function IssuePane(p: Props) {
  const [editing, setEditing] = useState<Editing>(null);
  const [landed, setLanded] = useState("");
  // "sending" from the moment of pressing Answer; "done" only once the
  // tracker has recorded the answer. The typed text is kept until then.
  const [answered, setAnswered] = useState<"" | "sending" | "done">("");
  const [draft, setDraft] = useState("");
  // A title, description and criteria that were not taken: they come back
  // with the form, as an answer does.
  const [unsaved, setUnsaved] = useState<Patch | null>(null);
  const shownKey = useRef(p.issueKey);
  shownKey.current = p.issueKey;
  const refocus = useRef("");
  const result = useRef<HTMLParagraphElement>(null);

  // A different issue starts with nothing being edited.
  useEffect(() => {
    setEditing(null);
    setLanded("");
    setAnswered("");
    setDraft("");
    setUnsaved(null);
  }, [p.issueKey]);

  // After an answer, the keyboard is on the result, with the next item one Tab away.
  useEffect(() => {
    if (answered === "sending" || answered === "done") result.current?.focus();
  }, [answered]);

  // After an edit closes, the keyboard goes back to where it came from.
  useEffect(() => {
    if (editing === null && refocus.current) {
      document.getElementById(refocus.current)?.focus();
      refocus.current = "";
    }
  }, [editing]);

  useEffect(() => {
    if (!landed) return;
    const t = setTimeout(() => setLanded(""), 900);
    return () => clearTimeout(t);
  }, [landed]);

  if (p.gone) {
    return (
      <>
        <h2 id="pane-head" className="head" tabIndex={-1}>
          There is no issue {p.issueKey}
        </h2>
        <p className="sub">The key may be mistyped, or the issue may be in a project you cannot open.</p>
      </>
    );
  }
  const base = p.issue ?? p.row;
  if (!base) {
    return (
      <>
        <h2 id="pane-head" className="head" tabIndex={-1}>
          {p.issueKey}
        </h2>
        <p className="sub" role="status">
          Loading the issue.
        </p>
      </>
    );
  }
  const full = p.issue;
  // An agent holds an issue by claiming it; a person by being assigned.
  const agent = base.claimed_by ? p.members.get(base.claimed_by) : undefined;
  const holder = agent ?? (base.assignee_id ? p.members.get(base.assignee_id) : undefined);
  const step = base.claimed_by || !p.edits ? null : nextStep(base, p.me, p.hasAgents);
  const question = full?.claim?.question ?? null;
  const tellers = { me: p.me.id, members: p.members };
  // Each waiting proposal's lines, under the field they would change.
  const proposed = p.pending.flatMap((pr) => proposalLines(pr, tellers).filter((l) => l.kind === "pend").map((l) => ({ ...l, id: pr.id, agent: pr.agent })));
  const pend = (label: string) =>
    proposed
      .filter((l) => l.label === label)
      .map((l, k) => <PendLine key={`${l.id}-${k}`} line={l} agent={l.agent} onReview={() => p.onReview(l.id)} />);
  const elsewhere = p.pending.filter((pr) => !proposalLines(pr, tellers).some((l) => l.kind === "pend" && ["Status", "Held by", "Priority", "Blocked by"].includes(l.label)));
  const open = (full?.blockers ?? []).filter((b) => b.status !== "done");

  const close = (field: Exclude<Editing, null>) => {
    refocus.current = field === "text" ? "edit-text" : `chg-${field}`;
    setEditing(null);
  };
  const apply = (field: Exclude<Editing, null>, patch: Patch, said: string) => {
    p.onPatch(patch, said);
    setLanded(field);
    close(field);
  };
  const change = (field: Exclude<Editing, null>, what: string) => !p.edits ? <span /> : (
    <button type="button" id={`chg-${field}`} className="lnk chg" aria-expanded={editing === field} onClick={() => setEditing(editing === field ? null : field)}>
      Change<span className="sr"> {what}</span>
    </button>
  );

  // Whoever holds it now stays in the list, even if it could not be given to
  // them today: leaving it as it is has to stay possible.
  const held = base.assignee_id ? p.members.get(base.assignee_id) : undefined;
  const people = held && !p.people.some((m) => m.id === held.id) ? [held, ...p.people] : p.people;
  const hiddenBlockers = base.hidden_blockers ?? 0;

  return (
    <>
      <h2 id="pane-head" className="head" tabIndex={-1}>
        {base.title}
      </h2>
      <p className="sub">
        <span className="key">{base.key}</span>, {STATUS_LABEL[base.status].toLowerCase()}.
      </p>

      <div className="block" role="group" aria-label="Fields">
        <div className={landed === "status" ? "ln landed" : "ln"}>
          <span className="g" aria-hidden="true" />
          <span className="lb">Status</span>
          <span className="val">
            {STATUS_LABEL[base.status]}
            {base.waiting ? ", paused" : ""}
          </span>
          {change("status", "the status")}
        </div>
        {editing === "status" && (
          <div className="ln ed">
            <span className="g" aria-hidden="true" />
            <div className="edit">
              <div className="actions tight" role="group" aria-label="Move this issue">
                {STATUSES.filter((s) => s !== base.status).map((s: Status) => (
                  <button key={s} type="button" className="alt" onClick={() => apply("status", { status: s }, `Now ${STATUS_LABEL[s]}.`)}>
                    {statusAction(s)}
                  </button>
                ))}
                <button type="button" className="lnk" onClick={() => close("status")}>
                  Go back
                </button>
              </div>
            </div>
          </div>
        )}

        {pend("Status")}

        <div className={landed === "holder" ? "ln landed" : "ln"}>
          <span className="g" aria-hidden="true" />
          <span className="lb">Held by</span>
          <span className="val">
            {holderPhrase(holder, base.status, p.hasAgents, projectOf(p.issueKey))}
            {agent && full?.claim?.expires_at && <ClaimMeter expiresAt={full.claim.expires_at} />}
          </span>
          {change("holder", "who holds it")}
        </div>
        {editing === "holder" && (
          <div className="ln ed">
            <span className="g" aria-hidden="true" />
            <div className="edit">
              <HolderEditor current={base.assignee_id} me={p.me} people={people} onChoose={(id, said) => apply("holder", { assignee_id: id }, said)} onBack={() => close("holder")} />
            </div>
          </div>
        )}

        {pend("Held by")}

        <div className={landed === "priority" ? "ln landed" : "ln"}>
          <span className="g" aria-hidden="true" />
          <span className="lb">Priority</span>
          <span className="val">{priorityLabel(base.priority)}</span>
          {change("priority", "the priority")}
        </div>
        {editing === "priority" && (
          <div className="ln ed">
            <span className="g" aria-hidden="true" />
            <div className="edit">
              <div className="actions tight" role="group" aria-label="Change the priority">
                {([...PRIORITIES, null] as (Priority | null)[])
                  .filter((to) => to !== base.priority)
                  .map((to) => (
                    <button key={to ?? "none"} type="button" className="alt" onClick={() => apply("priority", { priority: to }, to ? `Priority is now ${priorityLabel(to)}.` : "Priority cleared.")}>
                      {priorityAction(base.priority, to)}
                    </button>
                  ))}
                <button type="button" className="lnk" onClick={() => close("priority")}>
                  Go back
                </button>
              </div>
            </div>
          </div>
        )}

        {pend("Priority")}

        {(full?.pull_requests ?? []).length > 0 && (
          <div className="ln">
            <span className="g" aria-hidden="true" />
            <span className="lb">Pull request</span>
            <span className="val wide">{full!.pull_requests!.map(pullRequestPhrase).join("; ")}</span>
          </div>
        )}

        <div className={open.length + hiddenBlockers > 0 ? "ln blocked" : "ln"}>
          <span className="g" aria-hidden="true" />
          <span className="lb">Blocked by</span>
          <span className="val">
            {!full ? (
              base.blocked_by.length > 0 ? base.blocked_by.join(", ") : hiddenBlockers > 0 ? "" : "Nothing"
            ) : open.length === 0 ? (
              hiddenBlockers > 0 ? "" : "Nothing"
            ) : (
              open.map((b, k) => (
                <span key={b.key} style={{ display: "block" }}>
                  {k === 0 && <StopIcon />}
                  <span className="key">{b.key}</span>, {b.title}
                </span>
              ))
            )}
            {hiddenBlockers > 0 && (
              <span style={{ display: "block" }}>
                {open.length === 0 && <StopIcon />}
                {plural(hiddenBlockers, "issue", "issues")} in a project you cannot open
              </span>
            )}
          </span>
          {full ? change("blockers", "what blocks it") : <span />}
        </div>
        {editing === "blockers" && full && (
          <div className="ln ed">
            <span className="g" aria-hidden="true" />
            <div className="edit">
              <BlockerEditor issue={full} onBlock={p.onBlock} onUnblock={p.onUnblock} onOpen={p.onOpen} onBack={() => close("blockers")} />
            </div>
          </div>
        )}
        {pend("Blocked by")}
      </div>
      {elsewhere.map((pr) => (
        <button key={pr.id} type="button" className="lnk" style={{ marginTop: 4, fontWeight: 500 }} onClick={() => p.onReview(pr.id)}>
          <span className="chip" style={{ marginRight: 8 }}>
            Change waiting
          </span>
          Review what {pr.agent} proposed
        </button>
      ))}

      {question && agent && !p.edits && (
        <p className="ask">
          <span className="nl">{agent.name} asks, and its work is paused until someone answers</span>
          {question}
        </p>
      )}
      {question && agent && p.edits && (
        <AnswerForm
          agent={agent.name}
          question={question}
          draft={draft}
          onAnswer={async (text) => {
            setDraft(text);
            setAnswered("sending");
            const failed = await p.onAnswer(text);
            setAnswered(failed === null ? "done" : "");
            if (failed === null) setDraft("");
          }}
        />
      )}
      {answered === "sending" && !question && (
        <p ref={result} className="status-line" role="status" tabIndex={-1}>
          Sending your answer.
        </p>
      )}
      {answered === "done" && !question && (
        <>
          <p ref={result} className="status-line" role="status" tabIndex={-1}>
            <strong style={{ fontWeight: 600 }}>Answered.</strong> {agent ? `${agent.name} will see your answer when it next reads the issue, and its claim runs again.` : "Your answer is in the history."}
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
      {agent && p.edits && (
        <div className="take">
          <button type="button" className="alt" onClick={p.onTakeBack}>
            Take it back
          </button>
          <span className="hint">{agent.name}&rsquo;s claim ends at once. Its work so far stays in the history.</span>
        </div>
      )}

      {step && (
        <>
          <div className="actions">
            <button type="button" className="go" onClick={() => p.onPatch(step.patch, step.said)}>
              {step.label}
            </button>
          </div>
          {step.hint && <p className="hint">{step.hint}</p>}
        </>
      )}
      {p.fault && (
        <p className="err" role="alert" style={{ marginTop: 14 }}>
          <StopIcon />
          {p.fault}
        </p>
      )}

      {!full ? (
        <p className="hint" role="status" style={{ marginTop: 28 }}>
          Loading the description and history.
        </p>
      ) : editing === "text" ? (
        <TextEditor
          issue={full}
          draft={unsaved}
          onSave={(patch) => {
            const key = p.issueKey;
            p.onPatch(patch, "Text saved.", () => {
              if (shownKey.current !== key) return;
              setUnsaved(patch);
              setEditing("text");
            });
            setUnsaved(null);
            setLanded("text");
            close("text");
          }}
          onBack={() => {
            setUnsaved(null);
            close("text");
          }}
        />
      ) : (
        <>
          <h3 className="sect">Description</h3>
          {full.description ? <p className="prose">{full.description}</p> : <p className="quiet">Nobody has written one yet.</p>}

          <h3 className="sect" style={{ marginBottom: 4 }}>
            Acceptance criteria
          </h3>
          {full.criteria.length === 0 && <p className="quiet">None written yet.</p>}
          {full.criteria.map((c, k) => (
            <label key={`${k}-${c.text}`} className="crit">
              <input
                type="checkbox"
                checked={c.done}
                disabled={!p.edits}
                onChange={() =>
                  p.onPatch({ criteria: full.criteria.map((x, j): Criterion => (j === k ? { ...x, done: !x.done } : x)) }, c.done ? "Marked not met." : "Marked met.")
                }
              />
              <span>{c.text}</span>
            </label>
          ))}
          {p.edits && (
            <button type="button" id="edit-text" className="lnk" onClick={() => setEditing("text")}>
              Edit the title, description and criteria
            </button>
          )}

          <h3 className="sect" style={{ marginBottom: 0 }}>
            History
          </h3>
          {p.edits && <CommentForm onComment={p.onComment} />}
          {[...full.history].reverse().map((e) => {
            const told = tell(e, tellers);
            // What GitHub reported has no member behind it, and so no mark of one.
            const actor = e.actor_id ? p.members.get(e.actor_id) ?? { name: "?", kind: "person" as const } : undefined;
            return (
              <div key={e.id} className="entry">
                <div className="by">
                  <Mark member={actor} />
                  <span>
                    <b>{told.who}</b>
                    {p.now && <span className="quiet">, {whenPhrase(new Date(e.at), p.now)}</span>}
                  </span>
                </div>
                {told.lines.length > 0 && (
                  <div className="block past">
                    {told.lines.map((l, k) => (
                      <ChangeLine key={k} line={l} />
                    ))}
                  </div>
                )}
                {told.text && <p className="said">{told.text}</p>}
              </div>
            );
          })}
        </>
      )}
    </>
  );
}

// A value an agent proposed for a field, shown in the issue's own fields
// until someone decides. It is not the field's value, and says so.
function PendLine({ line, agent, onReview }: { line: Line; agent: string; onReview: () => void }) {
  return (
    <div className="ln pend">
      <span className="g" aria-hidden="true">
        +
      </span>
      <span className="lb">{line.label}</span>
      <span className="val">
        <span className="sr">Proposed by {agent}, not decided: </span>
        {line.value}
      </span>
      <button type="button" className="lnk chg" onClick={onReview}>
        Review<span className="sr"> what {agent} proposed</span>
      </button>
    </div>
  );
}

// An agent's question, and the answer that lets its claim run again.
// draft is an answer that was typed and not recorded: it comes back with the
// form, so nothing a person wrote is lost to a failed save.
function AnswerForm({ agent, question, draft, onAnswer }: { agent: string; question: string; draft: string; onAnswer: (text: string) => void }) {
  const [text, setText] = useState(draft);
  const [err, setErr] = useState("");
  const field = useRef<HTMLTextAreaElement>(null);
  return (
    <form
      noValidate
      data-begun={begun(text)}
      onSubmit={(e) => {
        e.preventDefault();
        if (!text.trim()) {
          setErr(`Write an answer first, so ${agent} can carry on.`);
          field.current?.focus();
          return;
        }
        onAnswer(text);
      }}
    >
      <p className="ask">
        <span className="nl">{agent} asks, and its work is paused until someone answers</span>
        {question}
      </p>
      <div className="field">
        <label htmlFor="answer">Your answer</label>
        <textarea ref={field} id="answer" className="textarea" rows={3} maxLength={2000} value={text} onChange={(e) => (setText(e.target.value), setErr(""))} aria-invalid={err ? true : undefined} aria-describedby={err ? "answer-err" : undefined} />
        {err && (
          <p id="answer-err" className="err" role="alert">
            <StopIcon />
            {err}
          </p>
        )}
      </div>
      <div className="actions" style={{ marginTop: 10 }}>
        <button type="submit" className="go">
          Answer
        </button>
      </div>
    </form>
  );
}

function HolderEditor(p: { current: string | null; me: Member; people: Member[]; onChoose: (id: string | null, said: string) => void; onBack: () => void }) {
  const [choice, setChoice] = useState(p.current ?? "");
  const chosen = p.people.find((m) => m.id === choice);
  const label = !choice ? "Hand back to nobody" : choice === p.me.id ? "Take it yourself" : `Give to ${chosen?.name ?? "them"}`;
  const said = !choice ? "Nobody holds it now." : choice === p.me.id ? "It is yours." : `${chosen?.name ?? "They"} holds it now.`;
  return (
    <form
      className="inline"
      onSubmit={(e) => {
        e.preventDefault();
        if (choice === (p.current ?? "")) p.onBack();
        else p.onChoose(choice || null, said);
      }}
    >
      <div className="grow">
        <label htmlFor="holder">Who should hold it</label>
        <select id="holder" className="select" value={choice} onChange={(e) => setChoice(e.target.value)}>
          <option value="">Nobody</option>
          {p.people.map((m) => (
            <option key={m.id} value={m.id}>
              {m.id === p.me.id ? `${m.name} (you)` : m.ended ? `${m.name} (access ended)` : m.name}
            </option>
          ))}
        </select>
      </div>
      <button type="submit" className="alt">
        {choice === (p.current ?? "") ? "Keep it as it is" : label}
      </button>
      <button type="button" className="lnk" onClick={p.onBack}>
        Go back
      </button>
    </form>
  );
}

function BlockerEditor(p: { issue: Issue; onBlock: Props["onBlock"]; onUnblock: Props["onUnblock"]; onOpen: Props["onOpen"]; onBack: () => void }) {
  const [key, setKey] = useState("");
  const [err, setErr] = useState("");
  const clean = key.trim().toUpperCase();
  const looksRight = /^[A-Z][A-Z0-9]{1,9}-[1-9][0-9]*$/.test(clean);

  const add = async (e: FormEvent) => {
    e.preventDefault();
    if (!looksRight) {
      setErr(`Type an issue key, such as ${p.issue.key.replace(/\d+$/, "12")}.`);
      return;
    }
    const failed = await p.onBlock(clean);
    setErr(failed ?? "");
    if (!failed) setKey("");
  };
  const remove = async (k: string) => setErr((await p.onUnblock(k)) ?? "");

  return (
    <>
      {p.issue.blockers.length > 0 && (
        <ul className="blockers" aria-label="Issues this one waits on">
          {p.issue.blockers.map((b) => (
            <li key={b.key}>
              <span>
                <span className="key">{b.key}</span>, {b.title}
                {b.status === "done" && <span className="quiet">, done</span>}
              </span>
              <button type="button" className="lnk" onClick={() => p.onOpen(b.key)}>
                Open<span className="sr"> {b.key}</span>
              </button>
              <button type="button" className="lnk" onClick={() => remove(b.key)}>
                Stop waiting on {b.key}
              </button>
            </li>
          ))}
        </ul>
      )}
      <form className="inline" onSubmit={add} noValidate data-begun={begun(key)}>
        <div className="grow">
          <label htmlFor="blocker">This issue waits on</label>
          <input
            id="blocker"
            className="input key"
            value={key}
            onChange={(e) => {
              setKey(e.target.value);
              setErr("");
            }}
            placeholder={p.issue.key.replace(/\d+$/, "12")}
            autoComplete="off"
            autoCapitalize="characters"
            spellCheck={false}
            aria-invalid={err ? true : undefined}
            aria-describedby={err ? "blocker-err" : undefined}
          />
        </div>
        <button type="submit" className="alt">
          {looksRight ? `Mark it blocked by ${clean}` : "Mark it blocked"}
        </button>
        <button type="button" className="lnk" onClick={p.onBack}>
          Go back
        </button>
      </form>
      {err && (
        <p id="blocker-err" className="err" role="alert">
          <StopIcon />
          {err}
        </p>
      )}
    </>
  );
}

function TextEditor(p: { issue: Issue; draft: Patch | null; onSave: (patch: Patch) => void; onBack: () => void }) {
  const stored = { title: p.issue.title, description: p.issue.description, criteria: p.issue.criteria.map((c) => c.text).join("\n") };
  const [title, setTitle] = useState(p.draft?.title ?? stored.title);
  const [description, setDescription] = useState(p.draft?.description ?? stored.description);
  const [criteria, setCriteria] = useState(p.draft?.criteria?.map((c) => c.text).join("\n") ?? stored.criteria);
  const [err, setErr] = useState("");
  const first = useRef<HTMLInputElement>(null);
  useEffect(() => first.current?.focus(), []);

  const save = (e: FormEvent) => {
    e.preventDefault();
    if (!title.trim()) {
      setErr("Give the issue a title.");
      first.current?.focus();
      return;
    }
    p.onSave({ title, description, criteria: parseCriteria(criteria, p.issue.criteria) });
  };
  return (
    <form onSubmit={save} noValidate data-begun={begun(p.draft || title !== stored.title || description !== stored.description || criteria !== stored.criteria)}>
      <div className="field">
        <label htmlFor="e-title">Title</label>
        <input ref={first} id="e-title" className="input" value={title} onChange={(e) => (setTitle(e.target.value), setErr(""))} maxLength={255} aria-invalid={err ? true : undefined} aria-describedby={err ? "e-title-err" : undefined} />
        {err && (
          <p id="e-title-err" className="err" role="alert">
            <StopIcon />
            {err}
          </p>
        )}
      </div>
      <div className="field">
        <label htmlFor="e-desc">Description</label>
        <textarea id="e-desc" className="textarea" rows={6} value={description} onChange={(e) => setDescription(e.target.value)} />
      </div>
      <div className="field">
        <label htmlFor="e-crit">Acceptance criteria</label>
        <span id="e-crit-help" className="help">
          One per line. Criteria that keep their words keep their ticks.
        </span>
        <textarea id="e-crit" className="textarea" rows={4} value={criteria} onChange={(e) => setCriteria(e.target.value)} aria-describedby="e-crit-help" />
      </div>
      <div className="actions">
        <button type="submit" className="go">
          Save the text
        </button>
        <button type="button" className="lnk" onClick={p.onBack}>
          Go back
        </button>
      </div>
    </form>
  );
}

function CommentForm({ onComment }: { onComment: (text: string, whenRefused: () => void) => void }) {
  const [text, setText] = useState("");
  const [err, setErr] = useState("");
  return (
    <form
      noValidate
      data-begun={begun(text)}
      onSubmit={(e) => {
        e.preventDefault();
        if (!text.trim()) {
          setErr("Write a comment first.");
          return;
        }
        // Refused, it comes back, unless something else is typed by then.
        onComment(text, () => setText((now) => now || text));
        setText("");
      }}
    >
      <div className="field" style={{ marginTop: 8 }}>
        <label htmlFor="comment">Add a comment</label>
        <textarea id="comment" className="textarea" rows={2} value={text} onChange={(e) => (setText(e.target.value), setErr(""))} aria-invalid={err ? true : undefined} aria-describedby={err ? "comment-err" : undefined} />
        {err && (
          <p id="comment-err" className="err" role="alert">
            <StopIcon />
            {err}
          </p>
        )}
      </div>
      <div className="actions" style={{ marginTop: 10 }}>
        <button type="submit" className="alt">
          Comment
        </button>
      </div>
    </form>
  );
}

// How long the agent's claim has left: the words over a thin bar. The words
// carry it; the bar is the same fact drawn, and is hidden from a screen
// reader. It is not a live region: a countdown read aloud each minute would
// talk over everything else.
function ClaimMeter({ expiresAt }: { expiresAt: string }) {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    setNow(new Date());
    const tick = setInterval(() => setNow(new Date()), 15000);
    return () => clearInterval(tick);
  }, [expiresAt]);
  const left = claimLeft(expiresAt, now);
  return (
    <span className="claim-meter">
      <span className="left">{left.text}</span>
      <span className="bar" aria-hidden="true">
        <span style={{ width: `${Math.round(left.share * 100)}%` }} />
      </span>
    </span>
  );
}
