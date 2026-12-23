package application

import (
	"testing"
	"time"

	"github.com/SamPariat/roundup/services/auth-service/internal/domain"
	"github.com/SamPariat/roundup/services/auth-service/internal/domain/domaintest"
	"github.com/SamPariat/roundup/shared/authtoken"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const day = 24 * time.Hour

type tokenFixture struct {
	uc       *TokenUseCase
	sessions *domaintest.SessionRepo
	clock    *domaintest.Clock
	keys     authtoken.KeySet
	login    *domain.TokenPair
}

// newTokenFixture logs a user in and returns the resulting first token pair.
func newTokenFixture(t *testing.T) *tokenFixture {
	t.Helper()

	clk := domaintest.NewClock()
	pub, priv := domaintest.NewKeys(t)
	sessions := domaintest.NewSessionRepo(clk)
	issuer := NewTokenIssuer(priv, 5*time.Minute, 30*day, 90*day)
	issuer.now = clk.Now

	login, err := issuer.startSession(t.Context(), sessions, domaintest.UserID)
	require.NoError(t, err)

	uc := NewTokenUseCase(sessions, issuer)
	uc.now = clk.Now

	return &tokenFixture{uc: uc, sessions: sessions, clock: clk, keys: authtoken.NewKeySet(pub), login: login}
}

func TestRefreshRotatesTokens(t *testing.T) {
	f := newTokenFixture(t)

	next, err := f.uc.Refresh(t.Context(), f.login.RefreshToken)
	require.NoError(t, err)

	assert.NotEqual(t, f.login.RefreshToken, next.RefreshToken)
	claims, err := authtoken.Verify(f.keys, next.AccessToken)
	require.NoError(t, err)
	assert.Equal(t, domaintest.UserID, claims.UserID)

	_, err = f.uc.Refresh(t.Context(), next.RefreshToken)
	assert.NoError(t, err, "the newest token keeps working")
}

func TestRefreshReuseRevokesSession(t *testing.T) {
	f := newTokenFixture(t)
	next, err := f.uc.Refresh(t.Context(), f.login.RefreshToken)
	require.NoError(t, err)

	// The first token is presented again: someone kept a copy.
	_, err = f.uc.Refresh(t.Context(), f.login.RefreshToken)
	require.ErrorIs(t, err, domain.ErrInvalidRefreshToken)

	_, err = f.uc.Refresh(t.Context(), next.RefreshToken)
	assert.ErrorIs(t, err, domain.ErrInvalidRefreshToken, "the legitimate newer token dies with the session")
}

func TestRefreshRejects(t *testing.T) {
	tests := []struct {
		name  string
		token func(f *tokenFixture) string
	}{
		{"Unknown", func(*tokenFixture) string { return "not-a-real-token" }},
		{"Expired", func(f *tokenFixture) string {
			f.clock.Advance(30 * day)

			return f.login.RefreshToken
		}},
		{"LoggedOut", func(f *tokenFixture) string {
			require.NoError(t, f.uc.Logout(t.Context(), f.login.RefreshToken))

			return f.login.RefreshToken
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTokenFixture(t)

			_, err := f.uc.Refresh(t.Context(), tt.token(f))

			assert.ErrorIs(t, err, domain.ErrInvalidRefreshToken)
		})
	}
}

func TestLogoutUnknownTokenFails(t *testing.T) {
	f := newTokenFixture(t)

	assert.ErrorIs(t, f.uc.Logout(t.Context(), "nope"), domain.ErrInvalidRefreshToken)
}

func TestLogoutTwiceIsNotAnError(t *testing.T) {
	f := newTokenFixture(t)

	require.NoError(t, f.uc.Logout(t.Context(), f.login.RefreshToken))
	assert.NoError(t, f.uc.Logout(t.Context(), f.login.RefreshToken))
}

// refreshAfter lets d pass, then exchanges token.
func (f *tokenFixture) refreshAfter(t *testing.T, d time.Duration, token string) *domain.TokenPair {
	t.Helper()
	f.clock.Advance(d)

	next, err := f.uc.Refresh(t.Context(), token)
	require.NoError(t, err)

	return next
}

func TestRefreshExpiryIsCappedAtSessionMaxAge(t *testing.T) {
	f := newTokenFixture(t)
	end := f.clock.Now().Add(90 * day)

	assert.Equal(t, f.clock.Now().Add(30*day), f.login.RefreshTokenExpiresAt)

	pair := f.refreshAfter(t, 29*day, f.login.RefreshToken)
	assert.Equal(t, f.clock.Now().Add(30*day), pair.RefreshTokenExpiresAt, "day 29: not capped yet")

	pair = f.refreshAfter(t, 29*day, pair.RefreshToken)
	assert.Equal(t, f.clock.Now().Add(30*day), pair.RefreshTokenExpiresAt, "day 58: not capped yet")

	pair = f.refreshAfter(t, 29*day, pair.RefreshToken)
	assert.Equal(t, end, pair.RefreshTokenExpiresAt, "day 87: capped at day 90")
}

func TestRefreshFailsAfterSessionMaxAge(t *testing.T) {
	f := newTokenFixture(t)

	pair := f.login
	for range 3 {
		pair = f.refreshAfter(t, 29*day, pair.RefreshToken)
	}

	pair = f.refreshAfter(t, 3*day-time.Second, pair.RefreshToken)
	f.clock.Advance(time.Second)

	_, err := f.uc.Refresh(t.Context(), pair.RefreshToken)
	assert.ErrorIs(t, err, domain.ErrInvalidRefreshToken)
}

func TestRefreshRejectsLegacyTokenPastSessionMaxAge(t *testing.T) {
	f := newTokenFixture(t)
	_, err := f.sessions.Create(t.Context(), domaintest.UserID, hashRefreshToken("legacy"), f.clock.Now().Add(200*day))
	require.NoError(t, err)
	f.clock.Advance(90 * day)

	_, err = f.uc.Refresh(t.Context(), "legacy")

	assert.ErrorIs(t, err, domain.ErrInvalidRefreshToken)
}

func TestLoginExpiryIsCappedWhenSessionMaxAgeIsShorter(t *testing.T) {
	clk := domaintest.NewClock()
	_, priv := domaintest.NewKeys(t)
	issuer := NewTokenIssuer(priv, 5*time.Minute, 30*day, day)
	issuer.now = clk.Now

	login, err := issuer.startSession(t.Context(), domaintest.NewSessionRepo(clk), domaintest.UserID)

	require.NoError(t, err)
	assert.Equal(t, clk.Now().Add(day), login.RefreshTokenExpiresAt)
}

func TestLogoutAllEndsOnlyThatUsersSessions(t *testing.T) {
	const otherUserID = "0f0c4a52-4a57-4c0e-9d0f-2f1f6a1c9b11"

	f := newTokenFixture(t)
	second, err := f.uc.issuer.startSession(t.Context(), f.sessions, domaintest.UserID)
	require.NoError(t, err)
	other, err := f.uc.issuer.startSession(t.Context(), f.sessions, otherUserID)
	require.NoError(t, err)

	require.NoError(t, f.uc.LogoutAll(t.Context(), domaintest.UserID))
	require.NoError(t, f.uc.LogoutAll(t.Context(), domaintest.UserID), "logging out twice is not an error")

	for _, token := range []string{f.login.RefreshToken, second.RefreshToken} {
		_, err = f.uc.Refresh(t.Context(), token)
		require.ErrorIs(t, err, domain.ErrInvalidRefreshToken)
	}

	_, err = f.uc.Refresh(t.Context(), other.RefreshToken)
	assert.NoError(t, err, "another user stays logged in")
}
