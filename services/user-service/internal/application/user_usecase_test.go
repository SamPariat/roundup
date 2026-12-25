package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SamPariat/roundup/services/user-service/internal/domain"
	"github.com/SamPariat/roundup/shared/domainerr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// user_usecase_test.go tests UserUseCase using hand-rolled fakes for the
// UserRepository, DeviceTokenRepository and CredentialRevoker ports. No real
// database or network calls are made.
// device_token_usecase_test.go reuses the same fakes.

type fakeUserRepo struct {
	createFn        func(ctx context.Context, cmd domain.CreateUserCommand) (*domain.User, bool, error)
	getByIDFn       func(ctx context.Context, id string) (*domain.User, error)
	getByUsernameFn func(ctx context.Context, username string) (*domain.User, error)
	usernameTakenFn func(ctx context.Context, username string) (bool, error)
	existsFn        func(ctx context.Context, id string) (bool, error)
	updateProfileFn func(ctx context.Context, cmd domain.UpdateProfileCommand) (*domain.User, error)
	softDeleteFn    func(ctx context.Context, id string) error
}

func (f *fakeUserRepo) Create(ctx context.Context, cmd domain.CreateUserCommand) (*domain.User, bool, error) {
	if f.createFn != nil {
		return f.createFn(ctx, cmd)
	}

	return nil, false, nil
}

func (f *fakeUserRepo) GetByID(ctx context.Context, id string) (*domain.User, error) {
	if f.getByIDFn != nil {
		return f.getByIDFn(ctx, id)
	}

	return nil, nil
}

func (f *fakeUserRepo) GetByUsername(ctx context.Context, username string) (*domain.User, error) {
	if f.getByUsernameFn != nil {
		return f.getByUsernameFn(ctx, username)
	}

	return nil, nil
}

func (f *fakeUserRepo) UsernameTaken(ctx context.Context, username string) (bool, error) {
	if f.usernameTakenFn != nil {
		return f.usernameTakenFn(ctx, username)
	}

	return false, nil
}

func (f *fakeUserRepo) Exists(ctx context.Context, id string) (bool, error) {
	if f.existsFn != nil {
		return f.existsFn(ctx, id)
	}

	return true, nil
}

func (f *fakeUserRepo) UpdateProfile(ctx context.Context, cmd domain.UpdateProfileCommand) (*domain.User, error) {
	if f.updateProfileFn != nil {
		return f.updateProfileFn(ctx, cmd)
	}

	return nil, nil
}

func (f *fakeUserRepo) SoftDelete(ctx context.Context, id string) error {
	if f.softDeleteFn != nil {
		return f.softDeleteFn(ctx, id)
	}

	return nil
}

type fakeDeviceTokenRepo struct {
	upsertFn           func(ctx context.Context, cmd domain.RegisterDeviceTokenCommand) (*domain.DeviceToken, error)
	deleteFn           func(ctx context.Context, cmd domain.RemoveDeviceTokenCommand) error
	deleteAllForUserFn func(ctx context.Context, userID string) error
}

func (f *fakeDeviceTokenRepo) Upsert(ctx context.Context, cmd domain.RegisterDeviceTokenCommand) (*domain.DeviceToken, error) {
	if f.upsertFn != nil {
		return f.upsertFn(ctx, cmd)
	}

	return nil, nil
}

func (f *fakeDeviceTokenRepo) Delete(ctx context.Context, cmd domain.RemoveDeviceTokenCommand) error {
	if f.deleteFn != nil {
		return f.deleteFn(ctx, cmd)
	}

	return nil
}

func (f *fakeDeviceTokenRepo) DeleteAllForUser(ctx context.Context, userID string) error {
	if f.deleteAllForUserFn != nil {
		return f.deleteAllForUserFn(ctx, userID)
	}

	return nil
}

type fakeRevoker struct {
	revokeFn func(ctx context.Context, userID string) error
}

func (f *fakeRevoker) Revoke(ctx context.Context, userID string) error {
	if f.revokeFn != nil {
		return f.revokeFn(ctx, userID)
	}

	return nil
}

const testUsername = "asha_99"

func notFound(_ context.Context, username string) (*domain.User, error) {
	return nil, domainerr.New(domain.ErrUserNotFound, username)
}

func newUserUC(users *fakeUserRepo, tokens *fakeDeviceTokenRepo, revoker *fakeRevoker) *UserUseCase {
	return NewUserUseCase(users, tokens, revoker)
}

func TestCreateNormalizesUsernameAndName(t *testing.T) {
	var got domain.CreateUserCommand

	repo := &fakeUserRepo{
		createFn: func(_ context.Context, cmd domain.CreateUserCommand) (*domain.User, bool, error) {
			got = cmd

			return &domain.User{ID: cmd.ID}, true, nil
		},
	}

	user, created, err := newUserUC(repo, &fakeDeviceTokenRepo{}, &fakeRevoker{}).
		Create(t.Context(), domain.CreateUserCommand{ID: "user-1", Username: " Asha_99 ", Name: "  Asha  "})

	require.NoError(t, err)
	assert.True(t, created)
	assert.Equal(t, "user-1", user.ID)
	assert.Equal(t, domain.CreateUserCommand{ID: "user-1", Username: testUsername, Name: "Asha"}, got)
}

func TestCreateRejectsInvalidProfile(t *testing.T) {
	tests := []struct {
		name     string
		username string
		fullName string
		want     error
	}{
		{name: "BadUsername", username: "a b", fullName: "Asha", want: domain.ErrInvalidUsername},
		{name: "BlankName", username: testUsername, fullName: "  ", want: domain.ErrInvalidName},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &fakeUserRepo{
				createFn: func(context.Context, domain.CreateUserCommand) (*domain.User, bool, error) {
					t.Fatal("repository must not be called for an invalid profile")

					return nil, false, nil
				},
			}

			_, _, err := newUserUC(repo, &fakeDeviceTokenRepo{}, &fakeRevoker{}).
				Create(t.Context(), domain.CreateUserCommand{ID: "user-1", Username: tt.username, Name: tt.fullName})

			assert.ErrorIs(t, err, tt.want)
		})
	}
}

func TestUsernameAvailable(t *testing.T) {
	var asked string

	repo := &fakeUserRepo{
		usernameTakenFn: func(_ context.Context, username string) (bool, error) {
			asked = username

			return username == "taken", nil
		},
	}
	uc := newUserUC(repo, &fakeDeviceTokenRepo{}, &fakeRevoker{})

	free, err := uc.UsernameAvailable(t.Context(), "Asha_99")
	require.NoError(t, err)
	assert.True(t, free)
	assert.Equal(t, testUsername, asked, "the stored form is looked up")

	free, err = uc.UsernameAvailable(t.Context(), "TAKEN")
	require.NoError(t, err)
	assert.False(t, free)

	_, err = uc.UsernameAvailable(t.Context(), "no")
	assert.ErrorIs(t, err, domain.ErrInvalidUsername)
}

func TestUpdateProfileRejectsInvalidName(t *testing.T) {
	uc := newUserUC(&fakeUserRepo{}, &fakeDeviceTokenRepo{}, &fakeRevoker{})

	for _, name := range []string{"   ", strings.Repeat("a", 51)} {
		_, err := uc.UpdateProfile(t.Context(), domain.UpdateProfileCommand{UserID: "user-1", Name: &name})

		assert.ErrorIs(t, err, domain.ErrInvalidName)
	}
}

func TestUpdateProfileTrimsName(t *testing.T) {
	var got domain.UpdateProfileCommand

	repo := &fakeUserRepo{
		updateProfileFn: func(_ context.Context, cmd domain.UpdateProfileCommand) (*domain.User, error) {
			got = cmd

			return &domain.User{ID: cmd.UserID, Name: *cmd.Name}, nil
		},
	}
	uc := newUserUC(repo, &fakeDeviceTokenRepo{}, &fakeRevoker{})
	name := "  Priya  "

	user, err := uc.UpdateProfile(t.Context(), domain.UpdateProfileCommand{UserID: "user-1", Name: &name})

	require.NoError(t, err)
	assert.Equal(t, "Priya", *got.Name)
	assert.Equal(t, "Priya", user.Name)
}

// deletion records the order Delete touches its dependencies in.
type deletion struct {
	calls                              []string
	revokeErr, softDeleteErr, tokenErr error
}

func (d *deletion) run(t *testing.T, exists bool) error {
	t.Helper()

	record := func(call string, err error) error {
		d.calls = append(d.calls, call)

		return err
	}
	users := &fakeUserRepo{
		existsFn:     func(context.Context, string) (bool, error) { return exists, nil },
		softDeleteFn: func(context.Context, string) error { return record("softDelete", d.softDeleteErr) },
	}
	tokens := &fakeDeviceTokenRepo{
		deleteAllForUserFn: func(context.Context, string) error { return record("tokens", d.tokenErr) },
	}
	revoker := &fakeRevoker{
		revokeFn: func(context.Context, string) error { return record("revoke", d.revokeErr) },
	}

	return newUserUC(users, tokens, revoker).Delete(t.Context(), "user-1")
}

func TestDelete(t *testing.T) {
	boom := errors.New("boom")

	tests := []struct {
		name      string
		deletion  deletion
		unknown   bool
		wantErr   error
		wantCalls []string
	}{
		{name: "RevokesBeforeDeleting", wantCalls: []string{"revoke", "softDelete", "tokens"}},
		{name: "UnknownUserIsNotRevoked", unknown: true, wantErr: domain.ErrUserNotFound},
		{
			name:      "NothingIsDeletedIfRevokingFails",
			deletion:  deletion{revokeErr: domain.ErrAuthServiceUnavailable},
			wantErr:   domain.ErrAuthServiceUnavailable,
			wantCalls: []string{"revoke"},
		},
		{
			name:      "SoftDeleteFailureIsReturned",
			deletion:  deletion{softDeleteErr: boom},
			wantErr:   boom,
			wantCalls: []string{"revoke", "softDelete"},
		},
		{
			name:      "TokenFailureIsReturned",
			deletion:  deletion{tokenErr: boom},
			wantErr:   boom,
			wantCalls: []string{"revoke", "softDelete", "tokens"},
		},
		{
			name:      "RetryFinishesAnAlreadyDeletedUser",
			deletion:  deletion{softDeleteErr: domain.ErrUserNotFound},
			wantCalls: []string{"revoke", "softDelete", "tokens"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := tt.deletion

			err := d.run(t, !tt.unknown)

			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.wantCalls, d.calls)
		})
	}
}
