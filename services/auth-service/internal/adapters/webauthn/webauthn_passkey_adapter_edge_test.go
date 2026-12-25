package webauthn

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/SamPariat/roundup/services/auth-service/internal/domain"
	"github.com/descope/virtualwebauthn"
	"github.com/go-webauthn/webauthn/protocol/webauthncbor"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// credentialJSON is a client's response, open for tampering.
type credentialJSON struct {
	Type     string         `json:"type"`
	ID       string         `json:"id"`
	RawID    string         `json:"rawId"`
	Response map[string]any `json:"response"`
}

func decodeResponse(t *testing.T, response json.RawMessage) credentialJSON {
	t.Helper()

	var c credentialJSON
	require.NoError(t, json.Unmarshal(response, &c))

	return c
}

func (c credentialJSON) encode(t *testing.T) json.RawMessage {
	t.Helper()

	b, err := json.Marshal(c)
	require.NoError(t, err)

	return b
}

func (c credentialJSON) bytes(t *testing.T, field string) []byte {
	t.Helper()

	encoded, ok := c.Response[field].(string)
	require.True(t, ok, field)

	b, err := base64.RawURLEncoding.DecodeString(encoded)
	require.NoError(t, err)

	return b
}

func (c credentialJSON) set(field string, value []byte) {
	c.Response[field] = base64.RawURLEncoding.EncodeToString(value)
}

func (c credentialJSON) editClientData(t *testing.T, key string, value any) {
	t.Helper()

	var data map[string]any
	require.NoError(t, json.Unmarshal(c.bytes(t, "clientDataJSON"), &data))
	data[key] = value

	b, err := json.Marshal(data)
	require.NoError(t, err)
	c.set("clientDataJSON", b)
}

// resign signs an edited assertion again, as a client holding the key could, so
// that only the check of what was edited can refuse it.
func (d *device) resign(t *testing.T, c credentialJSON) {
	t.Helper()

	clientData := sha256.Sum256(c.bytes(t, "clientDataJSON"))
	digest := sha256.Sum256(append(c.bytes(t, "authenticatorData"), clientData[:]...))
	signature, err := d.credential.Key.Sign(digest[:])
	require.NoError(t, err)
	c.set("signature", signature)
}

func TestFinishLoginRejectsTampering(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, d *device, c credentialJSON){
		"Signature": func(t *testing.T, _ *device, c credentialJSON) {
			signature := c.bytes(t, "signature")
			signature[len(signature)-1] ^= 1
			c.set("signature", signature)
		},
		"ClientDataAfterSigning": func(t *testing.T, _ *device, c credentialJSON) {
			c.editClientData(t, "extra", "1")
		},
		"SignCountAfterSigning": func(t *testing.T, _ *device, c credentialJSON) {
			data := c.bytes(t, "authenticatorData")
			data[len(data)-1] ^= 1
			c.set("authenticatorData", data)
		},
		"CrossOrigin": func(t *testing.T, d *device, c credentialJSON) {
			c.editClientData(t, "crossOrigin", true)
			d.resign(t, c)
		},
		"Framed": func(t *testing.T, d *device, c credentialJSON) {
			c.editClientData(t, "crossOrigin", true)
			c.editClientData(t, "topOrigin", "https://evil.example")
			d.resign(t, c)
		},
		"TopOriginAlone": func(t *testing.T, d *device, c credentialJSON) {
			c.editClientData(t, "topOrigin", "https://evil.example")
			d.resign(t, c)
		},
		"CreationType": func(t *testing.T, d *device, c credentialJSON) {
			c.editClientData(t, "type", "webauthn.create")
			d.resign(t, c)
		},
		"NoUserPresence": func(t *testing.T, d *device, c credentialJSON) {
			data := c.bytes(t, "authenticatorData")
			data[sha256.Size] &^= 0x01
			c.set("authenticatorData", data)
			d.resign(t, c)
		},
	} {
		t.Run(name, func(t *testing.T) {
			a, d := newAdapter(t), newDevice(t)
			credential := register(t, a, d)
			ceremony, err := a.BeginLogin()
			require.NoError(t, err)

			response := decodeResponse(t, d.get(t, ceremony))
			d.resign(t, response)
			_, _, err = a.FinishLogin(ceremony.State, response.encode(t), stored(credential))
			require.NoError(t, err, "re-signing alone is accepted")

			change(t, d, response)
			_, _, err = a.FinishLogin(ceremony.State, response.encode(t), stored(credential))

			assert.Equal(t, domain.ErrInvalidPasskey, err)
		})
	}
}

// Browsers send attestation "none" as asked; the software authenticator only
// signs "packed", so this rewrites what it made.
func withoutAttestation(t *testing.T, response json.RawMessage) credentialJSON {
	t.Helper()

	c := decodeResponse(t, response)

	var object map[string]any
	require.NoError(t, webauthncbor.Unmarshal(c.bytes(t, "attestationObject"), &object))
	object["fmt"], object["attStmt"] = "none", map[string]any{}

	b, err := webauthncbor.Marshal(object)
	require.NoError(t, err)
	c.set("attestationObject", b)

	return c
}

func TestRegistrationWithoutAttestation(t *testing.T) {
	for name, tt := range map[string]struct {
		key   string
		value any
		want  error
	}{
		"Accepted":    {},
		"CrossOrigin": {"crossOrigin", true, domain.ErrInvalidPasskey},
		"LoginType":   {"type", "webauthn.get", domain.ErrInvalidPasskey},
		"WrongOrigin": {"origin", "http://localhost:9999", domain.ErrInvalidPasskey},
		"HTTPS":       {"origin", "https://localhost:8081", domain.ErrInvalidPasskey},
	} {
		t.Run(name, func(t *testing.T) {
			a, d := newAdapter(t), newDevice(t)
			ceremony, err := a.BeginRegistration(testUser, nil)
			require.NoError(t, err)

			response := withoutAttestation(t, d.create(t, ceremony))
			if tt.key != "" {
				response.editClientData(t, tt.key, tt.value)
			}

			_, err = a.FinishRegistration(userID, ceremony.State, response.encode(t))

			assert.ErrorIs(t, err, tt.want)
		})
	}
}

// A response is no use at the other kind of ceremony.
func TestResponsesDoNotCrossCeremonies(t *testing.T) {
	a, d := newAdapter(t), newDevice(t)
	credential := register(t, a, d)
	registration, err := a.BeginRegistration(testUser, nil)
	require.NoError(t, err)
	login, err := a.BeginLogin()
	require.NoError(t, err)

	_, _, err = a.FinishLogin(login.State, d.create(t, registration), stored(credential))
	require.ErrorIs(t, err, domain.ErrInvalidPasskey)

	_, err = a.FinishRegistration(userID, registration.State, d.get(t, login))
	assert.ErrorIs(t, err, domain.ErrInvalidPasskey)
}

func TestFinishLoginRejectsAnotherAccountsUserHandle(t *testing.T) {
	a, d, other := newAdapter(t), newDevice(t), newDevice(t)
	otherID := uuid.New()
	other.authenticator.Options.UserHandle = otherID[:]

	mine := register(t, a, d)
	ceremony, err := a.BeginRegistration(domain.User{ID: otherID.String(), Username: "ravi", Name: "Ravi"}, nil)
	require.NoError(t, err)
	theirs, err := a.FinishRegistration(otherID.String(), ceremony.State, other.create(t, ceremony))
	require.NoError(t, err)

	lookup := func(id string) ([]json.RawMessage, error) {
		return map[string][]json.RawMessage{userID: {mine.Data}, otherID.String(): {theirs.Data}}[id], nil
	}

	d.authenticator.Options.UserHandle = otherID[:]
	_, _, err = logIn(t, a, d, lookup)

	assert.Equal(t, domain.ErrInvalidPasskey, err)
}

// An Android origin is matched whole, and only when configured.
func TestUnconfiguredAndroidOriginIsRefused(t *testing.T) {
	webOnly, err := NewWebAuthnPasskeyAdapter(rpID, []string{origin})
	require.NoError(t, err)

	for name, tt := range map[string]struct {
		adapter *WebAuthnPasskeyAdapter
		origin  string
	}{
		"NoneConfigured": {webOnly, androidOrigin},
		"AnotherApp":     {newAdapter(t), "android:apk-key-hash:AAAAiKyQ8JwgGOaKA1zGPUPJIS-0H1xKCQcfIoGLck"},
		"OtherCase":      {newAdapter(t), strings.ToLower(androidOrigin)},
		"Prefix":         {newAdapter(t), androidOrigin[:len(androidOrigin)-1]},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDevice(t)
			d.rp.Origin = tt.origin
			ceremony, err := tt.adapter.BeginRegistration(testUser, nil)
			require.NoError(t, err)

			_, err = tt.adapter.FinishRegistration(userID, ceremony.State, d.create(t, ceremony))

			assert.ErrorIs(t, err, domain.ErrInvalidPasskey)
		})
	}
}

func TestOversizedAndMalformedCredentials(t *testing.T) {
	a := newAdapter(t)
	registration, err := a.BeginRegistration(testUser, nil)
	require.NoError(t, err)
	login, err := a.BeginLogin()
	require.NoError(t, err)

	huge := strings.Repeat("A", 3<<20)
	deep := strings.Repeat("[", 100000) + strings.Repeat("]", 100000)

	for name, junk := range map[string]string{
		"Huge":      `{"type":"public-key","id":"` + huge + `","rawId":"` + huge + `","response":{"clientDataJSON":"` + huge + `"}}`,
		"Deep":      deep,
		"NotJSON":   `not json`,
		"Truncated": `{"type":"public-key"`,
		"NullParts": `{"type":"public-key","id":null,"rawId":null,"response":null}`,
		"EmptyParts": `{"type":"public-key","id":"YQ","rawId":"YQ","response":` +
			`{"clientDataJSON":"","attestationObject":"","authenticatorData":"","signature":"","userHandle":""}}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := a.FinishRegistration(userID, registration.State, json.RawMessage(junk))
			require.ErrorIs(t, err, domain.ErrInvalidPasskey)

			_, _, err = a.FinishLogin(login.State, json.RawMessage(junk), stored())
			assert.ErrorIs(t, err, domain.ErrInvalidPasskey)
		})
	}
}

func TestUserNotPresentCannotLogIn(t *testing.T) {
	a, d := newAdapter(t), newDevice(t)
	credential := register(t, a, d)
	d.authenticator = virtualwebauthn.NewAuthenticatorWithOptions(virtualwebauthn.AuthenticatorOptions{
		UserHandle: d.authenticator.Options.UserHandle, UserNotPresent: true,
	})

	_, _, err := logIn(t, a, d, stored(credential))

	assert.Equal(t, domain.ErrInvalidPasskey, err)
}

// The library verifies neither the extra authenticatorData nor the transports,
// but both are stored with the passkey, so an otherwise valid response must not
// smuggle in megabytes or text that Postgres cannot hold.
func TestFinishRegistrationRejectsUnstorableExtras(t *testing.T) {
	a, d := newAdapter(t), newDevice(t)

	for name, edit := range map[string]func(c credentialJSON){
		"Oversized": func(c credentialJSON) { c.set("authenticatorData", make([]byte, maxResponseSize)) },
		"NUL":       func(c credentialJSON) { c.Response["transports"] = []string{"internal\x00"} },
	} {
		t.Run(name, func(t *testing.T) {
			ceremony, err := a.BeginRegistration(testUser, nil)
			require.NoError(t, err)

			response := d.create(t, ceremony)
			edited := decodeResponse(t, response)
			edit(edited)

			_, err = a.FinishRegistration(userID, ceremony.State, edited.encode(t))
			require.ErrorIs(t, err, domain.ErrInvalidPasskey)

			_, err = a.FinishRegistration(userID, ceremony.State, response)
			assert.NoError(t, err, "valid without the edit")
		})
	}
}

// A wrong origin would only show once a user tries to sign up.
func TestNewRejectsOriginsPasskeysCannotUse(t *testing.T) {
	for _, bad := range []string{
		"roundup.example", "*", "https://other.example", "https://notroundup.example", "http://roundup.example", "ftp://roundup.example",
	} {
		_, err := NewWebAuthnPasskeyAdapter("roundup.example", []string{bad})
		require.Error(t, err, bad)
	}

	_, err := NewWebAuthnPasskeyAdapter("roundup.example", []string{"https://roundup.example", "https://app.roundup.example", androidOrigin})
	assert.NoError(t, err)
}
