package main

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/postgres"
	"github.com/NandoSerrano85/Zentik/tracker/internal/app"
	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
	"github.com/NandoSerrano85/Zentik/tracker/internal/testdb"
)

// The two commands an operator gives people and agents access with: what is
// not said is refused rather than guessed, and nobody but an owner is obeyed.
func TestAddMemberAndSetAccess(t *testing.T) {
	ctx := t.Context()
	url := testdb.URL(t)
	if _, err := postgres.Migrate(ctx, url, nil); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZENTIK_DATABASE_URL", url)
	store, err := postgres.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	raw := make([]byte, 6)
	_, _ = rand.Read(raw)
	run := hex.EncodeToString(raw)
	svc := app.New(store, nil)
	owner := domain.Identity{Subject: "dev:owner-" + run}
	made, err := svc.CreateWorkspace(ctx, owner, app.NewWorkspace{Name: "Commands " + run, MemberName: "Olive Owner"})
	if err != nil {
		t.Fatal(err)
	}
	ws := made.Workspace
	actor, err := svc.ActorIn(ctx, owner, ws.Slug)
	if err != nil {
		t.Fatal(err)
	}
	for key, name := range map[string]string{"CHK": "Checkout", "PAY": "Payroll"} {
		if _, err := svc.CreateProject(ctx, actor, key, name); err != nil {
			t.Fatal(err)
		}
	}
	base := []string{"--workspace", ws.Slug, "--as", owner.Subject}
	add := func(args ...string) error { return addMember(ctx, append(slices.Clone(base), args...)) }
	set := func(args ...string) error { return setAccess(ctx, append(slices.Clone(base), args...)) }
	refused := func(err error, want string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("got %v, want a refusal that says %q", err, want)
		}
	}
	is := func(name, want string) {
		t.Helper()
		people, err := svc.People(ctx, actor)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range people {
			if p.Name == name {
				if got := access(p); got != want {
					t.Fatalf("%s: got %q, want %q", name, got, want)
				}
				return
			}
		}
		t.Fatalf("%s is not there", name)
	}
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	// Whoever is made an owner has to be able to come in.
	refused(add("--name", "Nameless", "--role", "owner", "--projects", "all"), "able to sign in")
	// A word that belongs to no option is a value cut short.
	refused(add("--name", "Cam", "Lee", "--subject", "dev:cam-"+run, "--role", "member", "--projects", "CHK"), "Lee")
	refused(set("--name", "Olive Owner", "--projects", "CHK", "PAY"), "PAY")
	refused(add("--kind", "agent", "--name", "bad\x1b[2J", "--subject", "agent:bad-"+run, "--projects", "all"), "nobody can see")

	cam := []string{"--name", "Cam", "--subject", "dev:cam-" + run}
	refused(add(append(cam, "--role", "member")...), "--projects")
	refused(add(append(cam, "--projects", "all")...), "--role")
	refused(add(append(cam, "--role", "member", "--projects", "NOPE")...), "not in this workspace")
	ok(add(append(cam, "--role", "member", "--projects", "CHK")...))
	is("Cam", "member, opens CHK")
	ok(add("--kind", "agent", "--name", "builder-1", "--subject", "agent:"+run, "--projects", "all"))
	is("builder-1", "an agent, opens every project")

	refused(set("--name", "Cam"), "--role")
	refused(set("--name", "Cam", "--end", "--role", "viewer"), "alone")
	refused(set("--name", "Cam", "--end", "--restore"), "alone")
	refused(set("--name", "Nobody", "--end"), "nobody in")
	ok(set("--name", "cam", "--role", "approver"))
	is("Cam", "approver, opens CHK")
	ok(set("--name", "Cam", "--projects", "CHK,PAY"))
	is("Cam", "approver, opens CHK, PAY")
	ok(set("--name", "Cam", "--end"))
	is("Cam", "access ended")
	ok(set("--name", "Cam", "--restore"))
	is("Cam", "approver, opens CHK, PAY")
	ok(set("--name", "builder-1", "--projects", " ALL "))
	is("builder-1", "an agent, opens every project")
	ok(set("--name", "builder-1", "--projects", "PAY"))
	is("builder-1", "an agent, opens PAY")
	refused(set("--name", "Olive Owner", "--end"), "at least one owner")

	// A name is one member's alone, so the command cannot end the wrong one's.
	refused(add("--name", "CAM", "--subject", "dev:other-"+run, "--role", "viewer", "--projects", "all"), "name")

	// A command is the operator's doing. Whoever it names has not come in by
	// it: their identifier can still be put right, and an owner nobody has
	// seen does not let the last one go.
	ok(add("--name", "Second", "--subject", "dev:second-"+run, "--role", "owner", "--projects", "all"))
	second := []string{"--workspace", ws.Slug, "--as", "dev:second-" + run}
	ok(gateReport(ctx, second))
	ok(addMember(ctx, append(slices.Clone(second), "--name", "Dee", "--role", "viewer", "--projects", "CHK")))
	ok(setAccess(ctx, append(slices.Clone(second), "--name", "Dee", "--role", "member")))
	ok(linkRepository(ctx, append(slices.Clone(second), "--project", "CHK", "--repository", "acme/checkout-"+run)))
	file := filepath.Join(t.TempDir(), "github")
	ok(os.WriteFile(file, []byte(hex.EncodeToString(append(raw, make([]byte, 32)...))), 0o600))
	t.Setenv("ZENTIK_GITHUB_WEBHOOK_SECRET_FILE", file)
	ok(webhookSecret(ctx, second))
	people, err := svc.People(ctx, actor)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range people {
		if p.SignedIn != (p.Name == "Olive Owner") {
			t.Errorf("%s: signed in %v, and only Olive came in", p.Name, p.SignedIn)
		}
	}
	refused(set("--name", "Olive Owner", "--end"), "at least one owner")

	// Somebody who is no owner is not obeyed, though they can name one.
	base = []string{"--workspace", ws.Slug, "--as", "dev:cam-" + run}
	refused(add("--name", "Friend", "--subject", "dev:friend-"+run, "--role", "owner", "--projects", "all"), "owner")
	refused(set("--name", "builder-1", "--projects", "all"), "owner")
}
