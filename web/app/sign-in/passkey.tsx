"use client";

import { useState } from "react";

import { call, messageOf } from "@/lib/client";
import { NO_PASSKEYS, fromShown, hasPasskeys, toShow, whyNot, type Asked } from "@/lib/passkey";

export function PasskeyForm() {
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);

  const signIn = async () => {
    if (busy) return;
    if (!hasPasskeys()) return setErr(NO_PASSKEYS);
    setBusy(true);
    setErr("");
    try {
      const { show } = await call<{ show: Asked }>("POST", "/sign-in/passkey/options", {});
      let shown: Credential | null;
      try {
        shown = await navigator.credentials.get({ publicKey: toShow(show) });
      } catch (e) {
        setErr(whyNot(e, "show"));
        return;
      }
      await call("POST", "/sign-in/passkey/finish", { shown: fromShown(shown as PublicKeyCredential) });
      window.location.assign("/");
      return;
    } catch (e) {
      setErr(messageOf(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <p className="sub">Use the passkey you made when you joined. Your device asks for your face, your fingerprint or its PIN, and there is no password.</p>
      <div className="actions">
        <button type="button" className="go" aria-disabled={busy} onClick={() => void signIn()}>
          {busy ? "Waiting for your device" : "Sign in with a passkey"}
        </button>
      </div>
      {err && (
        <p className="err" role="alert" style={{ marginTop: 14 }}>
          {err}
        </p>
      )}
      <noscript>
        <p className="err">Passkeys need JavaScript, which is off in this browser.</p>
      </noscript>
      <p className="hint">Lost the device your passkey was on? Ask an owner of your workspace for a new link.</p>
    </>
  );
}
