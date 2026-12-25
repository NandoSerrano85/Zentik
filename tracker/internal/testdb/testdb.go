// Package testdb finds the PostgreSQL database that tests may use.
package testdb

import (
	"os"
	"testing"
)

// URL returns the test database's address. Tests that need a database are
// skipped without one, unless ZENTIK_REQUIRE_DB is set, as it is in CI:
// there a missing database is a failure, because these tests are the phase
// gates.
func URL(t testing.TB) string {
	t.Helper()
	u := os.Getenv("ZENTIK_TEST_DATABASE_URL")
	if u == "" {
		if os.Getenv("ZENTIK_REQUIRE_DB") != "" {
			t.Fatal("ZENTIK_TEST_DATABASE_URL is not set, and ZENTIK_REQUIRE_DB says it must be")
		}
		t.Skip("set ZENTIK_TEST_DATABASE_URL to run the tests that need PostgreSQL")
	}
	return u
}
