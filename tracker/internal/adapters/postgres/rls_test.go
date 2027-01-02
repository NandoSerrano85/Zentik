package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
	"github.com/NandoSerrano85/Zentik/tracker/internal/ports"
	"github.com/NandoSerrano85/Zentik/tracker/internal/testdb"
)

func open(t *testing.T) *Store {
	t.Helper()
	url := testdb.URL(t)
	if _, err := Migrate(context.Background(), url, nil); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	s, err := Open(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func uuid(t *testing.T, s *Store) string {
	t.Helper()
	var id string
	if err := s.pool.QueryRow(context.Background(), `SELECT gen_random_uuid()::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// tenant is one workspace with a row in every table.
type tenant struct {
	ws, person, agent, project, issue, other string
	// plain is a person who may not approve; spare is an agent that holds
	// nothing. agentSubject is the sign-in of agent.
	plain, spare, agentSubject string
	// owner is the sign-in of person, who owns the workspace.
	owner string
	// invited is a person whose link is still to be opened; the rest is what
	// their own rows are found by.
	invited              string
	link, cred, session  []byte
	usedLink             []byte
	account, linkAccount string
}

// fill creates a workspace and puts at least one row in every table, the
// way the server would: as zentik_app, scoped to that workspace.
func fill(t *testing.T, s *Store) tenant {
	t.Helper()
	ctx := context.Background()
	tn := tenant{ws: uuid(t, s)}
	tn.owner = "rls:" + tn.ws
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.scope(ctx, tx, tn.ws, tn.owner); err != nil {
			return err
		}
		steps := []struct {
			sql  string
			args []any
			into *string
		}{
			{`INSERT INTO members (workspace_id, kind, name, subject, role, all_projects, signed_in_at) VALUES ($1::uuid, 'person', 'Person', 'rls:' || $1::text, 'owner', true, now()) RETURNING id::text`, []any{tn.ws}, &tn.person},
			{`INSERT INTO members (workspace_id, kind, name, subject, role, all_projects) VALUES ($1::uuid, 'person', 'Plain', 'rls-plain:' || $1::text, 'member', true) RETURNING id::text`, []any{tn.ws}, &tn.plain},
			{`INSERT INTO members (workspace_id, kind, name, subject, all_projects) VALUES ($1::uuid, 'agent', 'builder', 'rls-agent:' || $1::text, true) RETURNING id::text`, []any{tn.ws}, &tn.agent},
			{`INSERT INTO members (workspace_id, kind, name, subject, all_projects) VALUES ($1::uuid, 'agent', 'spare', 'rls-spare:' || $1::text, true) RETURNING id::text`, []any{tn.ws}, &tn.spare},
			{`INSERT INTO projects (workspace_id, key, name) VALUES ($1, 'CHK', 'Checkout') RETURNING id::text`, []any{tn.ws}, &tn.project},
		}
		// Its maker is not in it yet, and so reads nothing of it back.
		if _, err := tx.Exec(ctx, `INSERT INTO workspaces (id, slug, name) VALUES ($1::uuid, 'rls-' || left(replace($1::text, '-', ''), 20), 'RLS test')`, tn.ws); err != nil {
			return err
		}
		for _, st := range steps {
			if err := tx.QueryRow(ctx, st.sql, st.args...).Scan(st.into); err != nil {
				return fmt.Errorf("%s: %w", st.sql, err)
			}
		}
		for n, into := range []*string{&tn.issue, &tn.other} {
			if err := tx.QueryRow(ctx, `INSERT INTO issues (workspace_id, project_id, number, title, status) VALUES ($1, $2, $3, 'An issue', 'ready') RETURNING id::text`,
				tn.ws, tn.project, n+1).Scan(into); err != nil {
				return err
			}
		}
		for _, q := range []string{
			`INSERT INTO blockers (workspace_id, issue_id, blocked_by_id) VALUES ($1, $2, $3)`,
			`INSERT INTO claims (workspace_id, issue_id, agent_id, expires_at) VALUES ($1, $2, $5, now() + interval '30 minutes')`,
			`INSERT INTO comments (workspace_id, issue_id, author_id, body) VALUES ($1, $2, $4, 'A comment')`,
			`INSERT INTO events (workspace_id, issue_id, actor_id, kind) VALUES ($1, $2, $4, 'created')`,
			`INSERT INTO pull_requests (workspace_id, issue_id, repository, number, state) VALUES ($1, $2, 'acme/checkout', 88, 'open')`,
			`INSERT INTO github_deliveries (workspace_id, delivery_id) VALUES ($1, 'a-delivery')`,
			`INSERT INTO project_access (workspace_id, member_id, project_id) VALUES ($1, $7, $6)`,
			`INSERT INTO member_events (workspace_id, member_id, actor_id, kind) VALUES ($1, $7, $4, 'added')`,
		} {
			// A delivery's own table is written only as one.
			via := ""
			if strings.Contains(q, "github_deliveries") {
				via = "github"
			}
			if _, err := tx.Exec(ctx, `SELECT set_config('app.via', $1, true)`, via); err != nil {
				return err
			}
			q2, used := bind(q, tn.ws, tn.issue, tn.other, tn.person, tn.agent, tn.project, tn.plain)
			if _, err := tx.Exec(ctx, q2, used...); err != nil {
				return fmt.Errorf("%s: %w", q, err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	tn.agentSubject = "rls-agent:" + tn.ws
	fillSignIn(t, s, &tn)
	return tn
}

// bind keeps only the arguments a statement names and renumbers its
// placeholders to match, because pgx refuses arguments that go unused.
func bind(sql string, args ...any) (string, []any) {
	used := []any{}
	for k := range args {
		ph := fmt.Sprintf("$%d", k+1)
		if strings.Contains(sql, ph) {
			used = append(used, args[k])
			sql = strings.ReplaceAll(sql, ph, fmt.Sprintf("@%d", len(used)))
		}
	}
	return strings.ReplaceAll(sql, "@", "$"), used
}

func tables(t *testing.T, s *Store) []string {
	t.Helper()
	rows, err := s.pool.Query(context.Background(), `
		SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public' AND c.relkind IN ('r', 'p') AND c.relname <> 'schema_migrations' ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return names
}

func code(err error) string {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return pg.Code
	}
	return ""
}

const (
	insufficientPrivilege = "42501" // also what a row-level security violation reports
	foreignKeyViolation   = "23503"
	checkViolation        = "23514"
	uniqueViolation       = "23505"
	notNullViolation      = "23502"
	restrictViolation     = "23001"
)

func TestEveryTableForcesRowLevelSecurity(t *testing.T) {
	s := open(t)
	names := tables(t, s)
	if len(names) < 9 {
		t.Fatalf("found only %d tables: %v", len(names), names)
	}
	for _, name := range names {
		var enabled, forced bool
		var policies int
		err := s.pool.QueryRow(context.Background(), `
			SELECT c.relrowsecurity, c.relforcerowsecurity, (SELECT count(*) FROM pg_policy p WHERE p.polrelid = c.oid)
			FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = 'public' AND c.relname = $1`, name).Scan(&enabled, &forced, &policies)
		if err != nil {
			t.Fatal(err)
		}
		if !enabled || !forced || policies == 0 {
			t.Errorf("%s: row-level security enabled %v, forced %v, %d policies", name, enabled, forced, policies)
		}
	}
}

// Gate, phase 1: tests that try to read or change another workspace's data
// fail to, on every table. This is the database's own check, with no filter
// in the statements, as if the server had forgotten every WHERE clause.
func TestAnotherWorkspacesRowsCannotBeReadOrChanged(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	mine, theirs := fill(t, s), fill(t, s)

	// For each table: the column that names the workspace, a harmless
	// update, and an insert that tries to plant a row in the other
	// workspace. A table missing from this map fails the test.
	type probe struct{ wsCol, update, insert string }
	probes := map[string]probe{
		"workspaces":        {"id", `name = name`, `INSERT INTO workspaces (id, slug, name) VALUES (gen_random_uuid(), 'planted-' || left(md5(random()::text), 12), 'Planted')`},
		"members":           {"workspace_id", `name = name`, `INSERT INTO members (workspace_id, kind, name, role) VALUES ($1, 'person', 'Planted', 'member')`},
		"projects":          {"workspace_id", `name = name`, `INSERT INTO projects (workspace_id, key, name) VALUES ($1, 'PLANT', 'Planted')`},
		"issues":            {"workspace_id", `title = title`, `INSERT INTO issues (workspace_id, project_id, number, title, status) VALUES ($1, $2, 99, 'Planted', 'ready')`},
		"blockers":          {"workspace_id", `created_at = created_at`, `INSERT INTO blockers (workspace_id, issue_id, blocked_by_id) VALUES ($1, $4, $3)`},
		"claims":            {"workspace_id", `paused = paused`, `INSERT INTO claims (workspace_id, issue_id, agent_id, expires_at) VALUES ($1, $4, $5, now())`},
		"comments":          {"workspace_id", `body = body`, `INSERT INTO comments (workspace_id, issue_id, author_id, body) VALUES ($1, $3, $6, 'Planted')`},
		"events":            {"workspace_id", `kind = kind`, `INSERT INTO events (workspace_id, issue_id, actor_id, kind) VALUES ($1, $3, $6, 'created')`},
		"pull_requests":     {"workspace_id", `state = state`, `INSERT INTO pull_requests (workspace_id, issue_id, repository, number, state) VALUES ($1, $3, 'acme/checkout', 99, 'open')`},
		"project_access":    {"workspace_id", `created_at = created_at`, `INSERT INTO project_access (workspace_id, member_id, project_id) VALUES ($1, $5, $2)`},
		"member_events":     {"workspace_id", `kind = kind`, `INSERT INTO member_events (workspace_id, member_id, actor_id, kind) VALUES ($1, $5, $6, 'added')`},
		"sign_in_links":     {"workspace_id", `used_at = used_at`, `INSERT INTO sign_in_links (token_hash, workspace_id, member_id, account_id, made_by, created_at, expires_at) VALUES (sha256('planted'), $1, $6, gen_random_uuid(), $6, now(), now() + interval '1 day')`},
		"github_deliveries": {"workspace_id", `received_at = received_at`, `INSERT INTO github_deliveries (workspace_id, delivery_id) VALUES ($1, 'planted-delivery')`},
	}
	args := []any{theirs.ws, theirs.project, theirs.issue, theirs.other, theirs.agent, theirs.person}

	// run executes one statement as the server would for "mine", in its own
	// transaction, and reports rows affected and the error. What GitHub has
	// delivered is open to a delivery alone, so there it asks as one.
	via := ""
	enter := func(tx pgx.Tx) error {
		if err := s.scope(ctx, tx, mine.ws, "rls:"+mine.ws); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `SELECT set_config('app.via', $1, true)`, via)
		return err
	}
	run := func(sql string, a ...any) (int64, error) {
		var n int64
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			if err := enter(tx); err != nil {
				return err
			}
			tag, err := tx.Exec(ctx, sql, a...)
			n = tag.RowsAffected()
			return err
		})
		return n, err
	}
	count := func(sql string, a ...any) int {
		t.Helper()
		var n int
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			if err := enter(tx); err != nil {
				return err
			}
			return tx.QueryRow(ctx, sql, a...).Scan(&n)
		})
		if err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return n
	}

	for _, table := range tables(t, s) {
		p, ok := probes[table]
		// What belongs to nobody's workspace is opened by showing it, and has
		// a test of its own.
		if !ok && slices.Contains(shownNotOwned, table) {
			continue
		}
		if !ok {
			t.Errorf("%s: no cross-workspace probe. Add one to this test before adding a table.", table)
			continue
		}
		if via = ""; table == "github_deliveries" {
			via = "github"
		}
		t.Run(table, func(t *testing.T) {
			if n := count(fmt.Sprintf(`SELECT count(*) FROM %s`, table)); n == 0 {
				t.Errorf("read: my own rows are missing, so this test proves nothing")
			}
			if n := count(fmt.Sprintf(`SELECT count(*) FROM %s WHERE %s = $1`, table, p.wsCol), theirs.ws); n != 0 {
				t.Errorf("read: saw %d rows of another workspace", n)
			}
			if n := count(fmt.Sprintf(`SELECT count(*) FROM %s WHERE %s <> $1`, table, p.wsCol), mine.ws); n != 0 {
				t.Errorf("read: saw %d rows outside my workspace", n)
			}
			if n, err := run(fmt.Sprintf(`UPDATE %s SET %s WHERE %s = $1`, table, p.update, p.wsCol), theirs.ws); n != 0 || (err != nil && code(err) != insufficientPrivilege && code(err) != restrictViolation) {
				t.Errorf("update: changed %d rows of another workspace, error %v", n, err)
			}
			if n, err := run(fmt.Sprintf(`DELETE FROM %s WHERE %s = $1`, table, p.wsCol), theirs.ws); n != 0 || (err != nil && code(err) != insufficientPrivilege) {
				t.Errorf("delete: removed %d rows of another workspace, error %v", n, err)
			}
			sql, used := bind(p.insert, args...)
			if _, err := run(sql, used...); code(err) != insufficientPrivilege {
				t.Errorf("insert: planting a row in another workspace gave %v, want a row-level security refusal", err)
			}
		})
	}

	t.Run("with no workspace named, nothing is visible", func(t *testing.T) {
		for _, table := range tables(t, s) {
			var n int
			err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
				return tx.QueryRow(ctx, fmt.Sprintf(`SELECT count(*) FROM %s`, table)).Scan(&n)
			})
			if err != nil || n != 0 {
				t.Errorf("%s: saw %d rows with no workspace named (error %v)", table, n, err)
			}
		}
	})

	t.Run("a subject sees its own memberships and nothing else", func(t *testing.T) {
		ms, err := s.Memberships(ctx, domain.Identity{Subject: "rls:" + mine.ws})
		if err != nil || len(ms) != 1 || ms[0].Workspace.ID != mine.ws {
			t.Errorf("got %+v, %v", ms, err)
		}
		var n int
		err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			if err := s.scope(ctx, tx, "", "rls:"+mine.ws); err != nil {
				return err
			}
			return tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM members) + (SELECT count(*) FROM workspaces) + (SELECT count(*) FROM issues)`).Scan(&n)
		})
		if err != nil || n != 2 {
			t.Errorf("a signed-in subject with no workspace named saw %d rows, want its 1 member row and 1 workspace (error %v)", n, err)
		}
	})

	t.Run("a row cannot point into another workspace", func(t *testing.T) {
		// Foreign keys are checked without row-level security, so each one
		// carries the workspace with it.
		for name, st := range map[string]struct {
			sql  string
			args []any
		}{
			"issue in their project":      {`INSERT INTO issues (workspace_id, project_id, number, title, status) VALUES ($1, $2, 50, 'Stray', 'ready')`, []any{mine.ws, theirs.project}},
			"issue held by their member":  {`UPDATE issues SET assignee_id = $2 WHERE id = $1`, []any{mine.issue, theirs.person}},
			"blocked by their issue":      {`INSERT INTO blockers (workspace_id, issue_id, blocked_by_id) VALUES ($1, $2, $3)`, []any{mine.ws, mine.other, theirs.issue}},
			"comment on their issue":      {`INSERT INTO comments (workspace_id, issue_id, author_id, body) VALUES ($1, $2, $3, 'Stray')`, []any{mine.ws, theirs.issue, mine.person}},
			"event by their member":       {`INSERT INTO events (workspace_id, issue_id, actor_id, kind) VALUES ($1, $2, $3, 'created')`, []any{mine.ws, mine.issue, theirs.person}},
			"claim by their member":       {`INSERT INTO claims (workspace_id, issue_id, agent_id, expires_at) VALUES ($1, $2, $3, now())`, []any{mine.ws, mine.other, theirs.person}},
			"pull request on their issue": {`INSERT INTO pull_requests (workspace_id, issue_id, repository, number, state) VALUES ($1, $2, 'acme/other', 1, 'open')`, []any{mine.ws, theirs.issue}},
		} {
			if _, err := run(st.sql, st.args...); code(err) != foreignKeyViolation {
				t.Errorf("%s: got %v, want a foreign key refusal", name, err)
			}
		}
	})
}

func TestTheServersRoleIsNotPrivileged(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	var user string
	var super, bypass bool
	if err := s.pool.QueryRow(ctx, `SELECT current_user, rolsuper, rolbypassrls FROM pg_roles WHERE rolname = current_user`).Scan(&user, &super, &bypass); err != nil {
		t.Fatal(err)
	}
	if user != AppRole || super || bypass {
		t.Fatalf("serving as %s (superuser %v, bypasses row-level security %v)", user, super, bypass)
	}
	tn := fill(t, s)
	// Nothing the product does deletes these, so the role cannot.
	for _, table := range []string{"issues", "comments", "events", "projects", "members", "workspaces", "pull_requests", "github_deliveries", "member_events"} {
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			if err := s.scope(ctx, tx, tn.ws, tn.owner); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `DELETE FROM `+table)
			return err
		})
		if code(err) != insufficientPrivilege {
			t.Errorf("DELETE FROM %s as the server's role: %v, want permission denied", table, err)
		}
	}
}

// Events can be added, never edited: for the server's role, and for the
// owner of the table too.
func TestEventsCanBeAddedNeverEdited(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	tn := fill(t, s)
	for _, sql := range []string{`UPDATE events SET kind = 'changed'`, `DELETE FROM events`, `TRUNCATE events`, `UPDATE member_events SET kind = 'changed'`, `DELETE FROM member_events`, `TRUNCATE member_events`} {
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			if err := s.scope(ctx, tx, tn.ws, tn.owner); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, sql)
			return err
		})
		if code(err) != insufficientPrivilege {
			t.Errorf("%s as the server's role: %v, want permission denied", sql, err)
		}
	}

	owner, err := pgx.Connect(ctx, testdb.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close(ctx)
	for _, sql := range []string{`UPDATE events SET kind = 'changed' WHERE workspace_id = $1`, `DELETE FROM events WHERE workspace_id = $1`} {
		if _, err := owner.Exec(ctx, sql, tn.ws); code(err) != restrictViolation {
			t.Errorf("%s as the owner: %v, want the append-only refusal", sql, err)
		}
	}
	if _, err := owner.Exec(ctx, `TRUNCATE events`); code(err) != restrictViolation {
		t.Errorf("TRUNCATE events as the owner: %v, want the append-only refusal", err)
	}
	var n int
	if err := owner.QueryRow(ctx, `SELECT count(*) FROM events WHERE workspace_id = $1 AND kind = 'created'`, tn.ws).Scan(&n); err != nil || n != 1 {
		t.Errorf("the event did not survive untouched: %d rows, %v", n, err)
	}
}

// The rules the design doc says the database enforces, one per table.
func TestTheDatabaseEnforcesItsRules(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	tn := fill(t, s)
	cases := []struct {
		rule, sql string
		args      []any
		want      string
	}{
		{"a project key is unique in a workspace", `INSERT INTO projects (workspace_id, key, name) VALUES ($1, 'CHK', 'Again')`, []any{tn.ws}, uniqueViolation},
		{"a status is one of the five", `UPDATE issues SET status = 'blocked' WHERE id = $1`, []any{tn.issue}, checkViolation},
		{"no issue blocks itself", `INSERT INTO blockers (workspace_id, issue_id, blocked_by_id) VALUES ($1, $2, $2)`, []any{tn.ws, tn.issue}, checkViolation},
		{"one claim per issue", `INSERT INTO claims (workspace_id, issue_id, agent_id, expires_at) VALUES ($1, $2, $3, now())`, []any{tn.ws, tn.issue, tn.spare}, uniqueViolation},
		{"only an agent holds a claim", `INSERT INTO claims (workspace_id, issue_id, agent_id, expires_at) VALUES ($1, $2, $3, now())`, []any{tn.ws, tn.other, tn.person}, checkViolation},
		{"only a person approves", `UPDATE members SET role = 'approver' WHERE id = $1`, []any{tn.agent}, checkViolation},
		{"a person has a role", `INSERT INTO members (workspace_id, kind, name) VALUES ($1, 'person', 'No role')`, []any{tn.ws}, checkViolation},
		{"a role is one of the four", `UPDATE members SET role = 'admin' WHERE id = $1`, []any{tn.plain}, checkViolation},
		{"an owner opens every project", `INSERT INTO members (workspace_id, kind, name, subject, role) VALUES ($1::uuid, 'person', 'Half owner', 'rls-half:' || $1::text, 'owner')`, []any{tn.ws}, checkViolation},
		{"an owner can sign in", `INSERT INTO members (workspace_id, kind, name, role, all_projects) VALUES ($1, 'person', 'Ghost owner', 'owner', true)`, []any{tn.ws}, checkViolation},
		{"an agent's sign-in is in one workspace", `INSERT INTO members (workspace_id, kind, name, subject) VALUES ($1, 'agent', 'twin', $2)`, []any{tn.ws, tn.agentSubject}, uniqueViolation},
		{"one event per proposal", `WITH e AS (INSERT INTO events (workspace_id, issue_id, actor_id, kind, approver_id, proposal_id) VALUES ($1, $2, $3, 'changed', $3, 'chg_twice') RETURNING 1)
			INSERT INTO events (workspace_id, issue_id, actor_id, kind, approver_id, proposal_id) VALUES ($1, $2, $3, 'changed', $3, 'chg_twice')`, []any{tn.ws, tn.issue, tn.person}, uniqueViolation},
		{"an approval names its proposal", `INSERT INTO events (workspace_id, issue_id, actor_id, kind, approver_id) VALUES ($1, $2, $3, 'changed', $3)`, []any{tn.ws, tn.issue, tn.person}, checkViolation},
		{"one issue per agent", `INSERT INTO claims (workspace_id, issue_id, agent_id, expires_at) VALUES ($1, $2, $3, now())`, []any{tn.ws, tn.other, tn.agent}, uniqueViolation},
		{"a comment needs an author", `INSERT INTO comments (workspace_id, issue_id, body) VALUES ($1, $2, 'Anonymous')`, []any{tn.ws, tn.issue}, notNullViolation},
		{"one row per pull request", `INSERT INTO pull_requests (workspace_id, issue_id, repository, number, state) VALUES ($1, $2, 'acme/checkout', 88, 'open')`, []any{tn.ws, tn.other}, uniqueViolation},
		{"an issue number is unique in a project", `INSERT INTO issues (workspace_id, project_id, number, title, status) VALUES ($1, $2, 1, 'Again', 'ready')`, []any{tn.ws, tn.project}, uniqueViolation},
	}
	for _, c := range cases {
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			if err := s.scope(ctx, tx, tn.ws, tn.owner); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, c.sql, c.args...)
			return err
		})
		if code(err) != c.want {
			t.Errorf("%s: got %v, want SQLSTATE %s", c.rule, err, c.want)
		}
	}
}

// A pooled connection is handed from one request to the next. The workspace
// and the subject are set for one transaction only, so nothing of one
// request is left on the connection for the next, whether it committed or
// failed.
func TestTheWorkspaceDoesNotOutliveItsTransaction(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	mine, theirs := fill(t, s), fill(t, s)

	conn, err := s.pool.Acquire(ctx) // one connection, used again and again
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()

	left := func(when string) {
		t.Helper()
		var ws, subject string
		var issues, members int
		err := conn.QueryRow(ctx, `SELECT coalesce(current_setting('app.workspace_id', true), ''), coalesce(current_setting('app.subject', true), ''),
			(SELECT count(*) FROM issues), (SELECT count(*) FROM members)`).Scan(&ws, &subject, &issues, &members)
		if err != nil {
			t.Fatal(err)
		}
		if ws != "" || subject != "" || issues != 0 || members != 0 {
			t.Errorf("%s: the connection still holds workspace %q, subject %q, and sees %d issues and %d members", when, ws, subject, issues, members)
		}
	}
	in := func(tn tenant, end func(pgx.Tx) error) {
		t.Helper()
		tx, err := conn.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.scope(ctx, tx, tn.ws, tn.owner); err != nil {
			t.Fatal(err)
		}
		var other int
		var own int
		if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE workspace_id = $1), count(*) FILTER (WHERE workspace_id <> $1) FROM issues`, tn.ws).Scan(&own, &other); err != nil {
			t.Fatal(err)
		}
		if own == 0 || other != 0 {
			t.Errorf("inside the transaction: %d of its own issues, %d of others", own, other)
		}
		if err := end(tx); err != nil {
			t.Fatal(err)
		}
	}

	left("before any transaction")
	in(mine, func(tx pgx.Tx) error { return tx.Commit(ctx) })
	left("after a commit")
	in(theirs, func(tx pgx.Tx) error { return tx.Rollback(ctx) })
	left("after a rollback")
	in(mine, func(tx pgx.Tx) error {
		// A statement that fails aborts the transaction; the setting goes with it.
		if _, err := tx.Exec(ctx, `SELECT 1/0`); err == nil {
			t.Error("dividing by zero succeeded")
		}
		return tx.Rollback(ctx)
	})
	left("after a failed statement")

	// The store's own entry point, many at once on a small pool: each sees
	// only the workspace it asked for.
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		tn := mine
		if i%2 == 1 {
			tn = theirs
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := s.InWorkspace(ctx, tn.ws, "", func(ports.Tx) error { return nil })
			if err != nil {
				t.Error(err)
			}
			err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
				if err := s.scope(ctx, tx, tn.ws, tn.owner); err != nil {
					return err
				}
				var other int
				if err := tx.QueryRow(ctx, `SELECT count(*) FROM issues WHERE workspace_id <> $1`, tn.ws).Scan(&other); err != nil {
					return err
				}
				if other != 0 {
					t.Errorf("a transaction for %s saw %d issues of another workspace", tn.ws, other)
				}
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
}

// Nothing in the schema gives the server's role a way around its limits:
// no function or view that runs with its owner's rights, nothing the role
// owns, no role it can become, and no policy that lets every row through.
func TestNothingRunsAroundTheServersRole(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	list := func(what, sql string) {
		t.Helper()
		rows, err := s.pool.Query(ctx, sql)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		defer rows.Close()
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				t.Fatal(err)
			}
			t.Errorf("%s: %s", what, name)
		}
	}
	list("a function that runs with its owner's rights", `
		SELECT p.proname FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace WHERE n.nspname = 'public' AND p.prosecdef`)
	list("a view, which would read tables with its owner's rights", `
		SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = 'public' AND c.relkind IN ('v', 'm')`)
	list("a table or sequence the server's role owns", `
		SELECT c.relname FROM pg_class c JOIN pg_roles r ON r.oid = c.relowner WHERE r.rolname = '`+AppRole+`'`)
	list("a function the server's role owns", `
		SELECT p.proname FROM pg_proc p JOIN pg_roles r ON r.oid = p.proowner WHERE r.rolname = '`+AppRole+`'`)
	list("a role the server's role can become", `
		SELECT g.rolname FROM pg_auth_members m JOIN pg_roles g ON g.oid = m.roleid JOIN pg_roles r ON r.oid = m.member WHERE r.rolname = '`+AppRole+`'`)
	// A restrictive policy only narrows what a permissive one lets through,
	// so the permissive ones have to name the workspace or the subject.
	list("a permissive policy that does not name the workspace or the subject", `
		SELECT p.polname || ' on ' || p.polrelid::regclass FROM pg_policy p JOIN pg_class c ON c.oid = p.polrelid JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public' AND p.polpermissive AND coalesce(pg_get_expr(p.polqual, p.polrelid), '') !~ 'app_workspace_id\(\)|app_subject\(\)'
		AND p.polname || ' on ' || p.polrelid::regclass NOT IN ('shown on passkeys', 'shown on sessions', 'shown on sign_in_links', 'signing_in on sign_in_key', 'named on workspaces')`)
	// Those five are for somebody nobody knows yet. Each opens the row that is
	// shown or named to it, under its own source and no other.
	list("a policy for somebody nobody knows that does not ask what is shown", `
		SELECT p.polname || ' on ' || p.polrelid::regclass FROM pg_policy p
		WHERE p.polpermissive AND p.polname IN ('shown', 'signing_in', 'named')
		  AND pg_get_expr(p.polqual, p.polrelid) !~ CASE p.polrelid::regclass::text
		    WHEN 'passkeys' THEN '^\(is_signing_in\(\) AND \(credential_id = app_shown\(.app\.credential.::text\)\)\)$'
		    WHEN 'sessions' THEN '^\(is_signing_in\(\) AND \(\(token_hash = app_shown\(.app\.session.::text\)\) OR \(expires_at <= app_expiry_now\(\)\)\)\)$'
		    WHEN 'sign_in_links' THEN '^\(\(app_via\(\) = .joining.::text\) AND \(token_hash = app_shown\(.app\.link.::text\)\)\)$'
		    WHEN 'sign_in_key' THEN '^is_signing_in\(\)$'
		    WHEN 'workspaces' THEN '^\(\(app_via\(\) = .access.::text\) AND \(slug = NULLIF\(current_setting\(.app\.slug.::text, true\), ..::text\)\)\)$'
		    ELSE 'not one of the five' END`)
	list("a policy that is not for every role", `
		SELECT p.polname FROM pg_policy p JOIN pg_class c ON c.oid = p.polrelid JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public' AND p.polroles <> '{0}'`)
	list("a table with more than its tenant policy that is permissive", `
		SELECT p.polname || ' on ' || p.polrelid::regclass FROM pg_policy p JOIN pg_class c ON c.oid = p.polrelid JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public' AND p.polpermissive AND p.polname NOT IN ('tenant', 'own_memberships', 'own_workspaces', 'shown', 'signing_in', 'named')`)
	// A function that sets app.via sees past the limits on projects while it
	// runs. There are nine. Eight give back a number, a yes, one of two words,
	// or the asker's own list, and one gives back nothing: it only refuses.
	list("a function, not one of the nine, that sets something while it runs", `
		SELECT p.proname FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
		WHERE n.nspname = 'public' AND p.proconfig IS NOT NULL AND p.proname NOT IN ('listed_projects', 'is_here', 'somebody_is_in', 'an_owner_is_left', 'an_owner_remains', 'open_blockers_anywhere', 'issue_waits_on_anywhere', 'waits_on_a_link', 'was_here_before')`)

	var login, createRole, createDB, replication, makesTables, makesTemporary bool
	err := s.pool.QueryRow(ctx, `SELECT rolcanlogin, rolcreaterole, rolcreatedb, rolreplication, has_schema_privilege(rolname, 'public', 'CREATE'), has_database_privilege(rolname, current_database(), 'TEMPORARY') FROM pg_roles WHERE rolname = $1`, AppRole).
		Scan(&login, &createRole, &createDB, &replication, &makesTables, &makesTemporary)
	if err != nil {
		t.Fatal(err)
	}
	if login || createRole || createDB || replication || makesTables || makesTemporary {
		t.Errorf("the server's role: can log in %v, create roles %v, create databases %v, replicate %v, create tables %v, create temporary ones %v", login, createRole, createDB, replication, makesTables, makesTemporary)
	}

	// It cannot switch the protections off either.
	for _, sql := range []string{
		`ALTER TABLE issues DISABLE ROW LEVEL SECURITY`,
		`ALTER TABLE issues NO FORCE ROW LEVEL SECURITY`,
		`DROP POLICY tenant ON issues`,
		`CREATE POLICY open ON issues USING (true)`,
		`ALTER TABLE events DISABLE TRIGGER events_no_update`,
		`CREATE OR REPLACE FUNCTION app_workspace_id() RETURNS uuid LANGUAGE sql AS 'SELECT NULL::uuid'`,
	} {
		if _, err := s.pool.Exec(ctx, sql); code(err) != insufficientPrivilege {
			t.Errorf("%s as the server's role: %v, want permission denied", sql, err)
		}
	}
	// A GRANT by a role with nothing to give is not an error in PostgreSQL;
	// it gives nothing. Check what the role ends up able to do.
	_, _ = s.pool.Exec(ctx, `GRANT DELETE, TRUNCATE ON issues, events TO `+AppRole)
	var deletes bool
	if err := s.pool.QueryRow(ctx, `SELECT has_table_privilege($1, 'issues', 'DELETE') OR has_table_privilege($1, 'issues', 'TRUNCATE')
		OR has_table_privilege($1, 'events', 'DELETE') OR has_table_privilege($1, 'events', 'UPDATE') OR has_table_privilege($1, 'events', 'TRUNCATE')`, AppRole).Scan(&deletes); err != nil {
		t.Fatal(err)
	}
	if deletes {
		t.Error("the server's role could give itself the right to delete issues or rewrite history")
	}
}

// The login the server connects with is checked as well as the role it
// switches to: SET ROLE can be undone, so a privileged login is refused
// outside development.
func TestALoginWithNoRightsOfItsOwnIsEnough(t *testing.T) {
	owner := open(t)
	ctx := context.Background()
	l, err := owner.LoginRole(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if l.Privileged() == "" {
		t.Skipf("the test database login %q is not privileged, so there is nothing to compare", l.Name)
	}

	// The kind of login the README asks for: it may become the server's
	// role and has nothing else.
	u, err := url.Parse(testdb.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	admin, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	// A password made for this run and never written down: the role lasts as
	// long as the test.
	random := make([]byte, 24)
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}
	name, password := "zentik_login_test", hex.EncodeToString(random)
	if _, err := admin.Exec(ctx, `DROP ROLE IF EXISTS `+name); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, `CREATE ROLE `+name+` LOGIN NOINHERIT PASSWORD '`+password+`' IN ROLE `+AppRole); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), u.String())
		if err == nil {
			_, _ = c.Exec(context.Background(), `DROP ROLE IF EXISTS `+name)
			_ = c.Close(context.Background())
		}
	})

	u.User = url.UserPassword(name, password)
	s, err := Open(ctx, u.String())
	if err != nil {
		t.Fatalf("open as a plain login: %v", err)
	}
	defer s.Close()
	plain, err := s.LoginRole(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if plain.Name != name || plain.Privileged() != "" {
		t.Errorf("the plain login: %+v, privileged: %q", plain, plain.Privileged())
	}

	// The server works as usual through it.
	tn := fill(t, s)
	err = s.InWorkspace(ctx, tn.ws, tn.owner, func(tx ports.Tx) error {
		ms, err := tx.Members()
		if err == nil && len(ms) == 0 {
			err = errors.New("no members seen")
		}
		return err
	})
	if err != nil {
		t.Errorf("working through the plain login: %v", err)
	}

	// And undoing SET ROLE leaves it with nothing: not one table can be read.
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = conn.Exec(ctx, `SET ROLE `+AppRole)
		conn.Release()
	}()
	if _, err := conn.Exec(ctx, `RESET ROLE`); err != nil {
		t.Fatal(err)
	}
	for _, table := range tables(t, owner) {
		if _, err := conn.Exec(ctx, `SELECT 1 FROM `+table+` LIMIT 1`); code(err) != insufficientPrivilege {
			t.Errorf("reading %s as the bare login: %v, want permission denied", table, err)
		}
	}
}

// The second check, in the database itself: a transaction that acts for an
// agent cannot make a risky change unless it names a person who may
// approve. This runs plain statements as the server's role, as if the
// application had forgotten every rule of its own.
func TestTheDatabaseRefusesAnAgentsUnapprovedChange(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	tn := fill(t, s)
	other := fill(t, s)

	// as runs one statement acting for subject, with approver on record.
	as := func(subject, approver, sql string, args ...any) error {
		return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			if err := s.scope(ctx, tx, tn.ws, subject); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `SELECT set_config('app.approver_id', $1, true)`, approver); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, sql, args...)
			return err
		})
	}
	agent, person := tn.agentSubject, "rls:"+tn.ws

	risky := map[string]struct {
		sql  string
		args []any
	}{
		"create an issue":                  {`INSERT INTO issues (workspace_id, project_id, number, title, status) VALUES ($1, $2, 70, 'By an agent', 'backlog')`, []any{tn.ws, tn.project}},
		"change the title":                 {`UPDATE issues SET title = 'Renamed' WHERE id = $1`, []any{tn.other}},
		"change the description":           {`UPDATE issues SET description = 'Rewritten' WHERE id = $1`, []any{tn.other}},
		"change the criteria":              {`UPDATE issues SET criteria = '[{"text":"x","done":true}]' WHERE id = $1`, []any{tn.other}},
		"change the priority":              {`UPDATE issues SET priority = 'urgent' WHERE id = $1`, []any{tn.other}},
		"change the assignee":              {`UPDATE issues SET assignee_id = $2 WHERE id = $1`, []any{tn.other, tn.person}},
		"close an issue":                   {`UPDATE issues SET status = 'done' WHERE id = $1`, []any{tn.other}},
		"send it back to backlog":          {`UPDATE issues SET status = 'backlog' WHERE id = $1`, []any{tn.other}},
		"skip straight to review":          {`UPDATE issues SET status = 'in_review' WHERE id = $1`, []any{tn.other}},
		"add a blocker":                    {`INSERT INTO blockers (workspace_id, issue_id, blocked_by_id) VALUES ($1, $3, $2)`, []any{tn.ws, tn.issue, tn.other}},
		"remove a blocker":                 {`DELETE FROM blockers WHERE workspace_id = $1`, []any{tn.ws}},
		"record a change":                  {`INSERT INTO events (workspace_id, issue_id, actor_id, kind, changes) VALUES ($1, $2, $3, 'changed', '[{"field":"priority","old":null,"new":"urgent"}]')`, []any{tn.ws, tn.other, tn.agent}},
		"record a creation":                {`INSERT INTO events (workspace_id, issue_id, actor_id, kind) VALUES ($1, $2, $3, 'created')`, []any{tn.ws, tn.other, tn.agent}},
		"hide a change in a routine entry": {`INSERT INTO events (workspace_id, issue_id, actor_id, kind, changes) VALUES ($1, $2, $3, 'claimed', '[{"field":"priority","old":null,"new":"urgent"}]')`, []any{tn.ws, tn.other, tn.agent}},
	}
	approvers := map[string]string{
		"no approver":                   "",
		"a person who may not approve":  tn.plain,
		"an agent as the approver":      tn.spare,
		"itself as the approver":        tn.agent,
		"another workspace's approver":  other.person,
		"an approver that is not there": uuid(t, s),
	}
	for what, c := range risky {
		for who, approver := range approvers {
			if err := as(agent, approver, c.sql, c.args...); code(err) != insufficientPrivilege {
				t.Errorf("an agent tried to %s with %s: %v, want the approver refusal", what, who, err)
			}
		}
	}
	// An approval recorded in history must name a person who may approve,
	// whoever writes the entry.
	for who, approver := range map[string]string{"a person who may not approve": tn.plain, "an agent": tn.spare} {
		err := as(person, "", `INSERT INTO events (workspace_id, issue_id, actor_id, kind, approver_id, proposal_id) VALUES ($1, $2, $3, 'changed', $4, 'chg_forged')`, tn.ws, tn.other, tn.agent, approver)
		if code(err) != insufficientPrivilege {
			t.Errorf("history naming %s as approver: %v, want a refusal", who, err)
		}
	}

	// Nothing above was written.
	var title, status string
	var priority *string
	var blockers, events int
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.scope(ctx, tx, tn.ws, tn.owner); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT title, status, priority, (SELECT count(*) FROM blockers), (SELECT count(*) FROM events) FROM issues WHERE id = $1`, tn.other).
			Scan(&title, &status, &priority, &blockers, &events)
	})
	if err != nil || title != "An issue" || status != "ready" || priority != nil || blockers != 1 || events != 1 {
		t.Errorf("after the refusals: title %q, status %q, priority %v, %d blockers, %d events (error %v)", title, status, priority, blockers, events, err)
	}

	// What an agent may do alone: take a Ready issue, give it back, hand it
	// over, and say so in history.
	for _, step := range []struct{ what, sql string }{
		{"take a Ready issue", `UPDATE issues SET status = 'in_progress', version = version + 1 WHERE id = $1`},
		{"record the claim", `INSERT INTO events (workspace_id, issue_id, actor_id, kind, changes) SELECT workspace_id, id, $2, 'claimed', '[{"field":"status","old":"ready","new":"in_progress"},{"field":"holder","old":null,"new":"x"}]' FROM issues WHERE id = $1`},
		{"give it back", `UPDATE issues SET status = 'ready' WHERE id = $1`},
		{"take it again", `UPDATE issues SET status = 'in_progress' WHERE id = $1`},
		{"hand it over", `UPDATE issues SET status = 'in_review' WHERE id = $1`},
	} {
		args := []any{tn.other}
		if strings.Contains(step.sql, "$2") {
			args = append(args, tn.agent)
		}
		if err := as(agent, "", step.sql, args...); err != nil {
			t.Errorf("an agent could not %s: %v", step.what, err)
		}
	}
	// With a person who may approve on record, the same risky statements
	// go through; and a person needs no approver at all.
	if err := as(agent, tn.person, `UPDATE issues SET priority = 'urgent' WHERE id = $1`, tn.other); err != nil {
		t.Errorf("an approved change by an agent: %v", err)
	}
	if err := as(agent, tn.person, `INSERT INTO events (workspace_id, issue_id, actor_id, kind, approver_id, proposal_id) VALUES ($1, $2, $3, 'changed', $4, 'chg_good')`, tn.ws, tn.other, tn.agent, tn.person); err != nil {
		t.Errorf("recording an approved change: %v", err)
	}
	if err := as(person, "", `UPDATE issues SET priority = 'low', status = 'done' WHERE id = $1`, tn.other); err != nil {
		t.Errorf("a person's own change: %v", err)
	}

	// The approver set for one transaction is gone from the connection
	// afterwards: the next agent transaction on any connection is refused.
	for k := 0; k < 20; k++ {
		if err := as(agent, tn.person, `SELECT 1`); err != nil {
			t.Fatal(err)
		}
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			if err := s.scope(ctx, tx, tn.ws, agent); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `UPDATE issues SET title = 'Leaked approval' WHERE id = $1`, tn.issue)
			return err
		})
		if code(err) != insufficientPrivilege {
			t.Fatalf("an approver from an earlier transaction was still in force: %v", err)
		}
	}
}

// A delivery from GitHub has no member behind it. Whatever the server's code
// does while handling one, the database lets it move an issue's status,
// change who holds it and record a pull request, and nothing else. And
// history with no member as its actor is written at no other time.
func TestTheDatabaseLimitsWhatADeliveryFromGitHubWrites(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	tn := fill(t, s)

	// from runs one statement in a transaction marked as GitHub's, or, with
	// via empty, in an ordinary one acting for subject.
	from := func(via, subject, sql string, args ...any) error {
		return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			if err := s.scope(ctx, tx, tn.ws, subject); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `SELECT set_config('app.via', $1, true)`, via); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, sql, args...)
			return err
		})
	}
	refused := map[string]struct {
		sql  string
		args []any
	}{
		"create an issue":                      {`INSERT INTO issues (workspace_id, project_id, number, title, status) VALUES ($1, $2, 71, 'From GitHub', 'backlog')`, []any{tn.ws, tn.project}},
		"change the title":                     {`UPDATE issues SET title = 'Renamed' WHERE id = $1`, []any{tn.other}},
		"change the description":               {`UPDATE issues SET description = 'Rewritten' WHERE id = $1`, []any{tn.other}},
		"change the criteria":                  {`UPDATE issues SET criteria = '[{"text":"x","done":true}]' WHERE id = $1`, []any{tn.other}},
		"change the priority":                  {`UPDATE issues SET priority = 'urgent' WHERE id = $1`, []any{tn.other}},
		"change the assignee":                  {`UPDATE issues SET assignee_id = $2 WHERE id = $1`, []any{tn.other, tn.person}},
		"move it to another project's numbers": {`UPDATE issues SET number = 500 WHERE id = $1`, []any{tn.other}},
		"add a comment":                        {`INSERT INTO comments (workspace_id, issue_id, author_id, body) VALUES ($1, $2, $3, 'From GitHub')`, []any{tn.ws, tn.other, tn.person}},
		"add a blocker":                        {`INSERT INTO blockers (workspace_id, issue_id, blocked_by_id) VALUES ($1, $3, $2)`, []any{tn.ws, tn.issue, tn.other}},
		"remove a blocker":                     {`DELETE FROM blockers WHERE workspace_id = $1`, []any{tn.ws}},
		"add a member":                         {`INSERT INTO members (workspace_id, kind, name, subject, role, all_projects) VALUES ($1::uuid, 'person', 'From GitHub', 'github:' || $1::text, 'approver', true)`, []any{tn.ws}},
		"make a member an approver":            {`UPDATE members SET role = 'approver' WHERE id = $1`, []any{tn.plain}},
		"open a project to a member":           {`INSERT INTO project_access (workspace_id, member_id, project_id) VALUES ($1, $2, $3)`, []any{tn.ws, tn.spare, tn.project}},
		"write to the history of access":       {`INSERT INTO member_events (workspace_id, member_id, actor_id, kind) VALUES ($1, $2, $3, 'changed')`, []any{tn.ws, tn.plain, tn.person}},
		"add a project":                        {`INSERT INTO projects (workspace_id, key, name) VALUES ($1, 'GH', 'From GitHub')`, []any{tn.ws}},
		"link another repository":              {`UPDATE projects SET repository = 'stranger/checkout' WHERE id = $1`, []any{tn.project}},
		"rename the workspace":                 {`UPDATE workspaces SET name = 'From GitHub' WHERE id = $1`, []any{tn.ws}},
		"write history as a member":            {`INSERT INTO events (workspace_id, issue_id, actor_id, kind) VALUES ($1, $2, $3, 'changed')`, []any{tn.ws, tn.other, tn.person}},
		"write history as an agent":            {`INSERT INTO events (workspace_id, issue_id, actor_id, kind) VALUES ($1, $2, $3, 'claimed')`, []any{tn.ws, tn.other, tn.agent}},
		"name an approver":                     {`INSERT INTO events (workspace_id, issue_id, kind, approver_id, proposal_id) VALUES ($1, $2, 'pull_request_merged', $3, 'chg_forged')`, []any{tn.ws, tn.other, tn.person}},
		"record a change to a title":           {`INSERT INTO events (workspace_id, issue_id, kind, changes) VALUES ($1, $2, 'pull_request_opened', '[{"field":"title","old":"a","new":"b"}]')`, []any{tn.ws, tn.other}},
		"record a change to an assignee":       {`INSERT INTO events (workspace_id, issue_id, kind, changes) VALUES ($1, $2, 'pull_request_opened', '[{"field":"status","old":"ready","new":"done"},{"field":"assignee_id","old":null,"new":"x"}]')`, []any{tn.ws, tn.other}},
		"record a change that names no field":  {`INSERT INTO events (workspace_id, issue_id, kind, changes) VALUES ($1, $2, 'pull_request_opened', '[{"old":"a title","new":"another"}]')`, []any{tn.ws, tn.other}},
		"record a change with a null field":    {`INSERT INTO events (workspace_id, issue_id, kind, changes) VALUES ($1, $2, 'pull_request_opened', '[{"field":null,"old":"a","new":"b"}]')`, []any{tn.ws, tn.other}},
		"record a change that is not an entry": {`INSERT INTO events (workspace_id, issue_id, kind, changes) VALUES ($1, $2, 'pull_request_opened', '[{"field":"status","old":"ready","new":"done"},"title: a to b"]')`, []any{tn.ws, tn.other}},
		"record changes that are not a list":   {`INSERT INTO events (workspace_id, issue_id, kind, changes) VALUES ($1, $2, 'pull_request_opened', '{"field":"title","old":"a","new":"b"}')`, []any{tn.ws, tn.other}},
		"give an agent a claim":                {`INSERT INTO claims (workspace_id, issue_id, agent_id, expires_at) VALUES ($1, $2, $3, now() + interval '30 minutes')`, []any{tn.ws, tn.other, tn.spare}},
		"renew a claim":                        {`UPDATE claims SET expires_at = now() + interval '1 day' WHERE workspace_id = $1`, []any{tn.ws}},
		"pause a claim":                        {`UPDATE claims SET paused = true WHERE workspace_id = $1`, []any{tn.ws}},
		"give a claim to another agent":        {`UPDATE claims SET agent_id = $2 WHERE workspace_id = $1`, []any{tn.ws, tn.spare}},
		"write a kind that is a member's":      {`INSERT INTO events (workspace_id, issue_id, kind) VALUES ($1, $2, 'changed')`, []any{tn.ws, tn.other}},
		"name a login that is not one":         {`INSERT INTO events (workspace_id, issue_id, kind, github_login) VALUES ($1, $2, 'pull_request_opened', '<script>')`, []any{tn.ws, tn.other}},
		"delete the record of a delivery":      {`DELETE FROM github_deliveries WHERE workspace_id = $1`, []any{tn.ws}},
		"delete a pull request":                {`DELETE FROM pull_requests WHERE workspace_id = $1`, []any{tn.ws}},
		"delete history":                       {`DELETE FROM events WHERE workspace_id = $1`, []any{tn.ws}},
	}
	for what, c := range refused {
		if err := from("github", "", c.sql, c.args...); code(err) != insufficientPrivilege && code(err) != checkViolation {
			t.Errorf("a delivery from GitHub tried to %s: %v, want a refusal", what, err)
		}
	}
	// Who may do what is refused to a delivery whoever's name it is in.
	for _, what := range []string{"open a project to a member", "write to the history of access"} {
		if err := from("github", "rls:"+tn.ws, refused[what].sql, refused[what].args...); code(err) != insufficientPrivilege || !strings.Contains(err.Error(), "a delivery from GitHub cannot write") {
			t.Errorf("a delivery from GitHub in the owner's name tried to %s: %v, want a refusal", what, err)
		}
	}
	// And a delivery is recorded by a delivery alone.
	if err := from("", "rls:"+tn.ws, `INSERT INTO github_deliveries (workspace_id, delivery_id) VALUES ($1, 'forged')`, tn.ws); code(err) != insufficientPrivilege {
		t.Errorf("an owner recorded a delivery, so that the real one would be passed over: %v", err)
	}
	// Outside a delivery, nobody writes history without a member, and
	// nobody uses GitHub's kinds or names a GitHub login.
	for what, c := range map[string]struct {
		subject, sql string
		args         []any
	}{
		"a person, with no actor":         {"rls:" + tn.ws, `INSERT INTO events (workspace_id, issue_id, kind) VALUES ($1, $2, 'pull_request_merged')`, []any{tn.ws, tn.other}},
		"an agent, with no actor":         {tn.agentSubject, `INSERT INTO events (workspace_id, issue_id, kind) VALUES ($1, $2, 'pull_request_merged')`, []any{tn.ws, tn.other}},
		"nobody, with no actor":           {"", `INSERT INTO events (workspace_id, issue_id, kind) VALUES ($1, $2, 'changes_requested')`, []any{tn.ws, tn.other}},
		"a person, under GitHub's kind":   {"rls:" + tn.ws, `INSERT INTO events (workspace_id, issue_id, actor_id, kind) VALUES ($1, $2, $3, 'pull_request_merged')`, []any{tn.ws, tn.other, tn.person}},
		"an agent, under GitHub's kind":   {tn.agentSubject, `INSERT INTO events (workspace_id, issue_id, actor_id, kind) VALUES ($1, $2, $3, 'pull_request_merged')`, []any{tn.ws, tn.other, tn.agent}},
		"a person, naming a GitHub login": {"rls:" + tn.ws, `INSERT INTO events (workspace_id, issue_id, actor_id, kind, github_login) VALUES ($1, $2, $3, 'changed', 'octocat')`, []any{tn.ws, tn.other, tn.person}},
	} {
		if err := from("", c.subject, c.sql, c.args...); code(err) != insufficientPrivilege && code(err) != checkViolation {
			t.Errorf("%s: %v, want a refusal", what, err)
		}
	}
	// Any other word in the setting is not GitHub.
	if err := from("GitHub", "", `INSERT INTO events (workspace_id, issue_id, kind) VALUES ($1, $2, 'pull_request_merged')`, tn.ws, tn.other); code(err) != insufficientPrivilege {
		t.Errorf("a transaction marked with another word wrote history with no actor: %v", err)
	}

	// An agent's own routine entry is held to the same shape: each change
	// names its field, and the field is one an agent may record.
	for what, changes := range map[string]string{
		"names no field":   `[{"old":"a title","new":"another"}]`,
		"has a null field": `[{"field":null,"old":"a","new":"b"}]`,
		"is not an entry":  `[{"field":"status","old":"ready","new":"in_progress"},"title: a to b"]`,
		"is not a list":    `{"field":"title","old":"a","new":"b"}`,
	} {
		err := from("", tn.agentSubject, `INSERT INTO events (workspace_id, issue_id, actor_id, kind, changes) VALUES ($1, $2, $3, 'claimed', $4::jsonb)`, tn.ws, tn.other, tn.agent, changes)
		if code(err) != insufficientPrivilege && code(err) != checkViolation {
			t.Errorf("an agent's routine entry whose change %s: %v, want a refusal", what, err)
		}
	}

	// Nothing above was written.
	var title, status string
	var events, comments, members, projects int
	var holder string
	held := func() string {
		t.Helper()
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			if err := s.scope(ctx, tx, tn.ws, tn.owner); err != nil {
				return err
			}
			return tx.QueryRow(ctx, `SELECT string_agg(issue_id::text || ' ' || agent_id::text || ' ' || (NOT paused)::text || ' ' || (expires_at < now() + interval '31 minutes')::text, ',') FROM claims`).Scan(&holder)
		})
		if err != nil {
			t.Fatal(err)
		}
		return holder
	}
	if got, want := held(), tn.issue+" "+tn.agent+" true true"; got != want {
		t.Errorf("after the refusals the claims read %q, want %q", got, want)
	}
	read := func() {
		t.Helper()
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			if err := s.scope(ctx, tx, tn.ws, tn.owner); err != nil {
				return err
			}
			return tx.QueryRow(ctx, `SELECT title, status, (SELECT count(*) FROM events), (SELECT count(*) FROM comments), (SELECT count(*) FROM members), (SELECT count(*) FROM projects) FROM issues WHERE id = $1`, tn.other).
				Scan(&title, &status, &events, &comments, &members, &projects)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if read(); title != "An issue" || status != "ready" || events != 1 || comments != 1 || members != 6 || projects != 1 {
		t.Errorf("after the refusals: title %q, status %q, %d events, %d comments, %d members, %d projects", title, status, events, comments, members, projects)
	}

	// What a delivery may write, it can.
	for what, c := range map[string]struct {
		sql  string
		args []any
	}{
		"move a status":         {`UPDATE issues SET status = 'in_review', version = version + 1 WHERE id = $1`, []any{tn.other}},
		"end a claim":           {`DELETE FROM claims WHERE workspace_id = $1 AND issue_id = $2`, []any{tn.ws, tn.issue}},
		"record a pull request": {`INSERT INTO pull_requests (workspace_id, issue_id, repository, number, state) VALUES ($1, $2, 'acme/checkout', 89, 'open')`, []any{tn.ws, tn.other}},
		"record the delivery":   {`INSERT INTO github_deliveries (workspace_id, delivery_id) VALUES ($1, 'another-delivery')`, []any{tn.ws}},
		"write its own history": {`INSERT INTO events (workspace_id, issue_id, kind, github_login, changes) VALUES ($1, $2, 'pull_request_opened', 'octocat', '[{"field":"status","old":"ready","new":"in_review"},{"field":"holder","old":"x","new":null},{"field":"pull_request","old":null,"new":"acme/checkout#89"}]')`, []any{tn.ws, tn.other}},
	} {
		if err := from("github", "", c.sql, c.args...); err != nil {
			t.Errorf("a delivery from GitHub could not %s: %v", what, err)
		}
	}
	if read(); status != "in_review" || events != 2 {
		t.Errorf("after what a delivery may write: status %q, %d events", status, events)
	}
}

// The gate report finds a risky change with no approver if one is ever
// stored. The database refuses to store one, so this test writes around the
// trigger, as only a superuser can, and expects the report to say so. That
// keeps the report's query in step with the trigger's rule.
func TestTheGateReportFindsAChangeWithNoApprover(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	tn := fill(t, s)
	report := func() ports.GateReport {
		t.Helper()
		var r ports.GateReport
		err := s.InWorkspace(ctx, tn.ws, "rls:"+tn.ws, func(tx ports.Tx) (err error) {
			r, err = tx.GateReport()
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	// What agents may do by themselves, and an approved change, are fine.
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.scope(ctx, tx, tn.ws, tn.agentSubject); err != nil {
			return err
		}
		for _, kind := range []string{"claimed", "asked", "submitted", "released", "expired"} {
			if _, err := tx.Exec(ctx, `INSERT INTO events (workspace_id, issue_id, actor_id, kind, changes) VALUES ($1, $2, $3, $4, '[{"field":"status","old":"ready","new":"in_progress"}]')`, tn.ws, tn.issue, tn.agent, kind); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `SELECT set_config('app.approver_id', $1, true)`, tn.person); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO events (workspace_id, issue_id, actor_id, kind, changes, approver_id, proposal_id) VALUES ($1, $2, $3, 'changed', '[{"field":"priority","old":null,"new":"low"}]', $4, 'chg_fine')`, tn.ws, tn.issue, tn.agent, tn.person)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if r := report(); r.Approved != 1 || len(r.Unapproved) != 0 {
		t.Fatalf("with nothing wrong: %d approved, unapproved %v", r.Approved, r.Unapproved)
	}

	owner, err := pgx.Connect(ctx, testdb.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close(ctx)
	around := []string{
		// A risky kind with no approver.
		`INSERT INTO events (workspace_id, issue_id, actor_id, kind, changes) VALUES ($1, $2, $3, 'changed', '[{"field":"priority","old":null,"new":"urgent"}]')`,
		// A routine kind that hides a risky field.
		`INSERT INTO events (workspace_id, issue_id, actor_id, kind, changes) VALUES ($1, $2, $3, 'claimed', '[{"field":"title","old":"a","new":"b"}]')`,
		// An approver who is an agent.
		`INSERT INTO events (workspace_id, issue_id, actor_id, kind, approver_id, proposal_id) VALUES ($1, $2, $3, 'changed', $3, 'chg_self')`,
		// An approver who is a person, but not one who may approve.
		`INSERT INTO events (workspace_id, issue_id, actor_id, kind, approver_id, proposal_id) SELECT $1, $2, $3, 'changed', m.id, 'chg_plain' FROM members m WHERE m.workspace_id = $1 AND m.name = 'Plain'`,
		// A routine kind whose change names no field, and so says nothing
		// of what it changed.
		`INSERT INTO events (workspace_id, issue_id, actor_id, kind, changes) VALUES ($1, $2, $3, 'claimed', '[{"old":"a title","new":"another"}]')`,
		// One whose change is not an entry at all.
		`INSERT INTO events (workspace_id, issue_id, actor_id, kind, changes) VALUES ($1, $2, $3, 'released', '["title: a to b"]')`,
	}
	for n, sql := range around {
		tx, err := owner.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `SELECT set_config('app.workspace_id', $1, true), set_config('session_replication_role', 'replica', true)`, tn.ws); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, sql, tn.ws, tn.other, tn.agent); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if r := report(); len(r.Unapproved) != n+1 || r.Approved != 1 {
			t.Fatalf("after writing %d around the trigger: %d approved, unapproved %v", n+1, r.Approved, r.Unapproved)
		}
	}
	if r := report(); !strings.HasPrefix(r.Unapproved[0], "CHK-2: changed by builder at 20") {
		t.Errorf("the first is reported as %q", r.Unapproved[0])
	}
	// What a merge on GitHub finished is listed with who merged, so it can
	// be checked against the repository's branch rules. A merge that moved
	// nothing is not listed.
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.scope(ctx, tx, tn.ws, ""); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `SELECT set_config('app.via', 'github', true)`); err != nil {
			return err
		}
		for _, q := range []string{
			`INSERT INTO events (workspace_id, issue_id, kind, github_login, changes) VALUES ($1, $2, 'pull_request_merged', 'octocat', '[{"field":"pull_request","old":"acme/checkout#88, open","new":"acme/checkout#88, merged"},{"field":"status","old":"in_review","new":"done"}]')`,
			`INSERT INTO events (workspace_id, issue_id, kind, changes) VALUES ($1, $2, 'pull_request_merged', '[{"field":"status","old":"ready","new":"done"}]')`,
			`INSERT INTO events (workspace_id, issue_id, kind, github_login, changes) VALUES ($1, $2, 'pull_request_merged', 'octocat', '[{"field":"pull_request","old":"acme/checkout#90, open","new":"acme/checkout#90, merged"}]')`,
			`INSERT INTO events (workspace_id, issue_id, kind, github_login, changes) VALUES ($1, $2, 'pull_request_opened', 'octocat', '[{"field":"status","old":"in_progress","new":"in_review"}]')`,
		} {
			if _, err := tx.Exec(ctx, q, tn.ws, tn.other); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if r := report(); len(r.Merged) != 2 || !strings.HasPrefix(r.Merged[0], "CHK-2: merged by octocat at 20") || !strings.HasPrefix(r.Merged[1], "CHK-2: merged by someone GitHub did not name at 20") {
		t.Errorf("merges that finished an issue are reported as %q", r.Merged)
	}
	// Another workspace's report holds none of it.
	other := fill(t, s)
	var r ports.GateReport
	if err := s.InWorkspace(ctx, other.ws, "rls:"+other.ws, func(tx ports.Tx) (err error) { r, err = tx.GateReport(); return err }); err != nil || len(r.Unapproved) != 0 || r.Approved != 0 || len(r.Merged) != 0 {
		t.Errorf("another workspace's report: %+v, %v", r, err)
	}
}
