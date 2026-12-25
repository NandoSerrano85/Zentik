-- Zentik tracker schema.
--
-- Every table below carries workspace_id and has row-level security forced,
-- so a query that forgets its filter still sees one workspace only. The
-- server runs every statement as zentik_app, inside a transaction that names
-- the workspace (app.workspace_id) and the signed-in subject (app.subject).

DO $$
BEGIN
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'zentik_app') THEN
    CREATE ROLE zentik_app NOLOGIN;
  END IF;
END $$;

CREATE FUNCTION app_workspace_id() RETURNS uuid LANGUAGE sql STABLE AS
$$ SELECT nullif(current_setting('app.workspace_id', true), '')::uuid $$;

CREATE FUNCTION app_subject() RETURNS text LANGUAGE sql STABLE AS
$$ SELECT nullif(current_setting('app.subject', true), '') $$;

CREATE TABLE workspaces (
  id          uuid PRIMARY KEY,
  slug        text NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$'),
  name        text NOT NULL CHECK (char_length(btrim(name)) BETWEEN 1 AND 80),
  created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE members (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  workspace_id  uuid NOT NULL REFERENCES workspaces (id),
  kind          text NOT NULL CHECK (kind IN ('person', 'agent')),
  name          text NOT NULL CHECK (char_length(btrim(name)) BETWEEN 1 AND 80),
  subject       text CHECK (subject <> ''),
  created_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (workspace_id, id),
  UNIQUE (workspace_id, subject)
);
CREATE UNIQUE INDEX members_name_once ON members (workspace_id, lower(name));
CREATE INDEX members_by_subject ON members (subject);

CREATE TABLE projects (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  workspace_id  uuid NOT NULL REFERENCES workspaces (id),
  key           text NOT NULL CHECK (key ~ '^[A-Z][A-Z0-9]{1,9}$'),
  name          text NOT NULL CHECK (char_length(btrim(name)) BETWEEN 1 AND 80),
  repository    text,
  next_number   integer NOT NULL DEFAULT 1 CHECK (next_number >= 1),
  created_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (workspace_id, key),
  UNIQUE (workspace_id, id)
);

CREATE TABLE issues (
  id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  workspace_id       uuid NOT NULL REFERENCES workspaces (id),
  project_id         uuid NOT NULL,
  number             integer NOT NULL CHECK (number >= 1),
  title              text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 255),
  description        text NOT NULL DEFAULT '',
  criteria           jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(criteria) = 'array'),
  status             text NOT NULL CHECK (status IN ('backlog', 'ready', 'in_progress', 'in_review', 'done')),
  priority           text CHECK (priority IN ('urgent', 'high', 'medium', 'low')),
  assignee_id        uuid,
  version            integer NOT NULL DEFAULT 1 CHECK (version >= 1),
  imported_from      text,
  created_at         timestamptz NOT NULL DEFAULT now(),
  updated_at         timestamptz NOT NULL DEFAULT now(),
  status_changed_at  timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (workspace_id, project_id) REFERENCES projects (workspace_id, id),
  FOREIGN KEY (workspace_id, assignee_id) REFERENCES members (workspace_id, id),
  UNIQUE (project_id, number),
  UNIQUE (project_id, imported_from),
  UNIQUE (workspace_id, id)
);
CREATE INDEX issues_by_status ON issues (project_id, status);

CREATE TABLE blockers (
  workspace_id   uuid NOT NULL REFERENCES workspaces (id),
  issue_id       uuid NOT NULL,
  blocked_by_id  uuid NOT NULL,
  created_at     timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (issue_id, blocked_by_id),
  CHECK (issue_id <> blocked_by_id),
  FOREIGN KEY (workspace_id, issue_id) REFERENCES issues (workspace_id, id),
  FOREIGN KEY (workspace_id, blocked_by_id) REFERENCES issues (workspace_id, id)
);
CREATE INDEX blockers_by_blocker ON blockers (blocked_by_id);

-- One row per issue, so two agents cannot both hold it; one row per agent,
-- so an agent holds one issue at once. Written from phase 2 on.
CREATE TABLE claims (
  issue_id      uuid PRIMARY KEY,
  workspace_id  uuid NOT NULL REFERENCES workspaces (id),
  agent_id      uuid NOT NULL UNIQUE,
  expires_at    timestamptz NOT NULL,
  paused        boolean NOT NULL DEFAULT false,
  created_at    timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (workspace_id, issue_id) REFERENCES issues (workspace_id, id),
  FOREIGN KEY (workspace_id, agent_id) REFERENCES members (workspace_id, id)
);

CREATE TABLE comments (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  workspace_id  uuid NOT NULL REFERENCES workspaces (id),
  issue_id      uuid NOT NULL,
  author_id     uuid NOT NULL,
  body          text NOT NULL CHECK (char_length(body) BETWEEN 1 AND 10000),
  created_at    timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (workspace_id, issue_id) REFERENCES issues (workspace_id, id),
  FOREIGN KEY (workspace_id, author_id) REFERENCES members (workspace_id, id)
);
CREATE INDEX comments_by_issue ON comments (issue_id, created_at);

CREATE TABLE events (
  id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  workspace_id  uuid NOT NULL REFERENCES workspaces (id),
  issue_id      uuid NOT NULL,
  actor_id      uuid NOT NULL,
  kind          text NOT NULL CHECK (kind IN ('created', 'imported', 'changed', 'blocker_added', 'blocker_removed')),
  changes       jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(changes) = 'array'),
  created_at    timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (workspace_id, issue_id) REFERENCES issues (workspace_id, id),
  FOREIGN KEY (workspace_id, actor_id) REFERENCES members (workspace_id, id)
);
CREATE INDEX events_by_issue ON events (issue_id, id);

-- Written from phase 3 on, by the GitHub webhook adapter.
CREATE TABLE pull_requests (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  workspace_id  uuid NOT NULL REFERENCES workspaces (id),
  issue_id      uuid NOT NULL,
  repository    text NOT NULL CHECK (repository <> ''),
  number        integer NOT NULL CHECK (number >= 1),
  state         text NOT NULL CHECK (state IN ('open', 'merged', 'closed')),
  checks        text NOT NULL DEFAULT 'none' CHECK (checks IN ('none', 'running', 'passing', 'failing')),
  updated_at    timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (workspace_id, issue_id) REFERENCES issues (workspace_id, id),
  UNIQUE (workspace_id, repository, number)
);

-- Events can be added, never edited. This holds for every role, the table
-- owner included.
CREATE FUNCTION events_are_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION 'events can be added, never edited or removed'
    USING ERRCODE = 'restrict_violation';
END $$;
CREATE TRIGGER events_no_update BEFORE UPDATE OR DELETE ON events
  FOR EACH ROW EXECUTE FUNCTION events_are_append_only();
CREATE TRIGGER events_no_truncate BEFORE TRUNCATE ON events
  FOR EACH STATEMENT EXECUTE FUNCTION events_are_append_only();

-- Row-level security, forced so that it binds the table owner too.
ALTER TABLE workspaces ENABLE ROW LEVEL SECURITY;
ALTER TABLE workspaces FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant ON workspaces
  USING (id = app_workspace_id()) WITH CHECK (id = app_workspace_id());

DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['members', 'projects', 'issues', 'blockers', 'claims', 'comments', 'events', 'pull_requests']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant ON %I USING (workspace_id = app_workspace_id()) WITH CHECK (workspace_id = app_workspace_id())', t);
  END LOOP;
END $$;

-- Signing in happens before a workspace is known: a subject may read its own
-- member rows, and the workspaces those rows belong to. Nothing else.
CREATE POLICY own_memberships ON members FOR SELECT
  USING (subject = app_subject());
CREATE POLICY own_workspaces ON workspaces FOR SELECT
  USING (EXISTS (SELECT 1 FROM members m WHERE m.workspace_id = workspaces.id AND m.subject = app_subject()));

-- The server's role gets the least it needs. Nothing the product does
-- deletes an issue, a comment, a project, a member or a workspace, so the
-- role cannot either.
GRANT USAGE ON SCHEMA public TO zentik_app;
GRANT SELECT, INSERT, UPDATE ON workspaces, members, projects, issues, pull_requests TO zentik_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON blockers, claims TO zentik_app;
GRANT SELECT, INSERT ON comments, events TO zentik_app;
