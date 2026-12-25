package webauthn

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/SamPariat/roundup/services/auth-service/internal/domain"
	"github.com/descope/virtualwebauthn"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	rpID          = "localhost"
	origin        = "http://localhost:8081"
	androidOrigin = "android:apk-key-hash:pNiP5iKyQ8JwgGOaKA1zGPUPJIS-0H1xKCQcfIoGLck"
	userID        = "7dc92d84-1950-43d6-b676-debacf84d830"
)

var testUser = domain.User{ID: userID, Username: "asha", Name: "Asha Rao"}

// device is a software authenticator holding one passkey.
type device struct {
	rp            virtualwebauthn.RelyingParty
	authenticator virtualwebauthn.Authenticator
	credential    virtualwebauthn.Credential
}

func newDevice(t *testing.T) *device {
	t.Helper()

	id := uuid.MustParse(userID)

	return &device{
		rp:            virtualwebauthn.RelyingParty{ID: rpID, Name: "Roundup", Origin: origin},
		authenticator: virtualwebauthn.NewAuthenticatorWithOptions(virtualwebauthn.AuthenticatorOptions{UserHandle: id[:]}),
		credential:    virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2),
	}
}

func (d *device) create(t *testing.T, c *domain.Ceremony) json.RawMessage {
	t.Helper()

	options, err := virtualwebauthn.ParseAttestationOptions(string(c.Options))
	require.NoError(t, err)

	return json.RawMessage(virtualwebauthn.CreateAttestationResponse(d.rp, d.authenticator, d.credential, *options))
}

func (d *device) get(t *testing.T, c *domain.Ceremony) json.RawMessage {
	t.Helper()

	options, err := virtualwebauthn.ParseAssertionOptions(string(c.Options))
	require.NoError(t, err)

	return json.RawMessage(virtualwebauthn.CreateAssertionResponse(d.rp, d.authenticator, d.credential, *options))
}

func newAdapter(t *testing.T) *WebAuthnPasskeyAdapter {
	t.Helper()

	a, err := NewWebAuthnPasskeyAdapter(rpID, []string{origin, androidOrigin})
	require.NoError(t, err)

	return a
}

func register(t *testing.T, a *WebAuthnPasskeyAdapter, d *device) *domain.Credential {
	t.Helper()

	ceremony, err := a.BeginRegistration(testUser, nil)
	require.NoError(t, err)
	credential, err := a.FinishRegistration(userID, ceremony.State, d.create(t, ceremony))
	require.NoError(t, err)

	return credential
}

func stored(credentials ...*domain.Credential) domain.CredentialLookup {
	return func(string) ([]json.RawMessage, error) {
		data := make([]json.RawMessage, len(credentials))
		for i, c := range credentials {
			data[i] = c.Data
		}

		return data, nil
	}
}

func logIn(t *testing.T, a *WebAuthnPasskeyAdapter, d *device, lookup domain.CredentialLookup) (string, *domain.Credential, error) {
	t.Helper()

	ceremony, err := a.BeginLogin()
	require.NoError(t, err)

	return a.FinishLogin(ceremony.State, d.get(t, ceremony), lookup)
}

func TestRegistrationOptions(t *testing.T) {
	a, d := newAdapter(t), newDevice(t)
	existing := register(t, a, d)

	ceremony, err := a.BeginRegistration(testUser, []json.RawMessage{existing.Data})
	require.NoError(t, err)

	var options struct {
		PublicKey struct {
			RP   struct{ ID, Name string }
			User struct{ ID, Name, DisplayName string }

			Attestation            string
			AuthenticatorSelection struct{ ResidentKey, UserVerification string }
			ExcludeCredentials     []struct{ ID string }
		}
	}

	require.NoError(t, json.Unmarshal(ceremony.Options, &options))
	pk := options.PublicKey
	assert.Equal(t, rpID, pk.RP.ID)
	assert.Equal(t, "Roundup", pk.RP.Name)
	assert.Equal(t, "asha", pk.User.Name)
	assert.Equal(t, "Asha Rao", pk.User.DisplayName)
	assert.Equal(t, "fckthBlQQ9a2dt66z4TYMA", pk.User.ID, "the user handle is the ID's 16 bytes")
	assert.Equal(t, "none", pk.Attestation)
	assert.Equal(t, "required", pk.AuthenticatorSelection.ResidentKey)
	assert.Equal(t, "required", pk.AuthenticatorSelection.UserVerification)
	assert.Len(t, pk.ExcludeCredentials, 1)
}

func TestRegisterThenLogIn(t *testing.T) {
	a, d := newAdapter(t), newDevice(t)
	d.authenticator.Aaguid = [16]byte(uuid.MustParse("fbfc3007-154e-4ecc-8c0b-6e020557d7bd"))
	credential := register(t, a, d)

	assert.Equal(t, d.credential.ID, credential.ID)
	assert.Equal(t, "fbfc3007-154e-4ecc-8c0b-6e020557d7bd", a.AAGUID(credential.Data))

	d.credential.Counter = 5
	got, used, err := logIn(t, a, d, stored(credential))
	require.NoError(t, err)
	assert.Equal(t, userID, got)
	assert.Equal(t, credential.ID, used.ID)
	assert.JSONEq(t, "5", signCount(t, used.Data))
}

// Synced passkeys report a count of zero every time.
func TestLogInWithoutSignCount(t *testing.T) {
	a, d := newAdapter(t), newDevice(t)
	credential := register(t, a, d)

	for range 2 {
		_, used, err := logIn(t, a, d, stored(credential))
		require.NoError(t, err)

		credential = used
	}
}

func TestAndroidOrigin(t *testing.T) {
	a, d := newAdapter(t), newDevice(t)
	d.rp.Origin = androidOrigin
	credential := register(t, a, d)

	_, _, err := logIn(t, a, d, stored(credential))

	assert.NoError(t, err)
}

func TestFinishRegistrationRejects(t *testing.T) {
	for name, change := range map[string]func(d *device){
		"WrongOrigin":     func(d *device) { d.rp.Origin = "https://evil.example" },
		"WrongRPID":       func(d *device) { d.rp.ID = "evil.example" },
		"UserNotVerified": func(d *device) { d.authenticator.Options.UserNotVerified = true },
		"UserNotPresent":  func(d *device) { d.authenticator.Options.UserNotPresent = true },
	} {
		t.Run(name, func(t *testing.T) {
			a, d := newAdapter(t), newDevice(t)
			change(d)

			ceremony, err := a.BeginRegistration(testUser, nil)
			require.NoError(t, err)

			_, err = a.FinishRegistration(userID, ceremony.State, d.create(t, ceremony))

			assert.ErrorIs(t, err, domain.ErrInvalidPasskey)
		})
	}
}

func TestFinishRegistrationRejectsAnotherCeremonyAndUser(t *testing.T) {
	a, d := newAdapter(t), newDevice(t)
	first, err := a.BeginRegistration(testUser, nil)
	require.NoError(t, err)
	second, err := a.BeginRegistration(testUser, nil)
	require.NoError(t, err)

	response := d.create(t, first)

	_, err = a.FinishRegistration(userID, second.State, response)
	require.ErrorIs(t, err, domain.ErrInvalidPasskey, "another challenge")

	_, err = a.FinishRegistration(uuid.NewString(), first.State, response)
	require.ErrorIs(t, err, domain.ErrInvalidPasskey, "another user")

	for _, junk := range []string{``, `null`, `{}`, `[1]`, `{"id":"a"}`} {
		_, err = a.FinishRegistration(userID, first.State, json.RawMessage(junk))
		assert.ErrorIs(t, err, domain.ErrInvalidPasskey, junk)
	}
}

func TestFinishLoginRejects(t *testing.T) {
	for name, change := range map[string]func(d *device){
		"WrongOrigin":     func(d *device) { d.rp.Origin = "https://evil.example" },
		"WrongRPID":       func(d *device) { d.rp.ID = "evil.example" },
		"UserNotVerified": func(d *device) { d.authenticator.Options.UserNotVerified = true },
		"WrongKey":        func(d *device) { d.credential.Key = virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2).Key },
		"UnknownPasskey":  func(d *device) { d.credential = virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2) },
		"NoUserHandle":    func(d *device) { d.authenticator.Options.UserHandle = nil },
		"BadUserHandle":   func(d *device) { d.authenticator.Options.UserHandle = []byte("short") },
		"BackupFlag":      func(d *device) { d.authenticator.Options.BackupEligible = true },
	} {
		t.Run(name, func(t *testing.T) {
			a, d := newAdapter(t), newDevice(t)
			credential := register(t, a, d)
			change(d)

			_, _, err := logIn(t, a, d, stored(credential))

			assert.Equal(t, domain.ErrInvalidPasskey, err, "bare, so nothing is revealed")
		})
	}
}

// An account that does not exist answers like a passkey that is not on it.
func TestFinishLoginUnknownAccount(t *testing.T) {
	a, d := newAdapter(t), newDevice(t)
	register(t, a, d)

	_, _, err := logIn(t, a, d, stored())

	assert.Equal(t, domain.ErrInvalidPasskey, err)
}

func TestFinishLoginRefusesClonedAuthenticator(t *testing.T) {
	a, d := newAdapter(t), newDevice(t)
	credential := register(t, a, d)
	d.credential.Counter = 5
	_, used, err := logIn(t, a, d, stored(credential))
	require.NoError(t, err)

	for _, count := range []uint32{5, 4, 0} {
		d.credential.Counter = count

		_, _, err = logIn(t, a, d, stored(used))

		assert.ErrorIs(t, err, domain.ErrInvalidPasskey, "count %d", count)
	}
}

func TestFinishLoginRejectsReplayAndJunk(t *testing.T) {
	a, d := newAdapter(t), newDevice(t)
	credential := register(t, a, d)
	first, err := a.BeginLogin()
	require.NoError(t, err)
	second, err := a.BeginLogin()
	require.NoError(t, err)

	_, _, err = a.FinishLogin(second.State, d.get(t, first), stored(credential))
	require.ErrorIs(t, err, domain.ErrInvalidPasskey, "another challenge")

	for _, junk := range []string{``, `null`, `{}`, `"x"`} {
		_, _, err = a.FinishLogin(first.State, json.RawMessage(junk), stored(credential))
		assert.ErrorIs(t, err, domain.ErrInvalidPasskey, junk)
	}
}

// A database failure must not look like a bad passkey.
func TestFinishLoginPassesLookupErrorOn(t *testing.T) {
	a, d := newAdapter(t), newDevice(t)
	register(t, a, d)

	down := errors.New("database is down")

	_, _, err := logIn(t, a, d, func(string) ([]json.RawMessage, error) { return nil, down })

	require.ErrorIs(t, err, down)
	assert.NotErrorIs(t, err, domain.ErrInvalidPasskey)
}

func TestBrokenStoredDataIsNotABadPasskey(t *testing.T) {
	a, d := newAdapter(t), newDevice(t)
	register(t, a, d)

	broken := []json.RawMessage{json.RawMessage(`[]`)}

	_, _, err := logIn(t, a, d, func(string) ([]json.RawMessage, error) { return broken, nil })
	require.Error(t, err)
	require.NotErrorIs(t, err, domain.ErrInvalidPasskey)

	_, err = a.BeginRegistration(testUser, broken)
	require.Error(t, err)
	assert.Empty(t, a.AAGUID(broken[0]))
}

func TestNewRejectsBadSettings(t *testing.T) {
	for name, tt := range map[string]struct {
		rpID    string
		origins []string
	}{
		"BadRPID":             {"https://roundup.example", []string{origin}},
		"NoWebOrigin":         {rpID, []string{androidOrigin}},
		"UnknownOpaqueOrigin": {rpID, []string{origin, "android:other:abc"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := NewWebAuthnPasskeyAdapter(tt.rpID, tt.origins)

			assert.Error(t, err)
		})
	}
}

func signCount(t *testing.T, data json.RawMessage) string {
	t.Helper()

	var credential struct {
		Authenticator struct{ SignCount json.Number }
	}

	require.NoError(t, json.Unmarshal(data, &credential))

	return credential.Authenticator.SignCount.String()
}
