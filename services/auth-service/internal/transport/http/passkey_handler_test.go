package http

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/SamPariat/roundup/services/auth-service/internal/domain"
	"github.com/SamPariat/roundup/services/auth-service/internal/domain/domaintest"
	"github.com/SamPariat/roundup/shared/api"
	"github.com/SamPariat/roundup/shared/middleware"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func dataMap(t *testing.T, resp *http.Response) map[string]any {
	t.Helper()

	out := map[string]any{}
	data(t, resp, &out)

	return out
}

// addToken logs userID in and returns the add-passkey token.
func addToken(t *testing.T, h *testAuth, userID string) string {
	t.Helper()

	resp := send(t, h.AuthHandler, call{path: loginFinishPath, body: loginBody(t, h, userID, "phone")})
	require.Equal(t, http.StatusOK, resp.StatusCode)

	token, _ := dataMap(t, resp)["addPasskeyToken"].(string)
	require.NotEmpty(t, token)

	return token
}

type passkeyJSON struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
}

func listPasskeys(t *testing.T, h *testAuth, userID string) []passkeyJSON {
	t.Helper()

	resp := send(t, h.AuthHandler, call{method: http.MethodGet, path: passkeysPath, userID: userID})
	require.Equal(t, http.StatusOK, resp.StatusCode)

	var out struct {
		Passkeys []passkeyJSON `json:"passkeys"`
	}

	data(t, resp, &out)

	return out.Passkeys
}

// addPasskey adds credentialID to userID and returns the finish response.
func addPasskey(t *testing.T, h *testAuth, userID, credentialID string) *http.Response {
	t.Helper()

	challenge := begin(t, h, call{path: addBeginPath, userID: userID, body: `{"addPasskeyToken":"` + addToken(t, h, userID) + `"}`})

	return send(t, h.AuthHandler, call{
		path: addFinishPath, userID: userID,
		body: finishBody(t, challenge, domaintest.Response{ID: credentialID, AAGUID: domaintest.ICloudAAGUID}),
	})
}

func remove(userID, passkeyID, token string) call {
	return call{
		method: http.MethodDelete, path: passkeysPath + "/" + passkeyID, userID: userID,
		header: map[string]string{api.AddPasskeyTokenHeader: token},
	}
}

func revoke(userID string, internal bool) call {
	in := call{path: api.InternalUsersPath + "/" + userID + "/revoke"}
	if internal {
		in.header = map[string]string{middleware.InternalCallerHeader: api.UserService}
	}

	return in
}

// finishers are the two routes that log in, with what each answers.
func finishers(t *testing.T, h *testAuth, web bool) map[string]*http.Response {
	t.Helper()

	signup := send(t, h.AuthHandler, call{path: registerFinishPath, body: signupBody(t, h, "asha", "phone"), web: web})
	require.Equal(t, http.StatusCreated, signup.StatusCode)

	var userID string
	for id := range h.users.Users {
		userID = id
	}

	login := send(t, h.AuthHandler, call{path: loginFinishPath, body: loginBody(t, h, userID, "phone"), web: web})
	require.Equal(t, http.StatusOK, login.StatusCode)

	return map[string]*http.Response{"recoveryCode": signup, "addPasskeyToken": login}
}

func TestFinishNativeGetsTokenInBodyAndNoCookie(t *testing.T) {
	for field, resp := range finishers(t, newTestHandler(t, true), false) {
		body := dataMap(t, resp)

		assert.Nil(t, refreshCookieOf(t, resp))

		for _, key := range []string{"accessToken", "accessTokenExpiresAt", "refreshToken", "refreshTokenExpiresAt", "userID", field} {
			assert.NotEmpty(t, body[key], key)
		}

		assert.NotContains(t, body, "isNewUser")
	}
}

func TestFinishWebGetsCookieAndNoTokenInBody(t *testing.T) {
	for _, secure := range []bool{true, false} {
		for field, resp := range finishers(t, newTestHandler(t, secure), true) {
			body := dataMap(t, resp)
			assert.NotContains(t, body, "refreshToken")
			assert.NotEmpty(t, body["accessToken"])
			assert.NotEmpty(t, body[field])

			expiresAt, err := time.Parse(time.RFC3339, body["refreshTokenExpiresAt"].(string))
			require.NoError(t, err)

			cookie := refreshCookieOf(t, resp)
			require.NotNil(t, cookie)
			assert.NotEmpty(t, cookie.Value)
			assert.Equal(t, "/api/v1/auth", cookie.Path)
			assert.True(t, cookie.HttpOnly)
			assert.Equal(t, secure, cookie.Secure)
			assert.Equal(t, http.SameSiteStrictMode, cookie.SameSite)
			assert.WithinDuration(t, expiresAt, cookie.Expires, time.Second, "expires with the refresh token")
		}
	}
}

func TestRegisterBeginErrors(t *testing.T) {
	h := newTestHandler(t, true)
	signUp(t, h)

	for body, want := range map[string]int{
		`{"name":" ","username":"ravi"}`:    http.StatusBadRequest,
		`{"name":"Ravi","username":"r"}`:    http.StatusBadRequest,
		`{"name":"Ravi","username":"ASHA"}`: http.StatusConflict,
	} {
		resp := send(t, h.AuthHandler, call{path: registerBeginPath, body: body})

		assert.Equal(t, want, resp.StatusCode, body)
	}

	h.users.Err = domain.ErrUserServiceUnavailable
	resp := send(t, h.AuthHandler, call{path: registerBeginPath, body: `{"name":"Ravi","username":"ravi"}`})
	assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
}

func TestRegisterFinishErrors(t *testing.T) {
	h := newTestHandler(t, true)
	body := signupBody(t, h, "asha", "phone")

	h.users.Err = domain.ErrUserServiceUnavailable
	resp := send(t, h.AuthHandler, call{path: registerFinishPath, body: body})
	require.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)

	h.users.Err = nil
	late := signupBody(t, h, "asha", "other")
	resp = send(t, h.AuthHandler, call{path: registerFinishPath, body: body})
	require.Equal(t, http.StatusCreated, resp.StatusCode, "the same request works again")

	resp = send(t, h.AuthHandler, call{path: registerFinishPath, body: body})
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "challenge used")

	resp = send(t, h.AuthHandler, call{path: registerFinishPath, body: late})
	assert.Equal(t, http.StatusConflict, resp.StatusCode, "username taken")

	resp = send(t, h.AuthHandler, call{path: registerFinishPath, body: signupBody(t, h, "ravi", "")})
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "bad passkey")
}

func TestLoginFinishErrors(t *testing.T) {
	h := newTestHandler(t, true)
	user := signUp(t, h)

	for _, body := range []string{
		loginBody(t, h, user.UserID, "other"),
		loginBody(t, h, domaintest.UserID, "phone"),
		finishBody(t, "unknown", domaintest.Response{ID: "phone", UserID: user.UserID}),
	} {
		resp := send(t, h.AuthHandler, call{path: loginFinishPath, body: body})

		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, body)
	}
}

func TestRecovery(t *testing.T) {
	h := newTestHandler(t, true)
	user := signUp(t, h)
	body := `{"recoveryCode":"` + user.RecoveryCode + `"}`

	h.users.Err = domain.ErrUserServiceUnavailable
	resp := send(t, h.AuthHandler, call{path: recoveryBeginPath, body: body})
	require.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)

	h.users.Err = nil

	challenge := begin(t, h, call{path: recoveryBeginPath, body: body})
	resp = send(t, h.AuthHandler, call{path: registerFinishPath, body: finishBody(t, challenge, domaintest.Response{ID: "new"}), web: true})
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	assert.NotNil(t, refreshCookieOf(t, resp))

	out := dataMap(t, resp)
	assert.Equal(t, user.UserID, out["userID"])
	assert.NotEqual(t, user.RecoveryCode, out["recoveryCode"])
	assertLoggedOut(t, h.AuthHandler, user.RefreshToken)

	resp = send(t, h.AuthHandler, call{path: recoveryBeginPath, body: body})
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "the old code is replaced")
}

func TestAddListAndRemovePasskeys(t *testing.T) {
	h := newTestHandler(t, true)
	user := signUp(t, h)

	resp := addPasskey(t, h, user.UserID, "laptop")
	require.Equal(t, http.StatusCreated, resp.StatusCode)

	var added passkeyJSON
	data(t, resp, &added)
	assert.Equal(t, "iCloud Keychain", added.Name)
	assert.Nil(t, added.LastUsedAt)

	list := listPasskeys(t, h, user.UserID)
	require.Len(t, list, 2)
	assert.Equal(t, "Passkey", list[0].Name)
	assert.Equal(t, added.ID, list[1].ID)

	assert.Equal(t, http.StatusConflict, addPasskey(t, h, user.UserID, "laptop").StatusCode, "already registered")

	token := addToken(t, h, user.UserID)
	resp = send(t, h.AuthHandler, remove(user.UserID, added.ID, "wrong"))
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	resp = send(t, h.AuthHandler, remove(user.UserID, uuid.NewString(), token))
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	resp = send(t, h.AuthHandler, remove(user.UserID, added.ID, token))
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
	resp = send(t, h.AuthHandler, remove(user.UserID, list[0].ID, addToken(t, h, user.UserID)))
	assert.Equal(t, http.StatusConflict, resp.StatusCode, "last passkey")
	assert.Len(t, listPasskeys(t, h, user.UserID), 1)
}

func TestListPasskeysIsAnArrayWhenEmpty(t *testing.T) {
	h := newTestHandler(t, true)

	resp := send(t, h.AuthHandler, call{method: http.MethodGet, path: passkeysPath, userID: domaintest.UserID})

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Contains(t, string(body), `"passkeys":[]`)
}

func TestAddErrors(t *testing.T) {
	h := newTestHandler(t, true)
	user := signUp(t, h)
	body := `{"addPasskeyToken":"` + addToken(t, h, user.UserID) + `"}`

	resp := send(t, h.AuthHandler, call{path: addBeginPath, userID: user.UserID, body: `{"addPasskeyToken":"wrong"}`})
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	resp = send(t, h.AuthHandler, call{
		path: addFinishPath, userID: user.UserID,
		body: finishBody(t, "unknown", domaintest.Response{ID: "laptop"}),
	})
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	h.users.Err = domain.ErrUserServiceUnavailable
	resp = send(t, h.AuthHandler, call{path: addBeginPath, userID: user.UserID, body: body})
	assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
}

func TestSignedInRoutesNeedUserID(t *testing.T) {
	for _, in := range []call{
		{path: addBeginPath, body: `{}`},
		{path: addFinishPath, body: `{}`},
		{method: http.MethodGet, path: passkeysPath},
		{method: http.MethodDelete, path: passkeysPath + "/" + domaintest.UserID},
		{method: http.MethodDelete, path: sessionPath},
	} {
		resp := send(t, newTestHandler(t, true).AuthHandler, in)

		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, in.method+" "+in.path)
	}
}

func TestRevokeUser(t *testing.T) {
	h := newTestHandler(t, true)
	user := signUp(t, h)

	resp := send(t, h.AuthHandler, revoke(user.UserID, false))
	require.Equal(t, http.StatusNotFound, resp.StatusCode, "hidden from clients")
	require.Len(t, listPasskeys(t, h, user.UserID), 1)

	for range 2 {
		resp = send(t, h.AuthHandler, revoke(user.UserID, true))
		require.Equal(t, http.StatusNoContent, resp.StatusCode)
	}

	assert.Empty(t, listPasskeys(t, h, user.UserID))
	assertLoggedOut(t, h.AuthHandler, user.RefreshToken)

	resp = send(t, h.AuthHandler, revoke("nonsense", true))
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

func TestDatabaseFailureIsA500(t *testing.T) {
	h := newTestHandler(t, true)
	h.accounts.Err = errors.New("database is down")

	for _, in := range []call{
		{path: loginBeginPath},
		{path: loginFinishPath, body: `{"challengeToken":"a","credential":{}}`},
		{path: recoveryBeginPath, body: `{"recoveryCode":"00000000000000000000000000"}`},
		{method: http.MethodGet, path: passkeysPath, userID: domaintest.UserID},
		revoke(domaintest.UserID, true),
	} {
		resp := send(t, h.AuthHandler, in)

		assert.Equal(t, http.StatusInternalServerError, resp.StatusCode, in.path)
	}
}

// options must reach the client as JSON, not as an encoded string.
func TestOptionsArePassedThrough(t *testing.T) {
	h := newTestHandler(t, true)

	resp := send(t, h.AuthHandler, call{path: loginBeginPath})

	var out struct {
		Options json.RawMessage `json:"options"`
	}

	data(t, resp, &out)
	assert.JSONEq(t, `{"publicKey":{"challenge":"1"}}`, string(out.Options))
}
