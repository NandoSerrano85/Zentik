// Package ports names what the tracker's rules need from the outside world.
// Adapters implement these; the app package depends on nothing else.
package ports

import (
	"context"

	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
)

// IdentityVerifier turns a bearer token into who is calling, or refuses it.
type IdentityVerifier interface {
	Verify(ctx context.Context, token string) (domain.Identity, error)
}

// Membership is one workspace a subject belongs to.
type Membership struct {
	Workspace domain.Workspace
	Member    domain.Member
}

// Store is the database. Work on a workspace's data happens inside
// InWorkspace, which is one transaction that can see that workspace only.
type Store interface {
	// Memberships lists the workspaces a signed-in subject belongs to.
	Memberships(ctx context.Context, subject string) ([]Membership, error)
	// CreateWorkspace stores a new workspace and its first member together.
	CreateWorkspace(ctx context.Context, ws domain.Workspace, first domain.Member) (domain.Member, error)
	InWorkspace(ctx context.Context, workspaceID, subject string, fn func(Tx) error) error
	// InWorkspaceApproved is InWorkspace for an agent's change that a person
	// approved. approverID is that person's member id; the database checks
	// it again and refuses a risky write by an agent without it.
	InWorkspaceApproved(ctx context.Context, workspaceID, subject, approverID string, fn func(Tx) error) error
}

// IssueRow is an issue as a list shows it.
type IssueRow struct {
	Issue     domain.Issue // Description and Criteria are left empty
	BlockedBy []string     // keys of blockers that are not Done
	// ClaimedBy is the agent holding the issue, or "". Waiting is set while
	// that agent waits for a person to answer its question.
	ClaimedBy string
	Waiting   bool
}

// BlockerRef is an issue another issue waits on.
type BlockerRef struct {
	ID     string
	Key    string
	Title  string
	Status domain.Status
}

// ListFilter narrows a list of issues in one project.
type ListFilter struct {
	Status domain.Status
	Query  string
	Limit  int
	Offset int
	// Asked lists the issues whose agent waits on a person's answer, in any
	// status, in place of one status.
	Asked bool
}

type Tx interface {
	Members() ([]domain.Member, error)
	InsertMember(m domain.Member) (domain.Member, error)

	Projects() ([]domain.Project, error)
	ProjectByKey(key string) (domain.Project, error)
	InsertProject(p domain.Project) (domain.Project, error)
	// AllocateNumbers reserves n issue numbers and returns the first.
	AllocateNumbers(projectID string, n int) (int, error)

	InsertIssue(i domain.Issue) (domain.Issue, error)
	// IssueByKey loads one issue. With lock set, the row is held until the
	// transaction ends, so a check and the write after it cannot be split.
	IssueByKey(projectKey string, number int, lock bool) (domain.Issue, error)
	UpdateIssue(i domain.Issue) error
	ListIssues(projectID string, f ListFilter) ([]IssueRow, error)
	CountIssues(projectID, query string) (map[domain.Status]int, error)
	ImportedIssues(projectID string) (map[string]int, error)

	Blockers(issueID string) ([]BlockerRef, error)
	AddBlocker(issueID, blockedByID string) (added bool, err error)
	RemoveBlocker(issueID, blockedByID string) (removed bool, err error)
	// LockBlockers holds the workspace's blocker links until the transaction
	// ends, so that a check for a loop stays true for the write after it.
	// Call it before locking any issue.
	LockBlockers() error
	// WaitsOn reports whether issueID already waits on otherID, directly or
	// through other issues.
	WaitsOn(issueID, otherID string) (bool, error)

	InsertEvent(e domain.Event) error
	Events(issueID string) ([]domain.Event, error)
	InsertComment(c domain.Comment) (domain.Comment, error)
	Comments(issueID string) ([]domain.Comment, error)

	// ClaimOn returns the claim on an issue, or nil.
	ClaimOn(issueID string) (*domain.Claim, error)
	// ClaimHeldBy returns the issue an agent holds, or nil.
	ClaimHeldBy(agentID string) (*domain.Claim, error)
	// InsertClaim reports false when the issue is already claimed or the
	// agent already holds another: the database allows one of each.
	InsertClaim(c domain.Claim) (bool, error)
	DeleteClaim(issueID string) error
	SetClaimPaused(issueID string, paused bool) error

	// LockProposal makes this transaction the only one applying this
	// proposal until it ends. Taken before anything is read, so that the same
	// proposal sent twice at once is applied by one and seen as applied by
	// the other.
	LockProposal(proposalID string) error
	// ProposalApplied is the change already in history for this proposal:
	// the issue it wrote and who approved it. Nil when there is none.
	ProposalApplied(proposalID string) (*domain.Applied, error)
	// LinkPullRequest records a pull request for an issue. It reports false
	// when that pull request is already linked to another issue.
	LinkPullRequest(issueID string, pr domain.PullRequest) (bool, error)
	PullRequests(issueID string) ([]domain.PullRequest, error)

	// ReadyForAgents lists issues an agent may take: Ready, held by nobody,
	// claimed by nobody, and waiting on nothing unfinished. projectID may be
	// empty for every project.
	ReadyForAgents(projectID string, limit int) ([]IssueRow, error)
	// SearchIssues finds issues in every project of the workspace.
	SearchIssues(query string, limit, offset int) ([]IssueRow, error)
}
