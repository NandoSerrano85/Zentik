// The tracker API's shapes, as the web app reads them.

export type Status = "backlog" | "ready" | "in_progress" | "in_review" | "done";
export type Priority = "urgent" | "high" | "medium" | "low";

export interface Member {
  id: string;
  name: string;
  kind: "person" | "agent";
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
  actor_id: string;
  kind?: string;
  changes?: Change[];
  text?: string;
  at: string;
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
