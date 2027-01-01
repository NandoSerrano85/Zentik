// Which sign-in this server offers, and how its cookies are named and set.
// Nothing here touches a request, so every rule in it is tested directly;
// see test/signin.test.ts.

import { createHmac } from "node:crypto";

import { tokenSafeURL } from "./local.ts";
import { readSettings, type Read } from "./oidc.ts";

export const PENDING_SECONDS = 10 * 60;
export const SESSION_SECONDS = 12 * 60 * 60;

export type Passkeys = { mode: "off" } | { mode: "on"; publicURL: string } | { mode: "fault"; fault: string };

// Signing in with a passkey, which the tracker makes and checks itself. It
// is asked for by name, and then it is the only way in: a setting for any
// other beside it is a fault, and signs nobody in.
export function passkeySignIn(): Passkeys {
  const env = process.env;
  const get = (name: string) => (env[name] ?? "").trim();
  const auth = get("ZENTIK_AUTH");
  // The tracker's two other ways, which need nothing said here.
  if (!auth || auth === "oidc" || auth === "dev") return { mode: "off" };
  const fault = (text: string): Passkeys => ({ mode: "fault", fault: text });
  if (auth !== "passkey") return fault('ZENTIK_AUTH must be what the tracker has: "passkey", "oidc" or "dev".');
  const other = Object.keys(env).filter((name) => get(name) && (name.startsWith("ZENTIK_OIDC_") || ["ZENTIK_DEV_SIGNIN", "ZENTIK_DEV_AUTH_SECRET", "ZENTIK_INSECURE_COOKIE"].includes(name)));
  if (other.length > 0) return fault(`ZENTIK_AUTH=passkey and ${other.sort().join(", ")} are both set. Choose one way to sign in, and take the other's settings away.`);
  // The tracker reads the same address, and is stricter about how it is
  // written: a passkey works at that one and at no other.
  const publicURL = tokenSafeURL(get("ZENTIK_PUBLIC_URL"));
  if (!publicURL || new URL(publicURL).pathname !== "/") {
    return fault("ZENTIK_PUBLIC_URL must be this app's own address with nothing after it: https, or http://localhost on this machine.");
  }
  // Read as a URL, a machine's number ends in a part of digits or in a bracket.
  if (/(^|\.)\d+$|\]$/.test(new URL(publicURL).hostname)) return fault("ZENTIK_PUBLIC_URL must be a name: browsers make no passkeys for a number. On this machine, use http://localhost.");
  if (get("ZENTIK_TRACKER_URL") && tokenSafeURL(get("ZENTIK_TRACKER_URL")) === null) {
    return fault("ZENTIK_TRACKER_URL must be an https address, or http on this machine: it is sent people's sessions.");
  }
  return { mode: "on", publicURL: new URL(publicURL).origin };
}

// Sign-in through a provider: off, on, or set up wrongly. Wrongly is its
// own answer, and signs nobody in.
export function providerSignIn(): Read {
  return passkeySignIn().mode === "off" ? readSettings(process.env) : { mode: "off" };
}

// With a provider or with passkeys, every cookie is marked Secure, always. Browsers send
// such a cookie over https, and over http only to this machine itself.
// Without one it is as before: Secure in production unless told otherwise.
export function secureCookies(): boolean {
  if (passkeySignIn().mode !== "off" || providerSignIn().mode !== "off") return true;
  return process.env.NODE_ENV === "production" && process.env.ZENTIK_INSECURE_COOKIE !== "1";
}

// A Secure cookie is named with "__Host-". A browser takes such a name only
// from this exact host, over a secure connection, for every path. So no
// other site under the same parent domain can plant a session or a sign-in
// in progress here, and a cookie it did plant under the plain name is not
// read.
const named = (name: string) => (secureCookies() ? `__Host-${name}` : name);

export const sessionCookie = () => named("zentik_session");
// The provider's ID token, kept only to tell the provider which session to
// end at sign-out. It is never sent to the tracker.
export const idCookie = () => named("zentik_id");
// The provider's sign-out address as it was when this session began, with
// this server's mark on it; see lib/oidc.ts.
export const outCookie = () => named("zentik_out");
// What a sign-in in progress must remember; see lib/oidc.ts.
export const pendingCookie = () => named("zentik_signin");

// Dev sign-in lets anyone be anyone. It is on only when asked for by name,
// and the tracker must be started in the same mode with the same secret.
//
// It is off whenever any setting for a sign-in provider or for passkeys is
// present, even a wrong one: a server meant for either never falls back to
// asking for a name.
export function devSignIn(): boolean {
  if (passkeySignIn().mode !== "off" || providerSignIn().mode !== "off") return false;
  if (!["", "dev"].includes((process.env.ZENTIK_AUTH ?? "").trim())) return false;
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

// How every cookie of this app is set. Removing one is setting it with no
// seconds left: a browser takes the removal of a "__Host-" cookie only when
// it carries the same marks.
export function cookieOptions(seconds: number) {
  return { httpOnly: true, sameSite: "lax" as const, secure: secureCookies(), path: "/", maxAge: seconds };
}
