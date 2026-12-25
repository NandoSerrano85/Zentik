// The browser's door to the approval inbox: what agents proposed in one
// workspace, and a person's decision on one proposal. The decision goes to
// the MCP server's approval service with the signed-in person's own token.
// Nothing here decides who may approve: the MCP server asks the tracker,
// and the tracker checks the same token again before it writes.
//
// Only three requests exist. There is no way to decide several at once.

import { type NextRequest, NextResponse } from "next/server";

import { sameOrigin } from "@/lib/origin";
import { approvals, loadInbox } from "@/lib/server";

const WORKSPACE = /^[a-z0-9-]{3,40}$/;
const CHANGE = /^chg_[A-Za-z0-9_-]{8,40}$/;
const MAX_NOTE_BODY = 16 * 1024;

type Ctx = { params: Promise<{ workspace: string; rest?: string[] }> };

function answer(status: number, body: unknown) {
  return NextResponse.json(body, { status, headers: { "cache-control": "no-store" } });
}
const refuse = (status: number, code: string, message: string, field = "") => answer(status, { error: { code, field, message } });

export async function GET(_: NextRequest, ctx: Ctx) {
  const { workspace, rest = [] } = await ctx.params;
  if (!WORKSPACE.test(workspace) || rest.length > 0) return refuse(404, "not_found", "There is nothing at this address.");
  return answer(200, await loadInbox(workspace));
}

export async function POST(req: NextRequest, ctx: Ctx) {
  if (!sameOrigin((n) => req.headers.get(n))) return refuse(403, "forbidden", "This request did not come from Zentik, so it was refused.");
  const { workspace, rest = [] } = await ctx.params;
  const [id, verb] = rest;
  if (!WORKSPACE.test(workspace) || rest.length !== 2 || !CHANGE.test(id ?? "") || (verb !== "approve" && verb !== "reject")) {
    return refuse(404, "not_found", "There is nothing at this address.");
  }
  let json: unknown;
  if (verb === "reject") {
    if (Number(req.headers.get("content-length") ?? 0) > MAX_NOTE_BODY) return refuse(413, "too_large", "That note is too long. Say it in fewer words.", "note");
    const raw = await req.text();
    if (raw.length > MAX_NOTE_BODY) return refuse(413, "too_large", "That note is too long. Say it in fewer words.", "note");
    let note = "";
    try {
      note = String((JSON.parse(raw) as { note?: unknown })?.note ?? "");
    } catch {
      /* treated as no note */
    }
    if (!note.trim()) return refuse(422, "invalid", "Write a note first, so the agent knows what to do instead.", "note");
    json = { note };
  }
  const got = await approvals<unknown>(`/workspaces/${workspace}/proposals/${id}/${verb}`, { method: "POST", json });
  if (!got.data) return answer(got.status >= 400 ? got.status : 502, { error: got.error });
  return answer(200, got.data);
}
