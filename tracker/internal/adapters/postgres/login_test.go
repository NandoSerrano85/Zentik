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
	if l.Name != name || l.Privileged() != "" || l.Inherits {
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
	for why, make := range map[string]string{
		"is a superuser":                `CREATE ROLE ` + name + ` LOGIN SUPERUSER`,
		"can bypass row-level security": `CREATE ROLE ` + name + ` LOGIN BYPASSRLS`,
		"can create roles":              `CREATE ROLE ` + name + ` LOGIN CREATEROLE`,
		"can create databases":          `CREATE ROLE ` + name + ` LOGIN CREATEDB`,
		"can read the whole database":   `CREATE ROLE ` + name + ` LOGIN REPLICATION`,
		"is a member of " + other:       `CREATE ROLE ` + name + ` LOGIN IN ROLE ` + other,
		"owns zentik_login_owned_test":  `CREATE ROLE ` + name + ` LOGIN; CREATE TABLE zentik_login_owned_test (); ALTER TABLE zentik_login_owned_test OWNER TO ` + name,
	} {
		t.Run(why, func(t *testing.T) {
			ctx, admin := loginTest(t, name)
			t.Cleanup(func() {
				// Before loginTest's own cleanup removes the role.
				_, _ = admin.Exec(ctx, `DROP TABLE IF EXISTS zentik_login_owned_test`)
				_, _ = admin.Exec(ctx, `DROP ROLE IF EXISTS `+other)
			})
			if _, err := admin.Exec(ctx, `DROP ROLE IF EXISTS `+other+`; CREATE ROLE `+other+` NOLOGIN`); err != nil {
				t.Fatal(err)
			}
			if _, err := admin.Exec(ctx, make); err != nil {
				t.Fatal(err)
			}
			err := ensureLogin(ctx, admin, name, madePassword(t))
			if err == nil || !strings.Contains(err.Error(), why) {
				t.Fatalf("got %v, want a refusal that says the login %s", err, why)
			}
			// Left as it was: no password set, not let become the server's role.
			var hasPassword, member bool
			if err := admin.QueryRow(ctx, `SELECT rolpassword IS NOT NULL FROM pg_authid WHERE rolname = $1`, name).Scan(&hasPassword); err != nil {
				t.Fatal(err)
			}
			if err := admin.QueryRow(ctx, `SELECT pg_has_role($1, $2, 'MEMBER')`, name, AppRole).Scan(&member); err != nil {
				t.Fatal(err)
			}
			// A superuser is a member of everything; that case says nothing here.
			if hasPassword || (member && why != "is a superuser") {
				t.Errorf("the refused role was changed: has a password %v, may become %s %v", hasPassword, AppRole, member)
			}
		})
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
