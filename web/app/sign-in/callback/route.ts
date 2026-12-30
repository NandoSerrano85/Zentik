// Where the provider sends a person back. Everything in this request is
// untrusted until its state matches the cookie this browser was given; see
// lib/oidc.ts. A session begins only with a token the tracker has taken.

import { type NextRequest, NextResponse } from "next/server";

import { callerOf, finish, gate, keepSignOut, type Problem } from "@/lib/oidc";
import { cookieOptions, idCookie, logOnce, outCookie, pendingCookie, providerFound, providerSignIn, sessionCookie, trackerTakes } from "@/lib/server";

export const dynamic = "force-dynamic";

const NO_STORE = { "cache-control": "no-store" };
// One for the whole server: how many codes it trades a minute, for one
// caller and in all, and which sign-ins have had theirs.
const mayTrade = gate();

export async function GET(req: NextRequest) {
  const p = providerSignIn();
  if (p.mode !== "on") return new NextResponse(null, { status: 404, headers: NO_STORE });
  const { settings } = p;
  // matched: the answer was to the sign-in in this browser's cookie, so
  // that sign-in is over whatever happened and its cookie is spent. An
  // answer from anywhere else leaves a sign-in in progress as it was.
  const done = (path: string, matched: boolean) => {
    const res = NextResponse.redirect(`${settings.publicURL}${path}`, { status: 303, headers: NO_STORE });
    if (matched) res.cookies.set(pendingCookie(), "", cookieOptions(0));
    return res;
  };
  const failed = (problem: Problem, matched: boolean) => done(`/sign-in?problem=${problem}`, matched);

  const q = req.nextUrl.searchParams;
  const back = { code: q.get("code"), state: q.get("state"), error: q.get("error") };
  const caller = callerOf((name) => req.headers.get(name));
  const got = await finish(settings, () => providerFound(settings), back, req.cookies.get(pendingCookie())?.value, fetch, (state) => mayTrade(state, caller));
  if (!got.ok) {
    logOnce(got.why);
    return failed(got.problem, got.matched);
  }
  const taken = await trackerTakes(got.token);
  if (taken !== "yes") return failed(taken === "no" ? "refused" : "server", true);

  const res = done("/", true);
  res.cookies.set(sessionCookie(), got.token, cookieOptions(got.seconds));
  res.cookies.set(idCookie(), got.idToken, cookieOptions(got.idToken ? got.seconds : 0));
  res.cookies.set(outCookie(), keepSignOut(settings, got.endSession), cookieOptions(got.seconds));
  return res;
}
