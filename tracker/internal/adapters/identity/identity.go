// Package identity checks bearer tokens. There are two ways to run it: Dev,
// for a laptop, trusts tokens signed with a shared secret; OIDC trusts a
// hosted OpenID Connect provider.
package identity

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"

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

// Issuer is empty: development sign-in has no provider.
func (d *Dev) Issuer() string { return "" }

// SubjectFor takes a development sign-in as it is written.
func (d *Dev) SubjectFor(typed string) (string, error) { return cleanSubject(typed) }

// maxSubject is longer than any provider's identifier with its issuer.
const maxSubject = 300

func cleanSubject(typed string) (string, error) {
	s := strings.TrimSpace(typed)
	if s == "" {
		return "", domain.Invalidf("subject", "Give their sign-in ID. Without it they cannot open this workspace.")
	}
	if len(s) > maxSubject || strings.ContainsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }) {
		return "", domain.Invalidf("subject", "That is not a sign-in ID. Copy it again, with nothing before or after it.")
	}
	return s, nil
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
// the provider's published keys, issuer, audience, expiry, lifetime, and
// which application the token was issued to.
type OIDC struct {
	verifier *oidc.IDTokenVerifier
	issuer   string
	client   string
	now      func() time.Time

	// Refused, when set, is told why a token was refused. The caller is
	// never told: every reply is the same. Each reason is one of the
	// fixed sentences below, with nothing from the token in it, so the
	// server's log can hold them. See OnceAMinute.
	Refused func(reason string)
}

// Why a token was refused. Whoever runs the server reads these in its log
// on the day the first person cannot sign in.
const (
	WhyProvider = "its signature, issuer or audience is not what this server expects: compare ZENTIK_OIDC_ISSUER and ZENTIK_OIDC_AUDIENCE with the provider"
	WhyExpired  = "it has expired, or does not say when it expires"
	WhyNobody   = "it names nobody: it has no subject"
	WhyLife     = "it lives longer than 12 hours, or does not say when it was issued: set the API's token lifetime at the provider to 43200 seconds or less"
	WhyClock    = "it says it was issued in the future, or after it expires: compare this server's clock with the provider's"
	WhyClient   = "it was not issued to the application named by ZENTIK_OIDC_CLIENT_ID: its azp is another, or missing"
)

// OnceAMinute passes each reason on at most once a minute. Anyone can send
// a bad token, and so could otherwise fill the log.
func OnceAMinute(say func(reason string), now func() time.Time) func(string) {
	var mu sync.Mutex
	last := map[string]time.Time{}
	return func(reason string) {
		mu.Lock()
		t := now()
		at, said := last[reason]
		// The reasons are the few sentences above, so this map stays small.
		quiet := said && t.Sub(at) < time.Minute
		if !quiet {
			last[reason] = t
		}
		mu.Unlock()
		if !quiet {
			say(reason)
		}
	}
}

// NewOIDC reads the provider's discovery document, so it fails at start-up,
// not on the first request, when the issuer is wrong.
//
// The client is the client ID of the one application whose tokens are
// taken: the web app. A provider signs a token for the API's audience for
// any application it lets ask, a program acting for itself included, so
// the audience alone does not say a person signed in through Zentik.
func NewOIDC(ctx context.Context, issuer, audience, client string) (*OIDC, error) {
	if issuer == "" || audience == "" || client == "" {
		return nil, errors.New("an issuer, an audience and a client ID are all required")
	}
	// The ID token of a sign-in has the client ID as its audience. Were the
	// two the same, an ID token would pass as a token for the API.
	if audience == client {
		return nil, errors.New("the audience is the API's identifier at the provider, never the client ID")
	}
	provider, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		return nil, fmt.Errorf("read the provider's configuration: %w", err)
	}
	return &OIDC{verifier: provider.Verifier(&oidc.Config{ClientID: audience}), issuer: issuer, client: client, now: time.Now}, nil
}

// Issuer is the provider's name for itself.
func (o *OIDC) Issuer() string { return o.issuer }

// SubjectFor makes the subject Verify gives for a person from the
// provider's identifier for them. The whole subject, issuer and all, is
// taken too, but only this provider's.
//
// The result always begins with the issuer. So a person named this way can
// never be given the name an agent goes by, unless that agent was itself
// named as an account of this provider.
//
// A wrong identifier makes a member who can never sign in, and a member
// cannot be changed or removed. So the likely mistakes are refused here: an
// email address, another provider's subject, and half of one.
func (o *OIDC) SubjectFor(typed string) (string, error) {
	s, err := cleanSubject(typed)
	if err != nil {
		return "", err
	}
	id, _ := strings.CutPrefix(s, o.issuer+"|")
	switch {
	case id == "" || strings.Contains(id, "://"):
		return "", domain.Invalidf("subject", "That is not an ID from this sign-in provider. Copy the ID shown beside the person in the provider's list of users.")
	case strings.Contains(id, "@"):
		return "", domain.Invalidf("subject", "That looks like an email address. Copy the ID shown beside the person in the provider's list of users.")
	}
	return o.issuer + "|" + id, nil
}

// ClockLeeway is how far ahead of this server's clock the provider's may
// run. The provider's library allows the same for "not before".
const ClockLeeway = 5 * time.Minute

// MaxTokenLife is the longest a provider's token may live, from the moment
// it was issued to the moment it expires. A token cannot be taken back: a
// copy of one works until it expires, whatever the person it names has done
// since. So how long that can be is a rule held here, for every token,
// and not left to the provider's settings. Auth0's own default is 24 hours.
const MaxTokenLife = 12 * time.Hour

func (o *OIDC) Verify(ctx context.Context, token string) (domain.Identity, error) {
	refuse := func(reason string) (domain.Identity, error) {
		if o.Refused != nil {
			o.Refused(reason)
		}
		return domain.Identity{}, ErrRefused
	}
	t, err := o.verifier.Verify(ctx, token)
	if err != nil {
		var expired *oidc.TokenExpiredError
		if errors.As(err, &expired) {
			return refuse(WhyExpired)
		}
		return refuse(WhyProvider)
	}
	if t.Subject == "" {
		return refuse(WhyNobody)
	}
	// A token that does not say when it was issued is counted from the
	// start of time, and so is refused with the long-lived ones.
	if t.Expiry.Sub(t.IssuedAt) > MaxTokenLife {
		return refuse(WhyLife)
	}
	// The limit above is counted from when the token says it was issued.
	// One dated ahead of now could look short and still work for days, so
	// the date must be one that has come. With the leeway, the longest a
	// token can work from the moment it is first seen is MaxTokenLife and
	// five minutes. A token that expires before it was issued is no token.
	if t.IssuedAt.After(o.now().Add(ClockLeeway)) || !t.Expiry.After(t.IssuedAt) {
		return refuse(WhyClock)
	}
	var c struct {
		Name string `json:"name"`
		// "azp" is the application the token was issued to. Read as it
		// was written, so that a list holding the right name, or a token
		// that says nothing, is not taken for the name itself.
		Party any `json:"azp"`
	}
	_ = t.Claims(&c) // a token without a name is still a valid sign-in
	if party, ok := c.Party.(string); !ok || party != o.client {
		return refuse(WhyClient)
	}
	// The issuer is part of the subject, so the same "sub" from two
	// providers can never be mistaken for one person.
	return domain.Identity{Subject: t.Issuer + "|" + t.Subject, Name: c.Name}, nil
}
