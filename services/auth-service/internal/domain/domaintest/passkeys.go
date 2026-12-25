package domaintest

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"

	"github.com/SamPariat/roundup/services/auth-service/internal/domain"
)

// ICloudAAGUID is the AAGUID of an iCloud Keychain passkey.
const ICloudAAGUID = "fbfc3007-154e-4ecc-8c0b-6e020557d7bd"

// Response is what the fake PasskeyAuthenticator accepts as a client's
// credential JSON, and what it stores as a passkey's data. No signature is
// checked; the real adapter's tests cover that.
type Response struct {
	// ID is the credential ID.
	ID string `json:"id"`

	// UserID is who a login claims to be.
	UserID string `json:"userID,omitempty"`

	// AAGUID is the authenticator model.
	AAGUID string `json:"aaguid,omitempty"`
}

// JSON encodes the response as a client would send it.
func (r Response) JSON() json.RawMessage {
	b, _ := json.Marshal(r) //nolint:errchkjson // plain strings cannot fail

	return b
}

// Passkeys is a fake domain.PasskeyAuthenticator. It remembers the last
// registration it began.
type Passkeys struct {
	// User is who the last registration was for.
	User domain.User

	// Existing is what the last registration excluded.
	Existing []json.RawMessage

	ceremonies int
}

// BeginRegistration starts a registration whose state names the user.
func (p *Passkeys) BeginRegistration(user domain.User, existing []json.RawMessage) (*domain.Ceremony, error) {
	p.User, p.Existing = user, existing

	return p.ceremony(user.ID), nil
}

// FinishRegistration accepts a response with an ID, for the user begun with.
func (p *Passkeys) FinishRegistration(userID string, state, response json.RawMessage) (*domain.Credential, error) {
	var (
		began string
		r     Response
	)

	if json.Unmarshal(state, &began) != nil || began != userID || json.Unmarshal(response, &r) != nil || r.ID == "" {
		return nil, domain.ErrInvalidPasskey
	}

	return &domain.Credential{ID: []byte(r.ID), Data: response}, nil
}

// BeginLogin starts a login.
func (p *Passkeys) BeginLogin() (*domain.Ceremony, error) { return p.ceremony(""), nil }

// FinishLogin accepts a response naming a passkey its user has.
func (p *Passkeys) FinishLogin(_, response json.RawMessage, credentials domain.CredentialLookup) (string, *domain.Credential, error) {
	var r Response
	if json.Unmarshal(response, &r) != nil {
		return "", nil, domain.ErrInvalidPasskey
	}

	stored, err := credentials(r.UserID)
	if err != nil {
		return "", nil, err
	}

	if !slices.ContainsFunc(stored, func(data json.RawMessage) bool {
		var s Response

		return json.Unmarshal(data, &s) == nil && s.ID == r.ID
	}) {
		return "", nil, domain.ErrInvalidPasskey
	}

	return r.UserID, &domain.Credential{ID: []byte(r.ID), Data: response}, nil
}

// AAGUID returns the stored response's AAGUID.
func (p *Passkeys) AAGUID(data json.RawMessage) string {
	var r Response
	if json.Unmarshal(data, &r) != nil {
		return ""
	}

	return r.AAGUID
}

func (p *Passkeys) ceremony(state string) *domain.Ceremony {
	p.ceremonies++
	encoded, _ := json.Marshal(state) //nolint:errchkjson // a string cannot fail

	return &domain.Ceremony{
		Options: json.RawMessage(`{"publicKey":{"challenge":"` + strconv.Itoa(p.ceremonies) + `"}}`),
		State:   encoded,
	}
}

// UserDirectory is a fake domain.UserDirectory holding users by ID. Err, when
// set, fails every call.
type UserDirectory struct {
	Users map[string]domain.User
	Err   error
}

// NewUserDirectory returns a directory with no users.
func NewUserDirectory() *UserDirectory { return &UserDirectory{Users: map[string]domain.User{}} }

// UsernameAvailable reports whether no user has username.
func (f *UserDirectory) UsernameAvailable(_ context.Context, username string) (bool, error) {
	if f.Err != nil {
		return false, f.Err
	}

	for _, u := range f.Users {
		if u.Username == username {
			return false, nil
		}
	}

	return true, nil
}

// CreateUser stores user unless the ID exists or another has the username.
func (f *UserDirectory) CreateUser(ctx context.Context, user domain.User) error {
	if f.Err != nil {
		return f.Err
	}

	if _, ok := f.Users[user.ID]; ok {
		return nil
	}

	if available, err := f.UsernameAvailable(ctx, user.Username); err != nil || !available {
		return domain.ErrUsernameTaken
	}

	f.Users[user.ID] = user

	return nil
}

// User returns the stored user.
func (f *UserDirectory) User(_ context.Context, userID string) (*domain.User, error) {
	if f.Err != nil {
		return nil, f.Err
	}

	u, ok := f.Users[userID]
	if !ok {
		return nil, domain.ErrUserServiceUnavailable
	}

	return &u, nil
}
