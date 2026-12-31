"use client";

import { usePathname } from "next/navigation";
import { type FormEvent, type MouseEvent, useEffect, useMemo, useRef, useState } from "react";

import { ROLES, ROLE_LABEL, ROLE_SAYS, accessTold, opensPhrase, roleOf } from "@/lib/access";
import { ApiError, api, messageOf } from "@/lib/client";
import { whenPhrase } from "@/lib/format";
import type { Person, Project, Role } from "@/lib/types";

import { BackIcon, ChangeLine, Mark, StopIcon, useGo, useNow, walkRows } from "./bits";

interface Props {
  slug: string;
  me: string; // the reader's member id
  projects: Project[]; // an owner opens every one
  back: Project | null; // the project they came from
  people: Person[];
}

// Who is here and what each may do and open: a list, and the open person
// beside it, on the same two sheets as a project. Nobody is ever removed:
// access ends, and what they wrote keeps their name.
export function PeopleDesk({ slug, me, projects, back, people: first }: Props) {
  const base = `/w/${slug}/people`;
  const apiPeople = `/workspaces/${encodeURIComponent(slug)}/people`;
  const pathname = usePathname();
  const tail = pathname.slice(base.length).replace(/^\/+|\/+$/g, "");
  const [people, setPeople] = useState(first);
  const [said, setSaid] = useState("");
  const now = useNow();
  const go = useGo();
  const tellers = useMemo(() => ({ me, members: new Map(people.map((p) => [p.id, p])) }), [me, people]);
  const open = people.find((p) => p.id === tail);

  const toList = () => go(base, tail && tail !== "new" ? `[data-id="${tail}"]` : ".list .row");
  const show = (id: string) => (e: MouseEvent) => {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) return;
    e.preventDefault();
    setSaid("");
    go(`${base}/${id}`, "#pane-head");
  };

  // Reads everybody again. Somebody who has just stopped being an owner is
  // refused here, and is taken to what they can still open.
  const reload = async () => {
    try {
      setPeople((await api<{ people: Person[] }>("GET", apiPeople)).people);
    } catch (e) {
      if (e instanceof ApiError && e.status === 401) window.location.assign("/sign-in");
      else if (e instanceof ApiError && (e.status === 403 || e.status === 404)) window.location.assign("/");
      // Otherwise what is shown stays. The save itself was answered.
    }
  };

  // Access is shown as changed only once the tracker has changed it. Unlike
  // an issue's fields it is never shown ahead: an owner must not read that
  // somebody is out while they are still in.
  const save = async (method: "POST" | "PATCH", path: string, body: unknown, words: (p: Person) => string): Promise<{ saved: Person } | { failed: string; field: string }> => {
    try {
      const saved = await api<Person>(method, path, body);
      await reload();
      setSaid(words(saved));
      return { saved };
    } catch (e) {
      if (e instanceof ApiError && e.status === 401) window.location.assign("/sign-in");
      if (e instanceof ApiError && e.code === "stale") await reload();
      return { failed: messageOf(e), field: e instanceof ApiError ? e.field : "" };
    }
  };

  const groups = [
    { id: "here", title: "People", list: people.filter((p) => p.kind === "person" && !p.ended_at) },
    { id: "agents", title: "Agents", list: people.filter((p) => p.kind === "agent" && !p.ended_at) },
    { id: "ended", title: "Access ended", list: people.filter((p) => p.ended_at) },
  ].filter((g) => g.list.length > 0);

  useEffect(() => {
    document.title = `${open ? `${open.name} · ` : tail === "new" ? "Add somebody · " : ""}People · Zentik`;
  }, [open, tail]);

  return (
    <div
      className="wb"
      data-open={tail !== ""}
      onKeyDown={(e) => {
        if (e.key === "Escape" && tail && !e.defaultPrevented && (e.target as HTMLElement).closest(".detail")) toList();
      }}
    >
      <header className="hd">
        <button type="button" className="back" aria-label="Back to the list" onClick={toList}>
          <BackIcon />
        </button>
        <h1>People</h1>
        <div className="tools">
          {back && (
            <a className="lnk" href={`/w/${slug}/${back.key}`}>
              Back to {back.name}
            </a>
          )}
          <a
            className="alt small"
            href={`${base}/new`}
            onClick={(e) => {
              if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
              e.preventDefault();
              setSaid("");
              go(`${base}/new`, "#a-name");
            }}
          >
            Add somebody
          </a>
        </div>
      </header>

      <div className="panes">
        <nav className="list" aria-label="People" onKeyDown={walkRows}>
          {groups.map((g) => (
            <section key={g.id} aria-labelledby={`g-${g.id}`}>
              <h2 className="needs theirs" id={`g-${g.id}`}>
                {g.title}
                <span className="count">{g.list.length.toLocaleString("en-GB")}</span>
              </h2>
              {g.list.map((p) => (
                <a key={p.id} className="row pr" href={`${base}/${p.id}`} data-id={p.id} aria-current={p.id === tail ? "true" : undefined} onClick={show(p.id)}>
                  <Mark member={p} />
                  <span className="t">
                    {p.name}
                    {p.id === me && " (you)"}
                  </span>
                  <span className="r">{p.kind === "person" ? roleOf(p) : ""}</span>
                  <span className="s">{p.ended_at ? "" : opensPhrase(p, projects)}</span>
                </a>
              ))}
            </section>
          ))}
        </nav>

        <main className="detail" aria-labelledby="pane-head">
          {tail === "new" ? (
            <AddSomebody
              projects={projects}
              onAdd={(body) => save("POST", apiPeople, body, (p) => `${p.name} was added.`)}
              onAdded={(p) => go(`${base}/${p.id}`, "#pane-head")}
              onBack={toList}
            />
          ) : open ? (
            <OnePerson
              key={open.id}
              person={open}
              isMe={open.id === me}
              projects={projects}
              said={said}
              onChange={(body, words) => save("PATCH", `${apiPeople}/${open.id}`, { version: open.version, ...body }, () => words)}
              history={
                <>
                  {[...open.history].reverse().map((e, k) => {
                    const told = accessTold(e, open, tellers);
                    return (
                      <div key={open.history.length - k} className="entry">
                        <div className="by">
                          <Mark member={tellers.members.get(e.actor_id)} />
                          <span>
                            <b>{told.who}</b>
                            {now && <span className="quiet">, {whenPhrase(new Date(e.at), now)}</span>}
                          </span>
                        </div>
                        {told.lines.length > 0 && (
                          <div className="block past">
                            {told.lines.map((l, n) => (
                              <ChangeLine key={n} line={l} />
                            ))}
                          </div>
                        )}
                      </div>
                    );
                  })}
                  {open.history.length === 0 && <p className="quiet">Nothing has changed since roles came in.</p>}
                </>
              }
            />
          ) : tail ? (
            <>
              <h2 id="pane-head" className="head" tabIndex={-1}>
                There is nobody at this address
              </h2>
              <p className="sub">Choose somebody from the list.</p>
            </>
          ) : (
            <>
              <h2 id="pane-head" className="head" tabIndex={-1}>
                Who can do what
              </h2>
              <p className="sub">Choose somebody from the list to see or change it. Each role can do all that the one before it can.</p>
              <div className="block">
                {ROLES.map((r) => (
                  <div key={r} className="ln">
                    <span className="g" aria-hidden="true" />
                    <span className="lb">{ROLE_LABEL[r]}</span>
                    <span className="val wide">{ROLE_SAYS[r]}</span>
                  </div>
                ))}
              </div>
              <p className="hint">An agent has no role. It works on the one issue it holds, in the projects it can open, and a person decides anything else it proposes.</p>
            </>
          )}
        </main>
      </div>

      <p className="sr" role="status" aria-live="polite">
        {said}
      </p>
    </div>
  );
}

type Result = { saved: Person } | { failed: string; field: string };

interface Access {
  role: Role | "";
  all: boolean | null; // null until chosen: nobody gets everything by omission
  keys: string[];
}

const bodyOf = (a: Access) => ({ ...(a.role ? { role: a.role } : {}), all_projects: a.role === "owner" || a.all === true, ...(a.role !== "owner" && a.all === false ? { projects: a.keys } : {}) });

// What is still missing, before the tracker is asked.
function missing(a: Access, isAgent: boolean): { field: string; failed: string } | null {
  if (!isAgent && !a.role) return { field: "role", failed: "Choose a role." };
  if (a.role === "owner") return null;
  if (a.all === null) return { field: "projects", failed: "Choose every project, or some of them." };
  if (!a.all && a.keys.length === 0) return { field: "projects", failed: "Choose at least one project, or every project." };
  return null;
}

// A role, and which projects. The same fields for adding somebody and for
// changing them.
function AccessFields(p: { value: Access; onChange: (a: Access) => void; projects: Project[]; isAgent: boolean; err: { field: string; failed: string } | null }) {
  const a = p.value;
  const says = (field: string) =>
    p.err?.field === field ? (
      <p id={`${field}-err`} className="err" role="alert">
        <StopIcon />
        {p.err.failed}
      </p>
    ) : null;
  const at = (field: string) => (p.err?.field === field ? { "aria-describedby": `${field}-err` } : {});
  return (
    <>
      {!p.isAgent && (
        <fieldset className="field set" id="role-set" tabIndex={-1} {...at("role")}>
          <legend className="legend">Role</legend>
          {ROLES.map((r) => (
            <label key={r} className="choice">
              <input type="radio" name="role" value={r} checked={a.role === r} onChange={() => p.onChange({ ...a, role: r })} />
              <span>
                {ROLE_LABEL[r]}
                <span className="help">{ROLE_SAYS[r]}</span>
              </span>
            </label>
          ))}
          {says("role")}
        </fieldset>
      )}
      <fieldset className="field set" id="projects-set" tabIndex={-1} {...at("projects")}>
        <legend className="legend">Projects they can open</legend>
        {a.role === "owner" ? (
          <p className="help">Every project. An owner opens them all.</p>
        ) : (
          <>
            <label className="choice">
              <input type="radio" name="all" checked={a.all === true} onChange={() => p.onChange({ ...a, all: true })} />
              <span>Every project, and those made later</span>
            </label>
            <label className="choice">
              <input type="radio" name="all" checked={a.all === false} onChange={() => p.onChange({ ...a, all: false })} />
              <span>Only the ones chosen here</span>
            </label>
            {a.all === false && (
              <div className="under" role="group" aria-label="Choose projects">
                {p.projects.map((x) => (
                  <label key={x.key} className="choice">
                    <input type="checkbox" checked={a.keys.includes(x.key)} onChange={(e) => p.onChange({ ...a, keys: e.target.checked ? [...a.keys, x.key] : a.keys.filter((k) => k !== x.key) })} />
                    <span>
                      {x.name} <span className="key quiet">{x.key}</span>
                    </span>
                  </label>
                ))}
              </div>
            )}
          </>
        )}
        {says("projects")}
      </fieldset>
    </>
  );
}

const FIELDS = ["name", "sign_in", "role", "projects"];

// The keyboard goes to what has to be put right, in the same step as the
// error is shown. A moment later would scroll the form under somebody who has
// already gone on.
function useFocusOnError(err: { field: string } | null) {
  useEffect(() => {
    if (err) document.getElementById({ name: "a-name", sign_in: "a-sign", role: "role-set", projects: "projects-set" }[err.field] ?? "")?.focus();
  }, [err]);
}

function AddSomebody(p: { projects: Project[]; onAdd: (body: unknown) => Promise<Result>; onAdded: (who: Person) => void; onBack: () => void }) {
  const [name, setName] = useState("");
  const [signIn, setSignIn] = useState("");
  const [access, setAccess] = useState<Access>({ role: "", all: null, keys: [] });
  const [err, setErr] = useState<{ field: string; failed: string } | null>(null);
  const [busy, setBusy] = useState(false);
  useFocusOnError(err);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy) return;
    const lacks = !name.trim()
      ? { field: "name", failed: "Give their name, as the team knows them." }
      : !signIn.trim()
        ? { field: "sign_in", failed: "Give their sign-in identifier." }
        : missing(access, false);
    if (lacks) {
      setErr(lacks);
      return;
    }
    setBusy(true);
    setErr(null);
    const got = await p.onAdd({ kind: "person", name: name.trim(), sign_in: signIn.trim(), ...bodyOf(access) });
    setBusy(false);
    if ("saved" in got) return p.onAdded(got.saved);
    setErr(got);
  };
  const line = (field: "name" | "sign_in", id: string, label: string, value: string, set: (v: string) => void, help?: string) => (
    <div className="field">
      <label htmlFor={id}>{label}</label>
      {help && (
        <span id={`${id}-help`} className="help">
          {help}
        </span>
      )}
      <input
        id={id}
        className={field === "sign_in" ? "input key" : "input"}
        value={value}
        onChange={(e) => (set(e.target.value), setErr(null))}
        maxLength={field === "name" ? 80 : 255}
        autoComplete="off"
        spellCheck={false}
        aria-invalid={err?.field === field || undefined}
        aria-describedby={[help ? `${id}-help` : "", err?.field === field ? `${id}-err` : ""].filter(Boolean).join(" ") || undefined}
      />
      {err?.field === field && (
        <p id={`${id}-err`} className="err" role="alert">
          {err.failed}
        </p>
      )}
    </div>
  );
  return (
    <form onSubmit={submit} noValidate>
      <h2 id="pane-head" className="head" tabIndex={-1}>
        Add somebody
      </h2>
      <p className="sub">They need a login with your sign-in provider first. This says what they can do here once they have one.</p>
      {line("name", "a-name", "Name", name, setName)}
      {line("sign_in", "a-sign", "Sign-in identifier", signIn, setSignIn, "Ask them to sign in to Zentik. It shows them this, to send to you.")}
      <AccessFields value={access} onChange={(a) => (setAccess(a), setErr(null))} projects={p.projects} isAgent={false} err={err} />
      {err && !FIELDS.includes(err.field) && (
        <p className="err" role="alert" style={{ marginTop: 14 }}>
          <StopIcon />
          {err.failed}
        </p>
      )}
      <div className="actions">
        <button type="submit" className="go" aria-disabled={busy}>
          {busy ? "Adding them" : access.role ? `Add them as ${access.role === "approver" || access.role === "owner" ? "an" : "a"} ${access.role}` : "Add them"}
        </button>
        <button type="button" className="lnk" onClick={p.onBack}>
          Go back
        </button>
      </div>
    </form>
  );
}

function OnePerson(p: { person: Person; isMe: boolean; projects: Project[]; said: string; onChange: (body: object, words: string) => Promise<Result>; history: React.ReactNode }) {
  const who = p.person;
  const isAgent = who.kind === "agent";
  const [mode, setMode] = useState<"" | "change" | "end">("");
  const [access, setAccess] = useState<Access>({ role: "", all: null, keys: [] });
  const [err, setErr] = useState<{ field: string; failed: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const refocus = useRef("");

  useFocusOnError(err);

  // A form that opens takes the keyboard. After it closes the keyboard is on
  // the result, or where it came from.
  useEffect(() => {
    if (mode) return document.getElementById(mode === "end" ? "end-head" : isAgent ? "projects-set" : "role-set")?.focus();
    if (!refocus.current) return;
    document.getElementById(refocus.current)?.focus();
    refocus.current = "";
  }, [mode, p.said, isAgent]);

  const start = (next: "change" | "end") => {
    setErr(null);
    setAccess({ role: who.role ?? "", all: who.all_projects, keys: who.projects });
    setMode(next);
  };
  const cancel = () => {
    refocus.current = mode === "end" ? "do-end" : "do-change";
    setErr(null);
    setMode("");
  };
  const send = async (body: object, words: string) => {
    if (busy) return;
    setBusy(true);
    setErr(null);
    const got = await p.onChange(body, words);
    setBusy(false);
    if ("saved" in got) {
      refocus.current = "result";
      setMode("");
      return;
    }
    setErr(got);
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    const lacks = missing(access, isAgent);
    if (lacks) {
      setErr(lacks);
      return;
    }
    const { role, ...rest } = bodyOf(access);
    void send(isAgent ? rest : { role, ...rest }, `${p.isMe ? "Your" : `${who.name}\u2019s`} access is changed. It holds from ${p.isMe ? "your" : "their"} next action.`);
  };
  const general = err && !(mode === "change" && ["role", "projects"].includes(err.field)) && (
    <p className="err" role="alert" style={{ marginTop: 14 }}>
      <StopIcon />
      {err.failed}
    </p>
  );

  return (
    <>
      <h2 id="pane-head" className="head" tabIndex={-1}>
        {who.name}
      </h2>
      <p className="sub">
        {isAgent ? "An agent" : "A person"}
        {p.isMe ? ", and this is you" : ""}
        {who.ended_at ? ". Their access has ended. What they wrote stays, with their name." : "."}
      </p>
      <div className="block" role="group" aria-label="Access">
        {!isAgent && (
          <div className="ln">
            <span className="g" aria-hidden="true" />
            <span className="lb">Role</span>
            <span className="val wide">{roleOf(who)}</span>
          </div>
        )}
        <div className="ln">
          <span className="g" aria-hidden="true" />
          <span className="lb">Projects</span>
          <span className="val wide">{opensPhrase(who, p.projects)}</span>
        </div>
        <div className="ln">
          <span className="g" aria-hidden="true" />
          <span className="lb">Sign-in</span>
          <span className="val wide">{who.sign_in ? <span className="key">{who.sign_in}</span> : "None, so they cannot sign in"}</span>
        </div>
      </div>

      {p.said && !mode && (
        <p id="result" className="status-line" tabIndex={-1}>
          {p.said}
        </p>
      )}

      {who.ended_at ? (
        <>
          <div className="actions">
            <button type="button" className="alt" aria-disabled={busy} onClick={() => void send({ ended: false }, `${who.name} has access again.`)}>
              Give access back
            </button>
          </div>
          <p className="hint">As it was: {isAgent ? "" : `${roleOf(who).toLowerCase()}, `}{who.all_projects ? "every project" : opensPhrase(who, p.projects)}.</p>
          {general}
        </>
      ) : mode === "change" ? (
        <form onSubmit={submit} noValidate>
          <AccessFields value={access} onChange={(a) => (setAccess(a), setErr(null))} projects={p.projects} isAgent={isAgent} err={err} />
          {general}
          <div className="actions">
            <button type="submit" className="go" aria-disabled={busy}>
              {busy ? "Changing it" : "Change their access".replace("their", p.isMe ? "your" : "their")}
            </button>
            <button type="button" className="lnk" onClick={cancel}>
              Go back
            </button>
          </div>
        </form>
      ) : mode === "end" ? (
        <section aria-labelledby="end-head">
          <h3 id="end-head" className="sect" tabIndex={-1}>
            End {p.isMe ? "your own" : `${who.name}\u2019s`} access?
          </h3>
          <p className="prose">
            {p.isMe ? "You" : "They"} will open nothing in this workspace from {p.isMe ? "your" : "their"} next action.{" "}
            {isAgent ? "An issue it holds goes back to Ready." : "Issues they hold stay in their name until somebody hands them on."} Nothing they wrote is removed, and access can be given back.
          </p>
          {general}
          <div className="actions">
            <button type="button" className="go" aria-disabled={busy} onClick={() => void send({ ended: true }, `${who.name}\u2019s access has ended.`)}>
              {busy ? "Ending it" : "End access"}
            </button>
            <button type="button" className="lnk" onClick={cancel}>
              Go back
            </button>
          </div>
        </section>
      ) : (
        <div className="actions">
          <button type="button" id="do-change" className="alt" onClick={() => start("change")}>
            {isAgent ? "Change its projects" : "Change role or projects"}
          </button>
          <button type="button" id="do-end" className="lnk" onClick={() => start("end")}>
            End access
          </button>
        </div>
      )}

      <h3 className="sect">History of access</h3>
      {p.history}
    </>
  );
}
