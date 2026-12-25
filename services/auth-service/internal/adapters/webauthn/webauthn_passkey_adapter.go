// Package webauthn runs passkey ceremonies with github.com/go-webauthn/webauthn,
// implementing domain.PasskeyAuthenticator. All verification is the library's.
package webauthn

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/SamPariat/roundup/services/auth-service/internal/domain"
	"github.com/SamPariat/roundup/shared/domainerr"
	"github.com/go-webauthn/webauthn/protocol"
	lib "github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
)

const (
	// displayName is what passkey sheets call the app.
	displayName = "Roundup"

	// opaqueOriginPrefix marks an Android app origin, which is not a URL and so
	// is configured apart from the web origins.
	opaqueOriginPrefix = "android:"

	// maxResponseSize is the most a client's passkey response may weigh, in
	// bytes. Real ones are 1 to 5 KB. Parts of a registration are stored without
	// being verified, so without a limit an account could fill the memory of
	// whatever reads its passkeys.
	maxResponseSize = 16 << 10
)

// user is a domain.User as the library sees one.
type user struct {
	id          uuid.UUID
	name        string
	display     string
	credentials []lib.Credential
}

// WebAuthnID is the user handle stored with the passkey: the ID's 16 bytes.
func (u user) WebAuthnID() []byte { return u.id[:] }

// WebAuthnName is the username the passkey is saved under.
func (u user) WebAuthnName() string { return u.name }

// WebAuthnDisplayName is the name shown in the passkey sheet.
func (u user) WebAuthnDisplayName() string { return u.display }

// WebAuthnCredentials are the passkeys a login may use.
func (u user) WebAuthnCredentials() []lib.Credential { return u.credentials }

// WebAuthnPasskeyAdapter implements domain.PasskeyAuthenticator.
type WebAuthnPasskeyAdapter struct {
	webauthn *lib.WebAuthn
}

// NewWebAuthnPasskeyAdapter builds the adapter for the relying party rpID (the
// domain passkeys belong to) and the origins clients may call from.
//
// Passkeys must be discoverable, so a login needs no username, and must verify
// the user, so holding the device is not enough. Attestation is not asked for:
// Roundup accepts any authenticator.
func NewWebAuthnPasskeyAdapter(rpID string, origins []string) (*WebAuthnPasskeyAdapter, error) {
	config := &lib.Config{
		RPID:                  rpID,
		RPDisplayName:         displayName,
		AttestationPreference: protocol.PreferNoAttestation,
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			RequireResidentKey: protocol.ResidentKeyRequired(),
			UserVerification:   protocol.VerificationRequired,
		},
	}

	for _, origin := range origins {
		if strings.HasPrefix(origin, opaqueOriginPrefix) {
			config.RPOpaqueOrigins = append(config.RPOpaqueOrigins, origin)

			continue
		}

		if !usableOrigin(origin, rpID) {
			return nil, fmt.Errorf("configure webauthn: origin %q cannot use passkeys of %q", origin, rpID)
		}

		config.RPOrigins = append(config.RPOrigins, origin)
	}

	webauthn, err := lib.New(config)
	if err != nil {
		return nil, fmt.Errorf("configure webauthn: %w", err)
	}

	return &WebAuthnPasskeyAdapter{webauthn: webauthn}, nil
}

// usableOrigin reports whether browsers let pages on origin use passkeys of
// rpID: they must be on that domain or below it, over https unless local.
func usableOrigin(origin, rpID string) bool {
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}

	host := u.Hostname()
	secure := u.Scheme == "https" || (u.Scheme == "http" && host == "localhost")

	return secure && (host == rpID || strings.HasSuffix(host, "."+rpID))
}

// BeginRegistration returns the options for creating a passkey.
func (a *WebAuthnPasskeyAdapter) BeginRegistration(u domain.User, existing []json.RawMessage) (*domain.Ceremony, error) {
	id, err := uuid.Parse(u.ID)
	if err != nil {
		return nil, fmt.Errorf("invalid user ID %q: %w", u.ID, err)
	}

	credentials, err := decodeCredentials(existing)
	if err != nil {
		return nil, err
	}

	exclusions := make([]protocol.CredentialDescriptor, len(credentials))
	for i := range credentials {
		exclusions[i] = credentials[i].Descriptor()
	}

	creation, session, err := a.webauthn.BeginRegistration(
		user{id: id, name: u.Username, display: u.Name},
		lib.WithExclusions(exclusions),
	)
	if err != nil {
		return nil, fmt.Errorf("begin registration: %w", err)
	}

	return ceremony(creation, session)
}

// FinishRegistration verifies the response of a passkey creation.
func (a *WebAuthnPasskeyAdapter) FinishRegistration(userID string, state, response json.RawMessage) (*domain.Credential, error) {
	id, err := uuid.Parse(userID)
	if err != nil {
		return nil, fmt.Errorf("invalid user ID %q: %w", userID, err)
	}

	session, err := decodeState(state)
	if err != nil {
		return nil, err
	}

	if len(response) > maxResponseSize {
		return nil, domainerr.New(domain.ErrInvalidPasskey, "response too large")
	}

	parsed, err := protocol.ParseCredentialCreationResponseBytes(response)
	if err != nil {
		return nil, invalidPasskey(err)
	}

	credential, err := a.webauthn.CreateCredential(user{id: id}, session, parsed)
	if err != nil {
		return nil, invalidPasskey(err)
	}

	return encodeCredential(credential)
}

// BeginLogin returns the options for a login that names no user.
func (a *WebAuthnPasskeyAdapter) BeginLogin() (*domain.Ceremony, error) {
	assertion, session, err := a.webauthn.BeginDiscoverableLogin()
	if err != nil {
		return nil, fmt.Errorf("begin login: %w", err)
	}

	return ceremony(assertion, session)
}

// FinishLogin verifies a login. Every rejection is the bare ErrInvalidPasskey,
// so the answer does not reveal whether the account or the passkey exists.
func (a *WebAuthnPasskeyAdapter) FinishLogin(
	state, response json.RawMessage,
	credentials domain.CredentialLookup,
) (string, *domain.Credential, error) {
	session, err := decodeState(state)
	if err != nil {
		return "", nil, err
	}

	if len(response) > maxResponseSize {
		return "", nil, domain.ErrInvalidPasskey
	}

	parsed, err := protocol.ParseCredentialRequestResponseBytes(response)
	if err != nil {
		return "", nil, domain.ErrInvalidPasskey
	}

	var (
		userID    string
		lookupErr error
	)

	find := func(_, handle []byte) (lib.User, error) {
		id, err := uuid.FromBytes(handle)
		if err != nil {
			return nil, err
		}

		userID = id.String()

		// Kept apart so a database failure stays a 500, not a rejected passkey.
		var stored []json.RawMessage

		stored, lookupErr = credentials(userID)
		if lookupErr != nil {
			return nil, lookupErr
		}

		decoded, err := decodeCredentials(stored)
		lookupErr = err

		return user{id: id, credentials: decoded}, err
	}

	_, credential, err := a.webauthn.ValidatePasskeyLogin(find, session, parsed)

	if lookupErr != nil {
		return "", nil, lookupErr
	}

	// A sign count that went backwards means the key may have been copied.
	if err != nil || credential.Authenticator.CloneWarning {
		return "", nil, domain.ErrInvalidPasskey
	}

	encoded, err := encodeCredential(credential)
	if err != nil {
		return "", nil, err
	}

	return userID, encoded, nil
}

// AAGUID returns the authenticator model ID, or "" if data holds none.
func (a *WebAuthnPasskeyAdapter) AAGUID(data json.RawMessage) string {
	var credential lib.Credential
	if err := json.Unmarshal(data, &credential); err != nil {
		return ""
	}

	id, err := uuid.FromBytes(credential.Authenticator.AAGUID)
	if err != nil {
		return ""
	}

	return id.String()
}

// ceremony splits a begun ceremony into the client's options and the state
// kept until it finishes.
func ceremony(options any, session *lib.SessionData) (*domain.Ceremony, error) {
	encodedOptions, err := json.Marshal(options)
	if err != nil {
		return nil, fmt.Errorf("encode options: %w", err)
	}

	state, err := json.Marshal(session)
	if err != nil {
		return nil, fmt.Errorf("encode ceremony state: %w", err)
	}

	return &domain.Ceremony{Options: encodedOptions, State: state}, nil
}

// decodeState reads the state ceremony stored.
func decodeState(state json.RawMessage) (lib.SessionData, error) {
	var session lib.SessionData
	if err := json.Unmarshal(state, &session); err != nil {
		return session, fmt.Errorf("decode ceremony state: %w", err)
	}

	return session, nil
}

// encodeCredential returns the record to store. Some of its text comes from the
// client unverified, and Postgres cannot store a NUL in JSONB, so one is refused
// here, before a signup has created its user.
func encodeCredential(credential *lib.Credential) (*domain.Credential, error) {
	data, err := json.Marshal(credential)
	if err != nil {
		return nil, fmt.Errorf("encode credential: %w", err)
	}

	if bytes.Contains(data, []byte(`\u0000`)) {
		return nil, domain.ErrInvalidPasskey
	}

	return &domain.Credential{ID: credential.ID, Data: data}, nil
}

// decodeCredentials reads the records encodeCredential made.
func decodeCredentials(data []json.RawMessage) ([]lib.Credential, error) {
	credentials := make([]lib.Credential, len(data))

	for i, d := range data {
		if err := json.Unmarshal(d, &credentials[i]); err != nil {
			return nil, fmt.Errorf("decode credential: %w", err)
		}
	}

	return credentials, nil
}

// invalidPasskey keeps the library's reason, which names the failed check and
// no secret, so a wrong origin or relying party ID can be told apart.
func invalidPasskey(err error) error {
	return domainerr.New(domain.ErrInvalidPasskey, err.Error())
}
