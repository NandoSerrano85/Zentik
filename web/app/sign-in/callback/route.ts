// Where the provider sends a person back. Everything in this request is
// untrusted until its state matches the cookie this browser was given; see
// lib/oidc.ts. A session begins only with a token the tracker has taken.

import { type NextRequest, NextResponse } from "next/server";

import { finish, type Problem } from "@/lib/oidc";
import { ID_COOKIE, PENDING_COOKIE, SESSION_COOKIE, cookieOptions, providerEndpoints, providerSignIn, trackerTakes } from "@/lib/server";

export const dynamic = "force-dynamic";

const NO_STORE = { "cache-control": "no-store" };

export async function GET(req: NextRequest) {
  const p = providerSignIn();
  if (p.mode !== "on") return new NextResponse(null, { status: 404, headers: NO_STORE });
  const { settings } = p;
  const done = (path: string) => {
    const res = NextResponse.redirect(`${settings.publicURL}${path}`, { status: 303, headers: NO_STORE });
    // One answer per sign-in: the cookie is spent whatever happened.
    res.cookies.set(PENDING_COOKIE, "", { ...cookieOptions(0, "/sign-in") });
    return res;
  };
  const failed = (problem: Problem) => done(`/sign-in?problem=${problem}`);

  const endpoints = await providerEndpoints(settings);
  if (!endpoints) return failed("provider");
  const q = req.nextUrl.searchParams;
  const got = await finish(settings, endpoints, { code: q.get("code"), state: q.get("state"), error: q.get("error") }, req.cookies.get(PENDING_COOKIE)?.value);
  if (!got.ok) return failed(got.problem);
  const taken = await trackerTakes(got.token);
  if (taken !== "yes") return failed(taken === "no" ? "refused" : "server");

  const res = done("/");
  res.cookies.set(SESSION_COOKIE, got.token, cookieOptions(got.seconds));
  if (got.idToken) res.cookies.set(ID_COOKIE, got.idToken, cookieOptions(got.seconds));
  else res.cookies.set(ID_COOKIE, "", cookieOptions(0));
  return res;
}
