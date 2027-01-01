"use client";

import { useEffect, useRef, useState } from "react";

import { ApiError, call, messageOf } from "@/lib/client";
import { NO_PASSKEYS, fromMade, fromShown, hasPasskeys, toCreate, toShow, whyNot, type Asked } from "@/lib/passkey";

interface Invitation {
  workspace: string;
  name: string;
  create: Asked;
  show: Asked;
}

// What a link says can be answered for five minutes. It is read again
// before that runs out.
const FRESH = 4 * 60 * 1000;

const look = (link: string) => call<Invitation>("POST", "/sign-in/passkey/look", { link });

export function Join() {
  const link = useRef("");
  const read = useRef(0);
  const [invited, setFor] = useState<Invitation | null>(null);
  const [over, setOver] = useState(""); // why the link leads nowhere
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState<"" | "made" | "shown">("");

  const ask = async () => {
    try {
      const got = await look(link.current);
      read.current = Date.now();
      setErr("");
      setFor(got);
      return got;
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) setOver(e.message);
      else setErr(messageOf(e));
      return null;
    }
  };

  useEffect(() => {
    // The link leaves the address bar at once, so that it is in no history,
    // no screenshot and no bookmark. It stays here until this page is left.
    const take = () => {
      const found = window.location.hash.slice(1);
      if (!found) return;
      window.history.replaceState(window.history.state, "", window.location.pathname);
      link.current = found;
      setOver("");
      void ask();
    };
    take();
    if (!link.current) setOver("This page is for opening a link that an owner of a workspace sent you, and there is no link here. If you opened one and then reloaded the page, open it again.");
    window.addEventListener("hashchange", take);
    return () => window.removeEventListener("hashchange", take);
  }, []);

  useEffect(() => {
    document.title = `${over ? "This link leads nowhere" : invited ? `Join ${invited.workspace}` : "Join"} · Zentik`;
  }, [over, invited]);

  const open = async (how: "made" | "shown") => {
    if (busy) return;
    if (!hasPasskeys()) return setErr(NO_PASSKEYS);
    setBusy(how);
    setErr("");
    try {
      const now = invited && Date.now() - read.current < FRESH ? invited : await ask();
      if (!now) return;
      let answer: unknown;
      try {
        answer =
          how === "made"
            ? fromMade((await navigator.credentials.create({ publicKey: toCreate(now.create) })) as PublicKeyCredential)
            : fromShown((await navigator.credentials.get({ publicKey: toShow(now.show) })) as PublicKeyCredential);
      } catch (e) {
        setErr(whyNot(e, how === "made" ? "make" : "show"));
        return;
      }
      await call("POST", "/sign-in/passkey/open", { link: link.current, [how]: answer });
      // Not a page to come back to: the link is used.
      window.location.replace("/");
      return;
    } catch (e) {
      setErr(messageOf(e));
      // What was asked may be too old by now. The next press asks again.
      read.current = 0;
    } finally {
      setBusy("");
    }
  };

  if (over) {
    return (
      <>
        <h1 className="head">This link leads nowhere</h1>
        <p className="sub" role="alert">
          {over}
        </p>
        <div className="actions">
          <a className="go" href="/sign-in">
            Sign in
          </a>
        </div>
      </>
    );
  }
  return (
    <>
      <h1 className="head">{invited ? `Join ${invited.workspace}` : "Join a workspace"}</h1>
      {invited ? (
        <p className="sub">
          You were added as {invited.name}. Make a passkey to sign in with: your device keeps it and asks for your face, your fingerprint or its PIN. There
          is no password.
        </p>
      ) : (
        <p className="sub" role="status">
          {err ? "The link could not be read." : "Reading your link."}
        </p>
      )}
      {invited && (
        <div className="actions">
          <button type="button" className="go" aria-disabled={busy !== ""} onClick={() => void open("made")}>
            {busy === "made" ? "Waiting for your device" : "Make a passkey"}
          </button>
          <button type="button" className="lnk" aria-disabled={busy !== ""} onClick={() => void open("shown")}>
            {busy === "shown" ? "Waiting for your device" : "Use the one I have here"}
          </button>
        </div>
      )}
      {err && (
        <p className="err" role="alert" style={{ marginTop: 14 }}>
          {err}
        </p>
      )}
      {!invited && err && (
        <div className="actions">
          <button type="button" className="go" onClick={() => void ask()}>
            Try again
          </button>
        </div>
      )}
      <noscript>
        <p className="err">Passkeys need JavaScript, which is off in this browser.</p>
      </noscript>
      {invited && <p className="hint">If you are not {invited.name}, do not go on: whoever opens this link signs in as them. Tell whoever sent it.</p>}
    </>
  );
}
