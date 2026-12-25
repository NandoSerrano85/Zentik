package identity

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/golang-jwt/jwt/v5"
)

// provider is a stand-in OpenID Connect provider: a discovery document and
// a key set, and nothing else.
func provider(t *testing.T) (issuer string, key *rsa.PrivateKey) {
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
			"issuer": srv.URL, "jwks_uri": srv.URL + "/keys", "authorization_endpoint": srv.URL + "/auth",
			"token_endpoint": srv.URL + "/token", "id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	return srv.URL, key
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
	v, err := NewOIDC(context.Background(), issuer, "zentik")
	if err != nil {
		t.Fatal(err)
	}
	in := func(d time.Duration) int64 { return time.Now().Add(d).Unix() }
	good := jwt.MapClaims{"iss": issuer, "aud": "zentik", "sub": "user-1", "name": "Ana R.", "exp": in(time.Hour), "iat": in(0)}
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

	id, err := v.Verify(context.Background(), sign(t, key, jwt.SigningMethodRS256, good))
	if err != nil || id.Subject != issuer+"|user-1" || id.Name != "Ana R." {
		t.Fatalf("a good token gave %+v, %v", id, err)
	}

	refused := map[string]string{
		"wrong audience":       sign(t, key, jwt.SigningMethodRS256, with("aud", "another-service")),
		"wrong issuer":         sign(t, key, jwt.SigningMethodRS256, with("iss", "https://elsewhere.example")),
		"expired":              sign(t, key, jwt.SigningMethodRS256, with("exp", in(-time.Hour))),
		"no expiry":            sign(t, key, jwt.SigningMethodRS256, with("exp", nil)),
		"no subject":           sign(t, key, jwt.SigningMethodRS256, with("sub", nil)),
		"signed by another":    sign(t, other, jwt.SigningMethodRS256, good),
		"unsigned":             sign(t, key, jwt.SigningMethodNone, good),
		"hmac in place of rsa": sign(t, key, jwt.SigningMethodHS256, good),
		"not a token":          "hello",
		"empty":                "",
	}
	for name, token := range refused {
		if id, err := v.Verify(context.Background(), token); err != ErrRefused {
			t.Errorf("%s: got %+v, %v; want it refused", name, id, err)
		}
	}
}

func TestOIDCFailsAtStartWhenTheIssuerIsWrong(t *testing.T) {
	issuer, _ := provider(t)
	for name, args := range map[string][2]string{
		"no issuer":        {"", "zentik"},
		"no audience":      {issuer, ""},
		"not the provider": {issuer + "/other", "zentik"},
	} {
		if _, err := NewOIDC(context.Background(), args[0], args[1]); err == nil {
			t.Errorf("%s: started anyway", name)
		}
	}
}

func TestDevNeedsALongSecret(t *testing.T) {
	if _, err := NewDev("short"); err == nil {
		t.Error("a short secret was accepted")
	}
}
