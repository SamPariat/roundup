package domain

import (
	"errors"

	"github.com/SamPariat/roundup/shared/profile"
)

// Sentinel errors are used as stable identities for errors.Is comparisons.
// Callers should match against these values, never against error strings.
// Adapters add context with domainerr.New, which keeps errors.Is working.
var (
	// ErrInvalidName is returned for a name that is blank or too long.
	ErrInvalidName = profile.ErrInvalidName

	// ErrInvalidUsername is returned for a username that breaks the rules.
	ErrInvalidUsername = profile.ErrInvalidUsername

	// ErrUsernameTaken is returned when another user already has the username.
	ErrUsernameTaken = errors.New("username is taken")

	// ErrInvalidChallenge is returned for a challenge or add-passkey token that
	// is unknown, expired, used or of the wrong kind. One error for all cases
	// avoids telling an attacker which part was wrong.
	ErrInvalidChallenge = errors.New("invalid or expired challenge")

	// ErrInvalidPasskey is returned when a passkey check fails.
	ErrInvalidPasskey = errors.New("invalid passkey")

	// ErrInvalidRecoveryCode is returned for a malformed, unknown or already
	// replaced recovery code.
	ErrInvalidRecoveryCode = errors.New("invalid recovery code")

	// ErrPasskeyRegistered is returned when a passkey is already stored.
	ErrPasskeyRegistered = errors.New("passkey is already registered")

	// ErrPasskeyNotFound is returned when the caller has no such passkey.
	ErrPasskeyNotFound = errors.New("passkey not found")

	// ErrLastPasskey is returned when removing a user's only passkey.
	ErrLastPasskey = errors.New("cannot remove the last passkey")

	// ErrUserServiceUnavailable is returned when user-service cannot be reached
	// or answers unexpectedly. Nothing is used up, so the user can retry.
	ErrUserServiceUnavailable = errors.New("user service unavailable")

	// ErrInvalidRefreshToken is returned for a refresh token that is unknown,
	// expired, reused too late, or belongs to a revoked session.
	ErrInvalidRefreshToken = errors.New("invalid refresh token")
)
