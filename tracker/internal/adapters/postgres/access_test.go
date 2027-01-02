package postgres

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
	"github.com/NandoSerrano85/Zentik/tracker/internal/testdb"
)

// These try the rules on roles and projects with bare statements, as if the
// server had forgotten every check of its own.

// split is a workspace with two projects. CHK is the one fill made; PAY has
// an issue with a row in every table that hangs on an issue. Everybody named
// here but the owner opens CHK alone.
type split struct {
	tenant
	pay, secret, free string // the second project, its issue, and another issue in CHK
	viewer, member, approver,
	builder string // sign-ins
	ids map[string]string // sign-in to member id
}

func (tn split) subject(who string) string { return "split-" + who + ":" + tn.ws }

func fillSplit(t *testing.T, s *Store) split {
	t.Helper()
	tn := split{tenant: fill(t, s), ids: map[string]string{}}
	tn.viewer, tn.member, tn.approver, tn.builder = tn.subject("viewer"), tn.subject("member"), tn.subject("approver"), tn.subject("builder")
	ctx := context.Background()
	err := actingAs(s, tn.ws, tn.owner, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO projects (workspace_id, key, name) VALUES ($1, 'PAY', 'Payroll') RETURNING id::text`, tn.ws).Scan(&tn.pay); err != nil {
			return err
		}
		for _, i := range []struct {
			project string
			number  int
			into    *string
		}{{tn.pay, 1, &tn.secret}, {tn.project, 3, &tn.free}} {
			if err := tx.QueryRow(ctx, `INSERT INTO issues (workspace_id, project_id, number, title, status) VALUES ($1, $2, $3, 'A title', 'ready') RETURNING id::text`,
				tn.ws, i.project, i.number).Scan(i.into); err != nil {
				return err
			}
		}
		for _, q := range []string{
			`INSERT INTO blockers (workspace_id, issue_id, blocked_by_id) VALUES ($1, $2, $3)`,
			`INSERT INTO claims (workspace_id, issue_id, agent_id, expires_at) VALUES ($1, $2, $4, now() + interval '30 minutes')`,
			`INSERT INTO comments (workspace_id, issue_id, author_id, body) VALUES ($1, $2, $5, 'About payroll')`,
			`INSERT INTO events (workspace_id, issue_id, actor_id, kind) VALUES ($1, $2, $5, 'created')`,
			`INSERT INTO pull_requests (workspace_id, issue_id, repository, number, state) VALUES ($1, $2, 'acme/payroll', 7, 'open')`,
		} {
			sql, used := bind(q, tn.ws, tn.secret, tn.other, tn.spare, tn.person)
			if _, err := tx.Exec(ctx, sql, used...); err != nil {
				return fmt.Errorf("%s: %w", q, err)
			}
		}
		for _, m := range []struct {
			subject, kind string
			role          any
		}{{tn.viewer, "person", "viewer"}, {tn.member, "person", "member"}, {tn.approver, "person", "approver"}, {tn.builder, "agent", nil}} {
			var id string
			if err := tx.QueryRow(ctx, `INSERT INTO members (workspace_id, kind, name, subject, role) VALUES ($1, $2, $3, $3, $4) RETURNING id::text`,
				tn.ws, m.kind, m.subject, m.role).Scan(&id); err != nil {
				return err
			}
			tn.ids[m.subject] = id
			if _, err := tx.Exec(ctx, `INSERT INTO project_access (workspace_id, member_id, project_id) VALUES ($1, $2, $3)`, tn.ws, id, tn.project); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tn
}

// actingAs runs fn as the server would for one sign-in in one workspace.
func actingAs(s *Store, ws, subject string, fn func(pgx.Tx) error) error {
	ctx := context.Background()
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.scope(ctx, tx, ws, subject); err != nil {
			return err
		}
		return fn(tx)
	})
}

var errUndo = errors.New("undo")

// try runs one statement for a sign-in, undoes it, and reports how many rows
// it touched.
func try(s *Store, ws, subject, sql string, args ...any) (n int64, err error) {
	err = actingAs(s, ws, subject, func(tx pgx.Tx) error {
		tag, err := tx.Exec(context.Background(), sql, args...)
		if err != nil {
			return err
		}
		n = tag.RowsAffected()
		return errUndo
	})
	if errors.Is(err, errUndo) {
		err = nil
	}
	return n, err
}

func number(t *testing.T, s *Store, ws, subject, sql string, args ...any) (n int) {
	t.Helper()
	if err := actingAs(s, ws, subject, func(tx pgx.Tx) error { return tx.QueryRow(context.Background(), sql, args...).Scan(&n) }); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// Everybody who opens one project of two sees nothing of the other, in any
// table, whatever their role, and can neither change it nor add to it.
func TestAProjectIsHiddenFromWhoeverCannotOpenIt(t *testing.T) {
	s := open(t)
	tn := fillSplit(t, s)

	// For each table that holds a project's data: the rows of PAY in it, an
	// update of them, and an insert that would add one. Every other table
	// is named in elsewhere, with why. A new table in neither fails.
	const ofPay = `issue_id = '%[1]s'`
	hidden := map[string]struct{ rows, update, insert string }{
		"projects":       {`id = '%[2]s'`, `next_number = next_number + 1`, ``},
		"issues":         {`project_id = '%[2]s'`, `title = 'Changed'`, `INSERT INTO issues (workspace_id, project_id, number, title, status) VALUES ('%[3]s', '%[2]s', 60, 'Planted', 'ready')`},
		"blockers":       {ofPay, `created_at = created_at`, `INSERT INTO blockers (workspace_id, issue_id, blocked_by_id) VALUES ('%[3]s', '%[4]s', '%[1]s')`},
		"claims":         {ofPay, `paused = true`, ``},
		"comments":       {ofPay, `body = 'Changed'`, `INSERT INTO comments (workspace_id, issue_id, author_id, body) VALUES ('%[3]s', '%[1]s', '%[5]s', 'Planted')`},
		"events":         {ofPay, `kind = 'changed'`, `INSERT INTO events (workspace_id, issue_id, actor_id, kind) VALUES ('%[3]s', '%[1]s', '%[5]s', 'created')`},
		"pull_requests":  {ofPay, `state = 'merged'`, `INSERT INTO pull_requests (workspace_id, issue_id, repository, number, state) VALUES ('%[3]s', '%[1]s', 'acme/payroll', 8, 'open')`},
		"project_access": {`project_id = '%[2]s'`, `created_at = now()`, `INSERT INTO project_access (workspace_id, member_id, project_id) VALUES ('%[3]s', '%[5]s', '%[2]s')`},
	}
	elsewhere := map[string]string{
		"workspaces":        "names no project",
		"members":           "names people, and history names them to everybody",
		"member_events":     "read by owners alone, tried below",
		"github_deliveries": "holds the ids of deliveries",
		"sign_in_links":     "names a person, and is read by owners alone",
		"passkeys":          "opened by whoever shows one; names an account and nothing it opens",
		"sessions":          "opened by whoever shows one; names an account and nothing it opens",
		"sign_in_key":       "one key, for the server itself",
	}
	// Something for project_access to hide.
	if err := actingAs(s, tn.ws, tn.owner, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), `INSERT INTO project_access (workspace_id, member_id, project_id) VALUES ($1, $2, $3)`, tn.ws, tn.plain, tn.pay)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, table := range tables(t, s) {
		h, is := hidden[table]
		if !is {
			if elsewhere[table] == "" {
				t.Errorf("%s: say in this test whether it holds a project's data", table)
			}
			continue
		}
		for _, subject := range []string{tn.viewer, tn.member, tn.approver, tn.builder} {
			who, _, _ := strings.Cut(strings.TrimPrefix(subject, "split-"), ":")
			t.Run(table+" to a "+who, func(t *testing.T) {
				fill := func(sql string) string {
					all := sql + "%[1]s%[2]s%[3]s%[4]s%[5]s" // so that no argument goes unused
					out := fmt.Sprintf(all, tn.secret, tn.pay, tn.ws, tn.free, tn.ids[subject])
					return strings.TrimSuffix(out, tn.secret+tn.pay+tn.ws+tn.free+tn.ids[subject])
				}
				where := fill(h.rows)
				if n := number(t, s, tn.ws, tn.owner, `SELECT count(*) FROM `+table+` WHERE `+where); n == 0 {
					t.Fatal("an owner sees no row either, so this proves nothing")
				}
				if n := number(t, s, tn.ws, subject, `SELECT count(*) FROM `+table); n == 0 {
					t.Error("their own project's rows are missing, so this proves nothing")
				}
				if n := number(t, s, tn.ws, subject, `SELECT count(*) FROM `+table+` WHERE `+where); n != 0 {
					t.Errorf("read %d rows of a project they cannot open", n)
				}
				if n, err := try(s, tn.ws, subject, `UPDATE `+table+` SET `+h.update+` WHERE `+where); n != 0 || (err != nil && code(err) != insufficientPrivilege && code(err) != restrictViolation) {
					t.Errorf("changed %d rows of it, error %v", n, err)
				}
				if n, err := try(s, tn.ws, subject, `DELETE FROM `+table+` WHERE `+where); n != 0 || (err != nil && code(err) != insufficientPrivilege) {
					t.Errorf("deleted %d rows of it, error %v", n, err)
				}
				if h.insert != "" {
					if _, err := try(s, tn.ws, subject, fill(h.insert)); code(err) != insufficientPrivilege {
						t.Errorf("adding to it gave %v, want a refusal", err)
					}
				}
			})
		}
	}
	for _, subject := range []string{tn.viewer, tn.member, tn.approver, tn.builder, "a stranger", ""} {
		if n := number(t, s, tn.ws, subject, `SELECT count(*) FROM member_events`); n != 0 {
			t.Errorf("%q read %d lines of who was given what", subject, n)
		}
	}
	for _, subject := range []string{"a stranger", ""} {
		if n := number(t, s, tn.ws, subject, `SELECT (SELECT count(*) FROM issues) + (SELECT count(*) FROM projects) + (SELECT count(*) FROM events)`); n != 0 {
			t.Errorf("%q, who is nobody here, read %d rows", subject, n)
		}
	}
	// A transaction says whose it is and nothing more: the names that open
	// projects are not left set for the next statement.
	var via string
	if err := actingAs(s, tn.ws, tn.viewer, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), `SELECT coalesce(nullif(current_setting('app.via') , ''), 'nothing') FROM issues, open_blockers(id), issue_waits_on(id, id) LIMIT 1`).Scan(&via)
	}); err != nil || via != "nothing" {
		t.Errorf("after the functions that see every project, app.via is %q, error %v", via, err)
	}
}

// A blocker in a hidden project still blocks: it is counted, and a loop
// through it is found. Its key and title are not given.
func TestAHiddenBlockerStillCounts(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	tn := fillSplit(t, s)
	// CHK-3 waits on PAY-1, which waits on CHK-2.
	if err := actingAs(s, tn.ws, tn.owner, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO blockers (workspace_id, issue_id, blocked_by_id) VALUES ($1, $2, $3)`, tn.ws, tn.free, tn.secret)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, subject := range []string{tn.owner, tn.viewer, tn.member, tn.builder} {
		if n := number(t, s, tn.ws, subject, `SELECT open_blockers($1)`, tn.free); n != 1 {
			t.Errorf("%s is told CHK-3 waits on %d issues, want 1", subject, n)
		}
		if n := number(t, s, tn.ws, subject, `SELECT issue_waits_on($1, $2)::int`, tn.free, tn.other); n != 1 {
			t.Errorf("%s is not told that CHK-3 waits, through PAY-1, on CHK-2", subject)
		}
	}
	if n := number(t, s, tn.ws, tn.viewer, `SELECT count(*) FROM blockers bl JOIN issues b ON b.id = bl.blocked_by_id WHERE bl.issue_id = $1`, tn.free); n != 0 {
		t.Errorf("a viewer read the blocker itself")
	}
	// Asked of an issue they cannot open, neither says anything.
	for sql, args := range map[string][]any{
		`SELECT (open_blockers($1) IS NOT NULL)::int`:      {tn.secret},
		`SELECT (issue_waits_on($1, $2) IS NOT NULL)::int`: {tn.secret, tn.other},
		`SELECT (issue_waits_on($2, $1) IS NOT NULL)::int`: {tn.secret, tn.free},
	} {
		if n := number(t, s, tn.ws, tn.viewer, sql, args...); n != 0 {
			t.Errorf("a viewer was answered about an issue of a hidden project: %s", sql)
		}
	}
	// Another workspace asks about these issues and hears nothing.
	other := fill(t, s)
	if n := number(t, s, other.ws, other.owner, `SELECT coalesce(open_blockers($1), 0) + coalesce(issue_waits_on($1, $2)::int, 0)`, tn.free, tn.other); n != 0 {
		t.Errorf("another workspace learned of a blocker")
	}
}

// What each role may write, tried one statement at a time. Each statement
// is undone, so the order does not matter.
func TestEachRoleWritesWhatItMayAndNoMore(t *testing.T) {
	s := open(t)
	tn := fillSplit(t, s)
	if err := actingAs(s, tn.ws, tn.owner, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), `UPDATE projects SET next_number = 10 WHERE id = $1`, tn.project)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		sql  string
		args []any
		may  []string // of viewer, member, approver, owner
	}{
		"write an issue":             {`INSERT INTO issues (workspace_id, project_id, number, title, status) VALUES ($1, $2, 61, 'New', 'ready')`, []any{tn.ws, tn.project}, []string{"member", "approver", "owner"}},
		"take its number":            {`UPDATE projects SET next_number = next_number + 1 WHERE id = $1`, []any{tn.project}, []string{"member", "approver", "owner"}},
		"edit an issue":              {`UPDATE issues SET title = 'Edited' WHERE id = $1`, []any{tn.free}, []string{"member", "approver", "owner"}},
		"comment":                    {`INSERT INTO comments (workspace_id, issue_id, author_id, body) VALUES ($1, $2, $3, 'Hello')`, []any{tn.ws, tn.free, tn.person}, []string{"member", "approver", "owner"}},
		"write history":              {`INSERT INTO events (workspace_id, issue_id, actor_id, kind) VALUES ($1, $2, $3, 'changed')`, []any{tn.ws, tn.free, tn.person}, []string{"member", "approver", "owner"}},
		"add a blocker":              {`INSERT INTO blockers (workspace_id, issue_id, blocked_by_id) VALUES ($1, $2, $3)`, []any{tn.ws, tn.free, tn.issue}, []string{"member", "approver", "owner"}},
		"remove a blocker":           {`DELETE FROM blockers WHERE issue_id = $1`, []any{tn.issue}, []string{"member", "approver", "owner"}},
		"end a claim":                {`DELETE FROM claims WHERE issue_id = $1`, []any{tn.issue}, []string{"member", "approver", "owner"}},
		"answer, resuming a claim":   {`UPDATE claims SET paused = false WHERE issue_id = $1`, []any{tn.issue}, []string{"member", "approver", "owner"}},
		"link a pull request":        {`INSERT INTO pull_requests (workspace_id, issue_id, repository, number, state) VALUES ($1, $2, 'acme/checkout', 90, 'open')`, []any{tn.ws, tn.free}, []string{"member", "approver", "owner"}},
		"make a project":             {`INSERT INTO projects (workspace_id, key, name) VALUES ($1, 'NEW', 'New')`, []any{tn.ws}, []string{"owner"}},
		"take a number again":        {`UPDATE projects SET next_number = 9 WHERE id = $1`, []any{tn.project}, nil},
		"rename a project":           {`UPDATE projects SET name = 'Renamed' WHERE id = $1`, []any{tn.project}, []string{"owner"}},
		"link a repository":          {`UPDATE projects SET repository = 'acme/other' WHERE id = $1`, []any{tn.project}, []string{"owner"}},
		"rename a project unseen":    {`UPDATE projects SET name = 'Renamed', next_number = next_number + 1 WHERE id = $1`, []any{tn.project}, []string{"owner"}},
		"rename the workspace":       {`UPDATE workspaces SET name = 'Renamed' WHERE id = $1`, []any{tn.ws}, []string{"owner"}},
		"add a person":               {`INSERT INTO members (workspace_id, kind, name, role) VALUES ($1, 'person', 'New', 'viewer')`, []any{tn.ws}, []string{"owner"}},
		"add an owner":               {`INSERT INTO members (workspace_id, kind, name, subject, role, all_projects) VALUES ($1::uuid, 'person', 'New', current_setting('app.subject') || '-too', 'owner', true)`, []any{tn.ws}, []string{"owner"}},
		"make everybody an owner":    {`UPDATE members SET role = 'owner', all_projects = true WHERE workspace_id = $1 AND kind = 'person' AND NOT waits_on_a_link(id)`, []any{tn.ws}, []string{"owner"}},
		"open every project":         {`UPDATE members SET all_projects = true WHERE workspace_id = $1 AND subject = current_setting('app.subject')`, []any{tn.ws}, []string{"owner"}},
		"end somebody's access":      {`UPDATE members SET ended_at = now() WHERE id = $1`, []any{tn.plain}, []string{"owner"}},
		"open a project to someone":  {`INSERT INTO project_access (workspace_id, member_id, project_id) VALUES ($1, $2, $3)`, []any{tn.ws, tn.spare, tn.project}, []string{"owner"}},
		"close a project to someone": {`DELETE FROM project_access WHERE member_id = $1`, []any{tn.plain}, []string{"owner"}},
		"write who did what":         {`INSERT INTO member_events (workspace_id, member_id, actor_id, kind) VALUES ($1, $2, $3, 'changed')`, []any{tn.ws, tn.plain, tn.person}, []string{"owner"}},
	} {
		for who, subject := range map[string]string{"viewer": tn.viewer, "member": tn.member, "approver": tn.approver, "owner": tn.owner, "a stranger": "a stranger", "nobody": ""} {
			n, err := try(s, tn.ws, subject, c.sql, c.args...)
			if slices.Contains(c.may, who) {
				if err != nil || n == 0 {
					t.Errorf("%s as %s: %d rows, error %v, want it to work", name, who, n, err)
				}
				continue
			}
			if n != 0 && err == nil || err != nil && code(err) != insufficientPrivilege {
				t.Errorf("%s as %s: %d rows, error %v, want a refusal", name, who, n, err)
			}
			// An insert has a row to refuse; it must not pass in silence.
			if strings.HasPrefix(c.sql, "INSERT") && err == nil {
				t.Errorf("%s as %s: not refused", name, who)
			}
		}
	}
	// An agent's own rules stand beside these: who is here is not its to say.
	for _, sql := range []string{
		`INSERT INTO members (workspace_id, kind, name, role) VALUES ($1, 'person', 'New', 'viewer')`,
		`INSERT INTO projects (workspace_id, key, name) VALUES ($1, 'NEW', 'New')`,
		`UPDATE members SET all_projects = true WHERE workspace_id = $1 AND kind = 'agent'`,
	} {
		if _, err := try(s, tn.ws, tn.builder, sql, tn.ws); code(err) != insufficientPrivilege {
			t.Errorf("an agent: %s: %v, want a refusal", sql, err)
		}
	}
	// The one insert allowed before there is an owner cannot be used after.
	stranger := "stranger:" + tn.ws
	if _, err := try(s, tn.ws, stranger, `INSERT INTO members (workspace_id, kind, name, subject, role, all_projects) VALUES ($1, 'person', 'Me', $2, 'owner', true)`, tn.ws, stranger); code(err) != insufficientPrivilege {
		t.Errorf("a stranger made themselves an owner: %v", err)
	}
	// Nor to put in somebody else, or anybody but an owner.
	for _, c := range []struct{ subject, role string }{{"somebody else", "owner"}, {stranger, "member"}} {
		empty := uuid(t, s)
		err := actingAs(s, empty, stranger, func(tx pgx.Tx) error {
			if _, err := tx.Exec(context.Background(), `INSERT INTO workspaces (id, slug, name) VALUES ($1::uuid, 'empty-' || left(replace($1::text, '-', ''), 20), 'Empty')`, empty); err != nil {
				return fmt.Errorf("the workspace itself: %v", err)
			}
			_, err := tx.Exec(context.Background(), `INSERT INTO members (workspace_id, kind, name, subject, role, all_projects) VALUES ($1, 'person', 'Me', $2, $3, true)`, empty, c.subject, c.role)
			return err
		})
		if code(err) != insufficientPrivilege {
			t.Errorf("a first member who is %s and %s: %v, want a refusal", c.subject, c.role, err)
		}
	}
}

func TestAMemberCannotBeMadeIntoAnother(t *testing.T) {
	s := open(t)
	tn := fill(t, s)
	for _, set := range []string{`subject = NULL`, `id = gen_random_uuid()`} {
		if _, err := try(s, tn.ws, tn.owner, `UPDATE members SET `+set+` WHERE id = $1`, tn.plain); code(err) != insufficientPrivilege {
			t.Errorf("%s: %v, want a refusal", set, err)
		}
	}
	if _, err := try(s, tn.ws, tn.owner, `UPDATE members SET kind = 'agent', role = NULL WHERE id = $1`, tn.plain); code(err) != insufficientPrivilege {
		t.Errorf("a person was made an agent: %v", err)
	}
	if _, err := try(s, tn.ws, tn.owner, `UPDATE members SET subject = 'another agent' WHERE id = $1`, tn.agent); code(err) != insufficientPrivilege {
		t.Errorf("an agent was given another sign-in: %v", err)
	}
}

// Until somebody has signed in, their identifier can be put right by an
// owner. From then on it cannot, and only they can say that they have.
func TestASignInCanBePutRightUntilItIsUsed(t *testing.T) {
	s := open(t)
	tn := fill(t, s)
	plain := "rls-plain:" + tn.ws
	const right, arrive = `UPDATE members SET subject = 'put right' WHERE id = $1`, `UPDATE members SET signed_in_at = now() WHERE id = $1`
	if n, err := try(s, tn.ws, tn.owner, right, tn.plain); err != nil || n != 1 {
		t.Errorf("an owner put a sign-in right: %d rows, error %v", n, err)
	}
	if n, err := try(s, tn.ws, plain, right, tn.plain); code(err) != insufficientPrivilege {
		t.Errorf("a member changed their own sign-in: %d rows, error %v", n, err)
	}
	if _, err := try(s, tn.ws, tn.owner, arrive, tn.plain); code(err) != insufficientPrivilege {
		t.Errorf("an owner said for somebody that they had signed in: %v", err)
	}
	if _, err := try(s, tn.ws, tn.owner, `INSERT INTO members (workspace_id, kind, name, subject, role, signed_in_at) VALUES ($1, 'person', 'New', 'new', 'viewer', now())`, tn.ws); code(err) != insufficientPrivilege {
		t.Errorf("an owner added somebody as already signed in: %v", err)
	}
	if _, err := try(s, tn.ws, plain, `UPDATE members SET signed_in_at = now(), role = 'owner', all_projects = true WHERE id = $1`, tn.plain); code(err) != insufficientPrivilege {
		t.Errorf("a member made themselves an owner as they signed in: %v", err)
	}
	if err := actingAs(s, tn.ws, plain, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), arrive, tn.plain)
		return err
	}); err != nil {
		t.Fatalf("a member signed in for the first time: %v", err)
	}
	if _, err := try(s, tn.ws, tn.owner, right, tn.plain); code(err) != insufficientPrivilege {
		t.Errorf("a sign-in was changed after it was used: %v", err)
	}
	if _, err := try(s, tn.ws, tn.owner, `UPDATE members SET signed_in_at = signed_in_at + interval '1 day' WHERE subject = $1`, tn.owner); code(err) != insufficientPrivilege {
		t.Errorf("an owner rewrote when they first signed in: %v", err)
	}
	for _, who := range []string{tn.owner, plain} {
		if _, err := try(s, tn.ws, who, `UPDATE members SET signed_in_at = NULL WHERE id = $1`, tn.plain); code(err) != insufficientPrivilege {
			t.Errorf("%s took back that somebody had signed in: %v", who, err)
		}
	}
}

// A tracker from before roles let people in and did not say so. What they
// wrote says it: their row is theirs, and stays so.
func TestASignInIsNotPutRightOnceTheyHaveWritten(t *testing.T) {
	s := open(t)
	tn := fill(t, s)
	const right = `UPDATE members SET subject = 'put right' WHERE id = $1`
	if err := actingAs(s, tn.ws, tn.owner, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), `UPDATE members SET role = 'approver' WHERE id = $1`, tn.plain)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for what, c := range map[string]struct {
		sql  string
		args []any
	}{
		"a comment":          {`INSERT INTO comments (workspace_id, issue_id, author_id, body) VALUES ($1, $2, $3, 'Hello')`, []any{tn.ws, tn.issue, tn.plain}},
		"a change":           {`INSERT INTO events (workspace_id, issue_id, actor_id, kind) VALUES ($1, $2, $3, 'changed')`, []any{tn.ws, tn.issue, tn.plain}},
		"an approval":        {`INSERT INTO events (workspace_id, issue_id, actor_id, approver_id, proposal_id, kind) VALUES ($1, $2, $3, $4, 'chg_right', 'changed')`, []any{tn.ws, tn.issue, tn.person, tn.plain}},
		"a change of access": {`INSERT INTO member_events (workspace_id, member_id, actor_id, kind) VALUES ($1, $2, $3, 'changed')`, []any{tn.ws, tn.agent, tn.plain}},
	} {
		err := actingAs(s, tn.ws, tn.owner, func(tx pgx.Tx) error {
			if _, err := tx.Exec(context.Background(), c.sql, c.args...); err != nil {
				return fmt.Errorf("%s: %v", c.sql, err)
			}
			_, err := tx.Exec(context.Background(), right, tn.plain)
			return err
		})
		if code(err) != insufficientPrivilege {
			t.Errorf("a sign-in with %s to its name was given to somebody else: %v", what, err)
		}
	}
	// What others wrote is not in the way.
	if n, err := try(s, tn.ws, tn.owner, right, tn.plain); err != nil || n != 1 {
		t.Errorf("a sign-in never used was not put right: %d rows, error %v", n, err)
	}
}

// Who is here is for those who are. The workspace's id alone, which is in
// the address GitHub is given, finds nobody.
func TestOnlySomebodyInsideReadsWhoIsHere(t *testing.T) {
	s := open(t)
	tn := fillSplit(t, s)
	const others = `SELECT count(*) FROM members WHERE subject IS DISTINCT FROM current_setting('app.subject')`
	if err := actingAs(s, tn.ws, tn.owner, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), `UPDATE members SET ended_at = now() WHERE subject = $1`, tn.member)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for who, subject := range map[string]string{"a stranger": "a stranger", "nobody": "", "somebody whose access ended": tn.member} {
		if n := number(t, s, tn.ws, subject, others); n != 0 {
			t.Errorf("%s read %d members", who, n)
		}
	}
	for who, subject := range map[string]string{"a viewer": tn.viewer, "an agent": tn.builder} {
		if n := number(t, s, tn.ws, subject, others); n != 9 {
			t.Errorf("%s read %d other members, want 9", who, n)
		}
	}
	// So it is with the workspace's own row, and nobody at all reads what
	// GitHub has delivered.
	for subject, want := range map[string]int{"a stranger": 0, "": 0, tn.member: 0, tn.viewer: 1, tn.builder: 1} {
		if n := number(t, s, tn.ws, subject, `SELECT count(*) FROM workspaces`); n != want {
			t.Errorf("%q read %d workspaces, want %d", subject, n, want)
		}
	}
	for _, subject := range []string{"a stranger", tn.member, tn.owner} {
		if n := number(t, s, tn.ws, subject, `SELECT count(*) FROM github_deliveries`); n != 0 {
			t.Errorf("%s read %d deliveries", subject, n)
		}
	}
}

// Access that ended opens nothing, on the next statement.
func TestEndedAccessOpensNothing(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	tn := fillSplit(t, s)
	for _, subject := range []string{tn.approver, tn.builder, "rls-plain:" + tn.ws} {
		if ms, err := s.Memberships(ctx, domain.Identity{Subject: subject}); err != nil || len(ms) != 1 {
			t.Fatalf("before: %d memberships, error %v", len(ms), err)
		}
		if err := actingAs(s, tn.ws, tn.owner, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE members SET ended_at = now() WHERE subject = $1`, subject)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if ms, err := s.Memberships(ctx, domain.Identity{Subject: subject}); err != nil || len(ms) != 0 {
			t.Errorf("%s still signs in: %d memberships, error %v", subject, len(ms), err)
		}
		// The same asked of the database alone, as signing in asks it, and
		// as somebody already in the workspace.
		if n := number(t, s, "", subject, `SELECT count(*) FROM members`); n != 0 {
			t.Errorf("%s is still found by their sign-in", subject)
		}
		if n := number(t, s, tn.ws, subject, `SELECT count(app_role())`); n != 0 {
			t.Errorf("%s still has a role", subject)
		}
		if n := number(t, s, tn.ws, subject, `SELECT (SELECT count(*) FROM issues) + (SELECT count(*) FROM projects) + (SELECT count(*) FROM comments) + (SELECT count(*) FROM project_access)`); n != 0 {
			t.Errorf("%s still reads %d rows", subject, n)
		}
		if _, err := try(s, tn.ws, subject, `INSERT INTO comments (workspace_id, issue_id, author_id, body) VALUES ($1, $2, $3, 'Still here')`, tn.ws, tn.free, tn.person); code(err) != insufficientPrivilege {
			t.Errorf("%s still comments: %v", subject, err)
		}
	}
}

// A workspace is never left with nobody to run it, not even when two owners
// step down at the same moment.
func TestAWorkspaceKeepsAnOwner(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	tn := fill(t, s)
	for _, set := range []string{`role = 'member'`, `ended_at = now()`} {
		if _, err := try(s, tn.ws, tn.owner, `UPDATE members SET `+set+` WHERE id = $1`, tn.person); code(err) != restrictViolation {
			t.Errorf("the only owner, %s: %v, want a refusal", set, err)
		}
	}
	// Naming somebody is not enough: until they have signed in, nobody knows
	// that they can.
	if err := actingAs(s, tn.ws, tn.owner, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO members (workspace_id, kind, name, subject, role, all_projects) VALUES ($1, 'person', 'Named', 'mistyped', 'owner', true)`, tn.ws); err != nil {
			return fmt.Errorf("naming a second owner: %v", err)
		}
		_, err := tx.Exec(ctx, `UPDATE members SET role = 'member' WHERE id = $1`, tn.person)
		return err
	}); code(err) != restrictViolation {
		t.Errorf("an owner left the workspace to one who never signed in: %v, want a refusal", err)
	}
	second := "second:" + tn.ws
	if err := actingAs(s, tn.ws, tn.owner, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO members (workspace_id, kind, name, subject, role, all_projects) VALUES ($1, 'person', 'Second', $2, 'owner', true)`, tn.ws, second)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := actingAs(s, tn.ws, second, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE members SET signed_in_at = now() WHERE subject = $1`, second)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, set := range []string{`ended_at = now()`, `role = 'viewer'`} {
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for k, subject := range []string{tn.owner, second} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs[k] = actingAs(s, tn.ws, subject, func(tx pgx.Tx) error {
					if _, err := tx.Exec(ctx, `UPDATE members SET `+set+` WHERE subject = $1`, subject); err != nil {
						return err
					}
					// Not over yet when the other one asks.
					_, err := tx.Exec(ctx, `SELECT pg_sleep(0.3)`)
					return err
				})
			}()
		}
		wg.Wait()
		if (errs[0] == nil) == (errs[1] == nil) {
			t.Errorf("two owners at once, %s: %v and %v, want one refused", set, errs[0], errs[1])
		}
		n := 0
		for _, subject := range []string{tn.owner, second} {
			n += number(t, s, tn.ws, subject, `SELECT (coalesce(app_role(), '') = 'owner')::int`)
		}
		if n != 1 {
			t.Errorf("%s: the workspace has %d owners left", set, n)
		}
		// Whoever is left has the other back for the next round.
		for _, subject := range []string{tn.owner, second} {
			if err := actingAs(s, tn.ws, subject, func(tx pgx.Tx) error {
				_, err := tx.Exec(ctx, `UPDATE members SET ended_at = NULL WHERE ended_at IS NOT NULL AND app_role() = 'owner'`)
				return err
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// Ending a claim that ran out may be noticed by somebody who only reads. It
// is done as nobody's doing, and that is no way round their limits.
func TestTheEndOfAClaimWritesNothingElse(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	tn := fillSplit(t, s)
	if err := actingAs(s, tn.ws, tn.owner, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE issues SET status = 'in_progress' WHERE id = $1`, tn.issue); err != nil {
			return err
		}
		// Nobody's claim is on this one: a person works on it.
		if _, err := tx.Exec(ctx, `UPDATE issues SET status = 'in_progress' WHERE id = $1`, tn.other); err != nil {
			return err
		}
		// This one's time has passed; that of the one in PAY has not.
		_, err := tx.Exec(ctx, `UPDATE claims SET expires_at = now() - interval '1 minute' WHERE issue_id = $1`, tn.issue)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// What history says of it, with a status and without.
	held := fmt.Sprintf(`{"field": "holder", "old": %q, "new": null}`, tn.agent)
	moved := `{"field": "status", "old": "in_progress", "new": "ready"}`
	expiry := func(sql string, args ...any) (int64, error) {
		var n int64
		err := actingAs(s, tn.ws, tn.viewer, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SELECT set_config('app.via', 'expiry', true)`); err != nil {
				return err
			}
			tag, err := tx.Exec(ctx, sql, args...)
			if err != nil {
				return err
			}
			n = tag.RowsAffected()
			return errUndo
		})
		if errors.Is(err, errUndo) {
			err = nil
		}
		return n, err
	}
	for name, c := range map[string]struct {
		sql  string
		args []any
	}{
		"end the claim":                        {`DELETE FROM claims WHERE issue_id = $1`, []any{tn.issue}},
		"return it to Ready":                   {`UPDATE issues SET status = 'ready', version = version + 1, updated_at = now(), status_changed_at = now() WHERE id = $1`, []any{tn.issue}},
		"say so in history":                    {`INSERT INTO events (workspace_id, issue_id, actor_id, kind, changes) VALUES ($1, $2, $3, 'expired', $4)`, []any{tn.ws, tn.issue, tn.agent, "[" + moved + "," + held + "]"}},
		"say it of an issue that had moved on": {`INSERT INTO events (workspace_id, issue_id, actor_id, kind, changes) VALUES ($1, $2, $3, 'expired', $4)`, []any{tn.ws, tn.issue, tn.agent, "[" + held + "]"}},
	} {
		if n, err := expiry(c.sql, c.args...); err != nil || n != 1 {
			t.Errorf("%s: %d rows, error %v, want it to work", name, n, err)
		}
	}
	for name, c := range map[string]struct {
		sql  string
		args []any
	}{
		"move it to Done":             {`UPDATE issues SET status = 'done' WHERE id = $1`, []any{tn.issue}},
		"change its title with it":    {`UPDATE issues SET status = 'ready', version = version + 1, title = 'Changed' WHERE id = $1`, []any{tn.issue}},
		"move it by two versions":     {`UPDATE issues SET status = 'ready', version = version + 2 WHERE id = $1`, []any{tn.issue}},
		"move an issue that is Ready": {`UPDATE issues SET status = 'ready', version = version + 1 WHERE id = $1`, []any{tn.free}},
		"move a person's issue":       {`UPDATE issues SET status = 'ready', version = version + 1 WHERE id = $1`, []any{tn.other}},
		"say it of a person's issue":  {`INSERT INTO events (workspace_id, issue_id, actor_id, kind, changes) VALUES ($1, $2, $3, 'expired', $4)`, []any{tn.ws, tn.other, tn.agent, "[" + held + "]"}},
		"say it in a person's name":   {`INSERT INTO events (workspace_id, issue_id, actor_id, kind, changes) VALUES ($1, $2, $3, 'expired', $4)`, []any{tn.ws, tn.issue, tn.person, "[" + strings.Replace(held, tn.agent, tn.person, 1) + "]"}},
		"say it of another agent":     {`INSERT INTO events (workspace_id, issue_id, actor_id, kind, changes) VALUES ($1, $2, $3, 'expired', $4)`, []any{tn.ws, tn.issue, tn.spare, "[" + held + "]"}},
		"say something else with it":  {`INSERT INTO events (workspace_id, issue_id, actor_id, kind, changes) VALUES ($1, $2, $3, 'expired', $4)`, []any{tn.ws, tn.issue, tn.agent, "[" + held + `,{"field": "title", "old": "a", "new": "b"}]`}},
		"say nothing with it":         {`INSERT INTO events (workspace_id, issue_id, actor_id, kind) VALUES ($1, $2, $3, 'expired')`, []any{tn.ws, tn.issue, tn.agent}},
		"extend the claim":            {`UPDATE claims SET expires_at = now() + interval '1 day' WHERE issue_id = $1`, []any{tn.issue}},
		"give a claim":                {`INSERT INTO claims (workspace_id, issue_id, agent_id, expires_at) VALUES ($1, $2, $3, now())`, []any{tn.ws, tn.free, tn.ids[tn.builder]}},
		"write other history":         {`INSERT INTO events (workspace_id, issue_id, actor_id, kind) VALUES ($1, $2, $3, 'changed')`, []any{tn.ws, tn.issue, tn.person}},
		"comment":                     {`INSERT INTO comments (workspace_id, issue_id, author_id, body) VALUES ($1, $2, $3, 'Hello')`, []any{tn.ws, tn.issue, tn.person}},
		"take a blocker away":         {`DELETE FROM blockers WHERE issue_id = $1`, []any{tn.issue}},
		"make themselves an owner":    {`UPDATE members SET role = 'owner', all_projects = true WHERE id = $1`, []any{tn.ids[tn.viewer]}},
		"open a project":              {`INSERT INTO project_access (workspace_id, member_id, project_id) VALUES ($1, $2, $3)`, []any{tn.ws, tn.ids[tn.viewer], tn.project}},
		"rename the workspace":        {`UPDATE workspaces SET name = 'Changed' WHERE id = $1`, []any{tn.ws}},
	} {
		if _, err := expiry(c.sql, c.args...); code(err) != insufficientPrivilege {
			t.Errorf("%s: %v, want a refusal", name, err)
		}
	}
	// A claim whose time has not passed stays, and so does one that waits
	// for a person's answer. Nor is the issue moved or its history written
	// for one of those, or for one that is gone.
	for _, before := range []string{`UPDATE claims SET expires_at = now() + interval '1 minute' WHERE issue_id = $1`, `UPDATE claims SET paused = true WHERE issue_id = $1`, `DELETE FROM claims WHERE issue_id = $1`} {
		for what, c := range map[string]struct {
			sql  string
			args []any
		}{
			"the claim was ended":  {`DELETE FROM claims WHERE issue_id = $1`, []any{tn.issue}},
			"the issue was moved":  {`UPDATE issues SET status = 'ready', version = version + 1 WHERE id = $1`, []any{tn.issue}},
			"history was given it": {`INSERT INTO events (workspace_id, issue_id, actor_id, kind, changes) VALUES ($1, $2, $3, 'expired', $4)`, []any{tn.ws, tn.issue, tn.agent, "[" + held + "]"}},
		} {
			if strings.HasPrefix(before, "DELETE") && strings.HasPrefix(c.sql, "DELETE") {
				continue // there is nothing left to refuse
			}
			err := actingAs(s, tn.ws, tn.owner, func(tx pgx.Tx) error {
				if _, err := tx.Exec(ctx, before, tn.issue); err != nil {
					return fmt.Errorf("%s: %v", before, err)
				}
				if _, err := tx.Exec(ctx, `SELECT set_config('app.via', 'expiry', true)`); err != nil {
					return err
				}
				_, err := tx.Exec(ctx, c.sql, c.args...)
				return err
			})
			if code(err) != insufficientPrivilege {
				t.Errorf("after %q %s as if it had run out: %v", before, what, err)
			}
		}
	}
	// And it opens no project to the viewer who noticed.
	if n, err := expiry(`SELECT 1 FROM issues WHERE id = $1`, tn.secret); n != 0 || err != nil {
		t.Errorf("a viewer read an issue of a hidden project that way: %d rows, error %v", n, err)
	}
	if n, err := expiry(`DELETE FROM claims WHERE issue_id = $1`, tn.secret); n != 0 || err != nil {
		t.Errorf("a viewer ended a claim in a hidden project: %d rows, error %v", n, err)
	}
}

// The database's third check of an approval: the approver's role, that their
// access stands, and that they open every project the change is in.
func TestAnApprovalNeedsSomebodyWhoOpensTheProject(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	tn := fillSplit(t, s)
	everywhere := "rls-spare:" + tn.ws // an agent that opens both projects
	var gone string
	if err := actingAs(s, tn.ws, tn.owner, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `INSERT INTO members (workspace_id, kind, name, role, all_projects, ended_at) VALUES ($1, 'person', 'Gone', 'approver', true, now()) RETURNING id::text`, tn.ws).Scan(&gone)
	}); err != nil {
		t.Fatal(err)
	}
	approved := func(approver, sql string, args ...any) error {
		err := actingAs(s, tn.ws, everywhere, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SELECT set_config('app.approver_id', $1, true)`, approver); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, sql, args...); err != nil {
				return err
			}
			return errUndo
		})
		if errors.Is(err, errUndo) {
			return nil
		}
		return err
	}
	inCHK, inPAY := tn.free, tn.secret
	writes := map[string]func(approver, issue, project string) error{
		"edit an issue": func(by, issue, _ string) error {
			return approved(by, `UPDATE issues SET priority = 'low' WHERE id = $1`, issue)
		},
		"write an issue": func(by, _, project string) error {
			return approved(by, `INSERT INTO issues (workspace_id, project_id, number, title, status) VALUES ($1, $2, 62, 'New', 'backlog')`, tn.ws, project)
		},
		"record it": func(by, issue, _ string) error {
			return approved(by, `INSERT INTO events (workspace_id, issue_id, actor_id, kind, approver_id, proposal_id) VALUES ($1, $2, $3, 'changed', $4, 'chg_split')`, tn.ws, issue, tn.spare, by)
		},
	}
	limited := tn.ids[tn.approver]
	for name, write := range writes {
		for _, c := range []struct {
			who, by, issue, project string
			may                     bool
		}{
			{"an owner, in CHK", tn.person, inCHK, tn.project, true},
			{"an owner, in PAY", tn.person, inPAY, tn.pay, true},
			{"an approver who opens CHK, in CHK", limited, inCHK, tn.project, true},
			{"an approver who opens CHK, in PAY", limited, inPAY, tn.pay, false},
			{"a member", tn.plain, inCHK, tn.project, false},
			{"a viewer", tn.ids[tn.viewer], inCHK, tn.project, false},
			{"an approver whose access ended", gone, inCHK, tn.project, false},
			{"the agent itself", tn.spare, inCHK, tn.project, false},
		} {
			err := write(c.by, c.issue, c.project)
			if c.may && err != nil {
				t.Errorf("%s approved by %s: %v", name, c.who, err)
			}
			if !c.may && code(err) != insufficientPrivilege {
				t.Errorf("%s approved by %s: %v, want a refusal", name, c.who, err)
			}
		}
	}
	// A link from CHK to PAY is in both.
	link := `INSERT INTO blockers (workspace_id, issue_id, blocked_by_id) VALUES ($1, $2, $3)`
	if err := approved(tn.person, link, tn.ws, inCHK, inPAY); err != nil {
		t.Errorf("a link between projects approved by an owner: %v", err)
	}
	for _, pair := range [][2]string{{inCHK, inPAY}, {inPAY, inCHK}} {
		if err := approved(limited, link, tn.ws, pair[0], pair[1]); code(err) != insufficientPrivilege {
			t.Errorf("a link between projects approved by somebody who opens one: %v, want a refusal", err)
		}
	}
}

// The gate's report judges an approval by the role the approver had when
// they gave it, not by the one they have today.
func TestTheGateReportRemembersWhoCouldApprove(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	tn := fill(t, s)
	set := func(role string, old any) {
		t.Helper()
		if err := actingAs(s, tn.ws, tn.owner, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `INSERT INTO member_events (workspace_id, member_id, actor_id, kind, changes, created_at)
				VALUES ($1, $2, $3, 'changed', jsonb_build_array(jsonb_build_object('field', 'role', 'old', $4::text, 'new', $5::text)), clock_timestamp())`, tn.ws, tn.plain, tn.person, old, role); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `UPDATE members SET role = $2 WHERE id = $1`, tn.plain, role)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	approve := func(proposal string) error {
		return actingAs(s, tn.ws, tn.agentSubject, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO events (workspace_id, issue_id, actor_id, kind, approver_id, proposal_id, created_at) VALUES ($1, $2, $3, 'changed', $4, $5, clock_timestamp())`,
				tn.ws, tn.other, tn.agent, tn.plain, proposal)
			return err
		})
	}
	set("approver", "member")
	if err := approve("chg_while_approver"); err != nil {
		t.Fatal(err)
	}
	set("viewer", "approver")
	if err := approve("chg_after"); code(err) != insufficientPrivilege {
		t.Errorf("somebody who no longer approves did: %v", err)
	}
	got, unapproved := 0, []string{}
	err := actingAs(s, tn.ws, tn.owner, func(tx pgx.Tx) error {
		r, err := (&txStore{ctx: ctx, tx: tx, ws: tn.ws}).GateReport()
		got, unapproved = r.Approved, r.Unapproved
		return err
	})
	if err != nil || got != 1 || len(unapproved) != 0 {
		t.Errorf("an approval by somebody who later lost the right: %d approved, unapproved %v, error %v", got, unapproved, err)
	}
}

// Two rules the store itself keeps about what it says of a hidden project.
func TestTheStoreSaysNothingOfAHiddenProject(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	tn := fillSplit(t, s)
	err := actingAs(s, tn.ws, tn.builder, func(tx pgx.Tx) error {
		st := &txStore{ctx: ctx, tx: tx, ws: tn.ws}
		// acme/payroll#7 is on PAY-1.
		linked, err := st.LinkPullRequest(tn.free, domain.PullRequest{Repository: "acme/payroll", Number: 7, State: "open"}, time.Time{})
		if err != nil || linked {
			t.Errorf("a pull request linked in a hidden project: linked %v, error %v, want a plain no", linked, err)
		}
		members, err := st.Members()
		if err != nil {
			return err
		}
		for _, m := range members {
			if slices.Contains(m.Projects, "PAY") {
				t.Errorf("an agent that opens CHK is told %s opens PAY", m.Name)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A database that has had people in it since before there were roles: nobody
// loses anything, and each workspace has one owner.
func TestThePeopleFromBeforeRolesKeepWhatTheyHad(t *testing.T) {
	ctx, admin := loginTest(t, "zentik_before_roles_unused")
	name := "zentik_before_" + madePassword(t)[:12]
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, `DROP DATABASE `+name+` WITH (FORCE)`); err != nil {
			t.Error(err)
		}
	})
	address, err := url.Parse(testdb.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	address.Path = "/" + name
	conn, err := pgx.Connect(ctx, address.String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(names)
	if _, err := conn.Exec(ctx, `CREATE TABLE schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if name >= "migrations/0004" {
			break
		}
		sql, err := migrations.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := conn.Exec(ctx, `INSERT INTO schema_migrations (name) VALUES ($1)`, name); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := conn.Exec(ctx, `
		INSERT INTO workspaces (id, slug, name) VALUES ('00000000-0000-4000-8000-000000000001', 'one', 'One'), ('00000000-0000-4000-8000-000000000002', 'two', 'Two'), ('00000000-0000-4000-8000-000000000003', 'six', 'Six');
		INSERT INTO members (workspace_id, kind, name, subject, approver, created_at) VALUES
			('00000000-0000-4000-8000-000000000001', 'person', E'Ma\x1b[2Jker', 'maker', true, '2026-12-01'),
			('00000000-0000-4000-8000-000000000001', 'person', 'Early', 'early', false, '2026-11-01'),
			('00000000-0000-4000-8000-000000000001', 'person', 'Named', 'named', true, '2026-12-02'),
			('00000000-0000-4000-8000-000000000001', 'person', 'Unsigned', NULL, false, '2026-12-03'),
			('00000000-0000-4000-8000-000000000001', 'agent', 'builder', 'builder', false, '2026-12-04'),
			('00000000-0000-4000-8000-000000000003', 'person', 'Imported', NULL, false, '2026-12-05'),
			('00000000-0000-4000-8000-000000000002', 'person', 'Alone', 'alone', false, '2026-12-05');`); err != nil {
		t.Fatal(err)
	}
	var said []string
	if applied, err := Migrate(ctx, address.String(), func(line string) { said = append(said, line) }); err != nil || !slices.Contains(applied, "migrations/0004_roles_and_access.sql") {
		t.Fatalf("applied %v, error %v", applied, err)
	}
	rows, err := conn.Query(ctx, `SELECT name || ': ' || coalesce(role, 'none') || CASE WHEN approver THEN ', approves' ELSE '' END || CASE WHEN all_projects THEN ', opens all' ELSE '' END FROM members ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Alone: owner, approves, opens all", "builder: none, opens all", "Early: member, opens all", "Imported: member, opens all", "Ma\x1b[2Jker: owner, approves, opens all", "Named: approver, approves, opens all", "Unsigned: member, opens all"}
	sort.Strings(got)
	sort.Strings(want)
	if !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	// Whoever runs it reads who the owners are, and where there is none.
	if want := []string{`workspace one: its owner is "Ma\u001b[2Jker"`, "workspace six: no owner, because nobody in it can sign in", `workspace two: its owner is "Alone"`}; !slices.Equal(said, want) {
		t.Errorf("said %q\nwant %q", said, want)
	}
	// Everybody who could sign in is taken to have done so.
	var signedIn string
	if err := conn.QueryRow(ctx, `SELECT string_agg(name, ' ' ORDER BY name) FROM members WHERE signed_in_at IS NOT NULL`).Scan(&signedIn); err != nil || signedIn != "Alone Early Ma\x1b[2Jker Named" {
		t.Errorf("signed in: %q, error %v", signedIn, err)
	}
	var forced bool
	if err := conn.QueryRow(ctx, `SELECT bool_and(relforcerowsecurity) FROM pg_class WHERE relname IN ('members', 'workspaces')`).Scan(&forced); err != nil || !forced {
		t.Errorf("row-level security on members is not forced again: %v, error %v", forced, err)
	}
}

// The words 'links' and 'access' open something so that a question can be
// answered. A transaction that carried one would write nothing with it, and
// 'links' would show it no more than issues and what blocks them.
func TestAskingWritesNothing(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	tn := fillSplit(t, s)
	as := func(via string, fn func(pgx.Tx) error) error {
		return actingAs(s, tn.ws, tn.owner, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SELECT set_config('app.via', $1, true)`, via); err != nil {
				return err
			}
			return fn(tx)
		})
	}
	for _, via := range []string{"links", "access"} {
		for name, c := range map[string]struct {
			sql  string
			args []any
		}{
			"workspaces":        {`UPDATE workspaces SET name = 'x' WHERE id = $1`, []any{tn.ws}},
			"members":           {`UPDATE members SET name = 'x' WHERE id = $1`, []any{tn.plain}},
			"projects":          {`UPDATE projects SET name = 'x' WHERE id = $1`, []any{tn.project}},
			"project_access":    {`INSERT INTO project_access (workspace_id, member_id, project_id) VALUES ($1, $2, $3)`, []any{tn.ws, tn.spare, tn.project}},
			"member_events":     {`INSERT INTO member_events (workspace_id, member_id, actor_id, kind) VALUES ($1, $2, $3, 'changed')`, []any{tn.ws, tn.plain, tn.person}},
			"issues":            {`UPDATE issues SET title = 'x' WHERE id = $1`, []any{tn.issue}},
			"blockers":          {`INSERT INTO blockers (workspace_id, issue_id, blocked_by_id) VALUES ($1, $2, $3)`, []any{tn.ws, tn.free, tn.issue}},
			"claims":            {`UPDATE claims SET paused = true WHERE issue_id = $1`, []any{tn.issue}},
			"comments":          {`INSERT INTO comments (workspace_id, issue_id, author_id, body) VALUES ($1, $2, $3, 'x')`, []any{tn.ws, tn.free, tn.person}},
			"events":            {`INSERT INTO events (workspace_id, issue_id, actor_id, kind) VALUES ($1, $2, $3, 'changed')`, []any{tn.ws, tn.free, tn.person}},
			"pull_requests":     {`UPDATE pull_requests SET state = 'closed' WHERE issue_id = $1`, []any{tn.issue}},
			"github_deliveries": {`INSERT INTO github_deliveries (workspace_id, delivery_id) VALUES ($1, 'x')`, []any{tn.ws}},
		} {
			// An owner may do each of these but the last, so what refuses it
			// is the word alone.
			if err := as(via, func(tx pgx.Tx) error {
				_, err := tx.Exec(ctx, c.sql, c.args...)
				return err
			}); code(err) != insufficientPrivilege || !strings.Contains(err.Error(), "only questions are asked this way") {
				t.Errorf("%s was written under %q: %v, want a refusal", name, via, err)
			}
		}
	}
	for table, c := range map[string]struct{ column, id string }{
		"projects": {"id", tn.pay}, "project_access": {"project_id", tn.pay}, "claims": {"issue_id", tn.secret},
		"comments": {"issue_id", tn.secret}, "events": {"issue_id", tn.secret}, "pull_requests": {"issue_id", tn.secret},
	} {
		n := -1
		if err := actingAs(s, tn.ws, tn.viewer, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SELECT set_config('app.via', 'links', true)`); err != nil {
				return err
			}
			return tx.QueryRow(ctx, `SELECT count(*) FROM `+table+` WHERE `+c.column+` = $1`, c.id).Scan(&n)
		}); err != nil || n != 0 {
			t.Errorf("under 'links' a viewer read %d rows of %s that are hidden, error %v", n, table, err)
		}
	}
}
