package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/NandoSerrano85/Zentik/tracker/internal/app"
	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
)

// Agents have one way in: the MCP server. These routes answer to the MCP
// server's own secret and to nothing else. An agent's sign-in token, a
// person's token and no token at all are refused alike, before anything is
// read. The MCP server names the agent it acts for in a header; a risky
// change must also carry the sign-in token of the person who approved it,
// which is checked here and not taken on the MCP server's word.
const (
	// AgentHeader names the agent the MCP server acts for, by its subject.
	AgentHeader = "Zentik-Agent"
	// ApproverHeader carries the approving person's own bearer token.
	ApproverHeader = "Zentik-Approver"

	maxSubject = 255
	// MinMCPSecret is the shortest secret the MCP server may present.
	MinMCPSecret = 32
)

// HashMCPSecret is how the server keeps the MCP server's secret: as its
// SHA-256, so the secret itself is never in the tracker's settings.
func HashMCPSecret(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// AgentRoute is one endpoint the MCP server calls for an agent.
type AgentRoute struct {
	Method  string
	Pattern string
	// Approved routes write a risky change and need an approver's token.
	Approved bool
	handle   func(*Server, http.ResponseWriter, *http.Request, app.AgentActor) error
}

const ag = "/v1/agent"

// AgentRoutes lists every endpoint for agents. The tests walk this list:
// each route must refuse every caller but the MCP server, and must not
// reach another workspace.
func AgentRoutes() []AgentRoute {
	return []AgentRoute{
		{Method: "GET", Pattern: ag + "/me", handle: (*Server).agentMe},
		{Method: "GET", Pattern: ag + "/ready", handle: (*Server).agentReady},
		{Method: "GET", Pattern: ag + "/issues", handle: (*Server).agentSearch},
		{Method: "GET", Pattern: ag + "/issues/{issue}", handle: (*Server).agentIssue},
		{Method: "PUT", Pattern: ag + "/issues/{issue}/claim", handle: (*Server).agentClaim},
		{Method: "DELETE", Pattern: ag + "/issues/{issue}/claim", handle: (*Server).agentRelease},
		{Method: "POST", Pattern: ag + "/issues/{issue}/comments", handle: (*Server).agentComment},
		{Method: "POST", Pattern: ag + "/issues/{issue}/review", handle: (*Server).agentSubmit},
		{Method: "POST", Pattern: ag + "/issues/{issue}/question", handle: (*Server).agentAsk},
		{Method: "POST", Pattern: ag + "/changes", Approved: true, handle: (*Server).agentApply},
	}
}

var errNotMCP = &domain.Error{Kind: domain.Unauthenticated, Message: "This part of the API answers to the Zentik MCP server only."}

// fromMCP checks the caller's secret in constant time.
func (s *Server) fromMCP(r *http.Request) bool {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || len(s.MCPTokenHash) != sha256.Size {
		return false
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return subtle.ConstantTimeCompare(sum[:], s.MCPTokenHash) == 1
}

func (s *Server) wrapAgent(rt AgentRoute) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		sw.Header().Set("Cache-Control", "no-store")
		defer func() {
			if p := recover(); p != nil {
				s.Log.Error("panic in handler", "route", rt.Pattern, "panic", p)
				writeError(sw, errors.New("panic"))
			}
			s.Log.Info("request", "method", rt.Method, "route", rt.Pattern, "status", sw.status, "ms", time.Since(start).Milliseconds())
		}()
		err := func() error {
			if !s.fromMCP(r) {
				return errNotMCP
			}
			subject := r.Header.Get(AgentHeader)
			if subject == "" || len(subject) > maxSubject || !utf8.ValidString(subject) {
				return domain.NotFoundf("No agent has that sign-in.")
			}
			agent, err := s.Service.AgentBySubject(r.Context(), subject)
			if err != nil {
				return err
			}
			return rt.handle(s, sw, r, agent)
		}()
		if err != nil {
			var de *domain.Error
			if !errors.As(err, &de) && !errors.Is(err, context.Canceled) {
				s.Log.Error("request failed", "route", rt.Pattern, "error", err.Error())
			}
			writeError(sw, err)
		}
	})
}

func (s *Server) agentMe(w http.ResponseWriter, r *http.Request, a app.AgentActor) error {
	v, err := s.Service.AgentWorkspace(r.Context(), a)
	if err != nil {
		return err
	}
	out := struct {
		Workspace workspaceJSON `json:"workspace"`
		Me        memberJSON    `json:"me"`
		Members   []memberJSON  `json:"members"`
		Projects  []projectJSON `json:"projects"`
	}{workspaceJSON{v.Workspace.Slug, v.Workspace.Name}, member(v.Me), []memberJSON{}, []projectJSON{}}
	for _, m := range v.Members {
		out.Members = append(out.Members, member(m))
	}
	for _, p := range v.Projects {
		out.Projects = append(out.Projects, projectJSON{p.Key, p.Name})
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func number(r *http.Request, name string) (int, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, domain.Invalidf(name, "Use a whole number for %s.", name)
	}
	return n, nil
}

func (s *Server) agentReady(w http.ResponseWriter, r *http.Request, a app.AgentActor) error {
	limit, err := number(r, "limit")
	if err != nil {
		return err
	}
	rows, err := s.Service.ReadyForAgents(r.Context(), a, r.URL.Query().Get("project"), limit)
	if err != nil {
		return err
	}
	out := []issueRowJSON{}
	for _, row := range rows {
		out = append(out, issueRow(row.Issue, row.BlockedBy, row.ClaimedBy, row.Waiting))
	}
	writeJSON(w, http.StatusOK, map[string]any{"issues": out})
	return nil
}

func (s *Server) agentSearch(w http.ResponseWriter, r *http.Request, a app.AgentActor) error {
	limit, err := number(r, "limit")
	if err != nil {
		return err
	}
	offset, err := number(r, "offset")
	if err != nil {
		return err
	}
	rows, err := s.Service.SearchForAgent(r.Context(), a, r.URL.Query().Get("q"), limit, offset)
	if err != nil {
		return err
	}
	out := []issueRowJSON{}
	for _, row := range rows {
		out = append(out, issueRow(row.Issue, row.BlockedBy, row.ClaimedBy, row.Waiting))
	}
	writeJSON(w, http.StatusOK, map[string]any{"issues": out})
	return nil
}

func (s *Server) agentIssue(w http.ResponseWriter, r *http.Request, a app.AgentActor) error {
	v, err := s.Service.IssueForAgent(r.Context(), a, r.PathValue("issue"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, issue(v))
	return nil
}

func (s *Server) agentClaim(w http.ResponseWriter, r *http.Request, a app.AgentActor) error {
	v, err := s.Service.Claim(r.Context(), a, r.PathValue("issue"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, issue(v))
	return nil
}

func (s *Server) agentRelease(w http.ResponseWriter, r *http.Request, a app.AgentActor) error {
	v, err := s.Service.Release(r.Context(), a, r.PathValue("issue"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, issue(v))
	return nil
}

func (s *Server) agentComment(w http.ResponseWriter, r *http.Request, a app.AgentActor) error {
	var in struct {
		Text string `json:"text"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	v, err := s.Service.CommentAsAgent(r.Context(), a, r.PathValue("issue"), in.Text)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, issue(v))
	return nil
}

func (s *Server) agentSubmit(w http.ResponseWriter, r *http.Request, a app.AgentActor) error {
	var in struct {
		PullRequest string `json:"pull_request"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	v, err := s.Service.SubmitForReview(r.Context(), a, r.PathValue("issue"), in.PullRequest)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, issue(v))
	return nil
}

func (s *Server) agentAsk(w http.ResponseWriter, r *http.Request, a app.AgentActor) error {
	var in struct {
		Question string `json:"question"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	v, err := s.Service.Ask(r.Context(), a, r.PathValue("issue"), in.Question)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, issue(v))
	return nil
}

// fieldsJSON is the fields a proposal may set, or the values it expects.
// A field that is absent is not part of the proposal; null means "none".
type fieldsJSON map[string]json.RawMessage

// agentApply writes a change a person approved. The approver is whoever
// their own token says they are; the MCP server cannot name one.
func (s *Server) agentApply(w http.ResponseWriter, r *http.Request, a app.AgentActor) error {
	approver := domain.Identity{}
	if scheme, token, ok := strings.Cut(r.Header.Get(ApproverHeader), " "); ok && strings.EqualFold(scheme, "Bearer") && token != "" {
		// A token that fails leaves the approver empty, and the change is
		// refused for having none.
		if id, err := s.Verifier.Verify(r.Context(), strings.TrimSpace(token)); err == nil {
			approver = id
		}
	}
	var in struct {
		ProposalID string     `json:"proposal_id"`
		Kind       string     `json:"kind"`
		Project    string     `json:"project"`
		Issue      string     `json:"issue"`
		Blocker    string     `json:"blocker"`
		Set        fieldsJSON `json:"set"`
		Expect     fieldsJSON `json:"expect"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	p := domain.Proposed{ProposalID: in.ProposalID, Kind: in.Kind, Project: in.Project, Issue: in.Issue, Blocker: in.Blocker}
	for field, value := range in.Set {
		var err error
		switch field {
		case "title":
			err = strict(value, &p.Title)
		case "description":
			p.Description = new(string)
			err = strict(value, p.Description)
		case "criteria":
			p.Criteria = new([]domain.Criterion)
			err = strict(value, p.Criteria)
		case "priority":
			p.Priority = new(domain.Priority)
			err = nullable(value, (*string)(p.Priority))
		case "assignee_id":
			p.AssigneeID = new(string)
			err = nullable(value, p.AssigneeID)
		default:
			return domain.Invalidf(field, "A proposal cannot set a field called that. It can set title (on a new issue), description, criteria, priority and assignee_id.")
		}
		if err != nil {
			return domain.Invalidf(field, "The value for %s is not the kind this endpoint expects.", field)
		}
	}
	for field, value := range in.Expect {
		var err error
		switch field {
		case "status":
			p.Expect.Status = new(domain.Status)
			err = strict(value, (*string)(p.Expect.Status))
		case "description":
			p.Expect.Description = new(string)
			err = strict(value, p.Expect.Description)
		case "criteria":
			p.Expect.Criteria = new([]domain.Criterion)
			err = strict(value, p.Expect.Criteria)
		case "priority":
			p.Expect.Priority = new(domain.Priority)
			err = nullable(value, (*string)(p.Expect.Priority))
		case "assignee_id":
			p.Expect.AssigneeID = new(string)
			err = nullable(value, p.Expect.AssigneeID)
		default:
			return domain.Invalidf(field, "A proposal cannot expect a field called that.")
		}
		if err != nil {
			return domain.Invalidf(field, "The expected value for %s is not the kind this endpoint expects.", field)
		}
	}
	v, err := s.Service.ApplyApproved(r.Context(), a, approver, p)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, issue(v))
	return nil
}
