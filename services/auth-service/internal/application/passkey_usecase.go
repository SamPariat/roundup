package application

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/SamPariat/roundup/services/auth-service/internal/domain"
	"github.com/SamPariat/roundup/shared/profile"
	"github.com/google/uuid"
)

// PasskeyUseCase handles everything that logs in to an account: signing up,
// logging in, recovering, managing passkeys and removing them all.
//
// Every ceremony is two calls. begin issues a challenge; finish checks it,
// verifies the passkey and uses the challenge up in the same transaction as
// what it stores.
type PasskeyUseCase struct {
	challenges domain.ChallengeRepository
	accounts   domain.AccountRepository
	users      domain.UserDirectory
	passkeys   domain.PasskeyAuthenticator
	issuer     *TokenIssuer
	now        func() time.Time
}

// NewPasskeyUseCase constructs a PasskeyUseCase.
func NewPasskeyUseCase(
	challenges domain.ChallengeRepository,
	accounts domain.AccountRepository,
	users domain.UserDirectory,
	passkeys domain.PasskeyAuthenticator,
	issuer *TokenIssuer,
) *PasskeyUseCase {
	return &PasskeyUseCase{challenges: challenges, accounts: accounts, users: users, passkeys: passkeys, issuer: issuer, now: time.Now}
}

// BeginSignup starts a signup. The new user's ID is chosen here, because the
// passkey is bound to it. The username is only checked, not reserved.
func (u *PasskeyUseCase) BeginSignup(ctx context.Context, name, username string) (*domain.IssuedChallenge, error) {
	name, err := profile.Name(name)
	if err != nil {
		return nil, err
	}

	username, err = profile.Username(username)
	if err != nil {
		return nil, err
	}

	available, err := u.users.UsernameAvailable(ctx, username)
	if err != nil {
		return nil, err
	}

	if !available {
		return nil, domain.ErrUsernameTaken
	}

	user := domain.User{ID: uuid.NewString(), Username: username, Name: name}

	return u.beginRegistration(ctx, user, nil, domain.Challenge{
		Kind:   domain.ChallengeSignup,
		UserID: user.ID,
		Data:   domain.ChallengeData{Username: username, Name: name},
	})
}

// FinishRegistration verifies a new passkey and finishes the signup or the
// recovery its challenge belongs to, returning a session and a recovery code.
//
// A signup creates the user in user-service before storing anything here. That
// is idempotent by ID and the challenge is still unused, so after a failure the
// same request works again.
func (u *PasskeyUseCase) FinishRegistration(ctx context.Context, token string, response json.RawMessage) (*domain.SignupResult, error) {
	challengeHash := hashToken(token)

	challenge, err := u.findChallenge(ctx, challengeHash, domain.ChallengeSignup, domain.ChallengeRecovery)
	if err != nil {
		return nil, err
	}

	credential, err := u.passkeys.FinishRegistration(challenge.UserID, challenge.Data.State, response)
	if err != nil {
		return nil, err
	}

	code, codeHash, err := newRecoveryCode()
	if err != nil {
		return nil, err
	}

	refresh, session, err := u.issuer.newSession()
	if err != nil {
		return nil, err
	}

	if challenge.Kind == domain.ChallengeRecovery {
		err = u.accounts.Recover(ctx, domain.Recovery{
			ChallengeHash: challengeHash,
			UserID:        challenge.UserID,
			OldCodeHash:   challenge.Data.CodeHash,
			NewCodeHash:   codeHash,
			Credential:    *credential,
			Session:       session,
		})
	} else {
		err = u.createAccount(ctx, challenge, domain.NewAccount{
			ChallengeHash: challengeHash,
			UserID:        challenge.UserID,
			Credential:    *credential,
			CodeHash:      codeHash,
			Session:       session,
		})
	}

	if err != nil {
		return nil, err
	}

	pair, err := u.issuer.pair(challenge.UserID, refresh, session.ExpiresAt)
	if err != nil {
		return nil, err
	}

	return &domain.SignupResult{TokenPair: *pair, UserID: challenge.UserID, RecoveryCode: code}, nil
}

// createAccount creates the user in user-service, then stores the account.
func (u *PasskeyUseCase) createAccount(ctx context.Context, challenge *domain.Challenge, account domain.NewAccount) error {
	user := domain.User{ID: account.UserID, Username: challenge.Data.Username, Name: challenge.Data.Name}
	if err := u.users.CreateUser(ctx, user); err != nil {
		return err
	}

	return u.accounts.CreateAccount(ctx, account)
}

// BeginLogin starts a login. It asks for nothing, so it cannot reveal whether
// an account exists.
func (u *PasskeyUseCase) BeginLogin(ctx context.Context) (*domain.IssuedChallenge, error) {
	ceremony, err := u.passkeys.BeginLogin()
	if err != nil {
		return nil, err
	}

	return u.issue(ctx, ceremony, domain.Challenge{Kind: domain.ChallengeLogin})
}

// FinishLogin verifies a passkey and starts a session. It also issues the
// add-passkey token, since this is the proof that the user holds a passkey now.
func (u *PasskeyUseCase) FinishLogin(ctx context.Context, token string, response json.RawMessage) (*domain.LoginResult, error) {
	challengeHash := hashToken(token)

	challenge, err := u.findChallenge(ctx, challengeHash, domain.ChallengeLogin)
	if err != nil {
		return nil, err
	}

	userID, credential, err := u.passkeys.FinishLogin(challenge.Data.State, response, func(userID string) ([]json.RawMessage, error) {
		return u.credentialsOf(ctx, userID)
	})
	if err != nil {
		return nil, err
	}

	addToken, addTokenHash, err := newToken()
	if err != nil {
		return nil, err
	}

	refresh, session, err := u.issuer.newSession()
	if err != nil {
		return nil, err
	}

	addExpiresAt := u.now().Add(domain.AddPasskeyTokenTTL)

	err = u.accounts.Login(ctx, domain.Login{
		ChallengeHash: challengeHash,
		UserID:        userID,
		Credential:    *credential,
		Session:       session,
		AddTokenHash:  addTokenHash,
		AddToken:      domain.Challenge{Kind: domain.ChallengeAddToken, UserID: userID, ExpiresAt: addExpiresAt},
	})
	if err != nil {
		return nil, err
	}

	pair, err := u.issuer.pair(userID, refresh, session.ExpiresAt)
	if err != nil {
		return nil, err
	}

	return &domain.LoginResult{TokenPair: *pair, UserID: userID, AddPasskeyToken: addToken, AddPasskeyTokenExpiresAt: addExpiresAt}, nil
}

// BeginAdd starts adding a passkey to userID. The add-passkey token is checked
// but not used up, so closing the passkey sheet does not force another login.
func (u *PasskeyUseCase) BeginAdd(ctx context.Context, userID, addToken string) (*domain.IssuedChallenge, error) {
	addTokenHash := hashToken(addToken)
	if err := u.checkAddToken(ctx, userID, addTokenHash); err != nil {
		return nil, err
	}

	user, err := u.users.User(ctx, userID)
	if err != nil {
		return nil, err
	}

	existing, err := u.credentialsOf(ctx, userID)
	if err != nil {
		return nil, err
	}

	return u.beginRegistration(ctx, *user, existing, domain.Challenge{
		Kind:   domain.ChallengeAdd,
		UserID: userID,
		Data:   domain.ChallengeData{AddTokenHash: addTokenHash},
	})
}

// FinishAdd verifies the new passkey and stores it, using up the add-passkey
// token that started the ceremony.
func (u *PasskeyUseCase) FinishAdd(ctx context.Context, userID, token string, response json.RawMessage) (*domain.PasskeyInfo, error) {
	challengeHash := hashToken(token)

	challenge, err := u.findChallenge(ctx, challengeHash, domain.ChallengeAdd)
	if err != nil {
		return nil, err
	}

	if challenge.UserID != userID {
		return nil, domain.ErrInvalidChallenge
	}

	// The token may have expired since the add began.
	if err := u.checkAddToken(ctx, userID, challenge.Data.AddTokenHash); err != nil {
		return nil, err
	}

	credential, err := u.passkeys.FinishRegistration(userID, challenge.Data.State, response)
	if err != nil {
		return nil, err
	}

	passkey, err := u.accounts.AddPasskey(ctx, domain.PasskeyAddition{
		ChallengeHash: challengeHash,
		AddTokenHash:  challenge.Data.AddTokenHash,
		UserID:        userID,
		Credential:    *credential,
	})
	if err != nil {
		return nil, err
	}

	info := u.info(*passkey)

	return &info, nil
}

// List returns userID's passkeys, oldest first.
func (u *PasskeyUseCase) List(ctx context.Context, userID string) ([]domain.PasskeyInfo, error) {
	passkeys, err := u.accounts.Passkeys(ctx, userID)
	if err != nil {
		return nil, err
	}

	infos := make([]domain.PasskeyInfo, len(passkeys))
	for i, p := range passkeys {
		infos[i] = u.info(p)
	}

	return infos, nil
}

// Remove deletes one of userID's passkeys. It needs a fresh add-passkey token,
// so a stolen access token cannot remove the owner's passkeys.
func (u *PasskeyUseCase) Remove(ctx context.Context, userID, passkeyID, addToken string) error {
	addTokenHash := hashToken(addToken)
	if err := u.checkAddToken(ctx, userID, addTokenHash); err != nil {
		return err
	}

	return u.accounts.RemovePasskey(ctx, userID, passkeyID, addTokenHash)
}

// RevokeAccount removes everything that can log in to userID, for account
// deletion. Access tokens already issued work until they expire.
func (u *PasskeyUseCase) RevokeAccount(ctx context.Context, userID string) error {
	return u.accounts.Revoke(ctx, userID)
}

// info describes p to its owner.
func (u *PasskeyUseCase) info(p domain.Passkey) domain.PasskeyInfo {
	return domain.PasskeyInfo{
		ID:         p.ID,
		Name:       domain.PasskeyName(u.passkeys.AAGUID(p.Data)),
		CreatedAt:  p.CreatedAt,
		LastUsedAt: p.LastUsedAt,
	}
}

// credentialsOf returns the Credential data of userID's passkeys.
func (u *PasskeyUseCase) credentialsOf(ctx context.Context, userID string) ([]json.RawMessage, error) {
	passkeys, err := u.accounts.Passkeys(ctx, userID)
	if err != nil {
		return nil, err
	}

	data := make([]json.RawMessage, len(passkeys))
	for i, p := range passkeys {
		data[i] = p.Data
	}

	return data, nil
}

// beginRegistration starts creating a passkey and issues its challenge.
func (u *PasskeyUseCase) beginRegistration(
	ctx context.Context,
	user domain.User,
	existing []json.RawMessage,
	challenge domain.Challenge,
) (*domain.IssuedChallenge, error) {
	ceremony, err := u.passkeys.BeginRegistration(user, existing)
	if err != nil {
		return nil, err
	}

	return u.issue(ctx, ceremony, challenge)
}

// issue stores challenge with the ceremony's state under a new token.
func (u *PasskeyUseCase) issue(ctx context.Context, ceremony *domain.Ceremony, challenge domain.Challenge) (*domain.IssuedChallenge, error) {
	token, hash, err := newToken()
	if err != nil {
		return nil, err
	}

	challenge.Data.State = ceremony.State
	challenge.ExpiresAt = u.now().Add(domain.ChallengeTTL)

	if err := u.challenges.Create(ctx, hash, challenge); err != nil {
		return nil, err
	}

	return &domain.IssuedChallenge{Token: token, Options: ceremony.Options}, nil
}

// findChallenge returns the unexpired challenge of one of kinds. It does not
// use it up: that happens in the transaction that acts on it.
func (u *PasskeyUseCase) findChallenge(ctx context.Context, hash []byte, kinds ...domain.ChallengeKind) (*domain.Challenge, error) {
	challenge, err := u.challenges.Find(ctx, hash)
	if err != nil {
		return nil, err
	}

	if !slices.Contains(kinds, challenge.Kind) || !u.now().Before(challenge.ExpiresAt) {
		return nil, domain.ErrInvalidChallenge
	}

	return challenge, nil
}

// checkAddToken accepts an unexpired add-passkey token issued to userID.
func (u *PasskeyUseCase) checkAddToken(ctx context.Context, userID string, hash []byte) error {
	token, err := u.findChallenge(ctx, hash, domain.ChallengeAddToken)
	if err != nil {
		return err
	}

	if token.UserID != userID {
		return domain.ErrInvalidChallenge
	}

	return nil
}
