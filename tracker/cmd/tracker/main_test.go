package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/httpapi"
	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/postgres"
)

func TestDevSignInIsServedToThisMachineOnly(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1:8080":   true,
		"127.0.0.5:8080":   true,
		"[::1]:8080":       true,
		"localhost:8080":   true,
		":8080":            false, // every interface
		"0.0.0.0:8080":     false,
		"[::]:8080":        false,
		"10.0.0.4:8080":    false,
		"192.168.1.9:8080": false,
		"example.com:8080": false,
		"127.0.0.1":        false, // no port: not an address to listen on
		"":                 false,
	} {
		if got := loopback(addr); got != want {
			t.Errorf("loopback(%q) = %v, want %v", addr, got, want)
		}
	}
}

func TestAPrivilegedDatabaseLoginIsRefusedOutsideDevelopment(t *testing.T) {
	plain := postgres.LoginRole{Name: "zentik_login"}
	for name, login := range map[string]postgres.LoginRole{
		"a superuser":                {Name: "postgres", Superuser: true},
		"one that bypasses RLS":      {Name: "admin", BypassRLS: true},
		"the owner of the tables":    {Name: "owner", OwnsData: true},
		"a superuser that owns them": {Name: "postgres", Superuser: true, OwnsData: true},
	} {
		if _, err := checkLogin("oidc", login); err == nil {
			t.Errorf("%s was accepted with oidc sign-in", name)
		}
		if _, err := checkLogin("", login); err == nil {
			t.Errorf("%s was accepted with no sign-in mode named", name)
		}
		if warning, err := checkLogin("dev", login); err != nil || warning == "" {
			t.Errorf("%s with dev sign-in: warning %q, error %v; want a warning and no error", name, warning, err)
		}
	}
	for _, auth := range []string{"oidc", "dev"} {
		if warning, err := checkLogin(auth, plain); warning != "" || err != nil {
			t.Errorf("a plain login with %s sign-in: warning %q, error %v", auth, warning, err)
		}
	}
}

func TestTheMCPSecretSettingIsAHashOrNothing(t *testing.T) {
	var out strings.Builder
	secret := strings.Repeat("s", 40)
	if err := hashSecret(strings.NewReader(secret+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	hash := strings.TrimSpace(out.String())
	if got, err := mcpTokenHash(hash); err != nil || string(got) != string(httpapi.HashMCPSecret(secret)) {
		t.Errorf("the printed hash does not read back: %v", err)
	}
	if got, err := mcpTokenHash(""); got != nil || err != nil {
		t.Errorf("no setting: %v, %v; want nothing and no error", got, err)
	}
	// Anything else stops the server: a mistyped value must not quietly
	// leave the routes for agents shut, and never open.
	for _, bad := range []string{"yes", secret, hash[:63], hash + "0", "zz" + hash[2:], " " + hash} {
		if _, err := mcpTokenHash(bad); err == nil {
			t.Errorf("the setting %q was accepted", bad)
		}
	}
	for _, short := range []string{"", "short", strings.Repeat("s", 31)} {
		if err := hashSecret(strings.NewReader(short), &strings.Builder{}); err == nil {
			t.Errorf("a secret of %d characters was accepted", len(short))
		}
	}
}

// A mistake in the webhook secret must stop the server, not quietly leave
// the address for GitHub open or shut.
func TestGitHubSecret(t *testing.T) {
	if secret, err := githubSecret(""); secret != nil || err != nil {
		t.Errorf("with no setting: %q, %v", secret, err)
	}
	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	// Made here, so that no secret is written in this repository.
	long := strings.Repeat(t.Name(), 4)[:40]
	if secret, err := githubSecret(write("good", long+"\r\n")); err != nil || string(secret) != long {
		t.Errorf("a secret with a line end after it: %q, %v", secret, err)
	}
	for what, path := range map[string]string{
		"a file that is not there": filepath.Join(dir, "missing"),
		"an empty file":            write("empty", ""),
		"only a line end":          write("blank", "\n"),
		"a secret too short":       write("short", long[:31]+"\n"),
	} {
		if secret, err := githubSecret(path); err == nil || secret != nil {
			t.Errorf("%s: taken as %q", what, secret)
		}
	}
	// The refusal names the setting and never repeats the file's contents.
	_, err := githubSecret(write("short", long[:31]))
	if err == nil || !strings.Contains(err.Error(), "ZENTIK_GITHUB_WEBHOOK_SECRET_FILE") || strings.Contains(err.Error(), long[:31]) {
		t.Errorf("the refusal reads: %v", err)
	}
}
