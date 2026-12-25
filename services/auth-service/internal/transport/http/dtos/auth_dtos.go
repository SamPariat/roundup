package dtos

import (
	"encoding/json"
	"time"
)

// BeginRegistrationRequest is the body of POST /api/v1/auth/passkeys/register/begin.
type BeginRegistrationRequest struct {
	// Name is shown to other users.
	Name string `json:"name"`

	// Username is how other users find this one.
	Username string `json:"username"`
}

// FinishPasskeyRequest is the body of the three finish routes: register, login
// and add.
type FinishPasskeyRequest struct {
	// ChallengeToken is the one begin returned.
	ChallengeToken string `json:"challengeToken"`

	// Credential is the platform's PublicKeyCredential as JSON (toJSON()).
	Credential json.RawMessage `json:"credential"`
}

// BeginRecoveryRequest is the body of POST /api/v1/auth/recovery/begin.
type BeginRecoveryRequest struct {
	// RecoveryCode is the code from signup or the last recovery.
	RecoveryCode string `json:"recoveryCode"`
}

// BeginAddPasskeyRequest is the body of POST /api/v1/auth/passkeys/add/begin.
type BeginAddPasskeyRequest struct {
	// AddPasskeyToken is from the last passkey login.
	AddPasskeyToken string `json:"addPasskeyToken"`
}

// RefreshTokenRequest carries the JSON body for POST /api/v1/auth/refresh and
// POST /api/v1/auth/logout.
type RefreshTokenRequest struct {
	// RefreshToken is the refresh token from the last login or refresh. Web
	// clients may leave it out and rely on the roundup_refresh cookie.
	RefreshToken string `json:"refreshToken,omitempty"`
}

// TokenPairResponse is returned by refresh, and embedded in LoginResponse and
// SignupResponse.
type TokenPairResponse struct {
	// AccessToken is a JWT to send as "Authorization: Bearer <token>".
	AccessToken string `json:"accessToken"`

	// AccessTokenExpiresAt is when the access token expires (RFC 3339);
	// refresh shortly before this.
	AccessTokenExpiresAt time.Time `json:"accessTokenExpiresAt"`

	// RefreshToken replaces the previous one, which no longer works. Store it
	// securely (Keychain / Keystore); sending an old one logs the session out.
	//
	// Left out for web clients (X-Client: web), which get it as an httpOnly
	// cookie instead.
	RefreshToken string `json:"refreshToken,omitempty"`

	// RefreshTokenExpiresAt is when the refresh token expires (RFC 3339);
	// after it, the user must log in again.
	RefreshTokenExpiresAt time.Time `json:"refreshTokenExpiresAt"`
}

// ChallengeResponse is returned by every begin route.
type ChallengeResponse struct {
	// ChallengeToken is sent back to the matching finish route.
	ChallengeToken string `json:"challengeToken"`

	// Options is {"publicKey": {...}} for the platform's passkey API.
	Options json.RawMessage `json:"options"`
}

// SignupResponse answers a finished signup or recovery. The embedded token
// fields appear at the top level of the JSON object.
type SignupResponse struct {
	TokenPairResponse

	// UserID is the logged-in user's UUID.
	UserID string `json:"userID"`

	// RecoveryCode gets back in without a passkey. It is shown only here.
	RecoveryCode string `json:"recoveryCode"`
}

// LoginResponse is returned by POST /api/v1/auth/passkeys/login/finish. The
// embedded token fields appear at the top level of the JSON object.
type LoginResponse struct {
	TokenPairResponse

	// UserID is the logged-in user's UUID.
	UserID string `json:"userID"`

	// AddPasskeyToken is needed once, to add or remove a passkey.
	AddPasskeyToken string `json:"addPasskeyToken"`

	// AddPasskeyTokenExpiresAt is when AddPasskeyToken expires (RFC 3339).
	AddPasskeyTokenExpiresAt time.Time `json:"addPasskeyTokenExpiresAt"`
}

// PasskeyResponse describes one passkey.
type PasskeyResponse struct {
	// ID names the passkey when removing it.
	ID string `json:"id"`

	// Name says where the passkey is kept, e.g. "iCloud Keychain".
	Name string `json:"name"`

	// CreatedAt is when it was registered.
	CreatedAt time.Time `json:"createdAt"`

	// LastUsedAt is when it last logged in; null until then.
	LastUsedAt *time.Time `json:"lastUsedAt"`
}

// PasskeyListResponse is returned by GET /api/v1/auth/passkeys.
type PasskeyListResponse struct {
	// Passkeys are oldest first.
	Passkeys []PasskeyResponse `json:"passkeys"`
}
