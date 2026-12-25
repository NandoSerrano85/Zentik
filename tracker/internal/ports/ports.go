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
}

// IssueRow is an issue as a list shows it.
type IssueRow struct {
	Issue     domain.Issue // Description and Criteria are left empty
	BlockedBy []string     // keys of blockers that are not Done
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
}
