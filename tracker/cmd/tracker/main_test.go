package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
		"a superuser":             {Name: "postgres", Rights: "is a superuser"},
		"one that bypasses RLS":   {Name: "admin", Rights: "can bypass row-level security"},
		"the owner of the tables": {Name: "owner", Rights: "owns table issues"},
		"one granted a table":     {Name: "zentik_login", Rights: "was granted rights on table events"},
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

// The address of the database's owner and the login's password are for
// prepare. A tracker that is given either does not serve.
func TestServeRefusesWhatOnlyPrepareMayHold(t *testing.T) {
	with := func(name string) func(string) string {
		return func(asked string) string {
			if asked == name {
				return "anything"
			}
			return ""
		}
	}
	for _, name := range []string{"ZENTIK_MIGRATE_DATABASE_URL", "ZENTIK_LOGIN_PASSWORD"} {
		for _, auth := range []string{"oidc", ""} {
			if err := ownersSettings(auth, with(name)); err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("with %s and sign-in %q: got %v, want a refusal that names it", name, auth, err)
			}
		}
		if err := ownersSettings("dev", with(name)); err != nil {
			t.Errorf("with %s and dev sign-in: %v", name, err)
		}
	}
	if err := ownersSettings("oidc", with("ZENTIK_DATABASE_URL")); err != nil {
		t.Errorf("with its own address only: %v", err)
	}

	// And serve asks before it does anything else: nothing is opened.
	t.Setenv("ZENTIK_AUTH", "oidc")
	t.Setenv("ZENTIK_LOGIN_PASSWORD", "anything")
	if err := serve(context.Background()); err == nil || !strings.Contains(err.Error(), "ZENTIK_LOGIN_PASSWORD is set") {
		t.Errorf("serve, given the login's password: got %v", err)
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
	// A good secret in a file that other accounts can read is refused,
	// whichever of them can: the group, or everyone.
	for _, mode := range []os.FileMode{0o640, 0o604, 0o644, 0o660, 0o606, 0o666} {
		path := write(fmt.Sprintf("open-%o", mode), long)
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		if secret, err := githubSecret(path); err == nil || secret != nil || !strings.Contains(err.Error(), "chmod 600") || strings.Contains(err.Error(), long) {
			t.Errorf("a file with mode %o: %v", mode, err)
		}
	}
	for _, mode := range []os.FileMode{0o600, 0o400} {
		path := write(fmt.Sprintf("closed-%o", mode), long)
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		if secret, err := githubSecret(path); err != nil || string(secret) != long {
			t.Errorf("a file with mode %o: %v", mode, err)
		}
	}
	// A directory is not a file, however private.
	if secret, err := githubSecret(dir); err == nil || secret != nil {
		t.Errorf("a directory: taken as %q", secret)
	}
	// The refusal names the setting and never repeats the file's contents.
	_, err := githubSecret(write("short", long[:31]))
	if err == nil || !strings.Contains(err.Error(), "ZENTIK_GITHUB_WEBHOOK_SECRET_FILE") || strings.Contains(err.Error(), long[:31]) {
		t.Errorf("the refusal reads: %v", err)
	}
}

// prepare takes the owner's address under its own name only, so that the
// address serve uses is never the owner's by accident, and stops before
// touching a database when either setting is missing.
func TestPrepareNeedsTheOwnersAddressAndAPassword(t *testing.T) {
	for name, env := range map[string][3]string{
		"no owner's address":       {"", strings.Repeat("a1", 16), "set ZENTIK_MIGRATE_DATABASE_URL"},
		"no password":              {"postgres://nobody@127.0.0.1:1/none", "", "set ZENTIK_LOGIN_PASSWORD"},
		"a password that is short": {"postgres://nobody@127.0.0.1:1/none", "short", "ZENTIK_LOGIN_PASSWORD: the login's password must be 32 characters or more"},
	} {
		t.Run(name, func(t *testing.T) {
			// What serve uses is set, and must not be taken for the owner's.
			t.Setenv("ZENTIK_DATABASE_URL", "postgres://nobody@127.0.0.1:1/none")
			t.Setenv("ZENTIK_MIGRATE_DATABASE_URL", env[0])
			t.Setenv("ZENTIK_LOGIN_PASSWORD", env[1])
			var out strings.Builder
			err := prepare(t.Context(), &out)
			if err == nil || out.Len() != 0 {
				t.Fatalf("got %v and output %q, want a refusal and nothing done", err, out.String())
			}
			if !strings.Contains(err.Error(), env[2]) {
				t.Errorf("got %q, want a refusal that says %q", err, env[2])
			}
		})
	}
}

// A tracker that starts before prepare has finished waits, and one whose
// prepare never comes does not serve.
func TestServeWaitsForTheMigrationsItNeeds(t *testing.T) {
	ctx := context.Background()
	asked, said := 0, 0
	ready := func(after int) func(context.Context) (string, error) {
		asked, said = 0, 0
		return func(context.Context) (string, error) {
			if asked++; asked > after {
				return "", nil
			}
			return "0009_next.sql", nil
		}
	}
	waiting := func(string) { said++ }
	if err := waitForSchema(ctx, ready(0), time.Minute, time.Millisecond, waiting); err != nil || said != 0 {
		t.Errorf("with a database that is ready: error %v, said it waits %d times", err, said)
	}
	if err := waitForSchema(ctx, ready(3), time.Minute, time.Millisecond, waiting); err != nil || asked != 4 || said != 1 {
		t.Errorf("with prepare on its way: error %v, asked %d times, said so %d times; want none, 4, 1", err, asked, said)
	}
	if err := waitForSchema(ctx, ready(1<<30), 20*time.Millisecond, time.Millisecond, waiting); err == nil || !strings.Contains(err.Error(), "0009_next.sql") {
		t.Errorf("with a prepare that never comes: got %v, want a refusal that names the migration", err)
	}
	if err := waitForSchema(ctx, func(context.Context) (string, error) { return "", os.ErrClosed }, time.Minute, time.Millisecond, waiting); err != os.ErrClosed {
		t.Errorf("with a database that does not answer: got %v", err)
	}
	stopped, stop := context.WithCancel(ctx)
	stop()
	if err := waitForSchema(stopped, ready(1<<30), time.Minute, time.Minute, waiting); err != context.Canceled {
		t.Errorf("told to stop while waiting: got %v", err)
	}
}
