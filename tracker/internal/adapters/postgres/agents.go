package postgres

import (
	"errors"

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

func (t *txStore) SetClaimPaused(issueID string, paused bool) error {
	_, err := t.tx.Exec(t.ctx, `UPDATE claims SET paused = $3 WHERE workspace_id = $1 AND issue_id = $2`, t.ws, issueID, paused)
	return err
}

func (t *txStore) LinkPullRequest(issueID string, pr domain.PullRequest) (bool, error) {
	var linked string
	err := t.tx.QueryRow(t.ctx, `
		INSERT INTO pull_requests (workspace_id, issue_id, repository, number, state) VALUES ($1, $2, $3, $4, 'open')
		ON CONFLICT (workspace_id, repository, number) DO UPDATE SET updated_at = pull_requests.updated_at
		RETURNING issue_id::text`, t.ws, issueID, pr.Repository, pr.Number).Scan(&linked)
	return err == nil && linked == issueID, err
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
		if err := rows.Scan(&i.ID, &i.ProjectID, &i.ProjectKey, &i.Number, &i.Title, &i.Status, &i.Priority, &i.AssigneeID,
			&i.Version, &i.CreatedAt, &i.UpdatedAt, &i.StatusChangedAt, &r.BlockedBy, &r.ClaimedBy, &r.Waiting); err != nil {
			return nil, err
		}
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
		  AND NOT EXISTS (SELECT 1 FROM blockers bl JOIN issues b ON b.id = bl.blocked_by_id
		                  WHERE bl.workspace_id = $1 AND bl.issue_id = i.id AND b.status <> 'done')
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
