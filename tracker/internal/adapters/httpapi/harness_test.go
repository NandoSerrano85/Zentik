package httpapi_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/httpapi"
	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/identity"
	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/jiracsv"
	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/postgres"
	"github.com/NandoSerrano85/Zentik/tracker/internal/app"
	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
	"github.com/NandoSerrano85/Zentik/tracker/internal/testdb"
)

const secret = "a-test-secret-that-is-long-enough-123"

type harness struct {
	t       *testing.T
	handler http.Handler
	svc     *app.Service
	store   *postgres.Store
	// byLink is the same tracker where people sign in with passkeys, and so
	// join by a link. Who is asking is still taken from the test.
	byLink http.Handler
	// mcpSecret is what the MCP server would present. Made afresh for each
	// test, so no credential is written down anywhere.
	mcpSecret string
	// githubSecret is what GitHub would sign with, made afresh the same way.
	githubSecret []byte
	// ahead is how far this tracker's clock runs ahead of the real one, in
	// nanoseconds. A test moves it to let a claim run out.
	ahead *atomic.Int64
	// colleague is a member populate added to a workspace, by its address.
	colleague map[string]string
}

// later moves the tracker's clock on.
func (h *harness) later(d time.Duration) { h.ahead.Add(int64(d)) }

func newHarness(t *testing.T) *harness { return harnessFor(t, true) }

// newHarnessWithout is a tracker that was never given the MCP server's secret.
func newHarnessWithout(t *testing.T) *harness { return harnessFor(t, false) }

// newPasskeyHarness is a tracker where people sign in with passkeys, as a
// deployment runs it. What it logs is kept, to be looked through.
func newPasskeyHarness(t *testing.T) (*harness, *bytes.Buffer) {
	h := harnessFor(t, true)
	logged := new(bytes.Buffer)
	p := atHome(t)
	p.Refused = func(why string) { fmt.Fprintln(logged, "refused:", why) }
	h.svc.WithPasskeys(p)
	srv := &httpapi.Server{Service: h.svc, Verifier: h.svc, Log: slog.New(slog.NewTextHandler(logged, nil)), ParseJiraCSV: jiracsv.Parse, Ready: h.store.Ping,
		MCPTokenHash: httpapi.HashMCPSecret(h.mcpSecret), GitHubSecret: h.githubSecret}
	h.handler = srv.Handler()
	return h, logged
}

func harnessFor(t *testing.T, withMCP bool) *harness {
	t.Helper()
	url := testdb.URL(t)
	ctx := context.Background()
	if _, err := postgres.Migrate(ctx, url, nil); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	store, err := postgres.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	v, err := identity.NewDev(secret)
	if err != nil {
		t.Fatal(err)
	}
	ahead := new(atomic.Int64)
	clock := func() time.Time { return time.Now().Add(time.Duration(ahead.Load())) }
	svc := app.New(store, clock)
	mcpSecret := unique("mcp") + unique("-secret") + unique("-pad")
	srv := &httpapi.Server{Service: svc, Verifier: v, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), ParseJiraCSV: jiracsv.Parse, Ready: store.Ping}
	githubSecret := []byte(unique("github") + unique("-secret") + unique("-pad"))
	if withMCP {
		srv.MCPTokenHash = httpapi.HashMCPSecret(mcpSecret)
		srv.GitHubSecret = githubSecret
	}
	joining := *srv
	joining.Service = app.New(store, clock).WithPasskeys(atHome(t))
	return &harness{t: t, handler: srv.Handler(), byLink: joining.Handler(), svc: svc, store: store, mcpSecret: mcpSecret, githubSecret: githubSecret, ahead: ahead, colleague: map[string]string{}}
}

func unique(prefix string) string {
	var b [6]byte
	rand.Read(b[:])
	return prefix + "-" + hex.EncodeToString(b[:])
}

// client is one signed-in person.
type client struct {
	h       *harness
	subject string
	token   string
	headers map[string]string
}

func (h *harness) as(subject string) *client {
	h.t.Helper()
	token, err := identity.SignDev(secret, subject, "Test "+subject, time.Hour)
	if err != nil {
		h.t.Fatal(err)
	}
	return &client{h: h, subject: subject, token: token}
}

type reply struct {
	status int
	body   []byte
}

func (r reply) json(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(r.body, &m); err != nil {
		t.Fatalf("reply is not a JSON object: %s", r.body)
	}
	return m
}

func (r reply) errorCode() string {
	var e struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	json.Unmarshal(r.body, &e)
	return e.Error.Code
}

func (c *client) send(method, path, contentType string, body io.Reader) reply {
	req := httptest.NewRequest(method, path, body)
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	for name, value := range c.headers {
		req.Header.Set(name, value)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	c.h.handler.ServeHTTP(rec, req)
	return reply{status: rec.Code, body: rec.Body.Bytes()}
}

// do sends JSON; body may be nil, a string of raw JSON, or a value to encode.
func (c *client) do(method, path string, body any) reply {
	var r io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		r = strings.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			c.h.t.Fatal(err)
		}
		r = bytes.NewReader(raw)
	}
	return c.send(method, path, "application/json", r)
}

// must sends and fails the test unless the status is the one wanted.
func (c *client) must(want int, method, path string, body any) map[string]any {
	c.h.t.Helper()
	r := c.do(method, path, body)
	if r.status != want {
		c.h.t.Fatalf("%s %s: status %d, want %d: %s", method, path, r.status, want, r.body)
	}
	return r.json(c.h.t)
}

// team is a workspace with one project, CHK, and the person who made it.
type team struct {
	*client
	slug   string
	me     string // member id
	base   string // /v1/workspaces/<slug>
	issues string // /v1/workspaces/<slug>/projects/CHK/issues
}

func (h *harness) team(name string) *team {
	h.t.Helper()
	c := h.as(unique("sub"))
	slug := unique(strings.ToLower(name))
	got := c.must(http.StatusCreated, "POST", "/v1/workspaces", map[string]any{"name": name, "slug": slug, "member_name": name + " owner"})
	tm := &team{client: c, slug: slug, base: "/v1/workspaces/" + slug}
	tm.me = got["member"].(map[string]any)["id"].(string)
	tm.issues = tm.base + "/projects/CHK/issues"
	c.must(http.StatusCreated, "POST", tm.base+"/projects", map[string]any{"key": "CHK", "name": "Checkout"})
	return tm
}

func (tm *team) newIssue(title string, fields map[string]any) map[string]any {
	tm.h.t.Helper()
	body := map[string]any{"title": title}
	for k, v := range fields {
		body[k] = v
	}
	return tm.must(http.StatusCreated, "POST", tm.issues, body)
}

func (tm *team) issue(key string) map[string]any {
	tm.h.t.Helper()
	return tm.must(http.StatusOK, "GET", tm.base+"/issues/"+key, nil)
}

func (tm *team) patch(key string, fields map[string]any) reply {
	return tm.do("PATCH", tm.base+"/issues/"+key, fields)
}

// agent adds an agent to the team and returns the MCP server acting for it:
// the server's own secret, and the agent named in a header.
func (tm *team) agent(name string) *client {
	tm.h.t.Helper()
	m := tm.addMember(domain.Agent, name, unique("agent"))
	return tm.h.mcpFor(m.Subject)
}

// mcpFor is the MCP server acting for whoever has this subject.
func (h *harness) mcpFor(subject string) *client {
	return &client{h: h, subject: subject, token: h.mcpSecret, headers: map[string]string{httpapi.AgentHeader: subject}}
}

// approvedBy is the same caller, carrying a person's token as the approver.
func (c *client) approvedBy(person *client) *client {
	headers := map[string]string{httpapi.ApproverHeader: "Bearer " + person.token}
	for k, v := range c.headers {
		headers[k] = v
	}
	return &client{h: c.h, subject: c.subject, token: c.token, headers: headers}
}

// person adds a person to the team and signs them in.
func (tm *team) person(name string, approver bool) *client {
	tm.h.t.Helper()
	role := domain.RoleMember
	if approver {
		role = domain.RoleApprover
	}
	return tm.with(name, role)
}

// with adds a person with a role, who opens the projects named or, when
// none is, every project, and signs them in.
func (tm *team) with(name string, role domain.Role, projects ...string) *client {
	tm.h.t.Helper()
	c := tm.h.as(unique("sub"))
	tm.add(app.NewMember{Kind: domain.Person, Name: name, Subject: c.subject, Role: role, AllProjects: len(projects) == 0, Projects: projects})
	return c
}

// addMember adds someone through the service, as the command line does.
func (tm *team) addMember(kind domain.MemberKind, name, subject string) domain.Member {
	tm.h.t.Helper()
	in := app.NewMember{Kind: kind, Name: name, Subject: subject, AllProjects: true}
	if kind == domain.Person {
		in.Role = domain.RoleMember
	}
	return tm.add(in)
}

func (tm *team) add(in app.NewMember) domain.Member {
	tm.h.t.Helper()
	ctx := context.Background()
	actor, err := tm.h.svc.ActorIn(ctx, domain.Identity{Subject: tm.subject}, tm.slug)
	if err != nil {
		tm.h.t.Fatal(err)
	}
	m, _, err := tm.h.svc.AddMember(ctx, actor, in)
	if err != nil {
		tm.h.t.Fatal(err)
	}
	return m
}

func history(issue map[string]any) []map[string]any {
	var out []map[string]any
	for _, h := range issue["history"].([]any) {
		out = append(out, h.(map[string]any))
	}
	return out
}

func str(v any) string { return fmt.Sprint(v) }
