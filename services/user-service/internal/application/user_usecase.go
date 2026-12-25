package application

import (
	"context"
	"errors"

	"github.com/SamPariat/roundup/services/user-service/internal/domain"
	"github.com/SamPariat/roundup/shared/domainerr"
	"github.com/SamPariat/roundup/shared/profile"
)

// UserUseCase handles creating, reading, updating, and deleting user profiles.
type UserUseCase struct {
	users       domain.UserRepository
	tokens      domain.DeviceTokenRepository
	credentials domain.CredentialRevoker
}

// NewUserUseCase constructs a UserUseCase with the given ports.
func NewUserUseCase(users domain.UserRepository, tokens domain.DeviceTokenRepository, credentials domain.CredentialRevoker) *UserUseCase {
	return &UserUseCase{users: users, tokens: tokens, credentials: credentials}
}

// Create makes the user with the ID auth-service chose. It is safe to retry: an
// ID already used returns the stored user with created false. Returns
// domain.ErrInvalidUsername, domain.ErrInvalidName, domain.ErrInvalidUserID or
// domain.ErrUsernameTaken.
func (u *UserUseCase) Create(ctx context.Context, cmd domain.CreateUserCommand) (user *domain.User, created bool, err error) {
	if cmd.Username, err = profile.Username(cmd.Username); err != nil {
		return nil, false, err
	}

	if cmd.Name, err = profile.Name(cmd.Name); err != nil {
		return nil, false, err
	}

	return u.users.Create(ctx, cmd)
}

// UsernameAvailable reports whether username can still be taken. Returns
// domain.ErrInvalidUsername if it breaks the rules.
func (u *UserUseCase) UsernameAvailable(ctx context.Context, username string) (bool, error) {
	username, err := profile.Username(username)
	if err != nil {
		return false, err
	}

	taken, err := u.users.UsernameTaken(ctx, username)
	if err != nil {
		return false, err
	}

	return !taken, nil
}

// Get returns the active user with the given ID.
// Returns domain.ErrUserNotFound if the user does not exist or was deleted.
func (u *UserUseCase) Get(ctx context.Context, id string) (*domain.User, error) {
	return u.users.GetByID(ctx, id)
}

// UpdateProfile applies a partial profile update and returns the updated user.
// Returns domain.ErrInvalidName if the update sets an invalid name.
func (u *UserUseCase) UpdateProfile(ctx context.Context, cmd domain.UpdateProfileCommand) (*domain.User, error) {
	if cmd.Name != nil {
		name, err := profile.Name(*cmd.Name)
		if err != nil {
			return nil, err
		}

		cmd.Name = &name
	}

	return u.users.UpdateProfile(ctx, cmd)
}

// Delete removes the account's logins, soft-deletes the user and removes their
// device tokens so they stop receiving push notifications. Logins go first, so
// a passkey can never open a deleted account. Every step is safe to repeat, so
// a delete that failed part way is finished by retrying it. Returns
// domain.ErrUserNotFound for an ID that never existed and
// domain.ErrAuthServiceUnavailable, with nothing deleted, if logins could not be
// revoked.
func (u *UserUseCase) Delete(ctx context.Context, id string) error {
	exists, err := u.users.Exists(ctx, id)
	if err != nil {
		return err
	}

	if !exists {
		return domainerr.New(domain.ErrUserNotFound, id)
	}

	if err := u.credentials.Revoke(ctx, id); err != nil {
		return err
	}

	// Not found here means an earlier attempt got this far.
	if err := u.users.SoftDelete(ctx, id); err != nil && !errors.Is(err, domain.ErrUserNotFound) {
		return err
	}

	return u.tokens.DeleteAllForUser(ctx, id)
}
