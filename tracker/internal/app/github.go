package app

import (
	"context"

	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
	"github.com/NandoSerrano85/Zentik/tracker/internal/ports"
)

// LinkRepository names the GitHub repository whose pull requests count for
// a project. An empty repository unlinks it. Until a project is linked,
// nothing GitHub delivers can touch its issues. It is for the command line,
// whose caller runs the server; people reach SetRepository.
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
//     title, then its branch. One pull request, one issue. It links when it
//     is opened or edited while open, or when it is first seen as it is
//     merged. The issue's project must be linked to the repository the
//     delivery names, and the branch must be in that same repository: a
//     pull request from a fork links nothing, because anyone can open one.
//   - Opening it moves an In progress issue that no agent holds to In
//     review. A draft waits until it is made ready. An issue an agent holds
//     is linked and left alone: its agent hands it over itself. So no
//     delivery of this kind ends a claim, and naming another agent's issue
//     in a pull request takes nothing from that agent.
//   - The delivery that says it was merged moves the issue to Done, from
//     any status, and ends a claim on it. That happens once: later news of
//     the same merged pull request moves nothing, so an issue a person
//     reopened stays open.
//   - A review that asks for changes, from someone with a say in the
//     repository, moves an In review issue back: to In progress when a
//     person holds it, otherwise to Ready. An issue always returns to a
//     person or to the queue; no delivery gives an agent a claim.
//
// It never writes a title, a description, a priority, a holder, a comment
// or a blocker, never creates an issue or a claim. The database refuses
// each of those for a delivery, whatever this code does.
//
// The same delivery a second time changes nothing: its id is recorded in
// the same transaction as what it did. A different delivery that says what
// is already so changes nothing either, and one older than what is already
// known about its pull request is not acted on.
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
	opens := ev.Action == domain.PullOpened || ev.Action == domain.PullReady
	// newly: this delivery linked the pull request. merged: this delivery
	// is how the tracker learned of the merge.
	newly, merged := false, false
	if link == nil {
		// A pull request links itself while it is open, when it is opened
		// or its text is edited, or as it is merged if it was never seen
		// before. Not from a review, not once it is closed, and not from
		// an edit to one that is already merged.
		opening := ev.State == "open" && (opens || ev.Action == domain.PullEdited)
		merging := ev.State == "merged" && ev.Action == domain.PullClosed
		if !opening && !merging {
			return false, nil
		}
		found := false
		if issue, found, err = issueNamed(tx, ev.Texts, counts); err != nil || !found {
			return false, err
		}
		if ok, err := tx.LinkPullRequest(issue.ID, pr, ev.UpdatedAt); err != nil || !ok {
			return false, err
		}
		newly, merged = true, merging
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
		// GitHub does not promise order. News older than what is known is
		// not news, and merged is final whatever a delivery says.
		if ev.UpdatedAt.Before(link.SeenAt) || (link.State == "merged" && ev.State != "merged") {
			return false, nil
		}
		if link.State != ev.State {
			changes = append(changes, domain.Change{Field: "pull_request", Old: pr.String() + ", " + link.State, New: pr.String() + ", " + ev.State})
			merged = ev.State == "merged"
		}
		if link.State != ev.State || ev.UpdatedAt.After(link.SeenAt) {
			if err := tx.SetPullRequestState(ev.Repository, ev.Number, ev.State, ev.UpdatedAt); err != nil {
				return false, err
			}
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
	switch {
	case merged:
		kind = domain.EventPullMerged
		if issue.Status != domain.Done {
			if err := move(domain.Done); err != nil {
				return false, err
			}
			if claim != nil {
				changes = append(changes, domain.Change{Field: "holder", Old: claim.AgentID, New: nil})
				if err := tx.DeleteClaim(issue.ID); err != nil {
					return false, err
				}
			}
		}
	case ev.State == "merged":
		// Merged, and known to be: nothing follows from hearing it again.
	case ev.State == "closed":
		kind = domain.EventPullClosed
	case ev.Action == domain.PullChangesRequested:
		if issue.Status == domain.InReview {
			kind = domain.EventChangesRequested
			to := domain.Ready
			if issue.AssigneeID != "" {
				to = domain.InProgress
			}
			if err := move(to); err != nil {
				return false, err
			}
		}
	case (opens || newly) && !ev.Draft:
		if issue.Status == domain.InProgress && claim == nil {
			if err := move(domain.InReview); err != nil {
				return false, err
			}
		}
	}
	if len(changes) == 0 {
		return false, nil
	}
	// The login is kept only where the delivery's sender did what the
	// entry says: opened the pull request, merged or closed it, asked for
	// changes. It is not whoever reopened or retitled it, or happened to
	// touch it when the tracker caught up; those entries name nobody.
	login := ""
	switch kind {
	case domain.EventPullMerged, domain.EventPullClosed:
		if ev.Action == domain.PullClosed {
			login = ev.Login
		}
	case domain.EventChangesRequested:
		login = ev.Login
	default:
		if ev.Action == domain.PullOpened {
			login = ev.Login
		}
	}
	return true, tx.InsertEvent(domain.Event{IssueID: issue.ID, GitHubLogin: login, Kind: kind, Changes: changes, At: now})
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
