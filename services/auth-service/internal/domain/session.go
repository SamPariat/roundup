package domain

import "time"

// StoredRefreshToken is a refresh token record joined with its session, as
// needed to decide whether the token may be used.
type StoredRefreshToken struct {
	// ID is the database-assigned primary key of the token record.
	ID int64

	// SessionID is the login session the token belongs to.
	SessionID string

	// UserID is the user who owns the session.
	UserID string

	// ExpiresAt is when the token stops being accepted.
	ExpiresAt time.Time

	// SessionCreatedAt is when the session began, at login.
	SessionCreatedAt time.Time

	// UsedAt is when the token was first exchanged; nil while unused.
	UsedAt *time.Time

	// SessionRevoked reports whether the session was logged out or revoked.
	SessionRevoked bool
}

// TokenPair is what a client receives at login and on every refresh.
type TokenPair struct {
	// AccessToken is the short-lived JWT sent as "Authorization: Bearer".
	AccessToken string

	// AccessTokenExpiresAt is when the access token expires.
	AccessTokenExpiresAt time.Time

	// RefreshToken is the long-lived opaque token used to get a new pair.
	RefreshToken string

	// RefreshTokenExpiresAt is when the refresh token expires.
	RefreshTokenExpiresAt time.Time
}

// NewSession is a session about to be stored: the hash of its first refresh
// token and when that token expires.
type NewSession struct {
	// TokenHash is the hash of the refresh token; the token is never stored.
	TokenHash []byte

	// ExpiresAt is when the token stops being accepted.
	ExpiresAt time.Time
}

// SignupResult is returned by a finished signup or recovery.
type SignupResult struct {
	TokenPair

	// UserID is the logged-in user's UUID.
	UserID string

	// RecoveryCode is the only way back in without a passkey. Shown once.
	RecoveryCode string
}

// LoginResult is returned by a finished passkey login.
type LoginResult struct {
	TokenPair

	// UserID is the logged-in user's UUID.
	UserID string

	// AddPasskeyToken proves a recent passkey login. It is needed once, to add
	// or remove a passkey.
	AddPasskeyToken string

	// AddPasskeyTokenExpiresAt is when AddPasskeyToken stops being accepted.
	AddPasskeyTokenExpiresAt time.Time
}
