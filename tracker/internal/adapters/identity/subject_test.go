package identity

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
)

// The subject made from what an approver types is the one that person signs
// in with. Were they to differ, the member could never sign in, and could
// not be changed.
func TestTheSubjectTypedIsTheSubjectSignedInWith(t *testing.T) {
	issuer, key := provider(t)
	o, err := NewOIDC(context.Background(), issuer, "api", "web")
	if err != nil {
		t.Fatal(err)
	}
	if o.Issuer() != issuer {
		t.Errorf("the issuer reads %q", o.Issuer())
	}
	for _, id := range []string{"d158cfef-938c-4d2b-9f0e-0b8a1f1f2c3d", "auth0|5f7c8ec7c33c6c004bbafe82"} {
		now := time.Now()
		who, err := o.Verify(context.Background(), sign(t, key, jwt.SigningMethodRS256, jwt.MapClaims{
			"iss": issuer, "aud": "api", "azp": "web", "sub": id, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()}))
		if err != nil {
			t.Fatal(err)
		}
		for _, typed := range []string{id, "  " + id + "\n", issuer + "|" + id} {
			if got, err := o.SubjectFor(typed); err != nil || got != who.Subject {
				t.Errorf("%q gives %q, %v; they sign in as %q", typed, got, err, who.Subject)
			}
		}
	}
	for _, typed := range []string{"", "  ", "bo@example.com", "two words", issuer, issuer + "|", "https://elsewhere.example|abc", issuer + "|" + issuer + "|abc", "a\x00b", strings.Repeat("x", 301)} {
		got, err := o.SubjectFor(typed)
		if !domain.IsKind(err, domain.Invalid) || got != "" {
			t.Errorf("%q was taken as %q, %v", typed, got, err)
		}
	}
}
