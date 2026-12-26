package domain

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// What GitHub reported, as the kinds history records. An event of one of
// these kinds has no member as its actor.
const (
	EventPullOpened       = "pull_request_opened"
	EventPullMerged       = "pull_request_merged"
	EventPullClosed       = "pull_request_closed"
	EventChangesRequested = "changes_requested"
)

// What a delivery says happened to a pull request.
const (
	PullOpened           = "opened"            // opened
	PullReady            = "ready"             // reopened, or made ready for review: it moves an issue as opening does
	PullEdited           = "edited"            // its title or description changed: it may link itself
	PullClosed           = "closed"            // closed, merged or not: State says which
	PullChangesRequested = "changes_requested" // a review by someone with a say in the repository asked for changes
	PullOther            = "other"             // anything else about it: only how it stands is read
)

// PullRequestEvent is one delivery from GitHub, reduced to what the tracker
// acts on. Every string in it came from outside. Repository and Login were
// checked against the shapes GitHub allows; Texts are only ever searched
// for issue keys and are never stored or shown.
type PullRequestEvent struct {
	Action     string
	Repository string // "owner/name" of the repository the pull request is in
	Number     int
	State      string // open, merged or closed: what the pull request is now
	// UpdatedAt is the time GitHub put on the pull request. Deliveries can
	// arrive late and out of order; one older than what is already known
	// is not news.
	UpdatedAt time.Time
	// Draft is set while the pull request is not yet offered for review.
	Draft bool
	// FromFork is set when the branch lives in another repository. Anyone
	// can open such a pull request, so it links nothing and moves nothing.
	FromFork bool
	// Texts are where an issue key may be named, most telling first: the
	// title, then the branch. The description is not read: it is where
	// other issues are mentioned in passing.
	Texts []string
	Login string // who acted on GitHub, or ""
}

var (
	repositoryRE  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}$`)
	githubLoginRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}(\[bot\])?$`)
	// A key with nothing wordlike on either side: "CHK-12", "chk-12-retry",
	// "fix/CHK-12". Not "XCHK-12" and not "CHK-123" read as CHK-12.
	keyInTextRE = regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9])([A-Z][A-Z0-9]{1,9})-([1-9][0-9]{0,8})(?:[^A-Za-z0-9]|$)`)
)

// ParseRepository reads "owner/name" as GitHub writes it, and gives it back
// in lower case: GitHub does not tell names apart by case.
func ParseRepository(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	name := s[strings.IndexByte(s, '/')+1:]
	if !repositoryRE.MatchString(s) || name == "." || name == ".." {
		return "", Invalidf("repository", "Give the repository as owner/name, such as acme/checkout.")
	}
	return s, nil
}

// GitHubLogin keeps a login only in the shape GitHub gives one.
func GitHubLogin(s string) string {
	if githubLoginRE.MatchString(s) {
		return s
	}
	return ""
}

// Limits on what is searched for a key. A description can be long and is
// written by whoever opened the pull request.
const (
	maxKeyText = 10000
	MaxKeysIn  = 20
)

// KeyRef is an issue key found in text.
type KeyRef struct {
	Project string
	Number  int
}

// IssueKeysIn lists the issue keys a text names, in the order they appear,
// each once, and no more than MaxKeysIn of them.
func IssueKeysIn(text string) []KeyRef {
	if len(text) > maxKeyText {
		text = text[:maxKeyText]
	}
	var out []KeyRef
	seen := map[KeyRef]bool{}
	for len(text) > 0 && len(out) < MaxKeysIn {
		m := keyInTextRE.FindStringSubmatchIndex(text)
		if m == nil {
			break
		}
		n, err := strconv.Atoi(text[m[4]:m[5]])
		if ref := (KeyRef{strings.ToUpper(text[m[2]:m[3]]), n}); err == nil && !seen[ref] {
			seen[ref] = true
			out = append(out, ref)
		}
		// Start again at the character that ended this key: it may begin
		// the next one's left edge.
		text = text[m[5]:]
	}
	return out
}
