// Package ports names what the tracker's rules need from the outside world.
// Adapters implement these; the app package depends on nothing else.
package ports

import (
	"context"
	"encoding/json"
	"time"

	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
)

// IdentityVerifier turns a bearer token into who is calling, or refuses it.
// A refusal is a domain error of the kind Unauthenticated. Any other error
// says that it could not be told just now, and nobody is signed out for it.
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
	// Memberships lists the workspaces that somebody signed in may open. One
	// where their sign-ins are counted from later than this session is not
	// among them.
	Memberships(ctx context.Context, id domain.Identity) ([]Membership, error)
	// NewerThan says whether somebody's access to the workspace with this
	// address stands but is counted from later than their session.
	NewerThan(ctx context.Context, id domain.Identity, slug string) (bool, error)
	// CreateWorkspace stores a new workspace and its first member together,
	// with whatever also writes, if it is given.
	CreateWorkspace(ctx context.Context, ws domain.Workspace, first domain.Member, also func(Tx, domain.Member) error) (domain.Member, error)
	// WorkspaceNamed finds a workspace by its address, and who is in it, for
	// whoever runs the server. Nobody's request reaches it.
	WorkspaceNamed(ctx context.Context, slug string) (domain.Workspace, []domain.Member, error)
	InWorkspace(ctx context.Context, workspaceID, subject string, fn func(Tx) error) error
	// InWorkspaceApproved is InWorkspace for an agent's change that a person
	// approved. approverID is that person's member id; the database checks
	// it again and refuses a risky write by an agent without it.
	InWorkspaceApproved(ctx context.Context, workspaceID, subject, approverID string, fn func(Tx) error) error
	// InWorkspaceFromGitHub runs fn for a delivery from GitHub. No member is
	// acting. The database lets such a transaction move an issue's status,
	// change who holds it and record a pull request, and refuses anything
	// else it tries to write.
	InWorkspaceFromGitHub(ctx context.Context, workspaceID string, fn func(Tx) error) error

	// What follows is for somebody nobody knows yet. Each opens the one row
	// it is given the hash or the id of.

	// SignInKey is what challenges are marked with.
	SignInKey(ctx context.Context) ([]byte, error)
	// Passkey is the one with this id, or nil.
	Passkey(ctx context.Context, credentialID []byte) (*domain.Passkey, error)
	// StartSession stores a session and how often the passkey was used. It
	// refuses a challenge that has started one before.
	StartSession(ctx context.Context, k domain.Passkey, in domain.Session) error
	// SessionOf is the account whose session this is, or "", and the
	// session's number.
	SessionOf(ctx context.Context, tokenHash []byte, now time.Time) (account string, number int64, err error)
	EndSession(ctx context.Context, tokenHash []byte, now time.Time) error
	// Link is the one with this hash and the place it is for, or nil when it
	// no longer works.
	Link(ctx context.Context, tokenHash []byte, now time.Time) (*domain.Link, Membership, error)
	// OpenLink uses a link up, as the account of the passkey, which it stores
	// when it is a new one, and starts a session. Of several at once, one
	// succeeds.
	OpenLink(ctx context.Context, l domain.Link, k domain.Passkey, isNew bool, in domain.Session) error
}

// Passkeys makes and checks passkeys for the one address people open Zentik
// at. Its refusals are sentences a person can read.
type Passkeys interface {
	Origin() string
	// CreateOptions and SignInOptions are for the browser to ask a device
	// with: to make a passkey for an account, and to use one.
	CreateOptions(challenge []byte, account, label string) (json.RawMessage, error)
	SignInOptions(challenge []byte) (json.RawMessage, error)
	// Made checks the answer to the first, and Shown the answer to the
	// second. fresh is asked whether the challenge was given out here, and
	// find for the passkey an answer names. Shown returns it with its count as
	// it is now, and the challenge.
	Made(answer []byte, account string, fresh func(challenge []byte) error) (domain.Passkey, error)
	Shown(answer []byte, fresh func(challenge []byte) error, find func(credentialID []byte) (domain.Passkey, error)) (domain.Passkey, []byte, error)
}

// GateReport is what a workspace's history says about the two things the
// phase 3 gate asks of real use.
type GateReport struct {
	// Finished lists the issues an agent took from Ready and handed over
	// for review, and that are Done now.
	Finished []string
	// Approved counts the changes agents made that needed an approver and
	// name one.
	Approved int
	// Unapproved lists every change by an agent that needed an approver and
	// names none, or names someone who may not approve. The database
	// refuses to write one, so this is empty unless a rule was got around.
	Unapproved []string
	// Merged lists the issues a merge on GitHub moved to Done, with who
	// merged. No approver is recorded for these here: whether a person
	// stood behind each is the repository's branch rules.
	Merged []string
}

// PullLink is a pull request already recorded, with the issue it is on.
type PullLink struct {
	IssueID    string
	ProjectKey string
	Number     int // the issue's number
	State      string
	// SeenAt is the time GitHub put on the pull request when its state was
	// last read from a delivery. It is zero for one only an agent reported.
	SeenAt time.Time
}

// IssueRow is an issue as a list shows it.
type IssueRow struct {
	Issue     domain.Issue // Description and Criteria are left empty
	BlockedBy []string     // keys of blockers that are not Done
	// HiddenBlockers counts the blockers that are not Done and are in a
	// project the one asking cannot open. Nothing else is said of them.
	HiddenBlockers int
	// ClaimedBy is the agent holding the issue, or "". Waiting is set while
	// that agent waits for a person to answer its question.
	ClaimedBy string
	Waiting   bool
}

// RunOut is a claim whose time has passed, with the key of its issue.
type RunOut struct {
	Claim      domain.Claim
	ProjectKey string
	Number     int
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
	// Members lists everybody, those whose access ended among them, because
	// history names them. The projects on each are those the one asking can
	// open too.
	Members() ([]domain.Member, error)
	// LockWorkspace has changes to people's access made one after another.
	// Call it before anything else is held.
	LockWorkspace() error
	// LockMember holds one member's row to change it. It waits for another
	// change to them, and for whatever an agent is doing at the moment. Call
	// it before any issue is held.
	LockMember(id string) error
	// IsHere reports whether a member's access stands at this moment.
	IsHere(id string) (bool, error)
	// StandsStill is IsHere, and keeps it so until the transaction ends. One
	// transaction at a time has a member stand still, and those who want the
	// same row have it in the order they came. Call it before any issue is
	// held.
	StandsStill(id string) (bool, error)
	// HasWritten reports whether anything in the workspace carries a member's
	// name as the one who wrote or approved it.
	HasWritten(id string) (bool, error)
	// SignIn records that a member opened the workspace for the first time.
	// It reports false when there was nothing to record.
	SignIn(m domain.Member, now time.Time) (bool, error)
	// InsertMember stores a member and the projects they open.
	InsertMember(m domain.Member) (domain.Member, error)
	// UpdateAccess stores a member's sign-in, role, projects and whether
	// their access has ended. m.Version is one more than what was read, and
	// nothing is stored when the member has changed since.
	UpdateAccess(m domain.Member) error
	// InsertLink stores a link. The member has the account it makes from then
	// on, and history says who made it: the database does both.
	InsertLink(l domain.Link) error
	InsertAccessEvent(e domain.AccessEvent) error
	// AccessEvents lists the changes to one member's access, newest first:
	// at most limit of them, from before the one numbered before, or from the
	// newest when that is 0.
	AccessEvents(memberID string, before, limit int) ([]domain.AccessEvent, error)

	Projects() ([]domain.Project, error)
	ProjectByKey(key string) (domain.Project, error)
	InsertProject(p domain.Project) (domain.Project, error)
	// AllocateNumbers reserves n issue numbers and returns the first.
	AllocateNumbers(projectID string, n int) (int, error)

	InsertIssue(i domain.Issue) (domain.Issue, error)
	// IssueByKey loads one issue. With lock set, the row is held until the
	// transaction ends, so a check and the write after it cannot be split.
	IssueByKey(projectKey string, number int, lock bool) (domain.Issue, error)
	// IssueByID is IssueByKey for a caller that has the id, with the lock.
	IssueByID(id string) (domain.Issue, error)
	UpdateIssue(i domain.Issue) error
	ListIssues(projectID string, f ListFilter) ([]IssueRow, error)
	CountIssues(projectID, query string) (map[domain.Status]int, error)
	ImportedIssues(projectID string) (map[string]int, error)

	// Blockers lists the blockers the one asking can open, and counts the
	// others that are not Done.
	Blockers(issueID string) (seen []BlockerRef, hidden int, err error)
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
	// PauseClaim stops a claim's time while its agent waits for an answer.
	PauseClaim(issueID string) error
	// ResumeClaim ends the pause and gives the claim a new end.
	ResumeClaim(issueID string, until time.Time) error
	// RenewClaim gives the claim an agent holds a new end. A claim that is
	// paused, or whose time has already passed, is left as it is: running
	// out is not undone by coming back.
	RenewClaim(agentID string, now, until time.Time) error
	// RunOutClaims lists the claims whose time has passed, in a fixed order.
	// Only issues the one asking can open are among them.
	RunOutClaims(now time.Time) ([]RunOut, error)
	// EndingClaims runs fn as the end of claims that ran out, and as nobody's
	// doing: the one whose request noticed may be somebody who only reads.
	// The database lets fn end a claim that is over by now, return its issue to Ready and say so
	// in history, and refuses anything else it tries to write.
	EndingClaims(now time.Time, fn func() error) error
	// LockRunOutClaim holds the claim on an issue if its time has still
	// passed, and reports whether it did. Call it with the issue locked.
	LockRunOutClaim(issueID string, now time.Time) (bool, error)

	// LockProposal makes this transaction the only one applying this
	// proposal until it ends. Taken before anything is read, so that the same
	// proposal sent twice at once is applied by one and seen as applied by
	// the other.
	LockProposal(proposalID string) error
	// ProposalApplied is the change already in history for this proposal:
	// the issue it wrote and who approved it. Nil when there is none.
	ProposalApplied(proposalID string) (*domain.Applied, error)
	// LinkPullRequest records a pull request for an issue, in the state it
	// names. seen is GitHub's time on it, or zero when an agent reported
	// it. It reports false when that pull request is already linked to
	// another issue.
	LinkPullRequest(issueID string, pr domain.PullRequest, seen time.Time) (bool, error)
	// PullRequestLink finds a recorded pull request, or nil.
	PullRequestLink(repository string, number int) (*PullLink, error)
	// SetPullRequestState records how a pull request stands as of seen.
	SetPullRequestState(repository string, number int, state string, seen time.Time) error
	// ProjectsLinkedTo lists the projects whose repository this is.
	ProjectsLinkedTo(repository string) ([]domain.Project, error)
	SetProjectRepository(projectID, repository string) error
	// GateReport reads the whole workspace's history.
	GateReport() (GateReport, error)
	// WorkspaceExists reports whether the workspace this transaction names
	// is there at all.
	WorkspaceExists() (bool, error)
	// RecordDelivery notes that a delivery from GitHub arrived. It reports
	// false when the same delivery was recorded before.
	RecordDelivery(id string) (first bool, err error)
	PullRequests(issueID string) ([]domain.PullRequest, error)

	// ReadyForAgents lists issues an agent may take: Ready, held by nobody,
	// claimed by nobody, and waiting on nothing unfinished. projectID may be
	// empty for every project.
	ReadyForAgents(projectID string, limit int) ([]IssueRow, error)
	// SearchIssues finds issues in every project of the workspace.
	SearchIssues(query string, limit, offset int) ([]IssueRow, error)
}
