// Package domaintest holds in-memory fakes of the auth ports, so the
// application tests and the HTTP handler tests drive the real use cases
// against the same fakes instead of each package keeping its own.
package domaintest

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"testing"
	"time"

	"github.com/SamPariat/roundup/services/auth-service/internal/domain"
	"github.com/stretchr/testify/require"
)

const (
	// UserID is the user tests sign in as.
	UserID = "7dc92d84-1950-43d6-b676-debacf84d830"

	// Username is UserID's username.
	Username = "asha"

	// Name is UserID's display name.
	Name = "Asha Rao"
)

// Clock is a controllable time source injected into use cases as `now`.
type Clock struct{ T time.Time }

// Now returns the clock's current time.
func (c *Clock) Now() time.Time { return c.T }

// Advance moves the clock forward by d.
func (c *Clock) Advance(d time.Duration) { c.T = c.T.Add(d) }

// NewClock returns a clock set to a fixed instant.
func NewClock() *Clock { return &Clock{T: time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)} }

// NewKeys returns a fresh Ed25519 key pair for signing test tokens.
func NewKeys(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)

	return pub, priv
}

// --- SessionRepository ---

// SessionRepo is an in-memory domain.SessionRepository. Its clock stamps when
// each session began.
type SessionRepo struct {
	clock   *Clock
	tokens  map[string]*domain.StoredRefreshToken // keyed by string(hash)
	revoked map[string]bool
	nextID  int64

	// onRevokeAll drops what else RevokeAll cancels, kept by Accounts.
	onRevokeAll func(userID string)
}

// NewSessionRepo returns a repository with no sessions.
func NewSessionRepo(clock *Clock) *SessionRepo {
	return &SessionRepo{clock: clock, tokens: map[string]*domain.StoredRefreshToken{}, revoked: map[string]bool{}}
}

func (f *SessionRepo) add(token domain.StoredRefreshToken, hash []byte) {
	f.nextID++
	token.ID = f.nextID
	f.tokens[string(hash)] = &token
}

// Add starts a session with its first refresh token, as an account
// transaction does.
func (f *SessionRepo) Add(userID string, session domain.NewSession) {
	sessionID := fmt.Sprintf("session-%d", len(f.revoked)+len(f.tokens)+1)
	f.add(domain.StoredRefreshToken{SessionID: sessionID, UserID: userID, ExpiresAt: session.ExpiresAt, SessionCreatedAt: f.clock.Now()}, session.TokenHash)
}

// Live counts userID's sessions that are not revoked.
func (f *SessionRepo) Live(userID string) int {
	live := map[string]bool{}

	for _, t := range f.tokens {
		if t.UserID == userID && !f.revoked[t.SessionID] {
			live[t.SessionID] = true
		}
	}

	return len(live)
}

// FindRefreshToken returns a copy of the token with this hash.
func (f *SessionRepo) FindRefreshToken(_ context.Context, hash []byte) (*domain.StoredRefreshToken, error) {
	t, ok := f.tokens[string(hash)]
	if !ok {
		return nil, domain.ErrInvalidRefreshToken
	}

	c := *t
	c.SessionRevoked = f.revoked[t.SessionID]

	return &c, nil
}

// Rotate marks the old token used and adds the new one to the same session.
func (f *SessionRepo) Rotate(_ context.Context, oldID int64, sessionID string, newHash []byte, expiresAt time.Time) error {
	for _, t := range f.tokens {
		if t.ID == oldID {
			if t.UsedAt == nil {
				now := f.clock.Now()
				t.UsedAt = &now
			}

			if _, ok := f.tokens[string(newHash)]; !ok {
				f.add(domain.StoredRefreshToken{SessionID: sessionID, UserID: t.UserID, ExpiresAt: expiresAt, SessionCreatedAt: t.SessionCreatedAt}, newHash)
			}

			return nil
		}
	}

	return domain.ErrInvalidRefreshToken
}

// Revoke ends the session.
func (f *SessionRepo) Revoke(_ context.Context, sessionID string) error {
	f.revoked[sessionID] = true

	return nil
}

// RevokeAll ends every session of userID.
func (f *SessionRepo) RevokeAll(_ context.Context, userID string) error {
	if f.onRevokeAll != nil {
		f.onRevokeAll(userID)
	}

	for _, t := range f.tokens {
		if t.UserID == userID {
			f.revoked[t.SessionID] = true
		}
	}

	return nil
}
