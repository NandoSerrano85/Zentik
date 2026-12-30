package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/NandoSerrano85/Zentik/tracker/internal/ports"
	"github.com/NandoSerrano85/Zentik/tracker/internal/testdb"
)

// A password made for this run and never written down.
func madePassword(t *testing.T) string {
	t.Helper()
	random := make([]byte, 24)
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(random)
}

// The owner's connection, and a role name this test may use: gone before
// the test and after it.
func loginTest(t *testing.T, name string) (context.Context, *pgx.Conn) {
	t.Helper()
	open(t) // migrated, so AppRole is there
	ctx := context.Background()
	config, err := pgx.ParseConfig(testdb.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	config.Tracer = &sent{}
	admin, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	drop := func() {
		if _, err := admin.Exec(ctx, `DROP ROLE IF EXISTS `+name); err != nil {
			t.Errorf("remove %s: %v", name, err)
		}
	}
	drop()
	t.Cleanup(func() {
		drop()
		_ = admin.Close(ctx)
	})
	return ctx, admin
}

// sent keeps everything a connection sends the server: each statement and
// what was given with it.
type sent struct{ all []string }

func (s *sent) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	s.all = append(s.all, q.SQL, fmt.Sprint(q.Args...))
	return ctx
}

func (*sent) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func as(t *testing.T, name, password string) string {
	t.Helper()
	u, err := url.Parse(testdb.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(name, password)
	return u.String()
}

// What a deployment runs before the tracker starts leaves a login that the
// tracker accepts outside development, and that works.
func TestTheLoginPrepareMakesHasNoRightsOfItsOwn(t *testing.T) {
	const name = "zentik_login_made_test"
	ctx, admin := loginTest(t, name)
	first := madePassword(t)
	if err := ensureLogin(ctx, admin, name, first); err != nil {
		t.Fatal(err)
	}
	// The server is never sent the password, in a statement or beside one,
	// so no setting of the server's can write it to a log. It is sent what
	// PostgreSQL would have stored for it, worked out here.
	wire := admin.Config().Tracer.(*sent).all
	if len(wire) == 0 {
		t.Fatal("nothing was seen of what was sent, so this test shows nothing")
	}
	for _, text := range wire {
		if strings.Contains(text, first) {
			t.Errorf("the password was sent to the server, in %q", strings.ReplaceAll(text, first, "(the password)"))
		}
	}

	s, err := Open(ctx, as(t, name, first))
	if err != nil {
		t.Fatalf("open as the login made: %v", err)
	}
	l, err := s.LoginRole(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if l.Name != name || l.Privileged() != "" {
		t.Errorf("the login made: %+v, privileged: %q", l, l.Privileged())
	}
	tn := fill(t, s)
	if err := s.InWorkspace(ctx, tn.ws, "", func(tx ports.Tx) error {
		_, err := tx.Members()
		return err
	}); err != nil {
		t.Errorf("working through the login made: %v", err)
	}
	s.Close()

	// It can become the server's role and is a member of nothing else.
	var roles []string
	if err := admin.QueryRow(ctx, `SELECT ARRAY(SELECT g.rolname::text FROM pg_auth_members m JOIN pg_roles g ON g.oid = m.roleid
		JOIN pg_roles r ON r.oid = m.member WHERE r.rolname = $1)`, name).Scan(&roles); err != nil {
		t.Fatal(err)
	}
	if len(roles) != 1 || roles[0] != AppRole {
		t.Errorf("the login made is a member of %v, want only %s", roles, AppRole)
	}
	// And holds it one way: by switching to it, not unasked, not to pass on.
	if got := membership(t, ctx, admin, name); got != "admin f inherit f set t" {
		t.Errorf("the login made holds %s as %q", AppRole, got)
	}
	// It is tied to nothing on the server: owns nothing, was granted nothing.
	var ties int
	if err := admin.QueryRow(ctx, `SELECT count(*) FROM pg_shdepend d JOIN pg_roles r ON r.oid = d.refobjid
		WHERE d.refclassid = 'pg_authid'::regclass AND r.rolname = $1`, name).Scan(&ties); err != nil || ties != 0 {
		t.Errorf("the login made has %d ties to things on the server, %v", ties, err)
	}

	var stored string
	if err := admin.QueryRow(ctx, `SELECT rolpassword FROM pg_authid WHERE rolname = $1`, name).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(stored, "SCRAM-SHA-256$4096:") || strings.Contains(stored, first) {
		t.Errorf("what the server stores for the password does not look like a SCRAM verifier")
	}

	// Run again, it changes the password and nothing else.
	second := madePassword(t)
	if err := ensureLogin(ctx, admin, name, second); err != nil {
		t.Fatalf("a second run: %v", err)
	}
	if c, err := pgx.Connect(ctx, as(t, name, first)); err == nil {
		c.Close(ctx)
		t.Error("the old password still signs in after a second run")
	}
	c, err := pgx.Connect(ctx, as(t, name, second))
	if err != nil {
		t.Fatalf("the new password does not sign in: %v", err)
	}
	c.Close(ctx)
}

// A role of that name that can already do more is not quietly taken over:
// the deployment stops, and the role is left exactly as it was.
func TestALoginThatAlreadyHasRightsIsRefused(t *testing.T) {
	const name, other = "zentik_login_refused_test", "zentik_login_other_test"
	const owned = "zentik_login_owned_test"
	role := `CREATE ROLE ` + name + ` LOGIN NOINHERIT; `
	for why, make := range map[string]string{
		"is a superuser":                `CREATE ROLE ` + name + ` LOGIN SUPERUSER`,
		"can bypass row-level security": `CREATE ROLE ` + name + ` LOGIN BYPASSRLS`,
		"can create roles":              `CREATE ROLE ` + name + ` LOGIN CREATEROLE`,
		"can create databases":          `CREATE ROLE ` + name + ` LOGIN CREATEDB`,
		"can read the whole database":   `CREATE ROLE ` + name + ` LOGIN REPLICATION`,
		"is a member of " + other:       `CREATE ROLE ` + name + ` LOGIN IN ROLE ` + other,
		// The membership it is meant to have, held in a way that gives more.
		"can give " + AppRole + " to other roles":             role + `GRANT ` + AppRole + ` TO ` + name + ` WITH ADMIN OPTION`,
		"has the rights of " + AppRole + " without switching": `CREATE ROLE ` + name + ` LOGIN; GRANT ` + AppRole + ` TO ` + name,
		"is a member of " + AppRole + " but may not switch":   role + `GRANT ` + AppRole + ` TO ` + name + ` WITH SET FALSE`,
		// Anything it owns, anywhere on the server.
		"owns table " + owned:    role + `CREATE TABLE ` + owned + ` (); ALTER TABLE ` + owned + ` OWNER TO ` + name,
		"owns schema " + owned:   role + `CREATE SCHEMA ` + owned + ` AUTHORIZATION ` + name,
		"owns function " + owned: role + `CREATE FUNCTION ` + owned + `() RETURNS int LANGUAGE sql SECURITY DEFINER AS 'SELECT 1'; ALTER FUNCTION ` + owned + `() OWNER TO ` + name,
		// Anything it was granted directly: with this, undoing SET ROLE
		// would leave a login that can delete history.
		"was granted rights on table events":       role + `GRANT DELETE ON events TO ` + name,
		"was granted rights on schema public":      role + `GRANT CREATE ON SCHEMA public TO ` + name,
		"was granted rights on default privileges": role + `ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON TABLES TO ` + name,
		"has settings of its own":                  role + `ALTER ROLE ` + name + ` SET search_path = pg_temp`,
	} {
		t.Run(why, func(t *testing.T) {
			ctx, admin := loginTest(t, name)
			t.Cleanup(func() {
				// Before loginTest's own cleanup removes the role.
				for _, undo := range []string{
					`DROP TABLE IF EXISTS ` + owned, `DROP SCHEMA IF EXISTS ` + owned, `DROP FUNCTION IF EXISTS ` + owned + `()`,
					`DROP OWNED BY ` + name, // grants and default privileges
				} {
					_, _ = admin.Exec(ctx, undo)
				}
				_, _ = admin.Exec(ctx, `DROP ROLE IF EXISTS `+other)
			})
			if _, err := admin.Exec(ctx, `DROP ROLE IF EXISTS `+other+`; CREATE ROLE `+other+` NOLOGIN`); err != nil {
				t.Fatal(err)
			}
			if _, err := admin.Exec(ctx, make); err != nil {
				t.Fatal(err)
			}
			before := membership(t, ctx, admin, name)
			err := ensureLogin(ctx, admin, name, madePassword(t))
			if err == nil || !strings.Contains(err.Error(), why) {
				t.Fatalf("got %v, want a refusal that says the login %s", err, why)
			}
			// Left as it was: no password set, and its membership in the
			// server's role, with each option, as before.
			var hasPassword bool
			if err := admin.QueryRow(ctx, `SELECT rolpassword IS NOT NULL FROM pg_authid WHERE rolname = $1`, name).Scan(&hasPassword); err != nil {
				t.Fatal(err)
			}
			if after := membership(t, ctx, admin, name); hasPassword || after != before {
				t.Errorf("the refused role was changed: has a password %v; its membership was %q and is %q", hasPassword, before, after)
			}
			// The server refuses to run on such a login by the same rule.
			if got, err := ownRights(ctx, admin, name); err != nil || !strings.Contains(got, why) {
				t.Errorf("the rule serve uses says %q, %v; want it to say the login %s", got, err, why)
			}
		})
	}
}

// A role of that name with nothing against it, made by hand in the plainest
// way, is set up like a new one: it holds the server's role by switching to
// it and in no other way.
func TestAPlainRoleThatIsAlreadyThereIsSetUpLikeANewOne(t *testing.T) {
	const name = "zentik_login_plain_test"
	ctx, admin := loginTest(t, name)
	if _, err := admin.Exec(ctx, `CREATE ROLE `+name+` LOGIN`); err != nil {
		t.Fatal(err)
	}
	if err := ensureLogin(ctx, admin, name, madePassword(t)); err != nil {
		t.Fatal(err)
	}
	if got := membership(t, ctx, admin, name); got != "admin f inherit f set t" {
		t.Errorf("it holds %s as %q", AppRole, got)
	}
	if why, err := ownRights(ctx, admin, name); err != nil || why != "" {
		t.Errorf("set up, it %q, %v", why, err)
	}
	// And a role someone lets it into later, with a plain GRANT, will not
	// give it that role's rights unasked either.
	var inherits bool
	if err := admin.QueryRow(ctx, `SELECT rolinherit FROM pg_roles WHERE rolname = $1`, name).Scan(&inherits); err != nil || inherits {
		t.Errorf("set up, it would take on the rights of roles it is later let into: %v, %v", inherits, err)
	}
}

// The server reads its own login by the same rule, signed in as that
// login: one that was granted a table directly is seen for what it is.
func TestTheServerSeesWhatItsLoginWasGranted(t *testing.T) {
	const name = "zentik_login_granted_test"
	ctx, admin := loginTest(t, name)
	t.Cleanup(func() { _, _ = admin.Exec(ctx, `DROP OWNED BY `+name) })
	password := madePassword(t)
	if _, err := admin.Exec(ctx, `CREATE ROLE `+name+` LOGIN NOINHERIT PASSWORD '`+password+`' IN ROLE `+AppRole+`; GRANT DELETE ON events TO `+name); err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, as(t, name, password))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	l, err := s.LoginRole(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if l.Name != name || !strings.Contains(l.Privileged(), "was granted rights on table events") {
		t.Errorf("the server says of its login: %+v", l)
	}
}

// membership is how a role holds the server's role, each option included.
func membership(t *testing.T, ctx context.Context, admin *pgx.Conn, name string) string {
	t.Helper()
	var all []string
	if err := admin.QueryRow(ctx, `SELECT ARRAY(SELECT format('admin %s inherit %s set %s', m.admin_option, m.inherit_option, m.set_option)
		FROM pg_auth_members m JOIN pg_roles g ON g.oid = m.roleid JOIN pg_roles r ON r.oid = m.member
		WHERE r.rolname = $1 AND g.rolname = $2 ORDER BY 1)`, name, AppRole).Scan(&all); err != nil {
		t.Fatal(err)
	}
	return strings.Join(all, "; ")
}

// "Ready" is said only after signing in as the login: a role of that name
// left with an end date is set up without complaint and still kept out.
func TestALoginThatCannotSignInIsNotCalledReady(t *testing.T) {
	const name = "zentik_login_expired_test"
	ctx, admin := loginTest(t, name)
	password := madePassword(t)
	if err := ensureLoginAt(ctx, testdb.URL(t), name, password); err != nil {
		t.Fatalf("a login with nothing against it: %v", err)
	}
	if _, err := admin.Exec(ctx, `ALTER ROLE `+name+` VALID UNTIL '2000-01-01'`); err != nil {
		t.Fatal(err)
	}
	err := ensureLoginAt(ctx, testdb.URL(t), name, password)
	if err == nil || !strings.Contains(err.Error(), "does not sign in") {
		t.Errorf("a login whose password ended in 2000: got %v, want it said that it does not sign in", err)
	}
}

// The password ends up in the tracker's database address, so it is long
// and holds nothing an address would read as something else.
func TestTheLoginsPasswordIsLongAndPlain(t *testing.T) {
	long := strings.Repeat("a1", 16)
	for password, ok := range map[string]bool{
		long:                              true,
		long[:31]:                         false,
		"":                                false,
		long + "@":                        false,
		long + "/":                        false,
		long + "'":                        false,
		long + " ":                        false,
		long + "é":                        false,
		strings.Repeat("Aa0", 11):         true,
		long[:30] + "%2":                  false,
		long + "?sslmode=disable":         false,
		long + "\n":                       false,
		"'; ALTER ROLE postgres PASSWORD": false,
	} {
		if err := CheckLoginPassword(password); (err == nil) != ok {
			t.Errorf("password %q: got %v, want accepted %v", password, err, ok)
		}
	}
	// And a refused password reaches no database: the address is not even used.
	if err := EnsureLogin(context.Background(), "postgres://nobody@127.0.0.1:1/none", "short"); err == nil || !strings.Contains(err.Error(), "32 characters") {
		t.Errorf("a short password: got %v", err)
	}
}
