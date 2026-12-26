package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	Name      string
	Superuser bool
	BypassRLS bool
	OwnsData  bool // owns a table in the schema, so row-level security would not hold it without FORCE, and it can alter the tables
	Inherits  bool // takes on AppRole's rights without SET ROLE; harmless, but not needed
}

// Privileged says in words why the login role can do more than AppRole, or
// returns "" when it cannot.
func (l LoginRole) Privileged() string {
	switch {
	case l.Superuser:
		return fmt.Sprintf("the database login %q is a superuser", l.Name)
	case l.BypassRLS:
		return fmt.Sprintf("the database login %q can bypass row-level security", l.Name)
	case l.OwnsData:
		return fmt.Sprintf("the database login %q owns the tables", l.Name)
	}
	return ""
}

func (s *Store) LoginRole(ctx context.Context) (LoginRole, error) {
	var l LoginRole
	err := s.pool.QueryRow(ctx, `
		SELECT r.rolname, r.rolsuper, r.rolbypassrls, r.rolinherit,
		       EXISTS (SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		               WHERE n.nspname = 'public' AND c.relkind IN ('r', 'p') AND c.relowner = r.oid)
		FROM pg_roles r WHERE r.rolname = session_user`).Scan(&l.Name, &l.Superuser, &l.BypassRLS, &l.Inherits, &l.OwnsData)
	return l, err
}

func (s *Store) Close() { s.pool.Close() }

func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

// scope names the workspace and subject for the rest of the transaction.
// Row-level security reads them back.
func (s *Store) scope(ctx context.Context, tx pgx.Tx, workspaceID, subject string) error {
	ms := func(d, otherwise time.Duration) string {
		if d <= 0 {
			d = otherwise
		}
		return strconv.FormatInt(max(d.Milliseconds(), 1), 10)
	}
	// app.via is always set, to nothing: only InWorkspaceFromGitHub names a
	// source, and nothing a pooled connection carried is read.
	_, err := tx.Exec(ctx, `SELECT set_config('app.workspace_id', $1, true), set_config('app.subject', $2, true),
		set_config('lock_timeout', $3, true), set_config('statement_timeout', $4, true), set_config('app.via', '', true)`,
		workspaceID, subject, ms(s.LockWait, defaultLockWait), ms(s.StatementTime, defaultStatementTime))
	return err
}

func (s *Store) Memberships(ctx context.Context, subject string) ([]ports.Membership, error) {
	var out []ports.Membership
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.scope(ctx, tx, "", subject); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			SELECT w.id, w.slug, w.name, m.id, m.kind, m.name, m.approver
			FROM members m JOIN workspaces w ON w.id = m.workspace_id
			WHERE m.subject = $1
			ORDER BY w.created_at, w.slug`, subject)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var m ports.Membership
			if err := rows.Scan(&m.Workspace.ID, &m.Workspace.Slug, &m.Workspace.Name, &m.Member.ID, &m.Member.Kind, &m.Member.Name, &m.Member.Approver); err != nil {
				return err
			}
			m.Member.WorkspaceID, m.Member.Subject = m.Workspace.ID, subject
			out = append(out, m)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) CreateWorkspace(ctx context.Context, ws domain.Workspace, first domain.Member) (domain.Member, error) {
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
		first, err = t.InsertMember(first)
		return err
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

// translate turns the database's own refusal of an agent's unapproved
// change into one the API can report. It should never be reached: the
// application checks first. If it is, the write still did not happen.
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
	rows, err := t.tx.Query(t.ctx, `SELECT id, kind, name, coalesce(subject, ''), approver FROM members WHERE workspace_id = $1 ORDER BY kind DESC, lower(name)`, t.ws)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Member{}
	for rows.Next() {
		m := domain.Member{WorkspaceID: t.ws}
		if err := rows.Scan(&m.ID, &m.Kind, &m.Name, &m.Subject, &m.Approver); err != nil {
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
	err := t.tx.QueryRow(t.ctx, `INSERT INTO members (workspace_id, kind, name, subject, approver) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		t.ws, m.Kind, m.Name, subject, m.Approver).Scan(&m.ID)
	if isUnique(err) {
		return m, domain.Conflictf("name", "Someone in this workspace already has that name or sign-in. Choose another.")
	}
	m.WorkspaceID = t.ws
	return m, err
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

func (t *txStore) IssueByKey(projectKey string, number int, lock bool) (domain.Issue, error) {
	q := `
		SELECT i.id, i.project_id, p.key, i.number, i.title, i.description, i.criteria, i.status, coalesce(i.priority, ''),
		       coalesce(i.assignee_id::text, ''), i.version, coalesce(i.imported_from, ''), i.created_at, i.updated_at, i.status_changed_at
		FROM issues i JOIN projects p ON p.id = i.project_id
		WHERE i.workspace_id = $1 AND p.workspace_id = $1 AND p.key = $2 AND i.number = $3`
	if lock {
		// The issue's id never changes, so inserts that point at it (a
		// comment, an event, a blocker) need not wait for this lock.
		q += ` FOR NO KEY UPDATE OF i`
	}
	i := domain.Issue{WorkspaceID: t.ws}
	var criteria []byte
	err := t.tx.QueryRow(t.ctx, q, t.ws, projectKey, number).Scan(&i.ID, &i.ProjectID, &i.ProjectKey, &i.Number, &i.Title, &i.Description, &criteria,
		&i.Status, &i.Priority, &i.AssigneeID, &i.Version, &i.ImportedFrom, &i.CreatedAt, &i.UpdatedAt, &i.StatusChangedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return i, domain.NotFoundf("There is no issue %s.", domain.IssueKey(projectKey, number))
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
	rows, err := t.tx.Query(t.ctx, `
		SELECT i.id, p.key, i.number, i.title, i.status, coalesce(i.priority, ''), coalesce(i.assignee_id::text, ''),
		       i.version, i.created_at, i.updated_at, i.status_changed_at,
		       coalesce((SELECT array_agg(bp.key || '-' || b.number ORDER BY bp.key, b.number)
		                 FROM blockers bl JOIN issues b ON b.id = bl.blocked_by_id JOIN projects bp ON bp.id = b.project_id
		                 WHERE bl.workspace_id = $1 AND bl.issue_id = i.id AND b.status <> 'done'), '{}'),
		       coalesce(c.agent_id::text, ''), coalesce(c.paused, false)
		FROM issues i JOIN projects p ON p.id = i.project_id
		     LEFT JOIN claims c ON c.issue_id = i.id AND c.workspace_id = $1
		     LEFT JOIN members m ON m.id = coalesce(i.assignee_id, c.agent_id)
		WHERE i.workspace_id = $1 AND i.project_id = $2
		  AND CASE WHEN $7 THEN coalesce(c.paused, false) ELSE i.status = $4 END AND`+searchClause+`
		ORDER BY `+order+` LIMIT $5 OFFSET $6`,
		t.ws, projectID, likeEscape(f.Query), f.Status, f.Limit, f.Offset, f.Asked)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ports.IssueRow{}
	for rows.Next() {
		r := ports.IssueRow{Issue: domain.Issue{WorkspaceID: t.ws, ProjectID: projectID}}
		i := &r.Issue
		if err := rows.Scan(&i.ID, &i.ProjectKey, &i.Number, &i.Title, &i.Status, &i.Priority, &i.AssigneeID,
			&i.Version, &i.CreatedAt, &i.UpdatedAt, &i.StatusChangedAt, &r.BlockedBy, &r.ClaimedBy, &r.Waiting); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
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

func (t *txStore) Blockers(issueID string) ([]ports.BlockerRef, error) {
	rows, err := t.tx.Query(t.ctx, `
		SELECT b.id, p.key || '-' || b.number, b.title, b.status
		FROM blockers bl JOIN issues b ON b.id = bl.blocked_by_id JOIN projects p ON p.id = b.project_id
		WHERE bl.workspace_id = $1 AND bl.issue_id = $2
		ORDER BY p.key, b.number`, t.ws, issueID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ports.BlockerRef{}
	for rows.Next() {
		var b ports.BlockerRef
		if err := rows.Scan(&b.ID, &b.Key, &b.Title, &b.Status); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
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
	err := t.tx.QueryRow(t.ctx, `
		WITH RECURSIVE chain (id) AS (
			SELECT blocked_by_id FROM blockers WHERE workspace_id = $1 AND issue_id = $2
			UNION
			SELECT b.blocked_by_id FROM blockers b JOIN chain c ON b.issue_id = c.id WHERE b.workspace_id = $1
		)
		SELECT EXISTS (SELECT 1 FROM chain WHERE id = $3)`, t.ws, issueID, otherID).Scan(&found)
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
