package app

import (
	"context"
	"strings"

	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
	"github.com/NandoSerrano85/Zentik/tracker/internal/ports"
)

// What a person may set up for their workspace from the web app: who is in
// it, and which repository each project hears from. Only an approver may.
// An approver is named to decide what agents may change, so whoever could
// name one without being one could give themselves that say.

func (a Actor) mustApprove(what string) error {
	if a.Member.Kind != domain.Person || !a.Member.Approver {
		return domain.Forbiddenf("Only an approver can %s. Ask one of your team's approvers.", what)
	}
	return nil
}

// Settings lists the workspace's projects with their repositories.
func (s *Service) Settings(ctx context.Context, a Actor) ([]domain.Project, error) {
	if err := a.mustApprove("see how this workspace is set up"); err != nil {
		return nil, err
	}
	var out []domain.Project
	err := s.in(ctx, a, func(tx ports.Tx) (err error) {
		out, err = tx.Projects()
		return err
	})
	return out, err
}

// AddPerson adds a person to the actor's workspace.
//
// It adds no agent, and has no way to. A sign-in that is an agent's
// anywhere is refused by every route for people, so that whoever could add
// agents here could shut any person out of Zentik by naming that person's
// sign-in as an agent of a workspace of their own. Adding an agent stays
// with whoever runs the server: see AddMember.
//
// subject must come from the sign-in provider's own rule for one
// (ports.IdentityVerifier.SubjectFor), never as it was typed.
func (s *Service) AddPerson(ctx context.Context, a Actor, name, subject string, approver bool) (domain.Member, error) {
	if err := a.mustApprove("add people"); err != nil {
		return domain.Member{}, err
	}
	if strings.TrimSpace(subject) == "" {
		return domain.Member{}, domain.Invalidf("subject", "Give their sign-in ID. Without it they cannot open this workspace.")
	}
	return s.AddMember(ctx, a, domain.Person, name, subject, approver)
}

// SetRepository links a project to a GitHub repository, or unlinks it when
// repository is empty.
func (s *Service) SetRepository(ctx context.Context, a Actor, projectKey, repository string) (domain.Project, error) {
	if err := a.mustApprove("link a project to a repository"); err != nil {
		return domain.Project{}, err
	}
	return s.LinkRepository(ctx, a, strings.ToUpper(projectKey), strings.TrimSpace(repository))
}

// MayReadWebhookSecret says whether the actor may be shown the secret this
// workspace's webhook is signed with. Whoever holds it can sign a delivery
// that moves any issue of a linked project.
func (s *Service) MayReadWebhookSecret(a Actor) error {
	return a.mustApprove("see the webhook secret")
}
