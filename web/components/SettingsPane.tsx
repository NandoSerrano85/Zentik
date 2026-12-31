"use client";

import { type FormEvent, useCallback, useEffect, useRef, useState } from "react";

import { ApiError, api, messageOf } from "@/lib/client";
import { roleOf } from "@/lib/format";
import type { LinkedProject, Member, Project, Settings } from "@/lib/types";

import { Mark, StopIcon } from "./bits";

interface Fault {
  field: string;
  message: string;
}

function faultOf(x: unknown): Fault {
  if (x instanceof ApiError && x.status === 401) window.location.assign("/sign-in");
  return { field: x instanceof ApiError ? x.field : "", message: messageOf(x) };
}

function Err({ id, children }: { id?: string; children: string }) {
  return (
    <p id={id} className="err" role="alert">
      <StopIcon />
      {children}
    </p>
  );
}

interface Props {
  apiWs: string; // /workspaces/<slug>
  address: string; // /w/<slug>/<project>, where a new person starts
  workspaceName: string;
  project: Project;
  me: Member;
  people: Member[];
  trackerAt: string; // where GitHub reaches the tracker; empty for anyone but an approver
  onAdded: (member: Member) => void;
  onSaid: (words: string) => void;
}

// Members and GitHub: who works here, and which repository this project
// hears from. Everyone can read who is here. Only an approver can change
// any of it, and the tracker holds that rule; this screen only says so.
export function SettingsPane(p: Props) {
  const approvers = p.people.filter((m) => m.approver).map((m) => m.name);
  return (
    <>
      <h2 id="pane-head" className="head" tabIndex={-1}>
        Members and GitHub
      </h2>
      <p className="sub">
        Who works in {p.workspaceName}, and which repository {p.project.name} takes pull requests from.
      </p>

      <h3 className="sect">Who is here</h3>
      <ul className="people">
        {p.people.map((m) => (
          <li key={m.id}>
            <Mark member={m} />
            <span className="name">
              {m.name}
              {m.id === p.me.id && " (you)"}
            </span>
            <span className="label">{roleOf(m)}</span>
          </li>
        ))}
      </ul>
      {p.me.approver ? (
        <Setup {...p} />
      ) : (
        <p className="hint">Only an approver can add people or link a repository. {approvers.length > 0 && `Here that is ${new Intl.ListFormat("en").format(approvers)}.`}</p>
      )}
    </>
  );
}

function Setup(p: Props) {
  const [settings, setSettings] = useState<Settings | null>(null);
  const [fault, setFault] = useState("");
  const load = useCallback(async () => {
    setFault("");
    try {
      setSettings(await api<Settings>("GET", `${p.apiWs}/settings`));
    } catch (x) {
      setFault(faultOf(x).message);
    }
  }, [p.apiWs]);
  useEffect(() => void load(), [load]);

  if (fault) {
    return (
      <>
        <Err>{fault}</Err>
        <div className="actions">
          <button type="button" className="alt" onClick={() => void load()}>
            Try again
          </button>
        </div>
      </>
    );
  }
  if (!settings) return <p className="hint">Reading how this workspace is set up.</p>;
  return (
    <>
      <AddPerson {...p} issuer={settings.sign_in_issuer} />
      <GitHub {...p} settings={settings} onLinked={(linked) => setSettings({ ...settings, projects: settings.projects.map((x) => (x.key === linked.key ? linked : x)) })} />
    </>
  );
}

function AddPerson(p: Props & { issuer: string }) {
  const [name, setName] = useState("");
  const [subject, setSubject] = useState("");
  const [approver, setApprover] = useState(false);
  const [err, setErr] = useState<Fault | null>(null);
  const [busy, setBusy] = useState(false);
  const [added, setAdded] = useState<{ member: Member; address: string } | null>(null);
  const fields = { name: useRef<HTMLInputElement>(null), subject: useRef<HTMLInputElement>(null) };

  const refuse = (f: Fault) => {
    setErr(f);
    if (f.field === "name" || f.field === "subject") fields[f.field].current?.focus();
  };
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy) return;
    setAdded(null);
    if (!name.trim()) return refuse({ field: "name", message: "Give them a name." });
    if (!subject.trim()) return refuse({ field: "subject", message: "Give their sign-in ID. Without it they cannot open this workspace." });
    setBusy(true);
    setErr(null);
    try {
      const member = await api<Member>("POST", `${p.apiWs}/members`, { name, subject, approver });
      p.onAdded(member);
      p.onSaid(`${member.name} was added.`);
      setAdded({ member, address: `${window.location.origin}${p.address}` });
      setName("");
      setSubject("");
      setApprover(false);
    } catch (x) {
      refuse(faultOf(x));
    } finally {
      setBusy(false);
    }
  };
  const bad = (field: string) => err?.field === field || undefined;

  return (
    <form onSubmit={submit} noValidate>
      <h3 className="about">Add a person</h3>
      <p className="hint">They need an account at the sign-in provider first. Check the ID and the role before you add them: a member cannot be changed or removed here.</p>
      <div className="field">
        <label htmlFor="p-name">Name</label>
        <input ref={fields.name} id="p-name" className="input" value={name} onChange={(e) => (setName(e.target.value), setErr(null))} maxLength={80} autoComplete="off" aria-invalid={bad("name")} aria-describedby={bad("name") && "p-name-err"} />
        {bad("name") && <Err id="p-name-err">{err!.message}</Err>}
      </div>
      <div className="field">
        <label htmlFor="p-subject">Sign-in ID</label>
        <span id="p-subject-help" className="help">
          {p.issuer ? "In Keycloak, open Users, then the person, and copy their ID. It is not their email address." : "Development sign-in: dev: and their name in lower case, such as dev:bo."}
        </span>
        <input
          ref={fields.subject}
          id="p-subject"
          className="input"
          value={subject}
          onChange={(e) => (setSubject(e.target.value), setErr(null))}
          maxLength={300}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          aria-invalid={bad("subject")}
          aria-describedby={bad("subject") ? "p-subject-help p-subject-err" : "p-subject-help"}
        />
        {bad("subject") && <Err id="p-subject-err">{err!.message}</Err>}
      </div>
      <fieldset className="field plain-set">
        <legend className="legend">Role</legend>
        <label className="choice">
          <input type="radio" name="p-role" checked={!approver} onChange={() => setApprover(false)} />
          <span>Member: works on issues and answers agents&rsquo; questions</span>
        </label>
        <label className="choice">
          <input type="radio" name="p-role" checked={approver} onChange={() => setApprover(true)} />
          <span>Approver: also decides what agents may change, adds people and links GitHub</span>
        </label>
      </fieldset>
      {err && !["name", "subject"].includes(err.field) && <Err>{err.message}</Err>}
      <div className="actions">
        <button type="submit" className="go" aria-disabled={busy}>
          {approver ? "Add as an approver" : "Add as a member"}
        </button>
      </div>
      {added && (
        <p className="status-line">
          {added.member.name} was added as {added.member.approver ? "an approver" : "a member"}. Send them this address to start from: <span className="whole">{added.address}</span>
        </p>
      )}
      <p className="hint">An agent is added by whoever runs Zentik, with a command on the server.</p>
    </form>
  );
}

function GitHub(p: Props & { settings: Settings; onLinked: (project: LinkedProject) => void }) {
  const linked = p.settings.projects.find((x) => x.key === p.project.key)?.repository ?? "";
  const [repository, setRepository] = useState(linked);
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const [secret, setSecret] = useState("");
  const [secretErr, setSecretErr] = useState("");
  const field = useRef<HTMLInputElement>(null);

  const save = async (to: string) => {
    if (busy) return;
    setBusy(true);
    setErr("");
    try {
      const now = await api<LinkedProject>("PUT", `${p.apiWs}/projects/${p.project.key}/repository`, { repository: to });
      p.onLinked(now);
      p.onSaid(now.repository ? `${p.project.name} takes pull requests from ${now.repository}.` : `${p.project.name} is linked to no repository now.`);
      setRepository(now.repository ?? "");
      // "Unlink" is gone once it has worked; the keyboard goes to the field.
      if (!now.repository) field.current?.focus();
    } catch (x) {
      setErr(faultOf(x).message);
      field.current?.focus();
    } finally {
      setBusy(false);
    }
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    // Emptying the field is not how a project is unlinked: that has a
    // button that says so.
    if (!repository.trim()) {
      setErr("Give the repository as owner/name, such as acme/checkout.");
      field.current?.focus();
      return;
    }
    void save(repository);
  };
  const showSecret = async () => {
    setSecretErr("");
    try {
      setSecret((await api<{ secret: string }>("GET", `${p.apiWs}/webhook-secret`)).secret);
    } catch (x) {
      setSecretErr(faultOf(x).message);
    }
  };

  const { webhook } = p.settings;
  return (
    <form onSubmit={submit} noValidate>
      <h3 className="about">GitHub</h3>
      <p className="prose">{linked ? `${p.project.name} takes pull requests from ${linked}.` : `${p.project.name} is not linked to a repository.`}</p>
      <p className="hint">A pull request that names an issue links itself. Opening it moves the issue to In review, and merging it moves the issue to Done.</p>
      {!webhook.on && <p className="hint">This server is not set up to hear from GitHub yet, so a link does nothing until it is. Whoever runs Zentik sets ZENTIK_GITHUB_WEBHOOK_SECRET_FILE on the tracker.</p>}
      <div className="field">
        <label htmlFor="g-repo">Repository</label>
        <span id="g-repo-help" className="help">
          As owner/name, such as acme/checkout.
        </span>
        <input
          ref={field}
          id="g-repo"
          className="input"
          value={repository}
          onChange={(e) => (setRepository(e.target.value), setErr(""))}
          maxLength={140}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          aria-invalid={err ? true : undefined}
          aria-describedby={err ? "g-repo-help g-repo-err" : "g-repo-help"}
        />
        {err && <Err id="g-repo-err">{err}</Err>}
      </div>
      <div className="actions">
        <button type="submit" className="go" aria-disabled={busy}>
          {linked ? "Change the repository" : "Link the repository"}
        </button>
        {linked && (
          <button type="button" className="lnk" onClick={() => void save("")}>
            Unlink {linked}
          </button>
        )}
      </div>

      {linked && webhook.on && (
        <>
          <h4 className="sect">Add this webhook on GitHub</h4>
          <p className="hint">In {linked}, open Settings, then Webhooks, then Add webhook. One webhook is enough for every project in this workspace that uses the repository.</p>
          <table className="table">
            <tbody>
              <tr>
                <th scope="row">Payload URL</th>
                <td>
                  <span className="whole">{p.trackerAt + webhook.path}</span>
                </td>
              </tr>
              <tr>
                <th scope="row">Content type</th>
                <td>application/json</td>
              </tr>
              <tr>
                <th scope="row">Secret</th>
                <td>
                  {secret && <span className="whole">{secret}</span>}
                  <button type="button" className="lnk" onClick={() => (secret ? setSecret("") : void showSecret())}>
                    {secret ? "Hide the secret" : "Show the secret"}
                  </button>
                  {secretErr && <Err>{secretErr}</Err>}
                </td>
              </tr>
              <tr>
                <th scope="row">Events</th>
                <td>Choose individual events: Pull requests, and Pull request reviews</td>
              </tr>
            </tbody>
          </table>
          {!p.trackerAt.startsWith("https://") && <p className="hint">GitHub cannot reach this address: it is not an https address on the internet.</p>}
        </>
      )}
    </form>
  );
}
