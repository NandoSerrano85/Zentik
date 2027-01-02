package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/httpapi"
	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/jiracsv"
	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/passkeys"
	"github.com/NandoSerrano85/Zentik/tracker/internal/app"
	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
	"github.com/NandoSerrano85/Zentik/tracker/internal/passkeytest"
)

const home, homeHost = "https://zentik.example.com", "zentik.example.com"

func atHome(t *testing.T) *passkeys.Passkeys {
	t.Helper()
	p, err := passkeys.New(home)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func device(t *testing.T) *passkeytest.Device { return passkeytest.New(t, home, homeHost) }

// stranger is a browser that is signed in to nothing.
func (h *harness) stranger() *client { return &client{h: h} }

// started is a workspace an operator made, and the link of its owner.
func (h *harness) started(owner string) (slug, link string) {
	h.t.Helper()
	m, l, err := h.svc.StartWorkspace(context.Background(), app.NewWorkspace{Name: unique("Team"), MemberName: owner})
	if err != nil {
		h.t.Fatal(err)
	}
	return m.Workspace.Slug, linkIn(h.t, l.Address)
}

// linkIn is the secret part of a link's address.
func linkIn(t *testing.T, address any) string {
	t.Helper()
	link, ok := strings.CutPrefix(str(address), home+"/join#")
	if !ok || len(link) != 43 {
		t.Fatalf("this is not the address of a link: %v", address)
	}
	return link
}

func (h *harness) look(link string) map[string]json.RawMessage {
	h.t.Helper()
	r := h.stranger().do("POST", "/v1/links/look", map[string]any{"link": link})
	if r.status != http.StatusOK {
		h.t.Fatalf("looking at a link: %d %s", r.status, r.body)
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(r.body, &out); err != nil {
		h.t.Fatal(err)
	}
	return out
}

func (h *harness) options() json.RawMessage {
	h.t.Helper()
	r := h.stranger().do("POST", "/v1/sign-in/options", map[string]any{})
	var out map[string]json.RawMessage
	if err := json.Unmarshal(r.body, &out); err != nil || r.status != http.StatusOK {
		h.t.Fatalf("%d %s", r.status, r.body)
	}
	return out["show"]
}

// session is the client a reply signed in.
func (h *harness) session(r reply) *client {
	h.t.Helper()
	if r.status != http.StatusCreated {
		h.t.Fatalf("not signed in: %d %s", r.status, r.body)
	}
	return &client{h: h, token: str(r.json(h.t)["token"])}
}

func (h *harness) openWith(link string, made, shown json.RawMessage) reply {
	body := map[string]any{"link": link}
	if made != nil {
		body["made"] = made
	}
	if shown != nil {
		body["shown"] = shown
	}
	return h.stranger().do("POST", "/v1/links/open", body)
}

// join opens a link with a new passkey on a device, made for a question read
// just now, or for the one given.
func (h *harness) join(link string, d *passkeytest.Device, asked ...json.RawMessage) *client {
	h.t.Helper()
	if len(asked) == 0 {
		asked = append(asked, h.look(link)["create"])
	}
	return h.session(h.openWith(link, d.Make(asked[0]), nil))
}

func (h *harness) signIn(d *passkeytest.Device) reply {
	h.t.Helper()
	return h.stranger().do("POST", "/v1/sign-in", map[string]any{"shown": d.Show(h.options())})
}

// invite adds somebody as an owner does, and returns them and their link.
func invite(t *testing.T, owner *client, slug, name string, role domain.Role) (map[string]any, string) {
	t.Helper()
	got := owner.must(http.StatusCreated, "POST", "/v1/workspaces/"+slug+"/people", map[string]any{"name": name, "role": role, "all_projects": true})
	return got, linkIn(t, got["link"].(map[string]any)["address"])
}

func (c *client) signedOut(t *testing.T, when string) {
	t.Helper()
	if r := c.do("GET", "/v1/me", nil); r.status != http.StatusUnauthorized {
		t.Errorf("%s: status %d, want 401: %s", when, r.status, r.body)
	}
}

// From nothing: an operator makes a workspace, its owner opens the link,
// adds somebody, and they open theirs. Each signs out and in again.
func TestFromTheFirstLinkToSigningInAgain(t *testing.T) {
	h, logged := newPasskeyHarness(t)
	slug, link := h.started("Olive Owner")
	said := h.look(link)
	// The owner has not signed in by having a workspace made for them.
	if owner, err := h.svc.OwnerNamed(t.Context(), slug, "Olive Owner"); err != nil || owner.Member.SignedIn || owner.Member.SignsIn != domain.ByLink {
		t.Errorf("an owner who has not opened their link: %+v, %v", owner.Member, err)
	}
	if str(string(said["name"])) != `"Olive Owner"` || !strings.Contains(string(said["workspace"]), "Team") {
		t.Errorf("the link says it is for %s in %s", said["name"], said["workspace"])
	}
	h.look(link) // looking does not use it up
	// A device lists passkeys by this, and may keep one that was replaced.
	if day := time.Now().UTC().Format("2 Jan 2006"); !strings.Contains(string(said["create"]), day) {
		t.Errorf("the day is not in what the device calls the passkey: %s", said["create"])
	}
	olives := device(t)
	olive := h.join(link, olives)
	olive.must(http.StatusOK, "GET", "/v1/workspaces/"+slug, nil)
	if r := olive.do("POST", "/v1/workspaces", map[string]any{"name": "Another", "member_name": "Olive"}); r.status != http.StatusForbidden {
		t.Errorf("somebody signed in made a workspace, which is how an account would be opened: %d %s", r.status, r.body)
	}

	got, bens := invite(t, olive, slug, "Ben Ito", domain.RoleMember)
	if got["signed_in"] != false || got["link_until"] == nil || got["sign_in"] != nil {
		t.Errorf("somebody invited: %v", got)
	}
	ben := device(t)
	first := h.join(bens, ben)
	first.must(http.StatusOK, "GET", "/v1/workspaces/"+slug, nil)
	for _, p := range olive.must(http.StatusOK, "GET", "/v1/workspaces/"+slug+"/people", nil)["people"].([]any) {
		if m := p.(map[string]any); m["signed_in"] != true || m["link_until"] != nil {
			t.Errorf("after joining: %v", m)
		}
	}

	if r := first.do("POST", "/v1/sign-out", nil); r.status != http.StatusNoContent {
		t.Fatalf("signing out: %d %s", r.status, r.body)
	}
	first.signedOut(t, "after signing out")
	again := h.session(h.signIn(ben))
	again.must(http.StatusOK, "GET", "/v1/workspaces/"+slug, nil)
	first.signedOut(t, "the old session, after signing in again")
	olive.must(http.StatusOK, "GET", "/v1/me", nil) // nobody else was signed out

	h.later(domain.SessionTime + time.Second)
	again.signedOut(t, "12 hours on")

	// What signs somebody in is in no log and in nothing read back.
	page := olive
	page = h.session(h.signIn(olives))
	back := string(page.do("GET", "/v1/workspaces/"+slug+"/people", nil).body)
	for what, secret := range map[string]string{"a link": bens, "a session": again.token, "the first link": link} {
		if strings.Contains(logged.String(), secret) || strings.Contains(back, secret) {
			t.Errorf("%s can be read in the log or on the People page", what)
		}
	}
	if !strings.Contains(logged.String(), "/v1/links/open") {
		t.Error("nothing was logged, so this proves nothing")
	}
}

// A device's answer is taken only when every part of it is right. Each row
// makes one part wrong, in making a passkey, in using one, or in both.
func TestADevicesAnswerIsTakenOnlyWhole(t *testing.T) {
	h, _ := newPasskeyHarness(t)
	_, link := h.started("Olive Owner")
	good := device(t)
	h.join(link, good)
	_, otherLink := h.started("Otto Other")

	for name, spoil := range map[string]func(d *passkeytest.Device){
		"on a page that looks like ours":      func(d *passkeytest.Device) { d.Origin = "https://zentik.example.co" },
		"on a page below ours":                func(d *passkeytest.Device) { d.Origin = "https://login.zentik.example.com" },
		"on our page without https":           func(d *passkeytest.Device) { d.Origin = "http://zentik.example.com" },
		"on our page at another port":         func(d *passkeytest.Device) { d.Origin = "https://zentik.example.com:8443" },
		"on our name in capitals":             func(d *passkeytest.Device) { d.Origin = "https://ZENTIK.example.com" },
		"with a passkey for another site":     func(d *passkeytest.Device) { d.RPID = "example.com" },
		"inside another site's page":          func(d *passkeytest.Device) { d.Cross = true },
		"without asking who holds the device": func(d *passkeytest.Device) { d.Flags = passkeytest.Present },
		"with nobody there":                   func(d *passkeytest.Device) { d.Flags = passkeytest.Verified },
		"copied, and not one that may be":     func(d *passkeytest.Device) { d.Flags |= passkeytest.Synced },
		"to a challenge we did not give":      func(d *passkeytest.Device) { d.Challenge = strings.Repeat("A", 75) },
		"to a short challenge":                func(d *passkeytest.Device) { d.Challenge = "AAAA" },
		"to no challenge":                     func(d *passkeytest.Device) { d.Challenge = "!" },
		"to an endless challenge":             func(d *passkeytest.Device) { d.Challenge = strings.Repeat("A", 4000) },
		"to the other question":               func(d *passkeytest.Device) { d.Type = "payment.get" },
	} {
		t.Run(name, func(t *testing.T) {
			bad := good.Twin()
			spoil(bad)
			if r := h.signIn(bad); r.status != http.StatusUnauthorized {
				t.Errorf("signing in: %d %s", r.status, r.body)
			}
			bad = device(t)
			spoil(bad)
			if r := h.openWith(otherLink, bad.Make(h.look(otherLink)["create"]), nil); r.status != http.StatusUnauthorized {
				t.Errorf("joining: %d %s", r.status, r.body)
			}
		})
	}
	refused := func(what string, r reply) {
		t.Helper()
		if r.status != http.StatusUnauthorized {
			t.Errorf("%s: %d %s", what, r.status, r.body)
		}
	}
	// Somebody else's: another key behind a known id, another account's name,
	// and one nobody knows.
	forged := device(t)
	forged.ID, forged.Handle = good.ID, good.Handle
	refused("another key behind the same id", h.signIn(forged))
	renamed := good.Twin()
	renamed.Handle = make([]byte, 16)
	refused("a passkey that names another account", h.signIn(renamed))
	unnamed := good.Twin()
	unnamed.Handle = nil
	refused("a passkey that names no account", h.signIn(unnamed))
	unknown := device(t)
	unknown.Handle = good.Handle
	refused("a passkey nobody made here", h.signIn(unknown))
	stated := device(t)
	stated.Format = "tpm"
	refused("a statement about the device, which was not asked for", h.openWith(otherLink, stated.Make(h.look(otherLink)["create"]), nil))

	// A challenge is for one thing: for signing in, or for one link.
	create := h.look(otherLink)["create"]
	_, third := h.started("Thea Third")
	refused("a challenge for another link", h.openWith(third, device(t).Make(create), nil))
	refused("a challenge for signing in, to open a link", h.openWith(otherLink, nil, good.Show(h.options())))
	refused("a challenge for a link, to sign in", h.stranger().do("POST", "/v1/sign-in", map[string]any{"shown": good.Show(h.look(otherLink)["show"])}))

	// For five minutes, and once.
	answer := map[string]any{"shown": good.Show(h.options())}
	h.later(domain.ChallengeTime + time.Second)
	refused("after five minutes", h.stranger().do("POST", "/v1/sign-in", answer))
	answer = map[string]any{"shown": good.Show(h.options())}
	in := h.session(h.stranger().do("POST", "/v1/sign-in", answer))
	refused("the same answer again", h.stranger().do("POST", "/v1/sign-in", answer))
	in.do("POST", "/v1/sign-out", nil)
	refused("the same answer after signing out", h.stranger().do("POST", "/v1/sign-in", answer))
	// The question of a link for ten: it is read before somebody presses, and
	// their device then has its five minutes, which a phone may need.
	late, slow := device(t), h.look(otherLink)["create"]
	h.later(domain.JoinTime + time.Second)
	refused("a link's question after ten minutes", h.openWith(otherLink, late.Make(slow), nil))
	slow = h.look(otherLink)["create"]
	h.later(4*time.Minute + domain.ChallengeTime)
	h.join(otherLink, late, slow)

}

// Where a device counts, a copy of its passkey gives itself away: whichever
// of the two comes second shows a count that is not higher.
func TestACopiedPasskeyIsNoticed(t *testing.T) {
	h, logged := newPasskeyHarness(t)
	_, link := h.started("Olive Owner")
	d := device(t)
	d.Count = 7
	h.join(link, d)
	h.session(h.signIn(d))
	copied := d.Twin()
	h.session(h.signIn(d))
	if r := h.signIn(copied); r.status != http.StatusUnauthorized {
		t.Errorf("a copy signed in: %d %s", r.status, r.body)
	}
	if !strings.Contains(logged.String(), "there may be two of it") {
		t.Errorf("whoever runs the server was not told: %s", logged)
	}
	h.session(h.signIn(d))
}

// However many open a link at the same moment, one joins.
func TestALinkWorksOnce(t *testing.T) {
	h, _ := newPasskeyHarness(t)
	slug, link := h.started("Olive Owner")
	const many = 12
	answers := make([]json.RawMessage, many)
	for k := range answers {
		answers[k] = device(t).Make(h.look(link)["create"])
	}
	var wg sync.WaitGroup
	got := make([]reply, many)
	for k := range answers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[k] = h.openWith(link, answers[k], nil)
		}()
	}
	wg.Wait()
	joined := 0
	for _, r := range got {
		switch r.status {
		case http.StatusCreated:
			joined++
			h.session(r).must(http.StatusOK, "GET", "/v1/workspaces/"+slug, nil)
		case http.StatusConflict, http.StatusNotFound:
		default:
			t.Errorf("status %d: %s", r.status, r.body)
		}
	}
	if joined != 1 {
		t.Errorf("%d joined by one link, want 1", joined)
	}
	if r := h.stranger().do("POST", "/v1/links/look", map[string]any{"link": link}); r.status != http.StatusNotFound {
		t.Errorf("a used link still says whose it was: %d %s", r.status, r.body)
	}
}

// A new link takes the place of the passkey before it, as it is made: the
// session, the passkey and any older link stop at once.
func TestANewLinkEndsWhatCameBefore(t *testing.T) {
	h, _ := newPasskeyHarness(t)
	slug, link := h.started("Olive Owner")
	olive := h.join(link, device(t))
	got, bens := invite(t, olive, slug, "Ben Ito", domain.RoleApprover)
	path := "/v1/workspaces/" + slug + "/people/" + str(got["id"])
	lost := device(t)
	ben := h.join(bens, lost)
	ben.must(http.StatusOK, "GET", "/v1/workspaces/"+slug, nil)

	version := func() any {
		t.Helper()
		for _, p := range olive.must(http.StatusOK, "GET", "/v1/workspaces/"+slug+"/people", nil)["people"].([]any) {
			if p.(map[string]any)["id"] == got["id"] {
				return p.(map[string]any)["version"]
			}
		}
		t.Fatal("Ben is not there")
		return nil
	}
	if r := olive.do("POST", path+"/link", map[string]any{"version": 99}); r.status != http.StatusConflict || r.errorCode() != "stale" {
		t.Errorf("a link for somebody whose access changed since: %d %s", r.status, r.body)
	}
	ben.must(http.StatusOK, "GET", "/v1/me", nil)
	made := olive.must(http.StatusCreated, "POST", path+"/link", map[string]any{"version": version()})
	older := linkIn(t, made["link"].(map[string]any)["address"])
	if made["role"] != "approver" || made["signed_in"] != true {
		t.Errorf("a new link changed more than the sign-in: %v", made)
	}
	ben.signedOut(t, "after a new link was made")
	if r := h.signIn(lost); r.status != http.StatusUnauthorized || !strings.Contains(string(r.body), "opens nothing here") {
		t.Errorf("the lost device: %d %s", r.status, r.body)
	}
	made = olive.must(http.StatusCreated, "POST", path+"/link", map[string]any{"version": version()})
	newer := linkIn(t, made["link"].(map[string]any)["address"])
	if r := h.stranger().do("POST", "/v1/links/look", map[string]any{"link": older}); r.status != http.StatusNotFound {
		t.Errorf("the older of two links still works: %d %s", r.status, r.body)
	}
	ben = h.join(newer, device(t))
	ben.must(http.StatusOK, "GET", "/v1/workspaces/"+slug, nil)

	var kinds []string
	for _, e := range olive.must(http.StatusOK, "GET", path+"/history", nil)["history"].([]any) {
		kinds = append([]string{str(e.(map[string]any)["kind"])}, kinds...)
	}
	if got := strings.Join(kinds, " "); got != "added link_made link_opened link_made link_made link_opened" {
		t.Errorf("history: %s", got)
	}

	// A link whose time has passed, and one for somebody whose access ended.
	_, late := invite(t, olive, slug, "Late Larry", domain.RoleMember)
	gone, ended := invite(t, olive, slug, "Ended Ed", domain.RoleMember)
	olive.must(http.StatusOK, "PATCH", "/v1/workspaces/"+slug+"/people/"+str(gone["id"]), map[string]any{"version": gone["version"], "ended": true})
	if r := h.stranger().do("POST", "/v1/links/look", map[string]any{"link": ended}); r.status != http.StatusNotFound {
		t.Errorf("a link for somebody whose access ended: %d %s", r.status, r.body)
	}
	h.look(late)
	h.later(domain.LinkTime + time.Second)
	if r := h.stranger().do("POST", "/v1/links/look", map[string]any{"link": late}); r.status != http.StatusNotFound {
		t.Errorf("a link after its time: %d %s", r.status, r.body)
	}
}

// Ending somebody's access signs them out, wherever they are, and their
// passkey signs them in to nothing.
func TestEndingAccessSignsOut(t *testing.T) {
	h, _ := newPasskeyHarness(t)
	slug, link := h.started("Olive Owner")
	olive := h.join(link, device(t))
	got, bens := invite(t, olive, slug, "Ben Ito", domain.RoleMember)
	d := device(t)
	ben := h.join(bens, d)
	ben.must(http.StatusOK, "GET", "/v1/workspaces/"+slug, nil)
	path := "/v1/workspaces/" + slug + "/people/" + str(got["id"])
	m := olive.must(http.StatusOK, "PATCH", path, map[string]any{"version": versionOf(t, olive, slug, got["id"]), "ended": true})
	ben.signedOut(t, "after access ended")
	if r := ben.do("POST", "/v1/workspaces", map[string]any{"name": "Mine now"}); r.status != http.StatusUnauthorized {
		t.Errorf("somebody with no access made a workspace: %d %s", r.status, r.body)
	}
	if r := h.signIn(d); r.status != http.StatusUnauthorized {
		t.Errorf("signing in after access ended: %d %s", r.status, r.body)
	}
	if r := olive.do("POST", path+"/link", map[string]any{"version": m["version"]}); r.status != http.StatusConflict {
		t.Errorf("a link for somebody whose access ended: %d %s", r.status, r.body)
	}
	olive.must(http.StatusOK, "PATCH", path, map[string]any{"version": m["version"], "ended": false})
	// Given back, it is for their next sign-in, and not for whoever holds a
	// session from before.
	ben.signedOut(t, "after access was given back")
	h.session(h.signIn(d)).must(http.StatusOK, "GET", "/v1/workspaces/"+slug, nil)
	ben.signedOut(t, "after they signed in again")
}

// What ends somebody's sign-in in one workspace leaves it alone in another,
// with the same session.
func TestASessionEndsInOneWorkspaceAlone(t *testing.T) {
	h, _ := newPasskeyHarness(t)
	mine, link := h.started("Olive Owner")
	d := device(t)
	h.join(link, d)
	theirs, link := h.started("Mallory")
	mallory := h.join(link, device(t))
	got, link := invite(t, mallory, theirs, "Olive", domain.RoleMember)
	both := h.session(h.openWith(link, nil, d.Show(h.look(link)["show"])))
	path := "/v1/workspaces/" + theirs + "/people/" + str(got["id"])
	version := versionOf(t, mallory, theirs, got["id"])
	for _, ended := range []bool{true, false} {
		version = mallory.must(http.StatusOK, "PATCH", path, map[string]any{"version": version, "ended": ended})["version"]
		// Ended, it is like any workspace that is not theirs. Given back,
		// they are told what to do.
		want, says := http.StatusNotFound, "no workspace at this address"
		if !ended {
			want, says = http.StatusUnauthorized, "Sign in again to open this workspace"
		}
		if r := both.do("GET", "/v1/workspaces/"+theirs, nil); r.status != want || !strings.Contains(string(r.body), says) {
			t.Errorf("ended %v: %d %s; want %d saying %q", ended, r.status, r.body, want, says)
		}
		_, link := h.started("Somebody Else")
		if r := h.join(link, device(t)).do("GET", "/v1/workspaces/"+theirs, nil); r.status != http.StatusNotFound {
			t.Errorf("a stranger, ended %v: %d %s", ended, r.status, r.body)
		}
		both.must(http.StatusOK, "GET", "/v1/workspaces/"+mine, nil)
	}
	h.session(h.signIn(d)).must(http.StatusOK, "GET", "/v1/workspaces/"+theirs, nil)
}

func versionOf(t *testing.T, owner *client, slug string, id any) any {
	t.Helper()
	for _, p := range owner.must(http.StatusOK, "GET", "/v1/workspaces/"+slug+"/people", nil)["people"].([]any) {
		if p.(map[string]any)["id"] == id {
			return p.(map[string]any)["version"]
		}
	}
	t.Fatal("there is nobody with that id")
	return nil
}

// A new link is made because a passkey is lost. So whoever has that passkey,
// and a session it began, gets nowhere with them, and not with the new link
// either.
func TestANewLinkIsNotOpenedByWhatItReplaced(t *testing.T) {
	h, _ := newPasskeyHarness(t)
	slug, link := h.started("Olive Owner")
	olive := h.join(link, device(t))
	got, bens := invite(t, olive, slug, "Ben Ito", domain.RoleMember)
	lost := device(t)
	stolen := h.join(bens, lost)
	stolen.must(http.StatusOK, "GET", "/v1/workspaces/"+slug, nil)
	made := olive.must(http.StatusCreated, "POST", "/v1/workspaces/"+slug+"/people/"+str(got["id"])+"/link", map[string]any{"version": versionOf(t, olive, slug, got["id"])})
	newer := linkIn(t, made["link"].(map[string]any)["address"])
	if r := h.openWith(newer, nil, lost.Show(h.look(newer)["show"])); r.status != http.StatusConflict || !strings.Contains(string(r.body), "Make a new passkey") {
		t.Errorf("the passkey that was replaced opened the new link: %d %s", r.status, r.body)
	}
	stolen.signedOut(t, "after that")
	h.join(newer, device(t)).must(http.StatusOK, "GET", "/v1/workspaces/"+slug, nil) // the link was not spent on it
	stolen.signedOut(t, "after they were back")
}

// Somebody whose access ended and who was added anew is told to make a new
// passkey, and not to sign in with one that opens nothing.
func TestSomebodyAddedAgainMakesANewPasskey(t *testing.T) {
	h, _ := newPasskeyHarness(t)
	slug, link := h.started("Olive Owner")
	olive := h.join(link, device(t))
	got, link := invite(t, olive, slug, "Ben Ito", domain.RoleMember)
	d := device(t)
	h.join(link, d)
	olive.must(http.StatusOK, "PATCH", "/v1/workspaces/"+slug+"/people/"+str(got["id"]), map[string]any{"version": versionOf(t, olive, slug, got["id"]), "ended": true})
	_, link = invite(t, olive, slug, "Ben again", domain.RoleMember)
	if r := h.openWith(link, nil, d.Show(h.look(link)["show"])); r.status != http.StatusConflict || !strings.Contains(string(r.body), "Make a new passkey") {
		t.Errorf("with the passkey from before: %d %s", r.status, r.body)
	}
	h.join(link, device(t)).must(http.StatusOK, "GET", "/v1/workspaces/"+slug, nil)
}

// The People page is told how each person signs in, so that it can say who
// needs a link. After a move from a provider that is everybody.
func TestAnOwnerIsToldHowEachSignsIn(t *testing.T) {
	h, _ := newPasskeyHarness(t)
	slug, link := h.started("Olive Owner")
	olive := h.join(link, device(t))
	invite(t, olive, slug, "Ines Invited", domain.RoleMember)
	owner, err := h.svc.OwnerNamed(t.Context(), slug, "Olive Owner")
	if err != nil {
		t.Fatal(err)
	}
	// As a tracker with a provider left them.
	before := app.New(h.store, nil)
	for name, subject := range map[string]string{"Pat Provider": unique("https://id.example.com|"), "Nell Nothing": ""} {
		if _, _, err := before.AddMember(t.Context(), owner, app.NewMember{Kind: domain.Person, Name: name, Subject: subject, Role: domain.RoleMember, AllProjects: true}); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]any{"Olive Owner": "passkey", "Ines Invited": "link", "Pat Provider": "provider", "Nell Nothing": nil}
	for _, p := range olive.must(http.StatusOK, "GET", "/v1/workspaces/"+slug+"/people", nil)["people"].([]any) {
		m := p.(map[string]any)
		if got := m["signs_in"]; got != want[str(m["name"])] {
			t.Errorf("%s signs in by %v, want %v", m["name"], got, want[str(m["name"])])
		}
		delete(want, str(m["name"]))
		if m["name"] == "Pat Provider" || m["name"] == "Nell Nothing" { // and a link is how they come in
			// Which goes to whoever gets hold of it, so it is not to an owner.
			if r := olive.do("PATCH", "/v1/workspaces/"+slug+"/people/"+str(m["id"]), map[string]any{"version": m["version"], "role": "owner", "all_projects": true}); r.status != 422 || !strings.Contains(string(r.body), "no passkey here yet") {
				t.Errorf("%s made an owner before they have a passkey: %d %s", m["name"], r.status, r.body)
			}
			made := olive.must(http.StatusCreated, "POST", "/v1/workspaces/"+slug+"/people/"+str(m["id"])+"/link", map[string]any{"version": m["version"]})
			h.join(linkIn(t, made["link"].(map[string]any)["address"]), device(t)).must(http.StatusOK, "GET", "/v1/workspaces/"+slug, nil)
		}
	}
	if len(want) != 0 {
		t.Errorf("nobody was told of %v", want)
	}
}

// Two owners who act on each other at the same moment: one of them does, and
// the other is told that their own access changed. Nobody gets an error that
// says it was our fault, and one of the two can still sign in.
func TestTwoOwnersActingOnEachOther(t *testing.T) {
	h, _ := newPasskeyHarness(t)
	acts := map[string]func(c *client, path string, version any) reply{
		"links": func(c *client, path string, version any) reply {
			return c.do("POST", path+"/link", map[string]any{"version": version})
		},
		"endings": func(c *client, path string, version any) reply {
			return c.do("PATCH", path, map[string]any{"version": version, "ended": true})
		},
		"roles": func(c *client, path string, version any) reply {
			return c.do("PATCH", path, map[string]any{"version": version, "role": "member"})
		},
	}
	for name, act := range acts {
		t.Run(name, func(t *testing.T) {
			for range 6 {
				slug, link := h.started("Olive Owner")
				olive := h.join(link, device(t))
				got, link := invite(t, olive, slug, "Otto Owner", domain.RoleApprover)
				otto := h.join(link, device(t))
				otto.must(http.StatusOK, "GET", "/v1/workspaces/"+slug, nil)
				people := "/v1/workspaces/" + slug + "/people"
				olive.must(http.StatusOK, "PATCH", people+"/"+str(got["id"]), map[string]any{"version": versionOf(t, olive, slug, got["id"]), "role": "owner", "all_projects": true})
				var olives any
				for _, p := range olive.must(http.StatusOK, "GET", people, nil)["people"].([]any) {
					if p.(map[string]any)["name"] == "Olive Owner" {
						olives = p.(map[string]any)["id"]
					}
				}
				ottos, olivesVersion := versionOf(t, olive, slug, got["id"]), versionOf(t, olive, slug, olives)
				var wg sync.WaitGroup
				var both [2]reply
				wg.Add(2)
				go func() { defer wg.Done(); both[0] = act(olive, people+"/"+str(got["id"]), ottos) }()
				go func() { defer wg.Done(); both[1] = act(otto, people+"/"+str(olives), olivesVersion) }()
				wg.Wait()
				done := 0
				for _, r := range both {
					switch r.status {
					case http.StatusOK, http.StatusCreated:
						done++
					// Told that their own access changed, or, when the other was
					// done before they asked, that they are signed out. Not that
					// there is nobody with that id.
					case http.StatusForbidden, http.StatusUnauthorized:
					default:
						t.Errorf("status %d: %s", r.status, r.body)
					}
				}
				if done != 1 {
					t.Errorf("%d of two went through, want 1: %s / %s", done, both[0].body, both[1].body)
				}
			}
		})
	}
}

// unwell is a tracker that cannot look sessions up just now.
type unwell struct{}

func (unwell) Verify(context.Context, string) (domain.Identity, error) {
	return domain.Identity{}, errors.New("the database is away")
}

// When a session cannot be looked up, nobody is told that they are signed
// out, and no approver that nobody approved.
func TestAnUnansweredLookupIsNoRefusal(t *testing.T) {
	h, _ := newPasskeyHarness(t)
	slug, link := h.started("Olive Owner")
	olive := h.join(link, device(t))
	olive.must(http.StatusCreated, "POST", "/v1/workspaces/"+slug+"/projects", map[string]any{"key": "CHK", "name": "Checkout"})
	olive.must(http.StatusCreated, "POST", "/v1/workspaces/"+slug+"/projects/CHK/issues", map[string]any{"title": "First", "status": "ready"})
	owner, err := h.svc.OwnerNamed(t.Context(), slug, "Olive Owner")
	if err != nil {
		t.Fatal(err)
	}
	subject := unique("agent")
	if _, _, err := h.svc.AddMember(t.Context(), owner, app.NewMember{Kind: domain.Agent, Name: "builder", Subject: subject, AllProjects: true}); err != nil {
		t.Fatal(err)
	}
	h.handler = (&httpapi.Server{Service: h.svc, Verifier: unwell{}, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), ParseJiraCSV: jiracsv.Parse, Ready: h.store.Ping,
		MCPTokenHash: httpapi.HashMCPSecret(h.mcpSecret)}).Handler()
	if r := olive.do("GET", "/v1/me", nil); r.status != http.StatusInternalServerError {
		t.Errorf("somebody signed in: %d %s", r.status, r.body)
	}
	change := map[string]any{"proposal_id": "chg_unwell1", "kind": "update", "issue": "CHK-1", "set": map[string]any{"description": "Changed."}, "expect": map[string]any{"description": ""}}
	if r := h.mcpFor(subject).approvedBy(olive).do("POST", "/v1/agent/changes", change); r.status != http.StatusInternalServerError {
		t.Errorf("an approval: %d %s", r.status, r.body)
	}
}

// One passkey can open several workspaces. What an owner does about it in
// one reaches no other: a link there is about that place alone.
func TestALinkIsAboutOneWorkspace(t *testing.T) {
	h, _ := newPasskeyHarness(t)
	mine, link := h.started("Olive Owner")
	d := device(t)
	olive := h.join(link, d)
	olive.must(http.StatusOK, "GET", "/v1/workspaces/"+mine, nil)

	theirs, link := h.started("Mallory")
	mallory := h.join(link, device(t))
	got, link := invite(t, mallory, theirs, "Olive", domain.RoleMember)
	both := h.session(h.openWith(link, nil, d.Show(h.look(link)["show"])))
	me := both.must(http.StatusOK, "GET", "/v1/me", nil)
	if n := len(me["workspaces"].([]any)); n != 2 {
		t.Fatalf("one passkey opens %d workspaces, want 2", n)
	}
	// What is the same in both is told to neither owner.
	account := strings.TrimPrefix(str(me["sign_in"]), domain.PasskeyIssuer)
	for who, c := range map[string]struct {
		c    *client
		slug string
	}{"Mallory": {mallory, theirs}, "Olive": {olive, mine}} {
		for _, path := range []string{"", "/people", "/people/" + str(got["id"]) + "/history"} {
			if r := c.c.do("GET", "/v1/workspaces/"+c.slug+path, nil); account == "" || strings.Contains(string(r.body), account) {
				t.Errorf("%s reads an account at %q: %s", who, path, r.body)
			}
		}
	}
	// Mallory makes "Olive" a new link and opens it themselves.
	var version any
	for _, p := range mallory.must(http.StatusOK, "GET", "/v1/workspaces/"+theirs+"/people", nil)["people"].([]any) {
		if p.(map[string]any)["id"] == got["id"] {
			version = p.(map[string]any)["version"]
		}
	}
	made := mallory.must(http.StatusCreated, "POST", "/v1/workspaces/"+theirs+"/people/"+str(got["id"])+"/link", map[string]any{"version": version})
	taken := h.join(linkIn(t, made["link"].(map[string]any)["address"]), device(t))
	if r := taken.do("GET", "/v1/workspaces/"+mine, nil); r.status != http.StatusNotFound {
		t.Errorf("a link made in one workspace opened another: %d %s", r.status, r.body)
	}
	both.must(http.StatusOK, "GET", "/v1/workspaces/"+mine, nil)
	if r := both.do("GET", "/v1/workspaces/"+theirs, nil); r.status != http.StatusNotFound {
		t.Errorf("Olive's own passkey still opens the place that was given away: %d %s", r.status, r.body)
	}
	// And the same passkey cannot be two people in one workspace.
	_, again := invite(t, olive, mine, "Olive again", domain.RoleMember)
	if r := h.openWith(again, nil, d.Show(h.look(again)["show"])); r.status != http.StatusConflict {
		t.Errorf("one passkey as two people: %d %s", r.status, r.body)
	}
	h.look(again) // and the link was not spent on it
}

// Opening a link is a new version of its member, whichever passkey opened it.
// Otherwise an owner could tell from the number that somebody had a passkey
// already, for another workspace; and a page from before they joined would
// take away the passkey they have just made.
func TestOpeningALinkIsANewVersion(t *testing.T) {
	h, _ := newPasskeyHarness(t)
	slug, link := h.started("Olive Owner")
	olive := h.join(link, device(t))
	_, link = h.started("Ana")
	known := device(t)
	h.join(link, known)
	fresh, toFresh := invite(t, olive, slug, "Made a new one", domain.RoleMember)
	had, toHad := invite(t, olive, slug, "Had one", domain.RoleMember)
	h.join(toFresh, device(t))
	h.session(h.openWith(toHad, nil, known.Show(h.look(toHad)["show"])))
	if a, b := versionOf(t, olive, slug, fresh["id"]), versionOf(t, olive, slug, had["id"]); a != b || a == fresh["version"] {
		t.Errorf("version %v with a new passkey and %v with an old one, from %v; want the same, and newer", a, b, fresh["version"])
	}
	for _, m := range []map[string]any{fresh, had} {
		if r := olive.do("POST", "/v1/workspaces/"+slug+"/people/"+str(m["id"])+"/link", map[string]any{"version": m["version"]}); r.status != http.StatusConflict || r.errorCode() != "stale" {
			t.Errorf("%s: a new link from a page from before they joined: %d %s", m["name"], r.status, r.body)
		}
	}
}

// Whoever gets hold of a link gets what it was made for, so none is made for
// an owner to come, and nobody is made an owner while one is unopened.
func TestNobodyBecomesAnOwnerByALink(t *testing.T) {
	h, _ := newPasskeyHarness(t)
	slug, link := h.started("Olive Owner")
	olive := h.join(link, device(t))
	people := "/v1/workspaces/" + slug + "/people"
	refused := func(what string, r reply, status int, field, says string) {
		t.Helper()
		if r.status != status || !strings.Contains(string(r.body), says) || (field != "" && !strings.Contains(string(r.body), `"field":"`+field+`"`)) {
			t.Errorf("%s: %d %s; want %d naming %q and saying %q", what, r.status, r.body, status, field, says)
		}
	}
	refused("an owner by a link", olive.do("POST", people, map[string]any{"name": "Co-owner", "role": "owner", "all_projects": true}), 422, "role", "after they have joined")
	refused("a person by an identifier", olive.do("POST", people, map[string]any{"name": "Typed", "sign_in": "https://id.example.com|1", "role": "member", "all_projects": true}), 422, "sign_in", "join by a link")
	got, link := invite(t, olive, slug, "Co-owner", domain.RoleApprover)
	path := people + "/" + str(got["id"])
	refused("an owner before they have joined", olive.do("PATCH", path, map[string]any{"version": got["version"], "role": "owner", "all_projects": true}), 422, "role", "after they have joined")
	refused("another sign-in, typed", olive.do("PATCH", path, map[string]any{"version": got["version"], "sign_in": "https://id.example.com|1"}), 422, "sign_in", "new one")
	co := h.join(link, device(t))
	co.must(http.StatusOK, "GET", "/v1/workspaces/"+slug, nil)
	m := olive.must(http.StatusOK, "PATCH", path, map[string]any{"version": versionOf(t, olive, slug, got["id"]), "role": "owner", "all_projects": true})

	// An owner makes one for another owner, and not for themselves.
	var me string
	for _, p := range olive.must(http.StatusOK, "GET", people, nil)["people"].([]any) {
		if p.(map[string]any)["name"] == "Olive Owner" {
			me = str(p.(map[string]any)["id"])
		}
	}
	refused("a link for oneself", olive.do("POST", people+"/"+me+"/link", map[string]any{"version": 1}), 422, "", "another owner")
	olive.must(http.StatusOK, "GET", "/v1/me", nil)
	again := olive.must(http.StatusCreated, "POST", path+"/link", map[string]any{"version": m["version"]})
	co.signedOut(t, "an owner given a new link")
	h.join(linkIn(t, again["link"].(map[string]any)["address"]), device(t)).must(http.StatusOK, "GET", people, nil)
}

// strangersCalls is one request a stranger could send to each sign-in
// route. A route with no line here fails the tests below.
var strangersCalls = map[string]map[string]any{
	"POST /v1/sign-in/options": {},
	"POST /v1/sign-in":         {"shown": map[string]any{"id": "x"}},
	"POST /v1/sign-out":        nil,
	"POST /v1/links/look":      {"link": strings.Repeat("A", 43)},
	"POST /v1/links/open":      {"link": strings.Repeat("A", 43), "made": map[string]any{"id": "x"}},
}

// What a stranger sends is limited, whatever it is, and is answered in the
// same few ways.
func TestWhatAStrangerSendsIsLimited(t *testing.T) {
	h, _ := newPasskeyHarness(t)
	for _, rt := range httpapi.SignInRoutes() {
		name := rt.Method + " " + rt.Pattern
		body, ok := strangersCalls[name]
		if !ok {
			t.Errorf("%s: say in strangersCalls what a stranger sends", name)
			continue
		}
		t.Run(name, func(t *testing.T) {
			if r := h.stranger().do(rt.Method, rt.Pattern, body); r.status >= 500 {
				t.Errorf("status %d: %s", r.status, r.body)
			}
			if rt.Pattern == "/v1/sign-out" {
				// It reads no body, and says the same of any token.
				for _, token := range []string{"", "x", strings.Repeat("A", 43), strings.Repeat("A", 60000)} {
					if r := (&client{h: h, token: token}).do(rt.Method, rt.Pattern, nil); r.status != http.StatusNoContent {
						t.Errorf("a token of %d letters: %d %s", len(token), r.status, r.body)
					}
				}
				return
			}
			long := `{"link": "` + strings.Repeat("A", 25<<10) + `"}`
			if r := h.stranger().do(rt.Method, rt.Pattern, long); r.status != http.StatusRequestEntityTooLarge && r.status != http.StatusUnprocessableEntity {
				t.Errorf("25 KiB: %d %s", r.status, r.body)
			}
			for what, raw := range map[string]string{"a field it does not know": `{"subject": "me"}`, "not JSON": `hello`, "two": `{} {}`, "nothing": ``} {
				if r := h.stranger().do(rt.Method, rt.Pattern, raw); r.status != http.StatusUnprocessableEntity {
					t.Errorf("%s: %d %s", what, r.status, r.body)
				}
			}
		})
	}
	// Answers that are JSON and nothing else.
	_, link := h.started("Olive Owner")
	for k, raw := range []string{`null`, `1`, `""`, `[]`, `{}`, `{"id":"","rawId":"","type":"public-key","response":{}}`, `{"id":"AAAA","rawId":"AAAA","type":"public-key","response":{"clientDataJSON":"e30","attestationObject":"oA","authenticatorData":"AA","signature":"AA"}}`, `"` + strings.Repeat("A", 20<<10) + `"`} {
		for _, c := range []struct{ path, body string }{
			{"/v1/sign-in", fmt.Sprintf(`{"shown": %s}`, raw)},
			{"/v1/links/open", fmt.Sprintf(`{"link": %q, "made": %s}`, link, raw)},
			{"/v1/links/open", fmt.Sprintf(`{"link": %q, "shown": %s}`, link, raw)},
		} {
			if r := h.stranger().do("POST", c.path, c.body); r.status != http.StatusUnauthorized {
				t.Errorf("answer %d to %s: %d %s", k, c.path, r.status, r.body)
			}
		}
	}
	if r := h.openWith(link, nil, nil); r.status != http.StatusUnprocessableEntity {
		t.Errorf("a link with no answer: %d %s", r.status, r.body)
	}
	d := device(t)
	if r := h.openWith(link, d.Make(h.look(link)["create"]), d.Show(h.look(link)["show"])); r.status != http.StatusUnprocessableEntity {
		t.Errorf("a link with two answers: %d %s", r.status, r.body)
	}
	h.join(link, device(t))
}

// Where a provider signs people in, none of this is there.
func TestWithAProviderThereAreNoPasskeys(t *testing.T) {
	h := newHarness(t)
	tm := h.team("Team")
	for _, rt := range httpapi.SignInRoutes() {
		if r := h.stranger().do(rt.Method, rt.Pattern, strangersCalls[rt.Method+" "+rt.Pattern]); r.status != http.StatusNotFound {
			t.Errorf("%s %s: %d %s", rt.Method, rt.Pattern, r.status, r.body)
		}
	}
	m := tm.addMember(domain.Person, "Colleague", unique("sub"))
	if r := tm.do("POST", tm.base+"/people/"+m.ID+"/link", map[string]any{"version": 1}); r.status != http.StatusNotFound {
		t.Errorf("a link: %d %s", r.status, r.body)
	}
	if got := tm.must(http.StatusOK, "GET", tm.base+"/people", nil); got["by_link"] != false {
		t.Errorf("the People page is told that people join by a link: %v", got["by_link"])
	}
}

// Every route for people refuses what is not a standing session, among them
// the development sign-in's own tokens.
func TestOnlyASessionSignsIn(t *testing.T) {
	h, _ := newPasskeyHarness(t)
	_, link := h.started("Olive Owner")
	olive := h.join(link, device(t))
	for what, token := range map[string]string{
		"nothing": "", "the link": link, "a guess": strings.Repeat("A", 43), "a dev token": h.as("dev:ana").token,
		"a session and more": olive.token + "A", "most of a session": olive.token[:42],
	} {
		for _, rt := range httpapi.Routes() {
			path := strings.NewReplacer("{workspace}", "x", "{member}", "x", "{project}", "x", "{issue}", "x", "{blocker}", "x", "{proposal}", "x").Replace(rt.Pattern)
			if r := (&client{h: h, token: token}).do(rt.Method, path, map[string]any{}); r.status != http.StatusUnauthorized {
				t.Errorf("%s %s with %s: %d", rt.Method, rt.Pattern, what, r.status)
			}
		}
	}
	olive.must(http.StatusOK, "GET", "/v1/me", nil)
}

// An approver's session carries an agent's change, as a provider's token
// does, and stops doing so the moment their access ends.
func TestAnApproverApprovesWithTheirSession(t *testing.T) {
	h, _ := newPasskeyHarness(t)
	slug, link := h.started("Olive Owner")
	olives := device(t)
	olive := h.join(link, olives)
	base := "/v1/workspaces/" + slug
	olive.must(http.StatusCreated, "POST", base+"/projects", map[string]any{"key": "CHK", "name": "Checkout"})
	olive.must(http.StatusCreated, "POST", base+"/projects/CHK/issues", map[string]any{"title": "First", "status": "ready"})
	owner, err := h.svc.OwnerNamed(t.Context(), slug, "olive owner")
	if err != nil {
		t.Fatal(err)
	}
	subject := unique("agent")
	if _, l, err := h.svc.AddMember(t.Context(), owner, app.NewMember{Kind: domain.Agent, Name: "builder", Subject: subject, AllProjects: true}); err != nil || l != nil {
		t.Fatalf("an agent: %v, link %v", err, l)
	}
	builder := h.mcpFor(subject)
	change := map[string]any{"proposal_id": "chg_passkeys1", "kind": "update", "issue": "CHK-1", "set": map[string]any{"description": "Changed by an agent."}, "expect": map[string]any{"description": ""}}
	try := func(c *client) int { return c.do("POST", "/v1/agent/changes", change).status }
	if got := try(builder); got != http.StatusForbidden {
		t.Errorf("with nobody's approval: %d", got)
	}
	over := h.session(h.signIn(olives))
	over.do("POST", "/v1/sign-out", nil)
	for what, token := range map[string]string{"a made-up session": strings.Repeat("A", 43), "one that was signed out": over.token} {
		if got := try(builder.approvedBy(&client{token: token})); got != http.StatusForbidden && got != http.StatusUnauthorized {
			t.Errorf("with %s: %d", what, got)
		}
	}
	if r := builder.approvedBy(olive).do("POST", "/v1/agent/changes", change); r.status != http.StatusOK {
		t.Errorf("with the approver's session: %d %s", r.status, r.body)
	}
}
