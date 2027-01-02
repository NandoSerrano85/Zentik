package domain

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/secure/precis"
	"golang.org/x/text/unicode/norm"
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
	// Session is the number of the session that was shown, where sessions
	// are our own. What a member may not be reached with any more is told by
	// it. Nobody in particular showed one when it is AnySession.
	Session int64
}

// AnySession is for whoever is not held to a session: somebody signing in,
// whose session is still to begin, and an operator at the server.
const AnySession = math.MaxInt64

// SignsIn is what somebody signs in with.
type SignsIn string

const (
	ByNothing  SignsIn = ""         // they cannot
	ByProvider SignsIn = "provider" // and an agent, at the MCP server
	ByLink     SignsIn = "link"     // once they have opened it, and not before
	ByPasskey  SignsIn = "passkey"
)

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
	// Role is what a person may do. It is empty for an agent, whose rules
	// are apart: it works on the issue it holds and proposes the rest.
	Role Role
	// AllProjects says this member opens every project, those made later
	// among them. When it is false, Projects lists the keys they open.
	AllProjects bool
	Projects    []string
	// EndedAt is set once this member's access has ended. History still
	// names them.
	EndedAt *time.Time
	AddedAt time.Time
	// SignedIn says this person has opened the workspace. From then on what
	// the sign-in provider calls them cannot be changed.
	SignedIn bool
	// Version counts the changes to this member's access.
	Version int
	// SignsIn is how they sign in. Only an owner is told.
	SignsIn SignsIn
	// LinkUntil is when the link that somebody waits for stops working, which
	// may have passed. It is not set when the link was stopped before that, by
	// ending their access. Only an owner is told.
	LinkUntil *time.Time
}

// Opens reports whether this member's access stands and reaches a project.
func (m Member) Opens(projectKey string) bool {
	return m.EndedAt == nil && (m.AllProjects || slices.Contains(m.Projects, projectKey))
}

// MayHold reports whether an issue of this project can be handed to them:
// a person who can open the project and move the issue on.
func (m Member) MayHold(projectKey string) bool {
	return m.Kind == Person && m.Role.Edits() && m.Opens(projectKey)
}

func (m Member) opensWhat() string {
	if m.AllProjects {
		return EveryProject
	}
	return strings.Join(m.Projects, ", ")
}

// AccessGiven is a member's access as history records it when it is given.
func (m Member) AccessGiven() []Change { return m.AccessSince(Member{}) }

// AccessSince is what differs between this member's access and an earlier
// one, old value beside new.
func (m Member) AccessSince(was Member) []Change {
	out := []Change{}
	if was.ID != "" && was.Subject != m.Subject {
		c := Change{Field: "sign_in", New: m.Subject}
		if was.Subject != "" {
			c.Old = was.Subject
		}
		out = append(out, c)
	}
	add := func(field, before, after string) {
		if before == after {
			return
		}
		c := Change{Field: field, New: after}
		if before != "" {
			c.Old = before
		}
		out = append(out, c)
	}
	add("role", string(was.Role), string(m.Role))
	add("projects", was.opensWhat(), m.opensWhat())
	return out
}

// Role is what a person may do in a workspace. Each can do all the one
// before it can.
type Role string

const (
	RoleViewer   Role = "viewer"   // sees
	RoleMember   Role = "member"   // comments and edits
	RoleApprover Role = "approver" // decides what agents proposed
	RoleOwner    Role = "owner"    // manages people, projects and GitHub
)

func ParseRole(s string) (Role, bool) {
	switch r := Role(s); r {
	case RoleViewer, RoleMember, RoleApprover, RoleOwner:
		return r, true
	}
	return "", false
}

func (r Role) Edits() bool    { return r == RoleMember || r.Approves() }
func (r Role) Approves() bool { return r == RoleApprover || r == RoleOwner }

// CleanSubject checks the identifier the sign-in provider has for someone.
// It is compared exactly, so one that carries a space or a character nobody
// can see would never match and is refused.
func CleanSubject(field, s string) (string, error) {
	s = strings.TrimSpace(s)
	if n := utf8.RuneCountInString(s); n > MaxSubject {
		return "", Invalidf(field, "Shorten the sign-in identifier to %d characters or fewer. It has %d.", MaxSubject, n)
	}
	for _, r := range s {
		if r == utf8.RuneError || !unicode.IsGraphic(r) || unicode.IsSpace(r) || unseen(r) {
			return "", Invalidf(field, "Copy the identifier exactly as the sign-in provider shows it. It has no spaces.")
		}
	}
	return s, nil
}

// MaxSubject is the longest sign-in identifier taken: what OpenID Connect
// allows a provider to use.
const MaxSubject = 255

// AccessEvent is one change to who may do what: added to, never edited.
type AccessEvent struct {
	Number   int // counted from 1 for each member
	MemberID string
	ActorID  string
	Kind     string
	Changes  []Change
	At       time.Time
}

const (
	AccessAdded    = "added"
	AccessChanged  = "changed"
	AccessEnded    = "ended"
	AccessRestored = "restored"
)

// EveryProject is how an access event writes "opens every project".
const EveryProject = "every project"

// HiddenIssue stands in history where the key of an issue would be, when
// whoever reads cannot open that issue's project.
const HiddenIssue = "an issue you cannot open"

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

var idRE = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// ValidID reports whether s can be the id of something stored.
func ValidID(s string) bool { return idRE.MatchString(s) }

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

// CleanName takes the name of a person, an agent, a project or a workspace.
// People choose by a name whom to trust with what, so two names that look
// the same must be the same: accents are stored one way, and a character
// that shows nothing is refused.
func CleanName(field, what, s string) (string, error) {
	s = norm.NFC.String(strings.Join(strings.Fields(s), " "))
	if s == "" {
		return "", Invalidf(field, "Give %s a name.", what)
	}
	runes := []rune(s)
	shows := false // an accent or a joiner needs something to stand on
	for i, r := range runes {
		if r == utf8.RuneError || !unicode.IsGraphic(r) && !joins(runes, i) || unseen(r) {
			return "", Invalidf(field, "The name has a character in it that nobody can see. Type it rather than paste it.")
		}
		shows = shows || unicode.In(r, unicode.L, unicode.N, unicode.P, unicode.S)
	}
	if !shows {
		return "", Invalidf(field, "Nobody could read that name. Give %s one with letters in it.", what)
	}
	if n := utf8.RuneCountInString(s); n > MaxName {
		return "", Invalidf(field, "Shorten the name to %d characters or fewer. It has %d.", MaxName, n)
	}
	return s, nil
}

// unseen reports characters that count as letters or symbols and yet show
// nothing. Control and format characters are not here: they are not graphic.
func unseen(r rune) bool {
	switch r {
	case 0x034F, 0x115F, 0x1160, 0x17B4, 0x17B5, 0x2800, 0x3164, 0xFFA0, 0x13441, 0x13442, 0x1D159:
		return true
	}
	return unicode.Is(unicode.Variation_Selector, r)
}

const (
	nonJoiner = 0x200C
	joiner    = 0x200D
)

var (
	joined   = []*unicode.RangeTable{unicode.Arabic, unicode.Syriac, unicode.Devanagari, unicode.Bengali, unicode.Gurmukhi, unicode.Gujarati, unicode.Oriya, unicode.Tamil, unicode.Telugu, unicode.Kannada, unicode.Malayalam, unicode.Sinhala}
	freeform = precis.NewFreeform()
)

// joins reports a joiner that is part of how a word is written, as in
// Persian and the scripts of India. It stands between two letters of one
// such script, and where the rules for names (RFC 5892, appendix A) say that
// it changes how they are drawn. Anywhere else it shows nothing.
func joins(name []rune, i int) bool {
	isJoiner := func(r rune) bool { return r == nonJoiner || r == joiner }
	if !isJoiner(name[i]) || i == 0 || i == len(name)-1 {
		return false
	}
	// Bengali writes ra before ya with one that those rules leave out.
	if name[i] == joiner && name[i-1] == 'র' && name[i+1] == '্' {
		return true
	}
	from := i
	for from > 0 && name[from-1] != ' ' && !isJoiner(name[from-1]) {
		from--
	}
	before := i - 1
	for before > from && unicode.IsMark(name[before]) {
		before--
	}
	if !slices.ContainsFunc(joined, func(script *unicode.RangeTable) bool {
		return unicode.IsLetter(name[before]) && unicode.Is(script, name[before]) && unicode.IsLetter(name[i+1]) && unicode.Is(script, name[i+1])
	}) {
		return false
	}
	_, err := freeform.String(string(name[from : i+2]))
	return err == nil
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
