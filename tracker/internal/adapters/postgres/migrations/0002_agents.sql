-- Phase 2: agents and approvals.
--
-- Agents reach the tracker only through the MCP server. This migration lets
-- them claim work, report on it and ask a person, and makes the database
-- itself refuse an agent's risky change unless a person who may approve is
-- on record for it. That is the second check behind the MCP server and the
-- API: a code path that forgets the rule still cannot write.

-- Who may approve an agent's proposal. Named people only.
ALTER TABLE members ADD COLUMN approver boolean NOT NULL DEFAULT false;
ALTER TABLE members ADD CONSTRAINT approvers_are_people CHECK (NOT approver OR kind = 'person');

-- Each existing workspace's first person becomes an approver, as the person
-- who creates a workspace does from now on. Row-level security is forced on
-- the owner too, so it is lifted for this one statement and put back.
ALTER TABLE members NO FORCE ROW LEVEL SECURITY;
UPDATE members m SET approver = true
WHERE m.id = (SELECT f.id FROM members f
              WHERE f.workspace_id = m.workspace_id AND f.kind = 'person'
              ORDER BY f.created_at, f.id LIMIT 1);
ALTER TABLE members FORCE ROW LEVEL SECURITY;

-- An agent's login belongs to one workspace. The MCP server names an agent
-- by its subject alone, so the subject must lead to exactly one place.
CREATE UNIQUE INDEX agents_in_one_workspace ON members (subject) WHERE kind = 'agent';

-- History learns what agents do, and who approved what.
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check CHECK (kind IN (
  'created', 'imported', 'changed', 'blocker_added', 'blocker_removed',
  'claimed', 'released', 'taken_back', 'submitted', 'asked', 'answered'));
ALTER TABLE events ADD COLUMN approver_id uuid;
ALTER TABLE events ADD COLUMN proposal_id text CHECK (proposal_id ~ '^[A-Za-z0-9_-]{1,64}$');
ALTER TABLE events ADD CONSTRAINT events_approver_fk
  FOREIGN KEY (workspace_id, approver_id) REFERENCES members (workspace_id, id);
ALTER TABLE events ADD CONSTRAINT approval_names_both
  CHECK ((approver_id IS NULL) = (proposal_id IS NULL));
-- One proposal is applied at most once, whatever the callers do.
CREATE UNIQUE INDEX events_one_per_proposal ON events (workspace_id, proposal_id) WHERE proposal_id IS NOT NULL;

-- A claim is found by its agent as well as by its issue.
CREATE INDEX claims_by_workspace ON claims (workspace_id);
CREATE INDEX pull_requests_by_issue ON pull_requests (issue_id);

-- The approver named for this transaction, if any. The server sets it only
-- after it has checked that person's own sign-in.
CREATE FUNCTION app_approver_id() RETURNS uuid LANGUAGE sql STABLE AS
$$ SELECT nullif(current_setting('app.approver_id', true), '')::uuid $$;

-- True when the transaction acts for an agent of this workspace.
CREATE FUNCTION acting_as_agent(ws uuid) RETURNS boolean LANGUAGE sql STABLE AS
$$ SELECT EXISTS (SELECT 1 FROM members m
                  WHERE m.workspace_id = ws AND m.subject = app_subject() AND m.kind = 'agent') $$;

-- True when the transaction names a person of this workspace who may approve.
CREATE FUNCTION approved_by_a_person(ws uuid) RETURNS boolean LANGUAGE sql STABLE AS
$$ SELECT EXISTS (SELECT 1 FROM members m
                  WHERE m.workspace_id = ws AND m.id = app_approver_id()
                    AND m.kind = 'person' AND m.approver) $$;

-- What an agent may do to an issue with nobody's approval: take a Ready
-- issue, give it back, and hand it over for review. Everything else that an
-- agent writes to an issue needs an approver.
CREATE FUNCTION agents_need_an_approver_for_issues() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NOT acting_as_agent(NEW.workspace_id) OR approved_by_a_person(NEW.workspace_id) THEN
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
CREATE TRIGGER agents_need_an_approver BEFORE INSERT OR UPDATE ON issues
  FOR EACH ROW EXECUTE FUNCTION agents_need_an_approver_for_issues();

CREATE FUNCTION agents_need_an_approver_for_blockers() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE ws uuid;
BEGIN
  IF TG_OP = 'DELETE' THEN ws := OLD.workspace_id; ELSE ws := NEW.workspace_id; END IF;
  IF acting_as_agent(ws) AND NOT approved_by_a_person(ws) THEN
    RAISE EXCEPTION 'an agent cannot change what blocks an issue without an approver on record'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  IF TG_OP = 'DELETE' THEN RETURN OLD; END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER agents_need_an_approver BEFORE INSERT OR UPDATE OR DELETE ON blockers
  FOR EACH ROW EXECUTE FUNCTION agents_need_an_approver_for_blockers();

-- History must say who approved. An event whose actor is an agent is either
-- one of the routine kinds, touching only what those may touch, or it names
-- an approver; and an approver named anywhere is a person who may approve.
CREATE FUNCTION events_name_their_approver() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE actor_kind text;
BEGIN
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
    IF NEW.kind NOT IN ('claimed', 'released', 'submitted', 'asked') THEN
      RAISE EXCEPTION 'an agent''s change needs an approver on record'
        USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF EXISTS (SELECT 1 FROM jsonb_array_elements(NEW.changes) c
               WHERE c->>'field' NOT IN ('status', 'holder', 'question', 'pull_request')) THEN
      RAISE EXCEPTION 'an agent''s routine action cannot record a change to this field'
        USING ERRCODE = 'insufficient_privilege';
    END IF;
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER events_name_their_approver BEFORE INSERT ON events
  FOR EACH ROW EXECUTE FUNCTION events_name_their_approver();

-- A claim belongs to an agent, never to a person.
CREATE FUNCTION claims_belong_to_agents() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM members m WHERE m.workspace_id = NEW.workspace_id AND m.id = NEW.agent_id AND m.kind = 'agent') THEN
    RAISE EXCEPTION 'only an agent can hold a claim' USING ERRCODE = 'check_violation';
  END IF;
  RETURN NEW;
END $$;
-- After the row is in, so that row-level security, the keys and the
-- one-per-issue and one-per-agent rules have all answered first.
CREATE TRIGGER claims_belong_to_agents AFTER INSERT OR UPDATE ON claims
  FOR EACH ROW EXECUTE FUNCTION claims_belong_to_agents();

-- No new right is granted to the server's role: it still cannot delete an
-- issue, a comment, an event, a member or a pull request.
