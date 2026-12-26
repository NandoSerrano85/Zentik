package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"

	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/github"
	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
)

const repo = "acme/checkout"

// id is the workspace's id, which its address for GitHub ends in.
func (tm *team) id() string {
	tm.h.t.Helper()
	actor, err := tm.h.svc.ActorIn(context.Background(), domain.Identity{Subject: tm.subject}, tm.slug)
	if err != nil {
		tm.h.t.Fatal(err)
	}
	return actor.Workspace.ID
}

// link names the repository whose pull requests count for a project.
func (tm *team) link(project, repository string) {
	tm.h.t.Helper()
	actor, err := tm.h.svc.ActorIn(context.Background(), domain.Identity{Subject: tm.subject}, tm.slug)
	if err != nil {
		tm.h.t.Fatal(err)
	}
	if _, err := tm.h.svc.LinkRepository(context.Background(), actor, project, repository); err != nil {
		tm.h.t.Fatal(err)
	}
}

// delivery is one request as GitHub would send it. A test changes any part
// before sending.
type delivery struct {
	workspace string
	id        string
	event     string
	body      []byte
	signature string // empty: sign the body with the workspace's secret
	unsigned  bool   // send no signature at all
}

func (h *harness) send(d delivery) reply {
	req := httptest.NewRequest("POST", "/v1/github/"+d.workspace, bytes.NewReader(d.body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitHub-Event", d.event)
	if d.id != "" {
		req.Header.Set("X-GitHub-Delivery", d.id)
	}
	switch {
	case d.unsigned:
	case d.signature != "":
		req.Header.Set("X-Hub-Signature-256", d.signature)
	default:
		req.Header.Set("X-Hub-Signature-256", github.Sign(github.WorkspaceSecret(h.githubSecret, d.workspace), d.body))
	}
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)
	return reply{status: rec.Code, body: rec.Body.Bytes()}
}

// pull is a pull_request payload for acme/checkout, with a branch in that
// same repository. over replaces fields of the pull request itself.
func pull(action string, number int, title string, over map[string]any) map[string]any {
	pr := map[string]any{
		"number": number, "state": "open", "merged": false, "draft": false, "title": title, "body": nil,
		"head": map[string]any{"ref": "work", "repo": map[string]any{"full_name": repo}},
	}
	for k, v := range over {
		pr[k] = v
	}
	return map[string]any{"action": action, "number": number, "pull_request": pr,
		"repository": map[string]any{"full_name": repo}, "sender": map[string]any{"login": "octocat"}}
}

// review is a pull_request_review payload.
func review(state string, number int, title string) map[string]any {
	p := pull("submitted", number, title, nil)
	p["review"] = map[string]any{"state": state}
	return p
}

// deliver signs and sends a payload under a new delivery id, and wants 200.
// It reports whether the tracker says anything changed.
func (tm *team) deliver(event string, payload map[string]any) bool {
	tm.h.t.Helper()
	return tm.deliverAs(unique("delivery"), event, payload)
}

func (tm *team) deliverAs(id, event string, payload map[string]any) bool {
	tm.h.t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		tm.h.t.Fatal(err)
	}
	r := tm.h.send(delivery{workspace: tm.id(), id: id, event: event, body: body})
	if r.status != http.StatusOK {
		tm.h.t.Fatalf("delivery %s %v: status %d: %s", event, payload["action"], r.status, r.body)
	}
	return r.json(tm.h.t)["changed"] == true
}
