package httpapi

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/NandoSerrano85/Zentik/tracker/internal/app"
	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
)

type accessEventJSON struct {
	Number  int             `json:"number"`
	ActorID string          `json:"actor_id"`
	Kind    string          `json:"kind"`
	Changes []domain.Change `json:"changes"`
	At      time.Time       `json:"at"`
}

// personJSON is a member as an owner sees them. No one else is sent it.
type personJSON struct {
	memberJSON
	// SignIn is what the sign-in provider calls them; null when they cannot
	// sign in.
	SignIn *string `json:"sign_in"`
	// AllProjects says they open every project. Otherwise Projects lists
	// the ones they do.
	AllProjects bool       `json:"all_projects"`
	Projects    []string   `json:"projects"`
	EndedAt     *time.Time `json:"ended_at"`
	// SignedIn says they have opened the workspace. Until then SignIn can be
	// put right.
	SignedIn bool `json:"signed_in"`
	// SignsIn is how they sign in: "passkey"; "link", once they have opened
	// it and not before; "provider"; or null when they cannot.
	SignsIn *string `json:"signs_in"`
	// LinkUntil is when the link they have still to open stops working. When
	// it has passed, or is null for somebody who signs in by a link, they need
	// a new one.
	LinkUntil *time.Time `json:"link_until"`
	Version   int        `json:"version"`
}

// linkJSON is a link just made. It is sent this once: only its hash is kept.
type linkJSON struct {
	Address   string    `json:"address"`
	ExpiresAt time.Time `json:"expires_at"`
}

type personAndLink struct {
	personJSON
	Link *linkJSON `json:"link,omitempty"`
}

func withLink(m domain.Member, l *app.NewLink) personAndLink {
	out := personAndLink{personJSON: person(m)}
	if l != nil {
		out.Link = &linkJSON{Address: l.Address, ExpiresAt: l.ExpiresAt}
	}
	return out
}

func person(m domain.Member) personJSON {
	projects := m.Projects
	if projects == nil {
		projects = []string{}
	}
	// The account of a passkey is the same in every workspace it opens, so
	// naming it would tell an owner here that somebody is also elsewhere.
	signIn := m.Subject
	if strings.HasPrefix(signIn, domain.PasskeyIssuer) {
		signIn = ""
	}
	return personJSON{memberJSON: member(m), SignIn: ptr(signIn), AllProjects: m.AllProjects, Projects: projects, EndedAt: m.EndedAt, SignedIn: m.SignedIn, SignsIn: ptr(string(m.SignsIn)), LinkUntil: m.LinkUntil, Version: m.Version}
}

func (s *Server) people(w http.ResponseWriter, r *http.Request, a app.Actor) error {
	list, err := s.Service.People(r.Context(), a)
	if err != nil {
		return err
	}
	out := []personJSON{}
	for _, m := range list {
		out = append(out, person(m))
	}
	writeJSON(w, http.StatusOK, map[string]any{"people": out, "by_link": s.Service.Passkeys()})
	return nil
}

func (s *Server) accessHistory(w http.ResponseWriter, r *http.Request, a app.Actor) error {
	before := 0
	if q := r.URL.Query().Get("before"); q != "" {
		n, err := strconv.Atoi(q)
		if err != nil || n < 1 || n > math.MaxInt32 {
			return domain.Invalidf("before", "Give the number of the change to read back from.")
		}
		before = n
	}
	list, more, err := s.Service.AccessHistory(r.Context(), a, r.PathValue("member"), before)
	if err != nil {
		return err
	}
	out := []accessEventJSON{}
	for _, h := range list {
		out = append(out, accessEventJSON{Number: h.Number, ActorID: h.ActorID, Kind: h.Kind, Changes: h.Changes, At: h.At})
	}
	writeJSON(w, http.StatusOK, map[string]any{"history": out, "more": more})
	return nil
}

// addPerson adds a person. An agent is added by whoever runs the server,
// with add-member: its sign-in has to be made at the MCP server too.
func (s *Server) addPerson(w http.ResponseWriter, r *http.Request, a app.Actor) error {
	var in struct {
		Name        string   `json:"name"`
		SignIn      string   `json:"sign_in"`
		Role        string   `json:"role"`
		AllProjects bool     `json:"all_projects"`
		Projects    []string `json:"projects"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.SignIn == "" && !s.Service.Passkeys() {
		return domain.Invalidf("sign_in", "Give the identifier the sign-in provider has for them. Without it they cannot sign in.")
	}
	m, link, err := s.Service.AddMember(r.Context(), a, app.NewMember{Kind: domain.Person, Name: in.Name, Subject: in.SignIn,
		Role: domain.Role(in.Role), AllProjects: in.AllProjects, Projects: in.Projects})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, withLink(m, link))
	return nil
}

// makeLink gives a person a new link, where people sign in with passkeys.
func (s *Server) makeLink(w http.ResponseWriter, r *http.Request, a app.Actor) error {
	var in struct {
		Version *int `json:"version"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.Version == nil {
		return domain.Invalidf("version", "Send the version of the access you are changing, so a change made since is not overwritten.")
	}
	m, link, err := s.Service.MakeLink(r.Context(), a, r.PathValue("member"), *in.Version)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, withLink(m, &link))
	return nil
}

func (s *Server) changePerson(w http.ResponseWriter, r *http.Request, a app.Actor) error {
	var in struct {
		Version     *int     `json:"version"`
		SignIn      *string  `json:"sign_in"`
		Role        *string  `json:"role"`
		AllProjects *bool    `json:"all_projects"`
		Projects    []string `json:"projects"`
		Ended       *bool    `json:"ended"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.Version == nil {
		return domain.Invalidf("version", "Send the version of the access you are changing, so a change made since is not overwritten.")
	}
	m, err := s.Service.ChangeAccess(r.Context(), a, r.PathValue("member"), *in.Version,
		app.AccessChange{Subject: in.SignIn, Role: (*domain.Role)(in.Role), AllProjects: in.AllProjects, Projects: in.Projects, Ended: in.Ended})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, person(m))
	return nil
}
