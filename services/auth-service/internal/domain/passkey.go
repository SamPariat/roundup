package domain

import (
	"encoding/json"
	"time"
)

// User is what signing in needs to know about an account. user-service owns it.
type User struct {
	// ID is the user's UUID. Its 16 raw bytes are the passkey user handle.
	ID string

	// Username is what the passkey is saved under.
	Username string

	// Name is what the system's passkey sheet shows.
	Name string
}

// Credential is a verified passkey as it is stored.
type Credential struct {
	// ID is the authenticator's credential ID.
	ID []byte

	// Data is the passkey adapter's record: public key, sign count and flags.
	Data json.RawMessage
}

// CredentialLookup returns the Credential data of every passkey userID has.
type CredentialLookup func(userID string) ([]json.RawMessage, error)

// Ceremony is one begun WebAuthn ceremony.
type Ceremony struct {
	// Options is what the client passes to its passkey API.
	Options json.RawMessage

	// State is what finishing the ceremony checks the response against.
	State json.RawMessage
}

// Passkey is one stored passkey of a user.
type Passkey struct {
	// ID is the database-assigned UUID that clients name it by.
	ID string

	// Data is the Credential data.
	Data json.RawMessage

	// CreatedAt is when it was registered.
	CreatedAt time.Time

	// LastUsedAt is when it last logged in; nil until then.
	LastUsedAt *time.Time
}

// PasskeyInfo is a passkey as its owner sees it.
type PasskeyInfo struct {
	// ID is the passkey's UUID.
	ID string

	// Name says where the passkey is kept, e.g. "iCloud Keychain".
	Name string

	// CreatedAt is when it was registered.
	CreatedAt time.Time

	// LastUsedAt is when it last logged in; nil until then.
	LastUsedAt *time.Time
}

// passkeyProviders names the common passkey stores by AAGUID, the ID an
// authenticator reports for its model.
var passkeyProviders = map[string]string{
	"fbfc3007-154e-4ecc-8c0b-6e020557d7bd": "iCloud Keychain",
	"ea9b8d66-4d01-1d21-3ce4-b6b48cb575d4": "Google Password Manager",
	"08987058-cadc-4b81-b6e1-30de50dcbe96": "Windows Hello",
}

// PasskeyName names a passkey from its authenticator's AAGUID. It is only a
// label: without attestation a client can claim any AAGUID.
func PasskeyName(aaguid string) string {
	if name, ok := passkeyProviders[aaguid]; ok {
		return name
	}

	return "Passkey"
}
