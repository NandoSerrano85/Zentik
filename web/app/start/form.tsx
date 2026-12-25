"use client";

import { useActionState, useState } from "react";

import { suggestKey } from "@/lib/format";

import { setUp } from "../actions";

export function SetUpForm({ workspace }: { workspace: string }) {
  const [state, action, pending] = useActionState(setUp, { error: "", field: "" });
  const [team, setTeam] = useState("");
  const [project, setProject] = useState("");
  const [key, setKey] = useState("");
  const [keyTouched, setKeyTouched] = useState(false);
  const shownKey = keyTouched ? key : suggestKey(project);
  const err = (field: string) =>
    state.field === field && state.error ? (
      <p id={`${field}-err`} className="err" role="alert">
        {state.error}
      </p>
    ) : null;
  const bad = (field: string) => ({
    "aria-invalid": state.field === field || undefined,
    "aria-describedby": [state.field === field ? `${field}-err` : "", field === "key" ? "key-help" : ""].filter(Boolean).join(" ") || undefined,
  });
  return (
    <form action={action} noValidate>
      <input type="hidden" name="workspace" value={workspace} />
      {!workspace && (
        <div className="field">
          <label htmlFor="team">Team name</label>
          <input id="team" name="team" className="input" value={team} onChange={(e) => setTeam(e.target.value)} maxLength={80} autoComplete="organization" {...bad("team")} />
          {err("team")}
        </div>
      )}
      <div className="field">
        <label htmlFor="project">Project name</label>
        <input id="project" name="project" className="input" value={project} onChange={(e) => setProject(e.target.value)} maxLength={80} autoComplete="off" {...bad("project")} />
        {err("project")}
      </div>
      <div className="field">
        <label htmlFor="key">Project key</label>
        <span id="key-help" className="help">
          It starts every issue&rsquo;s key, as in CHK-146. It cannot be changed later.
        </span>
        <input
          id="key"
          name="key"
          className="input short key"
          value={shownKey}
          onChange={(e) => {
            setKeyTouched(true);
            setKey(e.target.value.toUpperCase());
          }}
          maxLength={10}
          autoComplete="off"
          autoCapitalize="characters"
          spellCheck={false}
          {...bad("key")}
        />
        {err("key")}
      </div>
      {state.error && !state.field && (
        <p className="err" role="alert">
          {state.error}
        </p>
      )}
      <div className="actions">
        <button className="go" type="submit" aria-disabled={pending}>
          {workspace ? "Create the project" : "Create the workspace"}
        </button>
      </div>
    </form>
  );
}
