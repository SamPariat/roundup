package http

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SamPariat/roundup/services/auth-service/internal/domain/domaintest"
	"github.com/SamPariat/roundup/shared/api"
	"github.com/SamPariat/roundup/shared/middleware"
	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func TestBadBodiesAreRefused(t *testing.T) {
	h := newTestHandler(t, true)
	user := signUp(t, h)

	bodies := []struct{ contentType, body string }{
		{"", ""},
		{"application/json", ""},
		{"application/json", "{"},
		{"application/json", "null"},
		{"application/json", "[]"},
		{"application/json", `"text"`},
		{"application/json", "{}"},
		{"application/json", `{"challengeToken":1,"recoveryCode":1,"addPasskeyToken":1,"name":1}`},
		{"text/plain", "{}"},
		{"application/x-www-form-urlencoded", "challengeToken=a&credential=b&recoveryCode=c&addPasskeyToken=d"},
		{"application/xml", "<a></a>"},
		{"multipart/form-data", "x"},
	}

	for _, path := range []string{registerBeginPath, registerFinishPath, loginFinishPath, recoveryBeginPath, addBeginPath, addFinishPath} {
		for _, in := range bodies {
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(in.body))
			req.Header.Set(middleware.UserIDHeader, user.UserID)

			if in.contentType != "" {
				req.Header.Set("Content-Type", in.contentType)
			}

			resp, err := newApp(h.AuthHandler).Test(req)
			require.NoError(t, err)
			assert.Contains(t, []int{http.StatusBadRequest, http.StatusUnauthorized}, resp.StatusCode,
				"%s %q %q", path, in.contentType, in.body)
		}
	}

	assert.Len(t, listPasskeys(t, h, user.UserID), 1)
}

func TestRecoveryWebKeepsTheRefreshTokenInTheCookie(t *testing.T) {
	h := newTestHandler(t, true)
	user := signUp(t, h)
	challenge := begin(t, h, call{path: recoveryBeginPath, body: `{"recoveryCode":"` + user.RecoveryCode + `"}`})

	resp := send(t, h.AuthHandler, call{path: registerFinishPath, body: finishBody(t, challenge, domaintest.Response{ID: "new"}), web: true})
	require.Equal(t, http.StatusCreated, resp.StatusCode)

	cookie := refreshCookieOf(t, resp)
	require.NotNil(t, cookie)
	assert.True(t, cookie.HttpOnly)

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.NotContains(t, string(body), `"refreshToken"`)
	assert.NotContains(t, string(body), cookie.Value)
}

func TestRemovePasskeyWithoutTheTokenHeader(t *testing.T) {
	h := newTestHandler(t, true)
	user := signUp(t, h)
	require.Equal(t, http.StatusCreated, addPasskey(t, h, user.UserID, "laptop").StatusCode)
	id := listPasskeys(t, h, user.UserID)[0].ID

	resp := send(t, h.AuthHandler, call{method: http.MethodDelete, path: passkeysPath + "/" + id, userID: user.UserID})

	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	assert.Len(t, listPasskeys(t, h, user.UserID), 2)
}

// Neither a log line nor a refusal may repeat what the caller sent as proof.
func TestSecretsStayOutOfLogsAndErrors(t *testing.T) {
	h := newTestHandler(t, true)
	user := signUp(t, h)
	core, logs := observer.New(zapcore.DebugLevel)
	app := fiber.New()
	app.Use(middleware.Logging(zap.New(core), middleware.LogFull))
	RegisterRoutes(app, &Handlers{Auth: h.AuthHandler})

	const secret = "s3cretvalue"

	for _, in := range []struct{ method, path, body string }{
		{http.MethodPost, registerFinishPath, `{"challengeToken":"` + secret + `","credential":{"id":"` + secret + `"}}`},
		{http.MethodPost, loginFinishPath, `{"challengeToken":"` + secret + `","credential":"` + secret + `"}`},
		{http.MethodPost, loginFinishPath, `{"challengeToken":"` + secret + `"`},
		{http.MethodPost, recoveryBeginPath, `{"recoveryCode":"` + secret + `"}`},
		{http.MethodPost, recoveryBeginPath, `{"RECOVERYCODE":"` + secret + `"}`},
		{http.MethodPost, recoveryBeginPath, `{"recoveryCode":{"code":"` + secret + `"}}`},
		{http.MethodPost, addBeginPath, `{"addPasskeyToken":"` + secret + `"}`},
		{http.MethodPost, addFinishPath, `{"challengeToken":"` + secret + `","credential":["` + secret + `"]}`},
		{http.MethodDelete, passkeysPath + "/x", ""},
	} {
		req := httptest.NewRequest(in.method, in.path, strings.NewReader(in.body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(middleware.UserIDHeader, user.UserID)
		req.Header.Set(api.AddPasskeyTokenHeader, secret)

		resp, err := app.Test(req)
		require.NoError(t, err)

		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		assert.GreaterOrEqual(t, resp.StatusCode, http.StatusBadRequest, in.path)
		assert.NotContains(t, string(body), secret, in.path)
	}

	require.NotZero(t, logs.Len())

	encoder := zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig())

	for _, entry := range logs.All() {
		line, err := encoder.EncodeEntry(entry.Entry, entry.Context)
		require.NoError(t, err)
		assert.NotContains(t, line.String(), secret)
	}
}
