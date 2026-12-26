package app

import (
	"context"
	"time"

	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
	"github.com/NandoSerrano85/Zentik/tracker/internal/ports"
)

// LinkRepository names the GitHub repository whose pull requests count for
// a project. An empty repository unlinks it. Until a project is linked,
// nothing GitHub delivers can touch its issues.
func (s *Service) LinkRepository(ctx context.Context, a Actor, projectKey, repository string) (domain.Project, error) {
	if repository != "" {
		var err error
		if repository, err = domain.ParseRepository(repository); err != nil {
			return domain.Project{}, err
		}
	}
	var p domain.Project
	err := s.in(ctx, a, func(tx ports.Tx) (err error) {
		if p, err = tx.ProjectByKey(projectKey); err != nil {
			return err
		}
		p.Repository = repository
		return tx.SetProjectRepository(p.ID, repository)
	})
	return p, err
}

// GitHubDelivery acts on one delivery from GitHub, addressed to one
// workspace. The HTTP adapter has already checked its signature.
//
// What a delivery can do is small, and all of it is here:
//
//   - A pull request links itself to the first issue key it names, in its
//     title, then its branch, then its description. One pull request, one
//     issue. The issue's project must be linked to the repository the
//     delivery names, and the branch must be in that same repository: a
//     pull request from a fork links nothing, because anyone can open one.
//   - Opening it moves an In progress issue to In review, and the agent's
//     claim ends, as when the agent hands it over itself. A draft waits
//     until it is made ready. An issue whose agent is waiting on a person's
//     answer is not moved.
//   - Merging it moves the issue to Done, from any status.
//   - A review that asks for changes moves an In review issue back: to In
//     progress when a person holds it, or when the agent that handed it
//     over is free to take it again; otherwise to Ready.
//
// It never writes a title, a description, a priority, a holder who is a
// person, a comment or a blocker, and never creates an issue. The database
// refuses each of those for a delivery, whatever this code does.
//
// The same delivery a second time changes nothing: its id is recorded in
// the same transaction as what it did. A different delivery that says what
// is already so changes nothing either.
func (s *Service) GitHubDelivery(ctx context.Context, workspaceID, deliveryID string, ev *domain.PullRequestEvent) (changed bool, err error) {
	err = s.store.InWorkspaceFromGitHub(ctx, workspaceID, func(tx ports.Tx) error {
		changed = false
		found, err := tx.WorkspaceExists()
		if err != nil {
			return err
		}
		if !found {
			return domain.NotFoundf("There is no workspace at this address.")
		}
		if ev == nil {
			return nil
		}
		first, err := tx.RecordDelivery(deliveryID)
		if err != nil || !first {
			return err
		}
		changed, err = s.pullRequest(tx, ev)
		return err
	})
	return changed, err
}

func (s *Service) pullRequest(tx ports.Tx, ev *domain.PullRequestEvent) (bool, error) {
	linked, err := tx.ProjectsLinkedTo(ev.Repository)
	if err != nil || len(linked) == 0 || ev.FromFork {
		return false, err
	}
	counts := map[string]bool{}
	for _, p := range linked {
		counts[p.Key] = true
	}
	pr := domain.PullRequest{Repository: ev.Repository, Number: ev.Number, State: ev.State}
	link, err := tx.PullRequestLink(ev.Repository, ev.Number)
	if err != nil {
		return false, err
	}
	var issue domain.Issue
	var changes []domain.Change
	newly := false
	if link == nil {
		// A pull request that is closed and was never linked has nothing to
		// say, and a review does not link what its pull request did not.
		if ev.State == "closed" || ev.Action == domain.PullChangesRequested {
			return false, nil
		}
		found := false
		if issue, found, err = issueNamed(tx, ev.Texts, counts); err != nil || !found {
			return false, err
		}
		if ok, err := tx.LinkPullRequest(issue.ID, pr); err != nil || !ok {
			return false, err
		}
		newly = true
		changes = append(changes, domain.Change{Field: "pull_request", Old: nil, New: pr.String()})
	} else {
		if issue, err = tx.IssueByKey(link.ProjectKey, link.Number, true); err != nil {
			return false, err
		}
		// Linked by hand to an issue of a project this repository does not
		// count for: its deliveries move nothing there.
		if !counts[issue.ProjectKey] {
			return false, nil
		}
		// Merged is final. A late delivery that says otherwise is out of order.
		if link.State == "merged" && ev.State != "merged" {
			return false, nil
		}
		if link.State != ev.State {
			if err := tx.SetPullRequestState(ev.Repository, ev.Number, ev.State); err != nil {
				return false, err
			}
			changes = append(changes, domain.Change{Field: "pull_request", Old: pr.String() + ", " + link.State, New: pr.String() + ", " + ev.State})
		}
	}

	now := s.now()
	kind := domain.EventPullOpened
	move := func(to domain.Status) error {
		moved, err := issue.Apply(domain.Patch{Status: &to}, now)
		if err != nil {
			return err
		}
		changes = append(changes, moved...)
		return tx.UpdateIssue(issue)
	}
	claim, err := tx.ClaimOn(issue.ID)
	if err != nil {
		return false, err
	}
	endClaim := func() error {
		if claim == nil {
			return nil
		}
		changes = append(changes, domain.Change{Field: "holder", Old: claim.AgentID, New: nil})
		return tx.DeleteClaim(issue.ID)
	}
	switch {
	case ev.State == "merged":
		kind = domain.EventPullMerged
		if issue.Status != domain.Done {
			if err := move(domain.Done); err != nil {
				return false, err
			}
			if err := endClaim(); err != nil {
				return false, err
			}
		}
	case ev.State == "closed":
		kind = domain.EventPullClosed
	case ev.Action == domain.PullChangesRequested:
		if issue.Status == domain.InReview {
			kind = domain.EventChangesRequested
			to, holder, err := s.backFromReview(tx, issue, now)
			if err != nil {
				return false, err
			}
			if err := move(to); err != nil {
				return false, err
			}
			if holder != "" {
				changes = append(changes, domain.Change{Field: "holder", Old: nil, New: holder})
			}
		}
	case (ev.Action == domain.PullOpened || newly) && !ev.Draft:
		if issue.Status == domain.InProgress && (claim == nil || !claim.Paused) {
			if err := move(domain.InReview); err != nil {
				return false, err
			}
			if err := endClaim(); err != nil {
				return false, err
			}
		}
	}
	if len(changes) == 0 {
		return false, nil
	}
	return true, tx.InsertEvent(domain.Event{IssueID: issue.ID, GitHubLogin: ev.Login, Kind: kind, Changes: changes, At: now})
}

// issueNamed finds the first issue a pull request names, among the projects
// its repository counts for, and locks it. A key of another project, or of
// an issue that is not there, is passed over.
func issueNamed(tx ports.Tx, texts []string, counts map[string]bool) (domain.Issue, bool, error) {
	for _, text := range texts {
		for _, ref := range domain.IssueKeysIn(text) {
			if !counts[ref.Project] {
				continue
			}
			issue, err := tx.IssueByKey(ref.Project, ref.Number, true)
			if domain.IsKind(err, domain.NotFound) {
				continue
			}
			return issue, err == nil, err
		}
	}
	return domain.Issue{}, false, nil
}

// backFromReview decides where an In review issue goes when a review asks
// for changes. An issue always returns to a person or to the queue: to the
// person who holds it; or to the agent that handed it over, on a new claim,
// if that agent holds nothing else; or, failing both, to Ready, where the
// next agent finds it with its history and its pull request.
func (s *Service) backFromReview(tx ports.Tx, issue domain.Issue, now time.Time) (to domain.Status, holder string, err error) {
	if issue.AssigneeID != "" {
		return domain.InProgress, "", nil
	}
	events, err := tx.Events(issue.ID)
	if err != nil {
		return "", "", err
	}
	agent := lastHolder(events)
	if agent == "" {
		return domain.Ready, "", nil
	}
	taken, err := tx.InsertClaim(domain.Claim{IssueID: issue.ID, AgentID: agent, ExpiresAt: now.Add(domain.ClaimLength)})
	if err != nil {
		return "", "", err
	}
	if !taken {
		return domain.Ready, "", nil
	}
	return domain.InProgress, agent, nil
}

// lastHolder is the agent that most recently stopped holding an issue, by
// its history, or "".
func lastHolder(events []domain.Event) string {
	for k := len(events) - 1; k >= 0; k-- {
		for _, c := range events[k].Changes {
			if was, ok := c.Old.(string); ok && c.Field == "holder" && was != "" {
				return was
			}
		}
	}
	return ""
}

// GateReport reads what the workspace's history says about real use: which
// issues agents carried from Ready to Done, and whether any change by an
// agent that needed an approver lacks one.
func (s *Service) GateReport(ctx context.Context, a Actor) (ports.GateReport, error) {
	var r ports.GateReport
	err := s.in(ctx, a, func(tx ports.Tx) (err error) {
		r, err = tx.GateReport()
		return err
	})
	return r, err
}
