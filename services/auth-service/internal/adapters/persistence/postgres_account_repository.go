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

// PostgresAccountRepository implements domain.AccountRepository on top of the
// sqlc-generated queries.
//
// An account is its recovery_codes row. Transactions on an existing account
// lock that row first, so they take turns: whatever a login or add does either
// commits before a recovery or revoke, which then removes it, or runs after
// and finds its passkey, token or account gone.
type PostgresAccountRepository struct {
	pool    *pgxpool.Pool
	queries *db.Queries
}

// NewPostgresAccountRepository constructs a PostgresAccountRepository from a pgxpool.
func NewPostgresAccountRepository(pool *pgxpool.Pool) *PostgresAccountRepository {
	return &PostgresAccountRepository{pool: pool, queries: db.New(pool)}
}

// Passkeys returns userID's passkeys, oldest first.
func (r *PostgresAccountRepository) Passkeys(ctx context.Context, userID string) ([]domain.Passkey, error) {
	uid, err := parseUserID(userID)
	if err != nil {
		return nil, err
	}

	rows, err := r.queries.ListPasskeys(ctx, uid)
	if err != nil {
		return nil, err
	}

	passkeys := make([]domain.Passkey, len(rows))
	for i, row := range rows {
		passkeys[i] = toPasskey(row)
	}

	return passkeys, nil
}

// UserByRecoveryCode returns whose code has this hash.
func (r *PostgresAccountRepository) UserByRecoveryCode(ctx context.Context, codeHash []byte) (string, error) {
	uid, err := r.queries.GetRecoveryCodeUser(ctx, codeHash)
	if err != nil {
		return "", postgres.NoRowsAs(err, domain.ErrInvalidRecoveryCode, "unknown code")
	}

	return uid.String(), nil
}

// CreateAccount stores a new account. There is nothing to lock yet; using up
// the signup challenge is what lets only one of two finishes through.
func (r *PostgresAccountRepository) CreateAccount(ctx context.Context, account domain.NewAccount) error {
	return r.inAccountTx(ctx, account.UserID, func(q *db.Queries, uid uuid.UUID) error {
		if err := useChallenge(ctx, q, account.ChallengeHash, domain.ChallengeSignup); err != nil {
			return err
		}

		if _, err := createPasskey(ctx, q, uid, account.Credential); err != nil {
			return err
		}

		if err := q.CreateRecoveryCode(ctx, db.CreateRecoveryCodeParams{UserID: uid, CodeHash: account.CodeHash}); err != nil {
			return err
		}

		return createSession(ctx, q, uid, account.Session)
	})
}

// Login records a verified login. The passkey was checked before the account
// was locked, so it may have been removed since: then nothing is updated and
// no session starts.
func (r *PostgresAccountRepository) Login(ctx context.Context, login domain.Login) error {
	return r.inAccountTx(ctx, login.UserID, func(q *db.Queries, uid uuid.UUID) error {
		if err := lockAccount(ctx, q, uid, domain.ErrInvalidPasskey); err != nil {
			return err
		}

		if err := useChallenge(ctx, q, login.ChallengeHash, domain.ChallengeLogin); err != nil {
			return err
		}

		affected, err := q.UsePasskey(ctx, db.UsePasskeyParams{CredentialID: login.Credential.ID, UserID: uid, Credential: login.Credential.Data})
		if err != nil {
			return err
		}

		if affected == 0 {
			return domain.ErrInvalidPasskey
		}

		if err := createSession(ctx, q, uid, login.Session); err != nil {
			return err
		}

		return createChallenge(ctx, q, login.AddTokenHash, login.AddToken)
	})
}

// AddPasskey stores another passkey. A recovery or revoke since the ceremony
// began has deleted both the challenge and the token.
func (r *PostgresAccountRepository) AddPasskey(ctx context.Context, addition domain.PasskeyAddition) (*domain.Passkey, error) {
	var passkey domain.Passkey

	err := r.inAccountTx(ctx, addition.UserID, func(q *db.Queries, uid uuid.UUID) error {
		if err := lockAccount(ctx, q, uid, domain.ErrInvalidChallenge); err != nil {
			return err
		}

		if err := useChallenge(ctx, q, addition.ChallengeHash, domain.ChallengeAdd); err != nil {
			return err
		}

		if err := useChallenge(ctx, q, addition.AddTokenHash, domain.ChallengeAddToken); err != nil {
			return err
		}

		row, err := createPasskey(ctx, q, uid, addition.Credential)
		passkey = toPasskey(row)

		return err
	})
	if err != nil {
		return nil, err
	}

	return &passkey, nil
}

// RemovePasskey deletes one of several passkeys. The account lock keeps two
// removals from each seeing the other's passkey as the one that is left.
func (r *PostgresAccountRepository) RemovePasskey(ctx context.Context, userID, passkeyID string, addTokenHash []byte) error {
	id, err := uuid.Parse(passkeyID)
	if err != nil {
		return domain.ErrPasskeyNotFound
	}

	return r.inAccountTx(ctx, userID, func(q *db.Queries, uid uuid.UUID) error {
		if err := lockAccount(ctx, q, uid, domain.ErrInvalidChallenge); err != nil {
			return err
		}

		if err := useChallenge(ctx, q, addTokenHash, domain.ChallengeAddToken); err != nil {
			return err
		}

		affected, err := q.DeletePasskey(ctx, db.DeletePasskeyParams{ID: id, UserID: uid})
		if err != nil {
			return err
		}

		if affected == 0 {
			return domain.ErrPasskeyNotFound
		}

		left, err := q.CountPasskeys(ctx, uid)
		if err != nil {
			return err
		}

		// Rolls back the delete and leaves the token unused.
		if left == 0 {
			return domain.ErrLastPasskey
		}

		// Whoever held the removed passkey may have an add-passkey token too.
		return q.DeleteUserChallenges(ctx, pgtype.UUID{Bytes: uid, Valid: true})
	})
}

// Recover replaces everything that can log in to the account.
func (r *PostgresAccountRepository) Recover(ctx context.Context, recovery domain.Recovery) error {
	return r.inAccountTx(ctx, recovery.UserID, func(q *db.Queries, uid uuid.UUID) error {
		// First, because it also locks the account. Zero rows means another
		// recovery used this code, or the account is gone.
		affected, err := q.ReplaceRecoveryCode(ctx, db.ReplaceRecoveryCodeParams{
			NewHash: recovery.NewCodeHash,
			UserID:  uid,
			OldHash: recovery.OldCodeHash,
		})
		if err != nil {
			return err
		}

		if affected == 0 {
			return domain.ErrInvalidRecoveryCode
		}

		if err := useChallenge(ctx, q, recovery.ChallengeHash, domain.ChallengeRecovery); err != nil {
			return err
		}

		if err := removeAccess(ctx, q, uid); err != nil {
			return err
		}

		if _, err := createPasskey(ctx, q, uid, recovery.Credential); err != nil {
			return err
		}

		return createSession(ctx, q, uid, recovery.Session)
	})
}

// Revoke removes the account. Without one there is nothing to lock, and the
// rest is still cleared, so repeating it succeeds.
func (r *PostgresAccountRepository) Revoke(ctx context.Context, userID string) error {
	return r.inAccountTx(ctx, userID, func(q *db.Queries, uid uuid.UUID) error {
		if _, err := q.LockAccount(ctx, uid); err != nil && !postgres.IsNoRows(err) {
			return err
		}

		if err := removeAccess(ctx, q, uid); err != nil {
			return err
		}

		return q.DeleteRecoveryCode(ctx, uid)
	})
}

// inAccountTx runs fn in one transaction for userID.
func (r *PostgresAccountRepository) inAccountTx(ctx context.Context, userID string, fn func(q *db.Queries, uid uuid.UUID) error) error {
	uid, err := parseUserID(userID)
	if err != nil {
		return err
	}

	return postgres.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		return fn(r.queries.WithTx(tx), uid)
	})
}

// lockAccount locks the account for the rest of the transaction, or returns
// gone if there is no account.
func lockAccount(ctx context.Context, q *db.Queries, uid uuid.UUID, gone error) error {
	_, err := q.LockAccount(ctx, uid)
	if err != nil {
		return postgres.NoRowsAs(err, gone, "no account")
	}

	return nil
}

// removeAccess deletes the user's passkeys and challenges and ends their
// sessions.
func removeAccess(ctx context.Context, q *db.Queries, uid uuid.UUID) error {
	if err := q.DeletePasskeys(ctx, uid); err != nil {
		return err
	}

	if err := q.DeleteUserChallenges(ctx, pgtype.UUID{Bytes: uid, Valid: true}); err != nil {
		return err
	}

	return q.RevokeUserSessions(ctx, uid)
}

// createPasskey stores credential, or returns ErrPasskeyRegistered if it already
// is.
func createPasskey(ctx context.Context, q *db.Queries, uid uuid.UUID, credential domain.Credential) (db.Passkey, error) {
	row, err := q.CreatePasskey(ctx, db.CreatePasskeyParams{CredentialID: credential.ID, UserID: uid, Credential: credential.Data})
	if postgres.IsUniqueViolation(err) {
		return row, domainerr.New(domain.ErrPasskeyRegistered, "credential ID exists")
	}

	return row, err
}

// toPasskey maps a database row to the domain type.
func toPasskey(row db.Passkey) domain.Passkey {
	return domain.Passkey{
		ID:         row.ID.String(),
		Data:       row.Credential,
		CreatedAt:  row.CreatedAt.Time,
		LastUsedAt: timePtr(row.LastUsedAt),
	}
}

// parseUserID parses an ID the gateway or a stored row vouches for, so a bad one
// is a server error.
func parseUserID(userID string) (uuid.UUID, error) {
	uid, err := uuid.Parse(userID)
	if err != nil {
		return uuid.UUID{}, fmt.Errorf("invalid user ID %q: %w", userID, err)
	}

	return uid, nil
}

// timePtr returns the time, or nil for NULL.
func timePtr(ts pgtype.Timestamptz) *time.Time {
	if !ts.Valid {
		return nil
	}

	return &ts.Time
}
