// Who may do what, in words, and what an owner reads of it. The tracker
// decides and refuses; this only keeps the screen from offering what it
// would refuse.

import { untilPhrase } from "./format.ts";
import type { Line, Tellers, Told } from "./history.ts";
import type { AccessEvent, Member, Person, Project, Role } from "./types.ts";

export const ROLES: Role[] = ["viewer", "member", "approver", "owner"];

export const ROLE_LABEL: Record<Role, string> = { viewer: "Viewer", member: "Member", approver: "Approver", owner: "Owner" };

export const ROLE_SAYS: Record<Role, string> = {
  viewer: "Reads. Changes nothing.",
  member: "Writes and edits issues, comments, and answers agents.",
  approver: "Also approves or rejects what agents propose.",
  owner: "Also manages people, projects and GitHub, and opens every project.",
};

export const mayEdit = (m: Member) => m.role !== "viewer";
export const mayOwn = (m: Member) => m.role === "owner";

export function projectOf(issueKey: string): string {
  return issueKey.slice(0, issueKey.lastIndexOf("-"));
}

// Whom an issue can be given to: a person who edits, and opens its project.
export function holdersFor(members: Iterable<Member>, project: string): Member[] {
  return [...members].filter((m) => m.kind === "person" && mayHold(m, project));
}

export function owners(members: Member[]): string[] {
  return members.filter((m) => mayOwn(m) && !m.ended).map((m) => m.name);
}

// "Ana R.", "Ana R. or Bo", "Ana R., Bo or Cam"
export function anyOf(names: string[]): string {
  return names.length < 2 ? names.join("") : `${names.slice(0, -1).join(", ")} or ${names.at(-1)}`;
}

export function roleOf(p: { role?: Role | null }): string {
  return p.role ? ROLE_LABEL[p.role] : "Agent";
}

export function opensPhrase(p: Pick<Person, "all_projects" | "projects">, projects: Project[]): string {
  if (p.all_projects) return "Every project";
  return p.projects.map((key) => projects.find((x) => x.key === key)?.name ?? key).join(", ") || "None";
}

// Whether somebody who holds an issue can still work on it. An agent that
// cannot is made to let go; a person keeps it until somebody hands it on.
export function mayHold(m: Member, project: string): boolean {
  return !m.ended && mayEdit(m) && (m.projects ?? []).includes(project);
}

const ACCESS_LABEL: Record<string, string> = { role: "Role", projects: "Projects", sign_in: "Sign-in" };

function valueOf(field: string, v: unknown): string {
  const text = String(v ?? "");
  if (field === "role") return ROLE_LABEL[text as Role] ?? text;
  if (field === "sign_in") return text;
  return text === "every project" ? "Every project" : text;
}

export function accessTold(e: AccessEvent, about: Person, t: Tellers): Told {
  const actor = e.actor_id === t.me ? "You" : t.members.get(e.actor_id)?.name ?? "Someone who has left";
  const whom = about.id === t.me ? "your" : `${about.name}\u2019s`;
  const self = about.id === e.actor_id;
  const lines = e.changes.flatMap((c): Line[] => {
    const label = ACCESS_LABEL[c.field] ?? c.field;
    const add: Line = { kind: "add", label, value: valueOf(c.field, c.new) };
    return c.old === null || c.old === undefined ? [add] : [{ kind: "del", label, value: valueOf(c.field, c.old) }, add];
  });
  // An owner makes no link for themselves. One that says so was made by whoever
  // runs the server, in the name of an owner who could not sign in.
  if (e.kind === "link_made" && self) return { who: `Whoever runs this server made ${about.id === t.me ? "you" : about.name} a sign-in link`, lines, text: "" };
  const did = {
    link_made: `made ${about.id === t.me ? "you" : about.name} a sign-in link`,
    link_opened: `opened ${about.id === t.me ? "your" : "their"} sign-in link`,
    added: self ? "made the workspace" : `added ${about.id === t.me ? "you" : about.name}`,
    changed: `changed ${self && about.id !== t.me ? "their own" : whom} access`,
    ended: `ended ${self && about.id !== t.me ? "their own" : whom} access`,
    restored: `gave ${about.id === t.me ? "you" : about.name} access again`,
  }[e.kind];
  return { who: `${actor} ${did}`, lines, text: "" };
}

// How a person signs in, for an owner, where people do so with a passkey:
// what it is, and what the owner can do about it. anotherOwner says that
// somebody else here could make them a link.
export function signInSaid(who: Person, isMe: boolean, anotherOwner: boolean, now: Date | null): { says: string; help: string } {
  const makeOne = who.ended_at ? "" : "Make them a sign-in link.";
  switch (who.signs_in) {
    case "passkey":
      if (!isMe) return { says: "With a passkey", help: "" };
      return {
        says: "With a passkey",
        help: anotherOwner
          ? "If you lose it, another owner can make you a new link. That link ends this passkey, so it does not add a device."
          : "If you lose it, nobody else here can make you a new link. Make somebody else an owner, so that they can.",
      };
    case "provider":
      return { says: "None that works here", help: `They have an identifier of a sign-in provider, and people sign in with a passkey now. ${makeOne}`.trim() };
    case "link": {
      if (!who.link_until) return { says: "Their link was stopped when their access ended", help: makeOne };
      const until = new Date(who.link_until);
      if (now && until <= now) return { says: "Their link ran out before it was opened", help: makeOne };
      return { says: "Waiting for them to open their link", help: now ? `It works until ${untilPhrase(until, now)}.` : "" };
    }
    default:
      return { says: "None, so they cannot sign in", help: makeOne };
  }
}
