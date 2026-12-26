package domain

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Status is one of five, the same for people and agents. They cannot be
// changed or added to.
type Status string

const (
	Backlog    Status = "backlog"
	Ready      Status = "ready"
	InProgress Status = "in_progress"
	InReview   Status = "in_review"
	Done       Status = "done"
)

// Statuses lists the five in the order work moves through them.
var Statuses = []Status{Backlog, Ready, InProgress, InReview, Done}

func ParseStatus(s string) (Status, bool) {
	for _, st := range Statuses {
		if string(st) == s {
			return st, true
		}
	}
	return "", false
}

func (s Status) Label() string {
	switch s {
	case Backlog:
		return "Backlog"
	case Ready:
		return "Ready"
	case InProgress:
		return "In progress"
	case InReview:
		return "In review"
	case Done:
		return "Done"
	}
	return string(s)
}

// Priority is optional. The empty value means "not set".
type Priority string

const (
	NoPriority Priority = ""
	Urgent     Priority = "urgent"
	High       Priority = "high"
	Medium     Priority = "medium"
	Low        Priority = "low"
)

func ParsePriority(s string) (Priority, bool) {
	switch Priority(s) {
	case NoPriority, Urgent, High, Medium, Low:
		return Priority(s), true
	}
	return "", false
}

type MemberKind string

const (
	Person MemberKind = "person"
	Agent  MemberKind = "agent"
)

// Identity is who a verified token says is calling.
type Identity struct {
	Subject string
	Name    string
}

type Workspace struct {
	ID   string
	Slug string
	Name string
}

type Member struct {
	ID          string
	WorkspaceID string
	Kind        MemberKind
	Name        string
	Subject     string
	// Approver says this person may decide on an agent's proposal. Always
	// false for an agent.
	Approver bool
}

type Project struct {
	ID          string
	WorkspaceID string
	Key         string
	Name        string
	// Repository is the GitHub repository whose pull requests count for
	// this project, as "owner/name", or "".
	Repository string
}

// Criterion is one acceptance criterion: what an agent works to and what a
// reviewer checks.
type Criterion struct {
	Text string `json:"text"`
	Done bool   `json:"done"`
}

type Issue struct {
	ID              string
	WorkspaceID     string
	ProjectID       string
	ProjectKey      string
	Number          int
	Title           string
	Description     string
	Criteria        []Criterion
	Status          Status
	Priority        Priority
	AssigneeID      string // empty when nobody holds it
	Version         int
	ImportedFrom    string
	CreatedAt       time.Time
	UpdatedAt       time.Time
	StatusChangedAt time.Time
}

func (i Issue) Key() string { return IssueKey(i.ProjectKey, i.Number) }

func IssueKey(projectKey string, number int) string {
	return projectKey + "-" + strconv.Itoa(number)
}

var (
	projectKeyRE = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}$`)
	issueKeyRE   = regexp.MustCompile(`^([A-Z][A-Z0-9]{1,9})-([1-9][0-9]{0,8})$`)
	slugRE       = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$`)
)

// ParseIssueKey splits "CHK-146" into "CHK" and 146. Lower case is accepted.
func ParseIssueKey(s string) (projectKey string, number int, ok bool) {
	m := issueKeyRE.FindStringSubmatch(strings.ToUpper(strings.TrimSpace(s)))
	if m == nil {
		return "", 0, false
	}
	n, err := strconv.Atoi(m[2])
	if err != nil {
		return "", 0, false
	}
	return m[1], n, true
}

const (
	MaxTitle       = 255
	MaxDescription = 50000
	MaxCriteria    = 50
	MaxCriterion   = 500
	MaxComment     = 10000
	MaxName        = 80
)

// CleanTitle trims a title and folds any run of white space, line breaks
// included, to one space.
func CleanTitle(s string) (string, error) {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return "", Invalidf("title", "Give the issue a title.")
	}
	if n := utf8.RuneCountInString(s); n > MaxTitle {
		return "", Invalidf("title", "Shorten the title to %d characters or fewer. It has %d.", MaxTitle, n)
	}
	return s, nil
}

func CleanDescription(s string) (string, error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if !printable(s) {
		return "", Invalidf("description", "Remove the control characters from the description.")
	}
	if n := utf8.RuneCountInString(s); n > MaxDescription {
		return "", Invalidf("description", "Shorten the description to %d characters or fewer. It has %d.", MaxDescription, n)
	}
	return s, nil
}

// CleanCriteria trims each criterion and drops the empty ones.
func CleanCriteria(in []Criterion) ([]Criterion, error) {
	out := make([]Criterion, 0, len(in))
	for _, c := range in {
		text := strings.Join(strings.Fields(c.Text), " ")
		if text == "" {
			continue
		}
		if n := utf8.RuneCountInString(text); n > MaxCriterion {
			return nil, Invalidf("criteria", "Shorten each criterion to %d characters or fewer. One has %d.", MaxCriterion, n)
		}
		out = append(out, Criterion{Text: text, Done: c.Done})
	}
	if len(out) > MaxCriteria {
		return nil, Invalidf("criteria", "Keep to %d criteria or fewer. There are %d.", MaxCriteria, len(out))
	}
	return out, nil
}

func CleanComment(s string) (string, error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if s == "" {
		return "", Invalidf("text", "Write a comment first.")
	}
	if !printable(s) {
		return "", Invalidf("text", "Remove the control characters from the comment.")
	}
	if n := utf8.RuneCountInString(s); n > MaxComment {
		return "", Invalidf("text", "Shorten the comment to %d characters or fewer. It has %d.", MaxComment, n)
	}
	return s, nil
}

func CleanName(field, what, s string) (string, error) {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return "", Invalidf(field, "Give %s a name.", what)
	}
	if n := utf8.RuneCountInString(s); n > MaxName {
		return "", Invalidf(field, "Shorten the name to %d characters or fewer. It has %d.", MaxName, n)
	}
	return s, nil
}

func CleanProjectKey(s string) (string, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if !projectKeyRE.MatchString(s) {
		return "", Invalidf("key", "Use 2 to 10 letters or digits for the key, starting with a letter, such as CHK.")
	}
	return s, nil
}

func ValidSlug(s string) bool { return slugRE.MatchString(s) }

// Slugify turns a name into the part of an address that names a workspace.
func Slugify(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		default:
			if b.Len() > 0 && !dash {
				b.WriteByte('-')
				dash = true
			}
		}
		if b.Len() >= 40 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

// printable refuses control characters other than line breaks and tabs.
// Issue text is shown to people and handed to agents; neither should receive
// characters that cannot be seen.
func printable(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r == '\n' || r == '\t' {
			continue
		}
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// Change is one field of one event: what it was and what it became.
type Change struct {
	Field string `json:"field"`
	Old   any    `json:"old"`
	New   any    `json:"new"`
}

// Event kinds. An event is written for every change and is never edited.
const (
	EventCreated        = "created"
	EventImported       = "imported"
	EventChanged        = "changed"
	EventBlockerAdded   = "blocker_added"
	EventBlockerRemoved = "blocker_removed"
	EventClaimed        = "claimed"
	EventReleased       = "released"
	EventTakenBack      = "taken_back"
	EventSubmitted      = "submitted"
	EventAsked          = "asked"
	EventAnswered       = "answered"
	// EventExpired: an agent's claim ran out. Its actor is that agent.
	EventExpired = "expired"
)

type Event struct {
	ID      int64
	IssueID string
	// ActorID is the member who acted. It is empty on what GitHub reported,
	// and only there; GitHubLogin then says who acted on GitHub, if known.
	ActorID     string
	GitHubLogin string
	Kind        string
	Changes     []Change
	At          time.Time
	// ApproverID and ProposalID are set together, on a change an agent
	// proposed and a person approved.
	ApproverID string
	ProposalID string
}

type Comment struct {
	ID       string
	IssueID  string
	AuthorID string
	Text     string
	At       time.Time
}

// Patch is a set of fields to change on an issue. A nil field is left alone.
type Patch struct {
	Title       *string
	Description *string
	Criteria    *[]Criterion
	Status      *Status
	Priority    *Priority
	AssigneeID  *string // points at "" to hand the issue back to nobody
}

// Apply changes the issue and returns what changed, old value beside new.
// Nothing is returned, and the version is kept, when the patch matches the
// issue as it stands.
func (i *Issue) Apply(p Patch, now time.Time) ([]Change, error) {
	next, changes, err := i.applied(p, now)
	if err != nil {
		return nil, err
	}
	*i = next
	return changes, nil
}

// applied works on a copy, so a refused patch leaves the issue untouched.
func (orig *Issue) applied(p Patch, now time.Time) (Issue, []Change, error) {
	next := *orig
	i := &next
	var changes []Change
	if p.Title != nil {
		t, err := CleanTitle(*p.Title)
		if err != nil {
			return next, nil, err
		}
		if t != i.Title {
			changes = append(changes, Change{"title", i.Title, t})
			i.Title = t
		}
	}
	if p.Description != nil {
		d, err := CleanDescription(*p.Description)
		if err != nil {
			return next, nil, err
		}
		if d != i.Description {
			changes = append(changes, Change{"description", i.Description, d})
			i.Description = d
		}
	}
	if p.Criteria != nil {
		c, err := CleanCriteria(*p.Criteria)
		if err != nil {
			return next, nil, err
		}
		if !sameCriteria(c, i.Criteria) {
			changes = append(changes, Change{"criteria", i.Criteria, c})
			i.Criteria = c
		}
	}
	if p.AssigneeID != nil && *p.AssigneeID != i.AssigneeID {
		changes = append(changes, Change{"assignee", orNil(i.AssigneeID), orNil(*p.AssigneeID)})
		i.AssigneeID = *p.AssigneeID
	}
	if p.Status != nil && *p.Status != i.Status {
		if _, ok := ParseStatus(string(*p.Status)); !ok {
			return next, nil, Invalidf("status", "Choose one of the five statuses: backlog, ready, in_progress, in_review or done.")
		}
		changes = append(changes, Change{"status", string(i.Status), string(*p.Status)})
		i.Status = *p.Status
		i.StatusChangedAt = now
	}
	if p.Priority != nil && *p.Priority != i.Priority {
		if _, ok := ParsePriority(string(*p.Priority)); !ok {
			return next, nil, Invalidf("priority", "Choose urgent, high, medium or low, or leave the priority unset.")
		}
		changes = append(changes, Change{"priority", orNil(string(i.Priority)), orNil(string(*p.Priority))})
		i.Priority = *p.Priority
	}
	if len(changes) > 0 {
		i.Version++
		i.UpdatedAt = now
	}
	return next, changes, nil
}

func sameCriteria(a, b []Criterion) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if a[k] != b[k] {
			return false
		}
	}
	return true
}

func orNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// StaleError is returned when an edit was based on an older version of the
// issue than the one stored.
func StaleError(key string) *Error {
	return &Error{Kind: Stale, Message: fmt.Sprintf("%s changed while you were editing it. Nothing was saved. Check the current values and try again.", key)}
}
