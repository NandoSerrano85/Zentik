package domain

import "time"

// PasskeyIssuer begins the subject of somebody who signs in with a passkey.
// The account's id follows. No sign-in provider's subject begins so: those
// begin with the provider's address.
const PasskeyIssuer = "passkey:"

// Passkey is one account: whoever holds the device that made it.
type Passkey struct {
	CredentialID []byte
	Account      string // a UUID
	PublicKey    []byte
	// MaySync says the device may copy the passkey to the person's others.
	MaySync   bool
	SignCount uint32
}

// Session is somebody signed in. The token itself is kept nowhere.
type Session struct {
	TokenHash []byte
	Account   string
	Challenge []byte // what the passkey signed; it starts one session, ever
	At        time.Time
	ExpiresAt time.Time
}

// Link lets one person join, or sign in again with a new device. It is
// about their place in one workspace and works once.
type Link struct {
	TokenHash []byte
	MemberID  string
	Account   string // the account that opening it makes
	MadeBy    string // a member's id
	At        time.Time
	ExpiresAt time.Time
}

const (
	// SessionTime is how long somebody stays signed in: as long as the
	// longest token taken from a sign-in provider.
	SessionTime = 12 * time.Hour
	// LinkTime is how long a link waits to be opened.
	LinkTime = 72 * time.Hour
	// ChallengeTime is how long a device is given to answer.
	ChallengeTime = 5 * time.Minute
	// JoinTime is how long the question of a link can be answered. It is read
	// with the page, and answered when somebody presses: so it is as long as
	// the page keeps one, and a device's time on top.
	JoinTime = 10 * time.Minute
)

// What a passkey may measure, in bytes. The database holds the same.
const (
	MinCredentialID = 16
	MaxCredentialID = 1023
	MaxPublicKey    = 2048
)

const (
	AccessLinkMade   = "link_made"
	AccessLinkOpened = "link_opened"
)

func Unauthenticatedf(format string, args ...any) *Error {
	e := Invalidf("", format, args...)
	e.Kind = Unauthenticated
	return e
}
