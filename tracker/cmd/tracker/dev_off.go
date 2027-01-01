//go:build deployment

package main

import (
	"errors"

	"github.com/NandoSerrano85/Zentik/tracker/internal/ports"
)

// devVerifier refuses: the build a deployment runs does not hold
// development sign-in, so no setting can turn it on.
func devVerifier(string) (ports.IdentityVerifier, error) {
	return nil, errors.New("ZENTIK_AUTH=dev: this build has no development sign-in. Use ZENTIK_AUTH=passkey, or oidc")
}
