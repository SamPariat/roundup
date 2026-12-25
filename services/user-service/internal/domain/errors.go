package domain

import (
	"errors"

	"github.com/SamPariat/roundup/shared/profile"
)

// Sentinel errors are used as stable identities for errors.Is comparisons.
// Callers should match against these values, never against error strings.
// Adapters add context with domainerr.New, which keeps errors.Is working.
var (
	// ErrUserNotFound is returned when no active user matches the lookup.
	ErrUserNotFound = errors.New("user not found")

	// ErrUsernameTaken is returned when creating a user with a username that
	// another user, deleted or not, has.
	ErrUsernameTaken = errors.New("username already taken")

	// ErrInvalidUsername is returned for a username that breaks the rules.
	ErrInvalidUsername = profile.ErrInvalidUsername

	// ErrInvalidName is returned for a name that breaks the rules.
	ErrInvalidName = profile.ErrInvalidName

	// ErrInvalidUserID is returned when creating a user whose ID is not a UUID.
	ErrInvalidUserID = errors.New("user ID must be a UUID")

	// ErrAuthServiceUnavailable is returned when auth-service cannot revoke a
	// deleted account's logins.
	ErrAuthServiceUnavailable = errors.New("auth service unavailable")

	// ErrInvalidPlatform is returned when a device token's platform is not iOS or Android.
	ErrInvalidPlatform = errors.New("platform must be iOS or Android")

	// ErrInvalidToken is returned when a device token is empty.
	ErrInvalidToken = errors.New("device token must not be empty")

	// ErrDeviceTokenNotFound is returned when removing a token the user does not own.
	ErrDeviceTokenNotFound = errors.New("device token not found")

	// ErrSquadNotFound is returned when the squad does not exist or the caller
	// is not a member. The two are deliberately indistinguishable.
	ErrSquadNotFound = errors.New("squad not found")

	// ErrInvalidSquadName is returned when a squad name is blank.
	ErrInvalidSquadName = errors.New("squad name must not be empty")

	// ErrAlreadyMember is returned when adding someone who is already in the squad.
	ErrAlreadyMember = errors.New("user is already a member of this squad")

	// ErrSquadFull is returned when adding to a squad of MaxSquadMembers.
	ErrSquadFull = errors.New("squad is full")

	// ErrMemberNotFound is returned when the target user is not in the squad.
	ErrMemberNotFound = errors.New("member not found")

	// ErrForbidden is returned when the authorization policy does not let the
	// member's role take the action.
	ErrForbidden = errors.New("you are not allowed to do this in this squad")

	// ErrInvalidRole is returned when a role is not ADMIN or MEMBER.
	ErrInvalidRole = errors.New("role must be ADMIN or MEMBER")

	// ErrLastAdmin is returned when a role change would leave a squad without
	// an admin.
	ErrLastAdmin = errors.New("a squad needs at least one admin; make someone else admin first")
)
