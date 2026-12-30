//go:build !deployment

package main

import (
	"github.com/NandoSerrano85/Zentik/tracker/internal/adapters/identity"
	"github.com/NandoSerrano85/Zentik/tracker/internal/ports"
)

// devVerifier is development sign-in. The build a deployment runs has the
// one in dev_off.go instead.
func devVerifier(secret string) (ports.IdentityVerifier, error) { return identity.NewDev(secret) }
