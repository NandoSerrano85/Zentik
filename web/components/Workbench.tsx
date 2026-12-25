"use client";

import { usePathname } from "next/navigation";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import { signOut } from "@/app/actions";
import { ApiError, api, messageOf } from "@/lib/client";
import { placeRow, rowOf } from "@/lib/list";
import type { Boot, Issue, IssueRow, Project, Section, Status } from "@/lib/types";

import { BackIcon, useNow } from "./bits";
import { ImportPane } from "./ImportPane";
import { IssueList } from "./IssueList";
import { IssuePane, type Patch } from "./IssuePane";
import { NewIssuePane } from "./NewIssuePane";

type Pane = { kind: "none" } | { kind: "issue"; key: string } | { kind: "new" } | { kind: "import" };

function paneOf(pathname: string, base: string): Pane {
  const rest = pathname.toLowerCase().startsWith(base.toLowerCase()) ? pathname.slice(base.length).replace(/^\/+|\/+$/g, "") : "";
  if (rest === "new") return { kind: "new" };
  if (rest === "import") return { kind: "import" };
  if (/^[A-Za-z][A-Za-z0-9]{1,9}-[1-9][0-9]{0,8}$/.test(rest)) return { kind: "issue", key: rest.toUpperCase() };
  return { kind: "none" };
}

interface Props {
  boot: Boot;
  project: Project;
  sections: Section[];
  issue: Issue | null;
  missing: string | null; // an issue key in the address that does not exist
}

// The whole working surface: a list of work and the open item beside it.
// Under 760px wide there is one pane at a time.
export function Workbench({ boot, project, sections: firstSections, issue: firstIssue, missing }: Props) {
  const slug = boot.workspace.slug;
  const base = `/w/${slug}/${project.key}`;
  const apiWs = `/workspaces/${encodeURIComponent(slug)}`;
  const apiIssues = `${apiWs}/projects/${project.key}/issues`;
  const pathname = usePathname();
  const pane = paneOf(pathname, base);
  const paneId = pane.kind === "issue" ? pane.key : pane.kind;
  const now = useNow();

  const [sections, setSections] = useState(firstSections);
  const [query, setQuery] = useState("");
  const [issues, setIssues] = useState<Record<string, Issue>>(firstIssue ? { [firstIssue.key]: firstIssue } : {});
  const [gone, setGone] = useState<Record<string, true>>(missing ? { [missing]: true } : {});
  const [fault, setFault] = useState<{ key: string; message: string } | null>(null);
  const [listFault, setListFault] = useState("");
  const [unfold, setUnfold] = useState<Partial<Record<Status, boolean>>>({});
  const [said, setSaid] = useState("");

  const members = useMemo(() => new Map(boot.members.map((m) => [m.id, m])), [boot.members]);
  const hasAgents = boot.members.some((m) => m.kind === "agent");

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
  }, []);

  // The list, and any further pages someone asked for with "Show more".
  const listSeq = useRef(0);
  const loadList = useCallback(
    async (q: string) => {
      const seq = ++listSeq.current;
      const search = q.trim() ? `&q=${encodeURIComponent(q.trim())}` : "";
      try {
        const data = await api<{ sections: Section[] }>("GET", `${apiIssues}?${search.slice(1)}`);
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
        setListFault("");
      } catch (e) {
        if (seq === listSeq.current) setListFault(messageOf(e));
      }
    },
    [apiIssues],
  );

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
        if (e instanceof ApiError && e.status === 404) setGone((g) => ({ ...g, [key]: true }));
        else if (e instanceof ApiError && e.status === 401) window.location.assign("/sign-in");
        else setFault({ key, message: messageOf(e) });
      }
    },
    [apiWs, show],
  );

  // Open issue: fetch it when the address changes, except on first paint,
  // when the server already sent it.
  const firstPaint = useRef(true);
  useEffect(() => {
    if (pane.kind === "issue" && !(firstPaint.current && (saved.current[pane.key] || missing === pane.key))) void loadIssue(pane.key);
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
      void loadList(queryRef.current);
      const open = paneOf(window.location.pathname, base);
      if (open.kind === "issue" && !waiting.current[open.key]) void loadIssue(open.key);
    };
    const tick = setInterval(refresh, 30_000);
    document.addEventListener("visibilitychange", refresh);
    return () => {
      clearInterval(tick);
      document.removeEventListener("visibilitychange", refresh);
    };
  }, [base, loadIssue, loadList]);

  // Moving between panes. The address changes at once; nothing is fetched
  // before the pane shows.
  const focusAfter = useRef<{ path: string; focus: string } | null>(null);
  const go = useCallback((path: string, focus: string) => {
    focusAfter.current = { path, focus };
    window.history.pushState(null, "", path);
  }, []);
  const openIssue = useCallback((key: string) => go(`${base}/${key}`, "#pane-head"), [base, go]);
  const backToList = useCallback(() => {
    const open = paneOf(window.location.pathname, base);
    go(base, open.kind === "issue" ? `[data-key="${open.key}"]` : ".list .row");
  }, [base, go]);

  // The keyboard follows the pane, once the pane asked for is the one on
  // screen. Any other change of address leaves the request waiting.
  useEffect(() => {
    const want = focusAfter.current;
    if (!want || want.path !== pathname) return;
    focusAfter.current = null;
    (document.querySelector<HTMLElement>(want.focus) ?? document.querySelector<HTMLElement>(".list .row"))?.focus();
  }, [pathname]);

  const open = pane.kind === "issue" ? issues[pane.key] : undefined;
  useEffect(() => {
    const what = pane.kind === "issue" ? `${pane.key}${open ? ` ${open.title}` : ""} · ` : pane.kind === "new" ? "Write an issue · " : pane.kind === "import" ? "Import from Jira · " : "";
    document.title = `${what}${project.name} · Zentik`;
  }, [pane.kind, paneId, open?.title, project.name]); // eslint-disable-line react-hooks/exhaustive-deps

  // change shows the result at once, then saves it. Changes to one issue are
  // sent one after another, each built on the version the last one returned.
  const change = useCallback(
    (key: string, ahead: (i: Issue) => Issue, send: (latest: Issue) => Promise<Issue>, words: string) => {
      const current = shown.current[key];
      if (!current) return;
      show(ahead(current));
      setFault(null);
      setSaid(words);
      waiting.current[key] = (waiting.current[key] ?? 0) + 1;
      queues.current[key] = (queues.current[key] ?? Promise.resolve()).then(async () => {
        try {
          saved.current[key] = await send(saved.current[key] ?? current);
        } catch (e) {
          if (e instanceof ApiError && e.status === 401) return window.location.assign("/sign-in");
          setFault({ key, message: messageOf(e) });
          setSaid("");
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
    [apiWs, loadList, show],
  );

  const patch = (key: string) => (fields: Patch, words: string) =>
    change(
      key,
      (i) => ({ ...i, ...fields, status_changed_at: fields.status && fields.status !== i.status ? new Date().toISOString() : i.status_changed_at }),
      (latest) => api<Issue>("PATCH", `${apiWs}/issues/${key}`, { version: latest.version, ...fields }),
      words,
    );

  const comment = (key: string) => (text: string) =>
    change(
      key,
      (i) => ({ ...i, history: [...i.history, { type: "comment", id: `pending-${i.history.length}`, actor_id: boot.me.id, text: text.trim(), at: new Date().toISOString() }] }),
      () => api<Issue>("POST", `${apiWs}/issues/${key}/comments`, { text }),
      "Comment added.",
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
        if (e instanceof ApiError && e.status === 404) return `There is no issue ${other} in this workspace. Check the key.`;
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

  const more = (status: Status) => {
    extra.current[status] = (extra.current[status] ?? 0) + 100;
    void loadList(queryRef.current);
  };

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
        <h1>{project.name}</h1>
        <div className="tools">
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
          unfold={unfold}
          onToggle={(status, isOpen) => setUnfold((u) => ({ ...u, [status]: isOpen }))}
          onPick={openIssue}
          onMore={more}
          fault={listFault}
          foot={
            <div className="list-foot">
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
              <span>Signed in as {boot.me.name.replace(/\.$/, "")}.</span>
              <form action={signOut}>
                <button type="submit" className="lnk">
                  Sign out
                </button>
              </form>
            </div>
          }
        />

        <main className="detail" aria-labelledby="pane-head">
          {pane.kind === "issue" && (
            <IssuePane
              issue={issues[pane.key] ?? null}
              row={row}
              issueKey={pane.key}
              gone={!!gone[pane.key]}
              me={boot.me}
              members={members}
              hasAgents={hasAgents}
              now={now}
              fault={fault?.key === pane.key ? fault.message : ""}
              onOpen={openIssue}
              onPatch={patch(pane.key)}
              onBlock={blocker(pane.key, "PUT")}
              onUnblock={blocker(pane.key, "DELETE")}
              onComment={comment(pane.key)}
            />
          )}
          {pane.kind === "new" && (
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
          {pane.kind === "import" && (
            <ImportPane apiPath={`${apiWs}/projects/${project.key}/imports/jira-csv`} projectName={project.name} onImported={() => void loadList(queryRef.current)} onOpen={openIssue} onBack={backToList} />
          )}
          {pane.kind === "none" &&
            (total === 0 && !query.trim() ? (
              <>
                <h2 id="pane-head" className="head" tabIndex={-1}>
                  No issues yet
                </h2>
                <p className="sub">Write the first one, or bring your issues over from Jira.</p>
                <div className="actions">
                  <button type="button" className="go" onClick={() => go(`${base}/new`, "#n-title")}>
                    Write an issue
                  </button>
                  <button type="button" className="lnk" onClick={() => go(`${base}/import`, "#pane-head")}>
                    Import from Jira
                  </button>
                </div>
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
