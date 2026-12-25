package http

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SamPariat/roundup/services/auth-service/internal/application"
	"github.com/SamPariat/roundup/services/auth-service/internal/domain"
	"github.com/SamPariat/roundup/services/auth-service/internal/domain/domaintest"
	"github.com/SamPariat/roundup/shared/serviceclient"
	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type call struct {
	method     string // POST when empty
	path, body string
	web        bool
	cookie     string
	userID     string // X-User-ID, set by the gateway
	header     map[string]string
}

func send(t *testing.T, h *AuthHandler, in call) *http.Response {
	t.Helper()

	app := newApp(h)
	req := httptest.NewRequest(cmp.Or(in.method, http.MethodPost), in.path, strings.NewReader(in.body))

	if in.body != "" {
		req.Header.Set("Content-Type", "application/json")
	}

	if in.web {
		req.Header.Set("X-Client", "web")
	}

	if in.cookie != "" {
		req.Header.Set("Cookie", "roundup_refresh="+in.cookie)
	}

	if in.userID != "" {
		req.Header.Set("X-User-ID", in.userID)
	}

	for k, v := range in.header {
		req.Header.Set(k, v)
	}

	resp, err := app.Test(req)
	require.NoError(t, err)

	return resp
}

// tokens decodes data.refreshToken and data.accessToken from a success envelope.
func tokens(t *testing.T, resp *http.Response) (access, refresh string, hasRefreshKey bool) {
	t.Helper()

	var body struct {
		Data map[string]any `json:"data"`
	}

	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))

	access, _ = body.Data["accessToken"].(string)
	refresh, hasRefreshKey = body.Data["refreshToken"].(string)

	return access, refresh, hasRefreshKey
}

func refreshCookieOf(t *testing.T, resp *http.Response) *http.Cookie {
	t.Helper()

	for _, c := range resp.Cookies() {
		if c.Name == "roundup_refresh" {
			return c
		}
	}

	return nil
}

func newApp(h *AuthHandler) *fiber.App {
	app := fiber.New()
	RegisterRoutes(app, &Handlers{Auth: h})

	return app
}

// testAuth is the handler on the real use cases over the in-memory fakes, the
// same way cmd/main.go wires the Postgres adapters.
type testAuth struct {
	*AuthHandler

	accounts *domaintest.Accounts
	users    *domaintest.UserDirectory
}

func newTestHandler(t *testing.T, secure bool) *testAuth {
	t.Helper()

	_, priv := domaintest.NewKeys(t)
	clock := &domaintest.Clock{T: time.Now()}
	sessions := domaintest.NewSessionRepo(clock)
	accounts := domaintest.NewAccounts(clock, sessions)
	users := domaintest.NewUserDirectory()
	issuer := application.NewTokenIssuer(priv, 5*time.Minute, 720*time.Hour, 2160*time.Hour)
	passkeys := application.NewPasskeyUseCase(accounts, accounts, users, &domaintest.Passkeys{}, issuer)

	return &testAuth{
		AuthHandler: NewAuthHandler(passkeys, application.NewTokenUseCase(sessions, issuer), secure),
		accounts:    accounts,
		users:       users,
	}
}

const (
	registerBeginPath  = "/api/v1/auth/passkeys/register/begin"
	registerFinishPath = "/api/v1/auth/passkeys/register/finish"
	loginBeginPath     = "/api/v1/auth/passkeys/login/begin"
	loginFinishPath    = "/api/v1/auth/passkeys/login/finish"
	recoveryBeginPath  = "/api/v1/auth/recovery/begin"
	addBeginPath       = "/api/v1/auth/passkeys/add/begin"
	addFinishPath      = "/api/v1/auth/passkeys/add/finish"
	passkeysPath       = "/api/v1/auth/passkeys"
	refreshPath        = "/api/v1/auth/refresh"
	logoutPath         = "/api/v1/auth/logout"
	sessionPath        = "/api/v1/auth/sessions"
)

// account is what a signed-up native client holds.
type account struct {
	UserID       string `json:"userID"`
	RefreshToken string `json:"refreshToken"`
	RecoveryCode string `json:"recoveryCode"`
}

// data decodes the data of a success envelope into out.
func data(t *testing.T, resp *http.Response, out any) {
	t.Helper()

	require.NoError(t, serviceclient.DecodeData(resp.Body, out))
}

// begin calls a begin route and returns its challenge token.
func begin(t *testing.T, h *testAuth, in call) string {
	t.Helper()

	resp := send(t, h.AuthHandler, in)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	var challenge struct {
		ChallengeToken string         `json:"challengeToken"`
		Options        map[string]any `json:"options"`
	}

	data(t, resp, &challenge)
	require.NotEmpty(t, challenge.ChallengeToken)
	require.Contains(t, challenge.Options, "publicKey")

	return challenge.ChallengeToken
}

// finishBody is the body of a finish route.
func finishBody(t *testing.T, challengeToken string, credential domaintest.Response) string {
	t.Helper()

	body, err := json.Marshal(map[string]any{"challengeToken": challengeToken, "credential": credential.JSON()})
	require.NoError(t, err)

	return string(body)
}

func signupBody(t *testing.T, h *testAuth, username, credentialID string) string {
	t.Helper()

	token := begin(t, h, call{path: registerBeginPath, body: `{"name":"Asha","username":"` + username + `"}`})

	return finishBody(t, token, domaintest.Response{ID: credentialID})
}

// signUp creates the account "asha" with the passkey "phone".
func signUp(t *testing.T, h *testAuth) account {
	t.Helper()

	resp := send(t, h.AuthHandler, call{path: registerFinishPath, body: signupBody(t, h, "asha", "phone")})
	require.Equal(t, http.StatusCreated, resp.StatusCode)

	var got account
	data(t, resp, &got)
	require.NotEmpty(t, got.RefreshToken)

	return got
}

func loginBody(t *testing.T, h *testAuth, userID, credentialID string) string {
	t.Helper()

	token := begin(t, h, call{path: loginBeginPath})

	return finishBody(t, token, domaintest.Response{ID: credentialID, UserID: userID})
}

// login signs up a new native client and returns its refresh token.
func login(t *testing.T, h *testAuth) string {
	t.Helper()

	return signUp(t, h).RefreshToken
}

func refreshBody(token string) string { return `{"refreshToken":"` + token + `"}` }

func TestRefreshNativeUsesBodyAndReturnsTokenInBody(t *testing.T) {
	h := newTestHandler(t, true)
	token := login(t, h)

	resp := send(t, h.AuthHandler, call{path: refreshPath, body: refreshBody(token)})

	require.Equal(t, http.StatusOK, resp.StatusCode)
	_, refresh, _ := tokens(t, resp)
	assert.NotEmpty(t, refresh)
	assert.NotEqual(t, token, refresh, "the token rotates")
	assert.Nil(t, refreshCookieOf(t, resp))
}

func TestRefreshWebReadsCookieAndRotatesIt(t *testing.T) {
	h := newTestHandler(t, true)
	token := login(t, h)

	resp := send(t, h.AuthHandler, call{path: refreshPath, web: true, cookie: token})

	require.Equal(t, http.StatusOK, resp.StatusCode)

	access, _, hasRefresh := tokens(t, resp)
	assert.NotEmpty(t, access)
	assert.False(t, hasRefresh, "the rotated token is only in the cookie")

	cookie := refreshCookieOf(t, resp)
	require.NotNil(t, cookie)
	assert.NotEmpty(t, cookie.Value)
	assert.NotEqual(t, token, cookie.Value, "the cookie rotates")
	assert.True(t, cookie.HttpOnly)
	assert.Equal(t, http.SameSiteStrictMode, cookie.SameSite)
}

func TestRefreshBodyTokenWinsOverCookie(t *testing.T) {
	h := newTestHandler(t, true)
	token := login(t, h)

	resp := send(t, h.AuthHandler, call{path: refreshPath, body: refreshBody(token), web: true, cookie: "stale"})

	assert.Equal(t, http.StatusOK, resp.StatusCode, "the stale cookie would have been a 401")
}

func TestRefreshWithoutAnyTokenIsBadRequest(t *testing.T) {
	tests := []struct {
		name string
		in   call
	}{
		{"NoBodyNoCookie", call{path: refreshPath, web: true}},
		{"EmptyJSONNoCookie", call{path: refreshPath, body: `{}`}},
		{"BrokenJSON", call{path: refreshPath, body: `{`}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newTestHandler(t, true)

			resp := send(t, h.AuthHandler, tt.in)

			assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
		})
	}
}

func TestRefreshWithBadCookieIsUnauthorized(t *testing.T) {
	h := newTestHandler(t, true)

	resp := send(t, h.AuthHandler, call{path: refreshPath, web: true, cookie: "stale"})

	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

func TestLogoutWebClearsCookieOnSuccess(t *testing.T) {
	h := newTestHandler(t, true)
	token := login(t, h)

	resp := send(t, h.AuthHandler, call{path: logoutPath, web: true, cookie: token})

	require.Equal(t, http.StatusNoContent, resp.StatusCode)
	assertCookieCleared(t, resp)
	assertLoggedOut(t, h.AuthHandler, token)
}

func TestLogoutWebClearsCookieOnUnauthorized(t *testing.T) {
	h := newTestHandler(t, true)

	resp := send(t, h.AuthHandler, call{path: logoutPath, web: true, cookie: "stale"})

	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	assertCookieCleared(t, resp)
}

func TestLogoutWebClearsCookieWhenNothingWasSent(t *testing.T) {
	h := newTestHandler(t, true)

	resp := send(t, h.AuthHandler, call{path: logoutPath, web: true})

	require.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assertCookieCleared(t, resp)
}

func TestLogoutNativeUsesBodyAndSetsNoCookie(t *testing.T) {
	h := newTestHandler(t, true)
	token := login(t, h)

	resp := send(t, h.AuthHandler, call{path: logoutPath, body: refreshBody(token)})

	require.Equal(t, http.StatusNoContent, resp.StatusCode)
	assert.Nil(t, refreshCookieOf(t, resp))
	assertLoggedOut(t, h.AuthHandler, token)
}

func logoutAll(web bool, userID string) call {
	return call{method: http.MethodDelete, path: sessionPath, web: web, userID: userID}
}

func TestLogoutAllEndsEverySession(t *testing.T) {
	h := newTestHandler(t, true)
	user := signUp(t, h)
	first := user.RefreshToken

	resp := send(t, h.AuthHandler, call{path: loginFinishPath, body: loginBody(t, h, user.UserID, "phone")})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	_, second, _ := tokens(t, resp)

	resp = send(t, h.AuthHandler, logoutAll(false, user.UserID))

	require.Equal(t, http.StatusNoContent, resp.StatusCode)
	assert.Nil(t, refreshCookieOf(t, resp))
	assertLoggedOut(t, h.AuthHandler, first)
	assertLoggedOut(t, h.AuthHandler, second)

	resp = send(t, h.AuthHandler, logoutAll(false, user.UserID))
	assert.Equal(t, http.StatusNoContent, resp.StatusCode, "logging out twice is not an error")
}

func TestLogoutAllWebClearsCookie(t *testing.T) {
	h := newTestHandler(t, true)

	resp := send(t, h.AuthHandler, logoutAll(true, domaintest.UserID))

	require.Equal(t, http.StatusNoContent, resp.StatusCode)
	assertCookieCleared(t, resp)
}

func TestLogoutAllWithoutUserIDIsUnauthorized(t *testing.T) {
	h := newTestHandler(t, true)
	token := login(t, h)

	resp := send(t, h.AuthHandler, logoutAll(false, ""))

	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	resp = send(t, h.AuthHandler, call{path: refreshPath, body: refreshBody(token)})
	assert.Equal(t, http.StatusOK, resp.StatusCode, "nothing was revoked")
}

// assertLoggedOut checks the session is over: its refresh token no longer works.
func assertLoggedOut(t *testing.T, h *AuthHandler, token string) {
	t.Helper()

	resp := send(t, h, call{path: refreshPath, body: refreshBody(token)})

	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "the logged-out session's token is rejected")
}

func assertCookieCleared(t *testing.T, resp *http.Response) {
	t.Helper()

	cookie := refreshCookieOf(t, resp)
	require.NotNil(t, cookie, "a Set-Cookie clears the stored token")
	assert.Empty(t, cookie.Value)
	assert.Equal(t, "/api/v1/auth", cookie.Path)
	assert.Negative(t, cookie.MaxAge, "Max-Age=0 on the wire")
	assert.True(t, cookie.HttpOnly)
}

// brokenRevokeRepo is a session repository whose RevokeAll fails while down.
type brokenRevokeRepo struct {
	domain.SessionRepository
	down bool
}

func (r *brokenRevokeRepo) RevokeAll(ctx context.Context, userID string) error {
	if r.down {
		return errors.New("database is down")
	}

	return r.SessionRepository.RevokeAll(ctx, userID)
}

func TestLogoutAllFailureKeepsTheCookieAndCanBeRetried(t *testing.T) {
	_, priv := domaintest.NewKeys(t)
	repo := &brokenRevokeRepo{SessionRepository: domaintest.NewSessionRepo(&domaintest.Clock{T: time.Now()}), down: true}
	issuer := application.NewTokenIssuer(priv, 5*time.Minute, 720*time.Hour, 2160*time.Hour)
	h := NewAuthHandler(nil, application.NewTokenUseCase(repo, issuer), true)

	resp := send(t, h, logoutAll(true, domaintest.UserID))

	require.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	assert.Nil(t, refreshCookieOf(t, resp), "clearing it would look like success")

	repo.down = false
	resp = send(t, h, logoutAll(true, domaintest.UserID))

	require.Equal(t, http.StatusNoContent, resp.StatusCode)
	assertCookieCleared(t, resp)
}

// No body a client can send may turn into a 5xx.
func TestAuthRoutesRejectBadBodies(t *testing.T) {
	bodies := map[string]string{
		"Empty":       "",
		"Null":        "null",
		"Array":       "[]",
		"Number":      "1",
		"WrongTypes":  `{"name":1,"username":2,"challengeToken":3,"recoveryCode":4,"addPasskeyToken":5,"refreshToken":6}`,
		"Objects":     `{"name":{},"username":[],"challengeToken":{},"recoveryCode":[],"credential":"x","refreshToken":{"a":1}}`,
		"Truncated":   `{"refreshToken":"abc`,
		"Trailing":    `{}x`,
		"Deep":        strings.Repeat("[", 100000) + strings.Repeat("]", 100000),
		"InvalidUTF8": "{\"name\":\"\xff\",\"recoveryCode\":\"\xc0\xaf\",\"refreshToken\":\"\xff\"}",
	}
	paths := []string{
		registerBeginPath, registerFinishPath, loginFinishPath, recoveryBeginPath,
		addBeginPath, addFinishPath, refreshPath, logoutPath,
	}

	for _, path := range paths {
		for name, body := range bodies {
			t.Run(path+"/"+name, func(t *testing.T) {
				h := newTestHandler(t, true)

				resp := send(t, h.AuthHandler, call{path: path, body: body, userID: domaintest.UserID})

				assert.GreaterOrEqual(t, resp.StatusCode, http.StatusBadRequest)
				assert.Less(t, resp.StatusCode, http.StatusInternalServerError)
			})
		}
	}
}
