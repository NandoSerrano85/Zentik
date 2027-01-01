package postgres

import (
	"context"
	"encoding/hex"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
	"github.com/NandoSerrano85/Zentik/tracker/internal/ports"
)

// Signing in comes before anybody is known, so these run in no workspace.
// Row-level security opens the one row whose hash or id is named in the
// transaction's settings, and nothing else. Times are the server's own, in
// app.now, as they are for claims.

// showing is what a transaction names, besides who is asking.
type showing struct {
	via                       string // "signing-in" or "joining"
	credential, session, link []byte
	workspaceID, subject      string
	now                       time.Time
}

const showSQL = `SELECT set_config('app.via', $1, true), set_config('app.credential', $2, true), set_config('app.session', $3, true), set_config('app.link', $4, true), set_config('app.now', $5, true)`

func (sh showing) args() []any {
	now := ""
	if !sh.now.IsZero() {
		now = sh.now.Format(time.RFC3339Nano)
	}
	return []any{sh.via, hex.EncodeToString(sh.credential), hex.EncodeToString(sh.session), hex.EncodeToString(sh.link), now}
}

func (s *Store) showing(ctx context.Context, sh showing, fn func(pgx.Tx) error) error {
	return translate(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.scope(ctx, tx, sh.workspaceID, sh.subject); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, showSQL, sh.args()...); err != nil {
			return err
		}
		return fn(tx)
	}))
}

// read asks one question in one trip to the database. What is sent together
// is one transaction, so the settings hold for the question and end with it.
// Every request of everybody signed in begins with one of these.
func (s *Store) read(ctx context.Context, sh showing, sql string, args []any, into ...any) (found bool, err error) {
	b := &pgx.Batch{}
	b.Queue(scopeSQL, s.scopeArgs(sh.workspaceID, sh.subject)...)
	b.Queue(showSQL, sh.args()...)
	b.Queue(sql, args...)
	r := s.pool.SendBatch(ctx, b)
	defer func() {
		if closed := r.Close(); err == nil {
			err = closed
		}
		err = translate(err)
	}()
	for range 2 {
		if _, err := r.Exec(); err != nil {
			return false, err
		}
	}
	err = r.QueryRow().Scan(into...)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (s *Store) SignInKey(ctx context.Context) (key []byte, err error) {
	_, err = s.read(ctx, showing{via: "signing-in"}, `SELECT key FROM sign_in_key`, nil, &key)
	if err == nil && len(key) != 32 {
		err = errors.New("the key that sign-in challenges are marked with is not there")
	}
	return key, err
}

func (s *Store) Passkey(ctx context.Context, credentialID []byte) (*domain.Passkey, error) {
	k := &domain.Passkey{}
	var count int64
	found, err := s.read(ctx, showing{via: "signing-in", credential: credentialID},
		`SELECT credential_id, account_id, public_key, may_sync, sign_count FROM passkeys WHERE credential_id = $1`, []any{credentialID},
		&k.CredentialID, &k.Account, &k.PublicKey, &k.MaySync, &count)
	if err != nil || !found {
		return nil, err
	}
	k.SignCount = uint32(count)
	return k, nil
}

func (s *Store) SessionOf(ctx context.Context, tokenHash []byte, now time.Time) (account string, number int64, err error) {
	_, err = s.read(ctx, showing{via: "signing-in", session: tokenHash, now: now},
		`SELECT account_id, number FROM sessions WHERE token_hash = $1 AND ended_at IS NULL AND expires_at > $2`, []any{tokenHash, now}, &account, &number)
	return account, number, err
}

func (s *Store) EndSession(ctx context.Context, tokenHash []byte, now time.Time) error {
	return s.showing(ctx, showing{via: "signing-in", session: tokenHash, now: now}, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE sessions SET ended_at = $2 WHERE token_hash = $1 AND ended_at IS NULL AND expires_at > $2`, tokenHash, now)
		return err
	})
}

// clearedAtOnce is how many sessions whose time has passed one sign-in
// clears away: more than one, so that they go faster than they come.
const clearedAtOnce = 20

func (s *Store) StartSession(ctx context.Context, k domain.Passkey, in domain.Session) error {
	return s.showing(ctx, showing{via: "signing-in", credential: k.CredentialID, session: in.TokenHash, now: in.At}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE token_hash IN (SELECT token_hash FROM sessions WHERE expires_at <= $1 LIMIT $2 FOR UPDATE SKIP LOCKED)`, in.At, clearedAtOnce); err != nil {
			return err
		}
		return startSession(ctx, tx, k, in)
	})
}

func startSession(ctx context.Context, tx pgx.Tx, k domain.Passkey, in domain.Session) error {
	// Of two sign-ins with one count, from a passkey and a copy of it, the
	// second finds the count already there.
	tag, err := tx.Exec(ctx, `UPDATE passkeys SET sign_count = $2 WHERE credential_id = $1 AND (sign_count < $2 OR (sign_count = 0 AND $2 = 0))`, k.CredentialID, int64(k.SignCount))
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return domain.Unauthenticatedf(usedAlready)
	}
	_, err = tx.Exec(ctx, `INSERT INTO sessions (token_hash, account_id, challenge, created_at, expires_at) VALUES ($1, $2, $3, $4, $5)`, in.TokenHash, in.Account, in.Challenge, in.At, in.ExpiresAt)
	if isUnique(err) {
		return domain.Unauthenticatedf(usedAlready)
	}
	return err
}

const (
	usedAlready = "That sign-in was used already, so it was not used again. Sign in again."
	usedHere    = "That passkey was used in this workspace before, and was replaced or ended, so the link was not used. Make a new passkey instead."
	somebodys   = "That passkey is already somebody's in this workspace, so the link was not used. If that is you, sign in with it."
	linkUsed    = "This link was used a moment ago, so it was not used again. If that was not you, tell whoever sent it."
)

// Link acts as the account the link makes, which is the member's own from
// the moment the link was made. So what it reads is what they may read of
// themselves. Whether the link still works is for the function to say that
// decides whether it makes a passkey: see shown_link_makes.
func (s *Store) Link(ctx context.Context, tokenHash []byte, now time.Time) (*domain.Link, ports.Membership, error) {
	l := &domain.Link{TokenHash: tokenHash}
	var m ports.Membership
	err := s.showing(ctx, showing{via: "joining", link: tokenHash, now: now}, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT workspace_id, member_id, account_id, made_by, created_at, expires_at FROM sign_in_links WHERE token_hash = $1`, tokenHash).
			Scan(&m.Workspace.ID, &l.MemberID, &l.Account, &l.MadeBy, &l.At, &l.ExpiresAt); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `SELECT set_config('app.subject', $1, true)`, domain.PasskeyIssuer+l.Account); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT w.slug, w.name, m.id, m.name FROM members m JOIN workspaces w ON w.id = m.workspace_id
			WHERE m.workspace_id = $1 AND m.id = $2 AND shown_link_makes() = $3`, m.Workspace.ID, l.MemberID, l.Account).
			Scan(&m.Workspace.Slug, &m.Workspace.Name, &m.Member.ID, &m.Member.Name)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ports.Membership{}, nil
	}
	m.Member.WorkspaceID = m.Workspace.ID
	return l, m, err
}

func (s *Store) OpenLink(ctx context.Context, l domain.Link, k domain.Passkey, isNew bool, in domain.Session) error {
	sh := showing{via: "joining", credential: k.CredentialID, session: in.TokenHash, link: l.TokenHash, now: in.At, subject: domain.PasskeyIssuer + l.Account}
	return s.showing(ctx, sh, func(tx pgx.Tx) error {
		// The workspace is the one the link names, read here and not taken
		// from the caller.
		var ws string
		err := tx.QueryRow(ctx, `SELECT workspace_id FROM sign_in_links WHERE token_hash = $1`, l.TokenHash).Scan(&ws)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Conflictf("", linkUsed)
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `SELECT set_config('app.workspace_id', $1, true)`, ws); err != nil {
			return err
		}
		if isNew {
			if _, err := tx.Exec(ctx, `INSERT INTO passkeys (credential_id, account_id, public_key, may_sync, sign_count, created_at) VALUES ($1, $2, $3, $4, $5, $6)`,
				k.CredentialID, k.Account, k.PublicKey, k.MaySync, int64(k.SignCount), in.At); err != nil {
				return linkOver(err)
			}
		} else {
			// Said here because the database, which holds the rule, can only
			// refuse.
			var who *string
			if err := tx.QueryRow(ctx, `SELECT was_here_before($1)`, k.Account).Scan(&who); err != nil {
				return err
			}
			switch {
			case who != nil && *who == "somebody":
				return domain.Conflictf("", somebodys)
			case who != nil:
				return domain.Conflictf("", usedHere)
			}
		}
		tag, err := tx.Exec(ctx, `UPDATE sign_in_links SET used_at = $2, opened_as = $3 WHERE token_hash = $1 AND used_at IS NULL`, l.TokenHash, in.At, k.Account)
		if err != nil {
			return linkOver(err)
		}
		if tag.RowsAffected() != 1 {
			return domain.Conflictf("", linkUsed)
		}
		if isNew {
			_, err = tx.Exec(ctx, `INSERT INTO sessions (token_hash, account_id, challenge, created_at, expires_at) VALUES ($1, $2, $3, $4, $5)`, in.TokenHash, in.Account, in.Challenge, in.At, in.ExpiresAt)
			return err
		}
		return startSession(ctx, tx, k, in)
	})
}

// linkOver says what a refusal means to whoever opens a link. Each is met
// only when something changed since the link was last looked at.
func linkOver(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return err
	}
	switch {
	case pg.Code == "23505" && pg.ConstraintName == "members_workspace_id_subject_key":
		return domain.Conflictf("", somebodys)
	case pg.Code == "23505" && pg.ConstraintName == "passkeys_pkey":
		return domain.Conflictf("", "That passkey is known here already, so the link was not used. Choose the passkey you have.")
	case pg.Code == "23505", pg.Code == "42501":
		return domain.Conflictf("", linkUsed)
	}
	return err
}

func (t *txStore) InsertLink(l domain.Link) error {
	_, err := t.tx.Exec(t.ctx, `INSERT INTO sign_in_links (token_hash, workspace_id, member_id, account_id, made_by, created_at, expires_at) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		l.TokenHash, t.ws, l.MemberID, l.Account, l.MadeBy, l.At, l.ExpiresAt)
	return translate(err)
}

// WorkspaceNamed asks under 'access', which reads who is here and writes
// nothing.
func (s *Store) WorkspaceNamed(ctx context.Context, slug string) (domain.Workspace, []domain.Member, error) {
	ws := domain.Workspace{Slug: slug}
	var members []domain.Member
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.scope(ctx, tx, "", ""); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `SELECT set_config('app.via', 'access', true), set_config('app.slug', $1, true)`, slug); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `SELECT id, name FROM workspaces WHERE slug = $1`, slug).Scan(&ws.ID, &ws.Name)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.NotFoundf("There is no workspace at that address.")
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `SELECT set_config('app.workspace_id', $1, true)`, ws.ID); err != nil {
			return err
		}
		members, err = (&txStore{ctx: ctx, tx: tx, ws: ws.ID}).Members()
		return err
	})
	return ws, members, err
}
