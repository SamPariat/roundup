package persistence

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/SamPariat/roundup/services/auth-service/internal/adapters/persistence/db"
	"github.com/SamPariat/roundup/services/auth-service/internal/domain"
	"github.com/SamPariat/roundup/shared/domainerr"
	"github.com/SamPariat/roundup/shared/postgres"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresChallengeRepository implements domain.ChallengeRepository on top of
// the sqlc-generated queries.
type PostgresChallengeRepository struct {
	queries *db.Queries
}

// NewPostgresChallengeRepository constructs a PostgresChallengeRepository from a pgxpool.
func NewPostgresChallengeRepository(pool *pgxpool.Pool) *PostgresChallengeRepository {
	return &PostgresChallengeRepository{queries: db.New(pool)}
}

// Create stores a challenge and deletes expired ones.
func (r *PostgresChallengeRepository) Create(ctx context.Context, tokenHash []byte, challenge domain.Challenge) error {
	return createChallenge(ctx, r.queries, tokenHash, challenge)
}

// Find returns the challenge with this hash, or ErrInvalidChallenge.
func (r *PostgresChallengeRepository) Find(ctx context.Context, tokenHash []byte) (*domain.Challenge, error) {
	row, err := r.queries.GetChallenge(ctx, tokenHash)
	if err != nil {
		return nil, postgres.NoRowsAs(err, domain.ErrInvalidChallenge, "unknown or used")
	}

	challenge := &domain.Challenge{Kind: domain.ChallengeKind(row.Kind), ExpiresAt: row.ExpiresAt.Time}
	if row.UserID.Valid {
		challenge.UserID = uuid.UUID(row.UserID.Bytes).String()
	}

	if err := json.Unmarshal(row.Data, &challenge.Data); err != nil {
		return nil, fmt.Errorf("decode challenge data: %w", err)
	}

	return challenge, nil
}

// createChallenge stores a challenge, clearing expired ones on the way, so the
// table needs no cron job.
func createChallenge(ctx context.Context, q *db.Queries, tokenHash []byte, challenge domain.Challenge) error {
	var userID pgtype.UUID

	if challenge.UserID != "" {
		uid, err := uuid.Parse(challenge.UserID)
		if err != nil {
			return domainerr.New(domain.ErrInvalidChallenge, "invalid user ID")
		}

		userID = pgtype.UUID{Bytes: uid, Valid: true}
	}

	data, err := json.Marshal(challenge.Data)
	if err != nil {
		return fmt.Errorf("encode challenge data: %w", err)
	}

	if err := q.DeleteExpiredChallenges(ctx); err != nil {
		return err
	}

	return q.CreateChallenge(ctx, db.CreateChallengeParams{
		TokenHash: tokenHash,
		Kind:      string(challenge.Kind),
		UserID:    userID,
		Data:      data,
		ExpiresAt: postgres.Timestamptz(challenge.ExpiresAt),
	})
}

// useChallenge deletes a challenge, which is what makes it single-use: of two
// concurrent transactions, the second finds no row and gets ErrInvalidChallenge.
func useChallenge(ctx context.Context, q *db.Queries, tokenHash []byte, kind domain.ChallengeKind) error {
	affected, err := q.UseChallenge(ctx, db.UseChallengeParams{TokenHash: tokenHash, Kind: string(kind)})
	if err != nil {
		return err
	}

	if affected == 0 {
		return domainerr.New(domain.ErrInvalidChallenge, "already used")
	}

	return nil
}
