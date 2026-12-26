-- Phase 3: GitHub, and claims that end by themselves.
--
-- Two new sources of change arrive here. A claim that ran out is ended in
-- the name of the agent that held it. A delivery from GitHub has no member
-- behind it at all: its events carry no actor, say which GitHub login
-- acted, and may touch nothing but an issue's status, its holder and its
-- pull request. The database holds that last rule itself, so a code path
-- that forgets it still cannot write more.

-- Set for the length of a transaction that handles a delivery from GitHub.
CREATE FUNCTION app_via() RETURNS text LANGUAGE sql STABLE AS
$$ SELECT nullif(current_setting('app.via', true), '') $$;

-- History learns two things: a claim ran out, and what GitHub reported.
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check CHECK (kind IN (
  'created', 'imported', 'changed', 'blocker_added', 'blocker_removed',
  'claimed', 'released', 'taken_back', 'submitted', 'asked', 'answered',
  'expired',
  'pull_request_opened', 'pull_request_merged', 'pull_request_closed', 'changes_requested'));

-- An event from GitHub has no member as its actor, and every other event
-- has one. The login is GitHub's name for whoever acted there; it is not a
-- member of anything here.
ALTER TABLE events ALTER COLUMN actor_id DROP NOT NULL;
ALTER TABLE events ADD COLUMN github_login text
  CHECK (github_login ~ '^[A-Za-z0-9][A-Za-z0-9-]{0,38}(\[bot\])?$');
ALTER TABLE events ADD CONSTRAINT github_events_have_no_member CHECK (
  (actor_id IS NULL) = (kind IN ('pull_request_opened', 'pull_request_merged', 'pull_request_closed', 'changes_requested')));
ALTER TABLE events ADD CONSTRAINT only_github_names_a_login CHECK (github_login IS NULL OR actor_id IS NULL);

-- Each delivery is acted on once. GitHub names it; a second arrival of the
-- same name finds its row here and changes nothing.
CREATE TABLE github_deliveries (
  workspace_id  uuid NOT NULL REFERENCES workspaces (id),
  delivery_id   text NOT NULL CHECK (delivery_id ~ '^[A-Za-z0-9-]{1,64}$'),
  received_at   timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (workspace_id, delivery_id)
);
ALTER TABLE github_deliveries ENABLE ROW LEVEL SECURITY;
ALTER TABLE github_deliveries FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant ON github_deliveries
  USING (workspace_id = app_workspace_id()) WITH CHECK (workspace_id = app_workspace_id());
GRANT SELECT, INSERT ON github_deliveries TO zentik_app;

-- A project is found by its repository when a delivery names one. GitHub
-- does not tell names apart by case, so a repository is kept in lower case
-- wherever it is stored, and one pull request cannot be recorded twice.
CREATE INDEX projects_by_repository ON projects (workspace_id, repository) WHERE repository IS NOT NULL;
ALTER TABLE projects ADD CONSTRAINT repository_is_owner_and_name
  CHECK (repository IS NULL OR repository ~ '^[a-z0-9][a-z0-9-]{0,38}/[a-z0-9._-]{1,100}$');
ALTER TABLE pull_requests NO FORCE ROW LEVEL SECURITY;
UPDATE pull_requests SET repository = lower(repository) WHERE repository <> lower(repository);
ALTER TABLE pull_requests FORCE ROW LEVEL SECURITY;
ALTER TABLE pull_requests ADD CONSTRAINT repository_in_lower_case CHECK (repository = lower(repository));
-- The time GitHub put on a pull request when its state was last read from
-- a delivery. Deliveries arrive late and out of order; one older than this
-- is not acted on. Null for a pull request only an agent has reported.
ALTER TABLE pull_requests ADD COLUMN github_updated_at timestamptz;

-- Run-out claims are found by their time.
CREATE INDEX claims_by_expiry ON claims (workspace_id, expires_at) WHERE NOT paused;

-- What a delivery from GitHub may do to an issue: move its status. It
-- cannot create an issue or change any other field.
CREATE FUNCTION github_moves_status_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF app_via() IS DISTINCT FROM 'github' THEN
    RETURN NEW;
  END IF;
  IF TG_OP = 'INSERT' THEN
    RAISE EXCEPTION 'a delivery from GitHub cannot create an issue'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  IF NEW.title IS DISTINCT FROM OLD.title
     OR NEW.description IS DISTINCT FROM OLD.description
     OR NEW.criteria IS DISTINCT FROM OLD.criteria
     OR NEW.priority IS DISTINCT FROM OLD.priority
     OR NEW.assignee_id IS DISTINCT FROM OLD.assignee_id
     OR NEW.project_id IS DISTINCT FROM OLD.project_id
     OR NEW.number IS DISTINCT FROM OLD.number
     OR NEW.imported_from IS DISTINCT FROM OLD.imported_from THEN
    RAISE EXCEPTION 'a delivery from GitHub can move an issue''s status and change nothing else'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER github_moves_status_only BEFORE INSERT OR UPDATE ON issues
  FOR EACH ROW EXECUTE FUNCTION github_moves_status_only();

-- It can end a claim, when a merge finishes the issue. It cannot make one,
-- renew one or pause one: no delivery gives an agent an issue.
CREATE FUNCTION github_only_ends_claims() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF app_via() = 'github' THEN
    RAISE EXCEPTION 'a delivery from GitHub cannot make or change a claim'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER github_only_ends_claims BEFORE INSERT OR UPDATE ON claims
  FOR EACH ROW EXECUTE FUNCTION github_only_ends_claims();

-- And what it may not touch at all.
CREATE FUNCTION nothing_from_github() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF app_via() = 'github' THEN
    RAISE EXCEPTION 'a delivery from GitHub cannot write to %', TG_TABLE_NAME
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  IF TG_OP = 'DELETE' THEN RETURN OLD; END IF;
  RETURN NEW;
END $$;
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['workspaces', 'members', 'projects', 'blockers', 'comments']
  LOOP
    EXECUTE format('CREATE TRIGGER nothing_from_github BEFORE INSERT OR UPDATE OR DELETE ON %I FOR EACH ROW EXECUTE FUNCTION nothing_from_github()', t);
  END LOOP;
END $$;

-- History must say where a change came from. An event with no member as its
-- actor is written only while a delivery from GitHub is being handled, and
-- such a transaction writes no other kind. It records only the three things
-- a delivery may change. An agent's own events gain one routine kind: its
-- claim ran out.
--
-- "Records only" is checked entry by entry: each recorded change must be an
-- object that names its field, and the field must be on the list. An entry
-- with no field, or one that is not an object, is refused, for a delivery
-- and for an agent's routine action alike. (Before this migration the
-- agent's check let such an entry through: NOT IN is null, not true, when
-- the field is missing.)
CREATE OR REPLACE FUNCTION events_name_their_approver() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE actor_kind text;
BEGIN
  IF (NEW.actor_id IS NULL) <> (app_via() IS NOT DISTINCT FROM 'github') THEN
    RAISE EXCEPTION 'only a delivery from GitHub writes an event with no member as its actor, and it writes no other'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  IF NEW.actor_id IS NULL THEN
    IF NEW.approver_id IS NOT NULL THEN
      RAISE EXCEPTION 'a delivery from GitHub has no approver'
        USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF jsonb_typeof(NEW.changes) IS DISTINCT FROM 'array' THEN
      RAISE EXCEPTION 'recorded changes must be a list'
        USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF EXISTS (SELECT 1 FROM jsonb_array_elements(NEW.changes) c
               WHERE jsonb_typeof(c) IS DISTINCT FROM 'object' OR c->>'field' IS NULL
                  OR c->>'field' NOT IN ('status', 'holder', 'pull_request')) THEN
      RAISE EXCEPTION 'a delivery from GitHub cannot record a change to this field'
        USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NEW;
  END IF;
  SELECT kind INTO actor_kind FROM members WHERE workspace_id = NEW.workspace_id AND id = NEW.actor_id;
  IF NEW.approver_id IS NOT NULL THEN
    IF NOT EXISTS (SELECT 1 FROM members m WHERE m.workspace_id = NEW.workspace_id AND m.id = NEW.approver_id
                   AND m.kind = 'person' AND m.approver) THEN
      RAISE EXCEPTION 'the approver on record must be a person who may approve'
        USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NEW;
  END IF;
  IF actor_kind = 'agent' THEN
    IF NEW.kind NOT IN ('claimed', 'released', 'submitted', 'asked', 'expired') THEN
      RAISE EXCEPTION 'an agent''s change needs an approver on record'
        USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF jsonb_typeof(NEW.changes) IS DISTINCT FROM 'array' THEN
      RAISE EXCEPTION 'recorded changes must be a list'
        USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF EXISTS (SELECT 1 FROM jsonb_array_elements(NEW.changes) c
               WHERE jsonb_typeof(c) IS DISTINCT FROM 'object' OR c->>'field' IS NULL
                  OR c->>'field' NOT IN ('status', 'holder', 'question', 'pull_request')) THEN
      RAISE EXCEPTION 'an agent''s routine action cannot record a change to this field'
        USING ERRCODE = 'insufficient_privilege';
    END IF;
  END IF;
  RETURN NEW;
END $$;

-- No new right is granted on the older tables: the server's role still
-- cannot delete an issue, a comment, an event, a member or a pull request,
-- and it cannot delete the record of a delivery.
