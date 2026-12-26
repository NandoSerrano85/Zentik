package domain

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// ClaimLength is how long a claim lasts without its agent doing anything.
// Anything the agent does through the MCP server starts the time again. A
// claim whose time has passed ends, and its issue returns to Ready.
const ClaimLength = 30 * time.Minute

// Claim is an agent holding an issue. One per issue, one per agent.
type Claim struct {
	IssueID   string
	AgentID   string
	ExpiresAt time.Time
	// Paused is set while the agent waits for a person to answer a question.
	Paused bool
}

// PullRequest is a pull request linked to an issue.
type PullRequest struct {
	Repository string // "owner/name"
	Number     int
	State      string // open, merged or closed
	Checks     string // none, running, passing or failing
}

func (p PullRequest) String() string { return p.Repository + "#" + strconv.Itoa(p.Number) }

const (
	MaxQuestion = 2000
	MaxAnswer   = 2000
)

// CleanQuestion checks a question an agent asks a person, or the answer.
func CleanQuestion(field, s string, max int) (string, error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if s == "" {
		return "", Invalidf(field, "Write the %s first.", field)
	}
	if !printable(s) {
		return "", Invalidf(field, "Remove the control characters from the %s.", field)
	}
	if n := utf8.RuneCountInString(s); n > max {
		return "", Invalidf(field, "Shorten the %s to %d characters or fewer. It has %d.", field, max, n)
	}
	return s, nil
}

var (
	pullURLRE  = regexp.MustCompile(`^https://github\.com/([A-Za-z0-9][A-Za-z0-9-]{0,38})/([A-Za-z0-9._-]{1,100})/pull/([1-9][0-9]{0,8})/?$`)
	pullRefRE  = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9-]{0,38})/([A-Za-z0-9._-]{1,100})#([1-9][0-9]{0,8})$`)
	proposalRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// ParsePullRequest reads "https://github.com/owner/name/pull/12" or
// "owner/name#12". Nothing is fetched: this only names the pull request.
func ParsePullRequest(s string) (PullRequest, error) {
	s = strings.TrimSpace(s)
	m := pullURLRE.FindStringSubmatch(s)
	if m == nil {
		m = pullRefRE.FindStringSubmatch(s)
	}
	if m == nil || m[2] == "." || m[2] == ".." {
		return PullRequest{}, Invalidf("pull_request", "Give the pull request as https://github.com/owner/name/pull/12 or owner/name#12.")
	}
	n, err := strconv.Atoi(m[3])
	if err != nil {
		return PullRequest{}, Invalidf("pull_request", "Give the pull request as https://github.com/owner/name/pull/12 or owner/name#12.")
	}
	// GitHub does not tell names apart by case; one spelling is kept.
	return PullRequest{Repository: strings.ToLower(m[1] + "/" + strings.TrimSuffix(m[2], ".git")), Number: n, State: "open", Checks: "none"}, nil
}

// ValidProposalID reports whether s can name a proposal in history.
func ValidProposalID(s string) bool { return proposalRE.MatchString(s) }

// The kinds of change an agent can propose. Each is one exact change.
const (
	ProposeCreate        = "create"
	ProposeClose         = "close"
	ProposeUpdate        = "update"
	ProposeAddBlocker    = "add_blocker"
	ProposeRemoveBlocker = "remove_blocker"
)

// Proposed is a change an agent proposed and a person approved, as the MCP
// server hands it over to be written. Expect holds what each field involved
// was when the agent proposed: if any of them has moved since, the proposal
// is void and nothing is written.
type Proposed struct {
	ProposalID string
	Kind       string
	Project    string // create
	Issue      string // every kind but create
	Blocker    string // add_blocker, remove_blocker

	// create
	Title string
	// create and update. A nil field is left alone.
	Description *string
	Criteria    *[]Criterion
	Priority    *Priority
	AssigneeID  *string

	Expect Expected
}

// Expected is the value each field involved had when the proposal was made.
type Expected struct {
	Status      *Status
	Description *string
	Criteria    *[]Criterion
	Priority    *Priority
	AssigneeID  *string
}

// VoidError is returned when a field a proposal touches has changed since
// the agent proposed. The agent must look again and propose again.
func VoidError(field string) *Error {
	return &Error{Kind: Void, Field: field, Message: "The " + field + " changed after this was proposed, so the proposal no longer describes the change it would make. Nothing was written."}
}

// OnlyWhatItsKindTakes refuses a proposal that carries something its kind
// does not use. Nothing is dropped in silence: what was approved is what is
// written, whole, or nothing is.
func (p Proposed) OnlyWhatItsKindTakes() error {
	fields := p.Description != nil || p.Criteria != nil || p.Priority != nil || p.AssigneeID != nil
	switch p.Kind {
	case ProposeCreate:
		if p.Issue != "" || p.Blocker != "" {
			return Invalidf("kind", "A new issue names a project, and no issue or blocker.")
		}
	case ProposeUpdate, ProposeClose:
		if p.Title != "" {
			return Invalidf("title", "A proposal cannot change a title. Only a new issue takes one.")
		}
		if p.Project != "" || p.Blocker != "" {
			return Invalidf("kind", "A change to an issue names that issue, and no project or blocker.")
		}
	case ProposeAddBlocker, ProposeRemoveBlocker:
		if p.Title != "" || fields || p.Project != "" {
			return Invalidf("kind", "A change to what blocks an issue names the two issues and sets nothing else.")
		}
	}
	return nil
}
