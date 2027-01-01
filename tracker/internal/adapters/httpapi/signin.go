package httpapi

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/NandoSerrano85/Zentik/tracker/internal/app"
)

// maxSignInBody is the most a stranger may send: a device's answer, a link
// and what is around them.
const maxSignInBody = 24 << 10

// SignInRoute is one of the few that answer somebody nobody knows yet. Each
// takes only what it names, writes nothing unless a passkey or a link is
// proved, and is not there at all where a provider signs people in.
type SignInRoute struct {
	Method  string
	Pattern string
	handle  func(*Server, http.ResponseWriter, *http.Request) error
}

// SignInRoutes lists them. The tests walk this list, as they do Routes.
func SignInRoutes() []SignInRoute {
	return []SignInRoute{
		{Method: "POST", Pattern: "/v1/sign-in/options", handle: (*Server).signInOptions},
		{Method: "POST", Pattern: "/v1/sign-in", handle: (*Server).signIn},
		{Method: "POST", Pattern: "/v1/sign-out", handle: (*Server).signOut},
		{Method: "POST", Pattern: "/v1/links/look", handle: (*Server).lookAtLink},
		{Method: "POST", Pattern: "/v1/links/open", handle: (*Server).openLink},
	}
}

func (s *Server) wrapSignIn(rt SignInRoute) http.Handler {
	return s.reply(rt.Method, rt.Pattern, func(w http.ResponseWriter, r *http.Request) error { return rt.handle(s, w, r) })
}

type signedInJSON struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

func signedIn(w http.ResponseWriter, in app.SignedIn, err error) error {
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, signedInJSON{Token: in.Token, ExpiresAt: in.ExpiresAt})
	return nil
}

func (s *Server) signInOptions(w http.ResponseWriter, r *http.Request) error {
	if err := readJSONUpTo(maxSignInBody, w, r, &struct{}{}); err != nil {
		return err
	}
	show, err := s.Service.SignInOptions(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]json.RawMessage{"show": show})
	return nil
}

func (s *Server) signIn(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Shown json.RawMessage `json:"shown"`
	}
	if err := readJSONUpTo(maxSignInBody, w, r, &in); err != nil {
		return err
	}
	got, err := s.Service.SignIn(r.Context(), in.Shown)
	return signedIn(w, got, err)
}

// signOut ends the session whose token it is sent, and answers the same for
// any other, so it tells nobody which tokens stand.
func (s *Server) signOut(w http.ResponseWriter, r *http.Request) error {
	if err := s.Service.SignOut(r.Context(), bearer(r)); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) lookAtLink(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Link string `json:"link"`
	}
	if err := readJSONUpTo(maxSignInBody, w, r, &in); err != nil {
		return err
	}
	l, err := s.Service.LookAtLink(r.Context(), in.Link)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"workspace": l.Workspace, "name": l.Name, "create": l.Create, "show": l.Show})
	return nil
}

func (s *Server) openLink(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Link  string          `json:"link"`
		Made  json.RawMessage `json:"made"`
		Shown json.RawMessage `json:"shown"`
	}
	if err := readJSONUpTo(maxSignInBody, w, r, &in); err != nil {
		return err
	}
	got, err := s.Service.OpenLink(r.Context(), in.Link, in.Made, in.Shown)
	return signedIn(w, got, err)
}
