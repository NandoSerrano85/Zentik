package postgres

import (
	"context"
	"crypto/rand"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
	"github.com/NandoSerrano85/Zentik/tracker/internal/ports"
)

// shownNotOwned are the tables that belong to no workspace. Each row opens
// to whoever shows what it names; TestARowOpensOnlyToWhoeverShowsIt holds
// that, and reads this list.
var shownNotOwned = []string{"passkeys", "sessions", "sign_in_key"}

func bytesOf(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

// fillSignIn has one more person join the workspace by a link, with a
// passkey and a session, and leaves another with a link to open.
func fillSignIn(t *testing.T, s *Store, tn *tenant) {
	t.Helper()
	ctx := context.Background()
	var joined string
	opened := bytesOf(t, 32)
	tn.usedLink = opened
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.scope(ctx, tx, tn.ws, tn.owner); err != nil {
			return err
		}
		tn.link = bytesOf(t, 32)
		for _, p := range []struct {
			name    string
			link    []byte
			member  *string
			account *string
		}{{"Joined", opened, &joined, &tn.account}, {"Invited", tn.link, &tn.invited, &tn.linkAccount}} {
			if err := tx.QueryRow(ctx, `INSERT INTO members (workspace_id, kind, name, role, all_projects) VALUES ($1, 'person', $2, 'member', true) RETURNING id::text`, tn.ws, p.name).Scan(p.member); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, `INSERT INTO sign_in_links (token_hash, workspace_id, member_id, account_id, made_by, created_at, expires_at)
				VALUES ($1, $2, $3, gen_random_uuid(), $4, now(), now() + interval '1 day') RETURNING account_id::text`, p.link, tn.ws, *p.member, tn.person).Scan(p.account); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	tn.cred, tn.session = bytesOf(t, 32), bytesOf(t, 32)
	now := time.Now()
	err = s.OpenLink(ctx, domain.Link{TokenHash: opened, Account: tn.account}, domain.Passkey{CredentialID: tn.cred, Account: tn.account, PublicKey: []byte{1}}, true,
		domain.Session{TokenHash: tn.session, Account: tn.account, Challenge: bytesOf(t, 56), At: now, ExpiresAt: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
}

// try runs one statement in a transaction that shows what sh says, as the
// server would had it forgotten everything else.
func (s *Store) try(t *testing.T, sh showing, sql string, args ...any) (rows int64, err error) {
	t.Helper()
	err = pgx.BeginFunc(t.Context(), s.pool, func(tx pgx.Tx) error {
		if err := s.scope(t.Context(), tx, sh.workspaceID, sh.subject); err != nil {
			return err
		}
		if _, err := tx.Exec(t.Context(), showSQL, sh.args()...); err != nil {
			return err
		}
		tag, err := tx.Exec(t.Context(), sql, args...)
		rows = tag.RowsAffected()
		return err
	})
	return rows, err
}

// The tables that hold how people sign in, asked with no filter at all. A
// passkey and a session open to whoever shows them, a link to whoever shows
// it and to an owner of its workspace, and none of them to anybody else.
func TestARowOpensOnlyToWhoeverShowsIt(t *testing.T) {
	s := open(t)
	a, b := fill(t, s), fill(t, s)
	asAccount := domain.PasskeyIssuer + a.account
	for name, c := range map[string]struct {
		sh    showing
		table string
		want  int64
	}{
		"a passkey, shown":                       {showing{via: "signing-in", credential: a.cred}, "passkeys", 1},
		"a passkey, shown while joining":         {showing{via: "joining", credential: a.cred}, "passkeys", 1},
		"passkeys, showing none":                 {showing{via: "signing-in"}, "passkeys", 0},
		"passkeys, showing another thing":        {showing{via: "signing-in", session: a.cred, link: a.cred}, "passkeys", 0},
		"a passkey, by an owner who has its id":  {showing{credential: a.cred, workspaceID: a.ws, subject: a.owner}, "passkeys", 0},
		"a passkey, by whoever it belongs to":    {showing{workspaceID: a.ws, subject: asAccount}, "passkeys", 0},
		"a passkey, as a question":               {showing{via: "access", credential: a.cred, workspaceID: a.ws, subject: a.owner}, "passkeys", 0},
		"a session, shown":                       {showing{via: "signing-in", session: a.session, now: time.Now()}, "sessions", 1},
		"sessions, showing none":                 {showing{via: "signing-in", now: time.Now()}, "sessions", 0},
		"a session, by an owner who has it":      {showing{session: a.session, workspaceID: a.ws, subject: a.owner}, "sessions", 0},
		"a session, by whoever it belongs to":    {showing{workspaceID: a.ws, subject: asAccount}, "sessions", 0},
		"the key, while signing in":              {showing{via: "signing-in"}, "sign_in_key", 1},
		"the key, by an owner":                   {showing{workspaceID: a.ws, subject: a.owner}, "sign_in_key", 0},
		"links, by an owner":                     {showing{workspaceID: a.ws, subject: a.owner}, "sign_in_links", 2},
		"links, by a member":                     {showing{workspaceID: a.ws, subject: asAccount}, "sign_in_links", 0},
		"links, by another workspace's owner":    {showing{workspaceID: a.ws, subject: b.owner}, "sign_in_links", 0},
		"a link, shown":                          {showing{via: "joining", link: a.link}, "sign_in_links", 1},
		"links, showing none":                    {showing{via: "joining", workspaceID: a.ws, subject: a.owner}, "sign_in_links", 0},
		"a link, shown while signing in":         {showing{via: "signing-in", link: a.link}, "sign_in_links", 0},
		"who is here, by whoever shows a link":   {showing{via: "joining", link: a.link, workspaceID: a.ws}, "members", 0},
		"who is here, by the account of a link":  {showing{via: "joining", link: b.link, workspaceID: a.ws, subject: domain.PasskeyIssuer + b.linkAccount}, "members", 1}, // themselves, in b
		"a workspace, by whoever shows a link":   {showing{via: "joining", link: a.link, workspaceID: a.ws}, "workspaces", 0},
		"issues, by another's account of a link": {showing{via: "joining", link: a.link, workspaceID: a.ws, subject: "nobody"}, "issues", 0},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := s.try(t, c.sh, `SELECT * FROM `+c.table)
			if err != nil || got != c.want {
				t.Errorf("read %d rows, want %d (error %v)", got, c.want, err)
			}
		})
	}
	for _, table := range shownNotOwned {
		if got, err := s.try(t, showing{}, `SELECT * FROM `+table); err != nil || got != 0 {
			t.Errorf("%s: read %d rows with nothing shown (error %v)", table, got, err)
		}
	}
}

const makePasskey = `INSERT INTO passkeys (credential_id, account_id, public_key, may_sync, sign_count, created_at) VALUES ($1, $2, '\x01', false, 0, now())`

// What the database refuses of sign-in, whoever asks and whatever the
// server forgot.
func TestTheDatabaseHoldsTheRulesOfSigningIn(t *testing.T) {
	s := open(t)
	a, b := fill(t, s), fill(t, s)
	owner := showing{workspaceID: a.ws, subject: a.owner}
	now := time.Now()
	signing := showing{via: "signing-in", credential: a.cred, session: a.session, now: now}
	fresh := bytesOf(t, 32)
	joining := showing{via: "joining", link: a.link, credential: fresh, session: bytesOf(t, 32), workspaceID: a.ws, subject: domain.PasskeyIssuer + a.linkAccount, now: now}
	late := joining
	late.now = now.Add(25 * time.Hour)
	starting := signing
	starting.session = bytesOf(t, 32)

	var gone string
	err := pgx.BeginFunc(t.Context(), s.pool, func(tx pgx.Tx) error {
		if err := s.scope(t.Context(), tx, a.ws, a.owner); err != nil {
			return err
		}
		return tx.QueryRow(t.Context(), `INSERT INTO members (workspace_id, kind, name, role, all_projects, ended_at) VALUES ($1, 'person', 'Gone', 'member', true, now()) RETURNING id::text`, a.ws).Scan(&gone)
	})
	if err != nil {
		t.Fatal(err)
	}

	session := `INSERT INTO sessions (token_hash, account_id, challenge, created_at, expires_at) VALUES ($1, $2, sha256($1), now(), now() + $3::interval)`
	link := `INSERT INTO sign_in_links (token_hash, workspace_id, member_id, account_id, made_by, created_at, expires_at) VALUES (sha256(gen_random_uuid()::text::bytea), $1, $2, gen_random_uuid(), $3, now(), now() + $4::interval)`
	for _, c := range []struct {
		name string
		sh   showing
		sql  string
		args []any
		want string
	}{
		{"a passkey made with no link", signing, makePasskey, []any{a.cred, a.account}, insufficientPrivilege},
		{"a passkey made by an owner", owner, makePasskey, []any{fresh, a.linkAccount}, insufficientPrivilege},
		{"a passkey for another account than the link's", joining, makePasskey, []any{fresh, b.linkAccount}, insufficientPrivilege},
		{"a second passkey for an account that has one", joining, makePasskey, []any{fresh, a.account}, insufficientPrivilege},
		{"a passkey after the link's time", late, makePasskey, []any{fresh, a.linkAccount}, insufficientPrivilege},
		{"a passkey given another key", signing, `UPDATE passkeys SET public_key = '\x02'`, nil, insufficientPrivilege},
		{"a passkey given to another account", signing, `UPDATE passkeys SET account_id = gen_random_uuid()`, nil, insufficientPrivilege},
		{"a passkey removed", signing, `DELETE FROM passkeys`, nil, insufficientPrivilege},

		{"a session for another account than the passkey's", starting, session, []any{starting.session, b.account, "1 hour"}, insufficientPrivilege},
		{"a session with no passkey shown", showing{via: "signing-in", session: starting.session, now: now}, session, []any{starting.session, a.account, "1 hour"}, insufficientPrivilege},
		{"a session by an owner", owner, session, []any{starting.session, a.account, "1 hour"}, insufficientPrivilege},
		{"a session longer than 12 hours", starting, session, []any{starting.session, a.account, "13 hours"}, checkViolation},
		{"a session made longer", signing, `UPDATE sessions SET expires_at = expires_at + interval '1 hour'`, nil, insufficientPrivilege},
		{"a session cleared away before its time", signing, `DELETE FROM sessions`, nil, insufficientPrivilege},

		{"a link by a member", showing{workspaceID: a.ws, subject: domain.PasskeyIssuer + a.account}, link, []any{a.ws, a.plain, a.plain, "1 day"}, insufficientPrivilege},
		{"a link in somebody else's name", owner, link, []any{a.ws, a.plain, a.invited, "1 day"}, insufficientPrivilege},
		{"a link for an agent", owner, link, []any{a.ws, a.spare, a.person, "1 day"}, insufficientPrivilege},
		{"a link for somebody in another workspace", owner, link, []any{a.ws, b.plain, a.person, "1 day"}, insufficientPrivilege},
		{"a link that lasts longer than 3 days", owner, link, []any{a.ws, a.plain, a.person, "4 days"}, checkViolation},
		{"a link opened by an owner", owner, `UPDATE sign_in_links SET used_at = now(), opened_as = account_id`, nil, insufficientPrivilege},
		{"a link opened with no passkey", joining, `UPDATE sign_in_links SET used_at = now(), opened_as = account_id`, nil, insufficientPrivilege},
		{"a used link, opened again with the passkey it made", showing{via: "joining", link: a.usedLink, credential: a.cred, session: bytesOf(t, 32), workspaceID: a.ws, subject: domain.PasskeyIssuer + a.account, now: now}, `UPDATE sign_in_links SET used_at = now() + interval '1 minute', opened_as = opened_as`, nil, insufficientPrivilege},
		{"a link for somebody whose access ended", owner, link, []any{a.ws, gone, a.person, "1 day"}, insufficientPrivilege},
		{"a link that is made to last", owner, `UPDATE sign_in_links SET expires_at = expires_at + interval '1 day'`, nil, insufficientPrivilege},
		{"a link removed", owner, `DELETE FROM sign_in_links`, nil, insufficientPrivilege},

		{"somebody made an owner before they joined", owner, `UPDATE members SET role = 'owner' WHERE id = $1`, []any{a.invited}, insufficientPrivilege},
		{"a sign-in changed by whoever shows a link", joining, `UPDATE members SET subject = 'passkey:' || $1::text WHERE subject = app_subject()`, []any{b.account}, insufficientPrivilege},
		{"somebody added as the account of a passkey, with no link", owner, `INSERT INTO members (workspace_id, kind, name, subject, role, all_projects) VALUES ($1, 'person', 'Planted', 'passkey:' || $2::text, 'member', true)`, []any{a.ws, b.account}, insufficientPrivilege},
		{"a sign-in made into a provider's by whoever shows a link", joining, `UPDATE members SET subject = 'https://id.example.com|1' WHERE subject = app_subject()`, nil, insufficientPrivilege},
		{"a role changed by whoever shows a link", joining, `UPDATE members SET role = 'approver' WHERE subject = app_subject()`, nil, insufficientPrivilege},
		{"a sign-in of somebody who joined, changed by an owner", owner, `UPDATE members SET subject = 'passkey:' || $1::text WHERE subject = 'passkey:' || $2::text`, []any{b.account, a.account}, insufficientPrivilege},
		{"somebody else's history written by whoever shows a link", joining, `INSERT INTO member_events (workspace_id, member_id, actor_id, kind) VALUES ($1, $2, $2, 'link_opened')`, []any{a.ws, a.person}, insufficientPrivilege},
		{"an issue written by whoever shows a link", joining, `UPDATE issues SET title = 'Planted'`, nil, insufficientPrivilege},
		{"a comment written while signing in", showing{via: "signing-in", workspaceID: a.ws, subject: a.owner}, `INSERT INTO comments (workspace_id, issue_id, author_id, body) VALUES ($1, $2, $3, 'Planted')`, []any{a.ws, a.issue, a.person}, insufficientPrivilege},
		{"a project made while signing in", showing{via: "signing-in", workspaceID: a.ws, subject: a.owner}, `INSERT INTO projects (workspace_id, key, name) VALUES ($1, 'PLANT', 'Planted')`, []any{a.ws}, insufficientPrivilege},
		{"the key changed", signing, `UPDATE sign_in_key SET key = sha256('mine')`, nil, insufficientPrivilege},
	} {
		t.Run(c.name, func(t *testing.T) {
			if n, err := s.try(t, c.sh, c.sql, c.args...); code(err) != c.want {
				t.Errorf("changed %d rows, error %v; want it refused with %s", n, err, c.want)
			}
		})
	}
}

// A link for somebody whose access has ended since makes nothing, and giving
// their access back does not bring it back: an owner who ended it because the
// link went astray has stopped the link. A new one works.
func TestALinkOfSomebodyWhoseAccessEndedMakesNothing(t *testing.T) {
	s := open(t)
	a := fill(t, s)
	owner := showing{workspaceID: a.ws, subject: a.owner}
	joining := showing{via: "joining", link: a.link, credential: bytesOf(t, 32), workspaceID: a.ws, subject: domain.PasskeyIssuer + a.linkAccount, now: time.Now()}
	for _, c := range []struct{ ended, want string }{{"now()", insufficientPrivilege}, {"NULL", insufficientPrivilege}} {
		if _, err := s.try(t, owner, `UPDATE members SET ended_at = `+c.ended+` WHERE id = $1`, a.invited); err != nil {
			t.Fatal(err)
		}
		if _, err := s.try(t, joining, makePasskey, joining.credential, a.linkAccount); code(err) != c.want {
			t.Errorf("ended %s: %v, want %q", c.ended, err, c.want)
		}
		if l, _, err := s.Link(t.Context(), a.link, time.Now()); err != nil || l != nil {
			t.Errorf("ended %s: the link still says what it is for: %+v, %v", c.ended, l, err)
		}
	}
	var got domain.Member
	err := s.InWorkspace(t.Context(), a.ws, a.owner, func(tx ports.Tx) error {
		members, err := tx.Members()
		for _, m := range members {
			if m.ID == a.invited {
				got = m
			}
		}
		return err
	})
	if err != nil || got.SignsIn != domain.ByLink || got.LinkUntil != nil {
		t.Errorf("an owner is told %q until %v (%v); want that they wait for a link and that there is none", got.SignsIn, got.LinkUntil, err)
	}
	if _, err := s.try(t, owner, `UPDATE members SET role = 'owner' WHERE id = $1`, a.invited); code(err) != insufficientPrivilege {
		t.Errorf("somebody whose link was stopped was made an owner: %v", err)
	}
	next := makeLink(t, s, a, a.invited, time.Now())
	if l, _, err := s.Link(t.Context(), next, time.Now()); err != nil || l == nil {
		t.Errorf("a new link after that: %+v, %v", l, err)
	}
}

// makeLink makes a link as the owner does, at a time a clock says.
func makeLink(t *testing.T, s *Store, tn tenant, member string, at time.Time) (hash []byte) {
	t.Helper()
	hash = bytesOf(t, 32)
	err := s.InWorkspace(t.Context(), tn.ws, tn.owner, func(tx ports.Tx) error {
		return tx.InsertLink(domain.Link{TokenHash: hash, MemberID: member, Account: uuid(t, s), MadeBy: tn.person, At: at, ExpiresAt: at.Add(time.Hour)})
	})
	if err != nil {
		t.Fatal(err)
	}
	return hash
}

// Which link is the newer is not for a clock to say: one may step back, and
// two trackers never agree.
func TestTheNewerLinkIsTheOneMadeLater(t *testing.T) {
	s := open(t)
	a := fill(t, s)
	now := time.Now()
	older := makeLink(t, s, a, a.invited, now)
	newer := makeLink(t, s, a, a.invited, now.Add(-10*time.Minute))
	if l, _, err := s.Link(t.Context(), older, now); err != nil || l != nil {
		t.Errorf("the older still works: %+v, %v", l, err)
	}
	if l, _, err := s.Link(t.Context(), newer, now); err != nil || l == nil {
		t.Errorf("the newer does not work: %+v, %v", l, err)
	}
}

// Where somebody's sign-ins are counted from is nobody's to say, and neither
// is the number of a link or a session. Otherwise an old session could be
// let back in by one statement.
func TestNobodySaysWhereSignInsCountFrom(t *testing.T) {
	s := open(t)
	a := fill(t, s)
	from := func() int {
		return number(t, s, a.ws, a.owner, `SELECT signs_in_from::int FROM members WHERE subject = 'passkey:`+a.account+`'`)
	}
	owner := showing{workspaceID: a.ws, subject: a.owner}
	was := from()
	if was == 0 {
		t.Fatal("a link did not move where sign-ins are counted from")
	}
	for _, sql := range []string{`UPDATE members SET signs_in_from = 0`, `UPDATE members SET ended_at = now() WHERE subject = 'passkey:' || $1::text`} {
		args := []any{}
		if strings.Contains(sql, "$1") {
			args = append(args, a.account)
		}
		if _, err := s.try(t, owner, sql, args...); err != nil {
			t.Fatal(err)
		}
		if got := from(); got != was {
			t.Errorf("%s: counted from %d, want %d still", sql, got, was)
		}
	}
	if _, err := s.try(t, owner, `UPDATE members SET ended_at = NULL, signs_in_from = 0 WHERE subject = 'passkey:' || $1::text`, a.account); err != nil {
		t.Fatal(err)
	}
	if got := from(); got <= was {
		t.Errorf("after access was given back: counted from %d, want more than %d", got, was)
	}
	if _, err := s.try(t, owner, `INSERT INTO members (workspace_id, kind, name, role, all_projects, signs_in_from) VALUES ($1, 'person', 'Counted', 'member', true, -5)`, a.ws); err != nil {
		t.Fatal(err)
	}
	if got := number(t, s, a.ws, a.owner, `SELECT signs_in_from::int FROM members WHERE name = 'Counted'`); got != 0 {
		t.Errorf("somebody added is counted from %d", got)
	}
}

// Ending somebody's access is told from nobody having had it: a passkey that
// was replaced or ended here opens no link here, and the one who shows it is
// told what to do.
func TestAPasskeyThatWasHereOpensNoLink(t *testing.T) {
	s := open(t)
	a := fill(t, s)
	ctx := t.Context()
	var joined string
	if err := s.InWorkspace(ctx, a.ws, a.owner, func(tx ports.Tx) error {
		members, err := tx.Members()
		for _, m := range members {
			if m.Subject == domain.PasskeyIssuer+a.account {
				joined = m.ID
			}
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	try := func(what string, link []byte, says string) {
		t.Helper()
		l, _, err := s.Link(ctx, link, time.Now())
		if err != nil || l == nil {
			t.Fatalf("%s: the link: %+v, %v", what, l, err)
		}
		now := time.Now()
		err = s.OpenLink(ctx, *l, domain.Passkey{CredentialID: a.cred, Account: a.account}, false, domain.Session{TokenHash: bytesOf(t, 32), Account: a.account, Challenge: bytesOf(t, 56), At: now, ExpiresAt: now.Add(time.Hour)})
		if err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v, want a refusal that says %q", what, err, says)
		}
		// And by the database alone.
		sh := showing{via: "joining", link: link, credential: a.cred, workspaceID: a.ws, subject: domain.PasskeyIssuer + l.Account, now: now}
		if _, err := s.try(t, sh, `UPDATE sign_in_links SET used_at = now(), opened_as = $1`, a.account); code(err) != insufficientPrivilege {
			t.Errorf("%s, asked of the database: %v", what, err)
		}
	}
	try("somebody else's link, by one who is here", a.link, "sign in with it")
	try("their own new link, by the passkey it replaced", makeLink(t, s, a, joined, time.Now()), "Make a new passkey")
	b := fill(t, s)
	a = b
	if _, err := s.try(t, showing{workspaceID: b.ws, subject: b.owner}, `UPDATE members SET ended_at = now() WHERE subject = 'passkey:' || $1::text`, b.account); err != nil {
		t.Fatal(err)
	}
	try("a link for the same person, added again after their access ended", b.link, "Make a new passkey")
}

// Sessions whose time has passed go as others come, so that they do not
// pile up. That one which still stands never goes is the database's to hold:
// see "a session cleared away before its time".
func TestSessionsWhoseTimeHasPassedGo(t *testing.T) {
	s := open(t)
	a := fill(t, s)
	// A time long ago, so that this clears no other test's sessions.
	then := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(time.Now().UnixNano() % int64(24*365*time.Hour)))
	start := func(at time.Time) {
		t.Helper()
		if err := s.StartSession(t.Context(), domain.Passkey{CredentialID: a.cred, Account: a.account},
			domain.Session{TokenHash: bytesOf(t, 32), Account: a.account, Challenge: bytesOf(t, 56), At: at, ExpiresAt: at.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	passed := func(at time.Time) int64 {
		t.Helper()
		n, err := s.try(t, showing{via: "signing-in", now: at}, `SELECT 1 FROM sessions WHERE account_id = $1 AND expires_at <= app_expiry_now()`, a.account)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	// Another test's sign-in, at this same moment, may clear these as well.
	start(then)
	start(then.Add(30 * time.Minute))
	start(then.Add(100 * time.Minute)) // the time of both has passed by now
	if got := passed(then.Add(101 * time.Minute)); got != 0 {
		t.Errorf("%d left whose time had passed, want none", got)
	}
	if _, err := s.try(t, showing{via: "signing-in", now: time.Now()}, `DELETE FROM sessions WHERE account_id = $1 AND created_at < '2002-06-01'`, a.account); err != nil {
		t.Fatal(err)
	}
}

// One server takes one way to sign in. After a move from a provider to
// passkeys, an owner who only has the provider's sign-in is not the one who
// is left, and neither is one with a passkey where a provider signs people
// in.
func TestAnOwnerWhoSignsInAnotherWayIsNotLeft(t *testing.T) {
	s := open(t)
	a := fill(t, s) // its owner has a provider's sign-in, and one member a passkey
	theirs := domain.PasskeyIssuer + a.account
	if _, err := s.try(t, showing{workspaceID: a.ws, subject: theirs}, `UPDATE members SET signed_in_at = now() WHERE subject = app_subject()`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.try(t, showing{workspaceID: a.ws, subject: a.owner}, `UPDATE members SET role = 'owner' WHERE subject = $1`, theirs); err != nil {
		t.Fatal(err)
	}
	for _, who := range []string{theirs, a.owner} {
		if _, err := s.try(t, showing{workspaceID: a.ws, subject: who}, `UPDATE members SET role = 'member' WHERE subject = app_subject()`); code(err) != restrictViolation {
			t.Errorf("%s stepped down and left an owner who cannot sign in here: %v", who, err)
		}
	}
}

// Where people use passkeys, somebody with a provider's sign-in comes in by a
// link, which goes to whoever gets hold of it. So they are made no owner
// before, nor added as one. Where people use a provider, they are.
func TestWhoComesInByALinkIsNoOwnerYet(t *testing.T) {
	s := open(t)
	a := fill(t, s)
	passkey := domain.PasskeyIssuer + a.account
	if _, err := s.try(t, showing{workspaceID: a.ws, subject: a.owner}, `UPDATE members SET role = 'owner' WHERE subject = $1`, passkey); err != nil {
		t.Fatal(err)
	}
	for what, c := range map[string]struct {
		sql string
		arg string
	}{
		"made one":     {`UPDATE members SET role = 'owner' WHERE id = $1::uuid`, a.plain},
		"added as one": {`INSERT INTO members (workspace_id, kind, name, subject, role, all_projects) VALUES (app_workspace_id(), 'person', 'New', $1, 'owner', true)`, "https://id.example.com|" + uuid(t, s)},
	} {
		if _, err := s.try(t, showing{workspaceID: a.ws, subject: passkey}, c.sql, c.arg); code(err) != insufficientPrivilege {
			t.Errorf("%s, by an owner with a passkey: %v", what, err)
		}
		if n, err := s.try(t, showing{workspaceID: a.ws, subject: a.owner}, c.sql, c.arg); err != nil || n != 1 {
			t.Errorf("%s, by an owner with a provider's sign-in: %d, %v", what, n, err)
		}
	}
}

// A link that is opened while a newer one is being made opens nothing, and
// nobody is told that it did.
func TestALinkOpenedWhileItIsReplaced(t *testing.T) {
	s := open(t)
	a, b := fill(t, s), fill(t, s)
	ctx := t.Context()
	for name, known := range map[string]bool{"a new passkey": false, "one they had": true} {
		l, _, err := s.Link(ctx, makeLink(t, s, a, a.invited, time.Now()), time.Now())
		if err != nil || l == nil {
			t.Fatalf("the link: %+v, %v", l, err)
		}
		now := time.Now()
		k := domain.Passkey{CredentialID: bytesOf(t, 32), Account: l.Account, PublicKey: []byte{1}}
		if known {
			k = domain.Passkey{CredentialID: b.cred, Account: b.account}
		}
		err = meet(t, s, a.ws, a.owner, func(tx *txStore) error {
			return tx.InsertLink(domain.Link{TokenHash: bytesOf(t, 32), MemberID: a.invited, Account: uuid(t, s), MadeBy: a.person, At: now, ExpiresAt: now.Add(time.Hour)})
		}, func() error {
			return s.OpenLink(ctx, *l, k, !known, domain.Session{TokenHash: bytesOf(t, 32), Account: k.Account, Challenge: bytesOf(t, 56), At: now, ExpiresAt: now.Add(time.Hour)})
		}, func(*txStore) error { return nil })
		if err == nil || !strings.Contains(err.Error(), linkUsed) {
			t.Errorf("%s: %v, want a refusal that says %q", name, err, linkUsed)
		}
	}
	if n := number(t, s, a.ws, a.owner, `SELECT count(*)::int FROM member_events WHERE kind = 'link_opened' AND member_id = '`+a.invited+`'`); n != 0 {
		t.Errorf("history says %d times that it was opened", n)
	}
}

// Somebody who opens a link gets the place it is for and no more: not in the
// same breath either, when the link has just been opened and they are in.
func TestOpeningALinkGivesNothingElse(t *testing.T) {
	s := open(t)
	a := fill(t, s)
	sh := showing{via: "joining", link: a.link, credential: bytesOf(t, 32), session: bytesOf(t, 32), workspaceID: a.ws, subject: domain.PasskeyIssuer + a.linkAccount, now: time.Now()}
	for _, set := range []string{`role = 'owner'`, `role = 'approver'`, `name = 'Somebody else'`, `signed_in_at = now()`, `ended_at = now()`, `all_projects = false`} {
		err := pgx.BeginFunc(t.Context(), s.pool, func(tx pgx.Tx) error {
			if err := s.scope(t.Context(), tx, sh.workspaceID, sh.subject); err != nil {
				return err
			}
			for _, step := range []struct {
				sql  string
				args []any
			}{{showSQL, sh.args()}, {makePasskey, []any{sh.credential, a.linkAccount}}, {`UPDATE sign_in_links SET used_at = now(), opened_as = account_id WHERE used_at IS NULL`, nil}} {
				if _, err := tx.Exec(t.Context(), step.sql, step.args...); err != nil {
					t.Fatalf("%s: %v", step.sql, err)
				}
			}
			tag, err := tx.Exec(t.Context(), `UPDATE members SET `+set+` WHERE subject = app_subject()`)
			if err == nil {
				t.Errorf("%s: done to %d members", set, tag.RowsAffected())
			}
			return err
		})
		if code(err) != insufficientPrivilege {
			t.Errorf("%s: %v, want it refused", set, err)
		}
	}
}

// What the server's role may do to these tables at all, whatever the
// policies and triggers then say. Nothing in them is removed but a session
// whose time has passed, no row can be changed as a whole, and no link or
// session is stored already used or ended, or says its own number.
func TestWhatTheServersRoleMayDoToSignIn(t *testing.T) {
	s := open(t)
	for table, want := range map[string]string{
		"passkeys":      "SELECT INSERT; stores account_id created_at credential_id may_sync public_key sign_count; changes sign_count",
		"sign_in_links": "SELECT; stores account_id created_at expires_at made_by member_id token_hash workspace_id; changes opened_as used_at",
		"sessions":      "SELECT DELETE; stores account_id challenge created_at expires_at token_hash; changes ended_at",
		"sign_in_key":   "SELECT",
	} {
		var got string
		err := s.pool.QueryRow(t.Context(), `SELECT concat_ws('; ',
			(SELECT string_agg(p, ' ' ORDER BY n) FROM unnest(ARRAY['SELECT', 'INSERT', 'UPDATE', 'DELETE', 'TRUNCATE']) WITH ORDINALITY x(p, n) WHERE has_table_privilege($1, $2, p)),
			(SELECT 'stores ' || string_agg(attname, ' ' ORDER BY attname) FROM pg_attribute WHERE attrelid = $2::regclass AND attnum > 0 AND has_column_privilege($1, $2, attname, 'INSERT')),
			(SELECT 'changes ' || string_agg(attname, ' ' ORDER BY attname) FROM pg_attribute WHERE attrelid = $2::regclass AND attnum > 0 AND has_column_privilege($1, $2, attname, 'UPDATE')))`, AppRole, table).Scan(&got)
		if err != nil || got != want {
			t.Errorf("%s: may %q, want %q (%v)", table, got, want, err)
		}
	}
}

// A session ends once, and does not begin again.
func TestASessionEndsForGood(t *testing.T) {
	s := open(t)
	a := fill(t, s)
	sh := showing{via: "signing-in", session: a.session, now: time.Now()}
	for k, c := range []struct{ sql, want string }{
		{`UPDATE sessions SET ended_at = NULL`, insufficientPrivilege},
		{`UPDATE sessions SET ended_at = now()`, ""},
		{`UPDATE sessions SET ended_at = now() + interval '1 hour'`, insufficientPrivilege},
		{`UPDATE sessions SET ended_at = NULL`, insufficientPrivilege},
	} {
		if n, err := s.try(t, sh, c.sql); code(err) != c.want || (c.want == "" && n != 1) {
			t.Errorf("step %d, %s: %d rows, %v, want %q", k, c.sql, n, err, c.want)
		}
	}
}

// A passkey's count goes up or, where the device keeps none, stays at none.
func TestAPasskeysCountOnlyGoesUp(t *testing.T) {
	s := open(t)
	a := fill(t, s)
	sh := showing{via: "signing-in", credential: a.cred}
	for _, c := range []struct {
		to   int
		want string
	}{{0, ""}, {5, ""}, {5, insufficientPrivilege}, {4, insufficientPrivilege}, {0, insufficientPrivilege}, {6, ""}} {
		if _, err := s.try(t, sh, `UPDATE passkeys SET sign_count = $1`, c.to); code(err) != c.want {
			t.Errorf("to %d: %v, want %q", c.to, err, c.want)
		}
	}
}

// A link is written into history by the database, both when it is made and
// when it is opened, so no way of making one can leave that out. From the
// moment there is one, what the member signed in with before is gone.
func TestALinkIsInHistoryAndReplacesWhatWasThere(t *testing.T) {
	s := open(t)
	a := fill(t, s)
	ctx := t.Context()
	subject := func(member string) (out string) {
		t.Helper()
		err := s.InWorkspace(ctx, a.ws, a.owner, func(tx ports.Tx) error {
			members, err := tx.Members()
			for _, m := range members {
				if m.ID == member {
					out = m.Subject
				}
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	history := func(member string) string {
		t.Helper()
		var kinds []string
		err := s.InWorkspace(ctx, a.ws, a.owner, func(tx ports.Tx) error {
			events, err := tx.AccessEvents(member, 0, 50)
			for _, e := range events {
				who := "themselves"
				if e.ActorID != member {
					who = "an owner"
				}
				kinds = append([]string{e.Kind + " by " + who}, kinds...)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(kinds, ", ")
	}
	if got := history(a.invited); got != "link_made by an owner" {
		t.Errorf("history of somebody invited: %s", got)
	}
	// A newer link: the older one makes an account that is nobody's now.
	newer := bytesOf(t, 32)
	err := s.InWorkspace(ctx, a.ws, a.owner, func(tx ports.Tx) error {
		now := time.Now()
		return tx.InsertLink(domain.Link{TokenHash: newer, MemberID: a.invited, Account: uuid(t, s), MadeBy: a.person, At: now, ExpiresAt: now.Add(time.Hour)})
	})
	if err != nil {
		t.Fatal(err)
	}
	if l, _, err := s.Link(ctx, a.link, time.Now()); err != nil || l != nil {
		t.Errorf("the older link still works: %+v, %v", l, err)
	}
	old := showing{via: "joining", link: a.link, credential: bytesOf(t, 32), workspaceID: a.ws, subject: domain.PasskeyIssuer + a.linkAccount, now: time.Now()}
	if _, err := s.try(t, old, makePasskey, old.credential, a.linkAccount); code(err) != insufficientPrivilege {
		t.Errorf("the older link made a passkey: %v", err)
	}
	l, m, err := s.Link(ctx, newer, time.Now())
	if err != nil || l == nil || m.Member.ID != a.invited || m.Workspace.ID != a.ws {
		t.Fatalf("the newer link: %+v, %+v, %v", l, m, err)
	}
	if _, err := s.try(t, showing{workspaceID: a.ws, subject: a.owner}, `UPDATE members SET subject = 'passkey:' || $1::text WHERE id = $2`, a.linkAccount, a.invited); code(err) != insufficientPrivilege {
		t.Errorf("an owner brought an older link back, which history would not say: %v", err)
	}
	if l, _, err := s.Link(ctx, newer, time.Now().Add(2*time.Hour)); err != nil || l != nil {
		t.Errorf("a link works after its time: %+v, %v", l, err)
	}
	// Opened with the passkey somebody has, who is in another workspace.
	b := fill(t, s)
	now := time.Now()
	in := domain.Session{TokenHash: bytesOf(t, 32), Account: b.account, Challenge: bytesOf(t, 56), At: now, ExpiresAt: now.Add(time.Hour)}
	if err := s.OpenLink(ctx, *l, domain.Passkey{CredentialID: b.cred, Account: b.account}, false, in); err != nil {
		t.Fatal(err)
	}
	if got := subject(a.invited); got != domain.PasskeyIssuer+b.account {
		t.Errorf("they sign in as %s, want the account they had", got)
	}
	if got := history(a.invited); got != "link_made by an owner, link_made by an owner, link_opened by themselves" {
		t.Errorf("history after: %s", got)
	}
	if ms, err := s.Memberships(ctx, domain.Identity{Subject: domain.PasskeyIssuer + b.account, Session: domain.AnySession}); err != nil || len(ms) != 2 {
		t.Errorf("one passkey opens %d workspaces (%v), want both", len(ms), err)
	}
	// Once.
	in.TokenHash, in.Challenge = bytesOf(t, 32), bytesOf(t, 56)
	if err := s.OpenLink(ctx, *l, domain.Passkey{CredentialID: b.cred, Account: b.account}, false, in); err == nil {
		t.Error("the link opened a second time")
	}
}

// Two owners who make a link for each other at the same moment would both be
// signed out with nobody to ask. So would one who makes a link while the
// other ends their access or takes their role. Here the first has done its
// work and not yet said so when the second begins, which is the worst moment.
func TestTwoOwnersCannotLockEachOtherOut(t *testing.T) {
	s := open(t)
	ctx := t.Context()
	link := func(tn tenant, by, whose string) func(pgx.Tx) error {
		return func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO sign_in_links (token_hash, workspace_id, member_id, account_id, made_by, created_at, expires_at)
				VALUES (sha256(gen_random_uuid()::text::bytea), $1, $2, gen_random_uuid(), $3, now(), now() + interval '1 day')`, tn.ws, whose, by)
			return err
		}
	}
	change := func(whose, set string) func(pgx.Tx) error {
		return func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE members SET `+set+` WHERE id = $1`, whose)
			return err
		}
	}
	for name, does := range map[string]func(tn tenant, other string) (first, then func(pgx.Tx) error){
		"a link each": func(tn tenant, other string) (_, _ func(pgx.Tx) error) {
			return link(tn, tn.person, other), link(tn, other, tn.person)
		},
		"a role taken, then a link": func(tn tenant, other string) (_, _ func(pgx.Tx) error) {
			return change(other, `role = 'member'`), link(tn, other, tn.person)
		},
		"access ended, then a link": func(tn tenant, other string) (_, _ func(pgx.Tx) error) {
			return change(other, `ended_at = now()`), link(tn, other, tn.person)
		},
		"a link, then a role taken": func(tn tenant, other string) (_, _ func(pgx.Tx) error) {
			return link(tn, tn.person, other), change(tn.person, `role = 'member'`)
		},
		"a link, then access ended": func(tn tenant, other string) (_, _ func(pgx.Tx) error) {
			return link(tn, tn.person, other), change(tn.person, `ended_at = now()`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			tn := fill(t, s)
			second := "rls-second:" + tn.ws
			if _, err := s.try(t, showing{workspaceID: tn.ws, subject: tn.owner}, `INSERT INTO members (workspace_id, kind, name, subject, role, all_projects) VALUES ($1, 'person', 'Second owner', $2, 'owner', true)`, tn.ws, second); err != nil {
				t.Fatal(err)
			}
			if _, err := s.try(t, showing{workspaceID: tn.ws, subject: second}, `UPDATE members SET signed_in_at = now() WHERE subject = app_subject()`); err != nil {
				t.Fatal(err)
			}
			var other string
			begin := func(subject string) pgx.Tx {
				t.Helper()
				tx, err := s.pool.Begin(ctx)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
				if err := s.scope(ctx, tx, tn.ws, subject); err != nil {
					t.Fatal(err)
				}
				return tx
			}
			one, two := begin(tn.owner), begin(second)
			if err := one.QueryRow(ctx, `SELECT id::text FROM members WHERE subject = $1`, second).Scan(&other); err != nil {
				t.Fatal(err)
			}
			first, then := does(tn, other)
			if err := first(one); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() {
				err := then(two)
				if err == nil {
					err = two.Commit(ctx)
				}
				done <- err
			}()
			select {
			case err := <-done:
				t.Fatalf("the second did not wait for the first: %v", err)
			case <-time.After(200 * time.Millisecond):
			}
			if err := one.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if err := <-done; code(err) != insufficientPrivilege && code(err) != restrictViolation {
				t.Errorf("the second: %v; want it refused", err)
			}
			var left int
			tx := begin("")
			if _, err := tx.Exec(ctx, `SELECT set_config('app.via', 'access', true)`); err != nil {
				t.Fatal(err)
			}
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM members WHERE role = 'owner' AND ended_at IS NULL AND NOT waits_on_a_link(id)`).Scan(&left); err != nil || left != 1 {
				t.Errorf("%d owners can sign in, want 1 (%v)", left, err)
			}
		})
	}
}

// An owner who has lost their passkey is not the owner who is left. The one
// who asks has a passkey, as the other will, so that only the wait tells them
// apart.
func TestAnOwnerWhoWaitsForALinkIsNotLeft(t *testing.T) {
	s := open(t)
	tn := fill(t, s)
	stays := domain.PasskeyIssuer + tn.account
	for _, step := range []struct {
		sh   showing
		sql  string
		args []any
	}{
		{showing{workspaceID: tn.ws, subject: stays}, `UPDATE members SET signed_in_at = now() WHERE subject = app_subject()`, nil},
		{showing{workspaceID: tn.ws, subject: tn.owner}, `UPDATE members SET role = 'owner' WHERE subject = $1`, []any{stays}},
		{showing{workspaceID: tn.ws, subject: stays}, `INSERT INTO sign_in_links (token_hash, workspace_id, member_id, account_id, made_by, created_at, expires_at)
			SELECT sha256(id::text::bytea), workspace_id, $1, gen_random_uuid(), id, now(), now() + interval '1 day' FROM members WHERE subject = app_subject()`, []any{tn.person}},
	} {
		if n, err := s.try(t, step.sh, step.sql, step.args...); err != nil || n != 1 {
			t.Fatalf("%s: %d rows, %v", step.sql, n, err)
		}
	}
	for _, sql := range []string{`UPDATE members SET role = 'member' WHERE subject = app_subject()`, `UPDATE members SET ended_at = now() WHERE subject = app_subject()`} {
		if _, err := s.try(t, showing{workspaceID: tn.ws, subject: stays}, sql); code(err) != restrictViolation {
			t.Errorf("%s: %v; want it refused, because the other owner cannot sign in", sql, err)
		}
	}
}
