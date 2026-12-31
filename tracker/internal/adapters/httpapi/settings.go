package httpapi

import (
	"net/http"
	"strings"

	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/github"
	"github.com/NandoSerrano85/Zentik/tracker/internal/app"
	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
)

type linkedProjectJSON struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	// Repository is the GitHub repository this project hears from, or null.
	Repository *string `json:"repository"`
}

func (s *Server) hearsGitHub() bool { return len(s.GitHubSecret) >= github.MinSecret }

// settings is what an approver needs to add people and to connect GitHub.
// The webhook's secret is not in it; it has an address of its own, asked
// only when somebody wants to see it.
func (s *Server) settings(w http.ResponseWriter, r *http.Request, a app.Actor) error {
	projects, err := s.Service.Settings(r.Context(), a)
	if err != nil {
		return err
	}
	type webhookJSON struct {
		// On is false when this server was given no secret for GitHub, and
		// so refuses every delivery.
		On   bool   `json:"on"`
		Path string `json:"path"`
	}
	out := struct {
		SignInIssuer string              `json:"sign_in_issuer"`
		Webhook      webhookJSON         `json:"webhook"`
		Projects     []linkedProjectJSON `json:"projects"`
	}{s.Verifier.Issuer(), webhookJSON{s.hearsGitHub(), strings.Replace(GitHubPattern, "{workspace}", a.Workspace.ID, 1)}, []linkedProjectJSON{}}
	for _, p := range projects {
		out.Projects = append(out.Projects, linkedProjectJSON{p.Key, p.Name, ptr(p.Repository)})
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

// addPerson takes no kind: readJSON refuses a request that names one. Why
// agents are not added here is said at app.Service.AddPerson.
func (s *Server) addPerson(w http.ResponseWriter, r *http.Request, a app.Actor) error {
	var in struct {
		Name     string `json:"name"`
		Subject  string `json:"subject"`
		Approver bool   `json:"approver"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	subject, err := s.Verifier.SubjectFor(in.Subject)
	if err != nil {
		return err
	}
	m, err := s.Service.AddPerson(r.Context(), a, in.Name, subject, in.Approver)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, member(m))
	return nil
}

func (s *Server) setRepository(w http.ResponseWriter, r *http.Request, a app.Actor) error {
	// A pointer, so that a request which forgot the field does not unlink.
	var in struct {
		Repository *string `json:"repository"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.Repository == nil {
		return domain.Invalidf("repository", "Give the repository as owner/name, or empty to unlink the project.")
	}
	p, err := s.Service.SetRepository(r.Context(), a, r.PathValue("project"), *in.Repository)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, linkedProjectJSON{p.Key, p.Name, ptr(p.Repository)})
	return nil
}

func (s *Server) webhookSecret(w http.ResponseWriter, r *http.Request, a app.Actor) error {
	if err := s.Service.MayReadWebhookSecret(a); err != nil {
		return err
	}
	if !s.hearsGitHub() {
		return domain.NotFoundf("This server is not set up to hear from GitHub, so there is no secret to show.")
	}
	writeJSON(w, http.StatusOK, map[string]string{"secret": string(github.WorkspaceSecret(s.GitHubSecret, a.Workspace.ID))})
	return nil
}
