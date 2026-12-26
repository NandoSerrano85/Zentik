// Package github reads what GitHub delivers to a webhook. It checks that a
// delivery was signed with the secret the two sides share, and reduces the
// few events the tracker acts on to a domain value. It makes no request of
// its own: nothing here ever calls GitHub.
package github

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
)

// MinSecret is the shortest secret a webhook may be signed with.
const MinSecret = 32

// MaxBody is the largest delivery that is read. GitHub's own pull request
// payloads are a few tens of kilobytes.
const MaxBody = 1 << 20

// Signed reports whether header is GitHub's signature of body under secret:
// "sha256=" and the HMAC-SHA256 in hex. The comparison takes the same time
// whatever the header holds. With no secret, nothing is signed.
func Signed(secret, body []byte, header string) bool {
	if len(secret) < MinSecret {
		return false
	}
	given, err := hex.DecodeString(strings.TrimPrefix(header, "sha256="))
	if err != nil || !strings.HasPrefix(header, "sha256=") {
		given = nil
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	return hmac.Equal(mac.Sum(nil), given)
}

// WorkspaceSecret is the secret one workspace's webhooks are signed with.
// It is derived from the server's own secret and the workspace's id, so
// each workspace has a different one and none is stored. A repository's
// administrators can read the secret of the webhook they set up; with this
// they learn nothing that signs a delivery to any other workspace, and
// nothing that leads back to the server's secret. With no server secret
// there is none.
func WorkspaceSecret(server []byte, workspaceID string) []byte {
	if len(server) < MinSecret {
		return nil
	}
	mac := hmac.New(sha256.New, server)
	mac.Write([]byte("zentik github webhook v1\n" + workspaceID))
	return []byte(hex.EncodeToString(mac.Sum(nil)))
}

// Sign is the header GitHub would send for body. Tests and the operator's
// own checks use it.
func Sign(secret, body []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

type repository struct {
	FullName string `json:"full_name"`
}

type payload struct {
	Action      string `json:"action"`
	PullRequest *struct {
		Number    int    `json:"number"`
		State     string `json:"state"`
		Merged    bool   `json:"merged"`
		Draft     bool   `json:"draft"`
		Title     string `json:"title"`
		UpdatedAt string `json:"updated_at"`
		Head      struct {
			Ref  string      `json:"ref"`
			Repo *repository `json:"repo"`
		} `json:"head"`
	} `json:"pull_request"`
	Review *struct {
		State             string `json:"state"`
		AuthorAssociation string `json:"author_association"`
	} `json:"review"`
	Repository repository `json:"repository"`
	Sender     struct {
		Login string `json:"login"`
	} `json:"sender"`
}

// hasASay is how GitHub describes a reviewer who belongs to the repository:
// its owner, a member of the organization that owns it, or someone invited
// to it. Anyone else's review is not acted on.
var hasASay = map[string]bool{"OWNER": true, "MEMBER": true, "COLLABORATOR": true}

// Parse reads one delivery. event is GitHub's name for it, from the
// X-GitHub-Event header. A delivery that is not about a pull request (a
// ping, a push, a comment) gives nil and no error. Every delivery about one
// says how it stands, and that much is read even where the tracker has no
// rule for what happened. A body that is not what GitHub sends for that
// event is an error.
func Parse(event string, body []byte) (*domain.PullRequestEvent, error) {
	if event != "pull_request" && event != "pull_request_review" {
		return nil, nil
	}
	var p payload
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, domain.Invalidf("", "The delivery is not the JSON GitHub sends.")
	}
	if p.PullRequest == nil || p.PullRequest.Number < 1 {
		return nil, domain.Invalidf("", "The delivery names no pull request.")
	}
	repo, err := domain.ParseRepository(p.Repository.FullName)
	if err != nil {
		return nil, domain.Invalidf("", "The delivery names no repository.")
	}
	pr := p.PullRequest
	updated, err := time.Parse(time.RFC3339, pr.UpdatedAt)
	if err != nil {
		return nil, domain.Invalidf("", "The delivery does not say when the pull request last changed.")
	}
	ev := &domain.PullRequestEvent{Repository: repo, Number: pr.Number, State: "open", UpdatedAt: updated, Draft: pr.Draft, Login: domain.GitHubLogin(p.Sender.Login)}
	switch {
	case pr.Merged:
		ev.State = "merged"
	case pr.State == "closed":
		ev.State = "closed"
	}
	// A branch in another repository, or in one that is gone, is a fork's.
	ev.FromFork = pr.Head.Repo == nil || !strings.EqualFold(pr.Head.Repo.FullName, p.Repository.FullName)
	ev.Texts = []string{pr.Title, pr.Head.Ref}
	ev.Action = domain.PullOther
	switch event + "/" + p.Action {
	case "pull_request/opened":
		ev.Action = domain.PullOpened
	case "pull_request/reopened", "pull_request/ready_for_review":
		ev.Action = domain.PullReady
	case "pull_request/edited":
		ev.Action = domain.PullEdited
	case "pull_request/closed":
		ev.Action = domain.PullClosed
	case "pull_request_review/submitted":
		// On a public repository anyone with a GitHub account can submit a
		// review that asks for changes. Only one from somebody with a say
		// in the repository sends an issue back.
		if p.Review != nil && strings.EqualFold(p.Review.State, "changes_requested") && hasASay[p.Review.AuthorAssociation] {
			ev.Action = domain.PullChangesRequested
		}
	}
	return ev, nil
}
