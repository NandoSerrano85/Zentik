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
		Number int     `json:"number"`
		State  string  `json:"state"`
		Merged bool    `json:"merged"`
		Draft  bool    `json:"draft"`
		Title  string  `json:"title"`
		Body   *string `json:"body"`
		Head   struct {
			Ref  string      `json:"ref"`
			Repo *repository `json:"repo"`
		} `json:"head"`
	} `json:"pull_request"`
	Review *struct {
		State string `json:"state"`
	} `json:"review"`
	Repository repository `json:"repository"`
	Sender     struct {
		Login string `json:"login"`
	} `json:"sender"`
}

// Parse reads one delivery. event is GitHub's name for it, from the
// X-GitHub-Event header. A delivery the tracker does not act on (a ping, a
// push, a comment, an action it has no rule for) gives nil and no error. A
// body that is not what GitHub sends for that event is an error.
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
	ev := &domain.PullRequestEvent{Repository: repo, Number: pr.Number, State: "open", Draft: pr.Draft, Login: domain.GitHubLogin(p.Sender.Login)}
	switch {
	case pr.Merged:
		ev.State = "merged"
	case pr.State == "closed":
		ev.State = "closed"
	}
	// A branch in another repository, or in one that is gone, is a fork's.
	ev.FromFork = pr.Head.Repo == nil || !strings.EqualFold(pr.Head.Repo.FullName, p.Repository.FullName)
	ev.Texts = []string{pr.Title, pr.Head.Ref}
	if pr.Body != nil {
		ev.Texts = append(ev.Texts, *pr.Body)
	}
	switch event + "/" + p.Action {
	case "pull_request/opened", "pull_request/reopened", "pull_request/ready_for_review":
		ev.Action = domain.PullOpened
	case "pull_request/edited":
		ev.Action = domain.PullSeen
	case "pull_request/closed":
		ev.Action = domain.PullClosed
	case "pull_request_review/submitted":
		if p.Review == nil || !strings.EqualFold(p.Review.State, "changes_requested") {
			return nil, nil
		}
		ev.Action = domain.PullChangesRequested
	default:
		return nil, nil
	}
	return ev, nil
}
