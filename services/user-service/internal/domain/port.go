package domain

import (
	"context"

	"github.com/SamPariat/roundup/shared/pagination"
)

// UserRepository abstracts persistence of user profiles. All lookups ignore
// soft-deleted users. Implemented by adapters/persistence.
type UserRepository interface {
	// Create inserts the user and reports true. If the ID is already used it
	// returns the stored user, deleted or not and left as it is, with false.
	// Returns ErrUsernameTaken if another ID has the username, and
	// ErrInvalidUserID if the ID is not a UUID.
	Create(ctx context.Context, cmd CreateUserCommand) (*User, bool, error)

	// GetByID returns ErrUserNotFound if no active user has this ID.
	GetByID(ctx context.Context, id string) (*User, error)

	// GetByUsername returns ErrUserNotFound if no active user has this username.
	GetByUsername(ctx context.Context, username string) (*User, error)

	// UsernameTaken reports whether any user, deleted ones included, has this
	// username.
	UsernameTaken(ctx context.Context, username string) (bool, error)

	// Exists reports whether a user, deleted or not, has this ID.
	Exists(ctx context.Context, id string) (bool, error)

	// UpdateProfile returns ErrUserNotFound if no active user has this ID.
	UpdateProfile(ctx context.Context, cmd UpdateProfileCommand) (*User, error)

	// SoftDelete returns ErrUserNotFound if no active user has this ID.
	SoftDelete(ctx context.Context, id string) error
}

// CredentialRevoker removes everything that can log in to an account.
// Implemented by adapters/auth.
type CredentialRevoker interface {
	// Revoke is safe to repeat. Returns ErrAuthServiceUnavailable if it could
	// not be done.
	Revoke(ctx context.Context, userID string) error
}

// DeviceTokenRepository abstracts persistence of FCM device tokens.
type DeviceTokenRepository interface {
	// Upsert registers the token to the user, moving it from any previous owner.
	Upsert(ctx context.Context, cmd RegisterDeviceTokenCommand) (*DeviceToken, error)

	// Delete returns ErrDeviceTokenNotFound if the user does not own the token.
	Delete(ctx context.Context, cmd RemoveDeviceTokenCommand) error

	// DeleteAllForUser removes every token registered to the user.
	DeleteAllForUser(ctx context.Context, userID string) error
}

// Authorizer decides which roles may take which squad actions. Implemented
// by a policy engine, so the rules live in policy files, not in code.
type Authorizer interface {
	// Can reports whether a member with role may take action.
	Can(role Role, action Action) bool
}

// SquadRepository abstracts persistence of squads and their members. Methods
// that change membership run in a transaction that locks the squad, so
// concurrent changes to one squad are applied one at a time.
type SquadRepository interface {
	// Create inserts the squad and makes its creator the first admin.
	Create(ctx context.Context, cmd CreateSquadCommand) (*Squad, error)

	// GetForMember returns the squad if userID is a member, and
	// ErrSquadNotFound otherwise.
	GetForMember(ctx context.Context, squadID, userID string) (*Squad, error)

	// ListForUser returns one page of the squads userID belongs to, newest
	// first, each with its first MemberPreviewSize members, and the cursor of
	// the next page ("" on the last). Returns pagination.ErrInvalid for a
	// cursor it did not issue.
	ListForUser(ctx context.Context, userID string, page pagination.Page) ([]SquadSummary, string, error)

	// Update applies cmd's non-nil fields to the squad and returns it.
	// Returns ErrSquadNotFound if the squad does not exist.
	Update(ctx context.Context, cmd UpdateSquadCommand) (*Squad, error)

	// ListMembers returns the squad's active members, earliest joiner first.
	ListMembers(ctx context.Context, squadID string) ([]SquadMember, error)

	// GetMember returns userID's membership, or ErrSquadNotFound if they are
	// not in the squad.
	GetMember(ctx context.Context, squadID, userID string) (*SquadMember, error)

	// AddMember adds userID as a member. Returns ErrSquadFull if the squad
	// already has limit members, ErrAlreadyMember if they are in it, and
	// ErrSquadNotFound if the squad does not exist.
	AddMember(ctx context.Context, squadID, userID string, limit int) (*SquadMember, error)

	// RemoveMember removes userID. If no admin remains, the earliest joiner is
	// promoted; if no member remains, the squad is deleted and squadDeleted is
	// true. Returns ErrMemberNotFound if userID is not in the squad.
	RemoveMember(ctx context.Context, squadID, userID string) (squadDeleted bool, err error)

	// ChangeRole sets userID's role. Returns ErrMemberNotFound if they are not
	// in the squad and ErrLastAdmin if the squad would be left without an admin.
	ChangeRole(ctx context.Context, squadID, userID string, role Role) error
}
