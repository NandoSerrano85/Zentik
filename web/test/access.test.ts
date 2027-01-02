import assert from "node:assert/strict";
import { test } from "node:test";

import { ROLES, ROLE_LABEL, ROLE_SAYS, accessTold, anyOf, holdersFor, mayEdit, mayOwn, opensPhrase, owners, projectOf, signInSaid } from "../lib/access.ts";
import { holderPhrase, rowState } from "../lib/format.ts";
import { rowOf } from "../lib/list.ts";
import { splitWaiting, waitingItems } from "../lib/proposals.ts";
import type { AccessEvent, Issue, Member, Person, Proposal, Role } from "../lib/types.ts";

const member = (name: string, role: Role | null, projects: string[] = ["CHK"], more: Partial<Member> = {}): Member => ({ id: name, name, kind: role ? "person" : "agent", role, projects, ...more });
const team = [member("Ana", "owner", ["CHK", "PAY"]), member("Bo", "approver"), member("Cam", "member", ["PAY"]), member("Vera", "viewer"), member("Gone", "member", [], { ended: true }), member("builder-1", null)];

test("every role has a name and says what it can do", () => {
  assert.deepEqual(ROLES, ["viewer", "member", "approver", "owner"]);
  for (const r of ROLES) assert.ok(ROLE_LABEL[r] && ROLE_SAYS[r], r);
});

test("who may edit, and who may manage people", () => {
  assert.deepEqual(team.filter((m) => m.kind === "person" && mayEdit(m)).map((m) => m.name), ["Ana", "Bo", "Cam", "Gone"]);
  assert.deepEqual(team.filter(mayOwn).map((m) => m.name), ["Ana"]);
  assert.deepEqual(owners([...team, member("Old", "owner", [], { ended: true })]), ["Ana"], "an owner whose access ended cannot help");
});

test("an issue is offered to people who edit and open its project, never to an agent", () => {
  assert.deepEqual(holdersFor(team, "CHK").map((m) => m.name), ["Ana", "Bo"]);
  assert.deepEqual(holdersFor(team, "PAY").map((m) => m.name), ["Ana", "Cam"]);
  assert.equal(projectOf("CHK-146"), "CHK");
});

test("names are listed as a teammate would say them", () => {
  assert.equal(anyOf([]), "");
  assert.equal(anyOf(["Ana"]), "Ana");
  assert.equal(anyOf(["Ana", "Bo"]), "Ana or Bo");
  assert.equal(anyOf(["Ana", "Bo", "Cam"]), "Ana, Bo or Cam");
});

test("which projects somebody opens", () => {
  const projects = [{ key: "CHK", name: "Checkout" }, { key: "PAY", name: "Payroll" }] as never;
  assert.equal(opensPhrase({ all_projects: true, projects: [] }, projects), "Every project");
  assert.equal(opensPhrase({ all_projects: false, projects: ["CHK", "PAY"] }, projects), "Checkout, Payroll");
  assert.equal(opensPhrase({ all_projects: false, projects: ["NEW"] }, projects), "NEW", "a project made since the page was read");
  assert.equal(opensPhrase({ all_projects: false, projects: [] }, projects), "None");
});

test("a change of access is told with the old value beside the new", () => {
  const cam = { id: "Cam", name: "Cam" } as Person;
  const tellers = { me: "Ana", members: new Map(team.map((m) => [m.id, m])) };
  const event = (kind: AccessEvent["kind"], actor_id: string, changes: AccessEvent["changes"] = []): AccessEvent => ({ number: 1, kind, actor_id, changes, at: "2026-12-30T10:00:00Z" });
  const told = accessTold(event("changed", "Ana", [{ field: "role", old: "member", new: "approver" }, { field: "projects", old: "PAY", new: "every project" }]), cam, tellers);
  assert.equal(told.who, "You changed Cam’s access");
  assert.deepEqual(told.lines, [
    { kind: "del", label: "Role", value: "Member" },
    { kind: "add", label: "Role", value: "Approver" },
    { kind: "del", label: "Projects", value: "PAY" },
    { kind: "add", label: "Projects", value: "Every project" },
  ]);
  assert.equal(accessTold(event("added", "Bo"), cam, tellers).who, "Bo added Cam");
  assert.equal(accessTold(event("added", "Cam"), cam, tellers).who, "Cam made the workspace");
  assert.equal(accessTold(event("ended", "Cam"), cam, tellers).who, "Cam ended their own access");
  assert.equal(accessTold(event("restored", "Ana"), cam, tellers).who, "You gave Cam access again");
  assert.equal(accessTold(event("changed", "Bo"), { id: "Ana", name: "Ana" } as Person, tellers).who, "Bo changed your access");
});

test("work that waits on something hidden says so, and never names it", () => {
  const row = { key: "CHK-9", status: "ready", assignee_id: null, blocked_by: [] as string[], hidden_blockers: 1, status_changed_at: "2026-12-30T10:00:00Z", waiting: false } as const;
  const ctx = { holder: undefined, hasAgents: true, now: null };
  assert.deepEqual(rowState({ ...row, blocked_by: [] }, ctx), { text: "Blocked by work you cannot open", tone: "blocked" });
  assert.equal(rowState({ ...row, blocked_by: ["CHK-1"], hidden_blockers: 2 }, ctx).text, "Blocked by CHK-1 and 2 more");
  assert.notEqual(rowState({ ...row, blocked_by: [], hidden_blockers: 0 }, ctx).tone, "blocked");
  assert.equal(rowOf({ hidden_blockers: 2, blocked_by: [] } as unknown as Issue).hidden_blockers, 2, "a changed issue keeps it in the list");
});

test("somebody who can no longer work on what they hold still holds it, and it says so", () => {
  const [ana, bo, cam, vera, gone, builder] = team;
  assert.equal(holderPhrase(gone, "in_progress", true, "CHK"), "Gone, whose access has ended");
  assert.equal(holderPhrase(vera, "in_progress", true, "CHK"), "Vera, who can no longer work on it");
  assert.equal(holderPhrase(cam, "in_progress", true, "CHK"), "Cam, who can no longer work on it");
  assert.equal(holderPhrase(bo, "in_progress", true, "CHK"), "Bo");
  assert.equal(holderPhrase(ana, "in_progress", true, "PAY"), "Ana");
  assert.equal(holderPhrase(builder, "in_progress", true, "CHK"), "builder-1, agent");
});

test("an identifier that was put right is told as it was and as it is", () => {
  const tellers = { me: "Ana", members: new Map(team.map((m) => [m.id, m])) };
  const e: AccessEvent = { number: 2, kind: "changed", actor_id: "Ana", changes: [{ field: "sign_in", old: "every project", new: "right" }], at: "2026-12-30T10:00:00Z" };
  assert.deepEqual(accessTold(e, { id: "Cam", name: "Cam" } as Person, tellers).lines, [
    { kind: "del", label: "Sign-in", value: "every project" },
    { kind: "add", label: "Sign-in", value: "right" },
  ]);
});

test("nothing is said to need a viewer", () => {
  const change = { id: "1", kind: "close", agent: "builder-1", issue: "CHK-1", state: "waiting", expires_at: "2026-12-30T10:10:00Z" };
  const question = { key: "CHK-2", waiting: true, claimed_by: "builder-1" };
  const items = waitingItems([change] as never, [question] as never);
  assert.equal(items.length, 2);
  assert.deepEqual(splitWaiting(items, false, false), { mine: [], approvers: [items.find((w) => w.kind === "change")] });
  assert.deepEqual(splitWaiting(items, false, true).mine.map((w) => w.kind), ["question"]);
});

test("history says who made a sign-in link, and that it was opened", () => {
  const cam = { id: "Cam", name: "Cam" } as Person;
  const ana = { id: "Ana", name: "Ana" } as Person;
  const tellers = { me: "Ana", members: new Map(team.map((m) => [m.id, m])) };
  const who = (kind: AccessEvent["kind"], actor_id: string, about: Person) => accessTold({ number: 1, kind, actor_id, changes: [], at: "2027-01-01T10:00:00Z" }, about, tellers).who;
  assert.equal(who("link_made", "Ana", cam), "You made Cam a sign-in link");
  assert.equal(who("link_made", "Bo", ana), "Bo made you a sign-in link");
  assert.equal(who("link_opened", "Cam", cam), "Cam opened their sign-in link");
  assert.equal(who("link_opened", "Ana", ana), "You opened your sign-in link");
  // An owner makes none for themselves: this one is the operator's.
  assert.equal(who("link_made", "Cam", cam), "Whoever runs this server made Cam a sign-in link");
  assert.equal(who("link_made", "Ana", ana), "Whoever runs this server made you a sign-in link");
});

// After a move from a provider nobody has a passkey yet, and the page is
// where the owner sees whom to send a link.
test("an owner reads how each person signs in, and who needs a link", () => {
  const now = new Date("2027-01-01T10:00:00Z");
  const said = (more: Partial<Person>, isMe = false, anotherOwner = true) => signInSaid({ ended_at: null, link_until: null, signs_in: null, ...more } as Person, isMe, anotherOwner, now);
  const makeOne = /Make them a sign-in link\.$/;
  assert.deepEqual(said({ signs_in: "passkey" }), { says: "With a passkey", help: "" });
  assert.match(said({ signs_in: "passkey" }, true).help, /ends this passkey/);
  assert.match(said({ signs_in: "passkey" }, true, false).help, /nobody else here can make you a new link/);
  assert.equal(said({ signs_in: "provider" }).says, "None that works here");
  assert.equal(said({}).says, "None, so they cannot sign in");
  assert.match(said({ signs_in: "link", link_until: "2027-01-02T10:00:00Z" }).says, /^Waiting/);
  assert.match(said({ signs_in: "link", link_until: "2027-01-01T09:00:00Z" }).says, /ran out/);
  assert.match(said({ signs_in: "link" }).says, /was stopped/);
  for (const needs of [{ signs_in: "provider" }, {}, { signs_in: "link" }, { signs_in: "link", link_until: "2027-01-01T09:00:00Z" }] as Partial<Person>[]) {
    assert.match(said(needs).help, makeOne, JSON.stringify(needs));
    assert.doesNotMatch(said({ ...needs, ended_at: "2027-01-01T09:30:00Z" }).help, makeOne, "access that ended is given back first");
  }
});
