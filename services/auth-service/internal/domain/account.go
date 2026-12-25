package domain

// NewAccount is what a finished signup stores.
type NewAccount struct {
	// ChallengeHash is the hash of the signup challenge to use up.
	ChallengeHash []byte

	// UserID is the new user's UUID.
	UserID string

	// Credential is their first passkey.
	Credential Credential

	// CodeHash is the hash of their recovery code.
	CodeHash []byte

	// Session is their first session.
	Session NewSession
}

// Login is what a finished passkey login stores.
type Login struct {
	// ChallengeHash is the hash of the login challenge to use up.
	ChallengeHash []byte

	// UserID is the user the passkey belongs to.
	UserID string

	// Credential is the passkey with its new sign count.
	Credential Credential

	// Session is the session to start.
	Session NewSession

	// AddTokenHash is the hash of the add-passkey token to issue.
	AddTokenHash []byte

	// AddToken is what is stored under AddTokenHash.
	AddToken Challenge
}

// Recovery is what a finished recovery stores.
type Recovery struct {
	// ChallengeHash is the hash of the recovery challenge to use up.
	ChallengeHash []byte

	// UserID is the user who is recovering.
	UserID string

	// OldCodeHash is the hash of the recovery code that was used.
	OldCodeHash []byte

	// NewCodeHash is the hash of the code that replaces it.
	NewCodeHash []byte

	// Credential is the passkey that replaces every other.
	Credential Credential

	// Session is the session that replaces every other.
	Session NewSession
}

// PasskeyAddition is what a finished add stores.
type PasskeyAddition struct {
	// ChallengeHash is the hash of the add challenge to use up.
	ChallengeHash []byte

	// AddTokenHash is the hash of the add-passkey token to use up.
	AddTokenHash []byte

	// UserID is the user who is adding the passkey.
	UserID string

	// Credential is the new passkey.
	Credential Credential
}
