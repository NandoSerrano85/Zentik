// Begins a sign-in: remembers a state and a PKCE verifier in a cookie
// scripts cannot read, and sends the person to the provider.

import { type NextRequest, NextResponse } from "next/server";

import { begin, ownPage } from "@/lib/oidc";
import { PENDING_SECONDS, cookieOptions, pendingCookie, providerFound, providerSignIn } from "@/lib/server";

export const dynamic = "force-dynamic";

const NO_STORE = { "cache-control": "no-store" };

export async function POST(req: NextRequest) {
  const p = providerSignIn();
  if (p.mode !== "on") return new NextResponse(null, { status: 404, headers: NO_STORE });
  // Only this site's own sign-in page starts a sign-in.
  if (!ownPage((n) => req.headers.get(n), p.settings)) return new NextResponse(null, { status: 403, headers: NO_STORE });
  const found = await providerFound(p.settings);
  if (!found.ok) return NextResponse.redirect(`${p.settings.publicURL}/sign-in?problem=${found.problem}`, { status: 303, headers: NO_STORE });
  const { url, cookie } = begin(p.settings, found.endpoints);
  const res = NextResponse.redirect(url, { status: 303, headers: NO_STORE });
  res.cookies.set(pendingCookie(), cookie, cookieOptions(PENDING_SECONDS));
  return res;
}
