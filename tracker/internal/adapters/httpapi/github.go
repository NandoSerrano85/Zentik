package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"regexp"
	"time"

	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/github"
	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
)

// GitHubPattern is where GitHub delivers to, one address per workspace. The
// last part is the workspace's id, which the operator is given when a
// project is linked to a repository.
const GitHubPattern = "/v1/github/{workspace}"

var (
	errNotGitHub = &domain.Error{Kind: domain.Unauthenticated, Message: "This address takes deliveries signed by GitHub with this workspace's webhook secret, and nothing else."}
	uuidRE       = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	deliveryRE   = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
)

// fromGitHub takes one delivery. Nothing is believed before the signature
// is checked: not the workspace in the address, not a header, not a byte of
// the body beyond its length. With no secret configured it refuses
// everyone. The workspace in the address picks the secret the signature is
// checked against, and nothing more, until that check passes.
func (s *Server) fromGitHub(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
	sw.Header().Set("Cache-Control", "no-store")
	defer func() {
		if p := recover(); p != nil {
			s.Log.Error("panic in handler", "route", GitHubPattern, "panic", p)
			writeError(sw, errors.New("panic"))
		}
		s.Log.Info("request", "method", r.Method, "route", GitHubPattern, "status", sw.status, "ms", time.Since(start).Milliseconds())
	}()
	err := func() error {
		if len(s.GitHubSecret) < github.MinSecret {
			return errNotGitHub
		}
		body, err := io.ReadAll(http.MaxBytesReader(sw, r.Body, github.MaxBody))
		if err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				return err
			}
			return domain.Invalidf("", "The delivery could not be read.")
		}
		// Each workspace's deliveries are signed with a secret of its own,
		// so a signature made for one workspace is no signature for another.
		workspace, delivery := r.PathValue("workspace"), r.Header.Get("X-GitHub-Delivery")
		if !github.Signed(github.WorkspaceSecret(s.GitHubSecret, workspace), body, r.Header.Get("X-Hub-Signature-256")) {
			return errNotGitHub
		}
		if !uuidRE.MatchString(workspace) {
			return domain.NotFoundf("There is no workspace at this address.")
		}
		if !deliveryRE.MatchString(delivery) {
			return domain.Invalidf("", "The delivery carries no id.")
		}
		event, err := github.Parse(r.Header.Get("X-GitHub-Event"), body)
		if err != nil {
			return err
		}
		changed, err := s.Service.GitHubDelivery(r.Context(), workspace, delivery, event)
		if err != nil {
			return err
		}
		writeJSON(sw, http.StatusOK, map[string]bool{"changed": changed})
		return nil
	}()
	if err != nil {
		var de *domain.Error
		if !errors.As(err, &de) && !errors.Is(err, context.Canceled) {
			s.Log.Error("request failed", "route", GitHubPattern, "error", err.Error())
		}
		writeError(sw, err)
	}
}
