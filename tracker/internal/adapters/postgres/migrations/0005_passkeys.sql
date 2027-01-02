-- Signing in with a passkey, made and checked by Zentik itself.
--
-- A passkey opens one account, and an account is nothing but a passkey: it
-- has no name, no password and no second way in. What an account may open
-- is said where it always was, in members, by the subject 'passkey:' and
-- the account's id.
--
-- The one way to get an account is a link, which an owner makes for one
-- person in one workspace and which works once. A link is about that
-- person's place in that workspace and about nothing else: whoever makes
-- links in one workspace has no say over anybody's account in another.

-- What the one asking shows, by its hash or its id. Each is set for one
-- transaction and opens the one row it names.
CREATE FUNCTION app_shown(setting text) RETURNS bytea LANGUAGE sql STABLE AS
$$ SELECT decode(nullif(current_setting(setting, true), ''), 'hex') $$;

-- Two more things app.via names:
--   signing-in  somebody shows a passkey or a session; nobody is known yet
--   joining     somebody opens a link, in the name of the account it makes
-- What each may write is in each_source_writes_only_its_own, below.
CREATE FUNCTION is_signing_in() RETURNS boolean LANGUAGE sql STABLE AS
$$ SELECT coalesce(app_via() IN ('signing-in', 'joining'), false) $$;

CREATE TABLE passkeys (
  credential_id  bytea PRIMARY KEY CHECK (octet_length(credential_id) BETWEEN 16 AND 1023),
  -- One passkey to an account. Nothing adds a second to one that has one.
  account_id     uuid NOT NULL UNIQUE,
  public_key     bytea NOT NULL CHECK (octet_length(public_key) BETWEEN 1 AND 2048),
  -- Whether the device may copy it to the person's other devices. It is
  -- fixed when the passkey is made, and a sign-in that says otherwise is not
  -- with that passkey.
  may_sync       boolean NOT NULL,
  -- How often it was used, where the device counts. A count that does not go
  -- up means that there are two of it.
  sign_count     bigint NOT NULL CHECK (sign_count BETWEEN 0 AND 4294967295),
  created_at     timestamptz NOT NULL
);

-- Links and sessions are numbered as they come, in one row of numbers, so
-- that which was first is never a clock's to say.
CREATE SEQUENCE sign_in_numbers;

CREATE TABLE sign_in_links (
  number        bigint NOT NULL UNIQUE DEFAULT nextval('sign_in_numbers'),
  -- The link itself is given out once and kept nowhere.
  token_hash    bytea PRIMARY KEY CHECK (octet_length(token_hash) = 32),
  workspace_id  uuid NOT NULL REFERENCES workspaces (id),
  member_id     uuid NOT NULL,
  -- The account that opening it makes. The member has it from the moment the
  -- link is made, so what they signed in with before opens nothing any more,
  -- and neither does an older link.
  account_id    uuid NOT NULL UNIQUE,
  -- An owner; or the member, when whoever runs the server made it.
  made_by       uuid NOT NULL,
  created_at    timestamptz NOT NULL,
  expires_at    timestamptz NOT NULL,
  used_at       timestamptz,
  -- The account it was opened as: the one it made, or one they had.
  opened_as     uuid,
  CHECK (expires_at > created_at AND expires_at <= created_at + interval '3 days'),
  CHECK ((used_at IS NULL) = (opened_as IS NULL)),
  FOREIGN KEY (workspace_id, member_id) REFERENCES members (workspace_id, id),
  FOREIGN KEY (workspace_id, made_by) REFERENCES members (workspace_id, id)
);
CREATE INDEX sign_in_links_by_member ON sign_in_links (member_id);

CREATE TABLE sessions (
  number      bigint NOT NULL UNIQUE DEFAULT nextval('sign_in_numbers'),
  token_hash  bytea PRIMARY KEY CHECK (octet_length(token_hash) = 32),
  account_id  uuid NOT NULL REFERENCES passkeys (account_id),
  -- What the passkey signed. One signature starts one session, ever.
  challenge   bytea NOT NULL UNIQUE,
  created_at  timestamptz NOT NULL,
  expires_at  timestamptz NOT NULL,
  ended_at    timestamptz,
  CHECK (expires_at > created_at AND expires_at <= created_at + interval '12 hours')
);
CREATE INDEX sessions_by_end ON sessions (expires_at);

-- Where a member's sign-ins are counted from. A link or a session with a
-- lower number opens nothing in this workspace, whatever it still opens
-- elsewhere. It moves up when a link is made for them and when access that
-- ended is given back, and no statement sets it: see sign_ins_start_over.
ALTER TABLE members ADD COLUMN signs_in_from bigint NOT NULL DEFAULT 0;

-- Every challenge carries a mark made with this, so that one this server did
-- not give out, or gave out too long ago, is told apart without keeping a
-- list that strangers could fill. It is made here and is nobody's to set.
CREATE TABLE sign_in_key (
  only_one  boolean PRIMARY KEY DEFAULT true CHECK (only_one),
  key       bytea NOT NULL CHECK (octet_length(key) = 32)
);
INSERT INTO sign_in_key (key) VALUES (sha256(convert_to(gen_random_uuid()::text || gen_random_uuid()::text || gen_random_uuid()::text, 'UTF8')));

-- The account that the link being shown makes, while the link still works:
-- it has not been used, its time has not passed, no newer one was made, and
-- the member's access stands and has not ended since.
CREATE FUNCTION shown_link_makes() RETURNS uuid LANGUAGE sql STABLE AS
$$ SELECT l.account_id FROM sign_in_links l JOIN members m ON m.id = l.member_id AND m.workspace_id = l.workspace_id
   WHERE l.token_hash = app_shown('app.link') AND l.used_at IS NULL AND l.expires_at > app_expiry_now()
     AND m.subject = 'passkey:' || l.account_id AND m.ended_at IS NULL AND l.number >= m.signs_in_from $$;
-- The account of the passkey being shown.
CREATE FUNCTION shown_passkey_opens() RETURNS uuid LANGUAGE sql STABLE AS
$$ SELECT p.account_id FROM passkeys p WHERE p.credential_id = app_shown('app.credential') $$;
-- Whether a member waits for a link to be opened, and cannot sign in until
-- it is. Asked as well of whoever may not read links.
CREATE FUNCTION waits_on_a_link(member uuid) RETURNS boolean LANGUAGE sql STABLE SET app.via = 'access' AS
$$ SELECT EXISTS (SELECT 1 FROM sign_in_links l JOIN members m ON m.id = l.member_id
                  WHERE l.member_id = member AND l.used_at IS NULL AND m.subject = 'passkey:' || l.account_id) $$;

-- Who had an account in the workspace of the link being shown, before that
-- link: 'somebody' who has it now, or nobody any more, for a newer link
-- replaced it or the access it was for ended. Asked by whoever opens a link,
-- who may read neither.
CREATE FUNCTION was_here_before(account uuid) RETURNS text LANGUAGE sql STABLE SET app.via = 'access' AS
$$ SELECT CASE WHEN EXISTS (SELECT 1 FROM members m WHERE m.workspace_id = app_workspace_id() AND m.subject = 'passkey:' || account AND m.ended_at IS NULL) THEN 'somebody'
               WHEN EXISTS (SELECT 1 FROM sign_in_links l WHERE l.workspace_id = app_workspace_id() AND l.token_hash <> app_shown('app.link')
                            AND l.opened_as = account) THEN 'nobody' END $$;

-- Row-level security. None of these tables is read by asking for it: each
-- row opens to whoever shows what it names, and a query that forgets to say
-- which finds that one or nothing.
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['passkeys', 'sign_in_links', 'sessions', 'sign_in_key']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
  END LOOP;
END $$;
CREATE POLICY shown ON passkeys USING (is_signing_in() AND credential_id = app_shown('app.credential'));
-- A session whose time has passed is open too, to be cleared away.
CREATE POLICY shown ON sessions USING (is_signing_in() AND (token_hash = app_shown('app.session') OR expires_at <= app_expiry_now()));
CREATE POLICY signing_in ON sign_in_key FOR SELECT USING (is_signing_in());
CREATE POLICY tenant ON sign_in_links USING (workspace_id = app_workspace_id()) WITH CHECK (workspace_id = app_workspace_id());
CREATE POLICY shown ON sign_in_links FOR SELECT USING (app_via() = 'joining' AND token_hash = app_shown('app.link'));
CREATE POLICY owners_or_shown ON sign_in_links AS RESTRICTIVE
  USING (CASE app_via() WHEN 'access' THEN true WHEN 'joining' THEN token_hash = app_shown('app.link') ELSE (SELECT app_role()) IS NOT DISTINCT FROM 'owner' END);
-- That a link was opened is written by whoever opened it. Reading what was
-- written stays with owners.
ALTER POLICY owners_read ON member_events WITH CHECK ((SELECT app_role()) IS NOT DISTINCT FROM 'owner' OR app_via() IS NOT DISTINCT FROM 'joining');
-- Whoever runs the server finds a workspace by its address, to give an owner
-- who cannot sign in a new link. Only the one that is named is found.
CREATE POLICY named ON workspaces FOR SELECT USING (app_via() = 'access' AND slug = nullif(current_setting('app.slug', true), ''));

ALTER TABLE member_events DROP CONSTRAINT member_events_kind_check;
ALTER TABLE member_events ADD CONSTRAINT member_events_kind_check
  CHECK (kind IN ('added', 'changed', 'ended', 'restored', 'link_made', 'link_opened'));

-- A passkey is made by the link being shown, for the account that link
-- makes. After that only its count changes, and only upwards.
CREATE FUNCTION a_passkey_comes_from_a_link() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'INSERT' THEN
    IF app_via() IS DISTINCT FROM 'joining' OR NEW.account_id IS DISTINCT FROM shown_link_makes() THEN
      RAISE EXCEPTION 'only an open link makes a passkey'
        USING ERRCODE = 'insufficient_privilege';
    END IF;
  ELSIF to_jsonb(NEW) - 'sign_count' <> to_jsonb(OLD) - 'sign_count'
     OR NOT (NEW.sign_count > OLD.sign_count OR (NEW.sign_count = 0 AND OLD.sign_count = 0)) THEN
    RAISE EXCEPTION 'only the count of a passkey changes, and only upwards'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER a_passkey_comes_from_a_link BEFORE INSERT OR UPDATE ON passkeys
  FOR EACH ROW EXECUTE FUNCTION a_passkey_comes_from_a_link();

-- A session is for the account of the passkey being shown. It can be ended
-- and is never begun again, and its row goes only once its time has passed,
-- because until then the row is what stops a second use of its challenge.
CREATE FUNCTION a_session_comes_from_a_passkey() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'INSERT' THEN
    IF NEW.account_id IS DISTINCT FROM shown_passkey_opens() THEN
      RAISE EXCEPTION 'only the passkey being shown begins a session'
        USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NEW;
  ELSIF TG_OP = 'UPDATE' THEN
    IF to_jsonb(NEW) - 'ended_at' <> to_jsonb(OLD) - 'ended_at' OR OLD.ended_at IS NOT NULL OR NEW.ended_at IS NULL THEN
      RAISE EXCEPTION 'only the end of a session can be written, and once'
        USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NEW;
  END IF;
  IF OLD.expires_at > app_expiry_now() THEN
    RAISE EXCEPTION 'only a session whose time has passed is cleared away'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  RETURN OLD;
END $$;
CREATE TRIGGER a_session_comes_from_a_passkey BEFORE INSERT OR UPDATE OR DELETE ON sessions
  FOR EACH ROW EXECUTE FUNCTION a_session_comes_from_a_passkey();

-- A link is made in the maker's own name for a person whose access stands.
-- That only an owner makes one is held by what follows from it below: a line
-- of history and a change to the member, which are an owner's to write. It is
-- opened once, as the account of the passkey being shown, and not with one
-- that was used in this workspace before: what a link replaces stays
-- replaced.
CREATE FUNCTION a_link_works_once() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'INSERT' THEN
    -- Two owners who make a link for each other at the same moment would
    -- leave nobody who can sign in. Here the second waits for the first, and
    -- by then is nobody in this workspace, so what follows is refused. So it
    -- is with one whose own role or access ends meanwhile.
    PERFORM 1 FROM workspaces w WHERE w.id = NEW.workspace_id FOR NO KEY UPDATE;
    IF NOT EXISTS (SELECT 1 FROM members m WHERE m.workspace_id = NEW.workspace_id AND m.id = NEW.made_by AND m.subject = app_subject())
       OR NOT EXISTS (SELECT 1 FROM members m WHERE m.workspace_id = NEW.workspace_id AND m.id = NEW.member_id AND m.kind = 'person' AND m.ended_at IS NULL) THEN
      RAISE EXCEPTION 'only an owner makes a link, in their own name and for a person who is here'
        USING ERRCODE = 'insufficient_privilege';
    END IF;
  ELSIF app_via() IS DISTINCT FROM 'joining' OR OLD.account_id IS DISTINCT FROM shown_link_makes()
     OR NEW.used_at IS NULL OR NEW.opened_as IS DISTINCT FROM shown_passkey_opens()
     OR to_jsonb(NEW) - ARRAY['used_at', 'opened_as'] <> to_jsonb(OLD) - ARRAY['used_at', 'opened_as'] THEN
    RAISE EXCEPTION 'only whoever shows an open link and a passkey opens it, once'
      USING ERRCODE = 'insufficient_privilege';
  ELSIF NEW.opened_as <> OLD.account_id AND was_here_before(NEW.opened_as) IS NOT NULL THEN
    RAISE EXCEPTION 'only a passkey that is new to this workspace opens a link'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER a_link_works_once BEFORE INSERT OR UPDATE ON sign_in_links
  FOR EACH ROW EXECUTE FUNCTION a_link_works_once();

-- What follows from a link is done here, so that it cannot be left out: the
-- member has the account the link makes, or the one it was opened as, and
-- history says who made the link and when it was opened. Each is a new version
-- of the member, whichever passkey opened the link: a page from before reads
-- them again, and nobody can tell from it that somebody had a passkey already.
CREATE FUNCTION a_link_moves_its_member() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'INSERT' THEN
    INSERT INTO member_events (workspace_id, member_id, actor_id, kind, created_at)
      VALUES (NEW.workspace_id, NEW.member_id, NEW.made_by, 'link_made', NEW.created_at);
    UPDATE members SET subject = 'passkey:' || NEW.account_id, version = version + 1
      WHERE workspace_id = NEW.workspace_id AND id = NEW.member_id AND subject IS DISTINCT FROM 'passkey:' || NEW.account_id;
  ELSE
    INSERT INTO member_events (workspace_id, member_id, actor_id, kind, created_at)
      VALUES (NEW.workspace_id, NEW.member_id, NEW.member_id, 'link_opened', NEW.used_at);
    UPDATE members SET subject = 'passkey:' || NEW.opened_as, version = version + 1
      WHERE workspace_id = NEW.workspace_id AND id = NEW.member_id AND subject = 'passkey:' || NEW.account_id;
    IF NOT FOUND THEN -- a newer link was made while this one was being opened
      RAISE EXCEPTION 'this link was replaced'
        USING ERRCODE = 'insufficient_privilege';
    END IF;
  END IF;
  RETURN NULL;
END $$;
CREATE TRIGGER a_link_moves_its_member AFTER INSERT OR UPDATE ON sign_in_links
  FOR EACH ROW EXECUTE FUNCTION a_link_moves_its_member();

-- A member's sign-in changes after they have used it in two ways, and no
-- others: to the account of a link that an owner has just made for them, and
-- from there to the account of whoever opened that link. Everything else
-- here is as it was.
CREATE FUNCTION a_link_gives(member uuid, was text, becomes text) RETURNS boolean LANGUAGE sql STABLE AS
$$ SELECT EXISTS (SELECT 1 FROM sign_in_links l WHERE l.member_id = member AND CASE
     WHEN app_via() = 'joining' THEN l.token_hash = app_shown('app.link') AND was = 'passkey:' || l.account_id AND becomes = 'passkey:' || l.opened_as
     ELSE l.used_at IS NULL AND becomes = 'passkey:' || l.account_id
       AND NOT EXISTS (SELECT 1 FROM sign_in_links newer WHERE newer.member_id = member AND newer.number > l.number) END) $$;
CREATE OR REPLACE FUNCTION a_member_stays_who_it_is() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'INSERT' THEN
    IF NEW.signed_in_at IS NOT NULL AND NEW.subject IS DISTINCT FROM app_subject() THEN
      RAISE EXCEPTION 'only somebody themselves says that they have signed in'
        USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF NEW.subject LIKE 'passkey:%' AND NEW.subject IS DISTINCT FROM app_subject() THEN
      RAISE EXCEPTION 'only a link gives somebody the account of a passkey'
        USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NEW;
  END IF;
  IF (NEW.id, NEW.workspace_id, NEW.kind) IS DISTINCT FROM (OLD.id, OLD.workspace_id, OLD.kind)
     OR (CASE WHEN NEW.subject IS NOT DISTINCT FROM OLD.subject THEN false
              WHEN a_link_gives(OLD.id, OLD.subject, NEW.subject) THEN false
              ELSE OLD.kind <> 'person' OR NEW.signed_in_at IS NOT NULL OR NEW.subject IS NULL OR NEW.subject LIKE 'passkey:%' OR has_written(OLD.id) END) THEN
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

-- What signed somebody in before a link was made for them, or before their
-- access ended, does not do so again. A link counts from itself on.
CREATE FUNCTION sign_ins_start_over() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  NEW.signs_in_from := CASE WHEN TG_OP = 'INSERT' THEN 0 ELSE OLD.signs_in_from END;
  IF TG_OP = 'UPDATE' AND OLD.ended_at IS NOT NULL AND NEW.ended_at IS NULL THEN
    NEW.signs_in_from := nextval('sign_in_numbers');
  ELSIF TG_OP = 'UPDATE' AND NEW.subject IS DISTINCT FROM OLD.subject AND app_via() IS DISTINCT FROM 'joining' THEN
    NEW.signs_in_from := coalesce((SELECT l.number FROM sign_in_links l WHERE l.member_id = NEW.id AND NEW.subject = 'passkey:' || l.account_id), NEW.signs_in_from);
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER sign_ins_start_over BEFORE INSERT OR UPDATE ON members
  FOR EACH ROW EXECUTE FUNCTION sign_ins_start_over();

-- Whoever gets hold of a link gets what it was made for. So nobody is made
-- an owner while a link for them is still to be opened, nor, where people use
-- passkeys, while their sign-in is a provider's: they need a link to come in.
CREATE FUNCTION an_owner_has_joined() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF (CASE WHEN TG_OP = 'INSERT' THEN app_subject() LIKE 'passkey:%' AND NEW.subject IS DISTINCT FROM app_subject()
           WHEN OLD.role IS NOT DISTINCT FROM 'owner' THEN false
           ELSE waits_on_a_link(OLD.id) OR (app_subject() LIKE 'passkey:%' AND coalesce(OLD.subject, '') NOT LIKE 'passkey:%') END) THEN
    RAISE EXCEPTION 'only somebody who has opened their link can be made an owner'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER an_owner_has_joined BEFORE INSERT OR UPDATE ON members
  FOR EACH ROW WHEN (NEW.role = 'owner') EXECUTE FUNCTION an_owner_has_joined();

-- An owner who waits for a link cannot sign in, and so does not count as the
-- one who is left. Nor does one who signs in another way than whoever is
-- asking: a server takes one way, and after a move from a provider to
-- passkeys the provider's sign-ins open nothing.
CREATE OR REPLACE FUNCTION an_owner_is_left(ws uuid) RETURNS boolean LANGUAGE sql STABLE SET app.via = 'access' AS
$$ SELECT EXISTS (SELECT 1 FROM members m
                  WHERE m.workspace_id = ws AND m.role = 'owner' AND m.ended_at IS NULL AND m.signed_in_at IS NOT NULL
                    AND (m.subject LIKE 'passkey:%') = (app_subject() LIKE 'passkey:%')
                    AND NOT waits_on_a_link(m.id)) $$;

-- As before, and: whoever opens a link writes what follows from it, which
-- the next function holds them to.
CREATE OR REPLACE FUNCTION owners_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF app_role() IS DISTINCT FROM 'owner' AND NOT (app_via() IS NOT DISTINCT FROM 'joining' AND TG_TABLE_NAME IN ('members', 'member_events')) THEN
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

-- As before, and: signing in writes sessions and a passkey's count. Opening
-- a link writes those, the passkey, that the link was opened, and the
-- member's sign-in. Neither writes anything else, anywhere.
CREATE OR REPLACE FUNCTION each_source_writes_only_its_own() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE moves text[] := ARRAY['status', 'version', 'updated_at', 'status_changed_at'];
BEGIN
  IF app_via() IN ('links', 'access') THEN
    RAISE EXCEPTION 'only questions are asked this way, and nothing is written to %', TG_TABLE_NAME
      USING ERRCODE = 'insufficient_privilege';
  ELSIF app_via() IN ('signing-in', 'joining') THEN
    IF NOT (TG_TABLE_NAME = 'sessions' OR (TG_TABLE_NAME = 'passkeys' AND TG_OP = 'UPDATE')
            OR (app_via() = 'joining' AND CASE TG_TABLE_NAME
                  WHEN 'passkeys' THEN TG_OP = 'INSERT'
                  WHEN 'sign_in_links' THEN TG_OP = 'UPDATE'
                  WHEN 'member_events' THEN TG_OP = 'INSERT' AND to_jsonb(NEW) ->> 'kind' = 'link_opened'
                       AND to_jsonb(NEW) ->> 'member_id' = to_jsonb(NEW) ->> 'actor_id' AND to_jsonb(NEW) -> 'changes' = '[]'
                       AND EXISTS (SELECT 1 FROM sign_in_links l WHERE l.token_hash = app_shown('app.link')
                                   AND l.member_id::text = to_jsonb(NEW) ->> 'member_id' AND l.used_at = (to_jsonb(NEW) ->> 'created_at')::timestamptz)
                  WHEN 'members' THEN TG_OP = 'UPDATE' AND a_link_gives((to_jsonb(OLD) ->> 'id')::uuid, to_jsonb(OLD) ->> 'subject', to_jsonb(NEW) ->> 'subject')
                       AND to_jsonb(NEW) - ARRAY['subject', 'version', 'approver'] = to_jsonb(OLD) - ARRAY['subject', 'version', 'approver']
                  ELSE false END)) THEN
      RAISE EXCEPTION 'only signing in is done this way, and it cannot write this to %', TG_TABLE_NAME
        USING ERRCODE = 'insufficient_privilege';
    END IF;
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
  FOREACH t IN ARRAY ARRAY['passkeys', 'sign_in_links', 'sessions', 'sign_in_key']
  LOOP
    EXECUTE format('CREATE TRIGGER each_source_writes_only_its_own BEFORE INSERT OR UPDATE OR DELETE ON %I FOR EACH ROW EXECUTE FUNCTION each_source_writes_only_its_own()', t);
    EXECUTE format('CREATE TRIGGER nothing_from_github BEFORE INSERT OR UPDATE OR DELETE ON %I FOR EACH ROW EXECUTE FUNCTION nothing_from_github()', t);
  END LOOP;
END $$;

-- A link and a passkey are never removed: history speaks of them.
GRANT SELECT, INSERT, UPDATE (sign_count) ON passkeys TO zentik_app;
-- Neither a link nor a session is stored already used or ended, and neither
-- says its own number.
GRANT SELECT, INSERT (token_hash, workspace_id, member_id, account_id, made_by, created_at, expires_at), UPDATE (used_at, opened_as) ON sign_in_links TO zentik_app;
GRANT SELECT, INSERT (token_hash, account_id, challenge, created_at, expires_at), UPDATE (ended_at), DELETE ON sessions TO zentik_app;
GRANT USAGE ON SEQUENCE sign_in_numbers TO zentik_app;
GRANT SELECT ON sign_in_key TO zentik_app;
