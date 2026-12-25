package persistence

import (
	"context"
	"fmt"
	"time"

	"github.com/SamPariat/roundup/services/auth-service/internal/adapters/persistence/db"
	"github.com/SamPariat/roundup/services/auth-service/internal/domain"
	"github.com/SamPariat/roundup/shared/domainerr"
	"github.com/SamPariat/roundup/shared/postgres"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresSessionRepository implements domain.SessionRepository on top of the
// sqlc-generated queries. Rotating a token touches both tables, so it runs in
// one transaction. Sessions are started by PostgresAccountRepository.
type PostgresSessionRepository struct {
	pool    *pgxpool.Pool
	queries *db.Queries
}

// NewPostgresSessionRepository constructs a PostgresSessionRepository from a pgxpool.
func NewPostgresSessionRepository(pool *pgxpool.Pool) *PostgresSessionRepository {
	return &PostgresSessionRepository{pool: pool, queries: db.New(pool)}
}

// FindRefreshToken returns the token with this hash, or ErrInvalidRefreshToken.
func (r *PostgresSessionRepository) FindRefreshToken(ctx context.Context, tokenHash []byte) (*domain.StoredRefreshToken, error) {
	row, err := r.queries.GetRefreshToken(ctx, tokenHash)
	if err != nil {
		return nil, postgres.NoRowsAs(err, domain.ErrInvalidRefreshToken, "unknown token")
	}

	return &domain.StoredRefreshToken{
		ID:               row.ID,
		SessionID:        row.SessionID.String(),
		UserID:           row.UserID.String(),
		ExpiresAt:        row.ExpiresAt.Time,
		SessionCreatedAt: row.SessionCreatedAt.Time,
		UsedAt:           timePtr(row.UsedAt),
		SessionRevoked:   row.RevokedAt.Valid,
	}, nil
}

// Rotate marks oldID used and adds a new token to the session, atomically.
// The session's expired tokens are deleted in the same transaction, so the
// table does not grow forever.
// A repeated or concurrent refresh brings the same new token and changes
// nothing: oldID keeps the time of its first use.
func (r *PostgresSessionRepository) Rotate(ctx context.Context, oldID int64, sessionID string, newHash []byte, expiresAt time.Time) error {
	sid, err := uuid.Parse(sessionID)
	if err != nil {
		return domainerr.New(domain.ErrInvalidRefreshToken, "invalid session ID")
	}

	return postgres.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		q := r.queries.WithTx(tx)

		if err := q.LockSession(ctx, sid); err != nil {
			return err
		}

		if err := q.MarkRefreshTokenUsed(ctx, oldID); err != nil {
			return err
		}

		if err := q.DeleteExpiredRefreshTokens(ctx, sid); err != nil {
			return err
		}

		return q.CreateRefreshToken(ctx, db.CreateRefreshTokenParams{SessionID: sid, TokenHash: newHash, ExpiresAt: postgres.Timestamptz(expiresAt)})
	})
}

// Revoke ends the session. Revoking an already-revoked session is a no-op.
func (r *PostgresSessionRepository) Revoke(ctx context.Context, sessionID string) error {
	sid, err := uuid.Parse(sessionID)
	if err != nil {
		return domainerr.New(domain.ErrInvalidRefreshToken, "invalid session ID")
	}

	return r.queries.RevokeSession(ctx, sid)
}

// RevokeAll ends every session of userID and deletes their challenges, taking
// its turn on the account like the PostgresAccountRepository transactions. A user
// without an account has nothing to lock, which is not an error.
func (r *PostgresSessionRepository) RevokeAll(ctx context.Context, userID string) error {
	uid, err := uuid.Parse(userID)
	if err != nil {
		return fmt.Errorf("revoke sessions: invalid user ID %q: %w", userID, err)
	}

	return postgres.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		q := r.queries.WithTx(tx)

		if _, err := q.LockAccount(ctx, uid); err != nil && !postgres.IsNoRows(err) {
			return err
		}

		if err := q.DeleteUserChallenges(ctx, pgtype.UUID{Bytes: uid, Valid: true}); err != nil {
			return err
		}

		return q.RevokeUserSessions(ctx, uid)
	})
}

// createSession starts a session for userID with its first refresh token. q
// must be bound to the transaction that stores what proved who the user is.
func createSession(ctx context.Context, q *db.Queries, userID uuid.UUID, session domain.NewSession) error {
	sessionID, err := q.CreateSession(ctx, userID)
	if err != nil {
		return err
	}

	return q.CreateRefreshToken(ctx, db.CreateRefreshTokenParams{
		SessionID: sessionID,
		TokenHash: session.TokenHash,
		ExpiresAt: postgres.Timestamptz(session.ExpiresAt),
	})
}
