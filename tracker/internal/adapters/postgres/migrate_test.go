package postgres

import (
	"testing"
)

// The server can tell an older database from a ready one, with no right on
// the table that says which migrations ran.
func TestTheServerSeesWhetherItsMigrationsRan(t *testing.T) {
	s := open(t)
	ctx, admin := loginTest(t, "zentik_login_unused")
	if missing, err := s.MissingMigration(ctx); err != nil || missing != "" {
		t.Fatalf("on a database that was just migrated: missing %q, error %v", missing, err)
	}
	var may bool
	if err := s.pool.QueryRow(ctx, `SELECT has_table_privilege('schema_migrations', 'SELECT, INSERT, UPDATE, DELETE')`).Scan(&may); err != nil || may {
		t.Errorf("the server's role has a right on schema_migrations: %v, error %v", may, err)
	}
	// Each in a transaction that is undone: other tests use this database.
	for name, c := range map[string]struct {
		sql   string
		ready bool
	}{
		"before the last migration":        {`COMMENT ON TABLE schema_migrations IS 'migrations/0001_init.sql'`, false},
		"migrated before this was written": {`COMMENT ON TABLE schema_migrations IS NULL`, false},
		"never migrated":                   {`ALTER TABLE schema_migrations RENAME TO elsewhere`, false},
		"further on than this program, as after putting an older one back": {`COMMENT ON TABLE schema_migrations IS 'migrations/9999_later.sql'`, true},
	} {
		t.Run(name, func(t *testing.T) {
			tx, err := admin.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			if _, err := tx.Exec(ctx, c.sql); err != nil {
				t.Fatal(err)
			}
			missing, err := missingMigration(ctx, tx)
			if err != nil {
				t.Fatal(err)
			}
			if (missing == "") != c.ready {
				t.Errorf("missing %q, want ready %v", missing, c.ready)
			}
		})
	}
}
