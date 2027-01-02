package main

import (
	"bytes"
	"regexp"
	"strings"
	"testing"

	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/postgres"
	"github.com/NandoSerrano85/Zentik/tracker/internal/testdb"
)

func TestOnlyOneWayToSignInIsSet(t *testing.T) {
	for _, c := range []struct {
		auth, env, says string
	}{
		{"passkey", "ZENTIK_PUBLIC_URL=https://zentik.example.com", ""},
		{"passkey", "ZENTIK_OIDC_ISSUER=", ""},
		{"passkey", "ZENTIK_OIDC_ISSUER=https://id.example.com", "ZENTIK_OIDC_ISSUER"},
		{"passkey", "ZENTIK_OIDC_ANYTHING=1", "ZENTIK_OIDC_ANYTHING"},
		{"passkey", "ZENTIK_DEV_AUTH_SECRET=x", "ZENTIK_DEV_AUTH_SECRET"},
		{"oidc", "ZENTIK_OIDC_ISSUER=https://id.example.com", ""},
	} {
		err := oneSignIn(c.auth, []string{"HOME=/", c.env})
		if c.says == "" && err != nil || c.says != "" && (err == nil || !strings.Contains(err.Error(), c.says)) {
			t.Errorf("%s with %s: %v, want %q", c.auth, c.env, err, c.says)
		}
	}
}

// What an operator does with passkeys: makes the first workspace, adds
// somebody in the owner's name, and lets an owner back in.
func TestTheCommandsThatMakeLinks(t *testing.T) {
	ctx := t.Context()
	url := testdb.URL(t)
	if _, err := postgres.Migrate(ctx, url, nil); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZENTIK_DATABASE_URL", url)
	t.Setenv("ZENTIK_AUTH", "oidc")
	var out bytes.Buffer
	if err := newWorkspace(ctx, []string{"--name", "Commands", "--owner", "Olive Owner"}, &out); err == nil || !strings.Contains(err.Error(), "ZENTIK_AUTH=passkey") {
		t.Errorf("with a provider: %v", err)
	}
	t.Setenv("ZENTIK_AUTH", "passkey")
	t.Setenv("ZENTIK_PUBLIC_URL", "http://zentik.example.com")
	if err := newWorkspace(ctx, []string{"--name", "Commands", "--owner", "Olive Owner"}, &out); err == nil || !strings.Contains(err.Error(), "must be https") {
		t.Errorf("with a wrong address: %v", err)
	}
	t.Setenv("ZENTIK_PUBLIC_URL", "https://zentik.example.com")
	// What serve refuses to start with, no command runs with.
	t.Setenv("ZENTIK_OIDC_ISSUER", "https://id.example.com")
	if err := newWorkspace(ctx, []string{"--name", "Commands", "--owner", "Olive Owner"}, &out); err == nil || !strings.Contains(err.Error(), "ZENTIK_OIDC_ISSUER are both set") {
		t.Errorf("with two ways to sign in: %v", err)
	}
	t.Setenv("ZENTIK_OIDC_ISSUER", "")
	link := regexp.MustCompile(`(?m)^https://zentik\.example\.com/join#[A-Za-z0-9_-]{43}$`)
	links := map[string]bool{}
	printed := func(err error) {
		t.Helper()
		got := link.FindString(out.String())
		if err != nil || got == "" || links[got] {
			t.Fatalf("no new link (%v):\n%s", err, out.String())
		}
		links[got] = true
	}
	printed(newWorkspace(ctx, []string{"--name", "Commands", "--owner", "Olive Owner"}, &out))
	slug := regexp.MustCompile(`made the workspace (\S+), owned by Olive Owner`).FindStringSubmatch(out.String())
	if slug == nil {
		t.Fatalf("it does not say which workspace:\n%s", out.String())
	}
	out.Reset()
	printed(ownerLink(ctx, []string{"--workspace", slug[1], "--owner", "olive owner"}, &out))
	for what, args := range map[string][]string{
		"somebody who is no owner": {"--workspace", slug[1], "--owner", "Nobody"},
		"no such workspace":        {"--workspace", slug[1] + "-x", "--owner", "Olive Owner"},
	} {
		out.Reset()
		if err := ownerLink(ctx, args, &out); err == nil || out.Len() > 0 {
			t.Errorf("%s: %v, printed %q", what, err, out.String())
		}
	}
	for _, args := range [][]string{nil, {"--workspace", slug[1]}, {"--owner", "Olive Owner"}} {
		if err := ownerLink(ctx, args, &out); err == nil {
			t.Errorf("owner-link %v went ahead", args)
		}
	}
	// An owner is named to the other commands by name: nobody can type an
	// account.
	if err := addMember(ctx, []string{"--workspace", slug[1], "--as", "Olive Owner", "--kind", "person", "--name", "Ben Ito", "--role", "member", "--projects", "all"}); err != nil {
		t.Errorf("add-member by the owner's name: %v", err)
	}
	if err := addMember(ctx, []string{"--workspace", slug[1], "--as", "Ben Ito", "--kind", "person", "--name", "Cam", "--role", "member", "--projects", "all"}); err == nil {
		t.Error("add-member went ahead in the name of somebody who owns nothing")
	}
}
