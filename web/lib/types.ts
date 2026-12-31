// The tracker API's shapes, as the web app reads them.

export type Status = "backlog" | "ready" | "in_progress" | "in_review" | "done";
export type Priority = "urgent" | "high" | "medium" | "low";

export interface Member {
  id: string;
  name: string;
  kind: "person" | "agent";
  approver?: boolean; // a person who may approve or reject what agents propose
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

export interface LinkedProject extends Project {
  repository: string | null; // the GitHub repository it takes pull requests from
}

// What an approver needs to add people and connect GitHub.
export interface Settings {
  sign_in_issuer: string; // empty with development sign-in
  webhook: { on: boolean; path: string };
  projects: LinkedProject[];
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
