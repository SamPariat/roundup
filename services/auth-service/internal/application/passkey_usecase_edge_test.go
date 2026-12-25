package application

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/SamPariat/roundup/services/auth-service/internal/domain"
	"github.com/SamPariat/roundup/services/auth-service/internal/domain/domaintest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Each of the five challenge kinds is refused everywhere but its own endpoint,
// and being refused does not use it up.
func TestEveryChallengeKindOnlyWorksAtItsOwnEndpoint(t *testing.T) {
	f := newPasskeyFixture(t)
	user := f.signUp(t, "asha", "phone")
	login := f.logIn(t, user.UserID, "phone")

	signup, err := f.uc.BeginSignup(t.Context(), "Ravi", "ravi")
	require.NoError(t, err)
	loginChallenge, err := f.uc.BeginLogin(t.Context())
	require.NoError(t, err)
	recovery, err := f.uc.BeginRecovery(t.Context(), user.RecoveryCode)
	require.NoError(t, err)
	add, err := f.uc.BeginAdd(t.Context(), user.UserID, login.AddPasskeyToken)
	require.NoError(t, err)

	tokens := map[domain.ChallengeKind]string{
		domain.ChallengeSignup:   signup.Token,
		domain.ChallengeLogin:    loginChallenge.Token,
		domain.ChallengeRecovery: recovery.Token,
		domain.ChallengeAdd:      add.Token,
		domain.ChallengeAddToken: login.AddPasskeyToken,
	}
	assertion := domaintest.Response{ID: "phone", UserID: user.UserID}.JSON()
	endpoints := map[string]struct {
		accepts []domain.ChallengeKind
		use     func(token string) error
	}{
		"RegisterFinish": {[]domain.ChallengeKind{domain.ChallengeSignup, domain.ChallengeRecovery}, func(token string) error {
			_, err := f.uc.FinishRegistration(t.Context(), token, response("new"))

			return err
		}},
		"LoginFinish": {[]domain.ChallengeKind{domain.ChallengeLogin}, func(token string) error {
			_, err := f.uc.FinishLogin(t.Context(), token, assertion)

			return err
		}},
		"AddFinish": {[]domain.ChallengeKind{domain.ChallengeAdd}, func(token string) error {
			_, err := f.uc.FinishAdd(t.Context(), user.UserID, token, response("new"))

			return err
		}},
		"AddBegin": {[]domain.ChallengeKind{domain.ChallengeAddToken}, func(token string) error {
			_, err := f.uc.BeginAdd(t.Context(), user.UserID, token)

			return err
		}},
		"Remove": {[]domain.ChallengeKind{domain.ChallengeAddToken}, func(token string) error {
			return f.uc.Remove(t.Context(), user.UserID, f.list(t, user.UserID)[0].ID, token)
		}},
	}

	before := len(f.accounts.Challenges)

	for name, endpoint := range endpoints {
		for kind, token := range tokens {
			if !slices.Contains(endpoint.accepts, kind) {
				require.ErrorIs(t, endpoint.use(token), domain.ErrInvalidChallenge, "%s given a %s token", name, kind)
			}
		}
	}

	assert.Len(t, f.accounts.Challenges, before)
	assert.Len(t, f.list(t, user.UserID), 1)
}

func TestTokensMustMatchExactly(t *testing.T) {
	f := newPasskeyFixture(t)
	user := f.signUp(t, "asha", "phone")
	login := f.logIn(t, user.UserID, "phone")
	challenge, err := f.uc.BeginLogin(t.Context())
	require.NoError(t, err)

	assertion := domaintest.Response{ID: "phone", UserID: user.UserID}.JSON()

	for _, mangle := range []func(string) string{
		func(string) string { return "" },
		func(s string) string { return " " + s },
		func(s string) string { return s + "\n" },
		func(s string) string { return s + "=" },
		func(s string) string { return s[:len(s)-1] },
	} {
		_, err = f.uc.FinishLogin(t.Context(), mangle(challenge.Token), assertion)
		require.ErrorIs(t, err, domain.ErrInvalidChallenge, "%q", mangle(challenge.Token))
		_, err = f.uc.BeginAdd(t.Context(), user.UserID, mangle(login.AddPasskeyToken))
		require.ErrorIs(t, err, domain.ErrInvalidChallenge, "%q", mangle(login.AddPasskeyToken))
	}
}

func TestChallengeAndTokenWorkUntilTheirTTL(t *testing.T) {
	f := newPasskeyFixture(t)
	user := f.signUp(t, "asha", "phone")
	login := f.logIn(t, user.UserID, "phone")
	challenge, err := f.uc.BeginLogin(t.Context())
	require.NoError(t, err)

	f.clock.Advance(domain.ChallengeTTL - time.Nanosecond)
	_, err = f.uc.FinishLogin(t.Context(), challenge.Token, domaintest.Response{ID: "phone", UserID: user.UserID}.JSON())
	require.NoError(t, err)

	f.clock.Advance(domain.AddPasskeyTokenTTL - domain.ChallengeTTL)
	_, err = f.uc.BeginAdd(t.Context(), user.UserID, login.AddPasskeyToken)
	assert.NoError(t, err)
}

// An add begun in time cannot finish late, even with a token that is still live.
func TestAddChallengeExpires(t *testing.T) {
	f := newPasskeyFixture(t)
	user := f.signUp(t, "asha", "phone")
	login := f.logIn(t, user.UserID, "phone")
	challenge, err := f.uc.BeginAdd(t.Context(), user.UserID, login.AddPasskeyToken)
	require.NoError(t, err)

	f.clock.Advance(domain.ChallengeTTL)
	_, err = f.uc.FinishAdd(t.Context(), user.UserID, challenge.Token, response("laptop"))

	assert.ErrorIs(t, err, domain.ErrInvalidChallenge)
}

func TestTwoSignupsRacingForOneUsername(t *testing.T) {
	f := newPasskeyFixture(t)
	first, err := f.uc.BeginSignup(t.Context(), "Asha", "asha")
	require.NoError(t, err)
	second, err := f.uc.BeginSignup(t.Context(), "Other", "ASHA")
	require.NoError(t, err, "beginning reserves nothing")

	winner, err := f.uc.FinishRegistration(t.Context(), second.Token, response("second"))
	require.NoError(t, err)
	_, err = f.uc.FinishRegistration(t.Context(), first.Token, response("first"))
	require.ErrorIs(t, err, domain.ErrUsernameTaken)

	assert.Len(t, f.users.Users, 1)
	assert.Len(t, f.accounts.Codes, 1, "the loser has no account")
	assert.Equal(t, 1, f.accounts.Sessions.Live(winner.UserID))
}

// accountsThatCannotSignUp stores challenges but fails to store accounts.
type accountsThatCannotSignUp struct{ *domaintest.Accounts }

func (accountsThatCannotSignUp) CreateAccount(context.Context, domain.NewAccount) error {
	return errors.New("down")
}

// The current behaviour: user-service is told first, so a signup given up after
// the database step failed leaves a user row that keeps the username for good.
func TestAbandonedSignupKeepsTheUsername(t *testing.T) {
	f := newPasskeyFixture(t)
	f.uc.accounts = accountsThatCannotSignUp{f.accounts}
	challenge, err := f.uc.BeginSignup(t.Context(), "Asha", "asha")
	require.NoError(t, err)
	_, err = f.uc.FinishRegistration(t.Context(), challenge.Token, response("phone"))
	require.Error(t, err)

	f.uc.accounts = f.accounts
	f.clock.Advance(domain.ChallengeTTL)

	_, err = f.uc.BeginSignup(t.Context(), "Asha", "asha")
	require.ErrorIs(t, err, domain.ErrUsernameTaken)
	assert.Len(t, f.users.Users, 1)
	assert.Empty(t, f.accounts.Codes, "and nobody can log in to it")
}

func TestRecoveriesBegunTogetherFinishOnce(t *testing.T) {
	f := newPasskeyFixture(t)
	user := f.signUp(t, "asha", "phone")
	first, err := f.uc.BeginRecovery(t.Context(), user.RecoveryCode)
	require.NoError(t, err)
	second, err := f.uc.BeginRecovery(t.Context(), user.RecoveryCode)
	require.NoError(t, err)

	result, err := f.uc.FinishRegistration(t.Context(), first.Token, response("mine"))
	require.NoError(t, err)
	_, err = f.uc.FinishRegistration(t.Context(), second.Token, response("theirs"))
	require.ErrorIs(t, err, domain.ErrInvalidChallenge)

	assert.Len(t, f.list(t, user.UserID), 1)
	assert.Equal(t, 1, f.accounts.Sessions.Live(user.UserID))
	f.logIn(t, user.UserID, "mine")
	_, err = f.uc.BeginRecovery(t.Context(), result.RecoveryCode)
	assert.NoError(t, err, "the new code still works")
}

func TestRecoveryWithSomeoneElsesPasskeyChangesNothing(t *testing.T) {
	f := newPasskeyFixture(t)
	user := f.signUp(t, "asha", "phone")
	f.signUp(t, "ravi", "ravis")
	challenge, err := f.uc.BeginRecovery(t.Context(), user.RecoveryCode)
	require.NoError(t, err)

	_, err = f.uc.FinishRegistration(t.Context(), challenge.Token, response("ravis"))
	require.ErrorIs(t, err, domain.ErrPasskeyRegistered)

	assert.Equal(t, 1, f.accounts.Sessions.Live(user.UserID))
	f.logIn(t, user.UserID, "phone")
	_, err = f.uc.FinishRegistration(t.Context(), challenge.Token, response("new-phone"))
	assert.NoError(t, err, "the challenge and code are still usable")
}

func TestRemovedPasskeyCannotLogIn(t *testing.T) {
	f := newPasskeyFixture(t)
	user := f.signUp(t, "asha", "phone")
	laptop := f.add(t, user.UserID, "phone", "laptop")
	require.NoError(t, f.uc.Remove(t.Context(), user.UserID, laptop.ID, f.logIn(t, user.UserID, "phone").AddPasskeyToken))

	challenge, err := f.uc.BeginLogin(t.Context())
	require.NoError(t, err)
	_, err = f.uc.FinishLogin(t.Context(), challenge.Token, domaintest.Response{ID: "laptop", UserID: user.UserID}.JSON())

	assert.ErrorIs(t, err, domain.ErrInvalidPasskey)
}

func TestLogoutEverywhereCancelsAddAndRecovery(t *testing.T) {
	f := newPasskeyFixture(t)
	user := f.signUp(t, "asha", "phone")
	login := f.logIn(t, user.UserID, "phone")
	add, err := f.uc.BeginAdd(t.Context(), user.UserID, login.AddPasskeyToken)
	require.NoError(t, err)
	recovery, err := f.uc.BeginRecovery(t.Context(), user.RecoveryCode)
	require.NoError(t, err)

	require.NoError(t, f.tokens.LogoutAll(t.Context(), user.UserID))

	_, err = f.uc.FinishAdd(t.Context(), user.UserID, add.Token, response("laptop"))
	require.ErrorIs(t, err, domain.ErrInvalidChallenge)
	_, err = f.uc.BeginAdd(t.Context(), user.UserID, login.AddPasskeyToken)
	require.ErrorIs(t, err, domain.ErrInvalidChallenge)
	_, err = f.uc.FinishRegistration(t.Context(), recovery.Token, response("new"))
	require.ErrorIs(t, err, domain.ErrInvalidChallenge)
	_, err = f.uc.BeginRecovery(t.Context(), user.RecoveryCode)
	assert.NoError(t, err, "the code itself survives")
}

// Deleting the account must end every ceremony already under way.
func TestNothingWorksAfterTheAccountIsRevoked(t *testing.T) {
	f := newPasskeyFixture(t)
	user := f.signUp(t, "asha", "phone")
	login := f.logIn(t, user.UserID, "phone")
	add, err := f.uc.BeginAdd(t.Context(), user.UserID, login.AddPasskeyToken)
	require.NoError(t, err)
	recovery, err := f.uc.BeginRecovery(t.Context(), user.RecoveryCode)
	require.NoError(t, err)
	pending, err := f.uc.BeginLogin(t.Context())
	require.NoError(t, err)

	require.NoError(t, f.uc.RevokeAccount(t.Context(), user.UserID))

	_, err = f.uc.FinishLogin(t.Context(), pending.Token, domaintest.Response{ID: "phone", UserID: user.UserID}.JSON())
	require.ErrorIs(t, err, domain.ErrInvalidPasskey)
	_, err = f.uc.FinishAdd(t.Context(), user.UserID, add.Token, response("laptop"))
	require.ErrorIs(t, err, domain.ErrInvalidChallenge)
	_, err = f.uc.FinishRegistration(t.Context(), recovery.Token, response("new"))
	require.ErrorIs(t, err, domain.ErrInvalidChallenge)
	_, err = f.uc.BeginAdd(t.Context(), user.UserID, login.AddPasskeyToken)
	require.ErrorIs(t, err, domain.ErrInvalidChallenge)

	for _, token := range []string{user.RefreshToken, login.RefreshToken} {
		_, err = f.tokens.Refresh(t.Context(), token)
		require.ErrorIs(t, err, domain.ErrInvalidRefreshToken)
	}

	assert.Empty(t, f.list(t, user.UserID))
	assert.Zero(t, f.accounts.Sessions.Live(user.UserID))
}

// A token that ran out while the passkey sheet was open is as dead as one that
// ran out before.
func TestExpiredTokenCannotFinishAnAdd(t *testing.T) {
	f := newPasskeyFixture(t)
	user := f.signUp(t, "asha", "phone")
	login := f.logIn(t, user.UserID, "phone")

	f.clock.Advance(domain.AddPasskeyTokenTTL - time.Minute)

	challenge, err := f.uc.BeginAdd(t.Context(), user.UserID, login.AddPasskeyToken)
	require.NoError(t, err)

	f.clock.Advance(time.Minute)

	_, err = f.uc.FinishAdd(t.Context(), user.UserID, challenge.Token, response("laptop"))
	require.ErrorIs(t, err, domain.ErrInvalidChallenge)
}
