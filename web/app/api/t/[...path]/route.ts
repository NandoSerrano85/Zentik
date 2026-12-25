// The browser's one door to the tracker. It adds the signed-in person's
// token, which lives in a cookie scripts cannot read, and passes the request
// through. Nothing here decides who may see what; the tracker does.

import { type NextRequest, NextResponse } from "next/server";

import { sameOrigin } from "@/lib/origin";
import { SESSION_COOKIE, trackerURL } from "@/lib/server";

const MAX_BODY = 20 * 1024 * 1024;

function refuse(status: number, code: string, message: string) {
  return NextResponse.json({ error: { code, message } }, { status, headers: { "cache-control": "no-store" } });
}

async function pass(req: NextRequest, ctx: { params: Promise<{ path: string[] }> }) {
  if (req.method !== "GET" && !sameOrigin((n) => req.headers.get(n))) {
    return refuse(403, "forbidden", "This request did not come from Zentik, so it was refused.");
  }
  const token = req.cookies.get(SESSION_COOKIE)?.value;
  if (!token) return refuse(401, "unauthenticated", "Sign in first.");

  const { path } = await ctx.params;
  const url = `${trackerURL()}/v1/${path.map(encodeURIComponent).join("/")}${req.nextUrl.search}`;
  const headers: Record<string, string> = { authorization: `Bearer ${token}` };
  let body: ArrayBuffer | undefined;
  if (req.method !== "GET" && req.method !== "DELETE") {
    if (Number(req.headers.get("content-length") ?? 0) > MAX_BODY) {
      return refuse(413, "too_large", "That is too large to accept. Send less at once.");
    }
    body = await req.arrayBuffer();
    if (body.byteLength > MAX_BODY) return refuse(413, "too_large", "That is too large to accept. Send less at once.");
    headers["content-type"] = req.headers.get("content-type") ?? "application/json";
  }
  let res: Response;
  try {
    res = await fetch(url, { method: req.method, headers, body, cache: "no-store", redirect: "manual" });
  } catch {
    return refuse(502, "unreachable", "Zentik's server is not answering. Nothing was changed. Try again in a moment.");
  }
  return new NextResponse(res.body, {
    status: res.status,
    headers: { "content-type": res.headers.get("content-type") ?? "application/json", "cache-control": "no-store" },
  });
}

export { pass as GET, pass as POST, pass as PATCH, pass as PUT, pass as DELETE };
