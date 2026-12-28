// Server-side only: the session cookie and calls to the tracker API. The
// browser never talks to the tracker and never sees a token.

import { cookies, headers } from "next/headers";

import { fromThisMachine, tokenSafeURL } from "./local.ts";
import { discover, type Endpoints, type Settings } from "./oidc.ts";
import { ID_COOKIE, SESSION_COOKIE, SESSION_SECONDS, cookieOptions, devSignIn } from "./signin.ts";
import type { Inbox } from "./types.ts";

export { ID_COOKIE, PENDING_COOKIE, PENDING_SECONDS, SESSION_COOKIE, cookieOptions, devSignIn, providerSignIn, secureCookies, signDevToken } from "./signin.ts";

let found: { issuer: string; at: number; endpoints: Endpoints } | null = null;
const KEEP_MS = 10 * 60 * 1000;

// The provider's addresses, read from the provider and kept for ten
// minutes. A failed read is not kept: the next person tries again.
export async function providerEndpoints(s: Settings): Promise<Endpoints | null> {
  if (found && found.issuer === s.issuer && Date.now() - found.at < KEEP_MS) return found.endpoints;
  const endpoints = await discover(s);
  if (endpoints) found = { issuer: s.issuer, at: Date.now(), endpoints };
  return endpoints;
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
  (await cookies()).set(SESSION_COOKIE, token, cookieOptions(SESSION_SECONDS));
}

// Returns the ID token that was kept, for the provider's own sign-out.
export async function endSession(): Promise<string> {
  const jar = await cookies();
  const id = jar.get(ID_COOKIE)?.value ?? "";
  jar.delete(SESSION_COOKIE);
  jar.delete(ID_COOKIE);
  return id;
}

// Whether the tracker takes this token: 200 or 403 (a login it knows, an
// agent's included) is yes, 401 is no, anything else is "not answering".
export async function trackerTakes(token: string): Promise<"yes" | "no" | "unreachable"> {
  try {
    const res = await fetch(`${trackerURL()}/v1/me`, {
      headers: { authorization: `Bearer ${token}` },
      cache: "no-store",
      redirect: "error",
      signal: AbortSignal.timeout(10_000),
    });
    await res.body?.cancel().catch(() => undefined);
    if (res.status === 200 || res.status === 403) return "yes";
    return res.status === 401 ? "no" : "unreachable";
  } catch {
    return "unreachable";
  }
}

export async function sessionToken(): Promise<string | null> {
  return (await cookies()).get(SESSION_COOKIE)?.value ?? null;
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
