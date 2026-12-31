"use client";

import { type FormEvent, useRef, useState } from "react";

import { ApiError, api } from "@/lib/client";
import { PRIORITIES, PRIORITY_LABEL, parseCriteria } from "@/lib/format";
import type { Issue, Priority } from "@/lib/types";

import { StopIcon, begun } from "./bits";

// Write an issue: get a clear issue down fast, with acceptance criteria as
// their own field.
export function NewIssuePane(p: { apiPath: string; hasAgents: boolean; onCreated: (issue: Issue) => void; onBack: () => void }) {
  const [title, setTitle] = useState("");
  const [description, setDescription] = useState("");
  const [criteria, setCriteria] = useState("");
  const [priority, setPriority] = useState<Priority | "">("");
  const [status, setStatus] = useState<"backlog" | "ready">("backlog");
  const [err, setErr] = useState<{ field: string; message: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const titleRef = useRef<HTMLInputElement>(null);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy) return;
    if (!title.trim()) {
      setErr({ field: "title", message: "Give the issue a title." });
      titleRef.current?.focus();
      return;
    }
    setBusy(true);
    try {
      const issue = await api<Issue>("POST", p.apiPath, { title, description, criteria: parseCriteria(criteria, []), priority: priority || null, status });
      p.onCreated(issue);
    } catch (x) {
      const field = x instanceof ApiError ? x.field : "";
      setErr({ field, message: x instanceof ApiError ? x.message : "Something went wrong. Nothing was saved. Try again in a moment." });
      if (field === "title") titleRef.current?.focus();
    } finally {
      setBusy(false);
    }
  };
  const at = (field: string) => (err?.field === field ? { "aria-invalid": true as const, "aria-describedby": `n-${field}-err` } : {});
  const says = (field: string) =>
    err?.field === field ? (
      <p id={`n-${field}-err`} className="err" role="alert">
        <StopIcon />
        {err.message}
      </p>
    ) : null;

  return (
    <form onSubmit={submit} noValidate data-begun={begun(title || description || criteria)}>
      <h2 id="pane-head" className="head" tabIndex={-1}>
        Write an issue
      </h2>
      <p className="sub">Say what should be true when it is finished. A person or an agent should be able to pick it up from this alone.</p>

      <div className="field">
        <label htmlFor="n-title">Title</label>
        <input ref={titleRef} id="n-title" className="input" value={title} onChange={(e) => (setTitle(e.target.value), setErr(null))} maxLength={255} autoComplete="off" {...at("title")} />
        {says("title")}
      </div>
      <div className="field">
        <label htmlFor="n-desc">Description</label>
        <textarea id="n-desc" className="textarea" rows={5} value={description} onChange={(e) => setDescription(e.target.value)} {...at("description")} />
        {says("description")}
      </div>
      <div className="field">
        <label htmlFor="n-crit">Acceptance criteria</label>
        <span id="n-crit-help" className="help">
          One per line. They are what the work is checked against.
        </span>
        <textarea id="n-crit" className="textarea" rows={3} value={criteria} onChange={(e) => setCriteria(e.target.value)} aria-describedby={err?.field === "criteria" ? "n-crit-help n-criteria-err" : "n-crit-help"} aria-invalid={err?.field === "criteria" || undefined} />
        {says("criteria")}
      </div>
      <div className="field">
        <label htmlFor="n-prio">Priority</label>
        <select id="n-prio" className="select" style={{ maxWidth: 200 }} value={priority} onChange={(e) => setPriority(e.target.value as Priority | "")}>
          <option value="">Not set</option>
          {PRIORITIES.map((x) => (
            <option key={x} value={x}>
              {PRIORITY_LABEL[x]}
            </option>
          ))}
        </select>
      </div>
      <fieldset className="field" style={{ border: 0, padding: 0, marginInline: 0 }}>
        <legend className="legend" style={{ padding: 0, fontWeight: 500 }}>
          Where it starts
        </legend>
        <label className="choice">
          <input type="radio" name="n-status" checked={status === "backlog"} onChange={() => setStatus("backlog")} />
          <span>Backlog, until someone decides it is ready</span>
        </label>
        <label className="choice">
          <input type="radio" name="n-status" checked={status === "ready"} onChange={() => setStatus("ready")} />
          <span>{p.hasAgents ? "Ready, where people and agents take work from" : "Ready, where the team takes work from"}</span>
        </label>
      </fieldset>

      {err && !["title", "description", "criteria"].includes(err.field) && (
        <p className="err" role="alert" style={{ marginTop: 14 }}>
          <StopIcon />
          {err.message}
        </p>
      )}
      <div className="actions">
        <button type="submit" className="go" aria-disabled={busy}>
          {status === "ready" ? "Add it to Ready" : "Add it to Backlog"}
        </button>
        <button type="button" className="lnk" onClick={p.onBack}>
          Go back
        </button>
      </div>
    </form>
  );
}
