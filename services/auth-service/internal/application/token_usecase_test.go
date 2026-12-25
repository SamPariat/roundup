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

	login := startSession(t, issuer, sessions, domaintest.UserID)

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

// An honest client can present a token twice: two tabs refresh at once, or a
// phone loses the response. Neither may log the user out, and both get the same
// new token, so they stay on one chain.
func TestRefreshRepeatedWithinReuseWindow(t *testing.T) {
	for _, after := range []time.Duration{0, 10*time.Second - time.Nanosecond} {
		t.Run(after.String(), func(t *testing.T) {
			f := newTokenFixture(t)
			first := f.refreshAfter(t, 0, f.login.RefreshToken)
			repeat := f.refreshAfter(t, after, f.login.RefreshToken)

			assert.Equal(t, first.RefreshToken, repeat.RefreshToken)

			f.refreshAfter(t, time.Hour, repeat.RefreshToken)
		})
	}
}

// Ten seconds after its first use the token is a copy someone kept, however
// recently it was repeated.
func TestRefreshReuseRevokesSession(t *testing.T) {
	f := newTokenFixture(t)
	next := f.refreshAfter(t, 0, f.login.RefreshToken)
	f.refreshAfter(t, 6*time.Second, f.login.RefreshToken)
	f.clock.Advance(4 * time.Second)

	_, err := f.uc.Refresh(t.Context(), f.login.RefreshToken)
	require.ErrorIs(t, err, domain.ErrInvalidRefreshToken)

	_, err = f.uc.Refresh(t.Context(), next.RefreshToken)
	assert.ErrorIs(t, err, domain.ErrInvalidRefreshToken, "the newer token dies with the session")
}

// A thief who gets in within the window shares the victim's next token, so the
// second of them to use that one ends the session.
func TestRefreshCopyUsedWithinWindowIsCaughtAtNextRefresh(t *testing.T) {
	f := newTokenFixture(t)
	victim := f.refreshAfter(t, 0, f.login.RefreshToken)
	thief := f.refreshAfter(t, 5*time.Second, f.login.RefreshToken)

	victim = f.refreshAfter(t, 5*time.Minute, victim.RefreshToken)
	f.clock.Advance(10 * time.Second)

	for _, token := range []string{thief.RefreshToken, victim.RefreshToken} {
		_, err := f.uc.Refresh(t.Context(), token)
		require.ErrorIs(t, err, domain.ErrInvalidRefreshToken)
	}
}

// Without the signing key, an old token must not reveal the one after it.
func TestRefreshTokenDependsOnSigningKey(t *testing.T) {
	f := newTokenFixture(t)
	next := f.refreshAfter(t, 0, f.login.RefreshToken)

	_, f.uc.issuer.privateKey = domaintest.NewKeys(t)
	otherKey := f.refreshAfter(t, 0, f.login.RefreshToken)

	assert.NotEqual(t, next.RefreshToken, otherKey.RefreshToken)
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
		{"RepeatedAfterLogout", func(f *tokenFixture) string {
			next := f.refreshAfter(t, 0, f.login.RefreshToken)
			require.NoError(t, f.uc.Logout(t.Context(), next.RefreshToken))

			return f.login.RefreshToken
		}},
		{"RepeatedAfterExpiry", func(f *tokenFixture) string {
			f.refreshAfter(t, 30*day-time.Second, f.login.RefreshToken)
			f.clock.Advance(time.Second)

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

// startSession does what a login does: prepare a session, store it, sign it.
func startSession(t *testing.T, issuer *TokenIssuer, sessions *domaintest.SessionRepo, userID string) *domain.TokenPair {
	t.Helper()

	refresh, session, err := issuer.newSession()
	require.NoError(t, err)
	sessions.Add(userID, session)

	pair, err := issuer.pair(userID, refresh, session.ExpiresAt)
	require.NoError(t, err)

	return pair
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

func TestRefreshRejectsLegacyTokenPastSessionMaxAge(t *testing.T) {
	f := newTokenFixture(t)
	f.sessions.Add(domaintest.UserID, domain.NewSession{TokenHash: hashToken("legacy"), ExpiresAt: f.clock.Now().Add(200 * day)})
	f.clock.Advance(90 * day)

	_, err := f.uc.Refresh(t.Context(), "legacy")

	assert.ErrorIs(t, err, domain.ErrInvalidRefreshToken)
}

func TestLoginExpiryIsCappedWhenSessionMaxAgeIsShorter(t *testing.T) {
	clk := domaintest.NewClock()
	_, priv := domaintest.NewKeys(t)
	issuer := NewTokenIssuer(priv, 5*time.Minute, 30*day, day)
	issuer.now = clk.Now

	login := startSession(t, issuer, domaintest.NewSessionRepo(clk), domaintest.UserID)

	assert.Equal(t, clk.Now().Add(day), login.RefreshTokenExpiresAt)
}

func TestLogoutAllEndsOnlyThatUsersSessions(t *testing.T) {
	const otherUserID = "0f0c4a52-4a57-4c0e-9d0f-2f1f6a1c9b11"

	f := newTokenFixture(t)
	second := startSession(t, f.uc.issuer, f.sessions, domaintest.UserID)
	other := startSession(t, f.uc.issuer, f.sessions, otherUserID)

	require.NoError(t, f.uc.LogoutAll(t.Context(), domaintest.UserID))
	require.NoError(t, f.uc.LogoutAll(t.Context(), domaintest.UserID), "logging out twice is not an error")

	for _, token := range []string{f.login.RefreshToken, second.RefreshToken} {
		_, err := f.uc.Refresh(t.Context(), token)
		require.ErrorIs(t, err, domain.ErrInvalidRefreshToken)
	}

	_, err := f.uc.Refresh(t.Context(), other.RefreshToken)
	assert.NoError(t, err, "another user stays logged in")
}

// The limits are exclusive: a token works right up to its expiry and not at it.
func TestRefreshBoundaries(t *testing.T) {
	// Refreshing every 29 days keeps the session alive until day 87.
	keepAlive := []time.Duration{29 * day, 29 * day, 29 * day}

	for name, tt := range map[string]struct {
		refreshes []time.Duration
		wait      time.Duration
		wantOK    bool
	}{
		"JustBefore30Days": {nil, 30*day - time.Second, true},
		"At30Days":         {nil, 30 * day, false},
		"JustAfter30Days":  {nil, 30*day + time.Second, false},
		"JustBefore90Days": {keepAlive, 3*day - time.Second, true},
		"At90Days":         {keepAlive, 3 * day, false},
		"JustAfter90Days":  {keepAlive, 3*day + time.Second, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newTokenFixture(t)
			pair := f.login

			for _, d := range tt.refreshes {
				pair = f.refreshAfter(t, d, pair.RefreshToken)
			}

			f.clock.Advance(tt.wait)
			_, err := f.uc.Refresh(t.Context(), pair.RefreshToken)

			if tt.wantOK {
				assert.NoError(t, err)
			} else {
				assert.ErrorIs(t, err, domain.ErrInvalidRefreshToken)
			}
		})
	}
}

// At day 60 the 30-day lifetime and the 90-day cap end at the same instant.
func TestRefreshExpiryWhereLifetimeMeetsCap(t *testing.T) {
	for name, tt := range map[string]struct{ at, wantExpiry time.Duration }{
		"SecondBefore": {60*day - time.Second, 90*day - time.Second},
		"Exactly":      {60 * day, 90 * day},
		"SecondAfter":  {60*day + time.Second, 90 * day},
	} {
		t.Run(name, func(t *testing.T) {
			f := newTokenFixture(t)
			start := f.clock.Now()
			pair := f.refreshAfter(t, 29*day, f.login.RefreshToken)
			pair = f.refreshAfter(t, 29*day, pair.RefreshToken)

			pair = f.refreshAfter(t, tt.at-58*day, pair.RefreshToken)

			assert.Equal(t, start.Add(tt.wantExpiry), pair.RefreshTokenExpiresAt)
		})
	}
}

// The database stamps created_at, so it can be ahead of the service's clock.
// That must not lengthen a refresh token beyond its own lifetime.
func TestRefreshWithSessionCreatedInTheFuture(t *testing.T) {
	f := newTokenFixture(t)
	now := f.clock.Now()
	f.clock.Advance(time.Hour)
	f.sessions.Add(domaintest.UserID, domain.NewSession{TokenHash: hashToken("skewed"), ExpiresAt: now.Add(day)})
	f.clock.Advance(-time.Hour)

	pair, err := f.uc.Refresh(t.Context(), "skewed")

	require.NoError(t, err)
	assert.Equal(t, now.Add(30*day), pair.RefreshTokenExpiresAt)
}

// An expired token proves nothing about theft any more: it is refused and the
// session carries on.
func TestExpiredUsedTokenDoesNotEndTheSession(t *testing.T) {
	f := newTokenFixture(t)
	next := f.refreshAfter(t, 29*day, f.login.RefreshToken)
	f.clock.Advance(day)

	_, err := f.uc.Refresh(t.Context(), f.login.RefreshToken)
	require.ErrorIs(t, err, domain.ErrInvalidRefreshToken)

	_, err = f.uc.Refresh(t.Context(), next.RefreshToken)
	assert.NoError(t, err)
}
