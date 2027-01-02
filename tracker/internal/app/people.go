package app

import (
	"context"
	"slices"
	"strings"

	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
	"github.com/NandoSerrano85/Zentik/tracker/internal/ports"
)

// People lists everybody in the workspace, agents and those whose access
// ended among them, for an owner.
func (s *Service) People(ctx context.Context, a Actor) (out []domain.Member, err error) {
	err = s.own(ctx, a, func(tx ports.Tx) error {
		out, err = tx.Members()
		return err
	})
	return out, err
}

// AccessPage is how many changes to somebody's access are read at a time.
const AccessPage = 50

// AccessHistory lists changes to one member's access, newest first, for an
// owner: the newest, or those before the one numbered before. more says that
// there are older ones.
func (s *Service) AccessHistory(ctx context.Context, a Actor, memberID string, before int) (out []domain.AccessEvent, more bool, err error) {
	if before < 0 {
		return nil, false, domain.Invalidf("before", "Give the number of the change to read back from.")
	}
	err = s.own(ctx, a, func(tx ports.Tx) error {
		members, err := tx.Members()
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(members, func(m domain.Member) bool { return m.ID == memberID }) {
			return domain.NotFoundf(nobody)
		}
		out, err = tx.AccessEvents(memberID, before, AccessPage+1)
		return err
	})
	if len(out) > AccessPage {
		out, more = out[:AccessPage], true
	}
	return out, more, err
}

const nobody = "There is nobody with that id in this workspace."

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
//
// Where people sign in with passkeys, a person is given a link, which comes
// back with them.
func (s *Service) AddMember(ctx context.Context, a Actor, in NewMember) (domain.Member, *NewLink, error) {
	none, link := domain.Member{}, (*NewLink)(nil)
	if err := a.MustOwn(); err != nil {
		return none, nil, err
	}
	byLink := s.Passkeys() && in.Kind == domain.Person
	if in.Kind != domain.Person && in.Kind != domain.Agent {
		return none, nil, domain.Invalidf("kind", "Choose person or agent.")
	}
	name, err := domain.CleanName("name", "the member", in.Name)
	if err != nil {
		return none, nil, err
	}
	subject, err := domain.CleanSubject("sign_in", in.Subject)
	if err != nil {
		return none, nil, err
	}
	if in.Kind == domain.Agent && subject == "" {
		return none, nil, domain.Invalidf("sign_in", "Give the agent's sign-in subject. The MCP server names the agent by it.")
	}
	if byLink && subject != "" {
		return none, nil, domain.Invalidf("sign_in", "People join by a link here. Leave the sign-in identifier out.")
	}
	if byLink && in.Role == domain.RoleOwner {
		return none, nil, domain.Invalidf("role", ownersJoinFirst)
	}
	m := domain.Member{WorkspaceID: a.Workspace.ID, Kind: in.Kind, Name: name, Subject: subject, Role: in.Role, AllProjects: in.AllProjects, Projects: in.Projects, AddedAt: s.now()}
	err = s.settingAccess(ctx, a, "", func(tx ports.Tx) error {
		if err := checkAccess(tx, &m); err != nil {
			return err
		}
		if m, err = tx.InsertMember(m); err != nil {
			return err
		}
		if err := tx.InsertAccessEvent(domain.AccessEvent{MemberID: m.ID, ActorID: a.Member.ID, Kind: domain.AccessAdded, Changes: m.AccessGiven(), At: m.AddedAt}); err != nil || !byLink {
			return err
		}
		made, err := s.linkFor(tx, a.Member.ID, m.ID, newUUID())
		if err != nil {
			return err
		}
		link = &made
		m, err = member(tx, m.ID)
		return err
	})
	if err != nil {
		return none, nil, err
	}
	return m, link, nil
}

// ownersJoinFirst is why nobody is made an owner by a link: whoever got hold
// of it would own the workspace.
const ownersJoinFirst = "Somebody becomes an owner after they have joined, and not by the link itself. Choose another role for now."

// settingAccess is own, for a change to one member's access, or to add one
// when memberID is "". Nobody else is changing anybody's meanwhile, and if
// the member is an agent it is doing nothing. The locks come before any issue
// is held, which is the order an agent takes them in. Of two owners who act
// on each other, the second waits here, and then is asked again whether they
// are still an owner.
func (s *Service) settingAccess(ctx context.Context, a Actor, memberID string, fn func(ports.Tx) error) error {
	if err := a.MustOwn(); err != nil {
		return err
	}
	if memberID != "" && !domain.ValidID(memberID) {
		return domain.NotFoundf(nobody)
	}
	return s.store.InWorkspace(ctx, a.Workspace.ID, a.Subject, func(tx ports.Tx) error {
		if err := tx.LockWorkspace(); err != nil {
			return err
		}
		// Somebody whose sign-in was replaced meanwhile reads nobody here.
		here, err := tx.Members()
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(here, func(m domain.Member) bool {
			return m.ID == a.Member.ID && m.Role == domain.RoleOwner && m.EndedAt == nil
		}) {
			return domain.Forbiddenf("Your own access changed a moment ago. Nothing was written.")
		}
		if memberID != "" {
			if err := tx.LockMember(memberID); err != nil {
				return err
			}
		}
		if err := s.endRunOutClaims(tx); err != nil {
			return err
		}
		return fn(tx)
	})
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
	// Subject puts right what the sign-in provider calls a person. It can be
	// given until they have signed in, and not after.
	Subject *string
	Role    *domain.Role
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
	err := s.settingAccess(ctx, a, memberID, func(tx ports.Tx) error {
		was, err := member(tx, memberID)
		if err != nil {
			return err
		}
		m = was
		if version != was.Version {
			return changedSince(was)
		}
		now := s.now()
		event := domain.AccessEvent{MemberID: m.ID, ActorID: a.Member.ID, Kind: domain.AccessChanged, At: now}
		switch {
		case c.Ended != nil && (c.Subject != nil || c.Role != nil || c.AllProjects != nil || c.Projects != nil):
			return domain.Invalidf("ended", "End somebody's access or give it back on its own, and change the rest after.")
		case c.Ended != nil && *c.Ended == (was.EndedAt != nil):
			return nil
		case c.Ended != nil && *c.Ended:
			m.EndedAt, event.Kind = &now, domain.AccessEnded
		case c.Ended != nil:
			// A link they had not opened was stopped with their access.
			m.EndedAt, m.LinkUntil, event.Kind = nil, nil, domain.AccessRestored
			event.Changes = m.AccessGiven()
		case was.EndedAt != nil:
			return domain.Conflictf("", "%s's access has ended. Give it back before you change it.", was.Name)
		default:
			if c.Subject != nil {
				subject, err := domain.CleanSubject("sign_in", *c.Subject)
				switch {
				case err != nil:
					return err
				case subject == was.Subject:
				case was.Kind == domain.Person && s.Passkeys():
					return domain.Invalidf("sign_in", "People join by a link here. Make them a new one.")
				case was.Kind == domain.Agent:
					return domain.Invalidf("sign_in", "An agent keeps its sign-in. End its access and add the new one.")
				case was.SignedIn:
					return domain.Conflictf("sign_in", "%s has signed in with that identifier, so it stays theirs.", was.Name)
				case subject == "":
					return domain.Invalidf("sign_in", "Give the identifier the sign-in provider has for them.")
				}
				// A version of the tracker from before first visits were
				// recorded may have let them in.
				if wrote, err := tx.HasWritten(was.ID); err != nil {
					return err
				} else if wrote {
					return domain.Conflictf("sign_in", "%s has written here with that identifier, so it stays theirs.", was.Name)
				}
				m.Subject = subject
			}
			if c.Role != nil {
				if *c.Role == domain.RoleOwner && was.Role != domain.RoleOwner && was.SignsIn == domain.ByLink {
					return domain.Invalidf("role", ownersJoinFirst)
				}
				// Their way in is a link to come, as if one were waiting.
				if *c.Role == domain.RoleOwner && was.Role != domain.RoleOwner && was.Kind == domain.Person && s.Passkeys() && was.SignsIn != domain.ByPasskey {
					return domain.Invalidf("role", "%s has no passkey here yet. Make them a sign-in link, and make them an owner after they have joined by it.", was.Name)
				}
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
