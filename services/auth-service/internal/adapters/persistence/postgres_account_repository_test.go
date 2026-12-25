package persistence

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/SamPariat/roundup/services/auth-service/internal/domain"
	"github.com/SamPariat/roundup/shared/postgres/postgrestest"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// otherUserID is a second account.
const otherUserID = "0f0c4a52-4a57-4c0e-9d0f-2f1f6a1c9b11"

type repos struct {
	pool       *pgxpool.Pool
	accounts   *PostgresAccountRepository
	challenges *PostgresChallengeRepository
	sessions   *PostgresSessionRepository
}

func newRepos(t *testing.T) *repos {
	t.Helper()

	pool := postgrestest.New(t, migrationsDir)

	return &repos{
		pool:       pool,
		accounts:   NewPostgresAccountRepository(pool),
		challenges: NewPostgresChallengeRepository(pool),
		sessions:   NewPostgresSessionRepository(pool),
	}
}

func credential(id string) domain.Credential {
	return domain.Credential{ID: []byte(id), Data: json.RawMessage(`{"id": "` + id + `"}`)}
}

func session(token string) domain.NewSession {
	return domain.NewSession{TokenHash: hash(token), ExpiresAt: time.Now().Add(time.Hour)}
}

// challenge stores a challenge and returns its token hash.
func (r *repos) challenge(t *testing.T, name string, kind domain.ChallengeKind, userID string) []byte {
	t.Helper()

	require.NoError(t, r.challenges.Create(t.Context(), hash(name),
		domain.Challenge{Kind: kind, UserID: userID, ExpiresAt: time.Now().Add(time.Minute)}))

	return hash(name)
}

// signUp creates an account with one passkey, named like its session token.
func (r *repos) signUp(t *testing.T, userID, name string) {
	t.Helper()

	require.NoError(t, r.accounts.CreateAccount(t.Context(), domain.NewAccount{
		ChallengeHash: r.challenge(t, "signup-"+name, domain.ChallengeSignup, userID),
		UserID:        userID,
		Credential:    credential(name),
		CodeHash:      hash("code-" + name),
		Session:       session(name),
	}))
}

func (r *repos) login(t *testing.T, userID, passkey, name string) domain.Login {
	t.Helper()

	return domain.Login{
		ChallengeHash: r.challenge(t, "login-"+name, domain.ChallengeLogin, ""),
		UserID:        userID,
		Credential:    credential(passkey),
		Session:       session(name),
		AddTokenHash:  hash("token-" + name),
		AddToken:      domain.Challenge{Kind: domain.ChallengeAddToken, UserID: userID, ExpiresAt: time.Now().Add(time.Minute)},
	}
}

func (r *repos) addition(t *testing.T, userID, passkey, name string) domain.PasskeyAddition {
	t.Helper()

	return domain.PasskeyAddition{
		ChallengeHash: r.challenge(t, "add-"+name, domain.ChallengeAdd, userID),
		AddTokenHash:  r.challenge(t, "addtoken-"+name, domain.ChallengeAddToken, userID),
		UserID:        userID,
		Credential:    credential(passkey),
	}
}

func (r *repos) recovery(t *testing.T, userID, oldCode, name string) domain.Recovery {
	t.Helper()

	return domain.Recovery{
		ChallengeHash: r.challenge(t, "recovery-"+name, domain.ChallengeRecovery, userID),
		UserID:        userID,
		OldCodeHash:   hash(oldCode),
		NewCodeHash:   hash("code-" + name),
		Credential:    credential(name),
		Session:       session(name),
	}
}

func (r *repos) passkeys(t *testing.T, userID string) []domain.Passkey {
	t.Helper()

	passkeys, err := r.accounts.Passkeys(t.Context(), userID)
	require.NoError(t, err)

	return passkeys
}

func (r *repos) revoked(t *testing.T, token string) bool {
	t.Helper()

	stored, err := r.sessions.FindRefreshToken(t.Context(), hash(token))
	require.NoError(t, err)

	return stored.SessionRevoked
}

func (r *repos) liveSessions(t *testing.T, userID string) int {
	t.Helper()

	var n int
	require.NoError(t, r.pool.QueryRow(t.Context(),
		`SELECT COUNT(*) FROM sessions WHERE user_id = $1 AND revoked_at IS NULL`, userID).Scan(&n))

	return n
}

func TestChallengeCreateFindAndCleanup(t *testing.T) {
	ctx := t.Context()
	r := newRepos(t)
	expires := time.Now().Add(time.Minute).Truncate(time.Microsecond)
	want := domain.Challenge{
		Kind:      domain.ChallengeRecovery,
		UserID:    userID,
		ExpiresAt: expires,
		Data:      domain.ChallengeData{State: json.RawMessage(`{"a":1}`), Username: "asha", Name: "Asha", CodeHash: hash("c"), AddTokenHash: hash("t")},
	}

	require.NoError(t, r.challenges.Create(ctx, hash("old"), domain.Challenge{Kind: domain.ChallengeLogin, ExpiresAt: time.Now().Add(-time.Minute)}))
	require.NoError(t, r.challenges.Create(ctx, hash("new"), want))

	got, err := r.challenges.Find(ctx, hash("new"))
	require.NoError(t, err)
	assert.True(t, expires.Equal(got.ExpiresAt))
	assert.JSONEq(t, `{"a":1}`, string(got.Data.State))

	got.ExpiresAt, got.Data.State = want.ExpiresAt, want.Data.State
	assert.Equal(t, &want, got)

	_, err = r.challenges.Find(ctx, hash("old"))
	assert.ErrorIs(t, err, domain.ErrInvalidChallenge, "expired rows are deleted on create")
}

func TestCreateAccount(t *testing.T) {
	ctx := t.Context()
	r := newRepos(t)
	r.signUp(t, userID, "phone")

	passkeys := r.passkeys(t, userID)
	require.Len(t, passkeys, 1)
	assert.JSONEq(t, `{"id":"phone"}`, string(passkeys[0].Data))
	assert.Nil(t, passkeys[0].LastUsedAt)
	assert.False(t, r.revoked(t, "phone"))

	got, err := r.accounts.UserByRecoveryCode(ctx, hash("code-phone"))
	require.NoError(t, err)
	assert.Equal(t, userID, got)

	_, err = r.accounts.UserByRecoveryCode(ctx, hash("other"))
	require.ErrorIs(t, err, domain.ErrInvalidRecoveryCode)

	_, err = r.challenges.Find(ctx, hash("signup-phone"))
	require.ErrorIs(t, err, domain.ErrInvalidChallenge, "used up")

	// A passkey already stored rolls the whole signup back.
	account := domain.NewAccount{
		ChallengeHash: r.challenge(t, "signup-again", domain.ChallengeSignup, otherUserID),
		UserID:        otherUserID, Credential: credential("phone"), CodeHash: hash("code-2"), Session: session("again"),
	}
	require.ErrorIs(t, r.accounts.CreateAccount(ctx, account), domain.ErrPasskeyRegistered)
	assert.Zero(t, r.liveSessions(t, otherUserID))
	_, err = r.challenges.Find(ctx, hash("signup-again"))
	assert.NoError(t, err, "the challenge is still usable")
}

func TestLogin(t *testing.T) {
	ctx := t.Context()
	r := newRepos(t)
	r.signUp(t, userID, "phone")
	login := r.login(t, userID, "phone", "second")
	login.Credential.Data = json.RawMessage(`{"count": 2}`)

	require.NoError(t, r.accounts.Login(ctx, login))

	passkey := r.passkeys(t, userID)[0]
	assert.JSONEq(t, `{"count":2}`, string(passkey.Data))
	assert.NotNil(t, passkey.LastUsedAt)
	assert.False(t, r.revoked(t, "second"))

	token, err := r.challenges.Find(ctx, hash("token-second"))
	require.NoError(t, err)
	assert.Equal(t, domain.ChallengeAddToken, token.Kind)
	assert.Equal(t, userID, token.UserID)

	require.ErrorIs(t, r.accounts.Login(ctx, login), domain.ErrInvalidChallenge, "used")

	gone := r.login(t, userID, "removed", "third")
	require.ErrorIs(t, r.accounts.Login(ctx, gone), domain.ErrInvalidPasskey)

	nobody := r.login(t, otherUserID, "phone", "fourth")
	require.ErrorIs(t, r.accounts.Login(ctx, nobody), domain.ErrInvalidPasskey, "no account")
	assert.Equal(t, 2, r.liveSessions(t, userID))
}

func TestAddAndRemovePasskey(t *testing.T) {
	ctx := t.Context()
	r := newRepos(t)
	r.signUp(t, userID, "phone")
	r.signUp(t, otherUserID, "theirs")

	added, err := r.accounts.AddPasskey(ctx, r.addition(t, userID, "laptop", "1"))
	require.NoError(t, err)

	passkeys := r.passkeys(t, userID)
	require.Len(t, passkeys, 2)
	assert.Equal(t, *added, passkeys[1], "oldest first")

	_, err = r.accounts.AddPasskey(ctx, r.addition(t, userID, "theirs", "2"))
	require.ErrorIs(t, err, domain.ErrPasskeyRegistered)
	_, err = r.challenges.Find(ctx, hash("addtoken-2"))
	require.NoError(t, err, "rolled back")

	token := r.challenge(t, "remove", domain.ChallengeAddToken, userID)
	theirs := r.passkeys(t, otherUserID)[0].ID

	require.ErrorIs(t, r.accounts.RemovePasskey(ctx, userID, theirs, token), domain.ErrPasskeyNotFound)
	require.ErrorIs(t, r.accounts.RemovePasskey(ctx, userID, "nonsense", token), domain.ErrPasskeyNotFound)
	require.NoError(t, r.accounts.RemovePasskey(ctx, userID, added.ID, token), "a 404 leaves the token")
	require.ErrorIs(t, r.accounts.RemovePasskey(ctx, userID, passkeys[0].ID, token), domain.ErrInvalidChallenge)

	token = r.challenge(t, "remove-last", domain.ChallengeAddToken, userID)
	require.ErrorIs(t, r.accounts.RemovePasskey(ctx, userID, passkeys[0].ID, token), domain.ErrLastPasskey)
	assert.Len(t, r.passkeys(t, userID), 1)
	_, err = r.challenges.Find(ctx, token)
	assert.NoError(t, err, "a 409 leaves the token")
}

// A thief who logged in with a stolen passkey holds an add-passkey token, so
// locking them out must cancel it, and any add they already began.
func TestLockingOutCancelsPendingAdds(t *testing.T) {
	for name, lockOut := range map[string]func(r *repos) error{
		"RemovePasskey": func(r *repos) error {
			return r.accounts.RemovePasskey(t.Context(), userID, r.passkeys(t, userID)[1].ID, r.challenge(t, "owner", domain.ChallengeAddToken, userID))
		},
		"RevokeAll": func(r *repos) error { return r.sessions.RevokeAll(t.Context(), userID) },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRepos(t)
			r.signUp(t, userID, "phone")
			_, err := r.accounts.AddPasskey(t.Context(), r.addition(t, userID, "stolen", "stolen"))
			require.NoError(t, err)

			thief := r.addition(t, userID, "thief", "thief")
			bystander := r.challenge(t, "bystander", domain.ChallengeAddToken, otherUserID)

			require.NoError(t, lockOut(r))

			_, err = r.accounts.AddPasskey(t.Context(), thief)
			require.ErrorIs(t, err, domain.ErrInvalidChallenge)
			_, err = r.challenges.Find(t.Context(), thief.AddTokenHash)
			require.ErrorIs(t, err, domain.ErrInvalidChallenge, "the token cannot start another add")
			_, err = r.challenges.Find(t.Context(), bystander)
			assert.NoError(t, err, "other accounts are untouched")
		})
	}
}

func TestRecover(t *testing.T) {
	ctx := t.Context()
	r := newRepos(t)
	r.signUp(t, userID, "phone")
	r.signUp(t, otherUserID, "theirs")
	token := r.challenge(t, "thief-token", domain.ChallengeAddToken, userID)
	login := r.challenge(t, "open-login", domain.ChallengeLogin, "")
	recovery := r.recovery(t, userID, "code-phone", "new")

	require.NoError(t, r.accounts.Recover(ctx, recovery))

	passkeys := r.passkeys(t, userID)
	require.Len(t, passkeys, 1)
	assert.JSONEq(t, `{"id":"new"}`, string(passkeys[0].Data))
	assert.True(t, r.revoked(t, "phone"))
	assert.False(t, r.revoked(t, "new"))
	assert.False(t, r.revoked(t, "theirs"))
	assert.Len(t, r.passkeys(t, otherUserID), 1)

	_, err := r.challenges.Find(ctx, token)
	require.ErrorIs(t, err, domain.ErrInvalidChallenge)
	_, err = r.challenges.Find(ctx, login)
	require.NoError(t, err, "a login challenge belongs to nobody yet")
	_, err = r.accounts.UserByRecoveryCode(ctx, hash("code-phone"))
	require.ErrorIs(t, err, domain.ErrInvalidRecoveryCode)

	again := r.recovery(t, userID, "code-phone", "late")
	require.ErrorIs(t, r.accounts.Recover(ctx, again), domain.ErrInvalidRecoveryCode)
}

func TestRevoke(t *testing.T) {
	ctx := t.Context()
	r := newRepos(t)
	r.signUp(t, userID, "phone")
	r.signUp(t, otherUserID, "theirs")
	token := r.challenge(t, "token", domain.ChallengeAddToken, userID)

	require.NoError(t, r.accounts.Revoke(ctx, userID))
	require.NoError(t, r.accounts.Revoke(ctx, userID), "idempotent")

	assert.Empty(t, r.passkeys(t, userID))
	assert.True(t, r.revoked(t, "phone"))
	_, err := r.accounts.UserByRecoveryCode(ctx, hash("code-phone"))
	require.ErrorIs(t, err, domain.ErrInvalidRecoveryCode)
	_, err = r.challenges.Find(ctx, token)
	require.ErrorIs(t, err, domain.ErrInvalidChallenge)
	assert.Len(t, r.passkeys(t, otherUserID), 1)
	assert.False(t, r.revoked(t, "theirs"))
}

func TestAccountRepositoryRejectsBadUserID(t *testing.T) {
	r := newRepos(t)

	require.Error(t, r.accounts.Revoke(t.Context(), "nonsense"))
	_, err := r.accounts.Passkeys(t.Context(), "nonsense")
	assert.Error(t, err)
}

// race runs both at once and returns their errors.
func race(first, second func() error) (error, error) {
	start := make(chan struct{})
	results := [2]chan error{make(chan error, 1), make(chan error, 1)}

	for i, fn := range []func() error{first, second} {
		go func() {
			<-start

			results[i] <- fn()
		}()
	}

	close(start)

	return <-results[0], <-results[1]
}

// raceRounds is how often each race runs, so both orders happen.
const raceRounds = 25

// newAccountID gives each round of a race its own account in one database.
func (r *repos) newAccountID(t *testing.T, name string) string {
	t.Helper()

	id := uuid.NewString()
	r.signUp(t, id, name)

	return id
}

// A login finishing as the owner recovers must leave nothing of its own behind.
func TestLoginRacingRecovery(t *testing.T) {
	ctx := t.Context()
	r := newRepos(t)

	for range raceRounds {
		name := uuid.NewString()
		id := r.newAccountID(t, name)
		login := r.login(t, id, name, "login"+name)
		recovery := r.recovery(t, id, "code-"+name, "new"+name)

		loginErr, recoveryErr := race(
			func() error { return r.accounts.Login(ctx, login) },
			func() error { return r.accounts.Recover(ctx, recovery) },
		)

		require.NoError(t, recoveryErr)

		if loginErr != nil {
			require.ErrorIs(t, loginErr, domain.ErrInvalidPasskey)
		}

		require.Equal(t, 1, r.liveSessions(t, id), "only the recovery's session")
		require.Len(t, r.passkeys(t, id), 1)
		_, err := r.challenges.Find(ctx, login.AddTokenHash)
		require.ErrorIs(t, err, domain.ErrInvalidChallenge, "no add token survives")
	}
}

func TestAddRacingRecovery(t *testing.T) {
	ctx := t.Context()
	r := newRepos(t)

	for range raceRounds {
		name := uuid.NewString()
		id := r.newAccountID(t, name)
		addition := r.addition(t, id, "thief"+name, name)
		recovery := r.recovery(t, id, "code-"+name, "new"+name)

		addErr, recoveryErr := race(
			func() error {
				_, err := r.accounts.AddPasskey(ctx, addition)

				return err
			},
			func() error { return r.accounts.Recover(ctx, recovery) },
		)

		require.NoError(t, recoveryErr)

		if addErr != nil {
			require.ErrorIs(t, addErr, domain.ErrInvalidChallenge)
		}

		passkeys := r.passkeys(t, id)
		require.Len(t, passkeys, 1)
		require.JSONEq(t, `{"id":"new`+name+`"}`, string(passkeys[0].Data))
	}
}

// Both delete the same two challenge rows, so without the account lock they
// could deadlock. Either order is fine; an error other than a refused add is not.
func TestAddRacingRevokeAll(t *testing.T) {
	r := newRepos(t)

	for i := range raceRounds {
		name := fmt.Sprintf("revokeall-%d", i)
		uid := r.newAccountID(t, name)
		addition := r.addition(t, uid, "new-"+name, name)

		addErr, revokeErr := race(
			func() error {
				_, err := r.accounts.AddPasskey(t.Context(), addition)

				return err
			},
			func() error { return r.sessions.RevokeAll(t.Context(), uid) },
		)

		require.NoError(t, revokeErr)

		if addErr != nil {
			require.ErrorIs(t, addErr, domain.ErrInvalidChallenge)
		}

		assert.Zero(t, r.liveSessions(t, uid))
	}
}

func TestLoginRacingRevoke(t *testing.T) {
	ctx := t.Context()
	r := newRepos(t)

	for range raceRounds {
		name := uuid.NewString()
		id := r.newAccountID(t, name)
		login := r.login(t, id, name, "login"+name)

		loginErr, revokeErr := race(
			func() error { return r.accounts.Login(ctx, login) },
			func() error { return r.accounts.Revoke(ctx, id) },
		)

		require.NoError(t, revokeErr)

		if loginErr != nil {
			require.ErrorIs(t, loginErr, domain.ErrInvalidPasskey)
		}

		require.Zero(t, r.liveSessions(t, id))
	}
}

func TestOneChallengeFinishesOnce(t *testing.T) {
	ctx := t.Context()
	r := newRepos(t)

	for range raceRounds {
		name := uuid.NewString()
		id := r.newAccountID(t, name)
		first := r.login(t, id, name, "first"+name)
		second := first
		second.Session, second.AddTokenHash = session("second"+name), hash("second-token"+name)

		a, b := race(
			func() error { return r.accounts.Login(ctx, first) },
			func() error { return r.accounts.Login(ctx, second) },
		)

		requireOneSuccess(t, a, b, domain.ErrInvalidChallenge)
		require.Equal(t, 2, r.liveSessions(t, id), "signup's and one login's")
	}
}

func TestOneSignupChallengeCreatesOneAccount(t *testing.T) {
	ctx := t.Context()
	r := newRepos(t)

	for range raceRounds {
		name, id := uuid.NewString(), uuid.NewString()
		account := domain.NewAccount{
			ChallengeHash: r.challenge(t, name, domain.ChallengeSignup, id),
			UserID:        id, Credential: credential("a" + name), CodeHash: hash("a" + name), Session: session("a" + name),
		}
		other := account
		other.Credential, other.CodeHash, other.Session = credential("b"+name), hash("b"+name), session("b"+name)

		a, b := race(
			func() error { return r.accounts.CreateAccount(ctx, account) },
			func() error { return r.accounts.CreateAccount(ctx, other) },
		)

		requireOneSuccess(t, a, b, domain.ErrInvalidChallenge)
		require.Len(t, r.passkeys(t, id), 1)
	}
}

func TestOneRecoveryCodeRecoversOnce(t *testing.T) {
	ctx := t.Context()
	r := newRepos(t)

	for range raceRounds {
		name := uuid.NewString()
		id := r.newAccountID(t, name)
		first := r.recovery(t, id, "code-"+name, "first"+name)
		second := r.recovery(t, id, "code-"+name, "second"+name)

		a, b := race(
			func() error { return r.accounts.Recover(ctx, first) },
			func() error { return r.accounts.Recover(ctx, second) },
		)

		requireOneSuccess(t, a, b, domain.ErrInvalidRecoveryCode)
		require.Equal(t, 1, r.liveSessions(t, id))
		require.Len(t, r.passkeys(t, id), 1)
	}
}

func TestRemovalsNeverRemoveTheLastPasskey(t *testing.T) {
	ctx := t.Context()
	r := newRepos(t)

	for range raceRounds {
		name := uuid.NewString()
		id := r.newAccountID(t, name)
		_, err := r.accounts.AddPasskey(ctx, r.addition(t, id, "laptop"+name, name))
		require.NoError(t, err)

		passkeys := r.passkeys(t, id)
		firstToken := r.challenge(t, "first"+name, domain.ChallengeAddToken, id)
		secondToken := r.challenge(t, "second"+name, domain.ChallengeAddToken, id)

		a, b := race(
			func() error { return r.accounts.RemovePasskey(ctx, id, passkeys[0].ID, firstToken) },
			func() error { return r.accounts.RemovePasskey(ctx, id, passkeys[1].ID, secondToken) },
		)

		// The first removal cancels the other's token.
		requireOneSuccess(t, a, b, domain.ErrInvalidChallenge)
		require.Len(t, r.passkeys(t, id), 1)
	}
}

func requireOneSuccess(t *testing.T, a, b, loser error) {
	t.Helper()

	if a == nil {
		require.ErrorIs(t, b, loser)

		return
	}

	require.ErrorIs(t, a, loser)
	require.NoError(t, b)
}

// The code is replaced first, so a later failure must put it back.
func TestRecoverWithSomeoneElsesPasskeyRollsBack(t *testing.T) {
	ctx := t.Context()
	r := newRepos(t)
	r.signUp(t, userID, "phone")
	r.signUp(t, otherUserID, "theirs")
	recovery := r.recovery(t, userID, "code-phone", "new")
	recovery.Credential = credential("theirs")

	require.ErrorIs(t, r.accounts.Recover(ctx, recovery), domain.ErrPasskeyRegistered)

	got, err := r.accounts.UserByRecoveryCode(ctx, hash("code-phone"))
	require.NoError(t, err, "the old code still works")
	assert.Equal(t, userID, got)
	passkeys := r.passkeys(t, userID)
	require.Len(t, passkeys, 1)
	assert.JSONEq(t, `{"id":"phone"}`, string(passkeys[0].Data))
	assert.False(t, r.revoked(t, "phone"))
	_, err = r.challenges.Find(ctx, recovery.ChallengeHash)
	assert.NoError(t, err)
}

// A login that names another account's passkey starts nothing.
func TestLoginWithSomeoneElsesPasskey(t *testing.T) {
	r := newRepos(t)
	r.signUp(t, userID, "phone")
	r.signUp(t, otherUserID, "theirs")
	login := r.login(t, userID, "theirs", "second")

	require.ErrorIs(t, r.accounts.Login(t.Context(), login), domain.ErrInvalidPasskey)

	assert.Equal(t, 1, r.liveSessions(t, userID))
	assert.Nil(t, r.passkeys(t, otherUserID)[0].LastUsedAt)
	_, err := r.challenges.Find(t.Context(), login.AddTokenHash)
	assert.ErrorIs(t, err, domain.ErrInvalidChallenge)
}
