package domain

import (
	"encoding/json"
	"time"
)

const (
	// ChallengeTTL is how long a client has to finish a passkey ceremony.
	ChallengeTTL = 5 * time.Minute

	// AddPasskeyTokenTTL is how long after a login the user can still add or
	// remove a passkey without logging in again.
	AddPasskeyTokenTTL = 10 * time.Minute
)

// ChallengeKind says what a stored challenge may finish.
type ChallengeKind string

// The kinds of challenge. ChallengeAddToken is not a ceremony: it is the
// add-passkey token, stored here because it expires and is used once like one.
const (
	ChallengeSignup   ChallengeKind = "signup"
	ChallengeLogin    ChallengeKind = "login"
	ChallengeRecovery ChallengeKind = "recovery"
	ChallengeAdd      ChallengeKind = "add"
	ChallengeAddToken ChallengeKind = "add_token"
)

// Challenge is a single-use secret issued to a client, stored under the hash
// of the token the client holds.
type Challenge struct {
	// Kind is what the challenge may finish.
	Kind ChallengeKind

	// UserID is the user it is for; empty for a login, where the passkey says.
	UserID string

	// Data is what finishing needs to know.
	Data ChallengeData

	// ExpiresAt is when it stops being accepted.
	ExpiresAt time.Time
}

// ChallengeData is what a challenge remembers between begin and finish.
type ChallengeData struct {
	// State is the passkey adapter's ceremony state.
	State json.RawMessage `json:"state,omitempty"`

	// Username is the username a signup asked for.
	Username string `json:"username,omitempty"`

	// Name is the name a signup asked for.
	Name string `json:"name,omitempty"`

	// CodeHash is the hash of the recovery code that started a recovery.
	CodeHash []byte `json:"codeHash,omitempty"`

	// AddTokenHash is the hash of the add-passkey token that started an add.
	AddTokenHash []byte `json:"addTokenHash,omitempty"`
}

// IssuedChallenge is what a client gets to start a ceremony.
type IssuedChallenge struct {
	// Token is sent back to finish the ceremony.
	Token string

	// Options is passed to the platform's passkey API as it is.
	Options json.RawMessage
}
