package dtos

import "time"

// CreateUserRequest carries the JSON body for POST /api/v1/users.
type CreateUserRequest struct {
	// ID is the user's UUID, chosen by auth-service.
	ID string `json:"id"`

	// Username is 3 to 20 letters, digits or underscores. Stored lowercase.
	Username string `json:"username"`

	// Name is the display name, 1 to 50 characters.
	Name string `json:"name"`
}

// UsernameAvailabilityResponse answers GET /internal/v1/usernames/:username.
type UsernameAvailabilityResponse struct {
	// Available is false once any user, deleted ones included, has the name.
	Available bool `json:"available"`
}

// UpdateProfileRequest carries the JSON body for PATCH /api/v1/users/me.
// Omitted or null fields are left unchanged.
type UpdateProfileRequest struct {
	// Name is the new display name. Surrounding whitespace is trimmed; a blank
	// or over-50-character name is rejected with 400.
	Name *string `json:"name"`

	// AvatarURL is the new avatar image URL. An empty string clears it.
	AvatarURL *string `json:"avatarURL"`
}

// UserResponse is the JSON representation of a domain.User.
type UserResponse struct {
	// ID is the user's UUID, shared with auth-service.
	ID string `json:"id"`

	// Username is unique and lowercase.
	Username string `json:"username"`

	// Name is the display name.
	Name string `json:"name"`

	// AvatarURL is "" when no avatar is set.
	AvatarURL string `json:"avatarURL"`

	// CreatedAt is when the user signed up, as an RFC 3339 timestamp.
	CreatedAt time.Time `json:"createdAt"`

	// UpdatedAt is when the profile last changed, as an RFC 3339 timestamp.
	UpdatedAt time.Time `json:"updatedAt"`
}
