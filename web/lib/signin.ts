// Which sign-in this server offers, and how its cookies are set. Nothing
// here touches a request, so every rule in it is tested directly; see
// test/signin.test.ts.

import { createHmac } from "node:crypto";

import { readSettings, type Read } from "./oidc.ts";

export const SESSION_COOKIE = "zentik_session";
// The provider's ID token, kept only to tell the provider which session to
// end at sign-out. It is never sent to the tracker.
export const ID_COOKIE = "zentik_id";
// What a sign-in in progress must remember; see lib/oidc.ts.
export const PENDING_COOKIE = "zentik_signin";
export const PENDING_SECONDS = 10 * 60;
export const SESSION_SECONDS = 12 * 60 * 60;

// Sign-in through a provider: off, on, or set up wrongly. Wrongly is its
// own answer, and signs nobody in.
export function providerSignIn(): Read {
  return readSettings(process.env);
}

// Cookies are sent over https only, except where this app itself is
// reached over http on this machine.
export function secureCookies(): boolean {
  const p = providerSignIn();
  if (p.mode === "on") return p.settings.publicURL.startsWith("https:");
  return process.env.NODE_ENV === "production" && process.env.ZENTIK_INSECURE_COOKIE !== "1";
}

// Dev sign-in lets anyone be anyone. It is on only when asked for by name,
// and the tracker must be started in the same mode with the same secret.
//
// It is off whenever any setting for a sign-in provider is present, even a
// wrong one: a server meant for a provider never falls back to asking for
// a name.
export function devSignIn(): boolean {
  if (providerSignIn().mode !== "off") return false;
  return process.env.ZENTIK_DEV_SIGNIN === "1" && (process.env.ZENTIK_DEV_AUTH_SECRET ?? "").length >= 32;
}

const b64 = (s: string | Buffer) => Buffer.from(s).toString("base64url");

export function signDevToken(subject: string, name: string): string {
  const secret = process.env.ZENTIK_DEV_AUTH_SECRET ?? "";
  if (!devSignIn()) throw new Error("dev sign-in is off");
  const now = Math.floor(Date.now() / 1000);
  const head = b64(JSON.stringify({ alg: "HS256", typ: "JWT" }));
  const body = b64(JSON.stringify({ iss: "zentik-dev", aud: "zentik-tracker", sub: subject, name, iat: now, exp: now + SESSION_SECONDS }));
  const sig = createHmac("sha256", secret).update(`${head}.${body}`).digest("base64url");
  return `${head}.${body}.${sig}`;
}

export function cookieOptions(seconds: number, path = "/") {
  return { httpOnly: true, sameSite: "lax" as const, secure: secureCookies(), path, maxAge: seconds };
}
