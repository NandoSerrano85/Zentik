package httpapi

import (
	"net/http"
	"time"

	"github.com/NandoSerrano85/Zentik/tracker/internal/app"
	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
)

type accessEventJSON struct {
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
	Version     int        `json:"version"`
}

func person(m domain.Member) personJSON {
	projects := m.Projects
	if projects == nil {
		projects = []string{}
	}
	return personJSON{memberJSON: member(m), SignIn: ptr(m.Subject), AllProjects: m.AllProjects, Projects: projects, EndedAt: m.EndedAt, Version: m.Version}
}

func (s *Server) people(w http.ResponseWriter, r *http.Request, a app.Actor) error {
	list, err := s.Service.People(r.Context(), a)
	if err != nil {
		return err
	}
	type entry struct {
		personJSON
		History []accessEventJSON `json:"history"`
	}
	out := []entry{}
	for _, p := range list {
		e := entry{personJSON: person(p.Member), History: []accessEventJSON{}}
		for _, h := range p.History {
			e.History = append(e.History, accessEventJSON{ActorID: h.ActorID, Kind: h.Kind, Changes: h.Changes, At: h.At})
		}
		out = append(out, e)
	}
	writeJSON(w, http.StatusOK, map[string]any{"people": out})
	return nil
}

func (s *Server) addPerson(w http.ResponseWriter, r *http.Request, a app.Actor) error {
	var in struct {
		Kind        string   `json:"kind"`
		Name        string   `json:"name"`
		SignIn      string   `json:"sign_in"`
		Role        string   `json:"role"`
		AllProjects bool     `json:"all_projects"`
		Projects    []string `json:"projects"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.SignIn == "" {
		return domain.Invalidf("sign_in", "Give the identifier the sign-in provider has for them. Without it they cannot sign in.")
	}
	m, err := s.Service.AddMember(r.Context(), a, app.NewMember{Kind: domain.MemberKind(in.Kind), Name: in.Name, Subject: in.SignIn,
		Role: domain.Role(in.Role), AllProjects: in.AllProjects, Projects: in.Projects})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, person(m))
	return nil
}

func (s *Server) changePerson(w http.ResponseWriter, r *http.Request, a app.Actor) error {
	var in struct {
		Version     *int     `json:"version"`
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
		app.AccessChange{Role: (*domain.Role)(in.Role), AllProjects: in.AllProjects, Projects: in.Projects, Ended: in.Ended})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, person(m))
	return nil
}
