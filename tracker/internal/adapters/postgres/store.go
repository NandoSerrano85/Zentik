package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
	"github.com/NandoSerrano85/Zentik/tracker/internal/ports"
)

// AppRole is the role every statement runs as. It cannot bypass row-level
// security and cannot delete an issue.
const AppRole = "zentik_app"

type Store struct {
	pool *pgxpool.Pool
	// LockWait is the longest one statement waits for a lock another
	// transaction holds, and StatementTime the longest one statement runs.
	// Past either the transaction is given up and nothing is written, so a
	// stuck request cannot hold others behind it without end. Set them
	// before the store is used.
	LockWait      time.Duration
	StatementTime time.Duration
}

const (
	defaultLockWait      = 5 * time.Second
	defaultStatementTime = 30 * time.Second
)

// Open connects and makes sure every connection runs as AppRole. It refuses
// to start on a role that could see past row-level security.
func Open(ctx context.Context, databaseURL string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, errors.New("the database address could not be read")
	}
	cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		if _, err := conn.Exec(ctx, "SET ROLE "+AppRole); err != nil {
			return fmt.Errorf("switch to role %s (run the migrations first, and let the login role use it): %w", AppRole, err)
		}
		var user string
		var super, bypass bool
		err := conn.QueryRow(ctx, `SELECT current_user, rolsuper, rolbypassrls FROM pg_roles WHERE rolname = current_user`).Scan(&user, &super, &bypass)
		if err != nil {
			return err
		}
		if user != AppRole || super || bypass {
			return fmt.Errorf("role %s can bypass row-level security; refusing to serve", user)
		}
		return nil
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &Store{pool: pool}, nil
}

// LoginRole describes the role the server signed in to the database with,
// before it switched to AppRole. SET ROLE can be undone by RESET ROLE, so a
// statement that got past the server's own queries would act as this role.
// Every statement the server sends is parameterised; this is the layer
// behind that.
type LoginRole struct {
	Name string
	// Rights says in words what the login can do beyond switching to
	// AppRole; "" when that is all it can do. See ownRights.
	Rights string
}

// Privileged says in words why the login role can do more than AppRole, or
// returns "" when it cannot.
func (l LoginRole) Privileged() string {
	if l.Rights == "" {
		return ""
	}
	return fmt.Sprintf("the database login %q %s", l.Name, l.Rights)
}

func (s *Store) LoginRole(ctx context.Context) (LoginRole, error) {
	var l LoginRole
	if err := s.pool.QueryRow(ctx, `SELECT session_user::text`).Scan(&l.Name); err != nil {
		return l, err
	}
	var err error
	l.Rights, err = ownRights(ctx, s.pool, l.Name)
	return l, err
}

func (s *Store) Close() { s.pool.Close() }

func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

// scope names the workspace and subject for the rest of the transaction.
// Row-level security reads them back.
func (s *Store) scope(ctx context.Context, tx pgx.Tx, workspaceID, subject string) error {
	_, err := tx.Exec(ctx, scopeSQL, s.scopeArgs(workspaceID, subject)...)
	return err
}

// Everything the database's rules read is always set here, and all but the
// first two to nothing, so that nothing a pooled connection carried is read.
// Whatever names a source, or shows a link or a passkey, does it after.
const scopeSQL = `SELECT set_config('app.workspace_id', $1, true), set_config('app.subject', $2, true),
	set_config('lock_timeout', $3, true), set_config('statement_timeout', $4, true), set_config('app.via', '', true), set_config('app.now', '', true),
	set_config('app.link', '', true), set_config('app.credential', '', true), set_config('app.session', '', true), set_config('app.slug', '', true)`

func (s *Store) scopeArgs(workspaceID, subject string) []any {
	ms := func(d, otherwise time.Duration) string {
		if d <= 0 {
			d = otherwise
		}
		return strconv.FormatInt(max(d.Milliseconds(), 1), 10)
	}
	return []any{workspaceID, subject, ms(s.LockWait, defaultLockWait), ms(s.StatementTime, defaultStatementTime)}
}

func (s *Store) Memberships(ctx context.Context, id domain.Identity) ([]ports.Membership, error) {
	var out []ports.Membership
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.scope(ctx, tx, "", id.Subject); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			SELECT w.id, w.slug, w.name, m.id, m.kind, m.name, coalesce(m.role, ''), m.all_projects, m.signed_in_at IS NOT NULL
			FROM members m JOIN workspaces w ON w.id = m.workspace_id
			WHERE m.subject = $1 AND m.ended_at IS NULL AND (m.subject NOT LIKE 'passkey:%' OR m.signs_in_from < $2)
			ORDER BY w.created_at, w.slug`, id.Subject, id.Session)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var m ports.Membership
			if err := rows.Scan(&m.Workspace.ID, &m.Workspace.Slug, &m.Workspace.Name, &m.Member.ID, &m.Member.Kind, &m.Member.Name, &m.Member.Role, &m.Member.AllProjects, &m.Member.SignedIn); err != nil {
				return err
			}
			m.Member.WorkspaceID, m.Member.Subject = m.Workspace.ID, id.Subject
			out = append(out, m)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) NewerThan(ctx context.Context, id domain.Identity, slug string) (bool, error) {
	var newer bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.scope(ctx, tx, "", id.Subject); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM members m JOIN workspaces w ON w.id = m.workspace_id
			               WHERE w.slug = $1 AND m.subject = $2 AND m.ended_at IS NULL AND m.subject LIKE 'passkey:%' AND m.signs_in_from >= $3)`,
			slug, id.Subject, id.Session).Scan(&newer)
	})
	return newer, err
}

func (s *Store) CreateWorkspace(ctx context.Context, ws domain.Workspace, first domain.Member, also func(ports.Tx, domain.Member) error) (domain.Member, error) {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.scope(ctx, tx, ws.ID, first.Subject); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $2, $3)`, ws.ID, ws.Slug, ws.Name); err != nil {
			if isUnique(err) {
				return domain.Conflictf("slug", "That address is taken. Choose another.")
			}
			return err
		}
		t := &txStore{ctx: ctx, tx: tx, ws: ws.ID}
		var err error
		if first, err = t.InsertMember(first); err != nil {
			return err
		}
		if err := t.InsertAccessEvent(domain.AccessEvent{MemberID: first.ID, ActorID: first.ID, Kind: domain.AccessAdded, Changes: first.AccessGiven(), At: first.AddedAt}); err != nil || also == nil {
			return err
		}
		return translate(also(t, first))
	})
	return first, err
}

func (s *Store) InWorkspace(ctx context.Context, workspaceID, subject string, fn func(ports.Tx) error) error {
	return s.InWorkspaceApproved(ctx, workspaceID, subject, "", fn)
}

// InWorkspaceApproved also names the person who approved an agent's change.
// Like the workspace, the name lasts for this transaction only. The
// database refuses a risky write by an agent when it is missing, or when it
// is not a person who may approve.
func (s *Store) InWorkspaceApproved(ctx context.Context, workspaceID, subject, approverID string, fn func(ports.Tx) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.scope(ctx, tx, workspaceID, subject); err != nil {
			return err
		}
		// Always set, so that nothing a pooled connection carried is read.
		if _, err := tx.Exec(ctx, `SELECT set_config('app.approver_id', $1, true)`, approverID); err != nil {
			return err
		}
		return translate(fn(&txStore{ctx: ctx, tx: tx, ws: workspaceID}))
	})
}

// InWorkspaceFromGitHub names GitHub as the source of everything the
// transaction writes, and no subject. The database then refuses any write
// but the few a delivery may make.
func (s *Store) InWorkspaceFromGitHub(ctx context.Context, workspaceID string, fn func(ports.Tx) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.scope(ctx, tx, workspaceID, ""); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `SELECT set_config('app.approver_id', '', true), set_config('app.via', 'github', true)`); err != nil {
			return err
		}
		return translate(fn(&txStore{ctx: ctx, tx: tx, ws: workspaceID}))
	})
}

// translate turns the database's own refusals into ones the API can report.
// Those about permission are reached only when somebody's access changed
// between the check the application makes and the write. The write did not
// happen.
func translate(err error) error {
	var pg *pgconn.PgError
	// 55P03: waited too long for a lock. 57014: ran too long. 40P01: chosen
	// to end a deadlock. In each the transaction is rolled back whole.
	if errors.As(err, &pg) && (pg.Code == "55P03" || pg.Code == "57014" || pg.Code == "40P01") {
		return domain.Busyf("Someone else is changing this at the same moment. Nothing was written. Try again.")
	}
	if errors.As(err, &pg) && pg.Code == "42501" && strings.Contains(pg.Message, "approver") {
		return domain.Forbiddenf("That change needs a person's approval, and none is on record. Nothing was written.")
	}
	if errors.As(err, &pg) && pg.Code == "42501" && strings.HasPrefix(pg.Message, "a member cannot be made") {
		return domain.Conflictf("sign_in", "They have signed in meanwhile, so their sign-in identifier can no longer be changed. Nothing was written.")
	}
	// The second is what a row outside somebody's projects is refused with.
	if errors.As(err, &pg) && pg.Code == "42501" &&
		(strings.HasPrefix(pg.Message, "only ") || strings.Contains(pg.Message, "row-level security policy")) {
		return domain.Forbiddenf("Your access does not allow that. Nothing was written.")
	}
	if errors.As(err, &pg) && pg.Code == "23001" && strings.Contains(pg.Message, "owner") {
		return domain.Conflictf("role", "A workspace keeps at least one owner who has signed in. Make somebody else an owner, and have them open Zentik once, first.")
	}
	return err
}

// txStore is one transaction inside one workspace. Every statement names the
// workspace itself; row-level security is the second check, not the only one.
type txStore struct {
	ctx context.Context
	tx  pgx.Tx
	ws  string
}

func isUnique(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

func (t *txStore) Members() ([]domain.Member, error) {
	rows, err := t.tx.Query(t.ctx, `
		SELECT m.id, m.kind, m.name, coalesce(m.subject, ''), coalesce(m.role, ''), m.all_projects, m.ended_at, m.created_at, m.version, m.signed_in_at IS NOT NULL,
		       coalesce((SELECT array_agg(p.key ORDER BY p.key) FROM project_access a JOIN projects p ON p.id = a.project_id
		                 WHERE a.workspace_id = $1 AND a.member_id = m.id), '{}'),
		       CASE WHEN m.subject IS NULL THEN '' WHEN m.subject NOT LIKE 'passkey:%' THEN 'provider' WHEN l.number IS NOT NULL THEN 'link' ELSE 'passkey' END,
		       CASE WHEN m.ended_at IS NULL AND l.number >= m.signs_in_from THEN l.expires_at END
		FROM members m LEFT JOIN sign_in_links l ON l.workspace_id = $1 AND l.member_id = m.id AND l.used_at IS NULL AND m.subject = 'passkey:' || l.account_id
		WHERE m.workspace_id = $1 ORDER BY m.kind DESC, lower(m.name)`, t.ws)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Member{}
	for rows.Next() {
		m := domain.Member{WorkspaceID: t.ws}
		if err := rows.Scan(&m.ID, &m.Kind, &m.Name, &m.Subject, &m.Role, &m.AllProjects, &m.EndedAt, &m.AddedAt, &m.Version, &m.SignedIn, &m.Projects, &m.SignsIn, &m.LinkUntil); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (t *txStore) InsertMember(m domain.Member) (domain.Member, error) {
	var subject any
	if m.Subject != "" {
		subject = m.Subject
	}
	err := t.tx.QueryRow(t.ctx, `INSERT INTO members (workspace_id, kind, name, subject, role, all_projects, created_at, signed_in_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, CASE WHEN $8 THEN $7::timestamptz END) RETURNING id, version`,
		t.ws, m.Kind, m.Name, subject, nullable(string(m.Role)), m.AllProjects, m.AddedAt, m.SignedIn).Scan(&m.ID, &m.Version)
	if err != nil {
		return m, memberTaken(err)
	}
	m.WorkspaceID = t.ws
	return m, t.setProjects(m)
}

// memberTaken says which of a member's two names somebody already has.
func memberTaken(err error) error {
	if !isUnique(err) {
		return err
	}
	var pg *pgconn.PgError
	errors.As(err, &pg)
	switch pg.ConstraintName {
	case "members_name_once":
		return domain.Conflictf("name", "Someone in this workspace already has that name. Choose another, or give them their access back if it ended.")
	case "agents_in_one_workspace":
		return domain.Conflictf("sign_in", "An agent already has that sign-in, and an agent works in one workspace. Give this agent a sign-in of its own.")
	}
	return domain.Conflictf("sign_in", "Someone in this workspace already has that sign-in identifier. Check it, or give them their access back if it ended.")
}

// setProjects makes the stored projects of a member the ones on m.
func (t *txStore) setProjects(m domain.Member) error {
	keys := m.Projects
	if m.AllProjects || keys == nil {
		keys = []string{}
	}
	if _, err := t.tx.Exec(t.ctx, `
		DELETE FROM project_access a USING projects p
		WHERE a.workspace_id = $1 AND a.member_id = $2 AND p.id = a.project_id AND p.key <> ALL ($3)`, t.ws, m.ID, keys); err != nil {
		return err
	}
	_, err := t.tx.Exec(t.ctx, `
		INSERT INTO project_access (workspace_id, member_id, project_id)
		SELECT $1, $2, id FROM projects WHERE workspace_id = $1 AND key = ANY ($3) ON CONFLICT DO NOTHING`, t.ws, m.ID, keys)
	return err
}

func (t *txStore) LockWorkspace() error {
	_, err := t.tx.Exec(t.ctx, `SELECT 1 FROM workspaces WHERE id = $1 FOR NO KEY UPDATE`, t.ws)
	return translate(err)
}

func (t *txStore) LockMember(id string) error {
	_, err := t.tx.Exec(t.ctx, `SELECT 1 FROM members WHERE workspace_id = $1 AND id = $2 FOR NO KEY UPDATE`, t.ws, id)
	return translate(err)
}

const standing = `SELECT 1 FROM members WHERE workspace_id = $1 AND id = $2 AND ended_at IS NULL`

func (t *txStore) IsHere(id string) (bool, error) {
	tag, err := t.tx.Exec(t.ctx, standing, t.ws, id)
	return err == nil && tag.RowsAffected() == 1, translate(err)
}

// StandsStill takes the lock an owner takes, not a shared one. Shared locks
// let each other past somebody who waits, so that an agent with requests
// always under way could hold off the owner who is ending its access.
func (t *txStore) StandsStill(id string) (bool, error) {
	tag, err := t.tx.Exec(t.ctx, standing+` FOR NO KEY UPDATE`, t.ws, id)
	return err == nil && tag.RowsAffected() == 1, translate(err)
}

func (t *txStore) HasWritten(id string) (bool, error) {
	var found bool
	err := t.tx.QueryRow(t.ctx, `SELECT has_written($1)`, id).Scan(&found)
	return found, translate(err)
}

func (t *txStore) SignIn(m domain.Member, now time.Time) (bool, error) {
	tag, err := t.tx.Exec(t.ctx, `UPDATE members SET signed_in_at = $4 WHERE workspace_id = $1 AND id = $2 AND subject = $3 AND ended_at IS NULL AND signed_in_at IS NULL`,
		t.ws, m.ID, m.Subject, now)
	return err == nil && tag.RowsAffected() == 1, translate(err)
}

// UpdateAccess writes the member's own row last: an owner may be giving up
// that role with it, and the database lets only an owner write the rest.
func (t *txStore) UpdateAccess(m domain.Member) error {
	if err := t.setProjects(m); err != nil {
		return err
	}
	tag, err := t.tx.Exec(t.ctx, `UPDATE members SET role = $3, all_projects = $4, ended_at = $5, version = $6, subject = $7 WHERE workspace_id = $1 AND id = $2 AND version = $6 - 1`,
		t.ws, m.ID, nullable(string(m.Role)), m.AllProjects, m.EndedAt, m.Version, nullable(m.Subject))
	if err != nil {
		return memberTaken(err)
	}
	if tag.RowsAffected() != 1 {
		return &domain.Error{Kind: domain.Stale, Message: m.Name + "'s access changed at the same moment. Nothing was saved. Check it as it is now and try again."}
	}
	return nil
}

func (t *txStore) InsertAccessEvent(e domain.AccessEvent) error {
	changes, err := json.Marshal(e.Changes)
	if err != nil {
		return err
	}
	_, err = t.tx.Exec(t.ctx, `INSERT INTO member_events (workspace_id, member_id, actor_id, kind, changes, created_at) VALUES ($1, $2, $3, $4, $5, $6)`,
		t.ws, e.MemberID, e.ActorID, e.Kind, changes, e.At)
	return err
}

// AccessEvents numbers a member's own changes from 1. The table's ids are
// counted over every workspace, and would tell how busy the others are.
func (t *txStore) AccessEvents(memberID string, before, limit int) ([]domain.AccessEvent, error) {
	rows, err := t.tx.Query(t.ctx, `
		SELECT n, member_id, actor_id, kind, changes, created_at
		FROM (SELECT *, row_number() OVER (ORDER BY id) AS n FROM member_events WHERE workspace_id = $1 AND member_id = $2) e
		WHERE $3 = 0 OR n < $3 ORDER BY n DESC LIMIT $4`, t.ws, memberID, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.AccessEvent{}
	for rows.Next() {
		var e domain.AccessEvent
		var changes []byte
		if err := rows.Scan(&e.Number, &e.MemberID, &e.ActorID, &e.Kind, &changes, &e.At); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(changes, &e.Changes); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (t *txStore) Projects() ([]domain.Project, error) {
	return t.projects(`SELECT id, key, name, coalesce(repository, '') FROM projects WHERE workspace_id = $1 ORDER BY created_at, key`, t.ws)
}

func (t *txStore) ProjectsLinkedTo(repository string) ([]domain.Project, error) {
	return t.projects(`SELECT id, key, name, coalesce(repository, '') FROM projects WHERE workspace_id = $1 AND repository = $2 ORDER BY created_at, key`, t.ws, repository)
}

func (t *txStore) SetProjectRepository(projectID, repository string) error {
	_, err := t.tx.Exec(t.ctx, `UPDATE projects SET repository = $3 WHERE workspace_id = $1 AND id = $2`, t.ws, projectID, nullable(repository))
	return translate(err)
}

func (t *txStore) projects(sql string, args ...any) ([]domain.Project, error) {
	rows, err := t.tx.Query(t.ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Project{}
	for rows.Next() {
		p := domain.Project{WorkspaceID: t.ws}
		if err := rows.Scan(&p.ID, &p.Key, &p.Name, &p.Repository); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (t *txStore) ProjectByKey(key string) (domain.Project, error) {
	p := domain.Project{WorkspaceID: t.ws}
	err := t.tx.QueryRow(t.ctx, `SELECT id, key, name, coalesce(repository, '') FROM projects WHERE workspace_id = $1 AND key = $2`, t.ws, key).Scan(&p.ID, &p.Key, &p.Name, &p.Repository)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, domain.NotFoundf("There is no project with that key in this workspace.")
	}
	return p, err
}

func (t *txStore) InsertProject(p domain.Project) (domain.Project, error) {
	err := t.tx.QueryRow(t.ctx, `INSERT INTO projects (workspace_id, key, name) VALUES ($1, $2, $3) RETURNING id`, t.ws, p.Key, p.Name).Scan(&p.ID)
	if isUnique(err) {
		return p, domain.Conflictf("key", "This workspace already has a project with the key %s. Choose another key.", p.Key)
	}
	p.WorkspaceID = t.ws
	return p, err
}

func (t *txStore) AllocateNumbers(projectID string, n int) (int, error) {
	var first int
	err := t.tx.QueryRow(t.ctx, `UPDATE projects SET next_number = next_number + $3 WHERE workspace_id = $1 AND id = $2 RETURNING next_number - $3`,
		t.ws, projectID, n).Scan(&first)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, domain.NotFoundf("That project is not here, or you can no longer open it. Nothing was written.")
	}
	return first, err
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (t *txStore) InsertIssue(i domain.Issue) (domain.Issue, error) {
	criteria, err := json.Marshal(orEmpty(i.Criteria))
	if err != nil {
		return i, err
	}
	err = t.tx.QueryRow(t.ctx, `
		INSERT INTO issues (workspace_id, project_id, number, title, description, criteria, status, priority, assignee_id, version, imported_from, created_at, updated_at, status_changed_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14) RETURNING id`,
		t.ws, i.ProjectID, i.Number, i.Title, i.Description, criteria, i.Status, nullable(string(i.Priority)), nullable(i.AssigneeID),
		i.Version, nullable(i.ImportedFrom), i.CreatedAt, i.UpdatedAt, i.StatusChangedAt).Scan(&i.ID)
	i.WorkspaceID = t.ws
	i.Criteria = orEmpty(i.Criteria)
	return i, err
}

func orEmpty(c []domain.Criterion) []domain.Criterion {
	if c == nil {
		return []domain.Criterion{}
	}
	return c
}

const issueColumns = `
		SELECT i.id, i.project_id, p.key, i.number, i.title, i.description, i.criteria, i.status, coalesce(i.priority, ''),
		       coalesce(i.assignee_id::text, ''), i.version, coalesce(i.imported_from, ''), i.created_at, i.updated_at, i.status_changed_at
		FROM issues i JOIN projects p ON p.id = i.project_id
		WHERE i.workspace_id = $1 AND p.workspace_id = $1`

// The issue's id never changes, so inserts that point at it (a comment, an
// event, a blocker) need not wait for this lock.
const lockIssue = ` FOR NO KEY UPDATE OF i`

// IssueByKey looks for the project first, among all the asker can open, and
// goes no further without it. An issue in a project they cannot open then
// takes as long to miss as one that was never there.
func (t *txStore) IssueByKey(projectKey string, number int, lock bool) (domain.Issue, error) {
	projects, err := t.Projects()
	if err != nil {
		return domain.Issue{}, translate(err)
	}
	if !slices.ContainsFunc(projects, func(p domain.Project) bool { return p.Key == projectKey }) {
		return domain.Issue{}, noIssue(domain.IssueKey(projectKey, number))
	}
	q := issueColumns + ` AND p.key = $2 AND i.number = $3`
	if lock {
		q += lockIssue
	}
	return t.issue(domain.IssueKey(projectKey, number), q, t.ws, projectKey, number)
}

func (t *txStore) IssueByID(id string) (domain.Issue, error) {
	return t.issue("with that id", issueColumns+` AND i.id = $2`+lockIssue, t.ws, id)
}

func noIssue(called string) error { return domain.NotFoundf("There is no issue %s.", called) }

func (t *txStore) issue(called, sql string, args ...any) (domain.Issue, error) {
	i := domain.Issue{WorkspaceID: t.ws}
	var criteria []byte
	err := t.tx.QueryRow(t.ctx, sql, args...).Scan(&i.ID, &i.ProjectID, &i.ProjectKey, &i.Number, &i.Title, &i.Description, &criteria,
		&i.Status, &i.Priority, &i.AssigneeID, &i.Version, &i.ImportedFrom, &i.CreatedAt, &i.UpdatedAt, &i.StatusChangedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return i, noIssue(called)
	}
	if err != nil {
		return i, err
	}
	if err := json.Unmarshal(criteria, &i.Criteria); err != nil {
		return i, err
	}
	i.Criteria = orEmpty(i.Criteria)
	return i, nil
}

func (t *txStore) UpdateIssue(i domain.Issue) error {
	criteria, err := json.Marshal(orEmpty(i.Criteria))
	if err != nil {
		return err
	}
	tag, err := t.tx.Exec(t.ctx, `
		UPDATE issues SET title = $3, description = $4, criteria = $5, status = $6, priority = $7, assignee_id = $8,
		       version = $9, updated_at = $10, status_changed_at = $11
		WHERE workspace_id = $1 AND id = $2`,
		t.ws, i.ID, i.Title, i.Description, criteria, i.Status, nullable(string(i.Priority)), nullable(i.AssigneeID),
		i.Version, i.UpdatedAt, i.StatusChangedAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return domain.NotFoundf("There is no issue %s.", i.Key())
	}
	return nil
}

// searchClause matches the words a person types into Find: part of a title,
// an issue number or key, a holder's name, "agent" or "person", a priority.
// $1 is the workspace, $2 the project, $3 the escaped search text.
const searchClause = `
	($3 = '' OR i.title ILIKE '%' || $3 || '%' ESCAPE '\'
	  OR (p.key || '-' || i.number) ILIKE '%' || $3 || '%' ESCAPE '\'
	  OR m.name ILIKE '%' || $3 || '%' ESCAPE '\'
	  OR m.kind = lower($3) OR i.priority = lower($3))`

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func (t *txStore) ListIssues(projectID string, f ports.ListFilter) ([]ports.IssueRow, error) {
	order := `CASE i.priority WHEN 'urgent' THEN 0 WHEN 'high' THEN 1 WHEN 'medium' THEN 2 WHEN 'low' THEN 3 ELSE 4 END, i.number`
	if f.Status == domain.Done {
		order = `i.status_changed_at DESC, i.number DESC`
	}
	return t.rows(`
		SELECT`+rowColumns+`
		FROM issues i JOIN projects p ON p.id = i.project_id
		     LEFT JOIN claims c ON c.issue_id = i.id AND c.workspace_id = $1
		     LEFT JOIN members m ON m.id = coalesce(i.assignee_id, c.agent_id)
		WHERE i.workspace_id = $1 AND i.project_id = $2
		  AND CASE WHEN $7 THEN coalesce(c.paused, false) ELSE i.status = $4 END AND`+searchClause+`
		ORDER BY `+order+` LIMIT $5 OFFSET $6`,
		t.ws, projectID, likeEscape(f.Query), f.Status, f.Limit, f.Offset, f.Asked)
}

func (t *txStore) CountIssues(projectID, query string) (map[domain.Status]int, error) {
	rows, err := t.tx.Query(t.ctx, `
		SELECT i.status, count(*)
		FROM issues i JOIN projects p ON p.id = i.project_id
		     LEFT JOIN claims c ON c.issue_id = i.id AND c.workspace_id = $1
		     LEFT JOIN members m ON m.id = coalesce(i.assignee_id, c.agent_id)
		WHERE i.workspace_id = $1 AND i.project_id = $2 AND`+searchClause+`
		GROUP BY i.status`, t.ws, projectID, likeEscape(query))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[domain.Status]int{}
	for rows.Next() {
		var st domain.Status
		var n int
		if err := rows.Scan(&st, &n); err != nil {
			return nil, err
		}
		out[st] = n
	}
	return out, rows.Err()
}

func (t *txStore) ImportedIssues(projectID string) (map[string]int, error) {
	rows, err := t.tx.Query(t.ctx, `SELECT imported_from, number FROM issues WHERE workspace_id = $1 AND project_id = $2 AND imported_from IS NOT NULL`, t.ws, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		out[k] = n
	}
	return out, rows.Err()
}

func (t *txStore) Blockers(issueID string) ([]ports.BlockerRef, int, error) {
	rows, err := t.tx.Query(t.ctx, `
		SELECT b.id, p.key || '-' || b.number, b.title, b.status
		FROM blockers bl JOIN issues b ON b.id = bl.blocked_by_id JOIN projects p ON p.id = b.project_id
		WHERE bl.workspace_id = $1 AND bl.issue_id = $2
		ORDER BY p.key, b.number`, t.ws, issueID)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []ports.BlockerRef{}
	seen := 0
	for rows.Next() {
		var b ports.BlockerRef
		if err := rows.Scan(&b.ID, &b.Key, &b.Title, &b.Status); err != nil {
			return nil, 0, err
		}
		if b.Status != domain.Done {
			seen++
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	var open int
	err = t.tx.QueryRow(t.ctx, `SELECT coalesce(open_blockers($1), 0)`, issueID).Scan(&open)
	return out, max(open-seen, 0), err
}

func (t *txStore) AddBlocker(issueID, blockedByID string) (bool, error) {
	tag, err := t.tx.Exec(t.ctx, `INSERT INTO blockers (workspace_id, issue_id, blocked_by_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, t.ws, issueID, blockedByID)
	return err == nil && tag.RowsAffected() == 1, err
}

func (t *txStore) RemoveBlocker(issueID, blockedByID string) (bool, error) {
	tag, err := t.tx.Exec(t.ctx, `DELETE FROM blockers WHERE workspace_id = $1 AND issue_id = $2 AND blocked_by_id = $3`, t.ws, issueID, blockedByID)
	return err == nil && tag.RowsAffected() == 1, err
}

// LockBlockers keeps two people from each adding half of a loop at the same
// moment: the second waits here until the first has finished.
func (t *txStore) LockBlockers() error {
	_, err := t.tx.Exec(t.ctx, `SELECT pg_advisory_xact_lock(hashtextextended('zentik.blockers:' || $1, 0))`, t.ws)
	return err
}

func (t *txStore) WaitsOn(issueID, otherID string) (bool, error) {
	var found bool
	err := t.tx.QueryRow(t.ctx, `SELECT coalesce(issue_waits_on($1, $2), false)`, issueID, otherID).Scan(&found)
	return found, err
}

func (t *txStore) InsertEvent(e domain.Event) error {
	if e.Changes == nil {
		e.Changes = []domain.Change{}
	}
	changes, err := json.Marshal(e.Changes)
	if err != nil {
		return err
	}
	_, err = t.tx.Exec(t.ctx, `INSERT INTO events (workspace_id, issue_id, actor_id, kind, changes, created_at, approver_id, proposal_id, github_login) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		t.ws, e.IssueID, nullable(e.ActorID), e.Kind, changes, e.At, nullable(e.ApproverID), nullable(e.ProposalID), nullable(e.GitHubLogin))
	if isUnique(err) {
		return domain.Conflictf("proposal_id", "That proposal has already been applied. Nothing was written this time.")
	}
	return err
}

func (t *txStore) Events(issueID string) ([]domain.Event, error) {
	rows, err := t.tx.Query(t.ctx, `SELECT id, coalesce(actor_id::text, ''), kind, changes, created_at, coalesce(approver_id::text, ''), coalesce(proposal_id, ''), coalesce(github_login, '') FROM events WHERE workspace_id = $1 AND issue_id = $2 ORDER BY id`, t.ws, issueID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Event{}
	for rows.Next() {
		e := domain.Event{IssueID: issueID}
		var changes []byte
		if err := rows.Scan(&e.ID, &e.ActorID, &e.Kind, &changes, &e.At, &e.ApproverID, &e.ProposalID, &e.GitHubLogin); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(changes, &e.Changes); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (t *txStore) InsertComment(c domain.Comment) (domain.Comment, error) {
	err := t.tx.QueryRow(t.ctx, `INSERT INTO comments (workspace_id, issue_id, author_id, body, created_at) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		t.ws, c.IssueID, c.AuthorID, c.Text, c.At).Scan(&c.ID)
	return c, err
}

func (t *txStore) Comments(issueID string) ([]domain.Comment, error) {
	rows, err := t.tx.Query(t.ctx, `SELECT id, author_id, body, created_at FROM comments WHERE workspace_id = $1 AND issue_id = $2 ORDER BY created_at, id`, t.ws, issueID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Comment{}
	for rows.Next() {
		c := domain.Comment{IssueID: issueID}
		if err := rows.Scan(&c.ID, &c.AuthorID, &c.Text, &c.At); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
