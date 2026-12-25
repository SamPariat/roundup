package application

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/SamPariat/roundup/services/auth-service/internal/domain"
	"github.com/SamPariat/roundup/services/auth-service/internal/domain/domaintest"
	"github.com/SamPariat/roundup/shared/authtoken"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type passkeyFixture struct {
	uc       *PasskeyUseCase
	tokens   *TokenUseCase
	accounts *domaintest.Accounts
	users    *domaintest.UserDirectory
	passkeys *domaintest.Passkeys
	clock    *domaintest.Clock
	keys     authtoken.KeySet
}

func newPasskeyFixture(t *testing.T) *passkeyFixture {
	t.Helper()

	clk := domaintest.NewClock()
	pub, priv := domaintest.NewKeys(t)
	sessions := domaintest.NewSessionRepo(clk)
	accounts := domaintest.NewAccounts(clk, sessions)
	users := domaintest.NewUserDirectory()
	passkeys := &domaintest.Passkeys{}
	issuer := NewTokenIssuer(priv, 5*time.Minute, 30*day, 90*day)
	issuer.now = clk.Now

	uc := NewPasskeyUseCase(accounts, accounts, users, passkeys, issuer)
	uc.now = clk.Now
	tokens := NewTokenUseCase(sessions, issuer)
	tokens.now = clk.Now

	return &passkeyFixture{
		uc: uc, tokens: tokens, accounts: accounts, users: users, passkeys: passkeys, clock: clk,
		keys: authtoken.NewKeySet(pub),
	}
}

func response(credentialID string) json.RawMessage {
	return domaintest.Response{ID: credentialID}.JSON()
}

// signUp creates an account whose first passkey is credentialID.
func (f *passkeyFixture) signUp(t *testing.T, username, credentialID string) *domain.SignupResult {
	t.Helper()

	challenge, err := f.uc.BeginSignup(t.Context(), domaintest.Name, username)
	require.NoError(t, err)

	result, err := f.uc.FinishRegistration(t.Context(), challenge.Token, response(credentialID))
	require.NoError(t, err)

	return result
}

func (f *passkeyFixture) logIn(t *testing.T, userID, credentialID string) *domain.LoginResult {
	t.Helper()

	challenge, err := f.uc.BeginLogin(t.Context())
	require.NoError(t, err)

	result, err := f.uc.FinishLogin(t.Context(), challenge.Token, domaintest.Response{ID: credentialID, UserID: userID}.JSON())
	require.NoError(t, err)

	return result
}

// add logs in with existing and registers credentialID.
func (f *passkeyFixture) add(t *testing.T, userID, existing, credentialID string) *domain.PasskeyInfo {
	t.Helper()

	login := f.logIn(t, userID, existing)
	challenge, err := f.uc.BeginAdd(t.Context(), userID, login.AddPasskeyToken)
	require.NoError(t, err)

	info, err := f.uc.FinishAdd(t.Context(), userID, challenge.Token, response(credentialID))
	require.NoError(t, err)

	return info
}

func (f *passkeyFixture) list(t *testing.T, userID string) []domain.PasskeyInfo {
	t.Helper()

	list, err := f.uc.List(t.Context(), userID)
	require.NoError(t, err)

	return list
}

func TestSignUpCreatesUserPasskeyAndSession(t *testing.T) {
	f := newPasskeyFixture(t)

	challenge, err := f.uc.BeginSignup(t.Context(), "  Asha Rao ", " ASHA ")
	require.NoError(t, err)
	assert.NotEmpty(t, challenge.Token)
	assert.Contains(t, string(challenge.Options), "publicKey")
	assert.Empty(t, f.users.Users, "nothing is created until the passkey is verified")

	result, err := f.uc.FinishRegistration(t.Context(), challenge.Token, response("phone"))
	require.NoError(t, err)

	_, err = uuid.Parse(result.UserID)
	require.NoError(t, err)
	assert.Equal(t, domain.User{ID: result.UserID, Username: "asha", Name: "Asha Rao"}, f.users.Users[result.UserID])
	assert.Equal(t, f.users.Users[result.UserID], f.passkeys.User, "the passkey is made for that user")

	claims, err := authtoken.Verify(f.keys, result.AccessToken)
	require.NoError(t, err)
	assert.Equal(t, result.UserID, claims.UserID)
	assert.Regexp(t, `^([0-9A-HJKMNP-TV-Z]{4}-){6}[0-9A-HJKMNP-TV-Z]{2}$`, result.RecoveryCode)
	assert.Len(t, f.list(t, result.UserID), 1)

	_, err = f.tokens.Refresh(t.Context(), result.RefreshToken)
	assert.NoError(t, err)
}

func TestBeginSignupRejects(t *testing.T) {
	for name, tt := range map[string]struct {
		name, username string
		want           error
	}{
		"BlankName":     {" ", "asha", domain.ErrInvalidName},
		"ShortUsername": {"Asha", "ab", domain.ErrInvalidUsername},
		"BadUsername":   {"Asha", "a b c", domain.ErrInvalidUsername},
		"Taken":         {"Asha", "Ravi", domain.ErrUsernameTaken},
	} {
		t.Run(name, func(t *testing.T) {
			f := newPasskeyFixture(t)
			f.signUp(t, "ravi", "phone")

			_, err := f.uc.BeginSignup(t.Context(), tt.name, tt.username)

			assert.ErrorIs(t, err, tt.want)
		})
	}
}

func TestSignUpUsernameTakenBetweenBeginAndFinish(t *testing.T) {
	f := newPasskeyFixture(t)
	challenge, err := f.uc.BeginSignup(t.Context(), "Asha", "asha")
	require.NoError(t, err)
	f.signUp(t, "asha", "other")

	_, err = f.uc.FinishRegistration(t.Context(), challenge.Token, response("phone"))

	assert.ErrorIs(t, err, domain.ErrUsernameTaken)
}

// A failure after the passkey was verified must leave the challenge usable:
// the client cannot create the same passkey twice.
func TestSignUpCanBeRetried(t *testing.T) {
	for name, fail := range map[string]func(f *passkeyFixture, err error){
		"UserServiceDown": func(f *passkeyFixture, err error) { f.users.Err = err },
		"DatabaseDown":    func(f *passkeyFixture, err error) { f.accounts.Err = err },
	} {
		t.Run(name, func(t *testing.T) {
			f := newPasskeyFixture(t)
			challenge, err := f.uc.BeginSignup(t.Context(), "Asha", "asha")
			require.NoError(t, err)

			down := errors.New("down")
			fail(f, down)

			_, err = f.uc.FinishRegistration(t.Context(), challenge.Token, response("phone"))
			require.ErrorIs(t, err, down)

			f.users.Err, f.accounts.Err = nil, nil
			result, err := f.uc.FinishRegistration(t.Context(), challenge.Token, response("phone"))
			require.NoError(t, err)
			assert.Len(t, f.users.Users, 1)
			assert.Equal(t, 1, f.accounts.Sessions.Live(result.UserID))
		})
	}
}

func TestChallengeIsSingleUseExpiresAndMatchesItsKind(t *testing.T) {
	f := newPasskeyFixture(t)
	user := f.signUp(t, "asha", "phone")

	signup, err := f.uc.BeginSignup(t.Context(), "Ravi", "ravi")
	require.NoError(t, err)
	_, err = f.uc.FinishLogin(t.Context(), signup.Token, response("phone"))
	require.ErrorIs(t, err, domain.ErrInvalidChallenge, "a signup challenge does not log in")

	login, err := f.uc.BeginLogin(t.Context())
	require.NoError(t, err)
	_, err = f.uc.FinishRegistration(t.Context(), login.Token, response("new"))
	require.ErrorIs(t, err, domain.ErrInvalidChallenge, "a login challenge does not register")

	assertion := domaintest.Response{ID: "phone", UserID: user.UserID}.JSON()
	_, err = f.uc.FinishLogin(t.Context(), login.Token, assertion)
	require.NoError(t, err)
	_, err = f.uc.FinishLogin(t.Context(), login.Token, assertion)
	require.ErrorIs(t, err, domain.ErrInvalidChallenge, "used")

	_, err = f.uc.FinishLogin(t.Context(), "unknown", assertion)
	require.ErrorIs(t, err, domain.ErrInvalidChallenge)

	login, err = f.uc.BeginLogin(t.Context())
	require.NoError(t, err)
	f.clock.Advance(domain.ChallengeTTL)
	_, err = f.uc.FinishLogin(t.Context(), login.Token, assertion)
	assert.ErrorIs(t, err, domain.ErrInvalidChallenge, "expired")
}

func TestFinishLogin(t *testing.T) {
	f := newPasskeyFixture(t)
	user := f.signUp(t, "asha", "phone")

	result := f.logIn(t, user.UserID, "phone")

	assert.Equal(t, user.UserID, result.UserID)
	assert.NotEmpty(t, result.AddPasskeyToken)
	assert.Equal(t, f.clock.Now().Add(10*time.Minute), result.AddPasskeyTokenExpiresAt)
	assert.NotNil(t, f.list(t, user.UserID)[0].LastUsedAt)
	_, err := f.tokens.Refresh(t.Context(), result.RefreshToken)
	assert.NoError(t, err)
}

func TestFinishLoginRejectsUnknownPasskey(t *testing.T) {
	f := newPasskeyFixture(t)
	user := f.signUp(t, "asha", "phone")
	challenge, err := f.uc.BeginLogin(t.Context())
	require.NoError(t, err)

	for _, r := range []domaintest.Response{{ID: "other", UserID: user.UserID}, {ID: "phone", UserID: domaintest.UserID}} {
		_, err = f.uc.FinishLogin(t.Context(), challenge.Token, r.JSON())

		assert.ErrorIs(t, err, domain.ErrInvalidPasskey)
	}
}

func TestAddPasskey(t *testing.T) {
	f := newPasskeyFixture(t)
	user := f.signUp(t, "asha", "phone")
	login := f.logIn(t, user.UserID, "phone")

	// Beginning twice (the sheet was closed) does not use the token up.
	_, err := f.uc.BeginAdd(t.Context(), user.UserID, login.AddPasskeyToken)
	require.NoError(t, err)
	challenge, err := f.uc.BeginAdd(t.Context(), user.UserID, login.AddPasskeyToken)
	require.NoError(t, err)
	assert.Len(t, f.passkeys.Existing, 1, "the phone's passkey is excluded")

	info, err := f.uc.FinishAdd(t.Context(), user.UserID, challenge.Token,
		domaintest.Response{ID: "laptop", AAGUID: domaintest.ICloudAAGUID}.JSON())
	require.NoError(t, err)
	assert.Equal(t, "iCloud Keychain", info.Name)
	assert.Nil(t, info.LastUsedAt)

	list := f.list(t, user.UserID)
	require.Len(t, list, 2)
	assert.Equal(t, "Passkey", list[0].Name)
	assert.Equal(t, *info, list[1])

	_, err = f.uc.BeginAdd(t.Context(), user.UserID, login.AddPasskeyToken)
	assert.ErrorIs(t, err, domain.ErrInvalidChallenge, "the token is used up")
}

func TestAddPasskeyRejects(t *testing.T) {
	f := newPasskeyFixture(t)
	user := f.signUp(t, "asha", "phone")
	other := f.signUp(t, "ravi", "ravis")
	login := f.logIn(t, user.UserID, "phone")

	_, err := f.uc.BeginAdd(t.Context(), other.UserID, login.AddPasskeyToken)
	require.ErrorIs(t, err, domain.ErrInvalidChallenge, "someone else's token")

	_, err = f.uc.BeginAdd(t.Context(), user.UserID, "unknown")
	require.ErrorIs(t, err, domain.ErrInvalidChallenge)

	challenge, err := f.uc.BeginAdd(t.Context(), user.UserID, login.AddPasskeyToken)
	require.NoError(t, err)
	_, err = f.uc.FinishAdd(t.Context(), other.UserID, challenge.Token, response("laptop"))
	require.ErrorIs(t, err, domain.ErrInvalidChallenge, "someone else's challenge")

	_, err = f.uc.FinishAdd(t.Context(), user.UserID, challenge.Token, response("ravis"))
	require.ErrorIs(t, err, domain.ErrPasskeyRegistered)

	f.clock.Advance(domain.AddPasskeyTokenTTL)
	_, err = f.uc.BeginAdd(t.Context(), user.UserID, login.AddPasskeyToken)
	assert.ErrorIs(t, err, domain.ErrInvalidChallenge, "expired token")
}

func TestRemovePasskey(t *testing.T) {
	f := newPasskeyFixture(t)
	user := f.signUp(t, "asha", "phone")
	laptop := f.add(t, user.UserID, "phone", "laptop")
	token := f.logIn(t, user.UserID, "phone").AddPasskeyToken

	require.ErrorIs(t, f.uc.Remove(t.Context(), user.UserID, laptop.ID, "unknown"), domain.ErrInvalidChallenge)
	require.ErrorIs(t, f.uc.Remove(t.Context(), domaintest.UserID, laptop.ID, token), domain.ErrInvalidChallenge)
	require.ErrorIs(t, f.uc.Remove(t.Context(), user.UserID, "not-a-uuid", token), domain.ErrPasskeyNotFound)
	require.ErrorIs(t, f.uc.Remove(t.Context(), user.UserID, uuid.NewString(), token), domain.ErrPasskeyNotFound)
	require.NoError(t, f.uc.Remove(t.Context(), user.UserID, laptop.ID, token), "a 404 leaves the token usable")
	require.ErrorIs(t, f.uc.Remove(t.Context(), user.UserID, laptop.ID, token), domain.ErrInvalidChallenge)

	token = f.logIn(t, user.UserID, "phone").AddPasskeyToken
	only := f.list(t, user.UserID)[0].ID
	require.ErrorIs(t, f.uc.Remove(t.Context(), user.UserID, only, token), domain.ErrLastPasskey)
	assert.Len(t, f.list(t, user.UserID), 1)
}

func TestRecoveryReplacesEverything(t *testing.T) {
	f := newPasskeyFixture(t)
	user := f.signUp(t, "asha", "phone")
	login := f.logIn(t, user.UserID, "phone")

	// Typed by hand: lower case, no dashes, spaces.
	typed := " " + lowerWithoutDashes(user.RecoveryCode) + " "
	challenge, err := f.uc.BeginRecovery(t.Context(), typed)
	require.NoError(t, err)
	assert.Equal(t, user.UserID, f.passkeys.User.ID)
	assert.Empty(t, f.passkeys.Existing, "old passkeys are not excluded")

	_, err = f.uc.BeginRecovery(t.Context(), user.RecoveryCode)
	require.NoError(t, err, "beginning does not use the code up")

	result, err := f.uc.FinishRegistration(t.Context(), challenge.Token, response("new-phone"))
	require.NoError(t, err)

	assert.Equal(t, user.UserID, result.UserID)
	assert.NotEqual(t, user.RecoveryCode, result.RecoveryCode)
	assert.Len(t, f.list(t, user.UserID), 1)
	assert.Equal(t, 1, f.accounts.Sessions.Live(user.UserID))

	for _, old := range []string{user.RefreshToken, login.RefreshToken} {
		_, err = f.tokens.Refresh(t.Context(), old)
		require.ErrorIs(t, err, domain.ErrInvalidRefreshToken)
	}

	_, err = f.uc.BeginAdd(t.Context(), user.UserID, login.AddPasskeyToken)
	require.ErrorIs(t, err, domain.ErrInvalidChallenge)
	_, err = f.uc.BeginRecovery(t.Context(), user.RecoveryCode)
	require.ErrorIs(t, err, domain.ErrInvalidRecoveryCode, "the old code is gone")
	f.logIn(t, user.UserID, "new-phone")
}

func TestRevokeAccount(t *testing.T) {
	f := newPasskeyFixture(t)
	user := f.signUp(t, "asha", "phone")
	other := f.signUp(t, "ravi", "ravis")

	require.NoError(t, f.uc.RevokeAccount(t.Context(), user.UserID))
	require.NoError(t, f.uc.RevokeAccount(t.Context(), user.UserID), "idempotent")

	assert.Empty(t, f.list(t, user.UserID))
	assert.Zero(t, f.accounts.Sessions.Live(user.UserID))
	_, err := f.uc.BeginRecovery(t.Context(), user.RecoveryCode)
	require.ErrorIs(t, err, domain.ErrInvalidRecoveryCode)
	assert.Len(t, f.list(t, other.UserID), 1)
}

func TestUseCaseFailures(t *testing.T) {
	f := newPasskeyFixture(t)
	user := f.signUp(t, "asha", "phone")
	login := f.logIn(t, user.UserID, "phone")
	f.users.Err = domain.ErrUserServiceUnavailable

	_, err := f.uc.BeginSignup(t.Context(), "Ravi", "ravi")
	require.ErrorIs(t, err, domain.ErrUserServiceUnavailable)
	_, err = f.uc.BeginRecovery(t.Context(), user.RecoveryCode)
	require.ErrorIs(t, err, domain.ErrUserServiceUnavailable)
	_, err = f.uc.BeginAdd(t.Context(), user.UserID, login.AddPasskeyToken)
	require.ErrorIs(t, err, domain.ErrUserServiceUnavailable)

	down := errors.New("down")
	f.accounts.Err = down
	_, err = f.uc.BeginLogin(t.Context())
	require.ErrorIs(t, err, down)
	_, err = f.uc.List(t.Context(), user.UserID)
	require.ErrorIs(t, err, down)
}
