// Package passkeys makes and checks passkeys (WebAuthn). The arithmetic is
// go-webauthn's; what Zentik asks of a passkey is decided here.
package passkeys

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/protocol/webauthncose"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"

	"github.com/NandoSerrano85/Zentik/tracker/internal/domain"
)

// Passkeys is for one address. A passkey made for it works nowhere else, and
// that is what makes one worth nothing to a site that only looks like this.
type Passkeys struct {
	origin string
	w      *webauthn.WebAuthn
	// Refused, when set, is told why a device's answer was not taken: one of
	// the sentences in this file, and never anything the device sent.
	Refused func(why string)
}

// MaxAnswer is the longest answer from a device that is read, in bytes. One
// is a few hundred; the longest key taken makes it under three thousand.
const MaxAnswer = 16 << 10

// The signatures taken: ES256, EdDSA and RS256. Every device that makes
// passkeys has one of them.
var parameters = []protocol.CredentialParameter{
	{Type: protocol.PublicKeyCredentialType, Algorithm: webauthncose.AlgES256},
	{Type: protocol.PublicKeyCredentialType, Algorithm: webauthncose.AlgEdDSA},
	{Type: protocol.PublicKeyCredentialType, Algorithm: webauthncose.AlgRS256},
}

// New reads the address people open Zentik at. It must be the whole of it
// and nothing more: https, or http on this machine.
func New(publicURL string) (*Passkeys, error) {
	origin, host, err := originOf(publicURL)
	if err != nil {
		return nil, err
	}
	w, err := webauthn.New(&webauthn.Config{RPID: host, RPDisplayName: "Zentik", RPOrigins: []string{origin}})
	if err != nil {
		return nil, fmt.Errorf("ZENTIK_PUBLIC_URL: %w", err)
	}
	return &Passkeys{origin: origin, w: w}, nil
}

func originOf(publicURL string) (origin, host string, err error) {
	u, err := url.Parse(publicURL)
	if err != nil || u.Host == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return "", "", errors.New("ZENTIK_PUBLIC_URL must be the web app's own address with nothing after it, such as https://zentik.example.com")
	}
	host = u.Hostname()
	if host != strings.ToLower(host) {
		return "", "", errors.New("ZENTIK_PUBLIC_URL must be written in lower case, as a browser shows it")
	}
	if net.ParseIP(host) != nil {
		return "", "", errors.New("ZENTIK_PUBLIC_URL must be a name: browsers make no passkeys for a number. On this machine, use http://localhost")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && host == "localhost") {
		return "", "", errors.New("ZENTIK_PUBLIC_URL must be https, or http://localhost on this machine: browsers make passkeys nowhere else")
	}
	if n, err := strconv.Atoi(u.Port()); u.Host != host && (err != nil || n < 1 || n > 65535 || u.Host != host+":"+strconv.Itoa(n)) {
		return "", "", errors.New("ZENTIK_PUBLIC_URL must have its port as a browser shows it, or none")
	}
	if (u.Scheme == "https" && u.Port() == "443") || (u.Scheme == "http" && u.Port() == "80") {
		return "", "", errors.New("ZENTIK_PUBLIC_URL must leave out the port a browser leaves out")
	}
	return u.Scheme + "://" + u.Host, host, nil
}

// Origin is the address, as a browser writes it.
func (p *Passkeys) Origin() string { return p.origin }

type account struct {
	id      []byte
	name    string
	passkey []webauthn.Credential
}

func (a account) WebAuthnID() []byte                         { return a.id }
func (a account) WebAuthnName() string                       { return a.name }
func (a account) WebAuthnDisplayName() string                { return a.name }
func (a account) WebAuthnCredentials() []webauthn.Credential { return a.passkey }

// CreateOptions is what a browser is given to make a passkey: one kept on
// the device with the account in it, and used only after the device has
// asked for a face, a fingerprint or a PIN. label is what the device lists
// it under. Nothing is asked about what kind of device it is.
func (p *Passkeys) CreateOptions(challenge []byte, accountID, label string) (json.RawMessage, error) {
	id, err := uuid.Parse(accountID)
	if err != nil {
		return nil, err
	}
	yes := true
	return json.Marshal(protocol.PublicKeyCredentialCreationOptions{
		RelyingParty: protocol.RelyingPartyEntity{CredentialEntity: protocol.CredentialEntity{Name: "Zentik"}, ID: p.w.Config.RPID},
		User:         protocol.UserEntity{CredentialEntity: protocol.CredentialEntity{Name: label}, DisplayName: label, ID: protocol.URLEncodedBase64(id[:])},
		Challenge:    challenge,
		Parameters:   parameters,
		Timeout:      int(domain.ChallengeTime.Milliseconds()),
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey: protocol.ResidentKeyRequirementRequired, RequireResidentKey: &yes, UserVerification: protocol.VerificationRequired},
		Attestation: protocol.PreferNoAttestation,
	})
}

// SignInOptions is what a browser is given to use one. It names no passkey:
// the device offers the ones it has for this address.
func (p *Passkeys) SignInOptions(challenge []byte) (json.RawMessage, error) {
	return json.Marshal(protocol.PublicKeyCredentialRequestOptions{
		Challenge: challenge, Timeout: int(domain.ChallengeTime.Milliseconds()), RelyingPartyID: p.w.Config.RPID, UserVerification: protocol.VerificationRequired})
}

const (
	notRead   = "a device's answer could not be read"
	elsewhere = "a passkey was used at another address than ZENTIK_PUBLIC_URL"
	notProven = "a device's answer did not prove what it has to"
	oddSize   = "a device made a passkey whose id or key is shorter or longer than any is"
	counted   = "a passkey's count did not go up, so there may be two of it"
)

func (p *Passkeys) refuse(why string) error {
	if p.Refused != nil {
		p.Refused(why)
	}
	return domain.Unauthenticatedf("Your device's answer was not accepted, so you are not signed in. Try again.")
}

// Made checks a device's answer to CreateOptions and returns the passkey.
// fresh says whether a challenge is one given out for this, and not too long
// ago.
func (p *Passkeys) Made(answer []byte, accountID string, fresh func(challenge []byte) error) (domain.Passkey, error) {
	none := domain.Passkey{}
	id, err := uuid.Parse(accountID)
	if err != nil {
		return none, err
	}
	if len(answer) > MaxAnswer {
		return none, p.refuse(notRead)
	}
	got, err := protocol.ParseCredentialCreationResponseBytes(answer)
	if err != nil {
		return none, p.refuse(notRead)
	}
	said := got.Response.CollectedClientData
	if said.Origin != p.origin {
		return none, p.refuse(elsewhere)
	}
	challenge, err := p.challenge(said.Challenge, fresh)
	if err != nil {
		return none, err
	}
	// Nothing was asked about the device, so a browser says nothing, or sends
	// what the passkey signed of itself. Statements of the other kinds are
	// long, and are not read.
	if f := got.Response.AttestationObject.Format; f != "none" && f != "packed" {
		return none, p.refuse(notRead)
	}
	c, err := p.w.CreateCredential(account{id: id[:]}, webauthn.SessionData{Challenge: challenge, RelyingPartyID: p.w.Config.RPID, UserID: id[:],
		UserVerification: protocol.VerificationRequired, CredParams: parameters}, got)
	if err != nil {
		return none, p.refuse(notProven)
	}
	if len(c.ID) < domain.MinCredentialID || len(c.ID) > domain.MaxCredentialID || len(c.PublicKey) > domain.MaxPublicKey {
		return none, p.refuse(oddSize)
	}
	return domain.Passkey{CredentialID: c.ID, Account: accountID, PublicKey: c.PublicKey, MaySync: c.Flags.BackupEligible, SignCount: c.Authenticator.SignCount}, nil
}

// Shown checks a device's answer to SignInOptions. find reads the passkey
// the answer names, whose count it returns as it is now, along with the
// challenge that was signed.
func (p *Passkeys) Shown(answer []byte, fresh func(challenge []byte) error, find func(credentialID []byte) (domain.Passkey, error)) (domain.Passkey, []byte, error) {
	none := domain.Passkey{}
	if len(answer) > MaxAnswer {
		return none, nil, p.refuse(notRead)
	}
	got, err := protocol.ParseCredentialRequestResponseBytes(answer)
	if err != nil {
		return none, nil, p.refuse(notRead)
	}
	said := got.Response.CollectedClientData
	if said.Origin != p.origin {
		return none, nil, p.refuse(elsewhere)
	}
	challenge, err := p.challenge(said.Challenge, fresh)
	if err != nil {
		return none, nil, err
	}
	k, err := find(got.RawID)
	if err != nil {
		return none, nil, err
	}
	id, err := uuid.Parse(k.Account)
	if err != nil {
		return none, nil, err
	}
	owner := account{id: id[:], passkey: []webauthn.Credential{{ID: k.CredentialID, PublicKey: k.PublicKey,
		Flags: webauthn.CredentialFlags{BackupEligible: k.MaySync}, Authenticator: webauthn.Authenticator{SignCount: k.SignCount}}}}
	// The device says whose passkey it is as well, and the library holds that
	// against the owner.
	_, c, err := p.w.ValidatePasskeyLogin(func(_, _ []byte) (webauthn.User, error) { return owner, nil }, webauthn.SessionData{Challenge: challenge, RelyingPartyID: p.w.Config.RPID, UserVerification: protocol.VerificationRequired}, got)
	if err != nil {
		return none, nil, p.refuse(notProven)
	}
	if c.Authenticator.CloneWarning {
		return none, nil, p.refuse(counted)
	}
	k.SignCount = c.Authenticator.SignCount
	raw, err := decode(challenge)
	return k, raw, err
}

func decode(challenge string) ([]byte, error) {
	return base64.RawURLEncoding.Strict().DecodeString(challenge)
}

// challenge asks whether what the browser says was signed was given out
// here. That the device signed the same is proved after.
func (p *Passkeys) challenge(said string, fresh func([]byte) error) (string, error) {
	raw, err := decode(said)
	if err != nil {
		return "", p.refuse(notRead)
	}
	return said, fresh(raw)
}
