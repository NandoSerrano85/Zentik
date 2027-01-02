"use client";

import { usePathname } from "next/navigation";
import { type FormEvent, type MouseEvent, useCallback, useEffect, useMemo, useRef, useState } from "react";

import { ROLES, ROLE_LABEL, ROLE_SAYS, accessTold, opensPhrase, roleOf, signInSaid } from "@/lib/access";
import { ApiError, api, messageOf } from "@/lib/client";
import { plural, untilPhrase, whenPhrase } from "@/lib/format";
import type { AccessPage, NewLink, Person, Project, Role } from "@/lib/types";

import type { Tellers } from "@/lib/history";

import { BackIcon, ChangeLine, Mark, StopIcon, begun, useGo, useNow, walkRows } from "./bits";

interface Props {
  slug: string;
  me: string; // the reader's member id
  projects: Project[]; // an owner opens every one
  back: Project | null; // the project they came from
  people: Person[];
  byLink: boolean; // people join by a link and sign in with a passkey
}

// Who is here and what each may do and open: a list, and the open person
// beside it, on the same two sheets as a project. Nobody is ever removed:
// access ends, and what they wrote keeps their name.
export function PeopleDesk({ slug, me, projects, back, people: first, byLink }: Props) {
  const base = `/w/${slug}/people`;
  const apiPeople = `/workspaces/${encodeURIComponent(slug)}/people`;
  const pathname = usePathname();
  const tail = pathname.slice(base.length).replace(/^\/+|\/+$/g, "");
  const [people, setPeople] = useState(first);
  // The result of the last change, and whose page it belongs on.
  const [result, setResult] = useState({ who: "", words: "" });
  // Somebody being added, kept when another row is looked at meanwhile.
  const [adding, setAdding] = useState(NOBODY_YET);
  // The link made last, and whose it is. It is given out once, and is gone
  // when this page is left.
  const [link, setLink] = useState<(NewLink & { who: string }) | null>(null);
  const now = useNow();
  const go = useGo();
  const tellers = useMemo(() => ({ me, members: new Map(people.map((p) => [p.id, p])) }), [me, people]);
  const open = people.find((p) => p.id === tail);
  const said = result.who === tail ? result.words : "";
  const clearSaid = () => setResult({ who: "", words: "" });

  const toList = () => go(base, tail && tail !== "new" ? `[data-id="${tail}"]` : ".list .row");
  const show = (id: string) => (e: MouseEvent) => {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) return;
    e.preventDefault();
    clearSaid();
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
      const { link: made, ...saved } = await api<Person & { link?: NewLink }>(method, path, body);
      if (made) setLink({ ...made, who: saved.id });
      // Shown from the answer itself, so that it stands also when reading
      // everybody again fails.
      setPeople((was) => (was.some((p) => p.id === saved.id) ? was.map((p) => (p.id === saved.id ? saved : p)) : [...was, saved]));
      setResult({ who: saved.id, words: words(saved) });
      await reload();
      return { saved };
    } catch (e) {
      if (e instanceof ApiError && e.status === 401) window.location.assign("/sign-in");
      // Refused for how they are now, and not as shown here: read that again.
      if (e instanceof ApiError && (e.code === "stale" || (method === "PATCH" && e.field === "sign_in"))) await reload();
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
        // Escape leaves for the list, but not out of a form that holds
        // something: that takes "Go back".
        const at = e.target as HTMLElement;
        if (e.key === "Escape" && tail && !e.defaultPrevented && at.closest(".detail") && !at.closest("form[data-begun]")) toList();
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
              clearSaid();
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
              byLink={byLink}
              draft={adding}
              onDraft={setAdding}
              onAdd={(body) => save("POST", apiPeople, body, (p) => (byLink ? `${p.name} was added. Send them the link below.` : `${p.name} was added.`))}
              onAdded={(p) => {
                setAdding(NOBODY_YET);
                go(`${base}/${p.id}`, "#pane-head");
              }}
              onBack={() => {
                setAdding(NOBODY_YET);
                toList();
              }}
            />
          ) : open ? (
            <OnePerson
              key={open.id}
              person={open}
              isMe={open.id === me}
              byLink={byLink}
              link={link?.who === open.id ? link : null}
              anotherOwner={people.some((p) => p.id !== open.id && p.role === "owner" && !p.ended_at && p.signed_in && p.signs_in === "passkey")}
              now={now}
              projects={projects}
              said={said}
              onChange={(body, words) => save("PATCH", `${apiPeople}/${open.id}`, { version: open.version, ...body }, () => words)}
              onLink={(words) => save("POST", `${apiPeople}/${open.id}/link`, { version: open.version }, () => words)}
              history={<AccessHistory key={open.version} api={`${apiPeople}/${open.id}/history`} about={open} tellers={tellers} now={now} />}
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

// One person's history of access, newest first. It is read when they are
// opened, and again after each change to them.
function AccessHistory(p: { api: string; about: Person; tellers: Tellers; now: Date | null }) {
  const [page, setPage] = useState<AccessPage | null>(null);
  const [fault, setFault] = useState("");
  const [told, setTold] = useState("");
  const [busy, setBusy] = useState(false);
  const reading = useRef(false);
  const first = useRef<HTMLDivElement>(null); // the newest entry the last press brought
  const [from, setFrom] = useState(0); // its number
  const { api: path } = p;
  const load = useCallback(
    async (before?: number, pressed = false) => {
      if (reading.current) return;
      reading.current = true;
      setBusy(true);
      if (pressed) setTold("Reading it.");
      try {
        const got = await api<AccessPage>("GET", before ? `${path}?before=${before}` : path);
        setPage((was) => ({ history: [...(before && was ? was.history : []), ...got.history], more: got.more }));
        setFault("");
        if (pressed) {
          setFrom(got.history[0]?.number ?? 0);
          setTold(`${plural(got.history.length, "change", "changes")} added to the list.`);
        }
      } catch (e) {
        if (e instanceof ApiError && e.status === 401) return window.location.assign("/sign-in");
        setFault(messageOf(e));
        setTold("");
      } finally {
        reading.current = false;
        setBusy(false);
      }
    },
    [path],
  );
  useEffect(() => void load(), [load]);
  // The button may be gone now. The keyboard goes to what it brought.
  useEffect(() => first.current?.focus(), [from]);
  const oldest = page?.history.at(-1)?.number;
  return (
    <>
      <p className="sr" role="status">
        {told}
      </p>
      {page?.history.map((e) => {
        const told = accessTold(e, p.about, p.tellers);
        return (
          <div key={e.number} className="entry" {...(e.number === from ? { ref: first, tabIndex: -1 } : {})}>
            <div className="by">
              <Mark member={p.tellers.members.get(e.actor_id)} />
              <span>
                <b>{told.who}</b>
                {p.now && <span className="quiet">, {whenPhrase(new Date(e.at), p.now)}</span>}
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
      {page?.history.length === 0 && <p className="quiet">Nothing has changed since roles came in.</p>}
      {!page && !fault && (
        <p className="quiet" role="status">
          Reading it.
        </p>
      )}
      {fault && (
        <p className="err" role="alert">
          <StopIcon />
          {fault}
        </p>
      )}
      {(fault || page?.more) && (
        <div className="actions">
          <button type="button" className="alt" aria-disabled={busy} onClick={() => void load(oldest, true)}>
            {fault ? "Try again" : "Show older changes"}
          </button>
        </div>
      )}
    </>
  );
}

type Result = { saved: Person } | { failed: string; field: string };

interface Access {
  role: Role | "";
  all: boolean | null; // null until chosen: nobody gets everything by omission
  keys: string[];
}

const accessOf = (p: Person): Access => ({ role: p.role ?? "", all: p.all_projects, keys: p.projects });
const opensAll = (a: Access) => a.role === "owner" || a.all === true;
const projectsOf = (a: Access) => (opensAll(a) ? { all_projects: true } : { all_projects: false, projects: a.keys });
const sameProjects = (a: Access, p: Person) => opensAll(a) === p.all_projects && (p.all_projects || [...a.keys].sort().join() === [...p.projects].sort().join());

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
function AccessFields(p: { value: Access; onChange: (a: Access) => void; projects: Project[]; isAgent: boolean; toJoin: boolean; err: { field: string; failed: string } | null }) {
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
          {ROLES.filter((r) => !p.toJoin || r !== "owner").map((r) => (
            <label key={r} className="choice">
              <input type="radio" name="role" value={r} checked={a.role === r} onChange={() => p.onChange({ ...a, role: r })} />
              <span>
                {ROLE_LABEL[r]}
                <span className="help">{ROLE_SAYS[r]}</span>
              </span>
            </label>
          ))}
          {p.toJoin && <p className="help">They can be made an owner once they have a passkey here.</p>}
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

function TextField(p: { id: string; field: "name" | "sign_in"; label: string; help?: string; value: string; onChange: (v: string) => void; err: { field: string; failed: string } | null }) {
  const wrong = p.err?.field === p.field ? p.err.failed : "";
  return (
    <div className="field">
      <label htmlFor={p.id}>{p.label}</label>
      {p.help && (
        <span id={`${p.id}-help`} className="help">
          {p.help}
        </span>
      )}
      <input
        id={p.id}
        className={p.field === "sign_in" ? "input key" : "input"}
        value={p.value}
        onChange={(e) => p.onChange(e.target.value)}
        maxLength={p.field === "name" ? 80 : 255}
        autoComplete="off"
        spellCheck={false}
        aria-invalid={wrong ? true : undefined}
        aria-describedby={[p.help ? `${p.id}-help` : "", wrong ? `${p.id}-err` : ""].filter(Boolean).join(" ") || undefined}
      />
      {wrong && (
        <p id={`${p.id}-err`} className="err" role="alert">
          <StopIcon />
          {wrong}
        </p>
      )}
    </div>
  );
}

// The keyboard goes to what has to be put right, in the same step as the
// error is shown. A moment later would scroll the form under somebody who has
// already gone on.
function useFocusOnError(err: { field: string } | null) {
  useEffect(() => {
    if (err) document.getElementById({ name: "a-name", sign_in: "a-sign", role: "role-set", projects: "projects-set" }[err.field] ?? "")?.focus();
  }, [err]);
}

interface Draft {
  name: string;
  signIn: string;
  access: Access;
}
const NOBODY_YET: Draft = { name: "", signIn: "", access: { role: "", all: null, keys: [] } };

function AddSomebody(p: { projects: Project[]; byLink: boolean; draft: Draft; onDraft: (d: Draft) => void; onAdd: (body: unknown) => Promise<Result>; onAdded: (who: Person) => void; onBack: () => void }) {
  const { name, signIn, access } = p.draft;
  const [err, setErr] = useState<{ field: string; failed: string } | null>(null);
  const [busy, setBusy] = useState(false);
  useFocusOnError(err);
  const change = (some: Partial<Draft>) => {
    p.onDraft({ ...p.draft, ...some });
    setErr(null);
  };

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy) return;
    const lacks = !name.trim()
      ? { field: "name", failed: "Give their name, as the team knows them." }
      : !p.byLink && !signIn.trim()
        ? { field: "sign_in", failed: "Give their sign-in identifier." }
        : missing(access, false);
    if (lacks) {
      setErr(lacks);
      return;
    }
    setBusy(true);
    setErr(null);
    const got = await p.onAdd({ name: name.trim(), ...(p.byLink ? {} : { sign_in: signIn.trim() }), role: access.role, ...projectsOf(access) });
    setBusy(false);
    if ("saved" in got) return p.onAdded(got.saved);
    setErr(got);
  };
  return (
    <form onSubmit={submit} noValidate data-begun={begun(name || signIn || access.role || access.all !== null)}>
      <h2 id="pane-head" className="head" tabIndex={-1}>
        Add somebody
      </h2>
      <p className="sub">
        {p.byLink
          ? "You get a link to send them. They open it, make a passkey on their own device, and are in."
          : "They need a login with your sign-in provider first. This says what they can do here once they have one."}
      </p>
      <TextField id="a-name" field="name" label="Name" value={name} onChange={(v) => change({ name: v })} err={err} />
      {!p.byLink && (
        <TextField
          id="a-sign"
          field="sign_in"
          label="Sign-in identifier"
          help="Ask them to sign in to Zentik. It shows them this, to send to you."
          value={signIn}
          onChange={(v) => change({ signIn: v })}
          err={err}
        />
      )}
      <AccessFields value={access} onChange={(a) => change({ access: a })} projects={p.projects} isAgent={false} toJoin={p.byLink} err={err} />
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

// How a person signs in, where people do so with a passkey.
function PasskeySaid({ who, isMe, anotherOwner, now }: { who: Person; isMe: boolean; anotherOwner: boolean; now: Date | null }) {
  const { says, help } = signInSaid(who, isMe, anotherOwner, now);
  return (
    <>
      {says}
      {help && <span className="help">{help}</span>}
    </>
  );
}

// A link just made, to copy. It is the only time that it is shown.
function LinkToSend({ link, name, now }: { link: NewLink; name: string; now: Date | null }) {
  const [told, setTold] = useState("");
  const box = useRef<HTMLInputElement>(null);
  const copy = async () => {
    setTold("");
    try {
      await navigator.clipboard.writeText(link.address);
      setTold("Copied.");
    } catch {
      box.current?.focus();
      box.current?.select();
      setTold("It could not be copied for you. It is selected: copy it from there.");
    }
  };
  return (
    <section aria-labelledby="link-head">
      <h3 id="link-head" className="sect">
        Send {name} this link
      </h3>
      <div className="field">
        <label htmlFor="link">Sign-in link</label>
        <span id="link-help" className="help">
          It works once{now ? `, until ${untilPhrase(new Date(link.expires_at), now)}` : ""}. Whoever opens it signs in as {name}, so send it to them alone. It is shown only now: when you
          leave this page it is gone.
        </span>
        <input id="link" ref={box} className="input key" readOnly value={link.address} aria-describedby="link-help" onFocus={(e) => e.target.select()} />
      </div>
      <div className="actions">
        <button type="button" className="go" onClick={() => void copy()}>
          Copy the link
        </button>
        <span role="status">{told}</span>
      </div>
    </section>
  );
}

function OnePerson(p: {
  person: Person;
  isMe: boolean;
  byLink: boolean;
  link: NewLink | null;
  anotherOwner: boolean; // somebody else who could make them a link
  now: Date | null;
  projects: Project[];
  said: string;
  onChange: (body: object, words: string) => Promise<Result>;
  onLink: (words: string) => Promise<Result>;
  history: React.ReactNode;
}) {
  const who = p.person;
  const isAgent = who.kind === "agent";
  const [mode, setMode] = useState<"" | "change" | "end" | "link">("");
  const [access, setAccess] = useState<Access>(() => accessOf(who));
  const [signIn, setSignIn] = useState(who.sign_in ?? "");
  const [err, setErr] = useState<{ field: string; failed: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const refocus = useRef("");
  const byLink = p.byLink && !isAgent;
  const waits = byLink && who.signs_in === "link"; // for their link to be opened
  const mayPutRight = !isAgent && !who.signed_in && !p.byLink;

  // Somebody else changed them while the form was open. It follows, so that
  // what is sent next is a choice made about what is there now.
  const [seen, setSeen] = useState(who.version);
  if (seen !== who.version) {
    setSeen(who.version);
    setAccess(accessOf(who));
    setSignIn(who.sign_in ?? "");
  }

  useFocusOnError(err);

  // A form that opens takes the keyboard. After it closes the keyboard is on
  // the result, or where it came from.
  useEffect(() => {
    if (mode) return document.getElementById(mode !== "change" ? `${mode}-head` : isAgent ? "projects-set" : "role-set")?.focus();
    if (!refocus.current) return;
    document.getElementById(refocus.current)?.focus();
    refocus.current = "";
  }, [mode, p.said, isAgent]);

  const start = (next: "change" | "end" | "link") => {
    setErr(null);
    setAccess(accessOf(who));
    setSignIn(who.sign_in ?? "");
    setMode(next);
  };
  const cancel = () => {
    refocus.current = `do-${mode}`;
    setErr(null);
    setMode("");
  };
  const send = (body: object, words: string) => settle(() => p.onChange(body, words));
  const settle = async (ask: () => Promise<Result>) => {
    if (busy) return;
    setBusy(true);
    setErr(null);
    const got = await ask();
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
    // Only what differs is sent: the rest is not this owner's change.
    const body = {
      ...(!isAgent && access.role !== who.role ? { role: access.role } : {}),
      ...(sameProjects(access, who) ? {} : projectsOf(access)),
      ...(mayPutRight && signIn.trim() !== (who.sign_in ?? "") ? { sign_in: signIn.trim() } : {}),
    };
    if (Object.keys(body).length === 0) {
      setErr({ field: "", failed: "Nothing here is different yet. Change something, or go back." });
      return;
    }
    void send(body, `${p.isMe ? "Your" : `${who.name}\u2019s`} access is changed. It holds from ${p.isMe ? "your" : "their"} next action.`);
  };
  const general = err && !(mode === "change" && (["role", "projects"].includes(err.field) || (mayPutRight && err.field === "sign_in"))) && (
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
          <span className="val wide">
            {byLink ? (
              <PasskeySaid who={who} isMe={p.isMe} anotherOwner={p.anotherOwner} now={p.now} />
            ) : who.sign_in ? (
              <span className="key">{who.sign_in}</span>
            ) : (
              "None, so they cannot sign in"
            )}
            {who.sign_in && mayPutRight && <span className="help">They have not opened this workspace yet.</span>}
          </span>
        </div>
      </div>

      {p.said && !mode && (
        <p id="result" className="status-line" tabIndex={-1}>
          {p.said}
        </p>
      )}

      {p.link && waits && who.link_until && !mode && <LinkToSend link={p.link} name={who.name} now={p.now} />}

      {who.ended_at ? (
        <>
          <div className="actions">
            <button type="button" className="alt" aria-disabled={busy} onClick={() => void send({ ended: false }, `${who.name} has access again.${!byLink ? "" : waits ? " The link they had stays stopped, so make them a new one." : who.signs_in === "passkey" ? " They sign in again with their passkey." : ""}`)}>
              Give access back
            </button>
          </div>
          <p className="hint">As it was: {isAgent ? "" : `${roleOf(who).toLowerCase()}, `}{who.all_projects ? "every project" : opensPhrase(who, p.projects)}.</p>
          {general}
        </>
      ) : mode === "change" ? (
        <form onSubmit={submit} noValidate data-begun={begun(access.role !== (who.role ?? "") || !sameProjects(access, who) || (mayPutRight && signIn !== (who.sign_in ?? "")))}>
          <AccessFields value={access} onChange={(a) => (setAccess(a), setErr(null))} projects={p.projects} isAgent={isAgent} toJoin={byLink && who.signs_in !== "passkey" && who.role !== "owner"} err={err} />
          {mayPutRight && (
            <TextField
              id="a-sign"
              field="sign_in"
              label="Sign-in identifier"
              help="It can be put right until they first open this workspace. After that it stays theirs."
              value={signIn}
              onChange={(v) => (setSignIn(v), setErr(null))}
              err={err}
            />
          )}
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
      ) : mode === "link" ? (
        <section aria-labelledby="link-head">
          <h3 id="link-head" className="sect" tabIndex={-1}>
            Make {who.name} a new link?
          </h3>
          <p className="prose">
            {waits
              ? "A link they have stops working as you make this one."
              : who.signs_in !== "passkey"
                ? "They open it, make a passkey on their own device, and are in."
                : "For when they have lost the device their passkey is on. That passkey stops opening this workspace as you make the link, and they are signed out of it until they open the link."}{" "}
            What they can do and open stays as it is.
          </p>
          {general}
          <div className="actions">
            <button type="button" className="go" aria-disabled={busy} onClick={() => void settle(() => p.onLink(`A new link for ${who.name} is ready. Send it to them.`))}>
              {busy ? "Making it" : "Make a new link"}
            </button>
            <button type="button" className="lnk" onClick={cancel}>
              Go back
            </button>
          </div>
        </section>
      ) : (
        <div className="actions">
          <button type="button" id="do-change" className="alt" onClick={() => start("change")}>
            {isAgent ? "Change its projects" : mayPutRight ? "Change role, projects or sign-in" : "Change role or projects"}
          </button>
          {byLink && !p.isMe && (
            <button type="button" id="do-link" className="alt" onClick={() => start("link")}>
              New sign-in link
            </button>
          )}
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
