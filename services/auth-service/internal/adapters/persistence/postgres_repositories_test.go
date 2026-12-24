package persistence

import (
	"crypto/sha256"
	"fmt"
	"testing"
	"time"

	"github.com/SamPariat/roundup/services/auth-service/internal/domain"
	"github.com/SamPariat/roundup/shared/postgres/postgrestest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// postgres_repositories_test.go runs both repositories against a real,
// freshly migrated Postgres database. Tests are skipped unless
// TEST_POSTGRES_DSN is set (see shared/postgres/postgrestest).

const (
	migrationsDir = "../../../db/migrations"
	phone         = "+919876543210"
	userID        = "7dc92d84-1950-43d6-b676-debacf84d830"
)

func hash(s string) []byte {
	sum := sha256.Sum256([]byte(s))

	return sum[:]
}

// --- OTP codes ---

func TestOTPCountSinceAndLatest(t *testing.T) {
	ctx := t.Context()
	repo := NewPostgresOTPRepository(postgrestest.New(t, migrationsDir))
	before := time.Now().Add(-time.Second)

	require.NoError(t, repo.Create(ctx, phone, hash("111111"), time.Now().Add(5*time.Minute)))
	require.NoError(t, repo.Create(ctx, phone, hash("222222"), time.Now().Add(5*time.Minute)))
	require.NoError(t, repo.Create(ctx, "+919800000002", hash("333333"), time.Now().Add(5*time.Minute)))

	n, err := repo.CountSince(ctx, phone, before)
	require.NoError(t, err)
	assert.Equal(t, 2, n, "counts only this phone's codes")

	n, err = repo.CountSince(ctx, phone, time.Now().Add(time.Minute))
	require.NoError(t, err)
	assert.Zero(t, n, "codes before the window are not counted")

	latest, err := repo.Latest(ctx, phone)
	require.NoError(t, err)
	assert.Equal(t, hash("222222"), latest.CodeHash, "the newest code wins")
	assert.Nil(t, latest.ConsumedAt)
}

func TestOTPLatestNeverRequested(t *testing.T) {
	repo := NewPostgresOTPRepository(postgrestest.New(t, migrationsDir))

	_, err := repo.Latest(t.Context(), phone)

	assert.ErrorIs(t, err, domain.ErrInvalidCode)
}

func TestOTPAttemptsAndConsumeOnce(t *testing.T) {
	ctx := t.Context()
	repo := NewPostgresOTPRepository(postgrestest.New(t, migrationsDir))
	require.NoError(t, repo.Create(ctx, phone, hash("111111"), time.Now().Add(5*time.Minute)))
	code, err := repo.Latest(ctx, phone)
	require.NoError(t, err)

	require.NoError(t, repo.IncrementAttempts(ctx, code.ID))
	require.NoError(t, repo.IncrementAttempts(ctx, code.ID))
	require.NoError(t, repo.Consume(ctx, code.ID))

	code, err = repo.Latest(ctx, phone)
	require.NoError(t, err)
	assert.Equal(t, 2, code.Attempts)
	assert.NotNil(t, code.ConsumedAt)

	assert.ErrorIs(t, repo.Consume(ctx, code.ID), domain.ErrInvalidCode, "a code can be consumed once")
}

// --- sessions and refresh tokens ---

func TestSessionCreateAndFind(t *testing.T) {
	ctx := t.Context()
	repo := NewPostgresSessionRepository(postgrestest.New(t, migrationsDir))
	expires := time.Now().Add(time.Hour).Truncate(time.Microsecond)

	sessionID, err := repo.Create(ctx, userID, hash("refresh-1"), expires)
	require.NoError(t, err)

	stored, err := repo.FindRefreshToken(ctx, hash("refresh-1"))
	require.NoError(t, err)
	assert.Equal(t, sessionID, stored.SessionID)
	assert.Equal(t, userID, stored.UserID)
	assert.True(t, expires.Equal(stored.ExpiresAt))
	assert.WithinDuration(t, time.Now(), stored.SessionCreatedAt, time.Minute)
	assert.Nil(t, stored.UsedAt)
	assert.False(t, stored.SessionRevoked)

	_, err = repo.FindRefreshToken(ctx, hash("unknown"))
	assert.ErrorIs(t, err, domain.ErrInvalidRefreshToken)
}

func TestSessionRotateAgainChangesNothing(t *testing.T) {
	ctx := t.Context()
	repo := NewPostgresSessionRepository(postgrestest.New(t, migrationsDir))
	sessionID, err := repo.Create(ctx, userID, hash("old"), time.Now().Add(time.Hour))
	require.NoError(t, err)

	rotate := func() (old, next *domain.StoredRefreshToken) {
		t.Helper()

		old, err := repo.FindRefreshToken(ctx, hash("old"))
		require.NoError(t, err)
		require.NoError(t, repo.Rotate(ctx, old.ID, sessionID, hash("next"), time.Now().Add(time.Hour)))

		old, err = repo.FindRefreshToken(ctx, hash("old"))
		require.NoError(t, err)
		next, err = repo.FindRefreshToken(ctx, hash("next"))
		require.NoError(t, err)

		return old, next
	}

	old, next := rotate()
	require.NotNil(t, old.UsedAt)
	assert.Nil(t, next.UsedAt)
	assert.Equal(t, sessionID, next.SessionID, "rotation stays on the same session")

	oldAgain, nextAgain := rotate()
	assert.Equal(t, old, oldAgain, "a repeat must not extend the reuse window")
	assert.Equal(t, next, nextAgain, "a repeat must not replace the new token")
}

func TestSessionRevoke(t *testing.T) {
	ctx := t.Context()
	repo := NewPostgresSessionRepository(postgrestest.New(t, migrationsDir))
	sessionID, err := repo.Create(ctx, userID, hash("refresh-1"), time.Now().Add(time.Hour))
	require.NoError(t, err)

	require.NoError(t, repo.Revoke(ctx, sessionID))
	require.NoError(t, repo.Revoke(ctx, sessionID), "revoking twice is a no-op")

	stored, err := repo.FindRefreshToken(ctx, hash("refresh-1"))
	require.NoError(t, err)
	assert.True(t, stored.SessionRevoked)
}

func TestSessionRotateDeletesOnlyItsExpiredTokens(t *testing.T) {
	ctx := t.Context()
	repo := NewPostgresSessionRepository(postgrestest.New(t, migrationsDir))
	later, earlier := time.Now().Add(time.Hour), time.Now().Add(-time.Hour)
	sessionID, err := repo.Create(ctx, userID, hash("used"), later)
	require.NoError(t, err)
	_, err = repo.Create(ctx, userID, hash("other-session-expired"), earlier)
	require.NoError(t, err)

	rotate := func(from, to string, expiresAt time.Time) {
		t.Helper()

		stored, err := repo.FindRefreshToken(ctx, hash(from))
		require.NoError(t, err)
		require.NoError(t, repo.Rotate(ctx, stored.ID, sessionID, hash(to), expiresAt))
	}

	rotate("used", "expired", earlier)
	rotate("expired", "current", later)

	_, err = repo.FindRefreshToken(ctx, hash("expired"))
	require.ErrorIs(t, err, domain.ErrInvalidRefreshToken, "the expired token is deleted")

	for _, kept := range []string{"used", "current", "other-session-expired"} {
		_, err = repo.FindRefreshToken(ctx, hash(kept))
		require.NoError(t, err, kept)
	}
}

func TestSessionRevokeAll(t *testing.T) {
	const otherUserID = "0f0c4a52-4a57-4c0e-9d0f-2f1f6a1c9b11"

	ctx := t.Context()
	repo := NewPostgresSessionRepository(postgrestest.New(t, migrationsDir))

	for token, owner := range map[string]string{"first": userID, "second": userID, "other": otherUserID} {
		_, err := repo.Create(ctx, owner, hash(token), time.Now().Add(time.Hour))
		require.NoError(t, err)
	}

	require.NoError(t, repo.RevokeAll(ctx, userID))
	require.NoError(t, repo.RevokeAll(ctx, userID), "revoking twice is a no-op")

	for token, revoked := range map[string]bool{"first": true, "second": true, "other": false} {
		stored, err := repo.FindRefreshToken(ctx, hash(token))
		require.NoError(t, err)
		assert.Equal(t, revoked, stored.SessionRevoked, token)
	}
}

// Half the callers repeat the previous token while the others already use the
// one it led to, and all of them delete the session's expired tokens. Without
// a common lock order, Postgres ends some of them as deadlocked.
func TestSessionConcurrentRotationsAllSucceed(t *testing.T) {
	const (
		rounds  = 10
		callers = 16
		expired = 200
	)

	ctx := t.Context()
	pool := postgrestest.New(t, migrationsDir)
	repo := NewPostgresSessionRepository(pool)
	later := time.Now().Add(time.Hour)
	token := func(n int) []byte { return hash(fmt.Sprintf("token-%d", n)) }

	sessionID, err := repo.Create(ctx, userID, token(0), later)
	require.NoError(t, err)

	rotate := func(n int) error {
		old, err := repo.FindRefreshToken(ctx, token(n))
		if err != nil {
			return err
		}

		return repo.Rotate(ctx, old.ID, sessionID, token(n+1), later)
	}
	require.NoError(t, rotate(0))

	for round := range rounds {
		_, err := pool.Exec(ctx, `INSERT INTO refresh_tokens (session_id, token_hash, expires_at)
			SELECT $1, sha256(($2 || n)::bytea), NOW() - INTERVAL '1 hour' FROM generate_series(1, $3::int) n`,
			sessionID, fmt.Sprintf("expired-%d-", round), expired)
		require.NoError(t, err)

		start := make(chan struct{})
		results := make(chan error, callers)

		for i := range callers {
			go func() {
				<-start

				results <- rotate(round + i%2)
			}()
		}

		close(start)

		for range callers {
			require.NoError(t, <-results)
		}
	}
}

// A refresh that already passed its checks can still rotate after a logout
// everywhere; the token it writes must belong to the ended session.
func TestSessionRotationAfterRevokeAllStaysRevoked(t *testing.T) {
	ctx := t.Context()
	repo := NewPostgresSessionRepository(postgrestest.New(t, migrationsDir))
	sessionID, err := repo.Create(ctx, userID, hash("first"), time.Now().Add(time.Hour))
	require.NoError(t, err)
	first, err := repo.FindRefreshToken(ctx, hash("first"))
	require.NoError(t, err)

	require.NoError(t, repo.RevokeAll(ctx, userID))
	require.NoError(t, repo.Rotate(ctx, first.ID, sessionID, hash("next"), time.Now().Add(time.Hour)))

	next, err := repo.FindRefreshToken(ctx, hash("next"))
	require.NoError(t, err)
	assert.True(t, next.SessionRevoked)
}
