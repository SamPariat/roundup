package domaintest

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/SamPariat/roundup/services/auth-service/internal/domain"
)

// Accounts is an in-memory domain.ChallengeRepository and
// domain.AccountRepository. Its transactions check everything before changing
// anything, so a failed one changes nothing.
type Accounts struct {
	// Challenges are the unused challenges, keyed by string(token hash).
	Challenges map[string]domain.Challenge

	// Codes is the recovery code hash of each account.
	Codes map[string][]byte

	// Sessions receives the sessions the transactions start.
	Sessions *SessionRepo

	// Err, when set, fails every call, like a database that is down.
	Err error

	clock    *Clock
	passkeys []storedPasskey
	nextID   int
}

type storedPasskey struct {
	domain.Passkey

	userID       string
	credentialID []byte
}

// NewAccounts returns a store with no accounts, sharing clock with sessions.
func NewAccounts(clock *Clock, sessions *SessionRepo) *Accounts {
	a := &Accounts{Challenges: map[string]domain.Challenge{}, Codes: map[string][]byte{}, Sessions: sessions, clock: clock}
	// Logging out everywhere also cancels the user's challenges.
	sessions.onRevokeAll = a.deleteChallenges

	return a
}

func (a *Accounts) deleteChallenges(userID string) {
	maps.DeleteFunc(a.Challenges, func(_ string, c domain.Challenge) bool { return c.UserID == userID })
}

// Create stores a challenge and deletes expired ones.
func (a *Accounts) Create(_ context.Context, hash []byte, challenge domain.Challenge) error {
	if a.Err != nil {
		return a.Err
	}

	maps.DeleteFunc(a.Challenges, func(_ string, c domain.Challenge) bool { return !a.clock.Now().Before(c.ExpiresAt) })
	a.Challenges[string(hash)] = challenge

	return nil
}

// Find returns a copy of the challenge.
func (a *Accounts) Find(_ context.Context, hash []byte) (*domain.Challenge, error) {
	if a.Err != nil {
		return nil, a.Err
	}

	c, ok := a.Challenges[string(hash)]
	if !ok {
		return nil, domain.ErrInvalidChallenge
	}

	return &c, nil
}

// Passkeys returns userID's passkeys in the order they were added.
func (a *Accounts) Passkeys(_ context.Context, userID string) ([]domain.Passkey, error) {
	if a.Err != nil {
		return nil, a.Err
	}

	var out []domain.Passkey

	for _, p := range a.passkeys {
		if p.userID == userID {
			out = append(out, p.Passkey)
		}
	}

	return out, nil
}

// UserByRecoveryCode returns whose code has this hash.
func (a *Accounts) UserByRecoveryCode(_ context.Context, hash []byte) (string, error) {
	if a.Err != nil {
		return "", a.Err
	}

	for userID, code := range a.Codes {
		if bytes.Equal(code, hash) {
			return userID, nil
		}
	}

	return "", domain.ErrInvalidRecoveryCode
}

// CreateAccount stores a new account.
func (a *Accounts) CreateAccount(_ context.Context, account domain.NewAccount) error {
	if err := a.check(account.ChallengeHash, domain.ChallengeSignup); err != nil {
		return err
	}

	if a.registered(account.Credential.ID) {
		return domain.ErrPasskeyRegistered
	}

	delete(a.Challenges, string(account.ChallengeHash))
	a.addPasskey(account.UserID, account.Credential)
	a.Codes[account.UserID] = account.CodeHash
	a.Sessions.Add(account.UserID, account.Session)

	return nil
}

// Login records a passkey's use, starts a session and stores the add token.
func (a *Accounts) Login(_ context.Context, login domain.Login) error {
	if a.Err != nil {
		return a.Err
	}

	if _, ok := a.Codes[login.UserID]; !ok {
		return domain.ErrInvalidPasskey
	}

	if err := a.check(login.ChallengeHash, domain.ChallengeLogin); err != nil {
		return err
	}

	i := slices.IndexFunc(a.passkeys, func(p storedPasskey) bool {
		return p.userID == login.UserID && bytes.Equal(p.credentialID, login.Credential.ID)
	})
	if i < 0 {
		return domain.ErrInvalidPasskey
	}

	now := a.clock.Now()
	a.passkeys[i].Data, a.passkeys[i].LastUsedAt = login.Credential.Data, &now
	delete(a.Challenges, string(login.ChallengeHash))
	a.Sessions.Add(login.UserID, login.Session)
	a.Challenges[string(login.AddTokenHash)] = login.AddToken

	return nil
}

// AddPasskey stores another passkey.
func (a *Accounts) AddPasskey(_ context.Context, add domain.PasskeyAddition) (*domain.Passkey, error) {
	if a.Err != nil {
		return nil, a.Err
	}

	if _, ok := a.Codes[add.UserID]; !ok {
		return nil, domain.ErrInvalidChallenge
	}

	if err := a.check(add.ChallengeHash, domain.ChallengeAdd); err != nil {
		return nil, err
	}

	if err := a.check(add.AddTokenHash, domain.ChallengeAddToken); err != nil {
		return nil, err
	}

	if a.registered(add.Credential.ID) {
		return nil, domain.ErrPasskeyRegistered
	}

	delete(a.Challenges, string(add.ChallengeHash))
	delete(a.Challenges, string(add.AddTokenHash))
	passkey := a.addPasskey(add.UserID, add.Credential)

	return &passkey, nil
}

// RemovePasskey deletes one of several passkeys.
func (a *Accounts) RemovePasskey(ctx context.Context, userID, passkeyID string, tokenHash []byte) error {
	if err := a.check(tokenHash, domain.ChallengeAddToken); err != nil {
		return err
	}

	i := slices.IndexFunc(a.passkeys, func(p storedPasskey) bool { return p.userID == userID && p.ID == passkeyID })
	if i < 0 {
		return domain.ErrPasskeyNotFound
	}

	if mine, err := a.Passkeys(ctx, userID); err != nil || len(mine) == 1 {
		return domain.ErrLastPasskey
	}

	a.deleteChallenges(userID)
	a.passkeys = slices.Delete(a.passkeys, i, i+1)

	return nil
}

// Recover replaces everything that can log in to the account.
func (a *Accounts) Recover(ctx context.Context, recovery domain.Recovery) error {
	if a.Err != nil {
		return a.Err
	}

	if code, ok := a.Codes[recovery.UserID]; !ok || !bytes.Equal(code, recovery.OldCodeHash) {
		return domain.ErrInvalidRecoveryCode
	}

	if err := a.check(recovery.ChallengeHash, domain.ChallengeRecovery); err != nil {
		return err
	}

	// The account's own passkeys go first, so only another's can be in the way.
	if slices.ContainsFunc(a.passkeys, func(p storedPasskey) bool {
		return p.userID != recovery.UserID && bytes.Equal(p.credentialID, recovery.Credential.ID)
	}) {
		return domain.ErrPasskeyRegistered
	}

	if err := a.removeAccess(ctx, recovery.UserID); err != nil {
		return err
	}

	a.Codes[recovery.UserID] = recovery.NewCodeHash
	a.addPasskey(recovery.UserID, recovery.Credential)
	a.Sessions.Add(recovery.UserID, recovery.Session)

	return nil
}

// Revoke removes the account.
func (a *Accounts) Revoke(ctx context.Context, userID string) error {
	if a.Err != nil {
		return a.Err
	}

	delete(a.Codes, userID)

	return a.removeAccess(ctx, userID)
}

func (a *Accounts) removeAccess(ctx context.Context, userID string) error {
	a.passkeys = slices.DeleteFunc(a.passkeys, func(p storedPasskey) bool { return p.userID == userID })

	return a.Sessions.RevokeAll(ctx, userID)
}

func (a *Accounts) check(hash []byte, kind domain.ChallengeKind) error {
	if a.Err != nil {
		return a.Err
	}

	if c, ok := a.Challenges[string(hash)]; !ok || c.Kind != kind {
		return domain.ErrInvalidChallenge
	}

	return nil
}

func (a *Accounts) registered(credentialID []byte) bool {
	return slices.ContainsFunc(a.passkeys, func(p storedPasskey) bool { return bytes.Equal(p.credentialID, credentialID) })
}

func (a *Accounts) addPasskey(userID string, credential domain.Credential) domain.Passkey {
	a.nextID++
	passkey := domain.Passkey{ID: fmt.Sprintf("00000000-0000-0000-0000-%012d", a.nextID), Data: credential.Data, CreatedAt: a.clock.Now()}
	a.passkeys = append(a.passkeys, storedPasskey{Passkey: passkey, userID: userID, credentialID: credential.ID})

	return passkey
}
