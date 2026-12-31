package postgres

import (
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
	"github.com/NandoSerrano85/Zentik/tracker/internal/ports"
)

func (t *txStore) claim(where string, id string) (*domain.Claim, error) {
	var c domain.Claim
	err := t.tx.QueryRow(t.ctx, `SELECT issue_id, agent_id, expires_at, paused FROM claims WHERE workspace_id = $1 AND `+where+` = $2`, t.ws, id).
		Scan(&c.IssueID, &c.AgentID, &c.ExpiresAt, &c.Paused)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (t *txStore) ClaimOn(issueID string) (*domain.Claim, error) { return t.claim("issue_id", issueID) }

func (t *txStore) ClaimHeldBy(agentID string) (*domain.Claim, error) {
	return t.claim("agent_id", agentID)
}

// InsertClaim relies on the table's two unique rules: one claim per issue
// and one per agent. A clash with either is "no", not an error, and leaves
// the transaction usable.
func (t *txStore) InsertClaim(c domain.Claim) (bool, error) {
	tag, err := t.tx.Exec(t.ctx, `INSERT INTO claims (workspace_id, issue_id, agent_id, expires_at) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`,
		t.ws, c.IssueID, c.AgentID, c.ExpiresAt)
	return err == nil && tag.RowsAffected() == 1, err
}

func (t *txStore) DeleteClaim(issueID string) error {
	_, err := t.tx.Exec(t.ctx, `DELETE FROM claims WHERE workspace_id = $1 AND issue_id = $2`, t.ws, issueID)
	return err
}

func (t *txStore) PauseClaim(issueID string) error {
	_, err := t.tx.Exec(t.ctx, `UPDATE claims SET paused = true WHERE workspace_id = $1 AND issue_id = $2`, t.ws, issueID)
	return err
}

func (t *txStore) ResumeClaim(issueID string, until time.Time) error {
	_, err := t.tx.Exec(t.ctx, `UPDATE claims SET paused = false, expires_at = $3 WHERE workspace_id = $1 AND issue_id = $2`, t.ws, issueID, until)
	return err
}

func (t *txStore) RenewClaim(agentID string, now, until time.Time) error {
	_, err := t.tx.Exec(t.ctx, `UPDATE claims SET expires_at = $4 WHERE workspace_id = $1 AND agent_id = $2 AND NOT paused AND expires_at > $3`,
		t.ws, agentID, now, until)
	return translate(err)
}

func (t *txStore) RunOutClaims(now time.Time) ([]ports.RunOut, error) {
	rows, err := t.tx.Query(t.ctx, `
		SELECT c.issue_id, c.agent_id, c.expires_at, p.key, i.number
		FROM claims c JOIN issues i ON i.id = c.issue_id AND i.workspace_id = c.workspace_id
		     JOIN projects p ON p.id = i.project_id AND p.workspace_id = c.workspace_id
		WHERE c.workspace_id = $1 AND NOT c.paused AND c.expires_at <= $2
		ORDER BY c.issue_id`, t.ws, now)
	if err != nil {
		return nil, translate(err)
	}
	defer rows.Close()
	var out []ports.RunOut
	for rows.Next() {
		var r ports.RunOut
		if err := rows.Scan(&r.Claim.IssueID, &r.Claim.AgentID, &r.Claim.ExpiresAt, &r.ProjectKey, &r.Number); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (t *txStore) EndingClaims(now time.Time, fn func() error) error {
	via := func(source, at string) error {
		_, err := t.tx.Exec(t.ctx, `SELECT set_config('app.via', $1, true), set_config('app.now', $2, true)`, source, at)
		return err
	}
	if err := via("expiry", now.UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}
	// When fn fails, the transaction ends with it, and app.via with that.
	if err := fn(); err != nil {
		return err
	}
	return via("", "")
}

// LockRunOutClaim asks again as it locks: a claim renewed since it was
// listed has a later end, and stays.
func (t *txStore) LockRunOutClaim(issueID string, now time.Time) (bool, error) {
	tag, err := t.tx.Exec(t.ctx, `SELECT 1 FROM claims WHERE workspace_id = $1 AND issue_id = $2 AND NOT paused AND expires_at <= $3 FOR UPDATE`, t.ws, issueID, now)
	return err == nil && tag.RowsAffected() == 1, translate(err)
}

// LinkPullRequest may meet a pull request linked to an issue the one asking
// cannot open. That row is not theirs to see, and the answer is the same as
// for any other issue: linked elsewhere.
func (t *txStore) LinkPullRequest(issueID string, pr domain.PullRequest, seen time.Time) (bool, error) {
	tag, err := t.tx.Exec(t.ctx, `
		INSERT INTO pull_requests (workspace_id, issue_id, repository, number, state, github_updated_at) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (workspace_id, repository, number) DO NOTHING`, t.ws, issueID, pr.Repository, pr.Number, pr.State, timeOrNull(seen))
	if err != nil || tag.RowsAffected() == 1 {
		return err == nil, translate(err)
	}
	var here bool
	err = t.tx.QueryRow(t.ctx, `SELECT EXISTS (SELECT 1 FROM pull_requests WHERE workspace_id = $1 AND repository = $2 AND number = $3 AND issue_id = $4)`,
		t.ws, pr.Repository, pr.Number, issueID).Scan(&here)
	return here, translate(err)
}

func (t *txStore) PullRequestLink(repository string, number int) (*ports.PullLink, error) {
	var l ports.PullLink
	var seen *time.Time
	err := t.tx.QueryRow(t.ctx, `
		SELECT pr.issue_id, p.key, i.number, pr.state, pr.github_updated_at
		FROM pull_requests pr JOIN issues i ON i.id = pr.issue_id AND i.workspace_id = pr.workspace_id
		     JOIN projects p ON p.id = i.project_id AND p.workspace_id = pr.workspace_id
		WHERE pr.workspace_id = $1 AND pr.repository = $2 AND pr.number = $3`, t.ws, repository, number).
		Scan(&l.IssueID, &l.ProjectKey, &l.Number, &l.State, &seen)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, translate(err)
	}
	if seen != nil {
		l.SeenAt = *seen
	}
	return &l, nil
}

func (t *txStore) SetPullRequestState(repository string, number int, state string, seen time.Time) error {
	_, err := t.tx.Exec(t.ctx, `UPDATE pull_requests SET state = $4, github_updated_at = $5, updated_at = now() WHERE workspace_id = $1 AND repository = $2 AND number = $3`,
		t.ws, repository, number, state, timeOrNull(seen))
	return translate(err)
}

func timeOrNull(at time.Time) *time.Time {
	if at.IsZero() {
		return nil
	}
	return &at
}

func (t *txStore) WorkspaceExists() (bool, error) {
	var found bool
	err := t.tx.QueryRow(t.ctx, `SELECT EXISTS (SELECT 1 FROM workspaces WHERE id = $1)`, t.ws).Scan(&found)
	return found, translate(err)
}

// RecordDelivery relies on the table's key: the same delivery a second time
// inserts nothing, and that is the answer.
func (t *txStore) RecordDelivery(id string) (bool, error) {
	tag, err := t.tx.Exec(t.ctx, `INSERT INTO github_deliveries (workspace_id, delivery_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, t.ws, id)
	return err == nil && tag.RowsAffected() == 1, translate(err)
}

func (t *txStore) PullRequests(issueID string) ([]domain.PullRequest, error) {
	rows, err := t.tx.Query(t.ctx, `SELECT repository, number, state, checks FROM pull_requests WHERE workspace_id = $1 AND issue_id = $2 ORDER BY repository, number`, t.ws, issueID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.PullRequest{}
	for rows.Next() {
		var p domain.PullRequest
		if err := rows.Scan(&p.Repository, &p.Number, &p.State, &p.Checks); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

const rowColumns = `
	i.id, i.project_id, p.key, i.number, i.title, i.status, coalesce(i.priority, ''), coalesce(i.assignee_id::text, ''),
	i.version, i.created_at, i.updated_at, i.status_changed_at,
	coalesce((SELECT array_agg(bp.key || '-' || b.number ORDER BY bp.key, b.number)
	          FROM blockers bl JOIN issues b ON b.id = bl.blocked_by_id JOIN projects bp ON bp.id = b.project_id
	          WHERE bl.workspace_id = $1 AND bl.issue_id = i.id AND b.status <> 'done'), '{}'),
	CASE WHEN EXISTS (SELECT 1 FROM blockers bl WHERE bl.workspace_id = $1 AND bl.issue_id = i.id) THEN open_blockers(i.id) ELSE 0 END,
	coalesce(c.agent_id::text, ''), coalesce(c.paused, false)`

const priorityOrder = `CASE i.priority WHEN 'urgent' THEN 0 WHEN 'high' THEN 1 WHEN 'medium' THEN 2 WHEN 'low' THEN 3 ELSE 4 END`

func (t *txStore) rows(sql string, args ...any) ([]ports.IssueRow, error) {
	rows, err := t.tx.Query(t.ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ports.IssueRow{}
	for rows.Next() {
		r := ports.IssueRow{Issue: domain.Issue{WorkspaceID: t.ws}}
		i := &r.Issue
		var open int // every blocker not Done, those this asker cannot open too
		if err := rows.Scan(&i.ID, &i.ProjectID, &i.ProjectKey, &i.Number, &i.Title, &i.Status, &i.Priority, &i.AssigneeID,
			&i.Version, &i.CreatedAt, &i.UpdatedAt, &i.StatusChangedAt, &r.BlockedBy, &open, &r.ClaimedBy, &r.Waiting); err != nil {
			return nil, err
		}
		r.HiddenBlockers = max(open-len(r.BlockedBy), 0)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (t *txStore) ReadyForAgents(projectID string, limit int) ([]ports.IssueRow, error) {
	return t.rows(`
		SELECT`+rowColumns+`
		FROM issues i JOIN projects p ON p.id = i.project_id
		     LEFT JOIN claims c ON c.issue_id = i.id AND c.workspace_id = $1
		WHERE i.workspace_id = $1 AND p.workspace_id = $1 AND ($2 = '' OR i.project_id::text = $2)
		  AND i.status = 'ready' AND i.assignee_id IS NULL AND c.issue_id IS NULL
		  AND (NOT EXISTS (SELECT 1 FROM blockers bl WHERE bl.workspace_id = $1 AND bl.issue_id = i.id) OR open_blockers(i.id) = 0)
		ORDER BY `+priorityOrder+`, p.key, i.number LIMIT $3`, t.ws, projectID, limit)
}

func (t *txStore) SearchIssues(query string, limit, offset int) ([]ports.IssueRow, error) {
	return t.rows(`
		SELECT`+rowColumns+`
		FROM issues i JOIN projects p ON p.id = i.project_id
		     LEFT JOIN claims c ON c.issue_id = i.id AND c.workspace_id = $1
		WHERE i.workspace_id = $1 AND p.workspace_id = $1
		  AND ($2 = '' OR i.title ILIKE '%' || $2 || '%' ESCAPE '\'
		       OR (p.key || '-' || i.number) ILIKE '%' || $2 || '%' ESCAPE '\')
		ORDER BY p.key, i.number LIMIT $3 OFFSET $4`, t.ws, likeEscape(query), limit, offset)
}

func (t *txStore) LockProposal(proposalID string) error {
	_, err := t.tx.Exec(t.ctx, `SELECT pg_advisory_xact_lock(hashtextextended('zentik.proposal:' || $1 || ':' || $2, 0))`, t.ws, proposalID)
	return translate(err)
}

func (t *txStore) ProposalApplied(proposalID string) (*domain.Applied, error) {
	var a domain.Applied
	err := t.tx.QueryRow(t.ctx, `
		SELECT p.key || '-' || i.number, m.name
		FROM events e JOIN issues i ON i.id = e.issue_id AND i.workspace_id = e.workspace_id
		     JOIN projects p ON p.id = i.project_id
		     JOIN members m ON m.id = e.approver_id AND m.workspace_id = e.workspace_id
		WHERE e.workspace_id = $1 AND e.proposal_id = $2`, t.ws, proposalID).Scan(&a.Issue, &a.By)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, translate(err)
	}
	return &a, nil
}

// GateReport asks history two questions. The second repeats, as a query
// over what is stored, the rule the events trigger holds as each row is
// written: the two are kept in step by a test that writes around the
// trigger and expects to be found here.
func (t *txStore) GateReport() (ports.GateReport, error) {
	var r ports.GateReport
	err := t.tx.QueryRow(t.ctx, `
		SELECT coalesce(array_agg(p.key || '-' || i.number ORDER BY p.key, i.number), '{}')
		FROM issues i JOIN projects p ON p.id = i.project_id AND p.workspace_id = i.workspace_id
		WHERE i.workspace_id = $1 AND i.status = 'done'
		  AND EXISTS (SELECT 1 FROM events e JOIN members m ON m.id = e.actor_id AND m.workspace_id = e.workspace_id
		              WHERE e.workspace_id = $1 AND e.issue_id = i.id AND m.kind = 'agent' AND e.kind = 'claimed')
		  AND EXISTS (SELECT 1 FROM events e
		              WHERE e.workspace_id = $1 AND e.issue_id = i.id
		                AND (e.kind = 'submitted' OR (e.kind = 'pull_request_merged'
		                                              AND e.changes @> '[{"field":"holder","new":null}]')))`, t.ws).Scan(&r.Finished)
	if err != nil {
		return r, translate(err)
	}
	err = t.tx.QueryRow(t.ctx, `
		SELECT count(*) FILTER (WHERE NOT bad), coalesce(array_agg(line ORDER BY id) FILTER (WHERE bad), '{}')
		FROM (
		  SELECT e.id, p.key || '-' || i.number || ': ' || e.kind || ' by ' || m.name || ' at ' || to_char(e.created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"') AS line,
		         (e.approver_id IS NULL OR a.id IS NULL OR a.kind <> 'person'
		          -- The role they had then. It is the one last written by that
		          -- time, or the one the next change replaced.
		          OR coalesce((SELECT c->>'new' FROM member_events r, jsonb_array_elements(r.changes) c
		                       WHERE r.workspace_id = $1 AND r.member_id = a.id AND c->>'field' = 'role' AND r.created_at <= e.created_at
		                       ORDER BY r.id DESC LIMIT 1),
		                      (SELECT c->>'old' FROM member_events r, jsonb_array_elements(r.changes) c
		                       WHERE r.workspace_id = $1 AND r.member_id = a.id AND c->>'field' = 'role' AND r.created_at > e.created_at
		                       ORDER BY r.id LIMIT 1),
		                      a.role) NOT IN ('approver', 'owner')) AS bad
		  FROM events e
		  JOIN members m ON m.id = e.actor_id AND m.workspace_id = e.workspace_id
		  JOIN issues i ON i.id = e.issue_id AND i.workspace_id = e.workspace_id
		  JOIN projects p ON p.id = i.project_id AND p.workspace_id = e.workspace_id
		  LEFT JOIN members a ON a.id = e.approver_id AND a.workspace_id = e.workspace_id
		  WHERE e.workspace_id = $1 AND m.kind = 'agent'
		    AND (e.approver_id IS NOT NULL
		         OR e.kind NOT IN ('claimed', 'released', 'submitted', 'asked', 'expired')
		         OR EXISTS (SELECT 1 FROM jsonb_array_elements(e.changes) c
		                    WHERE jsonb_typeof(c) IS DISTINCT FROM 'object' OR c->>'field' IS NULL
		                       OR c->>'field' NOT IN ('status', 'holder', 'question', 'pull_request')))
		) risky`, t.ws).Scan(&r.Approved, &r.Unapproved)
	if err != nil {
		return r, translate(err)
	}
	// What GitHub's report of a merge finished. Nobody here approved these:
	// the list is for checking against the repository's branch rules.
	err = t.tx.QueryRow(t.ctx, `
		SELECT coalesce(array_agg(p.key || '-' || i.number || ': merged by ' || coalesce(e.github_login, 'someone GitHub did not name') || ' at '
		                          || to_char(e.created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"') ORDER BY e.id), '{}')
		FROM events e
		JOIN issues i ON i.id = e.issue_id AND i.workspace_id = e.workspace_id
		JOIN projects p ON p.id = i.project_id AND p.workspace_id = e.workspace_id
		WHERE e.workspace_id = $1 AND e.kind = 'pull_request_merged' AND e.changes @> '[{"field":"status","new":"done"}]'`, t.ws).Scan(&r.Merged)
	return r, translate(err)
}
