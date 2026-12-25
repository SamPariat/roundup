package persistence

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/SamPariat/roundup/services/user-service/internal/domain"
	"github.com/SamPariat/roundup/shared/postgres/postgrestest"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// postgres_user_repository_test.go runs the repository against a real,
// freshly migrated Postgres database. Tests are skipped unless
// TEST_POSTGRES_DSN is set (see shared/postgres/postgrestest).

const migrationsDir = "../../../db/migrations"

func newRepo(t *testing.T) *PostgresUserRepository {
	t.Helper()

	return NewPostgresUserRepository(postgrestest.New(t, migrationsDir))
}

// newUser returns a create command with a fresh ID.
func newUser(username string) domain.CreateUserCommand {
	return domain.CreateUserCommand{ID: uuid.NewString(), Username: username, Name: "Asha"}
}

func mustCreateUser(t *testing.T, repo *PostgresUserRepository, username string) *domain.User {
	t.Helper()

	user, created, err := repo.Create(t.Context(), newUser(username))
	require.NoError(t, err)
	require.True(t, created)

	return user
}

// --- users ---

func TestCreateAndGetUser(t *testing.T) {
	ctx := t.Context()
	repo := newRepo(t)
	cmd := newUser("asha")

	created, isNew, err := repo.Create(ctx, cmd)
	require.NoError(t, err)
	assert.True(t, isNew)
	assert.Equal(t, cmd.ID, created.ID)
	assert.Equal(t, "asha", created.Username)
	assert.Equal(t, "Asha", created.Name)

	byID, err := repo.GetByID(ctx, created.ID)
	require.NoError(t, err)
	assert.Equal(t, created, byID)

	byUsername, err := repo.GetByUsername(ctx, "asha")
	require.NoError(t, err)
	assert.Equal(t, created, byUsername)
}

func TestCreateTakenUsernameReturnsErrUsernameTaken(t *testing.T) {
	repo := newRepo(t)
	mustCreateUser(t, repo, "asha")

	_, _, err := repo.Create(t.Context(), newUser("asha"))

	assert.ErrorIs(t, err, domain.ErrUsernameTaken)
}

func TestCreateRejectsInvalidID(t *testing.T) {
	cmd := newUser("asha")
	cmd.ID = "not-a-uuid"

	_, _, err := newRepo(t).Create(t.Context(), cmd)

	assert.ErrorIs(t, err, domain.ErrInvalidUserID)
}

func TestCreateRetryByIDReturnsStoredUser(t *testing.T) {
	repo := newRepo(t)
	first := mustCreateUser(t, repo, "asha")
	mustCreateUser(t, repo, "rohan")

	// Neither a free nor a taken username changes what a retry returns.
	for _, username := range []string{"asha", "other", "rohan"} {
		again, created, err := repo.Create(t.Context(), domain.CreateUserCommand{ID: first.ID, Username: username, Name: "Changed"})

		require.NoError(t, err, username)
		assert.False(t, created)
		assert.Equal(t, first, again)
	}
}

func TestCreateRetryDoesNotReviveDeletedUser(t *testing.T) {
	ctx := t.Context()
	repo := newRepo(t)
	user := mustCreateUser(t, repo, "asha")
	require.NoError(t, repo.SoftDelete(ctx, user.ID))

	again, created, err := repo.Create(ctx, domain.CreateUserCommand{ID: user.ID, Username: "asha", Name: "Asha"})

	require.NoError(t, err)
	assert.False(t, created)
	assert.Equal(t, user.ID, again.ID)
	_, err = repo.GetByID(ctx, user.ID)
	assert.ErrorIs(t, err, domain.ErrUserNotFound, "still deleted")
}

type createResult struct {
	created bool
	err     error
}

// createTogether runs every command at once and returns what each got.
func createTogether(t *testing.T, repo *PostgresUserRepository, cmds []domain.CreateUserCommand) []createResult {
	t.Helper()

	results := make([]createResult, len(cmds))
	start := make(chan struct{})

	var wg sync.WaitGroup

	for i, cmd := range cmds {
		wg.Go(func() {
			<-start

			_, created, err := repo.Create(t.Context(), cmd)
			results[i] = createResult{created: created, err: err}
		})
	}

	close(start)
	wg.Wait()

	return results
}

const (
	racers = 8
	rounds = 10
)

func TestConcurrentCreatesOfOneUsername(t *testing.T) {
	repo := newRepo(t)

	for round := range rounds {
		cmds := make([]domain.CreateUserCommand, racers)
		for i := range cmds {
			cmds[i] = newUser(fmt.Sprintf("asha_%d", round))
		}

		winners := 0

		for _, r := range createTogether(t, repo, cmds) {
			if r.err == nil {
				assert.True(t, r.created)

				winners++

				continue
			}

			require.ErrorIs(t, r.err, domain.ErrUsernameTaken)
		}

		assert.Equal(t, 1, winners)
	}
}

func TestConcurrentCreatesOfOneID(t *testing.T) {
	repo := newRepo(t)

	for round := range rounds {
		cmd := newUser(fmt.Sprintf("asha_%d", round))
		cmds := make([]domain.CreateUserCommand, racers)

		for i := range cmds {
			cmds[i] = cmd
		}

		winners := 0

		for _, r := range createTogether(t, repo, cmds) {
			require.NoError(t, r.err)

			if r.created {
				winners++
			}
		}

		assert.Equal(t, 1, winners)
	}
}

func TestDeletedUsernameStaysTaken(t *testing.T) {
	ctx := t.Context()
	repo := newRepo(t)

	taken, err := repo.UsernameTaken(ctx, "asha")
	require.NoError(t, err)
	assert.False(t, taken)

	user := mustCreateUser(t, repo, "asha")
	require.NoError(t, repo.SoftDelete(ctx, user.ID))

	taken, err = repo.UsernameTaken(ctx, "asha")
	require.NoError(t, err)
	assert.True(t, taken)

	_, _, err = repo.Create(ctx, newUser("asha"))
	assert.ErrorIs(t, err, domain.ErrUsernameTaken)
}

func TestExistsCountsDeletedUsers(t *testing.T) {
	ctx := t.Context()
	repo := newRepo(t)
	user := mustCreateUser(t, repo, "asha")
	require.NoError(t, repo.SoftDelete(ctx, user.ID))

	for id, want := range map[string]bool{user.ID: true, uuid.NewString(): false, "not-a-uuid": false} {
		got, err := repo.Exists(ctx, id)

		require.NoError(t, err, id)
		assert.Equal(t, want, got, id)
	}
}

func TestGetByIDNotFound(t *testing.T) {
	repo := newRepo(t)

	for _, id := range []string{"00000000-0000-0000-0000-000000000000", "not-a-uuid"} {
		_, err := repo.GetByID(t.Context(), id)
		assert.ErrorIs(t, err, domain.ErrUserNotFound, id)
	}
}

func TestUpdateProfileOnlyChangesNonNilFields(t *testing.T) {
	ctx := t.Context()
	repo := newRepo(t)
	user := mustCreateUser(t, repo, "asha")

	name, avatar := "Sam", "https://cdn.example/a.png"
	_, err := repo.UpdateProfile(ctx, domain.UpdateProfileCommand{UserID: user.ID, Name: &name, AvatarURL: &avatar})
	require.NoError(t, err)

	newName := "Sam"
	updated, err := repo.UpdateProfile(ctx, domain.UpdateProfileCommand{UserID: user.ID, Name: &newName})
	require.NoError(t, err)
	assert.Equal(t, "Sam", updated.Name)
	assert.Equal(t, avatar, updated.AvatarURL, "nil AvatarURL must leave it unchanged")
	assert.True(t, updated.UpdatedAt.After(user.UpdatedAt))

	empty := ""
	updated, err = repo.UpdateProfile(ctx, domain.UpdateProfileCommand{UserID: user.ID, AvatarURL: &empty})
	require.NoError(t, err)
	assert.Empty(t, updated.AvatarURL, "empty string clears the avatar")
}

func TestSoftDeleteHidesUser(t *testing.T) {
	ctx := t.Context()
	repo := newRepo(t)
	user := mustCreateUser(t, repo, "asha")

	require.NoError(t, repo.SoftDelete(ctx, user.ID))

	_, err := repo.GetByID(ctx, user.ID)
	require.ErrorIs(t, err, domain.ErrUserNotFound)
	_, err = repo.GetByUsername(ctx, user.Username)
	require.ErrorIs(t, err, domain.ErrUserNotFound)
	assert.ErrorIs(t, repo.SoftDelete(ctx, user.ID), domain.ErrUserNotFound, "deleting twice")
}

// --- device tokens ---

func TestUpsertMovesTokenToNewOwnerAndKeepsCreatedAt(t *testing.T) {
	ctx := t.Context()
	repo := newRepo(t)
	alice := mustCreateUser(t, repo, "alice")
	bob := mustCreateUser(t, repo, "bob")

	first, err := repo.Upsert(ctx, domain.RegisterDeviceTokenCommand{UserID: alice.ID, Token: "tok-1", Platform: domain.PlatformIOS})
	require.NoError(t, err)

	time.Sleep(10 * time.Millisecond) // make a changed created_at detectable

	moved, err := repo.Upsert(ctx, domain.RegisterDeviceTokenCommand{UserID: bob.ID, Token: "tok-1", Platform: domain.PlatformAndroid})
	require.NoError(t, err)

	assert.Equal(t, first.ID, moved.ID, "same token is updated in place, not duplicated")
	assert.Equal(t, bob.ID, moved.UserID)
	assert.Equal(t, domain.PlatformAndroid, moved.Platform)
	assert.True(t, first.CreatedAt.Equal(moved.CreatedAt), "re-registering keeps the original created_at")

	assert.ErrorIs(t, repo.Delete(ctx, domain.RemoveDeviceTokenCommand{UserID: alice.ID, Token: "tok-1"}),
		domain.ErrDeviceTokenNotFound, "previous owner no longer owns the token")
}

func TestUpsertRejectsUnknownPlatform(t *testing.T) {
	// The use case validates platforms first; the CHECK constraint is the backstop.
	repo := newRepo(t)
	user := mustCreateUser(t, repo, "asha")

	_, err := repo.Upsert(t.Context(), domain.RegisterDeviceTokenCommand{UserID: user.ID, Token: "tok-1", Platform: "ios"})

	assert.Error(t, err)
}

func TestDeleteTokenRequiresOwner(t *testing.T) {
	ctx := t.Context()
	repo := newRepo(t)
	owner := mustCreateUser(t, repo, "alice")
	other := mustCreateUser(t, repo, "bob")
	_, err := repo.Upsert(ctx, domain.RegisterDeviceTokenCommand{UserID: owner.ID, Token: "tok-1", Platform: domain.PlatformIOS})
	require.NoError(t, err)

	require.ErrorIs(t, repo.Delete(ctx, domain.RemoveDeviceTokenCommand{UserID: other.ID, Token: "tok-1"}), domain.ErrDeviceTokenNotFound)
	require.NoError(t, repo.Delete(ctx, domain.RemoveDeviceTokenCommand{UserID: owner.ID, Token: "tok-1"}))
	assert.ErrorIs(t, repo.Delete(ctx, domain.RemoveDeviceTokenCommand{UserID: owner.ID, Token: "tok-1"}), domain.ErrDeviceTokenNotFound, "already deleted")
}

func TestDeleteAllForUserOnlyRemovesThatUsersTokens(t *testing.T) {
	ctx := t.Context()
	repo := newRepo(t)
	alice := mustCreateUser(t, repo, "alice")

	bob := mustCreateUser(t, repo, "bob")
	for _, cmd := range []domain.RegisterDeviceTokenCommand{
		{UserID: alice.ID, Token: "alice-ios", Platform: domain.PlatformIOS},
		{UserID: alice.ID, Token: "alice-android", Platform: domain.PlatformAndroid},
		{UserID: bob.ID, Token: "bob-ios", Platform: domain.PlatformIOS},
	} {
		_, err := repo.Upsert(ctx, cmd)
		require.NoError(t, err)
	}

	require.NoError(t, repo.DeleteAllForUser(ctx, alice.ID))

	require.ErrorIs(t, repo.Delete(ctx, domain.RemoveDeviceTokenCommand{UserID: alice.ID, Token: "alice-ios"}), domain.ErrDeviceTokenNotFound)
	assert.NoError(t, repo.Delete(ctx, domain.RemoveDeviceTokenCommand{UserID: bob.ID, Token: "bob-ios"}), "bob's token survives")
	assert.NoError(t, repo.DeleteAllForUser(ctx, "not-a-uuid"), "invalid ID is a no-op")
}
