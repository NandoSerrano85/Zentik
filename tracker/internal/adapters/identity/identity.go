// Package identity checks bearer tokens. There are two ways to run it: Dev,
// for a laptop, trusts tokens signed with a shared secret; OIDC trusts a
// hosted OpenID Connect provider.
package identity

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/golang-jwt/jwt/v5"

	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
)

// ErrRefused is returned for every token that fails a check. Callers get no
// detail, so a caller probing with bad tokens learns nothing from the reply.
var ErrRefused = errors.New("the token was refused")

const (
	DevIssuer   = "zentik-dev"
	DevAudience = "zentik-tracker"
	minSecret   = 32
)

// Dev verifies tokens the web app signs for itself during development.
type Dev struct {
	secret []byte
	parser *jwt.Parser
}

func NewDev(secret string) (*Dev, error) {
	if len(secret) < minSecret {
		return nil, fmt.Errorf("the dev sign-in secret must be at least %d characters", minSecret)
	}
	return &Dev{
		secret: []byte(secret),
		parser: jwt.NewParser(
			jwt.WithValidMethods([]string{"HS256"}),
			jwt.WithIssuer(DevIssuer),
			jwt.WithAudience(DevAudience),
			jwt.WithExpirationRequired(),
			jwt.WithLeeway(30*time.Second),
		),
	}, nil
}

type devClaims struct {
	Name string `json:"name"`
	jwt.RegisteredClaims
}

func (d *Dev) Verify(_ context.Context, token string) (domain.Identity, error) {
	var c devClaims
	if _, err := d.parser.ParseWithClaims(token, &c, func(*jwt.Token) (any, error) { return d.secret, nil }); err != nil {
		return domain.Identity{}, ErrRefused
	}
	if c.Subject == "" {
		return domain.Identity{}, ErrRefused
	}
	return domain.Identity{Subject: c.Subject, Name: c.Name}, nil
}

// SignDev makes a dev token. The command line and the tests use it; the web
// app signs its own the same way.
func SignDev(secret, subject, name string, ttl time.Duration) (string, error) {
	now := time.Now()
	return jwt.NewWithClaims(jwt.SigningMethodHS256, devClaims{
		Name: name,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer: DevIssuer, Audience: jwt.ClaimStrings{DevAudience}, Subject: subject,
			IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
		},
	}).SignedString([]byte(secret))
}

// OIDC verifies tokens from an OpenID Connect provider: signature against
// the provider's published keys, issuer, audience and expiry.
type OIDC struct {
	verifier *oidc.IDTokenVerifier
}

// NewOIDC reads the provider's discovery document, so it fails at start-up,
// not on the first request, when the issuer is wrong.
func NewOIDC(ctx context.Context, issuer, audience string) (*OIDC, error) {
	if issuer == "" || audience == "" {
		return nil, errors.New("an issuer and an audience are both required")
	}
	provider, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		return nil, fmt.Errorf("read the provider's configuration: %w", err)
	}
	return &OIDC{verifier: provider.Verifier(&oidc.Config{ClientID: audience})}, nil
}

// MaxTokenLife is the longest a provider's token may live, from the moment
// it was issued to the moment it expires. A token cannot be taken back: a
// copy of one works until it expires, whatever the person it names has done
// since. So how long that can be is a rule held here, for every token,
// and not left to the provider's settings. Auth0's own default is 24 hours.
const MaxTokenLife = 12 * time.Hour

func (o *OIDC) Verify(ctx context.Context, token string) (domain.Identity, error) {
	t, err := o.verifier.Verify(ctx, token)
	if err != nil || t.Subject == "" {
		return domain.Identity{}, ErrRefused
	}
	// A token that does not say when it was issued is counted from the
	// start of time, and so is refused with the long-lived ones.
	if t.Expiry.Sub(t.IssuedAt) > MaxTokenLife {
		return domain.Identity{}, ErrRefused
	}
	var c struct {
		Name string `json:"name"`
	}
	_ = t.Claims(&c) // a token without a name is still a valid sign-in
	// The issuer is part of the subject, so the same "sub" from two
	// providers can never be mistaken for one person.
	return domain.Identity{Subject: t.Issuer + "|" + t.Subject, Name: c.Name}, nil
}
