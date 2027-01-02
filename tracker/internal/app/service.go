// Package app holds the tracker's use cases. Each one checks who is asking,
// applies the domain's rules and records what changed.
package app

import (
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
	"github.com/NandoSerrano85/Zentik/tracker/internal/ports"
)

type Service struct {
	store    ports.Store
	now      func() time.Time
	passkeys ports.Passkeys // nil where a sign-in provider says who people are
}

func New(store ports.Store, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{store: store, now: now}
}

// Actor is a person acting in one workspace.
type Actor struct {
	Subject   string
	Workspace domain.Workspace
	Member    domain.Member
}

const agentRefusal = "Agents reach Zentik through its MCP server. This API is for people."

// memberships lists the workspaces where a subject is a person. A subject
// that is only an agent is refused: agents have one way in, and this is not
// it. Where it is both, each workspace is taken for itself: nobody can shut
// a person out of one by naming them in another.
func (s *Service) memberships(ctx context.Context, id domain.Identity) ([]ports.Membership, error) {
	if id.Subject == "" {
		return nil, &domain.Error{Kind: domain.Unauthenticated, Message: "Sign in first."}
	}
	ms, err := s.store.Memberships(ctx, id)
	if err != nil {
		return nil, err
	}
	people := slices.DeleteFunc(slices.Clone(ms), func(m ports.Membership) bool { return m.Member.Kind != domain.Person })
	if len(people) == 0 && len(ms) > 0 {
		return nil, domain.Forbiddenf(agentRefusal)
	}
	// A passkey is for the workspaces it opens. With none left, whoever holds
	// it is signed out, on every page at once.
	if len(people) == 0 && strings.HasPrefix(id.Subject, domain.PasskeyIssuer) {
		return nil, domain.Unauthenticatedf(opensNothing)
	}
	return people, nil
}

// Me lists the workspaces the caller belongs to.
func (s *Service) Me(ctx context.Context, id domain.Identity) ([]ports.Membership, error) {
	return s.memberships(ctx, id)
}

// ActorIn resolves the caller in the workspace with this slug, and records
// it when it is their first time. A workspace the caller does not belong to
// is reported exactly like one that does not exist.
func (s *Service) ActorIn(ctx context.Context, id domain.Identity, slug string) (Actor, error) {
	m, err := s.membershipIn(ctx, id, slug)
	if err != nil {
		return Actor{}, err
	}
	if err := s.arrive(ctx, &m); err != nil {
		return Actor{}, err
	}
	return Actor{Subject: id.Subject, Workspace: m.Workspace, Member: m.Member}, nil
}

// ActorNamed is somebody an operator's command acts as. The operator typed
// who that is and nobody signed in, so it is not recorded as their coming.
func (s *Service) ActorNamed(ctx context.Context, subject, slug string) (Actor, error) {
	m, err := s.membershipIn(ctx, domain.Identity{Subject: subject, Session: domain.AnySession}, slug)
	return Actor{Subject: subject, Workspace: m.Workspace, Member: m.Member}, err
}

func (s *Service) membershipIn(ctx context.Context, id domain.Identity, slug string) (ports.Membership, error) {
	ms, err := s.memberships(ctx, id)
	if err != nil {
		return ports.Membership{}, err
	}
	for _, m := range ms {
		if m.Workspace.Slug == slug {
			return m, nil
		}
	}
	// It may be theirs, and their session from before it was. That is said of
	// nobody's membership but their own.
	if newer, err := s.store.NewerThan(ctx, id, slug); err != nil {
		return ports.Membership{}, err
	} else if newer {
		return ports.Membership{}, domain.Unauthenticatedf("Sign in again to open this workspace. Your access to it is newer than your sign-in.")
	}
	return ports.Membership{}, domain.NotFoundf(noWorkspace)
}

// arrive records a person's first time in a workspace. From then on the row
// is theirs for good, so it comes before anything they do.
func (s *Service) arrive(ctx context.Context, m *ports.Membership) error {
	if m.Member.SignedIn {
		return nil
	}
	err := s.store.InWorkspace(ctx, m.Workspace.ID, m.Member.Subject, func(tx ports.Tx) error {
		now, err := tx.SignIn(m.Member, s.now())
		if err != nil || now {
			return err
		}
		// Another of their own requests was first; or the owner has just
		// given the row to a different sign-in: then nobody is read here,
		// since they are not in the workspace.
		members, err := tx.Members()
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(members, func(x domain.Member) bool { return x.ID == m.Member.ID && x.SignedIn }) {
			return domain.NotFoundf(noWorkspace)
		}
		return nil
	})
	m.Member.SignedIn = err == nil
	return err
}

const noWorkspace = "There is no workspace at this address, or you are not a member of it."

func (s *Service) in(ctx context.Context, a Actor, fn func(ports.Tx) error) error {
	return s.store.InWorkspace(ctx, a.Workspace.ID, a.Subject, func(tx ports.Tx) error {
		if err := s.endRunOutClaims(tx); err != nil {
			return err
		}
		return fn(tx)
	})
}

const (
	readsOnly  = "You can read this workspace and not change it. An owner of the workspace can change your role."
	ownersOnly = "Only an owner of this workspace can do that."
)

// write is in, for somebody whose role lets them comment and edit. The
// database asks the same again as each row is written.
func (s *Service) write(ctx context.Context, a Actor, fn func(ports.Tx) error) error {
	if !a.Member.Role.Edits() {
		return domain.Forbiddenf(readsOnly)
	}
	return s.in(ctx, a, fn)
}

// own is in, for an owner.
func (s *Service) own(ctx context.Context, a Actor, fn func(ports.Tx) error) error {
	if err := a.MustOwn(); err != nil {
		return err
	}
	return s.in(ctx, a, fn)
}

// MustOwn refuses anybody but an owner of the workspace.
func (a Actor) MustOwn() error {
	if a.Member.Role != domain.RoleOwner {
		return domain.Forbiddenf(ownersOnly)
	}
	return nil
}

// endRunOutClaims ends every claim whose time has passed, in the projects
// the one asking can open, and returns each issue to Ready, with a line in
// its history. It runs at the start of every transaction in a workspace,
// before anything is read, so nobody, person or agent, is ever shown a
// claim that has run out, and no agent acts on one.
//
// Each issue is locked before its claim is asked about again: an agent that
// came back in time and renewed is left alone. The claims are taken in a
// fixed order, so two transactions doing this at once wait for each other
// and do not deadlock.
func (s *Service) endRunOutClaims(tx ports.Tx) error {
	now := s.now()
	gone, err := tx.RunOutClaims(now)
	if err != nil || len(gone) == 0 {
		return err
	}
	return tx.EndingClaims(now, func() error { return endClaims(tx, gone, now) })
}

func endClaims(tx ports.Tx, gone []ports.RunOut, now time.Time) error {
	for _, g := range gone {
		issue, err := tx.IssueByKey(g.ProjectKey, g.Number, true)
		if err != nil {
			return err
		}
		if over, err := tx.LockRunOutClaim(issue.ID, now); err != nil {
			return err
		} else if !over {
			continue
		}
		// History says when the claim ran out, not when somebody next looked.
		// A request that began just before that moment may have changed the
		// issue just after it; the entry is never dated before that change,
		// so the issue's own last-changed time never runs backwards.
		at := g.Claim.ExpiresAt
		if at.Before(issue.UpdatedAt) {
			at = issue.UpdatedAt
		}
		changes := []domain.Change{}
		if issue.Status == domain.InProgress {
			st := domain.Ready
			if changes, err = issue.Apply(domain.Patch{Status: &st}, at); err != nil {
				return err
			}
			if err := tx.UpdateIssue(issue); err != nil {
				return err
			}
		}
		changes = append(changes, domain.Change{Field: "holder", Old: g.Claim.AgentID, New: nil})
		if err := tx.InsertEvent(domain.Event{IssueID: issue.ID, ActorID: g.Claim.AgentID, Kind: domain.EventExpired, Changes: changes, At: at}); err != nil {
			return err
		}
		// Last: the database allows the two writes above only while there is
		// a claim here that ran out.
		if err := tx.DeleteClaim(issue.ID); err != nil {
			return err
		}
	}
	return nil
}

type NewWorkspace struct {
	Name       string
	Slug       string // optional; made from the name when empty
	MemberName string // optional; the caller's name in the workspace
}

// CreateWorkspace makes a workspace with the caller as its first member and
// its owner.
func (s *Service) CreateWorkspace(ctx context.Context, id domain.Identity, in NewWorkspace) (ports.Membership, error) {
	if _, err := s.memberships(ctx, id); err != nil {
		return ports.Membership{}, err
	}
	// Nobody registers here: each workspace is made for its first owner by
	// whoever runs the server, and everybody else joins by a link.
	if s.Passkeys() {
		return ports.Membership{}, domain.Forbiddenf("Whoever runs this server makes its workspaces. Ask them for another.")
	}
	return s.createWorkspace(ctx, id, in, true, nil)
}

// createWorkspace is that, for the caller, who is here, or for somebody who
// is still to come. also runs in the same transaction, for the new owner.
func (s *Service) createWorkspace(ctx context.Context, id domain.Identity, in NewWorkspace, here bool, also func(ports.Tx, domain.Member) error) (ports.Membership, error) {
	name, err := domain.CleanName("name", "the workspace", in.Name)
	if err != nil {
		return ports.Membership{}, err
	}
	slug := strings.TrimSpace(in.Slug)
	if slug == "" {
		slug = domain.Slugify(name)
	}
	if !domain.ValidSlug(slug) {
		return ports.Membership{}, domain.Invalidf("slug", "Use 3 to 40 lower-case letters, digits or hyphens for the address, starting and ending with a letter or digit.")
	}
	memberName := in.MemberName
	if strings.TrimSpace(memberName) == "" {
		memberName = id.Name
	}
	if strings.TrimSpace(memberName) == "" {
		memberName = id.Subject
	}
	memberName, err = domain.CleanName("member_name", "yourself", memberName)
	if err != nil {
		return ports.Membership{}, err
	}
	ws := domain.Workspace{ID: newUUID(), Slug: slug, Name: name}
	first, err := s.store.CreateWorkspace(ctx, ws, domain.Member{WorkspaceID: ws.ID, Kind: domain.Person, Name: memberName, Subject: id.Subject,
		Role: domain.RoleOwner, AllProjects: true, SignedIn: here, AddedAt: s.now()}, also)
	if err != nil {
		return ports.Membership{}, err
	}
	return ports.Membership{Workspace: ws, Member: first}, nil
}

type WorkspaceView struct {
	Workspace domain.Workspace
	Me        domain.Member
	Members   []domain.Member
	Projects  []domain.Project
}

func (s *Service) Workspace(ctx context.Context, a Actor) (WorkspaceView, error) {
	v := WorkspaceView{Workspace: a.Workspace, Me: a.Member}
	err := s.in(ctx, a, func(tx ports.Tx) (err error) {
		if v.Members, err = tx.Members(); err != nil {
			return err
		}
		v.Me = asListed(v.Members, v.Me)
		v.Projects, err = tx.Projects()
		return err
	})
	return v, err
}

// asListed is the member as this transaction reads them, projects included.
func asListed(members []domain.Member, me domain.Member) domain.Member {
	for _, m := range members {
		if m.ID == me.ID {
			return m
		}
	}
	return me
}

func (s *Service) CreateProject(ctx context.Context, a Actor, key, name string) (domain.Project, error) {
	key, err := domain.CleanProjectKey(key)
	if err != nil {
		return domain.Project{}, err
	}
	name, err = domain.CleanName("name", "the project", name)
	if err != nil {
		return domain.Project{}, err
	}
	var out domain.Project
	err = s.own(ctx, a, func(tx ports.Tx) (err error) {
		out, err = tx.InsertProject(domain.Project{WorkspaceID: a.Workspace.ID, Key: key, Name: name})
		return err
	})
	return out, err
}

// Section is one status in a project's list: how many issues it holds, and
// the first of them.
type Section struct {
	Status domain.Status
	Total  int
	Issues []ports.IssueRow
}

type ListQuery struct {
	Query  string
	Status domain.Status // empty for all five
	Offset int
	Limit  int // 0 for the default
}

// How many rows each status shows before "show more". Done is folded and
// shows the most recent few; a search looks further.
const (
	liveRows     = 200
	backlogRows  = 100
	doneRows     = 6
	maxListLimit = 200
)

func defaultLimit(st domain.Status, searching bool) int {
	switch {
	case st == domain.Done && !searching:
		return doneRows
	case st == domain.Backlog || st == domain.Done:
		return backlogRows
	}
	return liveRows
}

// ListIssues returns the list by status, a page of each, and beside it every
// issue whose agent waits on a person's answer. Those are not paged and not
// narrowed by a search: a question must not go unseen because its issue is
// further down a section than the page shown. An agent holds one issue, so
// there are at most as many as the workspace has agents; the list still
// stops at maxListLimit.
func (s *Service) ListIssues(ctx context.Context, a Actor, projectKey string, q ListQuery) ([]Section, []ports.IssueRow, error) {
	q.Query = strings.TrimSpace(q.Query)
	if len(q.Query) > 100 {
		return nil, nil, domain.Invalidf("q", "Shorten the search to 100 characters or fewer.")
	}
	if q.Offset < 0 || q.Limit < 0 || q.Limit > maxListLimit {
		return nil, nil, domain.Invalidf("limit", "Use an offset of 0 or more and a limit from 1 to %d.", maxListLimit)
	}
	statuses := domain.Statuses
	if q.Status != "" {
		statuses = []domain.Status{q.Status}
	}
	var out []Section
	var asked []ports.IssueRow
	err := s.in(ctx, a, func(tx ports.Tx) error {
		p, err := tx.ProjectByKey(strings.ToUpper(projectKey))
		if err != nil {
			return err
		}
		if asked, err = tx.ListIssues(p.ID, ports.ListFilter{Asked: true, Limit: maxListLimit}); err != nil {
			return err
		}
		counts, err := tx.CountIssues(p.ID, q.Query)
		if err != nil {
			return err
		}
		for _, st := range statuses {
			limit := q.Limit
			if limit == 0 {
				limit = defaultLimit(st, q.Query != "")
			}
			rows, err := tx.ListIssues(p.ID, ports.ListFilter{Status: st, Query: q.Query, Limit: limit, Offset: q.Offset})
			if err != nil {
				return err
			}
			out = append(out, Section{Status: st, Total: counts[st], Issues: rows})
		}
		return nil
	})
	return out, asked, err
}

type NewIssue struct {
	Title       string
	Description string
	Criteria    []domain.Criterion
	Status      domain.Status // empty for Backlog
	Priority    domain.Priority
	AssigneeID  string
}

type IssueView struct {
	Issue    domain.Issue
	Blockers []ports.BlockerRef
	// HiddenBlockers counts those not Done in projects the reader cannot
	// open.
	HiddenBlockers int
	Events         []domain.Event
	Comments       []domain.Comment
	// Claim is the agent holding the issue, or nil.
	Claim        *domain.Claim
	PullRequests []domain.PullRequest
}

// Question is what the agent holding the issue is waiting to hear about,
// or "" when it is not waiting.
func (v IssueView) Question() (text string, at time.Time) {
	if v.Claim == nil || !v.Claim.Paused {
		return "", time.Time{}
	}
	for k := len(v.Events) - 1; k >= 0; k-- {
		if e := v.Events[k]; e.Kind == domain.EventAsked && len(e.Changes) > 0 {
			text, _ = e.Changes[0].New.(string)
			return text, e.At
		}
	}
	return "", time.Time{}
}

// OpenBlockers lists the keys of the blockers that are not Done and that the
// reader can open.
func (v IssueView) OpenBlockers() []string {
	keys := []string{}
	for _, b := range v.Blockers {
		if b.Status != domain.Done {
			keys = append(keys, b.Key)
		}
	}
	return keys
}

func (s *Service) CreateIssue(ctx context.Context, a Actor, projectKey string, in NewIssue) (IssueView, error) {
	title, err := domain.CleanTitle(in.Title)
	if err != nil {
		return IssueView{}, err
	}
	desc, err := domain.CleanDescription(in.Description)
	if err != nil {
		return IssueView{}, err
	}
	criteria, err := domain.CleanCriteria(in.Criteria)
	if err != nil {
		return IssueView{}, err
	}
	status := in.Status
	if status == "" {
		status = domain.Backlog
	}
	if _, ok := domain.ParseStatus(string(status)); !ok {
		return IssueView{}, domain.Invalidf("status", "Choose one of the five statuses: backlog, ready, in_progress, in_review or done.")
	}
	if _, ok := domain.ParsePriority(string(in.Priority)); !ok {
		return IssueView{}, domain.Invalidf("priority", "Choose urgent, high, medium or low, or leave the priority unset.")
	}
	var view IssueView
	err = s.write(ctx, a, func(tx ports.Tx) error {
		p, err := tx.ProjectByKey(strings.ToUpper(projectKey))
		if err != nil {
			return err
		}
		if err := checkAssignee(tx, in.AssigneeID, p.Key); err != nil {
			return err
		}
		n, err := tx.AllocateNumbers(p.ID, 1)
		if err != nil {
			return err
		}
		now := s.now()
		issue, err := tx.InsertIssue(domain.Issue{
			WorkspaceID: a.Workspace.ID, ProjectID: p.ID, ProjectKey: p.Key, Number: n,
			Title: title, Description: desc, Criteria: criteria, Status: status, Priority: in.Priority,
			AssigneeID: in.AssigneeID, Version: 1, CreatedAt: now, UpdatedAt: now, StatusChangedAt: now,
		})
		if err != nil {
			return err
		}
		if err := tx.InsertEvent(domain.Event{IssueID: issue.ID, ActorID: a.Member.ID, Kind: domain.EventCreated, At: now}); err != nil {
			return err
		}
		view, err = loadView(tx, issue)
		return err
	})
	return view, err
}

// checkAssignee makes sure an issue is handed to a person who can open its
// project and work on it. An agent holds an issue by claiming it, never by
// being assigned.
func checkAssignee(tx ports.Tx, id, projectKey string) error {
	if id == "" {
		return nil
	}
	members, err := tx.Members()
	if err != nil {
		return err
	}
	for _, m := range members {
		if m.ID == id {
			if m.Kind != domain.Person {
				return domain.Invalidf("assignee_id", "An agent takes an issue by claiming it. Choose a person, or nobody.")
			}
			if !m.MayHold(projectKey) {
				return domain.Invalidf("assignee_id", "%s cannot work on issues in %s. Choose someone who can, or nobody.", m.Name, projectKey)
			}
			return nil
		}
	}
	return domain.Invalidf("assignee_id", "Choose a person in this workspace, or nobody.")
}

func loadView(tx ports.Tx, issue domain.Issue) (IssueView, error) {
	v := IssueView{Issue: issue}
	var err error
	if v.Blockers, v.HiddenBlockers, err = tx.Blockers(issue.ID); err != nil {
		return v, err
	}
	if v.Events, err = tx.Events(issue.ID); err != nil {
		return v, err
	}
	if err = hideKeys(tx, issue, v.Events); err != nil {
		return v, err
	}
	if v.Comments, err = tx.Comments(issue.ID); err != nil {
		return v, err
	}
	if v.Claim, err = tx.ClaimOn(issue.ID); err != nil {
		return v, err
	}
	v.PullRequests, err = tx.PullRequests(issue.ID)
	return v, err
}

// hideKeys takes out of an issue's history the keys of issues in projects
// the reader cannot open. History itself is not touched: the next reader who
// can open them is shown them.
func hideKeys(tx ports.Tx, issue domain.Issue, events []domain.Event) error {
	var open map[string]bool // read only if history names another project
	for _, e := range events {
		for k := range e.Changes {
			if e.Changes[k].Field != "blockers" {
				continue
			}
			for _, value := range []*any{&e.Changes[k].Old, &e.Changes[k].New} {
				if *value == nil {
					continue
				}
				key, _ := (*value).(string)
				project, _, ok := domain.ParseIssueKey(key)
				if ok && project == issue.ProjectKey {
					continue
				}
				if open == nil {
					open = map[string]bool{}
					projects, err := tx.Projects()
					if err != nil {
						return err
					}
					for _, p := range projects {
						open[p.Key] = true
					}
				}
				if !ok || !open[project] {
					*value = domain.HiddenIssue
				}
			}
		}
	}
	return nil
}

func issueByKey(tx ports.Tx, key string, lock bool) (domain.Issue, error) {
	pk, n, ok := domain.ParseIssueKey(key)
	if !ok {
		return domain.Issue{}, domain.NotFoundf("There is no issue %s.", printableKey(key))
	}
	return tx.IssueByKey(pk, n, lock)
}

// printableKey keeps a refusal from echoing arbitrary input back.
func printableKey(s string) string {
	if _, _, ok := domain.ParseIssueKey(s); ok {
		return strings.ToUpper(strings.TrimSpace(s))
	}
	return "with that key"
}

func (s *Service) GetIssue(ctx context.Context, a Actor, key string) (IssueView, error) {
	var view IssueView
	err := s.in(ctx, a, func(tx ports.Tx) error {
		issue, err := issueByKey(tx, key, false)
		if err != nil {
			return err
		}
		view, err = loadView(tx, issue)
		return err
	})
	return view, err
}

// UpdateIssue applies a patch to the version of the issue the caller saw. If
// the issue has moved on since, nothing is written.
func (s *Service) UpdateIssue(ctx context.Context, a Actor, key string, version int, p domain.Patch) (IssueView, error) {
	var view IssueView
	err := s.write(ctx, a, func(tx ports.Tx) error {
		issue, err := issueByKey(tx, key, true)
		if err != nil {
			return err
		}
		if version != issue.Version {
			return domain.StaleError(issue.Key())
		}
		if p.AssigneeID != nil && *p.AssigneeID != issue.AssigneeID {
			if err := checkAssignee(tx, *p.AssigneeID, issue.ProjectKey); err != nil {
				return err
			}
		}
		now := s.now()
		changes, err := issue.Apply(p, now)
		if err != nil {
			return err
		}
		if len(changes) > 0 {
			if changes, err = endClaimIfTaken(tx, issue, changes); err != nil {
				return err
			}
			if err := tx.UpdateIssue(issue); err != nil {
				return err
			}
			if err := tx.InsertEvent(domain.Event{IssueID: issue.ID, ActorID: a.Member.ID, Kind: domain.EventChanged, Changes: changes, At: now}); err != nil {
				return err
			}
		}
		view, err = loadView(tx, issue)
		return err
	})
	return view, err
}

// endClaimIfTaken ends an agent's claim when a change takes the issue out of
// its hands: the status moved, or a person now holds it. The history entry
// for the change says so too.
func endClaimIfTaken(tx ports.Tx, issue domain.Issue, changes []domain.Change) ([]domain.Change, error) {
	taken := false
	for _, c := range changes {
		if c.Field == "status" || (c.Field == "assignee" && c.New != nil) {
			taken = true
		}
	}
	if !taken {
		return changes, nil
	}
	claim, err := tx.ClaimOn(issue.ID)
	if err != nil || claim == nil {
		return changes, err
	}
	if err := tx.DeleteClaim(issue.ID); err != nil {
		return changes, err
	}
	return append(changes, domain.Change{Field: "holder", Old: claim.AgentID, New: nil}), nil
}

// TakeBack ends an agent's claim at once and returns the issue to Ready.
func (s *Service) TakeBack(ctx context.Context, a Actor, key string) (IssueView, error) {
	var view IssueView
	err := s.write(ctx, a, func(tx ports.Tx) error {
		issue, err := issueByKey(tx, key, true)
		if err != nil {
			return err
		}
		claim, err := tx.ClaimOn(issue.ID)
		if err != nil {
			return err
		}
		if claim == nil {
			return domain.Conflictf("", "No agent holds %s, so there is nothing to take back.", issue.Key())
		}
		if err := takeBack(tx, a, &issue, claim, s.now()); err != nil {
			return err
		}
		view, err = loadView(tx, issue)
		return err
	})
	return view, err
}

func takeBack(tx ports.Tx, a Actor, issue *domain.Issue, claim *domain.Claim, now time.Time) error {
	changes := []domain.Change{}
	if issue.Status == domain.InProgress {
		var err error
		st := domain.Ready
		if changes, err = issue.Apply(domain.Patch{Status: &st}, now); err != nil {
			return err
		}
		if err := tx.UpdateIssue(*issue); err != nil {
			return err
		}
	}
	if err := tx.DeleteClaim(issue.ID); err != nil {
		return err
	}
	changes = append(changes, domain.Change{Field: "holder", Old: claim.AgentID, New: nil})
	return tx.InsertEvent(domain.Event{IssueID: issue.ID, ActorID: a.Member.ID, Kind: domain.EventTakenBack, Changes: changes, At: now})
}

// Answer replies to the question an agent is waiting on, and lets its claim
// run again.
func (s *Service) Answer(ctx context.Context, a Actor, key, text string) (IssueView, error) {
	text, err := domain.CleanQuestion("answer", text, domain.MaxAnswer)
	if err != nil {
		return IssueView{}, err
	}
	var view IssueView
	err = s.write(ctx, a, func(tx ports.Tx) error {
		issue, err := issueByKey(tx, key, true)
		if err != nil {
			return err
		}
		claim, err := tx.ClaimOn(issue.ID)
		if err != nil {
			return err
		}
		if claim == nil || !claim.Paused {
			return domain.Conflictf("", "Nobody is waiting on an answer for %s. It may have been answered already.", issue.Key())
		}
		// The agent's time starts again from the answer.
		if err := tx.ResumeClaim(issue.ID, s.now().Add(domain.ClaimLength)); err != nil {
			return err
		}
		if err := tx.InsertEvent(domain.Event{IssueID: issue.ID, ActorID: a.Member.ID, Kind: domain.EventAnswered,
			Changes: []domain.Change{{Field: "answer", Old: nil, New: text}}, At: s.now()}); err != nil {
			return err
		}
		view, err = loadView(tx, issue)
		return err
	})
	return view, err
}

// AddBlocker records that one issue waits on another. It refuses a pair that
// would leave two issues each waiting on the other.
func (s *Service) AddBlocker(ctx context.Context, a Actor, key, blockerKey string) (IssueView, error) {
	return s.changeBlocker(ctx, a, key, blockerKey, true)
}

func (s *Service) RemoveBlocker(ctx context.Context, a Actor, key, blockerKey string) (IssueView, error) {
	return s.changeBlocker(ctx, a, key, blockerKey, false)
}

func (s *Service) changeBlocker(ctx context.Context, a Actor, key, blockerKey string, add bool) (IssueView, error) {
	var view IssueView
	err := s.write(ctx, a, func(tx ports.Tx) error {
		if err := tx.LockBlockers(); err != nil {
			return err
		}
		issue, err := issueByKey(tx, key, true)
		if err != nil {
			return err
		}
		blocker, err := issueByKey(tx, blockerKey, false)
		if err != nil {
			return err
		}
		now := s.now()
		if add {
			if blocker.ID == issue.ID {
				return domain.Invalidf("blocker", "An issue cannot wait on itself. Choose another issue.")
			}
			loop, err := tx.WaitsOn(blocker.ID, issue.ID)
			if err != nil {
				return err
			}
			if loop {
				return domain.Invalidf("blocker", "%s already waits on %s, so neither could ever start. Remove that link first.", blocker.Key(), issue.Key())
			}
			added, err := tx.AddBlocker(issue.ID, blocker.ID)
			if err != nil {
				return err
			}
			if added {
				err = tx.InsertEvent(domain.Event{IssueID: issue.ID, ActorID: a.Member.ID, Kind: domain.EventBlockerAdded,
					Changes: []domain.Change{{Field: "blockers", Old: nil, New: blocker.Key()}}, At: now})
			}
			if err != nil {
				return err
			}
		} else {
			removed, err := tx.RemoveBlocker(issue.ID, blocker.ID)
			if err != nil {
				return err
			}
			if removed {
				err = tx.InsertEvent(domain.Event{IssueID: issue.ID, ActorID: a.Member.ID, Kind: domain.EventBlockerRemoved,
					Changes: []domain.Change{{Field: "blockers", Old: blocker.Key(), New: nil}}, At: now})
			}
			if err != nil {
				return err
			}
		}
		view, err = loadView(tx, issue)
		return err
	})
	return view, err
}

func (s *Service) AddComment(ctx context.Context, a Actor, key, text string) (IssueView, error) {
	text, err := domain.CleanComment(text)
	if err != nil {
		return IssueView{}, err
	}
	var view IssueView
	err = s.write(ctx, a, func(tx ports.Tx) error {
		issue, err := issueByKey(tx, key, false)
		if err != nil {
			return err
		}
		if _, err := tx.InsertComment(domain.Comment{IssueID: issue.ID, AuthorID: a.Member.ID, Text: text, At: s.now()}); err != nil {
			return err
		}
		view, err = loadView(tx, issue)
		return err
	})
	return view, err
}

func newUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err) // the system's random source is gone; nothing sensible is left to do
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
