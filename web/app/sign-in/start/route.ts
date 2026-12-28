// Begins a sign-in: remembers a state and a PKCE verifier in a cookie
// scripts cannot read, and sends the person to the provider.

import { type NextRequest, NextResponse } from "next/server";

import { begin } from "@/lib/oidc";
import { sameOrigin } from "@/lib/origin";
import { PENDING_COOKIE, PENDING_SECONDS, cookieOptions, providerEndpoints, providerSignIn } from "@/lib/server";

export const dynamic = "force-dynamic";

const NO_STORE = { "cache-control": "no-store" };

export async function POST(req: NextRequest) {
  const p = providerSignIn();
  if (p.mode !== "on") return new NextResponse(null, { status: 404, headers: NO_STORE });
  // Only this site's own sign-in page starts a sign-in.
  if (!sameOrigin((n) => req.headers.get(n))) return new NextResponse(null, { status: 403, headers: NO_STORE });
  const endpoints = await providerEndpoints(p.settings);
  if (!endpoints) return NextResponse.redirect(`${p.settings.publicURL}/sign-in?problem=provider`, { status: 303, headers: NO_STORE });
  const { url, cookie } = begin(p.settings, endpoints);
  const res = NextResponse.redirect(url, { status: 303, headers: NO_STORE });
  res.cookies.set(PENDING_COOKIE, cookie, cookieOptions(PENDING_SECONDS, "/sign-in"));
  return res;
}
