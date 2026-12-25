package main

import (
	"testing"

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
