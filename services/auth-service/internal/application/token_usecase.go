package application

import (
	"context"
	"time"

	"github.com/SamPariat/roundup/services/auth-service/internal/domain"
	"github.com/SamPariat/roundup/shared/domainerr"
)

// reuseWindow is how long after its first use a refresh token still works. A
// stolen copy used within it is only caught at the next refresh, so keep it
// short.
const reuseWindow = 10 * time.Second

// TokenUseCase refreshes and revokes sessions using refresh tokens.
type TokenUseCase struct {
	sessions domain.SessionRepository
	issuer   *TokenIssuer
	now      func() time.Time
}

// NewTokenUseCase constructs a TokenUseCase.
func NewTokenUseCase(sessions domain.SessionRepository, issuer *TokenIssuer) *TokenUseCase {
	return &TokenUseCase{sessions: sessions, issuer: issuer, now: time.Now}
}

// Refresh exchanges a refresh token for a new pair, rotating it: the old token
// is marked used and a new one is issued on the same session.
//
// A used token still works for reuseWindow, because an honest client can repeat
// itself: two browser tabs refresh at once, or a phone loses the response. It
// gets the same new token again, so a thief who repeats it shares the client's
// next token, and whichever of them uses that one later is caught.
//
// After the window it was probably copied — the client that rotated it should hold
// the newer one. Since we cannot tell which party is the thief, the whole
// session is revoked and both must log in again.
// Returns domain.ErrInvalidRefreshToken in every rejection case.
func (u *TokenUseCase) Refresh(ctx context.Context, token string) (*domain.TokenPair, error) {
	stored, err := u.sessions.FindRefreshToken(ctx, hashRefreshToken(token))
	if err != nil {
		return nil, err
	}

	// Checked against the session too: a token issued before the max age
	// existed can expire later than its session does.
	expiresAt := u.issuer.refreshExpiresAt(stored.SessionCreatedAt)

	now := u.now()
	if stored.SessionRevoked || !now.Before(stored.ExpiresAt) || !now.Before(expiresAt) {
		return nil, domain.ErrInvalidRefreshToken
	}

	if stored.UsedAt != nil && now.Sub(*stored.UsedAt) >= reuseWindow {
		if err := u.sessions.Revoke(ctx, stored.SessionID); err != nil {
			return nil, err
		}

		return nil, domainerr.New(domain.ErrInvalidRefreshToken, "token reuse detected; session revoked")
	}

	next := u.issuer.nextRefreshToken(token)

	if err := u.sessions.Rotate(ctx, stored.ID, stored.SessionID, hashRefreshToken(next), expiresAt); err != nil {
		return nil, err
	}

	return u.issuer.pair(stored.UserID, next, expiresAt)
}

// Logout revokes the session the refresh token belongs to. Access tokens
// already issued keep working until they expire (minutes), the trade-off for
// verifying them without a database lookup. Logging out twice is not an error.
func (u *TokenUseCase) Logout(ctx context.Context, token string) error {
	stored, err := u.sessions.FindRefreshToken(ctx, hashRefreshToken(token))
	if err != nil {
		return err
	}

	return u.sessions.Revoke(ctx, stored.SessionID)
}

// LogoutAll revokes every session of userID, logging them out on all devices.
// Access tokens already issued keep working until they expire, as after
// Logout. Logging out twice is not an error.
func (u *TokenUseCase) LogoutAll(ctx context.Context, userID string) error {
	return u.sessions.RevokeAll(ctx, userID)
}
