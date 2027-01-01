// Package httpapi serves the tracker over HTTP, for the web app. People's
// browsers never call it directly, and agents are refused.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/NandoSerrano85/Zentik/tracker/internal/app"
	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
	"github.com/NandoSerrano85/Zentik/tracker/internal/ports"
)

const (
	maxJSONBody   = 1 << 20  // 1 MiB
	maxImportBody = 20 << 20 // 20 MiB
)

type Server struct {
	Service  *app.Service
	Verifier ports.IdentityVerifier
	Log      *slog.Logger
	// ParseJiraCSV reads a Jira export. It is an adapter of its own, handed
	// in so that this one does not depend on it.
	ParseJiraCSV func(io.Reader) (app.ImportFile, error)
	// Ready reports whether the database answers.
	Ready func(context.Context) error
	// MCPTokenHash is the SHA-256 of the secret the MCP server presents.
	// The routes for agents answer to that secret and to nothing else. When
	// it is empty they refuse everyone.
	MCPTokenHash []byte
	// GitHubSecret is the server's secret for GitHub. Each workspace's
	// webhook secret is derived from it (github.WorkspaceSecret); GitHub is
	// never given this one. Unlike the MCP server's secret it cannot be
	// kept as a hash: checking a signature needs the secret itself. Empty
	// means the address for GitHub refuses everyone.
	GitHubSecret []byte
}

// Route is one endpoint. Scoped routes live under a workspace and only ever
// see that workspace's data.
type Route struct {
	Method  string
	Pattern string
	Scoped  bool
	open    func(*Server, http.ResponseWriter, *http.Request, domain.Identity) error
	scoped  func(*Server, http.ResponseWriter, *http.Request, app.Actor) error
}

const ws = "/v1/workspaces/{workspace}"

// Routes lists every endpoint that needs a signed-in person. The tenancy
// tests walk this list, so a new route cannot be added without a test that
// tries it from another workspace.
func Routes() []Route {
	return []Route{
		{Method: "GET", Pattern: "/v1/me", open: (*Server).me},
		{Method: "POST", Pattern: "/v1/workspaces", open: (*Server).createWorkspace},
		{Method: "GET", Pattern: ws, Scoped: true, scoped: (*Server).workspace},
		{Method: "GET", Pattern: ws + "/people", Scoped: true, scoped: (*Server).people},
		{Method: "POST", Pattern: ws + "/people", Scoped: true, scoped: (*Server).addPerson},
		{Method: "PATCH", Pattern: ws + "/people/{member}", Scoped: true, scoped: (*Server).changePerson},
		{Method: "POST", Pattern: ws + "/people/{member}/link", Scoped: true, scoped: (*Server).makeLink},
		{Method: "GET", Pattern: ws + "/people/{member}/history", Scoped: true, scoped: (*Server).accessHistory},
		{Method: "POST", Pattern: ws + "/projects", Scoped: true, scoped: (*Server).createProject},
		{Method: "GET", Pattern: ws + "/projects/{project}/issues", Scoped: true, scoped: (*Server).listIssues},
		{Method: "POST", Pattern: ws + "/projects/{project}/issues", Scoped: true, scoped: (*Server).createIssue},
		{Method: "POST", Pattern: ws + "/projects/{project}/imports/jira-csv", Scoped: true, scoped: (*Server).importJira},
		{Method: "GET", Pattern: ws + "/issues/{issue}", Scoped: true, scoped: (*Server).getIssue},
		{Method: "PATCH", Pattern: ws + "/issues/{issue}", Scoped: true, scoped: (*Server).updateIssue},
		{Method: "GET", Pattern: ws + "/proposals/{proposal}", Scoped: true, scoped: (*Server).proposalWritten},
		{Method: "PUT", Pattern: ws + "/issues/{issue}/blockers/{blocker}", Scoped: true, scoped: (*Server).addBlocker},
		{Method: "DELETE", Pattern: ws + "/issues/{issue}/blockers/{blocker}", Scoped: true, scoped: (*Server).removeBlocker},
		{Method: "POST", Pattern: ws + "/issues/{issue}/comments", Scoped: true, scoped: (*Server).addComment},
		{Method: "DELETE", Pattern: ws + "/issues/{issue}/claim", Scoped: true, scoped: (*Server).takeBack},
		{Method: "POST", Pattern: ws + "/issues/{issue}/answer", Scoped: true, scoped: (*Server).answer},
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if s.Ready != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			if err := s.Ready(ctx); err != nil {
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "the database is not answering"})
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	for _, rt := range Routes() {
		mux.Handle(rt.Method+" "+rt.Pattern, s.wrap(rt))
	}
	for _, rt := range AgentRoutes() {
		mux.Handle(rt.Method+" "+rt.Pattern, s.wrapAgent(rt))
	}
	for _, rt := range SignInRoutes() {
		mux.Handle(rt.Method+" "+rt.Pattern, s.wrapSignIn(rt))
	}
	mux.HandleFunc("POST "+GitHubPattern, s.fromGitHub)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, domain.NotFoundf("There is nothing at this address."))
	})
	return mux
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

// wrap signs the caller in, resolves the workspace for scoped routes, and
// turns whatever the handler returns into one reply.
func (s *Server) wrap(rt Route) http.Handler {
	return s.reply(rt.Method, rt.Pattern, func(w http.ResponseWriter, r *http.Request) error {
		id, err := s.identify(r)
		if err != nil {
			return err
		}
		if !rt.Scoped {
			return rt.open(s, w, r, id)
		}
		actor, err := s.Service.ActorIn(r.Context(), id, r.PathValue("workspace"))
		if err != nil {
			return err
		}
		return rt.scoped(s, w, r, actor)
	})
}

// reply logs a request by its route, never by what it carried, and writes
// the refusal when there is one.
func (s *Server) reply(method, pattern string, handle func(http.ResponseWriter, *http.Request) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		sw.Header().Set("Cache-Control", "no-store")
		defer func() {
			if p := recover(); p != nil {
				s.Log.Error("panic in handler", "route", pattern, "panic", p)
				writeError(sw, errors.New("panic"))
			}
			s.Log.Info("request", "method", method, "route", pattern, "status", sw.status, "ms", time.Since(start).Milliseconds())
		}()
		if err := handle(sw, r); err != nil {
			var de *domain.Error
			if !errors.As(err, &de) && !errors.Is(err, context.Canceled) {
				s.Log.Error("request failed", "route", pattern, "error", err.Error())
			}
			writeError(sw, err)
		}
	})
}

func (s *Server) identify(r *http.Request) (domain.Identity, error) {
	refused := domain.Unauthenticatedf("Sign in first.")
	token := bearer(r)
	if token == "" {
		return domain.Identity{}, refused
	}
	id, err := s.Verifier.Verify(r.Context(), token)
	if err == nil && id.Subject != "" {
		return id, nil
	}
	// A session is looked up. When that cannot be done just now, nobody is
	// told that they are signed out.
	var de *domain.Error
	if _, looked := s.Verifier.(*app.Service); looked && err != nil && !(errors.As(err, &de) && de.Kind == domain.Unauthenticated) {
		return domain.Identity{}, err
	}
	return domain.Identity{}, refused
}

func bearer(r *http.Request) string {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimSpace(token)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type errorBody struct {
	Code    string `json:"code"`
	Field   string `json:"field,omitempty"`
	Message string `json:"message"`
	// On the refusal of a proposal already applied: what it wrote, and who
	// approved it.
	Issue      string `json:"issue,omitempty"`
	ApprovedBy string `json:"approved_by,omitempty"`
}

func writeError(w http.ResponseWriter, err error) {
	status, body := http.StatusInternalServerError, errorBody{Code: "internal", Message: "Something went wrong on our side. Nothing was changed. Try again in a moment."}
	var de *domain.Error
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &de):
		body = errorBody{Field: de.Field, Message: de.Message}
		if de.Applied != nil {
			body.Issue, body.ApprovedBy = de.Applied.Issue, de.Applied.By
		}
		switch de.Kind {
		case domain.Invalid:
			status, body.Code = http.StatusUnprocessableEntity, "invalid"
		case domain.NotFound:
			status, body.Code = http.StatusNotFound, "not_found"
		case domain.Conflict:
			status, body.Code = http.StatusConflict, "conflict"
		case domain.Stale:
			status, body.Code = http.StatusConflict, "stale"
		case domain.Forbidden:
			status, body.Code = http.StatusForbidden, "forbidden"
		case domain.Void:
			status, body.Code = http.StatusConflict, "void"
		case domain.Busy:
			status, body.Code = http.StatusServiceUnavailable, "busy"
			w.Header().Set("Retry-After", "1")
		case domain.Unauthenticated:
			status, body.Code = http.StatusUnauthorized, "unauthenticated"
			w.Header().Set("WWW-Authenticate", "Bearer")
		}
	case errors.As(err, &tooBig):
		status, body = http.StatusRequestEntityTooLarge, errorBody{Code: "too_large", Message: "That is too large to accept. Send less at once."}
	}
	writeJSON(w, status, map[string]errorBody{"error": body})
}

// readJSON decodes one JSON object and refuses fields it does not know, so a
// misspelt field is an error, not a silent no-op.
func readJSON(w http.ResponseWriter, r *http.Request, into any) error {
	return readJSONUpTo(maxJSONBody, w, r, into)
}

func readJSONUpTo(most int64, w http.ResponseWriter, r *http.Request, into any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, most))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return err
		}
		return domain.Invalidf("", "Send one JSON object with the fields this endpoint names.")
	}
	if dec.More() {
		return domain.Invalidf("", "Send one JSON object, with nothing after it.")
	}
	return nil
}
