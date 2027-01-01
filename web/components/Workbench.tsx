"use client";

import { usePathname } from "next/navigation";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { flushSync } from "react-dom";

import { signOut } from "@/app/actions";
import { anyOf, holdersFor, mayEdit, mayOwn, owners, projectOf, roleOf } from "@/lib/access";
import { ApiError, api, call, messageOf } from "@/lib/client";
import { placeRow, rowOf } from "@/lib/list";
import { type Waiting, inboxFault, nextLabel, splitWaiting, waitingItems, waitingPrompt } from "@/lib/proposals";
import type { Boot, Inbox, Issue, IssueRow, Project, Proposal, Section, Status, Verdict } from "@/lib/types";

import { BackIcon, StopIcon, holdsText, useGo, useNow } from "./bits";
import { ChangePane } from "./ChangePane";
import { ImportPane } from "./ImportPane";
import { IssueList } from "./IssueList";
import { IssuePane, type Patch } from "./IssuePane";
import { NewIssuePane } from "./NewIssuePane";
import { ProjectSwitcher } from "./ProjectSwitcher";
import { WaitingPane } from "./WaitingPane";

type Pane = { kind: "none" } | { kind: "issue"; key: string } | { kind: "change"; id: string } | { kind: "new" } | { kind: "import" };

function paneOf(pathname: string, base: string): Pane {
  const rest = pathname.toLowerCase().startsWith(base.toLowerCase()) ? pathname.slice(base.length).replace(/^\/+|\/+$/g, "") : "";
  if (rest === "new") return { kind: "new" };
  if (rest === "import") return { kind: "import" };
  if (/^change\/chg_[A-Za-z0-9_-]{8,40}$/.test(rest)) return { kind: "change", id: rest.slice(7) };
  if (/^[A-Za-z][A-Za-z0-9]{1,9}-[1-9][0-9]{0,8}$/.test(rest)) return { kind: "issue", key: rest.toUpperCase() };
  return { kind: "none" };
}

// What was taken from the reader while they were writing, and what to do
// about it once they have read that.
interface Lost {
  why: string;
  goOn: () => void;
}

interface Props {
  boot: Boot;
  project: Project;
  sections: Section[];
  asked: IssueRow[]; // every issue whose agent waits on an answer, on any page
  issue: Issue | null;
  missing: string | null; // an issue key in the address that does not exist
  inbox: Inbox; // what agents proposed and nobody has decided
}

// The whole working surface: a list of work and the open item beside it.
// Under 760px wide there is one pane at a time.
export function Workbench({ boot: firstBoot, project, sections: firstSections, asked: firstAsked, issue: firstIssue, missing, inbox: firstInbox }: Props) {
  const [boot, setBoot] = useState(firstBoot);
  const slug = boot.workspace.slug;
  const base = `/w/${slug}/${project.key}`;
  const apiWs = `/workspaces/${encodeURIComponent(slug)}`;
  const apiIssues = `${apiWs}/projects/${project.key}/issues`;
  const pathname = usePathname();
  const pane = paneOf(pathname, base);
  const paneId = pane.kind === "issue" ? pane.key : pane.kind === "change" ? pane.id : pane.kind;
  const apiInbox = `/api/a/${encodeURIComponent(slug)}/proposals`;
  const now = useNow();

  const [sections, setSections] = useState(firstSections);
  const [asked, setAsked] = useState(firstAsked);
  const [query, setQuery] = useState("");
  const [issues, setIssues] = useState<Record<string, Issue>>(firstIssue ? { [firstIssue.key]: firstIssue } : {});
  const [gone, setGone] = useState<Record<string, true>>(missing ? { [missing]: true } : {});
  const [fault, setFault] = useState<{ key: string; message: string } | null>(null);
  const [listFault, setListFault] = useState("");
  const [unfold, setUnfold] = useState<Partial<Record<Status, boolean>>>({});
  const [said, setSaid] = useState("");
  const [lost, setLost] = useState<Lost | null>(null);
  const [inbox, setInbox] = useState(firstInbox);
  const [inboxLoaded, setInboxLoaded] = useState(true);
  // Changes decided on this screen stay readable after they leave the inbox.
  const [decided, setDecided] = useState<Record<string, { proposal: Proposal; verdict: Verdict }>>({});

  const members = useMemo(() => new Map(boot.members.map((m) => [m.id, m])), [boot.members]);
  // Agents that are here and can open this project.
  const hasAgents = boot.members.some((m) => m.kind === "agent" && !m.ended && (m.projects ?? []).includes(project.key));
  const edits = mayEdit(boot.me);
  const askAnOwner = `${anyOf(owners(boot.members)) || "An owner"} can change your role.`;

  // What the server last told us about each issue, apart from anything the
  // screen is showing ahead of it.
  const saved = useRef<Record<string, Issue>>(firstIssue ? { [firstIssue.key]: firstIssue } : {});
  const shown = useRef(issues);
  shown.current = issues;
  const queryRef = useRef(query);
  queryRef.current = query;
  const queues = useRef<Record<string, Promise<void>>>({});
  const waiting = useRef<Record<string, number>>({});
  const extra = useRef<Partial<Record<Status, number>>>({});

  const show = useCallback((issue: Issue, isNew = false) => {
    shown.current = { ...shown.current, [issue.key]: issue };
    setIssues((m) => ({ ...m, [issue.key]: issue }));
    setSections((s) => placeRow(s, rowOf(issue), { showNew: isNew && !queryRef.current.trim() }));
    setAsked((rows) => rows.map((r) => (r.key === issue.key ? rowOf(issue) : r)));
  }, []);

  // The list, and any further pages someone asked for with "Show more".
  const listSeq = useRef(0);
  const loadList = useCallback(
    async (q: string) => {
      const seq = ++listSeq.current;
      const search = q.trim() ? `&q=${encodeURIComponent(q.trim())}` : "";
      try {
        const data = await api<{ sections: Section[]; waiting?: IssueRow[] }>("GET", `${apiIssues}?${search.slice(1)}`);
        const next = data.sections;
        for (const sec of next) {
          let want = Math.min(extra.current[sec.status] ?? 0, sec.total - sec.issues.length);
          while (want > 0) {
            const page = await api<{ sections: Section[] }>("GET", `${apiIssues}?status=${sec.status}&offset=${sec.issues.length}&limit=${Math.min(want, 200)}${search}`);
            const rows = page.sections[0]?.issues ?? [];
            if (rows.length === 0) break;
            sec.issues = [...sec.issues, ...rows];
            want -= rows.length;
          }
        }
        if (seq !== listSeq.current) return;
        setSections(next);
        setAsked(data.waiting ?? []);
        setListFault("");
      } catch (e) {
        if (seq === listSeq.current) setListFault(messageOf(e));
      }
    },
    [apiIssues],
  );

  // lose is for what takes a form away: a role that no longer writes, a
  // project that closed, a sign-in that ended. If a form holds something, it
  // stays, with why it cannot be saved over it, until its writer goes on.
  const lose = useCallback((why: string, goOn: () => void) => {
    if (holdsText()) setLost((was) => (was?.why === why ? { ...was, goOn } : { why, goOn }));
    else goOn();
  }, []);
  const signedOut = useCallback(() => lose("You are signed out", () => window.location.assign("/sign-in")), [lose]);

  // Who is here and what the reader may do. An owner may have changed either
  // since the page was opened. Somebody who can no longer open this project
  // is taken to what they can.
  const bootSeq = useRef(0);
  const bootShown = useRef(boot);
  bootShown.current = boot;
  const loadBoot = useCallback(async () => {
    const seq = ++bootSeq.current;
    const home = () => window.location.assign("/");
    try {
      const got = await api<Boot>("GET", apiWs);
      if (seq !== bootSeq.current) return;
      if (!got.projects.some((x) => x.key === project.key)) return lose("You can no longer open this project", home);
      const take = () => {
        setLost(null);
        setBoot((was) => (JSON.stringify(was) === JSON.stringify(got) ? was : got));
      };
      if (mayEdit(bootShown.current.me) && !mayEdit(got.me)) return lose(`Your role is now ${roleOf(got.me)}`, take);
      take();
    } catch (e) {
      if (seq !== bootSeq.current) return;
      if (e instanceof ApiError && e.status === 401) signedOut();
      else if (e instanceof ApiError && (e.status === 403 || e.status === 404)) lose("Your access to this workspace has ended", home);
      // Otherwise what is shown stays. The list says when nothing answers.
    }
  }, [apiWs, lose, project.key, signedOut]);

  // What agents proposed. A failure is said in the list; it never reads as
  // "nothing needs you".
  const loadInbox = useCallback(async () => {
    try {
      const got = await call<Inbox>("GET", apiInbox);
      // An inbox that could not be read says nothing about what waits: what
      // was last read stays on the screen, under the reason it is not fresh.
      setInbox((was) => (got.fault ? { ...was, fault: got.fault } : got));
    } catch (e) {
      if (e instanceof ApiError && e.status === 401) return signedOut();
      setInbox((was) => ({ ...was, fault: messageOf(e) }));
    } finally {
      setInboxLoaded(true);
    }
  }, [apiInbox, signedOut]);

  const loadIssue = useCallback(
    async (key: string) => {
      try {
        const issue = await api<Issue>("GET", `${apiWs}/issues/${key}`);
        saved.current[key] = issue;
        // An edit in flight is ahead of this answer; let it land first.
        if (!waiting.current[key]) show(issue);
        setGone((g) => {
          if (!g[key]) return g;
          const { [key]: _, ...rest } = g;
          return rest;
        });
      } catch (e) {
        // It was here and somebody is writing on it: loadBoot says why.
        if (e instanceof ApiError && e.status === 404 && saved.current[key] && holdsText()) void loadBoot();
        else if (e instanceof ApiError && e.status === 404) setGone((g) => ({ ...g, [key]: true }));
        else if (e instanceof ApiError && e.status === 401) signedOut();
        else setFault({ key, message: messageOf(e) });
      }
    },
    [apiWs, loadBoot, show, signedOut],
  );

  // Open issue: fetch it when the address changes, except on first paint,
  // when the server already sent it.
  const firstPaint = useRef(true);
  useEffect(() => {
    if (pane.kind === "issue" && !(firstPaint.current && (saved.current[pane.key] || missing === pane.key))) void loadIssue(pane.key);
    // A change opens with the issue it is about beside it, for context.
    if (pane.kind === "change") {
      const about = inbox.proposals.find((x) => x.id === pane.id)?.issue;
      if (about && !saved.current[about]) void loadIssue(about);
      if (!firstPaint.current && !inbox.proposals.some((x) => x.id === pane.id) && !decided[pane.id]) {
        setInboxLoaded(false);
        void loadInbox();
      }
    }
    firstPaint.current = false;
    setFault(null);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [paneId]);

  // Find: ask the server shortly after the last keystroke.
  const firstQuery = useRef(true);
  useEffect(() => {
    if (firstQuery.current) {
      firstQuery.current = false;
      return;
    }
    const t = setTimeout(() => void loadList(query), 120);
    return () => clearTimeout(t);
  }, [query, loadList]);

  // Other people change things too: look again every half minute, and
  // whenever the tab comes back into view.
  useEffect(() => {
    const refresh = () => {
      if (document.visibilityState !== "visible") return;
      void loadBoot();
      void loadList(queryRef.current);
      void loadInbox();
      const open = paneOf(window.location.pathname, base);
      if (open.kind === "issue" && !waiting.current[open.key]) void loadIssue(open.key);
    };
    const tick = setInterval(refresh, 30_000);
    document.addEventListener("visibilitychange", refresh);
    return () => {
      clearInterval(tick);
      document.removeEventListener("visibilitychange", refresh);
    };
  }, [base, loadBoot, loadInbox, loadIssue, loadList]);

  const go = useGo();
  const openIssue = useCallback((key: string) => go(`${base}/${key}`, "#pane-head"), [base, go]);
  const openChange = useCallback((id: string) => go(`${base}/change/${id}`, "#pane-head"), [base, go]);
  const backToList = useCallback(() => {
    const open = paneOf(window.location.pathname, base);
    go(base, open.kind === "issue" ? `[data-key="${open.key}"]` : open.kind === "change" ? `[data-item="${open.id}"]` : ".list .row");
  }, [base, go]);

  const open = pane.kind === "issue" ? issues[pane.key] : undefined;
  useEffect(() => {
    const what = pane.kind === "issue" ? `${pane.key}${open ? ` ${open.title}` : ""} · ` : pane.kind === "change" ? "A change to decide · " : pane.kind === "new" ? "Write an issue · " : pane.kind === "import" ? "Import from Jira · " : "";
    document.title = `${what}${project.name} · Zentik`;
  }, [pane.kind, paneId, open?.title, project.name]); // eslint-disable-line react-hooks/exhaustive-deps

  // change shows the result at once, then saves it. Changes to one issue are
  // sent one after another, each built on the version the last one returned.
  const change = useCallback(
    (key: string, ahead: (i: Issue) => Issue, send: (latest: Issue) => Promise<Issue>, words: string, whenSaved?: (failed: string | null) => void, whenRefused?: () => void) => {
      const current = shown.current[key];
      if (!current) return whenSaved?.("This issue is not loaded yet. Try again in a moment.");
      show(ahead(current));
      setFault(null);
      // What only the server can make true is said once it has: whenSaved
      // marks those. Everything else is said at once, and unsaid on failure.
      setSaid(whenSaved ? "" : words);
      waiting.current[key] = (waiting.current[key] ?? 0) + 1;
      queues.current[key] = (queues.current[key] ?? Promise.resolve()).then(async () => {
        try {
          saved.current[key] = await send(saved.current[key] ?? current);
          if (whenSaved) {
            setSaid(words);
            whenSaved(null);
          }
        } catch (e) {
          // What was typed is given back first, so that nothing below takes
          // the page away from under it.
          if (whenRefused) flushSync(whenRefused);
          if (e instanceof ApiError && e.status === 401) return signedOut();
          // Refused for what they may do, or can see: read again what that is.
          if (e instanceof ApiError && (e.status === 403 || e.status === 404)) void loadBoot();
          setFault({ key, message: messageOf(e) });
          setSaid("");
          whenSaved?.(messageOf(e));
          // Put back what is really stored.
          try {
            saved.current[key] = await api<Issue>("GET", `${apiWs}/issues/${key}`);
          } catch {
            /* the message above already says nothing was saved */
          }
        } finally {
          waiting.current[key] = (waiting.current[key] ?? 1) - 1;
          if (!waiting.current[key] && saved.current[key]) show(saved.current[key]!);
          void loadList(queryRef.current);
        }
      });
    },
    [apiWs, loadBoot, loadList, show, signedOut],
  );

  const patch = (key: string) => (fields: Patch, words: string, whenRefused?: () => void) =>
    change(
      key,
      (i) => ({ ...i, ...fields, status_changed_at: fields.status && fields.status !== i.status ? new Date().toISOString() : i.status_changed_at }),
      (latest) => api<Issue>("PATCH", `${apiWs}/issues/${key}`, { version: latest.version, ...fields }),
      words,
      undefined,
      whenRefused,
    );

  const comment = (key: string) => (text: string, whenRefused: () => void) =>
    change(
      key,
      (i) => ({ ...i, history: [...i.history, { type: "comment", id: `pending-${i.history.length}`, actor_id: boot.me.id, text: text.trim(), at: new Date().toISOString() }] }),
      () => api<Issue>("POST", `${apiWs}/issues/${key}/comments`, { text }),
      "Comment added.",
      undefined,
      whenRefused,
    );

  // Blockers need the server's answer (it knows the other issue's title and
  // whether the link would close a loop), so they are not shown ahead. They
  // wait their turn behind earlier changes to the same issue, so the history
  // keeps the order the person worked in.
  const blocker = (key: string, method: "PUT" | "DELETE") => (other: string) => {
    waiting.current[key] = (waiting.current[key] ?? 0) + 1;
    const sent = (queues.current[key] ?? Promise.resolve()).then(async () => {
      try {
        saved.current[key] = await api<Issue>(method, `${apiWs}/issues/${key}/blockers/${other}`);
        setSaid(method === "PUT" ? `Now blocked by ${other}.` : `No longer waiting on ${other}.`);
        return null;
      } catch (e) {
        if (e instanceof ApiError && e.status === 404) return `There is no issue ${other} that you can open. Check the key.`;
        return messageOf(e);
      } finally {
        waiting.current[key] = (waiting.current[key] ?? 1) - 1;
        if (!waiting.current[key] && saved.current[key]) show(saved.current[key]!);
        void loadList(queryRef.current);
      }
    });
    queues.current[key] = sent.then(() => undefined);
    return sent;
  };

  // Take it back: the screen shows it at once, and says the claim has ended
  // only when the tracker has ended it.
  const takeBack = (key: string) => () =>
    change(
      key,
      (i) => ({ ...i, claimed_by: null, waiting: false, claim: null, status: i.status === "in_progress" ? "ready" : i.status }),
      () => api<Issue>("DELETE", `${apiWs}/issues/${key}/claim`),
      "Taken back. The agent's claim has ended.",
      () => undefined,
    );

  // An answer is shown at once. Whether it was recorded is the tracker's to
  // say: the promise gives null when it was, and the reason when it was not.
  const answer = (key: string) => (text: string) =>
    new Promise<string | null>((resolve) =>
      change(
        key,
      (i) => ({
        ...i,
        waiting: false,
        claim: i.claim ? { ...i.claim, question: null, asked_at: null } : i.claim,
        history: [...i.history, { type: "event", id: `pending-${i.history.length}`, actor_id: boot.me.id, kind: "answered", changes: [{ field: "answer", old: null, new: text.trim() }], at: new Date().toISOString() }],
      }),
        () => api<Issue>("POST", `${apiWs}/issues/${key}/answer`, { text }),
        "", // the result is on the screen, as a status of its own
        resolve,
      ),
    );

  // A decision came back from the server. The change leaves the queue at
  // once; the list and the issue it touched are read again.
  const onDecided = (proposal: Proposal, verdict: Verdict) => {
    setDecided((d) => ({ ...d, [proposal.id]: { proposal, verdict } }));
    setInbox((was) => ({ ...was, proposals: was.proposals.filter((x) => x.id !== proposal.id) }));
    setSaid(""); // the result is on the screen, as a status of its own
    void loadInbox();
    void loadList(queryRef.current);
    const touched = verdict.issue ?? proposal.issue;
    if (touched && (saved.current[touched] || verdict.status === "applied")) void loadIssue(touched);
  };

  const tellers = useMemo(() => ({ me: boot.me.id, members }), [boot.me.id, members]);
  const { mine: waitingNow, approvers: forApprover } = useMemo(
    () => splitWaiting(waitingItems(inbox.proposals, sections.flatMap((s) => s.issues), asked), inbox.may_decide, edits),
    [inbox.proposals, inbox.may_decide, sections, asked, edits],
  );
  const pending = useMemo(() => {
    const by = new Map<string, Proposal[]>();
    for (const x of inbox.proposals) if (x.issue) by.set(x.issue, [...(by.get(x.issue) ?? []), x]);
    return by;
  }, [inbox.proposals]);
  // After a decision, the next waiting item is offered; on a narrow screen
  // with nothing left, the way back to the list is.
  const agentName = (id: string) => members.get(id)?.name ?? "an agent";
  const openWaiting = (w: Waiting) => (w.kind === "change" ? openChange(w.id) : openIssue(w.id));
  const nextAfter = (id: string) => {
    const nx = waitingNow.find((w) => w.id !== id);
    if (nx) return { label: nextLabel(nx, agentName), go: () => openWaiting(nx) };
    return { label: "Back to the list", go: backToList };
  };
  const prompt = waitingPrompt(waitingNow, agentName, { project: project.key, unread: inboxFault(inbox, hasAgents) !== "" });

  const more = (status: Status) => {
    extra.current[status] = (extra.current[status] ?? 0) + 100;
    void loadList(queryRef.current);
  };

  // The keyboard goes to the reason, once. Leaving the form for something
  // else is going on.
  useEffect(() => {
    if (lost?.why) document.getElementById("lost")?.focus();
  }, [lost?.why]);
  useEffect(() => lost?.goOn(), [paneId]); // eslint-disable-line react-hooks/exhaustive-deps

  const total = sections.reduce((n, s) => n + s.total, 0);
  const selected = pane.kind === "issue" ? pane.key : null;
  const row: IssueRow | null = selected ? sections.flatMap((s) => s.issues).find((i) => i.key === selected) ?? null : null;

  return (
    <div
      className="wb"
      data-open={pane.kind !== "none"}
      onKeyDown={(e) => {
        // Escape leaves the open item for the list, unless it is closing
        // something of its own, such as an open select.
        if (e.key === "Escape" && pane.kind !== "none" && !e.defaultPrevented && (e.target as HTMLElement).closest(".detail")) backToList();
      }}
    >
      <header className="hd">
        <button type="button" className="back" aria-label="Back to the list" onClick={backToList}>
          <BackIcon />
        </button>
        <ProjectSwitcher slug={slug} current={project} projects={boot.projects} mayAdd={mayOwn(boot.me)} />
        <div className="tools">
          {edits && !lost && (
            <a
              className="alt small"
              href={`${base}/new`}
              onClick={(e) => {
                if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
                e.preventDefault();
                go(`${base}/new`, "#n-title");
              }}
            >
              Write an issue
            </a>
          )}
          <label className="find">
            Find
            <input type="search" name="find" autoComplete="off" spellCheck={false} value={query} onChange={(e) => setQuery(e.target.value)} placeholder="refund, 146, Ana…" />
          </label>
        </div>
      </header>

      <div className="panes">
        <IssueList
          base={base}
          sections={sections}
          query={query}
          selected={selected}
          members={members}
          hasAgents={hasAgents}
          now={now}
          waiting={waitingNow}
          forApprover={forApprover}
          someoneAsked={!edits && [...asked, ...sections.flatMap((s) => s.issues)].some((r) => r.waiting)}
          inboxFault={inboxFault(inbox, hasAgents)}
          pending={pending}
          tellers={tellers}
          selectedChange={pane.kind === "change" ? pane.id : null}
          onPickChange={openChange}
          unfold={unfold}
          onToggle={(status, isOpen) => setUnfold((u) => ({ ...u, [status]: isOpen }))}
          onPick={openIssue}
          onMore={more}
          fault={listFault}
          foot={
            <div className="list-foot">
              {edits && !lost && (
                <a
                  className="lnk"
                  href={`${base}/import`}
                  onClick={(e) => {
                    if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
                    e.preventDefault();
                    go(`${base}/import`, "#pane-head");
                  }}
                >
                  Import from Jira
                </a>
              )}
              {mayOwn(boot.me) && (
                <a className="lnk" href={`/w/${slug}/people?from=${project.key}`}>
                  People
                </a>
              )}
              <span>
                Signed in as {boot.me.name.replace(/\.$/, "")}.{!edits && " You can read this project and not change it."}
              </span>
              <form action={signOut}>
                <button type="submit" className="lnk">
                  Sign out
                </button>
              </form>
            </div>
          }
        />

        <main className="detail" aria-labelledby="pane-head">
          {lost && (
            <section className="lost" aria-labelledby="lost">
              <h2 id="lost" className="sect" tabIndex={-1}>
                <StopIcon />
                {lost.why}
              </h2>
              <p className="prose">So this cannot be saved. What you wrote is still here. Copy it if you want to keep it, then go on.</p>
              <div className="actions">
                <button
                  type="button"
                  className="go"
                  onClick={() => {
                    lost.goOn();
                    requestAnimationFrame(() => document.getElementById("pane-head")?.focus());
                  }}
                >
                  Go on without it
                </button>
              </div>
            </section>
          )}
          {pane.kind === "issue" && (
            <IssuePane
              issue={issues[pane.key] ?? null}
              row={row}
              issueKey={pane.key}
              gone={!!gone[pane.key]}
              me={boot.me}
              members={members}
              edits={edits}
              people={holdersFor(boot.members, projectOf(pane.key))}
              hasAgents={hasAgents}
              now={now}
              fault={fault?.key === pane.key ? fault.message : ""}
              onOpen={openIssue}
              onPatch={patch(pane.key)}
              onBlock={blocker(pane.key, "PUT")}
              onUnblock={blocker(pane.key, "DELETE")}
              onComment={comment(pane.key)}
              pending={pending.get(pane.key) ?? []}
              onReview={openChange}
              onTakeBack={takeBack(pane.key)}
              onAnswer={answer(pane.key)}
              next={nextAfter(pane.key)}
            />
          )}
          {pane.kind === "change" && (
            <ChangePane
              changeId={pane.id}
              proposal={inbox.proposals.find((x) => x.id === pane.id) ?? decided[pane.id]?.proposal ?? null}
              loading={!inboxLoaded}
              mayDecide={inbox.may_decide}
              decided={decided[pane.id]?.verdict ?? null}
              about={issues[(inbox.proposals.find((x) => x.id === pane.id) ?? decided[pane.id]?.proposal)?.issue ?? ""] ?? null}
              tellers={tellers}
              now={now}
              api={apiInbox}
              next={nextAfter(pane.id)}
              onDecided={onDecided}
              onRefused={() => {
                void loadBoot();
                void loadInbox();
                void loadList(queryRef.current);
              }}
              onOpen={openIssue}
              onBack={backToList}
            />
          )}
          {(pane.kind === "new" || pane.kind === "import") && !edits && (
            <>
              <h2 id="pane-head" className="head" tabIndex={-1}>
                You can read this project and not change it
              </h2>
              <p className="sub">{pane.kind === "new" ? "Writing an issue" : "Importing issues"} takes the Member role. {askAnOwner}</p>
              <div className="actions">
                <button type="button" className="alt" onClick={backToList}>
                  Back to the list
                </button>
              </div>
            </>
          )}
          {pane.kind === "new" && edits && (
            <NewIssuePane
              apiPath={apiIssues}
              hasAgents={hasAgents}
              onBack={backToList}
              onCreated={(issue) => {
                saved.current[issue.key] = issue;
                show(issue, true);
                setSaid(`${issue.key} was added.`);
                openIssue(issue.key);
              }}
            />
          )}
          {pane.kind === "import" && edits && (
            <ImportPane apiPath={`${apiWs}/projects/${project.key}/imports/jira-csv`} projectName={project.name} onImported={() => void loadList(queryRef.current)} onOpen={openIssue} onBack={backToList} />
          )}
          {pane.kind === "none" &&
            (prompt ? (
              <WaitingPane prompt={prompt} hasIssues={total > 0} onOpen={() => openWaiting(waitingNow[0]!)} />
            ) : total === 0 && !query.trim() ? (
              <>
                <h2 id="pane-head" className="head" tabIndex={-1}>
                  No issues yet
                </h2>
                <p className="sub">{edits ? "Write the first one, or bring your issues over from Jira." : "The ones your team writes will be listed here."}</p>
                {edits && (
                  <div className="actions">
                    <button type="button" className="go" onClick={() => go(`${base}/new`, "#n-title")}>
                      Write an issue
                    </button>
                    <button type="button" className="lnk" onClick={() => go(`${base}/import`, "#pane-head")}>
                      Import from Jira
                    </button>
                  </div>
                )}
              </>
            ) : (
              <>
                <h2 id="pane-head" className="head" tabIndex={-1}>
                  No issue is open
                </h2>
                <p className="sub">Choose one from the list to read it here.</p>
              </>
            ))}
        </main>
      </div>

      {/* Says the result of an action to people who cannot see it land. */}
      <p className="sr" role="status" aria-live="polite">
        {said}
      </p>
    </div>
  );
}
