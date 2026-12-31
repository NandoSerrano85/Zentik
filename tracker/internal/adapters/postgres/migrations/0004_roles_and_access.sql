-- Roles, and who may open which project.
--
-- Until now everybody in a workspace could read and change everything in
-- it. From here a person has one role, and each person and agent opens
-- either every project of the workspace or the ones listed for them. The
-- database holds both rules itself: a query that forgets them reads nothing
-- it should not, and a write that forgets them is refused.

-- viewer: reads. member: also writes. approver: also decides what agents
-- proposed. owner: also decides who is here, and makes projects. Each can
-- do all the one before it can. An agent has no role.
ALTER TABLE members ADD COLUMN role text CHECK (role IN ('viewer', 'member', 'approver', 'owner'));
ALTER TABLE members ADD COLUMN all_projects boolean NOT NULL DEFAULT false;
-- Set when a membership ends. The row stays: history names it.
ALTER TABLE members ADD COLUMN ended_at timestamptz;
ALTER TABLE members ADD COLUMN version integer NOT NULL DEFAULT 1 CHECK (version >= 1);

-- Nobody who is here loses anything: everyone keeps every project, an
-- approver stays one, and the first person who can sign in, as a rule the
-- one who made the workspace, becomes its owner.
ALTER TABLE members NO FORCE ROW LEVEL SECURITY;
UPDATE members m SET all_projects = true, role = CASE
  WHEN m.kind = 'agent' THEN NULL
  WHEN m.id = (SELECT f.id FROM members f
               WHERE f.workspace_id = m.workspace_id AND f.kind = 'person' AND f.subject IS NOT NULL
               ORDER BY f.approver DESC, f.created_at, f.id LIMIT 1) THEN 'owner'
  WHEN m.approver THEN 'approver'
  ELSE 'member' END;
ALTER TABLE members FORCE ROW LEVEL SECURITY;

-- Whether somebody may approve follows from the role, and cannot be set
-- apart from it.
ALTER TABLE members DROP COLUMN approver;
ALTER TABLE members ADD COLUMN approver boolean NOT NULL GENERATED ALWAYS AS (coalesce(role IN ('approver', 'owner'), false)) STORED;
ALTER TABLE members ADD CONSTRAINT people_have_a_role CHECK ((kind = 'person') = (role IS NOT NULL));
ALTER TABLE members ADD CONSTRAINT owners_open_every_project_and_can_sign_in
  CHECK (role IS DISTINCT FROM 'owner' OR (all_projects AND subject IS NOT NULL));

-- The projects of somebody who does not open them all.
CREATE TABLE project_access (
  workspace_id  uuid NOT NULL REFERENCES workspaces (id),
  member_id     uuid NOT NULL,
  project_id    uuid NOT NULL,
  created_at    timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (member_id, project_id),
  FOREIGN KEY (workspace_id, member_id) REFERENCES members (workspace_id, id),
  FOREIGN KEY (workspace_id, project_id) REFERENCES projects (workspace_id, id)
);

-- Who gave whom what, and when. Like events: added to, never edited.
CREATE TABLE member_events (
  id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  workspace_id  uuid NOT NULL REFERENCES workspaces (id),
  member_id     uuid NOT NULL,
  actor_id      uuid NOT NULL,
  kind          text NOT NULL CHECK (kind IN ('added', 'changed', 'ended', 'restored')),
  changes       jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(changes) = 'array'),
  created_at    timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (workspace_id, member_id) REFERENCES members (workspace_id, id),
  FOREIGN KEY (workspace_id, actor_id) REFERENCES members (workspace_id, id)
);
CREATE INDEX member_events_by_member ON member_events (member_id, id);
CREATE TRIGGER events_no_update BEFORE UPDATE OR DELETE ON member_events
  FOR EACH ROW EXECUTE FUNCTION events_are_append_only();
CREATE TRIGGER events_no_truncate BEFORE TRUNCATE ON member_events
  FOR EACH STATEMENT EXECUTE FUNCTION events_are_append_only();

-- Who is asking. A membership that ended answers none of these.
CREATE FUNCTION app_role() RETURNS text LANGUAGE sql STABLE AS
$$ SELECT m.role FROM members m
   WHERE m.workspace_id = app_workspace_id() AND m.subject = app_subject() AND m.ended_at IS NULL $$;

-- app.via names the few things that are not one member's doing:
--   github  a delivery from GitHub, held to what 0003 allows it
--   expiry  a claim that ran out, held to that below; it opens nothing more
--   links   the two functions below that ask about blockers in every project
--   access  the function below that reads the asker's own list
-- With no member, and neither github nor links, no project opens.
CREATE FUNCTION opens_every_project() RETURNS boolean LANGUAGE sql STABLE AS
$$ SELECT coalesce(app_via() IN ('github', 'links'), false)
       OR EXISTS (SELECT 1 FROM members m
                  WHERE m.workspace_id = app_workspace_id() AND m.subject = app_subject()
                    AND m.ended_at IS NULL AND m.all_projects) $$;

CREATE FUNCTION listed_projects() RETURNS uuid[] LANGUAGE sql STABLE SET app.via = 'access' AS
$$ SELECT coalesce(array_agg(a.project_id), '{}') FROM project_access a JOIN members m ON m.id = a.member_id
   WHERE m.workspace_id = app_workspace_id() AND m.subject = app_subject() AND m.ended_at IS NULL $$;

-- Row-level security. These are restrictive: they narrow what the tenant
-- policies let through and never widen it. (SELECT f()) is worked out once
-- for a statement, not once for a row.
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['project_access', 'member_events']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant ON %I USING (workspace_id = app_workspace_id()) WITH CHECK (workspace_id = app_workspace_id())', t);
  END LOOP;
  -- What hangs on an issue is open to whoever can open the issue.
  FOREACH t IN ARRAY ARRAY['claims', 'comments', 'events', 'pull_requests']
  LOOP
    EXECUTE format('CREATE POLICY opens_the_project ON %I AS RESTRICTIVE
      USING ((SELECT opens_every_project()) OR EXISTS (SELECT 1 FROM issues i WHERE i.id = issue_id))', t);
  END LOOP;
END $$;
CREATE POLICY opens_the_project ON projects AS RESTRICTIVE
  USING ((SELECT opens_every_project()) OR id = ANY ((SELECT listed_projects())::uuid[]));
CREATE POLICY opens_the_project ON issues AS RESTRICTIVE
  USING ((SELECT opens_every_project()) OR project_id = ANY ((SELECT listed_projects())::uuid[]));
CREATE POLICY opens_the_project ON project_access AS RESTRICTIVE
  USING (app_via() IS NOT DISTINCT FROM 'access' OR (SELECT opens_every_project())
         OR project_id = ANY ((SELECT listed_projects())::uuid[]));
-- That an issue waits on one in a hidden project is known to whoever can
-- open the first. Which one is not: the other issue's own row is hidden. A
-- link can be made only between two that are both open to its maker.
CREATE POLICY opens_the_project ON blockers AS RESTRICTIVE
  USING ((SELECT opens_every_project()) OR EXISTS (SELECT 1 FROM issues i WHERE i.id = issue_id))
  WITH CHECK ((SELECT opens_every_project())
              OR ((SELECT count(*) FROM issues i WHERE i.id IN (issue_id, blocked_by_id)) = 2));
CREATE POLICY owners_read ON member_events AS RESTRICTIVE
  USING ((SELECT app_role()) IS NOT DISTINCT FROM 'owner');
-- Signing in finds memberships that stand, and no others.
ALTER POLICY own_memberships ON members USING (subject = app_subject() AND ended_at IS NULL);

-- Two questions about blockers have to be answered over every project of
-- the workspace, or a hidden one would be taken for none: how many of an
-- issue's blockers are not Done, and whether one issue waits on another.
-- Each gives back a number or a yes, and nothing about any issue.
CREATE FUNCTION open_blockers(issue uuid) RETURNS integer LANGUAGE sql STABLE SET app.via = 'links' AS
$$ SELECT count(*)::integer FROM blockers bl JOIN issues b ON b.id = bl.blocked_by_id
   WHERE bl.workspace_id = app_workspace_id() AND bl.issue_id = issue AND b.status <> 'done' $$;

CREATE FUNCTION issue_waits_on(issue uuid, other uuid) RETURNS boolean LANGUAGE sql STABLE SET app.via = 'links' AS
$$ WITH RECURSIVE chain (id) AS (
     SELECT blocked_by_id FROM blockers WHERE workspace_id = app_workspace_id() AND issue_id = issue
     UNION
     SELECT b.blocked_by_id FROM blockers b JOIN chain c ON b.issue_id = c.id WHERE b.workspace_id = app_workspace_id()
   )
   SELECT EXISTS (SELECT 1 FROM chain WHERE id = other) $$;

-- Writing needs a role that writes, or an agent; the rules for agents
-- are apart, and stand.
CREATE FUNCTION only_who_may_edit() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NOT coalesce(app_via() IN ('github', 'expiry'), false)
     AND NOT EXISTS (SELECT 1 FROM members m
                     WHERE m.workspace_id = app_workspace_id() AND m.subject = app_subject() AND m.ended_at IS NULL
                       AND (m.kind = 'agent' OR m.role IN ('member', 'approver', 'owner'))) THEN
    RAISE EXCEPTION 'only somebody who may edit can write to %', TG_TABLE_NAME
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  IF TG_OP = 'DELETE' THEN RETURN OLD; END IF;
  RETURN NEW;
END $$;
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['projects', 'issues', 'blockers', 'claims', 'comments', 'pull_requests']
  LOOP
    EXECUTE format('CREATE TRIGGER only_who_may_edit BEFORE INSERT OR UPDATE OR DELETE ON %I FOR EACH ROW EXECUTE FUNCTION only_who_may_edit()', t);
  END LOOP;
END $$;
CREATE TRIGGER only_who_may_edit BEFORE INSERT ON events FOR EACH ROW EXECUTE FUNCTION only_who_may_edit();

-- Who is here, what they open and what projects there are is an owner's to
-- decide. One insert comes before there is an owner: whoever makes a
-- workspace puts themselves in it as its first member.
CREATE FUNCTION owners_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF app_role() IS DISTINCT FROM 'owner' THEN
    IF TG_TABLE_NAME = 'members' AND TG_OP = 'INSERT' THEN
      IF NEW.role = 'owner' AND NEW.subject = app_subject()
         AND NOT EXISTS (SELECT 1 FROM members m WHERE m.workspace_id = NEW.workspace_id) THEN
        RETURN NEW;
      END IF;
    END IF;
    -- Writing an issue takes the next number.
    IF TG_TABLE_NAME = 'projects' AND TG_OP = 'UPDATE' THEN
      IF to_jsonb(NEW) - 'next_number' = to_jsonb(OLD) - 'next_number' THEN
        RETURN NEW;
      END IF;
    END IF;
    RAISE EXCEPTION 'only an owner can write to %', TG_TABLE_NAME
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  IF TG_OP = 'DELETE' THEN RETURN OLD; END IF;
  RETURN NEW;
END $$;
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['members', 'projects', 'project_access', 'member_events']
  LOOP
    EXECUTE format('CREATE TRIGGER owners_only BEFORE INSERT OR UPDATE OR DELETE ON %I FOR EACH ROW EXECUTE FUNCTION owners_only()', t);
  END LOOP;
END $$;
CREATE TRIGGER owners_only BEFORE UPDATE OR DELETE ON workspaces FOR EACH ROW EXECUTE FUNCTION owners_only();

-- A member's row is one person's or one agent's for good. Giving it another
-- sign-in would hand somebody's history, and access, to somebody else.
CREATE FUNCTION a_member_stays_who_it_is() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF (NEW.id, NEW.workspace_id, NEW.kind, NEW.subject) IS DISTINCT FROM (OLD.id, OLD.workspace_id, OLD.kind, OLD.subject) THEN
    RAISE EXCEPTION 'a member cannot be made into another'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER a_member_stays_who_it_is BEFORE UPDATE ON members
  FOR EACH ROW EXECUTE FUNCTION a_member_stays_who_it_is();

-- A workspace always has an owner. The workspace's row is locked first, so
-- that two owners who step down at the same moment do not both succeed.
CREATE FUNCTION an_owner_remains() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  PERFORM 1 FROM workspaces w WHERE w.id = OLD.workspace_id FOR NO KEY UPDATE;
  IF NOT EXISTS (SELECT 1 FROM members m
                 WHERE m.workspace_id = OLD.workspace_id AND m.role = 'owner' AND m.ended_at IS NULL) THEN
    RAISE EXCEPTION 'a workspace keeps at least one owner'
      USING ERRCODE = 'restrict_violation';
  END IF;
  RETURN NULL;
END $$;
CREATE TRIGGER an_owner_remains AFTER UPDATE ON members
  FOR EACH ROW WHEN (OLD.role = 'owner' AND OLD.ended_at IS NULL AND (NEW.role <> 'owner' OR NEW.ended_at IS NOT NULL))
  EXECUTE FUNCTION an_owner_remains();

-- A claim that ran out is ended by whoever looks next, and that may be
-- somebody who only reads. So it is done apart from them, and can do only
-- this: take an issue from In progress to Ready, remove a claim, and say so
-- in history.
CREATE FUNCTION expiry_only_ends_claims() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE moves text[] := ARRAY['status', 'version', 'updated_at', 'status_changed_at'];
BEGIN
  IF app_via() IS DISTINCT FROM 'expiry' THEN
    NULL;
  ELSIF TG_TABLE_NAME = 'claims' AND TG_OP = 'DELETE' THEN
    NULL;
  ELSIF TG_TABLE_NAME = 'events' AND TG_OP = 'INSERT' AND to_jsonb(NEW) ->> 'kind' = 'expired' THEN
    NULL;
  ELSIF TG_TABLE_NAME = 'issues' AND TG_OP = 'UPDATE'
     AND to_jsonb(OLD) ->> 'status' = 'in_progress' AND to_jsonb(NEW) ->> 'status' = 'ready'
     AND to_jsonb(NEW) - moves = to_jsonb(OLD) - moves THEN
    NULL;
  ELSE
    RAISE EXCEPTION 'a claim that ran out cannot write this to %', TG_TABLE_NAME
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  IF TG_OP = 'DELETE' THEN RETURN OLD; END IF;
  RETURN NEW;
END $$;
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['workspaces', 'members', 'projects', 'project_access', 'member_events', 'issues', 'blockers',
                           'claims', 'comments', 'events', 'pull_requests', 'github_deliveries']
  LOOP
    EXECUTE format('CREATE TRIGGER expiry_only_ends_claims BEFORE INSERT OR UPDATE OR DELETE ON %I FOR EACH ROW EXECUTE FUNCTION expiry_only_ends_claims()', t);
  END LOOP;
  FOREACH t IN ARRAY ARRAY['project_access', 'member_events']
  LOOP
    EXECUTE format('CREATE TRIGGER nothing_from_github BEFORE INSERT OR UPDATE OR DELETE ON %I FOR EACH ROW EXECUTE FUNCTION nothing_from_github()', t);
  END LOOP;
END $$;

-- Approving takes someone who is still here and can open the project the
-- change is in; for a link between two issues, both projects.
CREATE FUNCTION member_opens(member uuid, project uuid) RETURNS boolean LANGUAGE sql STABLE AS
$$ SELECT EXISTS (SELECT 1 FROM members m
                  WHERE m.workspace_id = app_workspace_id() AND m.id = member AND m.ended_at IS NULL
                    AND (m.all_projects OR EXISTS (SELECT 1 FROM project_access a WHERE a.member_id = m.id AND a.project_id = project))) $$;

CREATE FUNCTION project_of(issue uuid) RETURNS uuid LANGUAGE sql STABLE AS
$$ SELECT i.project_id FROM issues i WHERE i.id = issue $$;

CREATE FUNCTION approved_for(ws uuid, project uuid) RETURNS boolean LANGUAGE sql STABLE AS
$$ SELECT approved_by_a_person(ws) AND member_opens(app_approver_id(), project) $$;

CREATE OR REPLACE FUNCTION agents_need_an_approver_for_issues() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NOT acting_as_agent(NEW.workspace_id) OR approved_for(NEW.workspace_id, NEW.project_id) THEN
    RETURN NEW;
  END IF;
  IF TG_OP = 'INSERT' THEN
    RAISE EXCEPTION 'an agent cannot create an issue without an approver on record'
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
    RAISE EXCEPTION 'an agent cannot change this field without an approver on record'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  IF NEW.status IS DISTINCT FROM OLD.status
     AND (OLD.status, NEW.status) NOT IN (('ready', 'in_progress'), ('in_progress', 'ready'), ('in_progress', 'in_review')) THEN
    RAISE EXCEPTION 'an agent cannot make this move without an approver on record'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  RETURN NEW;
END $$;

CREATE OR REPLACE FUNCTION agents_need_an_approver_for_blockers() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE link blockers;
BEGIN
  IF TG_OP = 'DELETE' THEN link := OLD; ELSE link := NEW; END IF;
  IF acting_as_agent(link.workspace_id)
     AND NOT (approved_for(link.workspace_id, project_of(link.issue_id)) AND approved_for(link.workspace_id, project_of(link.blocked_by_id))) THEN
    RAISE EXCEPTION 'an agent cannot change what blocks an issue without an approver on record'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  RETURN link;
END $$;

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
                   AND m.kind = 'person' AND m.approver)
       OR NOT member_opens(NEW.approver_id, project_of(NEW.issue_id)) THEN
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

-- The server's role gets the least it needs. A project taken from somebody
-- is a row removed here; that it was there is in member_events. Members and
-- history still cannot be deleted.
GRANT SELECT, INSERT, DELETE ON project_access TO zentik_app;
GRANT SELECT, INSERT ON member_events TO zentik_app;
