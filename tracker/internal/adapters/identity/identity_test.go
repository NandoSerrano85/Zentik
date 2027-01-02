package identity

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/golang-jwt/jwt/v5"

	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
)

// provider is a stand-in OpenID Connect provider: a discovery document and
// a key set, and nothing else.
func provider(t *testing.T) (issuer string, key *rsa.PrivateKey) {
	t.Helper()
	return providerNamed(t, "")
}

// providerNamed is a provider whose issuer is its address followed by end:
// "/" for one that, like Auth0, names itself with a final slash.
func providerNamed(t *testing.T, end string) (issuer string, key *rsa.PrivateKey) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"issuer": srv.URL + end, "jwks_uri": srv.URL + "/keys", "authorization_endpoint": srv.URL + "/auth",
			"token_endpoint": srv.URL + "/token", "id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	return srv.URL + end, key
}

func sign(t *testing.T, key *rsa.PrivateKey, method jwt.SigningMethod, claims jwt.MapClaims) string {
	t.Helper()
	tok := jwt.NewWithClaims(method, claims)
	tok.Header["kid"] = "k1"
	var signer any = key
	if method == jwt.SigningMethodNone {
		signer = jwt.UnsafeAllowNoneSignatureType
	}
	if method == jwt.SigningMethodHS256 {
		signer = []byte("the-public-key-used-as-a-shared-secret")
	}
	s, err := tok.SignedString(signer)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestOIDCAcceptsAGoodTokenAndRefusesTheRest(t *testing.T) {
	issuer, key := provider(t)
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	v, err := NewOIDC(context.Background(), issuer, "zentik", "the-web-app")
	if err != nil {
		t.Fatal(err)
	}
	in := func(d time.Duration) int64 { return time.Now().Add(d).Unix() }
	good := jwt.MapClaims{"iss": issuer, "aud": "zentik", "sub": "user-1", "name": "Ana R.", "exp": in(time.Hour), "iat": in(0), "azp": "the-web-app"}
	with := func(k string, val any) jwt.MapClaims {
		c := jwt.MapClaims{}
		for key, v := range good {
			c[key] = v
		}
		if val == nil {
			delete(c, k)
		} else {
			c[k] = val
		}
		return c
	}

	var said []string
	v.Refused = func(reason string) { said = append(said, reason) }

	id, err := v.Verify(context.Background(), sign(t, key, jwt.SigningMethodRS256, good))
	if err != nil || id.Subject != issuer+"|user-1" || id.Name != "Ana R." {
		t.Fatalf("a good token gave %+v, %v", id, err)
	}
	if len(said) != 0 {
		t.Fatalf("a good token was spoken of as refused: %q", said)
	}

	rs := func(c jwt.MapClaims) string { return sign(t, key, jwt.SigningMethodRS256, c) }
	both := func(k1 string, v1 any, k2 string, v2 any) jwt.MapClaims {
		c := with(k1, v1)
		c[k2] = v2
		return c
	}
	type refusal struct{ token, why string }
	refused := map[string]refusal{
		"wrong audience":       {rs(with("aud", "another-service")), WhyProvider},
		"wrong issuer":         {rs(with("iss", "https://elsewhere.example")), WhyProvider},
		"expired":              {rs(both("exp", in(-time.Hour), "iat", in(-2*time.Hour))), WhyExpired},
		"no expiry":            {rs(with("exp", nil)), WhyExpired},
		"no subject":           {rs(with("sub", nil)), WhyNobody},
		"signed by another":    {sign(t, other, jwt.SigningMethodRS256, good), WhyProvider},
		"unsigned":             {sign(t, key, jwt.SigningMethodNone, good), WhyProvider},
		"hmac in place of rsa": {sign(t, key, jwt.SigningMethodHS256, good), WhyProvider},
		"not a token":          {"hello", WhyProvider},
		"empty":                {"", WhyProvider},
		// A copy of a token works until it expires, so a long-lived one
		// is refused however good it otherwise is.
		"lives a day":                     {rs(with("exp", in(24*time.Hour))), WhyLife},
		"lives a second too long":         {rs(with("exp", in(MaxTokenLife+time.Second))), WhyLife},
		"issued long ago, to look short":  {rs(both("iat", in(-13*time.Hour), "exp", in(time.Hour))), WhyLife},
		"does not say when it was issued": {rs(with("iat", nil)), WhyLife},
		"issued at zero":                  {rs(with("iat", 0)), WhyLife},
		// Dated ahead, a token could look short and work for days.
		"issued four days from now, to look short": {rs(both("iat", in(100*time.Hour), "exp", in(101*time.Hour))), WhyClock},
		"issued a second past the leeway":          {rs(both("iat", in(ClockLeeway+2*time.Second), "exp", in(time.Hour))), WhyClock},
		"expires before it was issued":             {rs(both("iat", in(time.Minute), "exp", in(30*time.Second))), WhyClock},
		"expires the second it was issued":         {rs(both("iat", in(time.Minute), "exp", in(time.Minute))), WhyClock},
		// The provider signs a token for this API for any application it
		// lets ask. Only the web app's are taken.
		"issued to another application":       {rs(with("azp", "another-app")), WhyClient},
		"does not say who it was issued to":   {rs(with("azp", nil)), WhyClient},
		"issued to nobody":                    {rs(with("azp", "")), WhyClient},
		"issued to a list with the web app":   {rs(with("azp", []string{"the-web-app"})), WhyClient},
		"issued to a name that starts alike":  {rs(with("azp", "the-web-app-2")), WhyClient},
		"issued to the name in other letters": {rs(with("azp", "The-Web-App")), WhyClient},
		"names the web app as client_id only": {rs(both("azp", "another-app", "client_id", "the-web-app")), WhyClient},
	}
	// Exactly the limit is taken.
	atLimit := with("iat", in(0))
	atLimit["exp"] = atLimit["iat"].(int64) + int64(MaxTokenLife/time.Second)
	if _, err := v.Verify(context.Background(), rs(atLimit)); err != nil {
		t.Errorf("a token that lives exactly %s was refused: %v", MaxTokenLife, err)
	}
	// So is one from a provider whose clock runs a little ahead of ours.
	if _, err := v.Verify(context.Background(), rs(both("iat", in(ClockLeeway-time.Minute), "exp", in(time.Hour)))); err != nil {
		t.Errorf("a token issued within the leeway was refused: %v", err)
	}
	for name, r := range refused {
		said = nil
		id, err := v.Verify(context.Background(), r.token)
		if err != ErrRefused {
			t.Errorf("%s: got %+v, %v; want it refused", name, id, err)
		}
		// The caller learns nothing; the log learns which rule, in a
		// fixed sentence with nothing of the token in it.
		if err != nil && err.Error() != ErrRefused.Error() {
			t.Errorf("%s: the reply says %q", name, err)
		}
		if len(said) != 1 || said[0] != r.why {
			t.Errorf("%s: the log was told %q; want %q", name, said, r.why)
		}
	}
}

// Anyone can send a bad token. Each reason reaches the log once a minute.
func TestRefusalsDoNotFillTheLog(t *testing.T) {
	at := time.Unix(1_700_000_000, 0)
	var said []string
	say := OnceAMinute(func(reason string) { said = append(said, reason) }, func() time.Time { return at })
	for i := 0; i < 1000; i++ {
		say(WhyClient)
		say(WhyLife)
	}
	if len(said) != 2 {
		t.Fatalf("2,000 refusals in one moment were logged %d times; want once for each reason", len(said))
	}
	at = at.Add(59 * time.Second)
	say(WhyClient)
	if len(said) != 2 {
		t.Fatal("a reason was logged twice within a minute")
	}
	at = at.Add(time.Second)
	say(WhyClient)
	if len(said) != 3 {
		t.Fatal("a reason was not logged again after a minute")
	}
}

// The access token Auth0 gives for an API: an issuer that ends in a slash,
// an audience that is a list (the API, then Auth0's own user-info address),
// a subject with a bar in it, and no name. That shape is what Auth0 is
// understood to give; no token from a real Auth0 tenant has been through
// this.
func TestOIDCTakesATokenShapedLikeAuth0s(t *testing.T) {
	issuer, key := providerNamed(t, "/")
	const api = "https://zentik.example.com/api"
	const webApp = "the-web-apps-client-id"
	v, err := NewOIDC(context.Background(), issuer, api, webApp)
	if err != nil {
		t.Fatal(err)
	}
	in := func(d time.Duration) int64 { return time.Now().Add(d).Unix() }
	token := func(change func(jwt.MapClaims)) string {
		c := jwt.MapClaims{
			"iss": issuer, "sub": "auth0|6502f1c0a1b2c3d4e5f60718", "aud": []string{api, issuer + "userinfo"},
			"iat": in(0), "exp": in(time.Hour), "azp": webApp, "scope": "openid profile",
		}
		if change != nil {
			change(c)
		}
		return sign(t, key, jwt.SigningMethodRS256, c)
	}

	id, err := v.Verify(context.Background(), token(nil))
	if err != nil {
		t.Fatalf("the token was refused: %v", err)
	}
	// One person, one subject: the issuer, a bar, and the provider's own
	// identifier, kept whole.
	if want := issuer + "|auth0|6502f1c0a1b2c3d4e5f60718"; id.Subject != want || id.Name != "" {
		t.Errorf("got %+v; want the subject %q and no name", id, want)
	}

	refused := map[string]string{
		// The ID token of the same sign-in names the web app, not the API.
		// It says who signed in and must never work as a pass to the API.
		"the ID token": token(func(c jwt.MapClaims) { c["aud"] = webApp }),
		// What Auth0 is understood to give a program that asks for itself,
		// with no person behind it: the program is both the subject and
		// the application.
		"a program's own token": token(func(c jwt.MapClaims) {
			c["sub"], c["azp"], c["gty"] = "aB3dE5fG7hJ9kL1mN3pQ5rS7tU9vW1xY@clients", "aB3dE5fG7hJ9kL1mN3pQ5rS7tU9vW1xY", "client-credentials"
		}),
		"a person's token through another application": token(func(c jwt.MapClaims) { c["azp"] = "another-application" }),
		"a token for another API":                      token(func(c jwt.MapClaims) { c["aud"] = []string{"https://another.example.com/api", issuer + "userinfo"} }),
		"a token for user-info only":                   token(func(c jwt.MapClaims) { c["aud"] = []string{issuer + "userinfo"} }),
		"an audience that only starts alike":           token(func(c jwt.MapClaims) { c["aud"] = []string{api + "/v2"} }),
		"the issuer without its slash":                 token(func(c jwt.MapClaims) { c["iss"] = issuer[:len(issuer)-1] }),
		"an empty audience list":                       token(func(c jwt.MapClaims) { c["aud"] = []string{} }),
	}
	for name, tok := range refused {
		if id, err := v.Verify(context.Background(), tok); err != ErrRefused {
			t.Errorf("%s: got %+v, %v; want it refused", name, id, err)
		}
	}

	// The slash is part of the provider's name. A server told the name
	// without it does not start, so a mistyped setting is found at once
	// and not at the first sign-in.
	if _, err := NewOIDC(context.Background(), issuer[:len(issuer)-1], api, webApp); err == nil {
		t.Error("the tracker started with the issuer written without its final slash")
	}
}

func TestOIDCFailsAtStartWhenTheIssuerIsWrong(t *testing.T) {
	issuer, _ := provider(t)
	if _, err := NewOIDC(context.Background(), issuer, "zentik", "the-web-app"); err != nil {
		t.Fatalf("the right settings did not start: %v", err)
	}
	for name, args := range map[string][3]string{
		"no issuer":        {"", "zentik", "the-web-app"},
		"no audience":      {issuer, "", "the-web-app"},
		"not the provider": {issuer + "/other", "zentik", "the-web-app"},
		// Without it every application's token would be taken, so there
		// is no starting without it.
		"no client ID": {issuer, "zentik", ""},
		// Then the ID token of a sign-in would pass as a token for the API.
		"the client ID as the audience": {issuer, "zentik", "zentik"},
	} {
		if _, err := NewOIDC(context.Background(), args[0], args[1], args[2]); err == nil {
			t.Errorf("%s: started anyway", name)
		}
	}
}

func TestDevNeedsALongSecret(t *testing.T) {
	if _, err := NewDev("short"); err == nil {
		t.Error("a short secret was accepted")
	}
}

// A provider that does not hand over its keys says nothing about a token. So
// it is no refusal: nobody is told that they are signed out, and no approver
// that nobody approved.
func TestOIDCKeysThatCannotBeReadAreNoRefusal(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var down atomic.Bool
	down.Store(true)
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"issuer": srv.URL, "jwks_uri": srv.URL + "/keys", "authorization_endpoint": srv.URL, "token_endpoint": srv.URL})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	v, err := NewOIDC(t.Context(), srv.URL, "zentik", "the-web-app")
	if err != nil {
		t.Fatal(err)
	}
	var why string
	v.Refused = func(reason string) { why = reason }
	claims := jwt.MapClaims{"iss": srv.URL, "aud": "zentik", "sub": "ana", "azp": "the-web-app", "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix()}
	good := sign(t, key, jwt.SigningMethodRS256, claims)
	var de *domain.Error
	if _, err := v.Verify(t.Context(), good); !errors.As(err, &de) || de.Kind != domain.Busy || why != WhyNoKeys {
		t.Errorf("with no keys: %v, and the log says %q", err, why)
	}
	// What can be refused without a key still is.
	for name, token := range map[string]string{"no token at all": "zentik", "signed by nobody": sign(t, key, jwt.SigningMethodNone, claims)} {
		if _, err := v.Verify(t.Context(), token); err != ErrRefused {
			t.Errorf("%s, with no keys: %v", name, err)
		}
	}
	down.Store(false)
	if id, err := v.Verify(t.Context(), good); err != nil || id.Subject != srv.URL+"|ana" {
		t.Errorf("with the keys back: %+v, %v", id, err)
	}
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.Verify(t.Context(), sign(t, other, jwt.SigningMethodRS256, claims)); err != ErrRefused {
		t.Errorf("signed with another key: %v", err)
	}
}
