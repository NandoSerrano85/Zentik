package app

import (
	"context"
	"slices"
	"strings"

	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
	"github.com/NandoSerrano85/Zentik/tracker/internal/ports"
)

// PersonView is a member as an owner sees them, with every change to their
// access.
type PersonView struct {
	Member  domain.Member
	History []domain.AccessEvent
}

// People lists everybody in the workspace, agents and those whose access
// ended among them, for an owner.
func (s *Service) People(ctx context.Context, a Actor) ([]PersonView, error) {
	out := []PersonView{}
	err := s.own(ctx, a, func(tx ports.Tx) error {
		members, err := tx.Members()
		if err != nil {
			return err
		}
		events, err := tx.AccessEvents()
		if err != nil {
			return err
		}
		by := map[string][]domain.AccessEvent{}
		for _, e := range events {
			by[e.MemberID] = append(by[e.MemberID], e)
		}
		for _, m := range members {
			out = append(out, PersonView{Member: m, History: by[m.ID]})
		}
		return nil
	})
	return out, err
}

type NewMember struct {
	Kind        domain.MemberKind
	Name        string
	Subject     string // what the sign-in provider calls them; an agent needs one
	Role        domain.Role
	AllProjects bool
	Projects    []string // keys
}

// AddMember adds a person or an agent to the workspace, for an owner. What
// they may do and open is always said, never assumed.
func (s *Service) AddMember(ctx context.Context, a Actor, in NewMember) (domain.Member, error) {
	none := domain.Member{}
	if err := a.MustOwn(); err != nil {
		return none, err
	}
	if in.Kind != domain.Person && in.Kind != domain.Agent {
		return none, domain.Invalidf("kind", "Choose person or agent.")
	}
	name, err := domain.CleanName("name", "the member", in.Name)
	if err != nil {
		return none, err
	}
	subject, err := domain.CleanSubject("sign_in", in.Subject)
	if err != nil {
		return none, err
	}
	if in.Kind == domain.Agent && subject == "" {
		return none, domain.Invalidf("sign_in", "Give the agent's sign-in subject. The MCP server names the agent by it.")
	}
	m := domain.Member{WorkspaceID: a.Workspace.ID, Kind: in.Kind, Name: name, Subject: subject, Role: in.Role, AllProjects: in.AllProjects, Projects: in.Projects, AddedAt: s.now()}
	err = s.own(ctx, a, func(tx ports.Tx) error {
		if err := tx.LockAccess(); err != nil {
			return err
		}
		if err := checkAccess(tx, &m); err != nil {
			return err
		}
		if m, err = tx.InsertMember(m); err != nil {
			return err
		}
		return tx.InsertAccessEvent(domain.AccessEvent{MemberID: m.ID, ActorID: a.Member.ID, Kind: domain.AccessAdded, Changes: m.AccessGiven(), At: m.AddedAt})
	})
	return m, err
}

// checkAccess makes sure a member's role and projects can stand together,
// and puts the projects in order.
func checkAccess(tx ports.Tx, m *domain.Member) error {
	if m.Kind == domain.Agent {
		if m.Role != "" {
			return domain.Invalidf("role", "An agent has no role. It works on the issue it holds, and a person decides the rest.")
		}
	} else if _, ok := domain.ParseRole(string(m.Role)); !ok {
		return domain.Invalidf("role", "Choose viewer, member, approver or owner.")
	}
	if m.Role == domain.RoleOwner && m.Subject == "" {
		return domain.Invalidf("role", "An owner has to be able to sign in, and this person has no sign-in identifier.")
	}
	if m.Role == domain.RoleOwner && !m.AllProjects {
		return domain.Invalidf("projects", "An owner opens every project. Choose every project, or another role.")
	}
	if m.AllProjects {
		if len(m.Projects) > 0 {
			return domain.Invalidf("projects", "Choose every project, or name the ones they can open, and not both.")
		}
		return nil
	}
	projects, err := tx.Projects()
	if err != nil {
		return err
	}
	keys := []string{}
	for _, key := range m.Projects {
		key = strings.ToUpper(strings.TrimSpace(key))
		if !slices.ContainsFunc(projects, func(p domain.Project) bool { return p.Key == key }) {
			return domain.Invalidf("projects", "One of those projects is not in this workspace. Choose from the ones that are.")
		}
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return domain.Invalidf("projects", "Choose at least one project, or every project.")
	}
	slices.Sort(keys)
	m.Projects = keys
	return nil
}

// AccessChange is what to change about somebody's access. A nil field is
// left alone.
type AccessChange struct {
	Role *domain.Role
	// AllProjects and Projects are given together.
	AllProjects *bool
	Projects    []string
	// Ended ends their access, or gives it back as it was. It is given alone.
	Ended *bool
}

// ChangeAccess changes what a member may do and open, for an owner, and
// records who changed it. It takes effect on their next request, whatever
// they had open.
func (s *Service) ChangeAccess(ctx context.Context, a Actor, memberID string, version int, c AccessChange) (domain.Member, error) {
	var m domain.Member
	err := s.own(ctx, a, func(tx ports.Tx) error {
		if err := tx.LockAccess(); err != nil {
			return err
		}
		members, err := tx.Members()
		if err != nil {
			return err
		}
		k := slices.IndexFunc(members, func(x domain.Member) bool { return x.ID == memberID })
		if k < 0 {
			return domain.NotFoundf("There is nobody with that id in this workspace.")
		}
		was := members[k]
		m = was
		if version != was.Version {
			return &domain.Error{Kind: domain.Stale, Message: was.Name + "'s access changed since you opened it. Nothing was saved. Check it as it is now and try again."}
		}
		now := s.now()
		event := domain.AccessEvent{MemberID: m.ID, ActorID: a.Member.ID, Kind: domain.AccessChanged, At: now}
		switch {
		case c.Ended != nil && (c.Role != nil || c.AllProjects != nil || c.Projects != nil):
			return domain.Invalidf("ended", "End somebody's access or give it back on its own, and change the rest after.")
		case c.Ended != nil && *c.Ended == (was.EndedAt != nil):
			return nil
		case c.Ended != nil && *c.Ended:
			m.EndedAt, event.Kind = &now, domain.AccessEnded
		case c.Ended != nil:
			m.EndedAt, event.Kind = nil, domain.AccessRestored
			event.Changes = m.AccessGiven()
		case was.EndedAt != nil:
			return domain.Conflictf("", "%s's access has ended. Give it back before you change it.", was.Name)
		default:
			if c.Role != nil {
				m.Role = *c.Role
			}
			if c.AllProjects != nil {
				m.AllProjects, m.Projects = *c.AllProjects, c.Projects
			} else if c.Projects != nil {
				return domain.Invalidf("projects", "Say with the projects whether they open every project.")
			}
			if err := checkAccess(tx, &m); err != nil {
				return err
			}
			if event.Changes = m.AccessSince(was); len(event.Changes) == 0 {
				return nil
			}
		}
		if event.Changes == nil {
			event.Changes = []domain.Change{}
		}
		m.Version++
		// An agent does not keep an issue it can no longer reach.
		if claim, err := tx.ClaimHeldBy(m.ID); err != nil {
			return err
		} else if claim != nil {
			issue, err := tx.IssueByID(claim.IssueID)
			if err != nil {
				return err
			}
			// Asked again now that the issue is held: the agent may have let
			// it go meanwhile.
			if claim, err = tx.ClaimOn(issue.ID); err != nil {
				return err
			}
			if claim != nil && claim.AgentID == m.ID && !m.Opens(issue.ProjectKey) {
				if err := takeBack(tx, a, &issue, claim, now); err != nil {
					return err
				}
			}
		}
		// Recorded first: this owner may be giving up the right to record it.
		if err := tx.InsertAccessEvent(event); err != nil {
			return err
		}
		return tx.UpdateAccess(m)
	})
	return m, err
}
