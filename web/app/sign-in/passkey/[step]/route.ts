// The browser's four questions about signing in with a passkey. Each goes to
// the tracker as it came: what a device answers is checked there and nowhere
// else. What comes back is passed on, except for a session, which goes into
// a cookie that scripts cannot read and is never in the answer.

import { type NextRequest, NextResponse } from "next/server";

import { ownPage } from "@/lib/oidc";
import { cookieOptions, endAtTracker, passkeySignIn, sessionCookie, trackerURL } from "@/lib/server";
import { SESSION_SECONDS } from "@/lib/signin";

export const dynamic = "force-dynamic";

const STEPS: Record<string, string> = { options: "/v1/sign-in/options", finish: "/v1/sign-in", look: "/v1/links/look", open: "/v1/links/open" };

// As much as the tracker reads of it.
const MAX_BODY = 24 * 1024;
const NO_STORE = { "cache-control": "no-store" };
const DOWN = "Zentik's server is not answering, so you are not signed in. Try again in a moment.";

function refuse(status: number, code: string, message: string) {
  return NextResponse.json({ error: { code, message } }, { status, headers: NO_STORE });
}

// Keeps no more than it will pass on, whatever length was promised. A little
// beyond that is read and dropped: a proxy that is still sending when the
// answer comes may cut the answer short.
async function read(req: NextRequest): Promise<Uint8Array<ArrayBuffer> | null> {
  const parts: Uint8Array[] = [];
  let size = 0;
  const reader = req.body?.getReader();
  for (;;) {
    const { done, value } = (await reader?.read()) ?? { done: true, value: undefined };
    if (done || !value) break;
    size += value.byteLength;
    if (size > 4 * MAX_BODY) {
      await reader?.cancel();
      return null;
    }
    if (size <= MAX_BODY) parts.push(value);
  }
  if (size > MAX_BODY) return null;
  const all = new Uint8Array(size);
  let at = 0;
  for (const part of parts) {
    all.set(part, at);
    at += part.byteLength;
  }
  return all;
}

export async function POST(req: NextRequest, ctx: { params: Promise<{ step: string }> }) {
  const { step } = await ctx.params;
  const body = await read(req);
  const p = passkeySignIn();
  const path = Object.hasOwn(STEPS, step) ? STEPS[step] : undefined;
  if (p.mode !== "on" || !path) return new NextResponse(null, { status: 404, headers: NO_STORE });
  // Only this site's own pages: another could otherwise sign somebody in as
  // whoever it likes, and read what they then write.
  if (!ownPage((n) => req.headers.get(n), p)) return refuse(403, "forbidden", "This request did not come from Zentik, so it was refused.");
  if (!body) return refuse(413, "too_large", "That is too large to accept.");
  let status: number;
  let said: { token?: unknown } | null;
  try {
    const res = await fetch(`${trackerURL()}${path}`, { method: "POST", headers: { "content-type": "application/json" }, body, cache: "no-store", redirect: "error", signal: AbortSignal.timeout(20_000) });
    status = res.status;
    said = await res.json();
  } catch {
    return refuse(502, "unreachable", DOWN);
  }
  if (status !== 201) return NextResponse.json(said, { status, headers: NO_STORE });
  if (typeof said?.token !== "string" || !/^[\w-]{43}$/.test(said.token)) return refuse(502, "unreachable", DOWN);
  // Whoever was signed in here before is signed out, not left behind.
  await endAtTracker(req.cookies.get(sessionCookie())?.value);
  const res = NextResponse.json({ signed_in: true }, { status: 201, headers: NO_STORE });
  res.cookies.set(sessionCookie(), said.token, cookieOptions(SESSION_SECONDS));
  return res;
}
