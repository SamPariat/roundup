package domain

import "time"

// User is a Roundup user's profile. Login credentials live in auth-service;
// both services share the same ID.
type User struct {
	// ID is the user's UUID, shared with auth-service.
	ID string

	// Username is unique and lowercase. Others add the user to squads by it.
	Username string

	// Name is the display name.
	Name string

	// AvatarURL is empty until the user uploads an avatar.
	AvatarURL string

	// CreatedAt is the UTC timestamp when the user was created.
	CreatedAt time.Time

	// UpdatedAt is the UTC timestamp of the last profile change.
	UpdatedAt time.Time
}

// CreateUserCommand carries the data needed to create a user.
type CreateUserCommand struct {
	// ID is the user's UUID, chosen by auth-service.
	ID string

	// Username is the wanted username.
	Username string

	// Name is the display name.
	Name string
}

// UpdateProfileCommand carries a partial profile update. Nil fields are left unchanged.
type UpdateProfileCommand struct {
	// UserID is the user being updated.
	UserID string

	// Name replaces the display name when non-nil.
	Name *string

	// AvatarURL replaces the avatar URL when non-nil.
	AvatarURL *string
}
