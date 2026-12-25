// Server-side only: the session cookie and calls to the tracker API. The
// browser never talks to the tracker and never sees a token.

import { createHmac } from "node:crypto";
import { cookies, headers } from "next/headers";

import { fromThisMachine } from "./local.ts";

export const SESSION_COOKIE = "zentik_session";
const SESSION_SECONDS = 12 * 60 * 60;

export function trackerURL(): string {
  return (process.env.ZENTIK_TRACKER_URL ?? "http://127.0.0.1:8080").replace(/\/+$/, "");
}

// Dev sign-in lets anyone be anyone. It is on only when asked for by name,
// and the tracker must be started in the same mode with the same secret.
export function devSignIn(): boolean {
  return process.env.ZENTIK_DEV_SIGNIN === "1" && (process.env.ZENTIK_DEV_AUTH_SECRET ?? "").length >= 32;
}

// On, and asked for from this machine. A request that came through a proxy
// or under a public name gets no development sign-in, whatever the settings.
export async function devSignInHere(): Promise<boolean> {
  if (!devSignIn()) return false;
  const h = await headers();
  return fromThisMachine((name) => h.get(name));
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

export async function startSession(token: string): Promise<void> {
  (await cookies()).set(SESSION_COOKIE, token, {
    httpOnly: true,
    sameSite: "lax",
    secure: process.env.NODE_ENV === "production" && process.env.ZENTIK_INSECURE_COOKIE !== "1",
    path: "/",
    maxAge: SESSION_SECONDS,
  });
}

export async function endSession(): Promise<void> {
  (await cookies()).delete(SESSION_COOKIE);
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
