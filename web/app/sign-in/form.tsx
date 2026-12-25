"use client";

import { useActionState } from "react";

import { signIn } from "../actions";

export function SignInForm() {
  const [state, action, pending] = useActionState(signIn, { error: "", field: "" });
  return (
    <form action={action} noValidate>
      <p className="sub">This server uses the development sign-in. Your name is the whole login, so never run it where others can reach it.</p>
      <div className="field">
        <label htmlFor="name">Your name</label>
        <input
          id="name"
          name="name"
          className="input"
          autoComplete="username"
          autoCapitalize="words"
          spellCheck={false}
          maxLength={40}
          aria-invalid={state.field === "name" || undefined}
          aria-describedby={state.error ? "name-err" : undefined}
          style={{ maxWidth: 320 }}
        />
        {state.error && (
          <p id="name-err" className="err" role="alert">
            {state.error}
          </p>
        )}
      </div>
      <div className="actions">
        <button className="go" type="submit" aria-disabled={pending}>
          Sign in
        </button>
      </div>
    </form>
  );
}
