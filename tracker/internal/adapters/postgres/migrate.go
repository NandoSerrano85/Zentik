// Package postgres stores the tracker's data in PostgreSQL.
package postgres

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"slices"
	"sort"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

//go:embed migrations/*.sql
var migrations embed.FS

// migrationLock keeps two processes from migrating at once.
const migrationLock = 0x5a454e54494b // "ZENTIK"

// Migrate applies every migration that has not run yet, each in its own
// transaction. Connect as the role that owns the schema, not as the server's
// role. say, if there is one, is given each line a migration has for whoever
// runs it, such as who became a workspace's owner.
func Migrate(ctx context.Context, databaseURL string, say func(string)) ([]string, error) {
	cfg, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	cfg.OnNotice = func(_ *pgconn.PgConn, n *pgconn.Notice) {
		// A migration's own lines carry no code. PostgreSQL's do.
		if say != nil && n.Severity == "NOTICE" && n.Code == "00000" {
			say(n.Message)
		}
	}
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	defer conn.Close(context.Background())

	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, int64(migrationLock)); err != nil {
		return nil, err
	}
	defer conn.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, int64(migrationLock))

	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return nil, err
	}
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	var applied []string
	for _, name := range names {
		var done bool
		if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE name = $1)`, name).Scan(&done); err != nil {
			return applied, err
		}
		if done {
			continue
		}
		sql, err := migrations.ReadFile(name)
		if err != nil {
			return applied, err
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			return applied, err
		}
		if _, err := tx.Exec(ctx, string(sql)); err != nil {
			tx.Rollback(ctx)
			return applied, fmt.Errorf("%s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (name) VALUES ($1)`, name); err != nil {
			tx.Rollback(ctx)
			return applied, err
		}
		if err := tx.Commit(ctx); err != nil {
			return applied, err
		}
		applied = append(applied, name)
	}
	return applied, noteLastMigration(ctx, conn)
}

// noteLastMigration writes the name of the last migration that ran as the
// comment on schema_migrations. Any login may read a comment, so a server
// can tell whether its database is ready without a right on the table. The
// name comes from the table, so an older program run later does not turn it
// back.
func noteLastMigration(ctx context.Context, conn *pgx.Conn) error {
	var statement string
	err := conn.QueryRow(ctx, `
		SELECT COALESCE((SELECT format('COMMENT ON TABLE schema_migrations IS %L', max(name)) FROM schema_migrations
		                 HAVING max(name) IS DISTINCT FROM obj_description('schema_migrations'::regclass, 'pg_class')), '')`).Scan(&statement)
	if err != nil || statement == "" {
		return err
	}
	_, err = conn.Exec(ctx, statement)
	return err
}

// MissingMigration names the last migration this program was built with if
// the database has not had it yet, and is "" when it has. A database that is
// further on is accepted, so that an older program can be put back.
func (s *Store) MissingMigration(ctx context.Context) (string, error) {
	return missingMigration(ctx, s.pool)
}

func missingMigration(ctx context.Context, q rower) (string, error) {
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return "", err
	}
	need := slices.Max(names)
	var has string
	if err := q.QueryRow(ctx, `SELECT COALESCE(obj_description(to_regclass('schema_migrations'), 'pg_class'), '')`).Scan(&has); err != nil {
		return "", err
	}
	if has >= need {
		return "", nil
	}
	return need, nil
}
