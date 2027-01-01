package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/NandoSerrano85/Zentik/tracker/internal/app"
	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
)

type memberJSON struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Approver bool   `json:"approver"`
	// Role is what a person may do; null for an agent.
	Role *string `json:"role"`
}

// teammateJSON is a member as everybody in the workspace may see them. It
// says nothing of projects the reader cannot open.
type teammateJSON struct {
	memberJSON
	// Ended says their access is over. They are listed because history
	// names them.
	Ended bool `json:"ended"`
	// Projects lists the projects both they and the reader can open.
	Projects []string `json:"projects"`
}

type workspaceViewJSON struct {
	Workspace workspaceJSON  `json:"workspace"`
	Me        teammateJSON   `json:"me"`
	Members   []teammateJSON `json:"members"`
	Projects  []projectJSON  `json:"projects"`
}

func workspaceView(v app.WorkspaceView) workspaceViewJSON {
	teammate := func(m domain.Member) teammateJSON {
		t := teammateJSON{memberJSON: member(m), Ended: m.EndedAt != nil, Projects: []string{}}
		for _, p := range v.Projects {
			if m.Opens(p.Key) {
				t.Projects = append(t.Projects, p.Key)
			}
		}
		return t
	}
	out := workspaceViewJSON{workspaceJSON{v.Workspace.Slug, v.Workspace.Name}, teammate(v.Me), []teammateJSON{}, []projectJSON{}}
	for _, m := range v.Members {
		out.Members = append(out.Members, teammate(m))
	}
	for _, p := range v.Projects {
		out.Projects = append(out.Projects, projectJSON{p.Key, p.Name})
	}
	return out
}

type workspaceJSON struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

type projectJSON struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

type issueRowJSON struct {
	Key        string   `json:"key"`
	Number     int      `json:"number"`
	Title      string   `json:"title"`
	Status     string   `json:"status"`
	Priority   *string  `json:"priority"`
	AssigneeID *string  `json:"assignee_id"`
	BlockedBy  []string `json:"blocked_by"`
	// HiddenBlockers counts the open blockers in projects the reader cannot
	// open. The issue waits on them like on any other.
	HiddenBlockers int `json:"hidden_blockers"`
	// ClaimedBy is the agent holding the issue. Waiting is true while that
	// agent waits for a person to answer its question.
	ClaimedBy       *string   `json:"claimed_by"`
	Waiting         bool      `json:"waiting"`
	Version         int       `json:"version"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
	StatusChangedAt time.Time `json:"status_changed_at"`
}

type blockerJSON struct {
	Key    string `json:"key"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

type historyJSON struct {
	Type string `json:"type"` // "event" or "comment"
	ID   string `json:"id"`
	// ActorID is the member who acted. It is null on what GitHub reported;
	// GitHubLogin then names who acted there, when the delivery said.
	ActorID     *string         `json:"actor_id"`
	GitHubLogin string          `json:"github_login,omitempty"`
	Kind        string          `json:"kind,omitempty"`
	Changes     []domain.Change `json:"changes,omitempty"`
	Text        string          `json:"text,omitempty"`
	At          time.Time       `json:"at"`
	// ApproverID and ProposalID are present on a change an agent proposed
	// and a person approved.
	ApproverID string `json:"approver_id,omitempty"`
	ProposalID string `json:"proposal_id,omitempty"`
}

type claimJSON struct {
	AgentID string `json:"agent_id"`
	// Question is what the agent is waiting to hear about, or null.
	Question *string    `json:"question"`
	AskedAt  *time.Time `json:"asked_at"`
	// ExpiresAt is when the claim runs out unless the agent does something
	// first. Null while the claim is paused for a question.
	ExpiresAt *time.Time `json:"expires_at"`
}

type pullRequestJSON struct {
	Repository string `json:"repository"`
	Number     int    `json:"number"`
	State      string `json:"state"`
	Checks     string `json:"checks"`
}

type issueJSON struct {
	issueRowJSON
	Description  string             `json:"description"`
	Criteria     []domain.Criterion `json:"criteria"`
	Blockers     []blockerJSON      `json:"blockers"`
	ImportedFrom *string            `json:"imported_from"`
	Claim        *claimJSON         `json:"claim"`
	PullRequests []pullRequestJSON  `json:"pull_requests"`
	History      []historyJSON      `json:"history"`
}

func member(m domain.Member) memberJSON {
	return memberJSON{ID: m.ID, Name: m.Name, Kind: string(m.Kind), Approver: m.Role.Approves(), Role: ptr(string(m.Role))}
}

func ptr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func issueRow(i domain.Issue, blockedBy []string, hidden int, claimedBy string, waiting bool) issueRowJSON {
	if blockedBy == nil {
		blockedBy = []string{}
	}
	return issueRowJSON{
		Key: i.Key(), Number: i.Number, Title: i.Title, Status: string(i.Status), Priority: ptr(string(i.Priority)),
		AssigneeID: ptr(i.AssigneeID), BlockedBy: blockedBy, HiddenBlockers: hidden, ClaimedBy: ptr(claimedBy), Waiting: waiting, Version: i.Version,
		CreatedAt: i.CreatedAt, UpdatedAt: i.UpdatedAt, StatusChangedAt: i.StatusChangedAt,
	}
}

// issue builds the full view: fields, blockers, and one history of events
// and comments in the order they happened.
func issue(v app.IssueView) issueJSON {
	claimedBy, waiting := "", false
	if v.Claim != nil {
		claimedBy, waiting = v.Claim.AgentID, v.Claim.Paused
	}
	out := issueJSON{
		issueRowJSON: issueRow(v.Issue, v.OpenBlockers(), v.HiddenBlockers, claimedBy, waiting),
		Description:  v.Issue.Description,
		Criteria:     v.Issue.Criteria,
		Blockers:     []blockerJSON{},
		ImportedFrom: ptr(v.Issue.ImportedFrom),
		PullRequests: []pullRequestJSON{},
		History:      []historyJSON{},
	}
	if v.Claim != nil {
		out.Claim = &claimJSON{AgentID: v.Claim.AgentID}
		if text, at := v.Question(); text != "" {
			out.Claim.Question, out.Claim.AskedAt = &text, &at
		}
		if !v.Claim.Paused {
			until := v.Claim.ExpiresAt
			out.Claim.ExpiresAt = &until
		}
	}
	for _, p := range v.PullRequests {
		out.PullRequests = append(out.PullRequests, pullRequestJSON{p.Repository, p.Number, p.State, p.Checks})
	}
	if out.Criteria == nil {
		out.Criteria = []domain.Criterion{}
	}
	for _, b := range v.Blockers {
		out.Blockers = append(out.Blockers, blockerJSON{Key: b.Key, Title: b.Title, Status: string(b.Status)})
	}
	// An entry is numbered within its issue. The table's own ids are counted
	// over every workspace, and would tell how busy the others are.
	e, c, n := v.Events, v.Comments, 0
	for len(e) > 0 || len(c) > 0 {
		if len(c) == 0 || (len(e) > 0 && !e[0].At.After(c[0].At)) {
			n++
			out.History = append(out.History, historyJSON{Type: "event", ID: "e" + strconv.Itoa(n), ActorID: ptr(e[0].ActorID), GitHubLogin: e[0].GitHubLogin, Kind: e[0].Kind, Changes: e[0].Changes, At: e[0].At,
				ApproverID: e[0].ApproverID, ProposalID: e[0].ProposalID})
			e = e[1:]
		} else {
			out.History = append(out.History, historyJSON{Type: "comment", ID: c[0].ID, ActorID: ptr(c[0].AuthorID), Text: c[0].Text, At: c[0].At})
			c = c[1:]
		}
	}
	return out
}

func (s *Server) me(w http.ResponseWriter, r *http.Request, id domain.Identity) error {
	ms, err := s.Service.Me(r.Context(), id)
	if err != nil {
		return err
	}
	type entry struct {
		Workspace workspaceJSON `json:"workspace"`
		Member    memberJSON    `json:"member"`
	}
	out := struct {
		Name string `json:"name"`
		// SignIn is what their owner needs to add them to a workspace. It is
		// told to nobody but them, and to owners who already have it.
		SignIn     string  `json:"sign_in"`
		Workspaces []entry `json:"workspaces"`
	}{Name: id.Name, SignIn: id.Subject, Workspaces: []entry{}}
	for _, m := range ms {
		out.Workspaces = append(out.Workspaces, entry{workspaceJSON{m.Workspace.Slug, m.Workspace.Name}, member(m.Member)})
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (s *Server) createWorkspace(w http.ResponseWriter, r *http.Request, id domain.Identity) error {
	var in struct {
		Name       string `json:"name"`
		Slug       string `json:"slug"`
		MemberName string `json:"member_name"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	m, err := s.Service.CreateWorkspace(r.Context(), id, app.NewWorkspace{Name: in.Name, Slug: in.Slug, MemberName: in.MemberName})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, map[string]any{"workspace": workspaceJSON{m.Workspace.Slug, m.Workspace.Name}, "member": member(m.Member)})
	return nil
}

func (s *Server) workspace(w http.ResponseWriter, r *http.Request, a app.Actor) error {
	v, err := s.Service.Workspace(r.Context(), a)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, workspaceView(v))
	return nil
}

func (s *Server) createProject(w http.ResponseWriter, r *http.Request, a app.Actor) error {
	var in struct {
		Key  string `json:"key"`
		Name string `json:"name"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	p, err := s.Service.CreateProject(r.Context(), a, in.Key, in.Name)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, projectJSON{p.Key, p.Name})
	return nil
}

func (s *Server) listIssues(w http.ResponseWriter, r *http.Request, a app.Actor) error {
	q := app.ListQuery{Query: r.URL.Query().Get("q")}
	if v := r.URL.Query().Get("status"); v != "" {
		st, ok := domain.ParseStatus(v)
		if !ok {
			return domain.Invalidf("status", "Choose one of the five statuses: backlog, ready, in_progress, in_review or done.")
		}
		q.Status = st
	}
	for name, into := range map[string]*int{"offset": &q.Offset, "limit": &q.Limit} {
		if v := r.URL.Query().Get(name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || (name == "limit" && n == 0) {
				return domain.Invalidf(name, "Use a whole number for %s.", name)
			}
			*into = n
		}
	}
	sections, asked, err := s.Service.ListIssues(r.Context(), a, r.PathValue("project"), q)
	if err != nil {
		return err
	}
	type sectionJSON struct {
		Status string         `json:"status"`
		Total  int            `json:"total"`
		Issues []issueRowJSON `json:"issues"`
	}
	out := []sectionJSON{}
	for _, sec := range sections {
		sj := sectionJSON{Status: string(sec.Status), Total: sec.Total, Issues: []issueRowJSON{}}
		for _, row := range sec.Issues {
			sj.Issues = append(sj.Issues, issueRow(row.Issue, row.BlockedBy, row.HiddenBlockers, row.ClaimedBy, row.Waiting))
		}
		out = append(out, sj)
	}
	// Every issue whose agent waits on an answer, whatever page it is on.
	waiting := []issueRowJSON{}
	for _, row := range asked {
		waiting = append(waiting, issueRow(row.Issue, row.BlockedBy, row.HiddenBlockers, row.ClaimedBy, row.Waiting))
	}
	writeJSON(w, http.StatusOK, map[string]any{"sections": out, "waiting": waiting})
	return nil
}

func (s *Server) createIssue(w http.ResponseWriter, r *http.Request, a app.Actor) error {
	var in struct {
		Title       string             `json:"title"`
		Description string             `json:"description"`
		Criteria    []domain.Criterion `json:"criteria"`
		Status      string             `json:"status"`
		Priority    *string            `json:"priority"`
		AssigneeID  *string            `json:"assignee_id"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	n := app.NewIssue{Title: in.Title, Description: in.Description, Criteria: in.Criteria, Status: domain.Status(in.Status)}
	if in.Priority != nil {
		n.Priority = domain.Priority(*in.Priority)
	}
	if in.AssigneeID != nil {
		n.AssigneeID = *in.AssigneeID
	}
	v, err := s.Service.CreateIssue(r.Context(), a, r.PathValue("project"), n)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, issue(v))
	return nil
}

func (s *Server) getIssue(w http.ResponseWriter, r *http.Request, a app.Actor) error {
	v, err := s.Service.GetIssue(r.Context(), a, r.PathValue("issue"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, issue(v))
	return nil
}

// proposalWritten says whether an agent's proposal was written, for an
// approver whose approval was cut off before the answer arrived.
func (s *Server) proposalWritten(w http.ResponseWriter, r *http.Request, a app.Actor) error {
	applied, err := s.Service.ProposalWritten(r.Context(), a, r.PathValue("proposal"))
	if err != nil {
		return err
	}
	out := map[string]any{"written": applied != nil}
	if applied != nil {
		out["issue"], out["approved_by"] = applied.Issue, applied.By
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

// updateIssue reads a patch field by field, because "assignee_id": null
// (hand it to nobody) and no assignee_id at all (leave it) differ.
func (s *Server) updateIssue(w http.ResponseWriter, r *http.Request, a app.Actor) error {
	var raw map[string]json.RawMessage
	if err := readJSON(w, r, &raw); err != nil {
		return err
	}
	var version int
	var p domain.Patch
	seen := false
	for field, value := range raw {
		var err error
		switch field {
		case "version":
			err = json.Unmarshal(value, &version)
			seen = err == nil
		case "title":
			p.Title = new(string)
			err = strict(value, p.Title)
		case "description":
			p.Description = new(string)
			err = strict(value, p.Description)
		case "criteria":
			p.Criteria = new([]domain.Criterion)
			err = strict(value, p.Criteria)
		case "status":
			p.Status = new(domain.Status)
			err = strict(value, (*string)(p.Status))
		case "priority":
			p.Priority = new(domain.Priority)
			err = nullable(value, (*string)(p.Priority))
		case "assignee_id":
			p.AssigneeID = new(string)
			err = nullable(value, p.AssigneeID)
		default:
			return domain.Invalidf(field, "This endpoint has no field called that. It takes version, title, description, criteria, status, priority and assignee_id.")
		}
		if err != nil {
			return domain.Invalidf(field, "The value for %s is not the kind this endpoint expects.", field)
		}
	}
	if !seen {
		return domain.Invalidf("version", "Send the version of the issue you are changing, so an edit made since is not overwritten.")
	}
	v, err := s.Service.UpdateIssue(r.Context(), a, r.PathValue("issue"), version, p)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, issue(v))
	return nil
}

// strict decodes a value that must be present and not null.
func strict(raw json.RawMessage, into any) error {
	if string(raw) == "null" {
		return domain.Invalidf("", "null")
	}
	return json.Unmarshal(raw, into)
}

// nullable decodes a string, taking null to mean the empty string.
func nullable(raw json.RawMessage, into *string) error {
	if string(raw) == "null" {
		*into = ""
		return nil
	}
	return json.Unmarshal(raw, into)
}

func (s *Server) addBlocker(w http.ResponseWriter, r *http.Request, a app.Actor) error {
	v, err := s.Service.AddBlocker(r.Context(), a, r.PathValue("issue"), r.PathValue("blocker"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, issue(v))
	return nil
}

func (s *Server) removeBlocker(w http.ResponseWriter, r *http.Request, a app.Actor) error {
	v, err := s.Service.RemoveBlocker(r.Context(), a, r.PathValue("issue"), r.PathValue("blocker"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, issue(v))
	return nil
}

func (s *Server) addComment(w http.ResponseWriter, r *http.Request, a app.Actor) error {
	var in struct {
		Text string `json:"text"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	v, err := s.Service.AddComment(r.Context(), a, r.PathValue("issue"), in.Text)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, issue(v))
	return nil
}

func (s *Server) importJira(w http.ResponseWriter, r *http.Request, a app.Actor) error {
	file, err := s.ParseJiraCSV(http.MaxBytesReader(w, r.Body, maxImportBody))
	if err != nil {
		return err
	}
	res, err := s.Service.Import(r.Context(), a, r.PathValue("project"), file)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, res)
	return nil
}

func (s *Server) takeBack(w http.ResponseWriter, r *http.Request, a app.Actor) error {
	v, err := s.Service.TakeBack(r.Context(), a, r.PathValue("issue"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, issue(v))
	return nil
}

func (s *Server) answer(w http.ResponseWriter, r *http.Request, a app.Actor) error {
	var in struct {
		Text string `json:"text"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	v, err := s.Service.Answer(r.Context(), a, r.PathValue("issue"), in.Text)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, issue(v))
	return nil
}
