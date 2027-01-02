// Server-side only: the session cookie and calls to the tracker API. The
// browser never talks to the tracker and never sees a token.

import { cookies, headers } from "next/headers";

import { fromThisMachine, tokenSafeURL } from "./local.ts";
import { discover, remembering, trackerTakes as takes, type Found, type Read, type Settings } from "./oidc.ts";
import { SESSION_SECONDS, cookieOptions, devSignIn, idCookie, outCookie, passkeySignIn as readPasskeys, providerSignIn as readProvider, sessionCookie, type Passkeys } from "./signin.ts";
import type { Inbox } from "./types.ts";

export { PENDING_SECONDS, cookieOptions, devSignIn, idCookie, outCookie, pendingCookie, secureCookies, sessionCookie, signDevToken } from "./signin.ts";

// What the server's log is told when sign-in cannot work as set up. People
// are told only that it cannot; the reason is for whoever runs the server.
// Each reason is said once, not on every visit.
const said = new Set<string>();
export function logOnce(why: string | undefined): void {
  if (!why || said.has(why) || said.size > 50) return;
  said.add(why);
  console.error(`Zentik sign-in: ${why}`);
}

export function providerSignIn(): Read {
  const p = readProvider();
  if (p.mode === "fault") logOnce(p.fault);
  return p;
}

export function passkeySignIn(): Passkeys {
  const p = readPasskeys();
  if (p.mode === "fault") logOnce(p.fault);
  return p;
}

// Ends a passkey's session at the tracker, which keeps them. When it does not
// answer, the session is gone from this browser all the same, nobody holds it
// any more, and it runs out by itself.
export async function endAtTracker(token: string | undefined): Promise<void> {
  if (!token || passkeySignIn().mode !== "on") return;
  try {
    const res = await fetch(`${trackerURL()}/v1/sign-out`, { method: "POST", headers: { authorization: `Bearer ${token}` }, cache: "no-store", redirect: "error", signal: AbortSignal.timeout(5000) });
    if (res.status === 204) return;
  } catch {
    // Said below.
  }
  console.error("Zentik sign-in: a session could not be ended at the tracker when somebody signed out. It runs out by itself within 12 hours.");
}

let provider: { issuer: string; read: () => Promise<Found> } | null = null;

// The provider's addresses, read from the provider and remembered; see
// remembering in lib/oidc.ts for how long and why.
export async function providerFound(s: Settings): Promise<Found> {
  if (!provider || provider.issuer !== s.issuer) provider = { issuer: s.issuer, read: remembering(() => discover(s)) };
  const found = await provider.read();
  if (!found.ok && found.problem === "setup") logOnce(found.why);
  return found;
}

export function trackerURL(): string {
  return (process.env.ZENTIK_TRACKER_URL ?? "http://127.0.0.1:8080").replace(/\/+$/, "");
}

// On, and asked for from this machine. A request that came through a proxy
// or under a public name gets no development sign-in, whatever the settings.
export async function devSignInHere(): Promise<boolean> {
  if (!devSignIn()) return false;
  const h = await headers();
  return fromThisMachine((name) => h.get(name));
}

export async function startSession(token: string): Promise<void> {
  (await cookies()).set(sessionCookie(), token, cookieOptions(SESSION_SECONDS));
}

// Returns what was kept for the provider's own sign-out: the ID token, and
// the address to take it to.
export async function endSession(): Promise<{ idToken: string; out: string }> {
  const jar = await cookies();
  const kept = { idToken: jar.get(idCookie())?.value ?? "", out: jar.get(outCookie())?.value ?? "" };
  for (const name of [sessionCookie(), idCookie(), outCookie()]) jar.set(name, "", cookieOptions(0));
  return kept;
}

export const trackerTakes = (token: string) => takes(trackerURL(), token);

export async function sessionToken(): Promise<string | null> {
  return (await cookies()).get(sessionCookie())?.value ?? null;
}

export interface Reply<T> {
  status: number; // 0 when the tracker could not be reached
  data: T | null;
  error: { code: string; field?: string; message: string } | null;
}

const UNREACHABLE = { code: "unreachable", message: "Zentik's server is not answering. Nothing was changed. Try again in a moment." };

export async function tracker<T>(path: string, init?: { method?: string; json?: unknown }): Promise<Reply<T>> {
  const token = await sessionToken();
  if (!token) return { status: 401, data: null, error: { code: "unauthenticated", message: "Sign in first." } };
  let res: Response;
  try {
    res = await fetch(`${trackerURL()}/v1${path}`, {
      method: init?.method ?? "GET",
      headers: { authorization: `Bearer ${token}`, ...(init?.json === undefined ? {} : { "content-type": "application/json" }) },
      body: init?.json === undefined ? undefined : JSON.stringify(init.json),
      cache: "no-store",
    });
  } catch {
    return { status: 0, data: null, error: UNREACHABLE };
  }
  const body = await res.json().catch(() => null);
  if (!res.ok) return { status: res.status, data: null, error: body?.error ?? { code: "internal", message: "Something went wrong on our side. Nothing was changed. Try again in a moment." } };
  return { status: res.status, data: body as T, error: null };
}

// The approval service is the MCP server's own door for people: it lists
// what agents proposed and takes a person's decision. This app sends it the
// signed-in person's token and nothing else; the MCP server asks the tracker
// who that is, and applies an approved change itself.
//
// Returns "" when no approval service is set, and null when the address
// set may not be handed a token (see tokenSafeURL).
export function approvalsURL(): string | null {
  const set = (process.env.ZENTIK_APPROVALS_URL ?? "").trim();
  if (!set) return "";
  return tokenSafeURL(set);
}

const NO_APPROVALS = "The approval service is not answering, so changes that agents proposed cannot be shown or decided. Nothing was changed. Try again in a moment.";
const BAD_APPROVALS = "ZENTIK_APPROVALS_URL must be an https address, or http on this machine. Nothing is sent to it until it is.";

export async function approvals<T>(path: string, init?: { method?: string; json?: unknown }): Promise<Reply<T>> {
  const base = approvalsURL();
  if (base === null) return { status: 0, data: null, error: { code: "unavailable", message: BAD_APPROVALS } };
  if (base === "") return { status: 404, data: null, error: { code: "not_found", message: "No approval service is set up on this server." } };
  const token = await sessionToken();
  if (!token) return { status: 401, data: null, error: { code: "unauthenticated", message: "Sign in first." } };
  let res: Response;
  try {
    res = await fetch(`${base}/v1${path}`, {
      method: init?.method ?? "GET",
      headers: { authorization: `Bearer ${token}`, ...(init?.json === undefined ? {} : { "content-type": "application/json" }) },
      body: init?.json === undefined ? undefined : JSON.stringify(init.json),
      cache: "no-store",
      redirect: "error", // a token is never carried to another address
      signal: AbortSignal.timeout(20_000),
    });
  } catch {
    return { status: 0, data: null, error: { code: "unavailable", message: NO_APPROVALS } };
  }
  const body = await res.json().catch(() => null);
  if (!res.ok) return { status: res.status, data: null, error: body?.error ?? { code: "internal", message: NO_APPROVALS } };
  return { status: res.status, data: body as T, error: null };
}

// What waits on a person in one workspace. A fault is said on the page; it
// never reads as "nothing needs you".
export async function loadInbox(workspace: string): Promise<Inbox> {
  if (approvalsURL() === "") return { on: false, may_decide: false, proposals: [], fault: "" };
  const got = await approvals<{ may_decide: boolean; proposals: Inbox["proposals"] }>(`/workspaces/${encodeURIComponent(workspace)}/proposals`);
  if (!got.data) return { on: true, may_decide: false, proposals: [], fault: got.error?.message ?? NO_APPROVALS };
  return { on: true, may_decide: got.data.may_decide === true, proposals: Array.isArray(got.data.proposals) ? got.data.proposals : [], fault: "" };
}
