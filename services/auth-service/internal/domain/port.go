package domain

import (
	"context"
	"encoding/json"
	"time"
)

// SessionRepository reads and ends login sessions and rotates their refresh
// tokens. Sessions are started by AccountRepository, together with what proved
// the user's identity.
type SessionRepository interface {
	// FindRefreshToken returns the token with this hash.
	// Returns ErrInvalidRefreshToken if there is none.
	FindRefreshToken(ctx context.Context, tokenHash []byte) (*StoredRefreshToken, error)

	// Rotate marks token oldID used and adds a new token to the same session,
	// atomically, and deletes the session's expired tokens. Repeating it with the
	// same new token changes nothing: oldID keeps the time of its first use.
	Rotate(ctx context.Context, oldID int64, sessionID string, newHash []byte, expiresAt time.Time) error

	// Revoke ends the session; none of its refresh tokens work afterwards.
	Revoke(ctx context.Context, sessionID string) error

	// RevokeAll ends every session of userID and cancels their pending adds and
	// add-passkey tokens. Having none is not an error.
	RevokeAll(ctx context.Context, userID string) error
}

// ChallengeRepository stores issued challenges. They are used up by the
// AccountRepository transaction that acts on them.
type ChallengeRepository interface {
	// Create stores a challenge under the hash of its token, and deletes
	// expired ones.
	Create(ctx context.Context, tokenHash []byte, challenge Challenge) error

	// Find returns the unused challenge with this hash, expired or not.
	// Returns ErrInvalidChallenge if there is none.
	Find(ctx context.Context, tokenHash []byte) (*Challenge, error)
}

// NewAccount is what a finished signup stores.
type NewAccount struct {
	ChallengeHash []byte
	UserID        string
	Credential    Credential
	CodeHash      []byte
	Session       NewSession
}

// Login is what a finished passkey login stores.
type Login struct {
	ChallengeHash []byte
	UserID        string
	Credential    Credential
	Session       NewSession
	AddTokenHash  []byte
	AddToken      Challenge
}

// Recovery is what a finished recovery stores.
type Recovery struct {
	ChallengeHash []byte
	UserID        string
	OldCodeHash   []byte
	NewCodeHash   []byte
	Credential    Credential
	Session       NewSession
}

// PasskeyAddition is what a finished add stores.
type PasskeyAddition struct {
	ChallengeHash []byte
	AddTokenHash  []byte
	UserID        string
	Credential    Credential
}

// AccountRepository stores what can log in to an account: passkeys, the
// recovery code and, when one of those proves who the user is, sessions.
//
// Every method that changes or relies on an existing account's credentials is
// one transaction that first locks the account. So a login or add already in
// flight cannot leave anything behind once a recovery or deletion has happened.
// Each uses up its challenge in the same transaction and returns
// ErrInvalidChallenge if it is already used.
type AccountRepository interface {
	// Passkeys returns userID's passkeys, oldest first.
	Passkeys(ctx context.Context, userID string) ([]Passkey, error)

	// UserByRecoveryCode returns whose recovery code has this hash, or
	// ErrInvalidRecoveryCode.
	UserByRecoveryCode(ctx context.Context, codeHash []byte) (string, error)

	// CreateAccount stores a new account's passkey, recovery code and first
	// session. Returns ErrPasskeyRegistered for a passkey already stored.
	CreateAccount(ctx context.Context, account NewAccount) error

	// Login records the passkey's use, starts a session and stores the
	// add-passkey token. Returns ErrInvalidPasskey if the account or the passkey
	// is gone.
	Login(ctx context.Context, login Login) error

	// AddPasskey uses up the add-passkey token too and stores the passkey.
	// Returns ErrInvalidChallenge if the account is gone and
	// ErrPasskeyRegistered for a passkey already stored.
	AddPasskey(ctx context.Context, addition PasskeyAddition) (*Passkey, error)

	// RemovePasskey uses up the add-passkey token, deletes the passkey and cancels
	// userID's other pending adds and tokens, which its holder may have started.
	// Returns ErrPasskeyNotFound if it is not userID's and ErrLastPasskey if it
	// is their only one; the token is then left unused.
	RemovePasskey(ctx context.Context, userID, passkeyID string, addTokenHash []byte) error

	// Recover replaces the recovery code, removes every passkey and challenge,
	// ends every session, and stores the new passkey and session. Returns
	// ErrInvalidRecoveryCode if the old code was already replaced, and
	// ErrPasskeyRegistered for a passkey another account has.
	Recover(ctx context.Context, recovery Recovery) error

	// Revoke removes userID's passkeys, recovery code and challenges and ends
	// every session. Repeating it is not an error.
	Revoke(ctx context.Context, userID string) error
}

// Ceremony is one begun WebAuthn ceremony.
type Ceremony struct {
	// Options is what the client passes to its passkey API.
	Options json.RawMessage

	// State is what finishing the ceremony checks the response against.
	State json.RawMessage
}

// CredentialLookup returns the Credential data of every passkey userID has.
type CredentialLookup func(userID string) ([]json.RawMessage, error)

// PasskeyAuthenticator runs WebAuthn ceremonies. Implemented by
// adapters/webauthn. Responses are the client's PublicKeyCredential JSON.
type PasskeyAuthenticator interface {
	// BeginRegistration starts creating a passkey for user. The authenticator
	// will not create another where one of existing already is.
	BeginRegistration(user User, existing []json.RawMessage) (*Ceremony, error)

	// FinishRegistration verifies a new passkey, or returns ErrInvalidPasskey.
	FinishRegistration(userID string, state, response json.RawMessage) (*Credential, error)

	// BeginLogin starts a login that names no user: the passkey does.
	BeginLogin() (*Ceremony, error)

	// FinishLogin verifies a login against the passkeys of the user the response
	// names. It returns that user's ID and the passkey with its new sign count,
	// or ErrInvalidPasskey, also for a sign count that went backwards.
	FinishLogin(state, response json.RawMessage, credentials CredentialLookup) (string, *Credential, error)

	// AAGUID returns the authenticator model ID in a Credential's data.
	AAGUID(data json.RawMessage) string
}

// UserDirectory is what signing in needs from user-service.
type UserDirectory interface {
	// UsernameAvailable reports whether nobody has username.
	UsernameAvailable(ctx context.Context, username string) (bool, error)

	// CreateUser creates user. Repeating it with the same ID is not an error.
	// Returns ErrUsernameTaken if another user has the username.
	CreateUser(ctx context.Context, user User) error

	// User returns the user with this ID.
	User(ctx context.Context, userID string) (*User, error)
}
