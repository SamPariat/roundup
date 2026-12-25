package persistence

import (
	"context"

	"github.com/SamPariat/roundup/services/user-service/internal/adapters/persistence/db"
	"github.com/SamPariat/roundup/services/user-service/internal/domain"
	"github.com/SamPariat/roundup/shared/domainerr"
	"github.com/SamPariat/roundup/shared/postgres"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresUserRepository implements domain.UserRepository and
// domain.DeviceTokenRepository on top of the sqlc-generated queries.
//
// IDs that are not valid UUIDs cannot exist in the tables, so they map to the
// not-found sentinel for the operation instead of a parse error.
type PostgresUserRepository struct {
	queries *db.Queries
}

// NewPostgresUserRepository constructs a PostgresUserRepository from a pgxpool.
func NewPostgresUserRepository(pool *pgxpool.Pool) *PostgresUserRepository {
	return &PostgresUserRepository{queries: db.New(pool)}
}

// Create inserts the user, or returns the stored one if the ID is already used.
func (r *PostgresUserRepository) Create(ctx context.Context, cmd domain.CreateUserCommand) (*domain.User, bool, error) {
	uid, err := uuid.Parse(cmd.ID)
	if err != nil {
		return nil, false, domainerr.New(domain.ErrInvalidUserID, cmd.ID)
	}

	row, err := r.queries.CreateUser(ctx, db.CreateUserParams{ID: uid, Username: cmd.Username, Name: cmd.Name})
	if err == nil {
		return toDomainUser(row), true, nil
	}

	if !postgres.IsNoRows(err) {
		return nil, false, err
	}

	// Nothing was inserted: either this ID is a retry, or the username is
	// another user's. Rows are never removed, so the one in the way is there.
	row, err = r.queries.GetUserByIDWithDeleted(ctx, uid)
	if err != nil {
		return nil, false, postgres.NoRowsAs(err, domain.ErrUsernameTaken, cmd.Username)
	}

	return toDomainUser(row), false, nil
}

// GetByID returns the active user with the given ID.
func (r *PostgresUserRepository) GetByID(ctx context.Context, id string) (*domain.User, error) {
	uid, err := uuid.Parse(id)
	if err != nil {
		return nil, domainerr.New(domain.ErrUserNotFound, id)
	}

	row, err := r.queries.GetUserByID(ctx, uid)
	if err != nil {
		return nil, postgres.NoRowsAs(err, domain.ErrUserNotFound, id)
	}

	return toDomainUser(row), nil
}

// GetByUsername returns the active user with the given username.
func (r *PostgresUserRepository) GetByUsername(ctx context.Context, username string) (*domain.User, error) {
	row, err := r.queries.GetUserByUsername(ctx, username)
	if err != nil {
		return nil, postgres.NoRowsAs(err, domain.ErrUserNotFound, username)
	}

	return toDomainUser(row), nil
}

// UsernameTaken reports whether any user, deleted ones included, has username.
func (r *PostgresUserRepository) UsernameTaken(ctx context.Context, username string) (bool, error) {
	return r.queries.IsUsernameTaken(ctx, username)
}

// Exists reports whether a user, deleted or not, has this ID.
func (r *PostgresUserRepository) Exists(ctx context.Context, id string) (bool, error) {
	// A non-UUID cannot be in the table.
	uid, parseErr := uuid.Parse(id)
	if parseErr == nil {
		_, err := r.queries.GetUserByIDWithDeleted(ctx, uid)
		if err == nil {
			return true, nil
		}

		if !postgres.IsNoRows(err) {
			return false, err
		}
	}

	return false, nil
}

// UpdateProfile applies the non-nil fields of cmd and returns the updated user.
func (r *PostgresUserRepository) UpdateProfile(ctx context.Context, cmd domain.UpdateProfileCommand) (*domain.User, error) {
	uid, err := uuid.Parse(cmd.UserID)
	if err != nil {
		return nil, domainerr.New(domain.ErrUserNotFound, cmd.UserID)
	}

	row, err := r.queries.UpdateUserProfile(ctx, db.UpdateUserProfileParams{
		ID:        uid,
		Name:      cmd.Name,
		AvatarUrl: cmd.AvatarURL,
	})
	if err != nil {
		return nil, postgres.NoRowsAs(err, domain.ErrUserNotFound, cmd.UserID)
	}

	return toDomainUser(row), nil
}

// SoftDelete marks the user as deleted.
func (r *PostgresUserRepository) SoftDelete(ctx context.Context, id string) error {
	uid, err := uuid.Parse(id)
	if err != nil {
		return domainerr.New(domain.ErrUserNotFound, id)
	}

	affected, err := r.queries.SoftDeleteUser(ctx, uid)
	if err != nil {
		return err
	}

	if affected == 0 {
		return domainerr.New(domain.ErrUserNotFound, id)
	}

	return nil
}

// Upsert registers the token to the user, moving it from any previous owner.
func (r *PostgresUserRepository) Upsert(ctx context.Context, cmd domain.RegisterDeviceTokenCommand) (*domain.DeviceToken, error) {
	uid, err := uuid.Parse(cmd.UserID)
	if err != nil {
		return nil, domainerr.New(domain.ErrUserNotFound, cmd.UserID)
	}

	row, err := r.queries.UpsertDeviceToken(ctx, db.UpsertDeviceTokenParams{
		UserID:   uid,
		Token:    cmd.Token,
		Platform: string(cmd.Platform),
	})
	if err != nil {
		return nil, err
	}

	return &domain.DeviceToken{
		ID:        row.ID,
		UserID:    row.UserID.String(),
		Token:     row.Token,
		Platform:  domain.Platform(row.Platform),
		CreatedAt: row.CreatedAt.Time,
	}, nil
}

// Delete removes the token if the user owns it.
func (r *PostgresUserRepository) Delete(ctx context.Context, cmd domain.RemoveDeviceTokenCommand) error {
	uid, err := uuid.Parse(cmd.UserID)
	if err != nil {
		return domainerr.New(domain.ErrDeviceTokenNotFound, cmd.Token)
	}

	affected, err := r.queries.DeleteDeviceToken(ctx, db.DeleteDeviceTokenParams{
		UserID: uid,
		Token:  cmd.Token,
	})
	if err != nil {
		return err
	}

	if affected == 0 {
		return domainerr.New(domain.ErrDeviceTokenNotFound, cmd.Token)
	}

	return nil
}

// DeleteAllForUser removes every token registered to the user. An invalid
// user ID owns no tokens, so it is a no-op rather than an error.
func (r *PostgresUserRepository) DeleteAllForUser(ctx context.Context, userID string) error {
	if uid, err := uuid.Parse(userID); err == nil {
		return r.queries.DeleteDeviceTokensForUser(ctx, uid)
	}

	return nil
}

// toDomainUser maps a sqlc row to a domain.User, turning a NULL avatar into an empty string.
func toDomainUser(row db.User) *domain.User {
	user := &domain.User{
		ID:        row.ID.String(),
		Username:  row.Username,
		Name:      row.Name,
		CreatedAt: row.CreatedAt.Time,
		UpdatedAt: row.UpdatedAt.Time,
	}
	if row.AvatarUrl != nil {
		user.AvatarURL = *row.AvatarUrl
	}

	return user
}
