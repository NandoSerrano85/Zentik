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
-- When a person first opened the workspace. Until then an owner may correct
-- what the sign-in provider calls them; from then on nobody may. Everybody
-- from before this who can sign in is taken to have done so.
ALTER TABLE members ADD COLUMN signed_in_at timestamptz;

-- Nobody who is here loses anything: everyone keeps every project and an
-- approver stays one. The owner is the approver who can sign in and has been
-- there longest, as a rule whoever made the workspace; with no such
-- approver, it is the person who can sign in and has been there longest.
ALTER TABLE members NO FORCE ROW LEVEL SECURITY;
UPDATE members m SET all_projects = true,
  signed_in_at = CASE WHEN m.kind = 'person' AND m.subject IS NOT NULL THEN m.created_at END,
  role = CASE
  WHEN m.kind = 'agent' THEN NULL
  WHEN m.id = (SELECT f.id FROM members f
               WHERE f.workspace_id = m.workspace_id AND f.kind = 'person' AND f.subject IS NOT NULL
               ORDER BY f.approver DESC, f.created_at, f.id LIMIT 1) THEN 'owner'
  WHEN m.approver THEN 'approver'
  ELSE 'member' END;
-- Whoever runs this is told who that is, and of any workspace where nobody
-- can sign in, which has no owner and which nobody could open before either.
-- A name goes out quoted: one from before names were checked may hold what a
-- terminal would obey.
ALTER TABLE workspaces NO FORCE ROW LEVEL SECURITY;
DO $$
DECLARE w record;
BEGIN
  FOR w IN SELECT ws.slug, m.name FROM workspaces ws LEFT JOIN members m ON m.workspace_id = ws.id AND m.role = 'owner' ORDER BY ws.slug
  LOOP
    IF w.name IS NULL THEN
      RAISE NOTICE 'workspace %: no owner, because nobody in it can sign in', w.slug;
    ELSE
      RAISE NOTICE 'workspace %: its owner is %', w.slug, to_json(w.name);
    END IF;
  END LOOP;
END $$;
ALTER TABLE workspaces FORCE ROW LEVEL SECURITY;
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
--   links   the two functions below that ask about blockers in every
--           project; it opens issues and blockers, and writes nothing
--   access  the functions below that read who is here and the asker's own
--           list; it writes nothing
-- With no member, and not github, no project opens.
CREATE FUNCTION opens_every_project() RETURNS boolean LANGUAGE sql STABLE AS
$$ SELECT coalesce(app_via() = 'github', false)
       OR EXISTS (SELECT 1 FROM members m
                  WHERE m.workspace_id = app_workspace_id() AND m.subject = app_subject()
                    AND m.ended_at IS NULL AND m.all_projects) $$;

CREATE FUNCTION listed_projects() RETURNS uuid[] LANGUAGE sql STABLE SET app.via = 'access' AS
$$ SELECT coalesce(array_agg(a.project_id), '{}') FROM project_access a JOIN members m ON m.id = a.member_id
   WHERE m.workspace_id = app_workspace_id() AND m.subject = app_subject() AND m.ended_at IS NULL $$;

-- Whether the one asking is in this workspace, and whether anybody is.
CREATE FUNCTION is_here() RETURNS boolean LANGUAGE sql STABLE SET app.via = 'access' AS
$$ SELECT EXISTS (SELECT 1 FROM members m
                  WHERE m.workspace_id = app_workspace_id() AND m.subject = app_subject() AND m.ended_at IS NULL) $$;
CREATE FUNCTION somebody_is_in(ws uuid) RETURNS boolean LANGUAGE sql STABLE SET app.via = 'access' AS
$$ SELECT EXISTS (SELECT 1 FROM members m WHERE m.workspace_id = ws) $$;
-- Asked as well by an owner who has just ended their own access.
CREATE FUNCTION an_owner_is_left(ws uuid) RETURNS boolean LANGUAGE sql STABLE SET app.via = 'access' AS
$$ SELECT EXISTS (SELECT 1 FROM members m
                  WHERE m.workspace_id = ws AND m.role = 'owner' AND m.ended_at IS NULL AND m.signed_in_at IS NOT NULL) $$;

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
  -- What hangs on an issue is open to whoever can open the issue, and not
  -- to a question about blockers, which opens more issues than they can.
  FOREACH t IN ARRAY ARRAY['claims', 'comments', 'events', 'pull_requests']
  LOOP
    EXECUTE format('CREATE POLICY opens_the_project ON %I AS RESTRICTIVE
      USING ((SELECT opens_every_project()) OR (app_via() IS DISTINCT FROM ''links'' AND EXISTS (SELECT 1 FROM issues i WHERE i.id = issue_id)))', t);
  END LOOP;
END $$;
CREATE POLICY opens_the_project ON projects AS RESTRICTIVE
  USING ((SELECT opens_every_project()) OR id = ANY ((SELECT listed_projects())::uuid[]));
CREATE POLICY opens_the_project ON issues AS RESTRICTIVE
  USING (app_via() IS NOT DISTINCT FROM 'links' OR (SELECT opens_every_project()) OR project_id = ANY ((SELECT listed_projects())::uuid[]));
CREATE POLICY opens_the_project ON project_access AS RESTRICTIVE
  USING (app_via() IS NOT DISTINCT FROM 'access' OR (SELECT opens_every_project())
         OR project_id = ANY ((SELECT listed_projects())::uuid[]));
-- That an issue waits on one in a hidden project is known to whoever can
-- open the first. Which one is not: the other issue's own row is hidden. A
-- link can be made only between two that are both open to its maker.
CREATE POLICY opens_the_project ON blockers AS RESTRICTIVE
  USING (app_via() IS NOT DISTINCT FROM 'links' OR (SELECT opens_every_project()) OR EXISTS (SELECT 1 FROM issues i WHERE i.id = issue_id))
  WITH CHECK ((SELECT opens_every_project())
              OR ((SELECT count(*) FROM issues i WHERE i.id IN (issue_id, blocked_by_id)) = 2));
CREATE POLICY owners_read ON member_events AS RESTRICTIVE
  USING ((SELECT app_role()) IS NOT DISTINCT FROM 'owner');
-- Who is here is for those who are. Somebody whose access ended, or who has
-- only the workspace's id, finds nobody but themselves.
CREATE POLICY only_from_inside ON members AS RESTRICTIVE
  USING (CASE WHEN subject = app_subject() OR app_via() IN ('access', 'github') THEN true ELSE (SELECT is_here()) END);
-- So it is with the workspace itself. What GitHub has delivered is read and
-- written by a delivery, and by nobody else.
CREATE POLICY only_from_inside ON workspaces AS RESTRICTIVE FOR SELECT
  USING (app_via() IN ('access', 'github')
         OR EXISTS (SELECT 1 FROM members m WHERE m.workspace_id = workspaces.id AND m.subject = app_subject() AND m.ended_at IS NULL));
CREATE POLICY only_from_github ON github_deliveries AS RESTRICTIVE
  USING (app_via() IS NOT DISTINCT FROM 'github');
-- Signing in finds memberships that stand, and no others.
ALTER POLICY own_memberships ON members USING (subject = app_subject() AND ended_at IS NULL);

-- Two questions about blockers have to be answered over every project of
-- the workspace, or a hidden one would be taken for none: how many of an
-- issue's blockers are not Done, and whether one issue waits on another.
-- Each gives back a number or a yes, and nothing about any issue; and each is
-- asked through a second function that first wants the issues named to be
-- open to the one asking.
CREATE FUNCTION open_blockers_anywhere(issue uuid) RETURNS integer LANGUAGE sql STABLE SET app.via = 'links' AS
$$ SELECT count(*)::integer FROM blockers bl JOIN issues b ON b.id = bl.blocked_by_id
   WHERE bl.workspace_id = app_workspace_id() AND bl.issue_id = issue AND b.status <> 'done' $$;

CREATE FUNCTION issue_waits_on_anywhere(issue uuid, other uuid) RETURNS boolean LANGUAGE sql STABLE SET app.via = 'links' AS
$$ WITH RECURSIVE chain (id) AS (
     SELECT blocked_by_id FROM blockers WHERE workspace_id = app_workspace_id() AND issue_id = issue
     UNION
     SELECT b.blocked_by_id FROM blockers b JOIN chain c ON b.issue_id = c.id WHERE b.workspace_id = app_workspace_id()
   )
   SELECT EXISTS (SELECT 1 FROM chain WHERE id = other) $$;

CREATE FUNCTION open_blockers(issue uuid) RETURNS integer LANGUAGE sql STABLE AS
$$ SELECT CASE WHEN EXISTS (SELECT 1 FROM issues i WHERE i.id = issue) THEN open_blockers_anywhere(issue) END $$;
CREATE FUNCTION issue_waits_on(issue uuid, other uuid) RETURNS boolean LANGUAGE sql STABLE AS
$$ SELECT CASE WHEN (SELECT count(*) FROM issues i WHERE i.id IN (issue, other)) = 2 THEN issue_waits_on_anywhere(issue, other) END $$;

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
         AND NOT somebody_is_in(NEW.workspace_id) THEN
        RETURN NEW;
      END IF;
    END IF;
    -- Whoever opens the workspace for the first time says so, of themselves.
    -- approver follows from the role, and is worked out after this has run.
    IF TG_TABLE_NAME = 'members' AND TG_OP = 'UPDATE' THEN
      IF OLD.subject = app_subject() AND OLD.ended_at IS NULL AND OLD.signed_in_at IS NULL AND NEW.signed_in_at IS NOT NULL
         AND to_jsonb(NEW) - ARRAY['signed_in_at', 'approver'] = to_jsonb(OLD) - ARRAY['signed_in_at', 'approver'] THEN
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

-- A key names one issue for good, so numbers only go up, whoever asks.
CREATE FUNCTION numbers_only_go_up() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION 'only a higher number can be the next one'
    USING ERRCODE = 'insufficient_privilege';
END $$;
CREATE TRIGGER numbers_only_go_up BEFORE UPDATE ON projects
  FOR EACH ROW WHEN (NEW.next_number < OLD.next_number) EXECUTE FUNCTION numbers_only_go_up();

-- A member's row is one person's or one agent's for good. Giving it another
-- sign-in would hand somebody's history, and access, to somebody else. Until
-- a person has signed in there is neither, and a sign-in typed wrong can be
-- put right. That they have signed in is said by them, and never unsaid. A
-- tracker from before this does not say it, so what they wrote is asked too.
CREATE FUNCTION has_written(member uuid) RETURNS boolean LANGUAGE sql STABLE AS
$$ SELECT EXISTS (SELECT 1 FROM events e WHERE e.workspace_id = app_workspace_id() AND member IN (e.actor_id, e.approver_id))
       OR EXISTS (SELECT 1 FROM comments c WHERE c.workspace_id = app_workspace_id() AND c.author_id = member)
       OR EXISTS (SELECT 1 FROM member_events a WHERE a.workspace_id = app_workspace_id() AND a.actor_id = member) $$;
CREATE FUNCTION a_member_stays_who_it_is() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'INSERT' THEN
    IF NEW.signed_in_at IS NOT NULL AND NEW.subject IS DISTINCT FROM app_subject() THEN
      RAISE EXCEPTION 'only somebody themselves says that they have signed in'
        USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NEW;
  END IF;
  IF (NEW.id, NEW.workspace_id, NEW.kind) IS DISTINCT FROM (OLD.id, OLD.workspace_id, OLD.kind)
     OR (CASE WHEN NEW.subject IS NOT DISTINCT FROM OLD.subject THEN false
              ELSE OLD.kind <> 'person' OR OLD.signed_in_at IS NOT NULL OR NEW.signed_in_at IS NOT NULL OR NEW.subject IS NULL OR has_written(OLD.id) END) THEN
    RAISE EXCEPTION 'a member cannot be made into another'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  IF NEW.signed_in_at IS DISTINCT FROM OLD.signed_in_at
     AND (OLD.signed_in_at IS NOT NULL OR OLD.subject IS DISTINCT FROM app_subject()) THEN
    RAISE EXCEPTION 'only somebody themselves says that they have signed in'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER a_member_stays_who_it_is BEFORE INSERT OR UPDATE ON members
  FOR EACH ROW EXECUTE FUNCTION a_member_stays_who_it_is();

-- A workspace always has an owner who has signed in: one who was only named,
-- perhaps by an identifier typed wrong, could leave it with nobody. The
-- workspace's row is locked first, so that two owners who step down at the
-- same moment do not both succeed; under 'access', because an owner who has
-- just left would no longer find it.
CREATE FUNCTION an_owner_remains() RETURNS trigger LANGUAGE plpgsql SET app.via = 'access' AS $$
BEGIN
  PERFORM 1 FROM workspaces w WHERE w.id = OLD.workspace_id FOR NO KEY UPDATE;
  IF NOT an_owner_is_left(OLD.workspace_id) THEN
    RAISE EXCEPTION 'a workspace keeps at least one owner who has signed in'
      USING ERRCODE = 'restrict_violation';
  END IF;
  RETURN NULL;
END $$;
CREATE TRIGGER an_owner_remains AFTER UPDATE ON members
  FOR EACH ROW WHEN (OLD.role = 'owner' AND OLD.ended_at IS NULL AND (NEW.role <> 'owner' OR NEW.ended_at IS NOT NULL))
  EXECUTE FUNCTION an_owner_remains();

-- A claim that ran out is ended by whoever looks next, and that may be
-- somebody who only reads. So it is done apart from them, and can do only
-- this: take an issue from In progress to Ready, say so in history, and
-- remove the claim. The first two only while there is a claim on that issue
-- that ran out, so the claim goes last. The entry is in the name of the agent
-- whose claim it was, and says no more than that.
--
-- 'links' and 'access' only ever ask, so nothing at all is written under
-- them.
--
-- The server says what time it takes it to be, in app.now, because it is the
-- server that counts an agent's half hour.
CREATE FUNCTION app_expiry_now() RETURNS timestamptz LANGUAGE sql STABLE AS
$$ SELECT coalesce(nullif(current_setting('app.now', true), '')::timestamptz, now()) $$;
CREATE FUNCTION ran_out(claims) RETURNS boolean LANGUAGE sql STABLE AS
$$ SELECT NOT $1.paused AND $1.expires_at <= app_expiry_now() $$;
CREATE FUNCTION each_source_writes_only_its_own() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE moves text[] := ARRAY['status', 'version', 'updated_at', 'status_changed_at'];
BEGIN
  IF app_via() IN ('links', 'access') THEN
    RAISE EXCEPTION 'only questions are asked this way, and nothing is written to %', TG_TABLE_NAME
      USING ERRCODE = 'insufficient_privilege';
  ELSIF app_via() IS DISTINCT FROM 'expiry' THEN
    NULL;
  ELSIF TG_TABLE_NAME = 'claims' AND TG_OP = 'DELETE'
     AND EXISTS (SELECT 1 FROM claims c WHERE c.issue_id::text = to_jsonb(OLD) ->> 'issue_id' AND ran_out(c)) THEN
    NULL;
  ELSIF TG_TABLE_NAME = 'events' AND TG_OP = 'INSERT' AND to_jsonb(NEW) ->> 'kind' = 'expired'
     AND to_jsonb(NEW) ->> 'approver_id' IS NULL
     AND EXISTS (SELECT 1 FROM claims c WHERE c.issue_id::text = to_jsonb(NEW) ->> 'issue_id'
                 AND c.agent_id::text = to_jsonb(NEW) ->> 'actor_id' AND ran_out(c))
     AND to_jsonb(NEW) -> 'changes' IN (
       jsonb_build_array(jsonb_build_object('field', 'holder', 'old', to_jsonb(NEW) -> 'actor_id', 'new', NULL)),
       jsonb_build_array(jsonb_build_object('field', 'status', 'old', 'in_progress', 'new', 'ready'),
                         jsonb_build_object('field', 'holder', 'old', to_jsonb(NEW) -> 'actor_id', 'new', NULL))) THEN
    NULL;
  ELSIF TG_TABLE_NAME = 'issues' AND TG_OP = 'UPDATE'
     AND to_jsonb(OLD) ->> 'status' = 'in_progress' AND to_jsonb(NEW) ->> 'status' = 'ready'
     AND to_jsonb(NEW) - moves = to_jsonb(OLD) - moves
     AND (to_jsonb(NEW) ->> 'version')::integer = (to_jsonb(OLD) ->> 'version')::integer + 1
     AND EXISTS (SELECT 1 FROM claims c WHERE c.issue_id::text = to_jsonb(OLD) ->> 'id' AND ran_out(c)) THEN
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
    EXECUTE format('CREATE TRIGGER each_source_writes_only_its_own BEFORE INSERT OR UPDATE OR DELETE ON %I FOR EACH ROW EXECUTE FUNCTION each_source_writes_only_its_own()', t);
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

-- These rules ask for tables by their bare names. A table that hid one of
-- them would answer instead, so the server's role may make none: not a
-- temporary one, and not in this schema, which older versions let anybody do.
DO $$
BEGIN
  EXECUTE format('REVOKE TEMPORARY ON DATABASE %I FROM PUBLIC', current_database());
END $$;
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
