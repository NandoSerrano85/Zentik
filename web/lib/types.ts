// The tracker API's shapes, as the web app reads them.

export type Status = "backlog" | "ready" | "in_progress" | "in_review" | "done";
export type Priority = "urgent" | "high" | "medium" | "low";

export type Role = "viewer" | "member" | "approver" | "owner";

export interface Member {
  id: string;
  name: string;
  kind: "person" | "agent";
  approver?: boolean; // a person who may approve or reject what agents propose
  role?: Role | null; // null for an agent
  ended?: boolean; // their access is over; history still names them
  projects?: string[]; // keys of the projects both they and the reader open
}

// A change to what somebody may do and open.
export interface AccessEvent {
  number: number; // counted from 1 for each person
  actor_id: string;
  kind: "added" | "changed" | "ended" | "restored" | "link_made" | "link_opened";
  changes: Change[];
  at: string;
}

// A member as an owner sees them. The tracker sends this to owners only.
export interface Person {
  id: string;
  name: string;
  kind: "person" | "agent";
  role: Role | null;
  sign_in: string | null; // what the sign-in provider calls them
  signed_in: boolean; // they have opened the workspace, so sign_in stays as it is
  all_projects: boolean;
  projects: string[]; // the ones they open, when it is not all
  ended_at: string | null;
  // How they sign in; null when they cannot. With "link" they do once they
  // have opened it, and not before.
  signs_in: "passkey" | "link" | "provider" | null;
  // When that link runs out. Null when none of theirs works.
  link_until: string | null;
  version: number;
}

// A link that was just made. The address is given out this once.
export interface NewLink {
  address: string;
  expires_at: string;
}

// Changes to one person's access, newest first, a page at a time.
export interface AccessPage {
  history: AccessEvent[];
  more: boolean;
}

export interface Criterion {
  text: string;
  done: boolean;
}

export interface IssueRow {
  key: string;
  number: number;
  title: string;
  status: Status;
  priority: Priority | null;
  assignee_id: string | null;
  blocked_by: string[];
  hidden_blockers?: number; // open issues it waits on that the reader cannot open
  claimed_by?: string | null; // the agent holding the issue
  waiting?: boolean; // that agent waits for a person to answer its question
  version: number;
  created_at: string;
  updated_at: string;
  status_changed_at: string;
}

export interface Change {
  field: string;
  old: unknown;
  new: unknown;
}

export interface HistoryEntry {
  type: "event" | "comment";
  id: string;
  // The member who acted. Null on what GitHub reported; github_login then
  // names who acted there, when GitHub said.
  actor_id: string | null;
  github_login?: string;
  kind?: string;
  changes?: Change[];
  text?: string;
  at: string;
  // On a change an agent proposed and a person approved.
  approver_id?: string;
  proposal_id?: string;
}

export interface Claim {
  agent_id: string;
  question: string | null; // what the agent waits to hear about
  asked_at: string | null;
  // When the claim runs out unless its agent does something. Null while it
  // is paused for a person's answer.
  expires_at?: string | null;
}

export interface PullRequest {
  repository: string;
  number: number;
  state?: "open" | "merged" | "closed";
}

export interface Blocker {
  key: string;
  title: string;
  status: Status;
}

export interface Issue extends IssueRow {
  description: string;
  criteria: Criterion[];
  blockers: Blocker[];
  imported_from: string | null;
  claim?: Claim | null;
  pull_requests?: PullRequest[];
  history: HistoryEntry[];
}

export interface Section {
  status: Status;
  total: number;
  issues: IssueRow[];
}

export interface Project {
  key: string;
  name: string;
}

export interface Boot {
  workspace: { slug: string; name: string };
  me: Member;
  members: Member[];
  projects: Project[];
}

export interface ImportNote {
  row: number;
  source_key: string;
  message: string;
}

export interface ImportResult {
  total_rows: number;
  imported: number;
  first_key?: string;
  last_key?: string;
  skipped: ImportNote[];
  warnings: ImportNote[];
}

// A change an agent proposed, as the MCP server stored it and lists it for
// people. The web app shows these values and nothing the agent says about
// them, apart from the reason, which is labelled as unchecked.
export interface Proposal {
  id: string;
  agent: string; // the agent's name
  kind: "create" | "close" | "update" | "add_blocker" | "remove_blocker";
  project?: string;
  issue?: string;
  issue_title?: string;
  blocker?: string;
  blocker_title?: string;
  changes: Change[];
  reason: string;
  proposed_at: number; // seconds since 1970
  expires_at: number;
  // A decision that was taken and never settled, because the tracker could
  // not be reached. Only the same decision can be made again.
  unfinished?: "approval" | "rejection";
  // Why it can no longer be approved, when somebody's access changed while it
  // waited. It can still be rejected.
  cannot_be_written?: string;
}

export interface Inbox {
  // False when this site has no approval service to ask. Agents can still
  // propose through the MCP server; this site cannot show what they did.
  on: boolean;
  may_decide: boolean;
  proposals: Proposal[];
  fault: string;
}

export interface Verdict {
  status: "applied" | "rejected" | "void" | "failed";
  note?: string;
  issue?: string;
}
