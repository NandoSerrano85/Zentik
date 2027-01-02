package app

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
	"github.com/NandoSerrano85/Zentik/tracker/internal/ports"
)

// AgentActor is an agent acting in its one workspace. Only the MCP server
// can produce one: the HTTP adapter checks the server's own credential
// before it names an agent.
type AgentActor struct {
	Workspace domain.Workspace
	Member    domain.Member
}

const unknownAgent = "No agent has that sign-in."

// AgentBySubject finds the agent the MCP server is acting for. A subject
// that belongs to a person is refused exactly like one nobody has.
func (s *Service) AgentBySubject(ctx context.Context, subject string) (AgentActor, error) {
	if subject == "" {
		return AgentActor{}, domain.NotFoundf(unknownAgent)
	}
	ms, err := s.store.Memberships(ctx, domain.Identity{Subject: subject})
	if err != nil {
		return AgentActor{}, err
	}
	// The database allows an agent's subject in one workspace only. That
	// somebody named it as a person in another changes nothing here.
	ms = slices.DeleteFunc(ms, func(m ports.Membership) bool { return m.Member.Kind != domain.Agent })
	if len(ms) != 1 {
		return AgentActor{}, domain.NotFoundf(unknownAgent)
	}
	return AgentActor{Workspace: ms[0].Workspace, Member: ms[0].Member}, nil
}

// inAgent is a transaction for something an agent does. Claims that have
// run out are ended first, this agent's own among them: an agent that comes
// back late has lost its issue. Whatever it still holds when its request
// is done is renewed, because anything an agent does through the MCP
// server counts as activity.
//
// The renewal is the last thing the transaction does, and that is a rule
// about locks. Everything that ends a claim locks the issue and then the
// claim. Renewing locks the claim; done first, it would hold the claim
// while the request went on to lock the issue, the other way round, and
// the two would deadlock. Done last, nothing is asked for after it.
//
// This is for what only reads. agentWrites holds the agent's row besides.
func (s *Service) inAgent(ctx context.Context, a AgentActor, fn func(ports.Tx) error) error {
	return s.asAgent(ctx, a, ports.Tx.IsHere, fn)
}

// agentWrites is inAgent for something an agent changes. The agent's own row
// comes before all else. While it is held nobody can end the agent's access
// or take a project from it, so what it could open when the request began,
// it can open when the request writes. One request holds it at a time: an
// owner who wants it stands in the same line, and a busy agent cannot keep
// them waiting.
func (s *Service) agentWrites(ctx context.Context, a AgentActor, fn func(ports.Tx) error) error {
	return s.asAgent(ctx, a, ports.Tx.StandsStill, fn)
}

func (s *Service) asAgent(ctx context.Context, a AgentActor, here func(ports.Tx, string) (bool, error), fn func(ports.Tx) error) error {
	return s.store.InWorkspace(ctx, a.Workspace.ID, a.Member.Subject, func(tx ports.Tx) error {
		if stands, err := here(tx, a.Member.ID); err != nil {
			return err
		} else if !stands {
			return domain.NotFoundf(unknownAgent)
		}
		if err := s.endRunOutClaims(tx); err != nil {
			return err
		}
		if err := fn(tx); err != nil {
			return err
		}
		now := s.now()
		return tx.RenewClaim(a.Member.ID, now, now.Add(domain.ClaimLength))
	})
}

// AgentWorkspace is what an agent may know about where it works.
func (s *Service) AgentWorkspace(ctx context.Context, a AgentActor) (WorkspaceView, error) {
	v := WorkspaceView{Workspace: a.Workspace, Me: a.Member}
	err := s.inAgent(ctx, a, func(tx ports.Tx) (err error) {
		if v.Members, err = tx.Members(); err != nil {
			return err
		}
		v.Me = asListed(v.Members, v.Me)
		v.Projects, err = tx.Projects()
		return err
	})
	return v, err
}

const maxAgentRows = 50

func agentLimit(limit int) (int, error) {
	if limit == 0 {
		return 20, nil
	}
	if limit < 1 || limit > maxAgentRows {
		return 0, domain.Invalidf("limit", "Use a limit from 1 to %d.", maxAgentRows)
	}
	return limit, nil
}

// ReadyForAgents lists what an agent may take: Ready, held by nobody and
// waiting on nothing. projectKey may be empty for every project.
func (s *Service) ReadyForAgents(ctx context.Context, a AgentActor, projectKey string, limit int) ([]ports.IssueRow, error) {
	limit, err := agentLimit(limit)
	if err != nil {
		return nil, err
	}
	var out []ports.IssueRow
	err = s.inAgent(ctx, a, func(tx ports.Tx) error {
		projectID := ""
		if projectKey != "" {
			p, err := tx.ProjectByKey(strings.ToUpper(projectKey))
			if err != nil {
				return err
			}
			projectID = p.ID
		}
		out, err = tx.ReadyForAgents(projectID, limit)
		return err
	})
	return out, err
}

// SearchForAgent finds issues by words in the title, or by key.
func (s *Service) SearchForAgent(ctx context.Context, a AgentActor, query string, limit, offset int) ([]ports.IssueRow, error) {
	query = strings.TrimSpace(query)
	if len(query) > 100 {
		return nil, domain.Invalidf("q", "Shorten the search to 100 characters or fewer.")
	}
	limit, err := agentLimit(limit)
	if err != nil {
		return nil, err
	}
	if offset < 0 || offset > 10000 {
		return nil, domain.Invalidf("offset", "Use an offset from 0 to 10000.")
	}
	var out []ports.IssueRow
	err = s.inAgent(ctx, a, func(tx ports.Tx) error {
		out, err = tx.SearchIssues(query, limit, offset)
		return err
	})
	return out, err
}

func (s *Service) IssueForAgent(ctx context.Context, a AgentActor, key string) (IssueView, error) {
	var view IssueView
	err := s.inAgent(ctx, a, func(tx ports.Tx) error {
		issue, err := issueByKey(tx, key, false)
		if err != nil {
			return err
		}
		view, err = loadView(tx, issue)
		return err
	})
	return view, err
}

// Claim gives a Ready issue to an agent. However many agents ask at the
// same moment, the issue's row is locked first, so they are answered one at
// a time and only the first finds it Ready.
func (s *Service) Claim(ctx context.Context, a AgentActor, key string) (IssueView, error) {
	var view IssueView
	err := s.agentWrites(ctx, a, func(tx ports.Tx) error {
		issue, err := issueByKey(tx, key, true)
		if err != nil {
			return err
		}
		held, err := tx.ClaimHeldBy(a.Member.ID)
		if err != nil {
			return err
		}
		if held != nil && held.IssueID == issue.ID {
			return domain.Conflictf("", "You already hold %s.", issue.Key())
		}
		if held != nil {
			return domain.Conflictf("", "You already hold another issue. Release it or hand it over for review before you take %s.", issue.Key())
		}
		existing, err := tx.ClaimOn(issue.ID)
		if err != nil {
			return err
		}
		blockers, hidden, err := tx.Blockers(issue.ID)
		if err != nil {
			return err
		}
		open := IssueView{Blockers: blockers}.OpenBlockers()
		if hidden > 0 {
			open = append(open, "work in a project you cannot open")
		}
		switch {
		case existing != nil:
			return domain.Conflictf("", "Another agent already holds %s. Choose another issue.", issue.Key())
		case issue.Status != domain.Ready:
			return domain.Conflictf("", "%s is %s, not Ready, so it cannot be claimed. Choose another issue.", issue.Key(), issue.Status.Label())
		case issue.AssigneeID != "":
			return domain.Conflictf("", "A person holds %s. Choose another issue.", issue.Key())
		case len(open) > 0:
			return domain.Conflictf("", "%s waits on %s. Choose another issue.", issue.Key(), strings.Join(open, ", "))
		}
		now := s.now()
		ok, err := tx.InsertClaim(domain.Claim{IssueID: issue.ID, AgentID: a.Member.ID, ExpiresAt: now.Add(domain.ClaimLength)})
		if err != nil {
			return err
		}
		if !ok {
			// Lost a race the lock does not cover: this agent claiming two
			// issues at the same moment.
			return domain.Conflictf("", "You already hold another issue. Release it or hand it over for review before you take %s.", issue.Key())
		}
		st := domain.InProgress
		changes, err := issue.Apply(domain.Patch{Status: &st}, now)
		if err != nil {
			return err
		}
		if err := tx.UpdateIssue(issue); err != nil {
			return err
		}
		changes = append(changes, domain.Change{Field: "holder", Old: nil, New: a.Member.ID})
		if err := tx.InsertEvent(domain.Event{IssueID: issue.ID, ActorID: a.Member.ID, Kind: domain.EventClaimed, Changes: changes, At: now}); err != nil {
			return err
		}
		view, err = loadView(tx, issue)
		return err
	})
	return view, err
}

// held loads and locks an issue this agent holds. An issue it does not hold
// is refused: an agent acts on its own issue only.
func held(tx ports.Tx, a AgentActor, key string) (domain.Issue, *domain.Claim, error) {
	issue, err := issueByKey(tx, key, true)
	if err != nil {
		return issue, nil, err
	}
	claim, err := tx.ClaimOn(issue.ID)
	if err != nil {
		return issue, nil, err
	}
	if claim == nil || claim.AgentID != a.Member.ID {
		return issue, nil, domain.Forbiddenf("You do not hold %s. An agent can do this on the issue it has claimed, and on no other. A claim ends when %d minutes pass with no call from its agent, when a person takes the issue back, or when its pull request is merged. Read the issue to see which.", issue.Key(), int(domain.ClaimLength.Minutes()))
	}
	return issue, claim, nil
}

// Release gives an agent's issue back to the queue.
func (s *Service) Release(ctx context.Context, a AgentActor, key string) (IssueView, error) {
	var view IssueView
	err := s.agentWrites(ctx, a, func(tx ports.Tx) error {
		issue, _, err := held(tx, a, key)
		if err != nil {
			return err
		}
		now := s.now()
		changes := []domain.Change{}
		if issue.Status == domain.InProgress {
			st := domain.Ready
			if changes, err = issue.Apply(domain.Patch{Status: &st}, now); err != nil {
				return err
			}
			if err := tx.UpdateIssue(issue); err != nil {
				return err
			}
		}
		if err := tx.DeleteClaim(issue.ID); err != nil {
			return err
		}
		changes = append(changes, domain.Change{Field: "holder", Old: a.Member.ID, New: nil})
		if err := tx.InsertEvent(domain.Event{IssueID: issue.ID, ActorID: a.Member.ID, Kind: domain.EventReleased, Changes: changes, At: now}); err != nil {
			return err
		}
		view, err = loadView(tx, issue)
		return err
	})
	return view, err
}

// CommentAsAgent posts progress on the agent's own issue.
func (s *Service) CommentAsAgent(ctx context.Context, a AgentActor, key, text string) (IssueView, error) {
	text, err := domain.CleanComment(text)
	if err != nil {
		return IssueView{}, err
	}
	var view IssueView
	err = s.agentWrites(ctx, a, func(tx ports.Tx) error {
		issue, _, err := held(tx, a, key)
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

// SubmitForReview links the pull request, moves the agent's issue to In
// review and ends its claim: the work is with the reviewer now, and the
// agent is free to take the next issue.
func (s *Service) SubmitForReview(ctx context.Context, a AgentActor, key, pullRequest string) (IssueView, error) {
	pr, err := domain.ParsePullRequest(pullRequest)
	if err != nil {
		return IssueView{}, err
	}
	var view IssueView
	err = s.agentWrites(ctx, a, func(tx ports.Tx) error {
		issue, claim, err := held(tx, a, key)
		if err != nil {
			return err
		}
		if claim.Paused {
			return domain.Conflictf("", "You asked a question about %s and nobody has answered yet. Wait for the answer before handing it over.", issue.Key())
		}
		// Where a project names its repository, its pull requests are there
		// and nowhere else.
		project, err := tx.ProjectByKey(issue.ProjectKey)
		if err != nil {
			return err
		}
		if project.Repository != "" && pr.Repository != project.Repository {
			return domain.Invalidf("pull_request", "Pull requests for %s are in %s. Give one from that repository.", project.Key, project.Repository)
		}
		if issue.Status != domain.InProgress {
			return domain.Conflictf("", "%s is %s, not In progress, so it cannot be handed over for review.", issue.Key(), issue.Status.Label())
		}
		linked, err := tx.LinkPullRequest(issue.ID, pr, time.Time{})
		if err != nil {
			return err
		}
		if !linked {
			return domain.Conflictf("pull_request", "%s is already linked to another issue.", pr)
		}
		now := s.now()
		st := domain.InReview
		changes, err := issue.Apply(domain.Patch{Status: &st}, now)
		if err != nil {
			return err
		}
		if err := tx.UpdateIssue(issue); err != nil {
			return err
		}
		if err := tx.DeleteClaim(issue.ID); err != nil {
			return err
		}
		changes = append(changes,
			domain.Change{Field: "pull_request", Old: nil, New: pr.String()},
			domain.Change{Field: "holder", Old: a.Member.ID, New: nil})
		if err := tx.InsertEvent(domain.Event{IssueID: issue.ID, ActorID: a.Member.ID, Kind: domain.EventSubmitted, Changes: changes, At: now}); err != nil {
			return err
		}
		view, err = loadView(tx, issue)
		return err
	})
	return view, err
}

// Ask flags a question for a person on the agent's own issue and pauses its
// claim until someone answers.
func (s *Service) Ask(ctx context.Context, a AgentActor, key, question string) (IssueView, error) {
	question, err := domain.CleanQuestion("question", question, domain.MaxQuestion)
	if err != nil {
		return IssueView{}, err
	}
	var view IssueView
	err = s.agentWrites(ctx, a, func(tx ports.Tx) error {
		issue, claim, err := held(tx, a, key)
		if err != nil {
			return err
		}
		if claim.Paused {
			return domain.Conflictf("", "You already asked a question about %s. Wait for the answer.", issue.Key())
		}
		if err := tx.PauseClaim(issue.ID); err != nil {
			return err
		}
		if err := tx.InsertEvent(domain.Event{IssueID: issue.ID, ActorID: a.Member.ID, Kind: domain.EventAsked,
			Changes: []domain.Change{{Field: "question", Old: nil, New: question}}, At: s.now()}); err != nil {
			return err
		}
		view, err = loadView(tx, issue)
		return err
	})
	return view, err
}

const noApprover = "A change an agent proposed is written only when a person who may approve has approved it. No such person is on record for this one. Nothing was written."

// ApplyApproved writes a change that an agent proposed and a person
// approved. This is the tracker's own check, behind the MCP server's: the
// approver is whoever the person's own sign-in token says, they must be a
// person in the agent's workspace who may approve, and every field the
// proposal touches must still hold the value it had when the agent
// proposed. The database then checks the approver a third time.
func (s *Service) ApplyApproved(ctx context.Context, a AgentActor, approver domain.Identity, p domain.Proposed) (IssueView, error) {
	if !domain.ValidProposalID(p.ProposalID) {
		return IssueView{}, domain.Invalidf("proposal_id", "Name the proposal this change comes from.")
	}
	if approver.Subject == "" {
		return IssueView{}, domain.Forbiddenf(noApprover)
	}
	ms, err := s.store.Memberships(ctx, approver)
	if err != nil {
		return IssueView{}, err
	}
	var by *domain.Member
	for _, m := range ms {
		if m.Workspace.ID == a.Workspace.ID && m.Member.Kind == domain.Person && m.Member.Role.Approves() {
			by = &m.Member
		}
	}
	if by == nil {
		return IssueView{}, domain.Forbiddenf(noApprover)
	}
	if err := s.arrive(ctx, &ports.Membership{Workspace: a.Workspace, Member: *by}); err != nil {
		return IssueView{}, err
	}
	// One that was written is found also after the agent lost the project:
	// it is looked for as the approver, to whom the database shows it if they
	// can open the issue. Otherwise an approval whose answer was lost would
	// read as refused.
	if err := s.store.InWorkspace(ctx, a.Workspace.ID, approver.Subject, func(tx ports.Tx) error {
		return alreadyApplied(tx, p.ProposalID)
	}); err != nil {
		return IssueView{}, err
	}
	var view IssueView
	err = s.store.InWorkspaceApproved(ctx, a.Workspace.ID, a.Member.Subject, by.ID, func(tx ports.Tx) error {
		// A person's approval is not the agent's activity: claims that ran
		// out are ended, and nothing is renewed.
		if err := s.endRunOutClaims(tx); err != nil {
			return err
		}
		// An approver decides only where they can look. Said before anything
		// about the proposal is, because what is said names an issue.
		if err := opensAll(tx, by.ID, p); err != nil {
			return err
		}
		// Asked next: a proposal sent twice must hear "already applied", not
		// "void" because the fields now read as it left them. The lock makes
		// that true when the two arrive together: the second waits here for
		// the first to finish, and then finds its event.
		if err := tx.LockProposal(p.ProposalID); err != nil {
			return err
		}
		if err := alreadyApplied(tx, p.ProposalID); err != nil {
			return err
		}
		if err := p.OnlyWhatItsKindTakes(); err != nil {
			return err
		}
		event := domain.Event{ActorID: a.Member.ID, ApproverID: by.ID, ProposalID: p.ProposalID, At: s.now()}
		var issue domain.Issue
		var err error
		switch p.Kind {
		case domain.ProposeCreate:
			issue, err = s.applyCreate(tx, a, p, &event)
		case domain.ProposeClose, domain.ProposeUpdate:
			issue, err = s.applyFields(tx, p, &event)
		case domain.ProposeAddBlocker, domain.ProposeRemoveBlocker:
			issue, err = s.applyBlocker(tx, p, &event)
		default:
			return domain.Invalidf("kind", "Choose create, close, update, add_blocker or remove_blocker.")
		}
		if err != nil {
			return err
		}
		event.IssueID = issue.ID
		if err := tx.InsertEvent(event); err != nil {
			return err
		}
		view, err = loadView(tx, issue)
		return err
	})
	return view, err
}

const approversOnly = "Only an approver decides what agents propose. An owner of the workspace can change your role."

// ProposalWritten finds what a proposal wrote, or nil. It is asked as the
// approver, in nobody else's name, so it works also when the agent that
// proposed has lost its access. One written in a project they cannot open
// reads as not written.
func (s *Service) ProposalWritten(ctx context.Context, a Actor, proposalID string) (applied *domain.Applied, err error) {
	if !a.Member.Role.Approves() {
		return nil, domain.Forbiddenf(approversOnly)
	}
	if !domain.ValidProposalID(proposalID) {
		return nil, domain.Invalidf("proposal_id", "Name the proposal this change comes from.")
	}
	err = s.in(ctx, a, func(tx ports.Tx) error {
		applied, err = tx.ProposalApplied(proposalID)
		return err
	})
	return applied, err
}

// alreadyApplied refuses a proposal that was written, and says by whose
// approval.
func alreadyApplied(tx ports.Tx, proposalID string) error {
	applied, err := tx.ProposalApplied(proposalID)
	if err != nil || applied == nil {
		return err
	}
	refused := domain.Conflictf("proposal_id", "That proposal has already been applied. Nothing was written this time.")
	refused.Applied = applied
	return refused
}

// opensAll refuses an approver who cannot open every project the change is
// in. A link between two issues may be in two.
func opensAll(tx ports.Tx, approverID string, p domain.Proposed) error {
	projects := []string{strings.ToUpper(strings.TrimSpace(p.Project))}
	for _, key := range []string{p.Issue, p.Blocker} {
		project, _, _ := domain.ParseIssueKey(key)
		projects = append(projects, project)
	}
	members, err := tx.Members()
	if err != nil {
		return err
	}
	for _, m := range members {
		if m.ID != approverID {
			continue
		}
		for _, project := range projects {
			if project != "" && !m.Opens(project) {
				return domain.Forbiddenf(noApprover)
			}
		}
		return nil
	}
	return domain.Forbiddenf(noApprover)
}

func (s *Service) applyCreate(tx ports.Tx, a AgentActor, p domain.Proposed, event *domain.Event) (domain.Issue, error) {
	var none domain.Issue
	title, err := domain.CleanTitle(p.Title)
	if err != nil {
		return none, err
	}
	n := domain.Issue{WorkspaceID: a.Workspace.ID, Title: title, Status: domain.Backlog, Version: 1,
		CreatedAt: event.At, UpdatedAt: event.At, StatusChangedAt: event.At}
	if p.Description != nil {
		if n.Description, err = domain.CleanDescription(*p.Description); err != nil {
			return none, err
		}
	}
	if p.Criteria != nil {
		if n.Criteria, err = domain.CleanCriteria(*p.Criteria); err != nil {
			return none, err
		}
	}
	if p.Priority != nil {
		if _, ok := domain.ParsePriority(string(*p.Priority)); !ok {
			return none, domain.Invalidf("priority", "Choose urgent, high, medium or low, or leave the priority unset.")
		}
		n.Priority = *p.Priority
	}
	if p.AssigneeID != nil {
		return none, domain.Invalidf("assignee_id", "A new issue an agent proposes starts with nobody holding it.")
	}
	project, err := tx.ProjectByKey(strings.ToUpper(p.Project))
	if err != nil {
		return none, err
	}
	n.ProjectID, n.ProjectKey = project.ID, project.Key
	if n.Number, err = tx.AllocateNumbers(project.ID, 1); err != nil {
		return none, err
	}
	event.Kind = domain.EventCreated
	return tx.InsertIssue(n)
}

// applyFields closes an issue or changes its fields, after checking that
// each field involved still reads as it did when the agent proposed.
func (s *Service) applyFields(tx ports.Tx, p domain.Proposed, event *domain.Event) (domain.Issue, error) {
	issue, err := issueByKey(tx, p.Issue, true)
	if err != nil {
		return issue, err
	}
	var patch domain.Patch
	e := p.Expect
	if p.Kind == domain.ProposeClose {
		if p.Description != nil || p.Criteria != nil || p.Priority != nil || p.AssigneeID != nil {
			return issue, domain.Invalidf("kind", "Closing an issue changes its status and nothing else.")
		}
		if e.Status == nil || *e.Status != issue.Status {
			return issue, domain.VoidError("status")
		}
		done := domain.Done
		patch.Status = &done
	} else {
		if p.Description != nil {
			if e.Description == nil || *e.Description != issue.Description {
				return issue, domain.VoidError("description")
			}
			patch.Description = p.Description
		}
		if p.Criteria != nil {
			if e.Criteria == nil || !equalCriteria(*e.Criteria, issue.Criteria) {
				return issue, domain.VoidError("criteria")
			}
			patch.Criteria = p.Criteria
		}
		if p.Priority != nil {
			if e.Priority == nil || *e.Priority != issue.Priority {
				return issue, domain.VoidError("priority")
			}
			patch.Priority = p.Priority
		}
		if p.AssigneeID != nil {
			if e.AssigneeID == nil || *e.AssigneeID != issue.AssigneeID {
				return issue, domain.VoidError("assignee")
			}
			if err := checkAssignee(tx, *p.AssigneeID, issue.ProjectKey); err != nil {
				return issue, err
			}
			patch.AssigneeID = p.AssigneeID
		}
	}
	changes, err := issue.Apply(patch, event.At)
	if err != nil {
		return issue, err
	}
	if len(changes) == 0 {
		return issue, domain.Invalidf("", "This proposal would change nothing: %s already reads that way.", issue.Key())
	}
	if changes, err = endClaimIfTaken(tx, issue, changes); err != nil {
		return issue, err
	}
	event.Kind, event.Changes = domain.EventChanged, changes
	return issue, tx.UpdateIssue(issue)
}

func equalCriteria(a, b []domain.Criterion) bool {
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

func (s *Service) applyBlocker(tx ports.Tx, p domain.Proposed, event *domain.Event) (domain.Issue, error) {
	var none domain.Issue
	if err := tx.LockBlockers(); err != nil {
		return none, err
	}
	issue, err := issueByKey(tx, p.Issue, true)
	if err != nil {
		return none, err
	}
	blocker, err := issueByKey(tx, p.Blocker, false)
	if err != nil {
		return none, err
	}
	if p.Kind == domain.ProposeRemoveBlocker {
		removed, err := tx.RemoveBlocker(issue.ID, blocker.ID)
		if err != nil {
			return none, err
		}
		if !removed {
			return none, domain.VoidError("blockers")
		}
		event.Kind = domain.EventBlockerRemoved
		event.Changes = []domain.Change{{Field: "blockers", Old: blocker.Key(), New: nil}}
		return issue, nil
	}
	if blocker.ID == issue.ID {
		return none, domain.Invalidf("blocker", "An issue cannot wait on itself. Choose another issue.")
	}
	loop, err := tx.WaitsOn(blocker.ID, issue.ID)
	if err != nil {
		return none, err
	}
	if loop {
		return none, domain.Invalidf("blocker", "%s already waits on %s, so neither could ever start.", blocker.Key(), issue.Key())
	}
	added, err := tx.AddBlocker(issue.ID, blocker.ID)
	if err != nil {
		return none, err
	}
	if !added {
		return none, domain.VoidError("blockers")
	}
	event.Kind = domain.EventBlockerAdded
	event.Changes = []domain.Change{{Field: "blockers", Old: nil, New: blocker.Key()}}
	return issue, nil
}
