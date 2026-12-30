package postgres

import (
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// ServeLogin is the login a deployment's server connects with: it may
// become AppRole and has nothing else.
const ServeLogin = "zentik_login"

// MinLoginPassword is the fewest characters EnsureLogin takes as a password.
const MinLoginPassword = 32

// EnsureLogin makes sure ServeLogin exists, can sign in with the password
// given, and has no rights of its own. Connect as the role that owns the
// schema, after Migrate. Running it again changes nothing but the password.
//
// It gives rights to nothing and takes none away: a role of that name that
// already has rights of its own is refused, and left as it was. It returns
// only after signing in as the login and becoming AppRole.
func EnsureLogin(ctx context.Context, ownerURL, password string) error {
	return ensureLoginAt(ctx, ownerURL, ServeLogin, password)
}

func ensureLoginAt(ctx context.Context, ownerURL, name, password string) error {
	if err := CheckLoginPassword(password); err != nil {
		return err
	}
	owner, err := pgx.ParseConfig(ownerURL)
	if err != nil {
		return errors.New("the owner's database address cannot be read")
	}
	conn, err := pgx.ConnectConfig(ctx, owner)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer conn.Close(context.Background())
	if err := ensureLogin(ctx, conn, name, password); err != nil {
		return err
	}
	// Tried, not assumed: an end date or a connection limit left on an
	// older role of this name would keep the server out.
	as := owner.Copy()
	as.User, as.Password = name, password
	login, err := pgx.ConnectConfig(ctx, as)
	if err != nil {
		return fmt.Errorf("the login %q is set up but does not sign in: %w", name, err)
	}
	defer login.Close(context.Background())
	if _, err := login.Exec(ctx, `SET ROLE `+AppRole); err != nil {
		return fmt.Errorf("the login %q signs in but cannot become %s: %w", name, AppRole, err)
	}
	return nil
}

func ensureLogin(ctx context.Context, conn *pgx.Conn, name, password string) error {
	verifier, err := scramVerifier(password)
	if err != nil {
		return err
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	// One at a time, and not while a migration runs.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, int64(migrationLock)); err != nil {
		return err
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)`, name).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		if _, err := tx.Exec(ctx, `CREATE ROLE `+pgx.Identifier{name}.Sanitize()+` NOLOGIN NOINHERIT`); err != nil {
			return fmt.Errorf("create the login: %w", err)
		}
	}
	if why, err := ownRights(ctx, tx, name); err != nil {
		return err
	} else if why != "" {
		return fmt.Errorf("the login %q %s. Take that away, or remove the role, and run this again", name, why)
	}
	// The membership says how it may be used, rather than taking what the
	// role's own settings would give it: only by switching to AppRole,
	// never by having its rights unasked, and with no right to pass it on.
	// A role that was there already, made with a plain CREATE ROLE, would
	// otherwise be given the rights unasked.
	if _, err := tx.Exec(ctx, `GRANT `+AppRole+` TO `+pgx.Identifier{name}.Sanitize()+` WITH INHERIT FALSE, SET TRUE`); err != nil {
		return fmt.Errorf("let the login become %s: %w", AppRole, err)
	}
	// A role's password cannot be sent as a parameter, so the server builds
	// the statement and quotes both parts itself. What it is given is not
	// the password but what PostgreSQL would have stored for it, so the
	// password is in no statement and cannot reach the server's log.
	var statement string
	if err := tx.QueryRow(ctx, `SELECT format('ALTER ROLE %I LOGIN NOINHERIT PASSWORD %L', $1::text, $2::text)`, name, verifier).Scan(&statement); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, statement); err != nil {
		return fmt.Errorf("set the login's password: %w", err)
	}
	return tx.Commit(ctx)
}

// rower is what a transaction and a pool both do.
type rower interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// ownRights says in words what a role can do beyond switching to AppRole,
// or returns "" when that is all it can do. It is the one rule for the
// login: prepare refuses to set up a role it speaks of, and serve refuses
// to run on one.
//
// Beyond the role's own attributes it reads pg_shdepend, where PostgreSQL
// keeps every tie between a role and anything in any database of the
// server: what the role owns, what it was granted directly, default
// privileges and policies that name it. A login with nothing of its own
// has no row there.
func ownRights(ctx context.Context, q rower, name string) (string, error) {
	var super, bypass, createRole, createDB, replication, passesOn, unasked, cannotSwitch, settings bool
	var memberOf, ties []string
	err := q.QueryRow(ctx, `
		SELECT r.rolsuper, r.rolbypassrls, r.rolcreaterole, r.rolcreatedb, r.rolreplication,
		       ARRAY(SELECT DISTINCT g.rolname::text FROM pg_auth_members m JOIN pg_roles g ON g.oid = m.roleid
		             WHERE m.member = r.oid AND g.rolname <> $2 ORDER BY 1),
		       COALESCE((SELECT bool_or(m.admin_option) FROM pg_auth_members m JOIN pg_roles g ON g.oid = m.roleid
		                 WHERE m.member = r.oid AND g.rolname = $2), false),
		       COALESCE((SELECT bool_or(m.inherit_option) FROM pg_auth_members m JOIN pg_roles g ON g.oid = m.roleid
		                 WHERE m.member = r.oid AND g.rolname = $2), false),
		       COALESCE((SELECT bool_and(NOT m.set_option) FROM pg_auth_members m JOIN pg_roles g ON g.oid = m.roleid
		                 WHERE m.member = r.oid AND g.rolname = $2), false),
		       EXISTS (SELECT 1 FROM pg_db_role_setting s WHERE s.setrole = r.oid),
		       ARRAY(SELECT CASE d.deptype WHEN 'o' THEN 'owns ' WHEN 'a' THEN 'was granted rights on '
		                                   WHEN 'r' THEN 'is named in ' ELSE 'is tied to ' END ||
		                    CASE WHEN d.dbid = 0 OR d.dbid = (SELECT oid FROM pg_database WHERE datname = current_database())
		                         THEN COALESCE(pg_describe_object(d.classid, d.objid, d.objsubid), 'something')
		                         ELSE 'something in another database of this server' END
		             FROM pg_shdepend d WHERE d.refclassid = 'pg_authid'::regclass AND d.refobjid = r.oid
		             ORDER BY 1 LIMIT 5)
		FROM pg_roles r WHERE r.rolname = $1`, name, AppRole).Scan(
		&super, &bypass, &createRole, &createDB, &replication, &memberOf, &passesOn, &unasked, &cannotSwitch, &settings, &ties)
	if err != nil {
		return "", err
	}
	switch {
	case super:
		return "is a superuser", nil
	case bypass:
		return "can bypass row-level security", nil
	case createRole:
		return "can create roles", nil
	case createDB:
		return "can create databases", nil
	case replication:
		return "can read the whole database as a replica", nil
	case len(memberOf) > 0:
		return "is a member of " + strings.Join(memberOf, ", "), nil
	case passesOn:
		return "can give " + AppRole + " to other roles", nil
	case unasked:
		return "has the rights of " + AppRole + " without switching to it", nil
	case cannotSwitch:
		return "is a member of " + AppRole + " but may not switch to it", nil
	case len(ties) > 0:
		return strings.Join(ties, "; "), nil
	case settings:
		return "has settings of its own (ALTER ROLE ... SET)", nil
	}
	return "", nil
}

// CheckLoginPassword says what is wrong with a password for ServeLogin. The
// password goes into the server's database address, so it is held to
// characters that mean nothing in an address.
func CheckLoginPassword(password string) error {
	if len(password) < MinLoginPassword {
		return fmt.Errorf("the login's password must be %d characters or more", MinLoginPassword)
	}
	for _, c := range password {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return errors.New("the login's password may hold letters and digits only")
		}
	}
	return nil
}

// scramVerifier is what PostgreSQL stores for a password under
// SCRAM-SHA-256 (RFC 5802 and 7677): enough to check the password, not to learn it.
// Letters and digits need none of the preparation the standard asks for
// other characters.
func scramVerifier(password string) (string, error) {
	const rounds = 4096
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	salted, err := pbkdf2.Key(sha256.New, password, salt, rounds, sha256.Size)
	if err != nil {
		return "", err
	}
	sign := func(text string) []byte {
		m := hmac.New(sha256.New, salted)
		m.Write([]byte(text))
		return m.Sum(nil)
	}
	stored := sha256.Sum256(sign("Client Key"))
	b64 := base64.StdEncoding.EncodeToString
	return fmt.Sprintf("SCRAM-SHA-256$%d:%s$%s:%s", rounds, b64(salt), b64(stored[:]), b64(sign("Server Key"))), nil
}
