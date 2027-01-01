// Package passkeytest is a device that makes passkeys, for tests: what a
// phone and its browser do together. Each part of an answer can be made
// wrong on purpose, to see it refused.
package passkeytest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"testing"

	"github.com/go-webauthn/webauthn/protocol/webauthncbor"
)

// What an authenticator says in its one byte of flags.
const (
	Present  = 1 << 0
	Verified = 1 << 2
	MaySync  = 1 << 3
	Synced   = 1 << 4
	attested = 1 << 6
)

// Device holds one passkey. Change a field to have it, or the browser
// around it, say something else.
type Device struct {
	t      *testing.T
	key    *ecdsa.PrivateKey
	ID     []byte // the passkey's own id
	Handle []byte // the account it is for, as the device was told
	Origin string // the page the browser says it is on
	RPID   string // what the device signs that the passkey is for
	Flags  byte
	Count  uint32
	Format string // the attestation format it claims
	Cross  bool   // the browser says the page is inside another site's
	Type   string // what the browser says was done; empty for what was
	// Padding is how many bytes more than it needs its key is written in.
	Padding int
	// Challenge, when it is set, is signed in place of the one given.
	Challenge string
}

func New(t *testing.T, origin, rpID string) *Device {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 32)
	_, _ = rand.Read(id)
	return &Device{t: t, key: key, ID: id, Origin: origin, RPID: rpID, Flags: Present | Verified, Format: "none"}
}

// Twin is a copy of the device and its passkey, as they are now.
func (d *Device) Twin() *Device { c := *d; return &c }

var b64 = base64.RawURLEncoding.EncodeToString

func (d *Device) clientData(what, challenge string) []byte {
	if d.Type != "" {
		what = d.Type
	}
	if d.Challenge != "" {
		challenge = d.Challenge
	}
	out, _ := json.Marshal(map[string]any{"type": what, "challenge": challenge, "origin": d.Origin, "crossOrigin": d.Cross})
	return out
}

func (d *Device) authData(extra []byte) []byte {
	h := sha256.Sum256([]byte(d.RPID))
	out := append(h[:], d.Flags)
	if extra != nil {
		out[32] |= attested
	}
	out = binary.BigEndian.AppendUint32(out, d.Count)
	return append(out, extra...)
}

func (d *Device) cbor(v any) []byte {
	out, err := webauthncbor.Marshal(v)
	if err != nil {
		d.t.Fatal(err)
	}
	return out
}

// Make answers the options for making a passkey.
func (d *Device) Make(options json.RawMessage) json.RawMessage {
	d.t.Helper()
	var o struct {
		Challenge string `json:"challenge"`
		User      struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	if err := json.Unmarshal(options, &o); err != nil || o.Challenge == "" || o.User.ID == "" {
		d.t.Fatalf("these are not options for making a passkey: %s", options)
	}
	d.Handle, _ = base64.RawURLEncoding.DecodeString(o.User.ID)
	pub, err := d.key.PublicKey.Bytes() // 4, x, y
	if err != nil {
		d.t.Fatal(err)
	}
	key := map[int]any{1: 2, 3: -7, -1: 1, -2: pub[1:33], -3: pub[33:]}
	if d.Padding > 0 {
		key[2] = make([]byte, d.Padding) // the key's own name for itself, which nobody reads
	}
	cred := make([]byte, 16) // no name for the kind of device
	cred = binary.BigEndian.AppendUint16(cred, uint16(len(d.ID)))
	cred = append(append(cred, d.ID...), d.cbor(key)...)
	object := d.cbor(map[string]any{"fmt": d.Format, "attStmt": map[string]any{}, "authData": d.authData(cred)})
	return d.answer(map[string]any{"clientDataJSON": b64(d.clientData("webauthn.create", o.Challenge)), "attestationObject": b64(object)})
}

// Show answers the options for using one.
func (d *Device) Show(options json.RawMessage) json.RawMessage {
	d.t.Helper()
	var o struct {
		Challenge string `json:"challenge"`
	}
	if err := json.Unmarshal(options, &o); err != nil || o.Challenge == "" {
		d.t.Fatalf("these are not options for using a passkey: %s", options)
	}
	if d.Count > 0 {
		d.Count++
	}
	client, auth := d.clientData("webauthn.get", o.Challenge), d.authData(nil)
	sum := sha256.Sum256(client)
	digest := sha256.Sum256(append(append([]byte{}, auth...), sum[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, d.key, digest[:])
	if err != nil {
		d.t.Fatal(err)
	}
	return d.answer(map[string]any{"clientDataJSON": b64(client), "authenticatorData": b64(auth), "signature": b64(sig), "userHandle": b64(d.Handle)})
}

func (d *Device) answer(response map[string]any) json.RawMessage {
	out, err := json.Marshal(map[string]any{"id": b64(d.ID), "rawId": b64(d.ID), "type": "public-key", "response": response, "clientExtensionResults": map[string]any{}})
	if err != nil {
		d.t.Fatal(err)
	}
	return out
}
