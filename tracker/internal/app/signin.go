package app

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
	"github.com/NandoSerrano85/Zentik/tracker/internal/ports"
)

// Signing in with a passkey. Nothing here is asked of a provider: a link
// makes an account, a passkey opens it, and a session lasts until it is
// ended or its time is up. Everything that arrives is untrusted until the
// passkey, the link or the session it shows has been found.

// WithPasskeys turns signing in with passkeys on.
func (s *Service) WithPasskeys(p ports.Passkeys) *Service {
	s.passkeys = p
	return s
}

// Passkeys reports whether people sign in with passkeys here, and so join by
// a link and not by what a sign-in provider calls them.
func (s *Service) Passkeys() bool { return s.passkeys != nil }

// newToken is a secret handed out once, and the hash of it that is kept.
func newToken() (token string, hash []byte) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err) // the system's random source is gone; nothing sensible is left to do
	}
	token = base64.RawURLEncoding.EncodeToString(b[:])
	return token, hashOf(token)
}

func hashOf(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// tokenLen is the length of every token: 32 bytes in base64url.
const tokenLen = 43

// A challenge is 16 random bytes, when it stops working, and a mark over
// both and over what it is for. Whoever holds one learns nothing from it, and
// one made for signing in opens no link.
const challengeLen = 16 + 8 + sha256.Size

func mark(key, body []byte, purpose string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write(body)
	m.Write([]byte(purpose))
	return m.Sum(nil)
}

func (s *Service) challenge(ctx context.Context, purpose string, lasts time.Duration) ([]byte, error) {
	key, err := s.store.SignInKey(ctx)
	if err != nil {
		return nil, err
	}
	c := make([]byte, 24, challengeLen)
	if _, err := rand.Read(c[:16]); err != nil {
		panic(err)
	}
	binary.BigEndian.PutUint64(c[16:], uint64(s.now().Add(lasts).Unix()))
	return append(c, mark(key, c, purpose)...), nil
}

// fresh checks a challenge. That it is used once is the database's to hold:
// see sessions.
func (s *Service) fresh(ctx context.Context, purpose string) func([]byte) error {
	return func(c []byte) error {
		key, err := s.store.SignInKey(ctx)
		if err != nil {
			return err
		}
		if len(c) != challengeLen || !hmac.Equal(c[24:], mark(key, c[:24], purpose)) {
			return domain.Unauthenticatedf("That answer was not to a sign-in begun here, so you are not signed in. Try again.")
		}
		if s.now().Unix() >= int64(binary.BigEndian.Uint64(c[16:24])) {
			return domain.Unauthenticatedf("That took too long, so you are not signed in. Try again.")
		}
		return nil
	}
}

const (
	toSignIn = "sign in"
	toJoin   = "join by " // and the link
)

const (
	opensNothing = "That passkey opens nothing here. If you were given a newer link, open it. If not, ask an owner of your workspace for one."
	linkIsOver   = "This link no longer works. It was used, a newer one was made, or its time ran out. Ask whoever sent it for a new one."
)

func (s *Service) passkeysOn() error {
	if s.passkeys == nil {
		return domain.NotFoundf("There is nothing at this address.")
	}
	return nil
}

// SignInOptions begins a sign-in: what the browser asks the device with.
func (s *Service) SignInOptions(ctx context.Context) (json.RawMessage, error) {
	if err := s.passkeysOn(); err != nil {
		return nil, err
	}
	c, err := s.challenge(ctx, toSignIn, domain.ChallengeTime)
	if err != nil {
		return nil, err
	}
	return s.passkeys.SignInOptions(c)
}

// SignedIn is a session just begun. The token is given out this once.
type SignedIn struct {
	Token     string
	ExpiresAt time.Time
}

// shown checks a passkey and says who it is. A passkey nobody made and one
// that no longer opens anything are told the same.
func (s *Service) shown(ctx context.Context, answer []byte, purpose string) (domain.Passkey, []byte, error) {
	return s.passkeys.Shown(answer, s.fresh(ctx, purpose), func(id []byte) (domain.Passkey, error) {
		k, err := s.store.Passkey(ctx, id)
		if err == nil && k == nil {
			return domain.Passkey{}, domain.Unauthenticatedf(opensNothing)
		}
		if err != nil {
			return domain.Passkey{}, err
		}
		return *k, nil
	})
}

func (s *Service) newSession(account string, challenge []byte) (domain.Session, SignedIn) {
	token, hash := newToken()
	now := s.now()
	in := domain.Session{TokenHash: hash, Account: account, Challenge: challenge, At: now, ExpiresAt: now.Add(domain.SessionTime)}
	return in, SignedIn{Token: token, ExpiresAt: in.ExpiresAt}
}

// SignIn begins a session for whoever's passkey this is. One that opens no
// workspace begins none: nobody is half signed in.
func (s *Service) SignIn(ctx context.Context, answer []byte) (SignedIn, error) {
	if err := s.passkeysOn(); err != nil {
		return SignedIn{}, err
	}
	k, challenge, err := s.shown(ctx, answer, toSignIn)
	if err != nil {
		return SignedIn{}, err
	}
	if _, err := s.memberships(ctx, domain.Identity{Subject: domain.PasskeyIssuer + k.Account, Session: domain.AnySession}); err != nil {
		return SignedIn{}, err
	}
	session, in := s.newSession(k.Account, challenge)
	if err := s.store.StartSession(ctx, k, session); err != nil {
		return SignedIn{}, err
	}
	return in, nil
}

// Verify says whose session a token is, if it stands.
func (s *Service) Verify(ctx context.Context, token string) (domain.Identity, error) {
	refused := domain.Unauthenticatedf("Sign in first.")
	if len(token) != tokenLen {
		return domain.Identity{}, refused
	}
	account, number, err := s.store.SessionOf(ctx, hashOf(token), s.now())
	if err != nil {
		return domain.Identity{}, err
	}
	if account == "" {
		return domain.Identity{}, refused
	}
	return domain.Identity{Subject: domain.PasskeyIssuer + account, Session: number}, nil
}

// SignOut ends a session, whichever it is. It says the same of one that was
// never there.
func (s *Service) SignOut(ctx context.Context, token string) error {
	if err := s.passkeysOn(); err != nil {
		return err
	}
	if len(token) != tokenLen {
		return nil
	}
	return s.store.EndSession(ctx, hashOf(token), s.now())
}

// NewLink is a link just made. The address is given out this once.
type NewLink struct {
	Address   string
	ExpiresAt time.Time
}

// linkFor makes a link for a member, inside a transaction that holds them.
// From then on nothing they had before signs them in.
func (s *Service) linkFor(tx ports.Tx, madeBy, memberID, account string) (NewLink, error) {
	token, hash := newToken()
	now := s.now()
	l := domain.Link{TokenHash: hash, MemberID: memberID, Account: account, MadeBy: madeBy, At: now, ExpiresAt: now.Add(domain.LinkTime)}
	if err := tx.InsertLink(l); err != nil {
		return NewLink{}, err
	}
	// After "#", which a browser keeps to itself: the link is in no server's
	// log, no proxy's, and no page's address it leads on to.
	return NewLink{Address: s.passkeys.Origin() + "/join#" + token, ExpiresAt: l.ExpiresAt}, nil
}

// MakeLink gives a person in the workspace a new link, for an owner. What
// they signed in with before stops working as it is made.
func (s *Service) MakeLink(ctx context.Context, a Actor, memberID string, version int) (domain.Member, NewLink, error) {
	var m domain.Member
	var link NewLink
	if err := s.passkeysOn(); err != nil {
		return m, link, err
	}
	if err := a.MustOwn(); err != nil {
		return m, link, err
	}
	if memberID == a.Member.ID {
		return m, link, domain.Invalidf("", "A new link would sign you out before you had opened it. Ask another owner, or whoever runs this server, to make one for you.")
	}
	err := s.settingAccess(ctx, a, memberID, func(tx ports.Tx) error {
		was, err := member(tx, memberID)
		switch {
		case err != nil:
			return err
		case was.Kind != domain.Person:
			return domain.Invalidf("", "A link is for a person. An agent signs in at the MCP server.")
		case version != was.Version:
			return changedSince(was)
		case was.EndedAt != nil:
			return domain.Conflictf("", "%s's access has ended. Give it back before you make a link.", was.Name)
		}
		if link, err = s.linkFor(tx, a.Member.ID, memberID, newUUID()); err != nil {
			return err
		}
		m, err = member(tx, memberID)
		return err
	})
	if err != nil {
		return domain.Member{}, NewLink{}, err
	}
	return m, link, nil
}

func member(tx ports.Tx, id string) (domain.Member, error) {
	members, err := tx.Members()
	if err != nil {
		return domain.Member{}, err
	}
	k := slices.IndexFunc(members, func(x domain.Member) bool { return x.ID == id })
	if k < 0 {
		return domain.Member{}, domain.NotFoundf(nobody)
	}
	return members[k], nil
}

func changedSince(m domain.Member) error {
	return &domain.Error{Kind: domain.Stale, Message: m.Name + "'s access changed since you opened it. Nothing was saved. Check it as it is now and try again."}
}

// Invitation is what a link says to whoever opens it: which workspace, and
// under which name. Create and Show are for the device: to make a passkey,
// or to use one they have.
type Invitation struct {
	Workspace string
	Name      string
	Create    json.RawMessage
	Show      json.RawMessage
}

// standing finds what a link is for, if it still works.
func (s *Service) standing(ctx context.Context, token string) (domain.Link, ports.Membership, error) {
	if err := s.passkeysOn(); err != nil {
		return domain.Link{}, ports.Membership{}, err
	}
	over := domain.NotFoundf(linkIsOver)
	if len(token) != tokenLen {
		return domain.Link{}, ports.Membership{}, over
	}
	l, m, err := s.store.Link(ctx, hashOf(token), s.now())
	if err != nil {
		return domain.Link{}, ports.Membership{}, err
	}
	if l == nil {
		return domain.Link{}, ports.Membership{}, over
	}
	return *l, m, nil
}

// LookAtLink reads a link and changes nothing. Looking at it, as a program
// that previews addresses would, does not use it up.
func (s *Service) LookAtLink(ctx context.Context, token string) (Invitation, error) {
	l, m, err := s.standing(ctx, token)
	if err != nil {
		return Invitation{}, err
	}
	c, err := s.challenge(ctx, toJoin+token, domain.JoinTime)
	if err != nil {
		return Invitation{}, err
	}
	out := Invitation{Workspace: m.Workspace.Name, Name: m.Member.Name}
	// The day tells it apart, in the device's own list, from one that a newer
	// link has replaced.
	label := m.Member.Name + " · " + m.Workspace.Name + " · " + s.now().UTC().Format("2 Jan 2006")
	if out.Create, err = s.passkeys.CreateOptions(c, l.Account, label); err != nil {
		return Invitation{}, err
	}
	out.Show, err = s.passkeys.SignInOptions(c)
	return out, err
}

// OpenLink uses a link up: with a passkey just made for it, or with one they
// have from another workspace here. Either way they are signed in.
func (s *Service) OpenLink(ctx context.Context, token string, made, shown []byte) (SignedIn, error) {
	l, _, err := s.standing(ctx, token)
	if err != nil {
		return SignedIn{}, err
	}
	var k domain.Passkey
	var challenge []byte
	switch {
	case (len(made) == 0) == (len(shown) == 0):
		return SignedIn{}, domain.Invalidf("", "Send the device's answer: to making a passkey, or to using one.")
	case len(made) > 0:
		fresh := s.fresh(ctx, toJoin+token)
		k, err = s.passkeys.Made(made, l.Account, func(c []byte) error { challenge = c; return fresh(c) })
	default:
		k, challenge, err = s.shown(ctx, shown, toJoin+token)
	}
	if err != nil {
		return SignedIn{}, err
	}
	session, in := s.newSession(k.Account, challenge)
	if err := s.store.OpenLink(ctx, l, k, len(made) > 0, session); err != nil {
		return SignedIn{}, err
	}
	return in, nil
}

// What whoever runs the server does, on the server.

// StartWorkspace makes a workspace for somebody who cannot sign in yet, and
// their link. They are its owner.
func (s *Service) StartWorkspace(ctx context.Context, in NewWorkspace) (ports.Membership, NewLink, error) {
	if err := s.passkeysOn(); err != nil {
		return ports.Membership{}, NewLink{}, err
	}
	account := newUUID()
	var link NewLink
	m, err := s.createWorkspace(ctx, domain.Identity{Subject: domain.PasskeyIssuer + account}, in, false, func(tx ports.Tx, first domain.Member) (err error) {
		link, err = s.linkFor(tx, first.ID, first.ID, account)
		return err
	})
	return m, link, err
}

// RestoreOwner makes a link for an owner who cannot sign in, found by name.
// Everybody else gets theirs from an owner.
func (s *Service) RestoreOwner(ctx context.Context, slug, name string) (domain.Member, NewLink, error) {
	var link NewLink
	if err := s.passkeysOn(); err != nil {
		return domain.Member{}, link, err
	}
	a, err := s.OwnerNamed(ctx, slug, name)
	if err != nil {
		return domain.Member{}, link, err
	}
	err = s.settingAccess(ctx, a, a.Member.ID, func(tx ports.Tx) (err error) {
		link, err = s.linkFor(tx, a.Member.ID, a.Member.ID, newUUID())
		return err
	})
	return a.Member, link, err
}

// OwnerNamed is an owner of a workspace by their name there. A passkey gives
// nobody an identifier to type, so an operator's command says the name.
func (s *Service) OwnerNamed(ctx context.Context, slug, name string) (Actor, error) {
	ws, members, err := s.store.WorkspaceNamed(ctx, slug)
	if err != nil {
		return Actor{}, err
	}
	for _, m := range members {
		if strings.EqualFold(m.Name, strings.TrimSpace(name)) && m.Role == domain.RoleOwner && m.EndedAt == nil {
			return Actor{Subject: m.Subject, Workspace: ws, Member: m}, nil
		}
	}
	return Actor{}, domain.NotFoundf("No owner of a workspace at that address has that name.")
}
