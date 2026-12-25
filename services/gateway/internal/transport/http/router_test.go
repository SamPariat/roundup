package http

import (
	"bufio"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SamPariat/roundup/services/gateway/internal/config"
	"github.com/SamPariat/roundup/services/gateway/internal/middleware"
	"github.com/SamPariat/roundup/shared/api"
	"github.com/SamPariat/roundup/shared/authtoken"
	sharedmw "github.com/SamPariat/roundup/shared/middleware"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const userID = "7dc92d84-1950-43d6-b676-debacf84d830"

// seen is what a fake upstream received.
type seen struct {
	Service, Method, URI, UserID, RequestID, Body, Cookie string
}

// upstream is a fake service that records each request and answers 200.
type upstream struct {
	name string
	srv  *httptest.Server
	mu   sync.Mutex
	got  []seen
}

func newUpstream(t *testing.T, name string) *upstream {
	t.Helper()

	u := &upstream{name: name}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)

		u.mu.Lock()
		u.got = append(u.got, seen{name, r.Method, r.URL.RequestURI(), r.Header.Get(sharedmw.UserIDHeader), r.Header.Get(sharedmw.RequestIDHeader), string(body), r.Header.Get("Cookie")})
		u.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		http.SetCookie(w, &http.Cookie{Name: "roundup_refresh", Value: "rotated", Path: "/api/v1/auth", HttpOnly: true})
		_ = json.NewEncoder(w).Encode(map[string]string{"from": name})
	}))
	t.Cleanup(u.srv.Close)

	return u
}

func (u *upstream) last(t *testing.T) seen {
	t.Helper()
	u.mu.Lock()
	defer u.mu.Unlock()

	require.NotEmpty(t, u.got, "%s received nothing", u.name)

	return u.got[len(u.got)-1]
}

type fixture struct {
	app                      *fiber.App
	auth, user, event, venue *upstream
	token                    string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	return newFixtureWithOrigins(t, nil)
}

// newFixtureWithOrigins mounts the CORS middleware the way main.go does.
func newFixtureWithOrigins(t *testing.T, origins []string) *fixture {
	t.Helper()

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	token, _, err := authtoken.Sign(priv, userID, time.Minute)
	require.NoError(t, err)

	f := &fixture{auth: newUpstream(t, "auth"), user: newUpstream(t, "user"), event: newUpstream(t, "event"), venue: newUpstream(t, "venue"), token: token}
	f.app = fiber.New()
	f.app.Use(sharedmw.GenerateRequestID(), middleware.StripIdentity(), middleware.CORS(origins))
	RegisterRoutes(f.app, config.Upstreams{Auth: f.auth.srv.URL, User: f.user.srv.URL, Event: f.event.srv.URL, Venue: f.venue.srv.URL}, authtoken.NewKeySet(pub), 2*time.Second)

	return f
}

func (f *fixture) do(t *testing.T, method, path, body string, withToken bool) *http.Response {
	t.Helper()

	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	if withToken {
		req.Header.Set("Authorization", "Bearer "+f.token)
	}

	resp, err := f.app.Test(req)
	require.NoError(t, err)

	return resp
}

func TestRoutesToUpstreams(t *testing.T) {
	tests := []struct {
		name, method, path, body string
		withToken                bool
		target                   func(f *fixture) *upstream
		wantUserID               string
	}{
		{"RegisterBeginIsPublic", http.MethodPost, "/api/v1/auth/passkeys/register/begin", `{"name":"Sam","username":"sam"}`, false, func(f *fixture) *upstream { return f.auth }, ""},
		{"RegisterFinishIsPublic", http.MethodPost, "/api/v1/auth/passkeys/register/finish", `{"challengeToken":"t"}`, false, func(f *fixture) *upstream { return f.auth }, ""},
		{"LoginBeginIsPublic", http.MethodPost, "/api/v1/auth/passkeys/login/begin", "", false, func(f *fixture) *upstream { return f.auth }, ""},
		{"LoginFinishIsPublic", http.MethodPost, "/api/v1/auth/passkeys/login/finish", `{"challengeToken":"t"}`, false, func(f *fixture) *upstream { return f.auth }, ""},
		{"RecoveryIsPublic", http.MethodPost, "/api/v1/auth/recovery/begin", `{"recoveryCode":"c"}`, false, func(f *fixture) *upstream { return f.auth }, ""},
		{"AddPasskeyBegin", http.MethodPost, "/api/v1/auth/passkeys/add/begin", `{"addPasskeyToken":"t"}`, true, func(f *fixture) *upstream { return f.auth }, userID},
		{"AddPasskeyFinish", http.MethodPost, "/api/v1/auth/passkeys/add/finish", `{"challengeToken":"t"}`, true, func(f *fixture) *upstream { return f.auth }, userID},
		{"ListPasskeys", http.MethodGet, "/api/v1/auth/passkeys", "", true, func(f *fixture) *upstream { return f.auth }, userID},
		{"RemovePasskey", http.MethodDelete, "/api/v1/auth/passkeys/p1", "", true, func(f *fixture) *upstream { return f.auth }, userID},
		{"RefreshIsPublic", http.MethodPost, "/api/v1/auth/refresh", "", false, func(f *fixture) *upstream { return f.auth }, ""},
		{"LogoutIsPublic", http.MethodPost, "/api/v1/auth/logout", "", false, func(f *fixture) *upstream { return f.auth }, ""},
		{"LogoutEverywhere", http.MethodDelete, "/api/v1/auth/sessions", "", true, func(f *fixture) *upstream { return f.auth }, userID},
		{"UsersMe", http.MethodGet, "/api/v1/users/me", "", true, func(f *fixture) *upstream { return f.user }, userID},
		{"DeviceTokens", http.MethodDelete, "/api/v1/users/me/device-tokens/abc", "", true, func(f *fixture) *upstream { return f.user }, userID},
		{"VenueSearchKeepsQuery", http.MethodGet, "/api/v1/venues/?lat=12.97&lng=77.59&radius=2000", "", true, func(f *fixture) *upstream { return f.venue }, userID},
		{"SquadFavorites", http.MethodPost, "/api/v1/squads/s1/favorites/", `{"placeID":"p1"}`, true, func(f *fixture) *upstream { return f.venue }, userID},
		{"SquadFavoriteRemove", http.MethodDelete, "/api/v1/squads/s1/favorites/p1", "", true, func(f *fixture) *upstream { return f.venue }, userID},
		{"SquadHistory", http.MethodGet, "/api/v1/squads/s1/history", "", true, func(f *fixture) *upstream { return f.venue }, userID},
		{"SquadEvents", http.MethodPost, "/api/v1/squads/s1/events", `{"name":"Friday"}`, true, func(f *fixture) *upstream { return f.event }, userID},
		{"EventVote", http.MethodPut, "/api/v1/events/e1/vote", `{"placeID":"p1"}`, true, func(f *fixture) *upstream { return f.event }, userID},
		{"CreateSquad", http.MethodPost, "/api/v1/squads", `{"name":"Friday crew"}`, true, func(f *fixture) *upstream { return f.user }, userID},
		{"ListSquads", http.MethodGet, "/api/v1/squads/", "", true, func(f *fixture) *upstream { return f.user }, userID},
		{"GetSquad", http.MethodGet, "/api/v1/squads/s1", "", true, func(f *fixture) *upstream { return f.user }, userID},
		{"UpdateSquad", http.MethodPatch, "/api/v1/squads/s1", `{"name":"Saturday crew"}`, true, func(f *fixture) *upstream { return f.user }, userID},
		{"ChangeSquadRole", http.MethodPatch, "/api/v1/squads/s1/members/u1", `{"role":"ADMIN"}`, true, func(f *fixture) *upstream { return f.user }, userID},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)

			resp := f.do(t, tt.method, tt.path, tt.body, tt.withToken)

			require.Equal(t, http.StatusOK, resp.StatusCode)
			got := tt.target(f).last(t)
			assert.Equal(t, tt.method, got.Method)
			assert.Equal(t, tt.path, got.URI, "path and query forwarded unchanged")
			assert.Equal(t, tt.body, got.Body)
			assert.Equal(t, tt.wantUserID, got.UserID)
			assert.NotEmpty(t, got.RequestID, "request ID is forwarded")
			assert.Equal(t, got.RequestID, resp.Header.Get(sharedmw.RequestIDHeader), "caller sees the same request ID")
		})
	}
}

func TestProtectedRoutesNeedToken(t *testing.T) {
	f := newFixture(t)

	for _, path := range []string{"/api/v1/users/me", "/api/v1/venues/", "/api/v1/squads/s1/history/", "/api/v1/squads", "/api/v1/squads/s1/members", "/api/v1/squads/s1/events", "/api/v1/events/e1"} {
		resp := f.do(t, http.MethodGet, path, "", false)
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, path)
	}

	assert.Empty(t, f.user.got)
	assert.Empty(t, f.event.got)
	assert.Empty(t, f.venue.got)
}

func TestCreateUserIsBlocked(t *testing.T) {
	f := newFixture(t)

	for _, path := range []string{"/api/v1/users", "/api/v1/users/"} {
		resp := f.do(t, http.MethodPost, path, `{"username":"sam"}`, true)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, path)
	}

	assert.Empty(t, f.user.got, "user-service must never see an external create")
}

// A path that is matched as one thing and sent as another could pass as a
// public or ordinary route and arrive at an internal one.
func TestPathsThatWouldChangeOnTheWayAreRefused(t *testing.T) {
	tests := []struct {
		name, method, path string
		withToken          bool
	}{
		{"InternalCreateUserThroughSquads", http.MethodPost, "/api/v1/squads/..%2fusers", true},
		{"InternalJobThroughEvents", http.MethodPost, "/api/v1/events/..%2f..%2f..%2finternal/v1/events/close-due", true},
		{"InternalRouteThroughPublicAuth", http.MethodPost, "/api/v1/auth/..%2f..%2f..%2finternal/v1/x", false},
		{"UppercaseHex", http.MethodPost, "/api/v1/squads/%2E%2E%2Fusers", true},
		{"EncodedSlashAlone", http.MethodGet, "/api/v1/squads/a%2Fmembers", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)

			resp := f.do(t, tt.method, tt.path, "", tt.withToken)

			assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

			for _, u := range []*upstream{f.auth, f.user, f.event, f.venue} {
				assert.Empty(t, u.got, "%s must not see it", u.name)
			}
		})
	}
}

func TestUpstreamDownIsBadGateway(t *testing.T) {
	f := newFixture(t)
	f.user.srv.Close()

	resp := f.do(t, http.MethodGet, "/api/v1/users/me", "", true)

	assert.Equal(t, http.StatusBadGateway, resp.StatusCode)
}

func TestUnbuiltServices(t *testing.T) {
	f := newFixture(t)

	assert.Equal(t, http.StatusNotImplemented, f.do(t, http.MethodGet, "/api/v1/billing/123", "", false).StatusCode)
}

func TestClientRequestIDIsReplaced(t *testing.T) {
	f := newFixture(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/users/me", nil)
	req.Header.Set("Authorization", "Bearer "+f.token)
	req.Header.Set(sharedmw.RequestIDHeader, "client-chosen-id")

	resp, err := f.app.Test(req)
	require.NoError(t, err)

	got := f.user.last(t).RequestID
	require.NoError(t, uuid.Validate(got), "the gateway generates a UUID")
	assert.NotEqual(t, "client-chosen-id", got, "a client-sent request ID never reaches upstream")
	assert.Equal(t, got, resp.Header.Get(sharedmw.RequestIDHeader), "caller sees the gateway's ID")
}

func TestRegisterDocs(t *testing.T) {
	app := fiber.New()
	RegisterDocs(app)

	page, err := app.Test(httptest.NewRequest(http.MethodGet, "/docs", nil))
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, page.StatusCode)
	assert.Contains(t, page.Header.Get(fiber.HeaderContentType), "text/html")

	spec, err := app.Test(httptest.NewRequest(http.MethodGet, "/docs/openapi.yaml", nil))
	require.NoError(t, err)

	body, _ := io.ReadAll(spec.Body)
	assert.Equal(t, http.StatusOK, spec.StatusCode)
	assert.Equal(t, api.Spec, body)
}

const webOrigin = "http://localhost:8081"

func (f *fixture) doFrom(t *testing.T, method, origin string, headers map[string]string) *http.Response {
	t.Helper()

	req := httptest.NewRequest(method, "/api/v1/auth/refresh", nil)
	req.Header.Set("Origin", origin)

	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := f.app.Test(req)
	require.NoError(t, err)

	return resp
}

func TestCORSPreflightFromAllowedOrigin(t *testing.T) {
	f := newFixtureWithOrigins(t, []string{webOrigin})

	// More preflights than the auth rate limit allows: none may be counted.
	for range 25 {
		resp := f.doFrom(t, http.MethodOptions, webOrigin, map[string]string{
			"Access-Control-Request-Method":  http.MethodPost,
			"Access-Control-Request-Headers": "content-type, x-client",
		})

		require.Equal(t, http.StatusNoContent, resp.StatusCode)
		assert.Equal(t, webOrigin, resp.Header.Get("Access-Control-Allow-Origin"))
		assert.Equal(t, "true", resp.Header.Get("Access-Control-Allow-Credentials"))
		assert.Contains(t, resp.Header.Get("Access-Control-Allow-Headers"), "X-Client")
		assert.Contains(t, resp.Header.Get("Access-Control-Allow-Headers"), "Authorization")
		assert.Equal(t, "600", resp.Header.Get("Access-Control-Max-Age"))
	}

	assert.Empty(t, f.auth.got, "a preflight never reaches the upstream")

	resp := f.do(t, http.MethodPost, "/api/v1/auth/passkeys/login/begin", "", false)
	assert.Equal(t, http.StatusOK, resp.StatusCode, "preflights did not use up the rate limit")
}

func TestCORSDisallowedOriginGetsNoHeaders(t *testing.T) {
	f := newFixtureWithOrigins(t, []string{webOrigin})

	resp := f.doFrom(t, http.MethodOptions, "https://evil.example", map[string]string{
		"Access-Control-Request-Method": http.MethodPost,
	})

	assert.Empty(t, resp.Header.Get("Access-Control-Allow-Origin"))
	assert.Empty(t, resp.Header.Get("Access-Control-Allow-Credentials"))
}

func TestCORSIsOffWithoutOrigins(t *testing.T) {
	f := newFixture(t)

	resp := f.doFrom(t, http.MethodOptions, webOrigin, map[string]string{
		"Access-Control-Request-Method": http.MethodPost,
	})

	assert.Empty(t, resp.Header.Get("Access-Control-Allow-Origin"))
}

func TestCORSHeadersSurviveProxiedResponse(t *testing.T) {
	f := newFixtureWithOrigins(t, []string{webOrigin})

	resp := f.doFrom(t, http.MethodPost, webOrigin, nil)

	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, webOrigin, resp.Header.Get("Access-Control-Allow-Origin"))
	assert.Equal(t, "true", resp.Header.Get("Access-Control-Allow-Credentials"))
	assert.Equal(t, "X-Request-ID", resp.Header.Get("Access-Control-Expose-Headers"))
}

func TestCookiesPassThroughTheProxy(t *testing.T) {
	f := newFixture(t)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", nil)
	req.Header.Set("Cookie", "roundup_refresh=abc")

	resp, err := f.app.Test(req)
	require.NoError(t, err)

	assert.Equal(t, "roundup_refresh=abc", f.auth.last(t).Cookie, "the upstream sees the request cookie")

	cookies := resp.Cookies()
	require.Len(t, cookies, 1)
	assert.Equal(t, "roundup_refresh", cookies[0].Name)
	assert.Equal(t, "rotated", cookies[0].Value)
	assert.True(t, cookies[0].HttpOnly)
}

func TestRefusedProxyRequestCarriesOneSetOfCORSHeaders(t *testing.T) {
	f := newFixtureWithOrigins(t, []string{webOrigin})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/users/..;/x", nil)
	req.Header.Set("Origin", webOrigin)
	req.Header.Set("Authorization", "Bearer "+f.token)

	resp, err := f.app.Test(req)
	require.NoError(t, err)

	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "a bad path is not an upstream failure")
	assert.Equal(t, []string{webOrigin}, resp.Header.Values("Access-Control-Allow-Origin"))
	assert.Equal(t, []string{"Origin"}, resp.Header.Values("Vary"))
}

func TestLogoutEverywhereNeedsAToken(t *testing.T) {
	f := newFixture(t)

	for _, path := range []string{"/api/v1/auth/sessions", "/api/v1/auth/sessions/", "/api/v1/AUTH/sessions/", "/API/V1/AUTH/SESSIONS"} {
		resp := f.do(t, http.MethodDelete, path, "", false)
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, path)
	}

	assert.Empty(t, f.auth.got)
}

// Whatever route a variant of the path falls to, the upstream only ever sees
// an X-User-ID that RequireAuth set.
func TestLogoutEverywhereVariantsNeverForwardAClientUserID(t *testing.T) {
	const spoofed = "00000000-0000-0000-0000-000000000000"

	paths := []string{
		"/api/v1/auth/sessions",
		"/api/v1/auth/sessions/",
		"/api/v1/AUTH/sessions/",
		"/api/v1/auth/%73essions",
		"/api/v1/auth/x/../sessions",
	}
	methods := []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}

	for _, path := range paths {
		f := newFixture(t) // a fresh rate limit, so every path gets through

		for _, method := range methods {
			req := httptest.NewRequest(method, path, nil)
			req.Header.Set(sharedmw.UserIDHeader, spoofed)

			_, err := f.app.Test(req)
			require.NoError(t, err)
		}

		require.NotEmpty(t, f.auth.got, path)

		for _, got := range f.auth.got {
			assert.Empty(t, got.UserID, "%s %s", got.Method, got.URI)
		}
	}
}

func TestLogoutEverywhereReplacesAClientUserID(t *testing.T) {
	f := newFixture(t)
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/AUTH/sessions/", nil)
	req.Header.Set("Authorization", "Bearer "+f.token)
	req.Header.Set(sharedmw.UserIDHeader, "00000000-0000-0000-0000-000000000000")

	resp, err := f.app.Test(req)
	require.NoError(t, err)

	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, userID, f.auth.last(t).UserID)
}

func TestLoginAndSessionLimitsAreSeparate(t *testing.T) {
	for name, tt := range map[string]struct {
		spend string
		max   int
		free  []string
	}{
		"Login":   {"/api/v1/auth/passkeys/login/begin", 20, []string{"/api/v1/auth/refresh", "/api/v1/auth/logout"}},
		"Refresh": {"/api/v1/auth/refresh", 300, []string{"/api/v1/auth/passkeys/login/begin"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)

			for range tt.max {
				require.Equal(t, http.StatusOK, f.do(t, http.MethodPost, tt.spend, "", false).StatusCode)
			}

			assert.Equal(t, http.StatusTooManyRequests, f.do(t, http.MethodPost, tt.spend, "", false).StatusCode)

			for _, path := range tt.free {
				assert.Equal(t, http.StatusOK, f.do(t, http.MethodPost, path, "", false).StatusCode, path)
			}
		})
	}
}

func TestRefreshAndLogoutShareALimit(t *testing.T) {
	f := newFixture(t)

	for range 300 {
		require.Equal(t, http.StatusOK, f.do(t, http.MethodPost, "/api/v1/auth/refresh", "", false).StatusCode)
	}

	assert.Equal(t, http.StatusTooManyRequests, f.do(t, http.MethodPost, "/api/v1/auth/logout", "", false).StatusCode)
}

func TestCORSPreflightAllowsLogoutEverywhere(t *testing.T) {
	f := newFixtureWithOrigins(t, []string{webOrigin})
	req := httptest.NewRequest(http.MethodOptions, "/api/v1/auth/sessions", nil)
	req.Header.Set("Origin", webOrigin)
	req.Header.Set("Access-Control-Request-Method", http.MethodDelete)
	req.Header.Set("Access-Control-Request-Headers", "authorization")

	resp, err := f.app.Test(req)
	require.NoError(t, err)

	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Access-Control-Allow-Methods"), http.MethodDelete)
	assert.Empty(t, f.auth.got)
}

// Path parameters may need percent-encoding: user-service tells clients to
// encode push tokens, which hold ':' or brackets.
func TestEncodedPathParametersAreForwarded(t *testing.T) {
	const tokens = "/api/v1/users/me/device-tokens/"

	for name, token := range map[string]string{
		"FCM":           "fcm:APA91b-abc",
		"Expo":          "ExponentPushToken[abc]",
		"Space":         "a b",
		"LiteralEscape": "..%2fx", // sent double-encoded, so it must arrive as text
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)

			resp := f.do(t, http.MethodDelete, tokens+url.PathEscape(token), "", true)

			require.Equal(t, http.StatusOK, resp.StatusCode)

			got, err := url.PathUnescape(strings.TrimPrefix(f.user.last(t).URI, tokens))
			require.NoError(t, err)
			assert.Equal(t, token, got)
		})
	}
}

// No spelling of a login path may reach the upstream once the login limit is
// used up, neither as a fresh allowance nor on the looser refresh limit.
func TestLoginRateLimitHoldsForEverySpelling(t *testing.T) {
	f := newFixture(t)

	for range 20 {
		require.Equal(t, http.StatusOK, f.do(t, http.MethodPost, "/api/v1/auth/passkeys/login/finish", "", false).StatusCode)
	}

	for _, path := range []string{
		"/api/v1/auth/passkeys/login/finish",
		"/api/v1/auth/passkeys/login/finish/",
		"/API/V1/AUTH/PASSKEYS/LOGIN/FINISH",
		"/api/v1/auth/passkeys/login/finish?x=1",
		"/api/v1/auth//passkeys/login/finish",
		"/api/v1/auth/%70asskeys/login/finish",
		"/api/v1/auth/./passkeys/login/finish",
		"/api/v1/auth/refresh/../passkeys/login/finish",
		"/api/v1/auth/refresh%2f..%2fpasskeys/login/finish",
		"/api/v1/auth/refresh/x",
		"/api/v1/auth/refresh;x",
		"/api/v1/auth/logout%20",
	} {
		resp := f.do(t, http.MethodPost, path, "", false)

		assert.Equal(t, http.StatusTooManyRequests, resp.StatusCode, path)
		assert.NotEmpty(t, resp.Header.Get(fiber.HeaderRetryAfter), path)
	}

	assert.Len(t, f.auth.got, 20)
	assert.Equal(t, http.StatusOK, f.do(t, http.MethodPost, "/api/v1/auth/refresh", "", false).StatusCode, "refresh is counted apart")
}

func TestLogoutEverywhereRejectsOtherAuthorizationForms(t *testing.T) {
	f := newFixture(t)

	for name, values := range map[string][]string{
		"LowercaseScheme": {"bearer " + f.token},
		"DoubleSpace":     {"Bearer  " + f.token},
		"Tab":             {"Bearer\t" + f.token},
		"NoToken":         {"Bearer "},
		"Malformed":       {"Bearer a.b.c"},
		"BadHeaderFirst":  {"Bearer nope", "Bearer " + f.token},
	} {
		req := httptest.NewRequest(http.MethodDelete, "/api/v1/auth/sessions", nil)
		for _, v := range values {
			req.Header.Add("Authorization", v)
		}

		resp, err := f.app.Test(req)
		require.NoError(t, err)

		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, name)
	}

	assert.Empty(t, f.auth.got)
}

// signedInPasskeyRoutes are the /auth routes that act on the signed-in user's
// passkeys.
var signedInPasskeyRoutes = []struct{ method, path string }{
	{http.MethodPost, "/api/v1/auth/passkeys/add/begin"},
	{http.MethodPost, "/api/v1/auth/passkeys/add/finish"},
	{http.MethodGet, "/api/v1/auth/passkeys"},
	{http.MethodHead, "/api/v1/auth/passkeys"},
	{http.MethodDelete, "/api/v1/auth/passkeys/7dc92d84-1950-43d6-b676-debacf84d830"},
}

func TestPasskeyRoutesNeedAToken(t *testing.T) {
	for _, r := range signedInPasskeyRoutes {
		for _, path := range []string{r.path, r.path + "/", strings.ToUpper(r.path)} {
			f := newFixture(t)

			resp := f.do(t, r.method, path, "", false)

			assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "%s %s", r.method, path)
			assert.Empty(t, f.auth.got, "%s %s", r.method, path)
		}
	}
}

// Another spelling of a signed-in or internal route must be matched as that
// route or refused, never fall through to the public /auth wildcard and arrive
// at it unchecked.
func TestPathTricksNeverReachACheckedRoute(t *testing.T) {
	const (
		add    = "/api/v1/auth/passkeys/add/begin"
		revoke = "/internal/v1/users/x/revoke"
	)

	for _, r := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/auth//passkeys"},
		{http.MethodGet, "/api/v1/auth/passkeys//"},
		{http.MethodGet, "/api/v1/auth/%70asskeys"},
		{http.MethodGet, "/api/v1/auth/./passkeys"},
		{http.MethodPost, "/api/v1/auth//passkeys/add/begin"},
		{http.MethodPost, "/api/v1/auth/passkeys//add/begin"},
		{http.MethodPost, "/api/v1//auth/passkeys/add/begin"},
		{http.MethodPost, "/api/v1/auth/%70asskeys/add/begin"},
		{http.MethodPost, "/api/v1/auth/passkeys/%61dd/begin"},
		{http.MethodPost, "/api/v1/auth/passkeys%2fadd%2fbegin"},
		{http.MethodPost, "/api/v1/auth/x/../passkeys/add/begin"},
		{http.MethodPost, "/api/v1/auth/%2e/passkeys/add/finish"},
		{http.MethodPost, strings.ToUpper(add)},
		{http.MethodDelete, "/api/v1/auth//passkeys/p1"},
		{http.MethodDelete, "/api/v1/auth/%70asskeys/p1"},
		{http.MethodDelete, "/api/v1/auth/passkeys%2fp1"},
		{http.MethodDelete, "/api/v1/auth//sessions"},
		{http.MethodDelete, "/api/v1/auth/%73essions"},
		{http.MethodPost, revoke},
		{http.MethodPost, "/api/v1/auth/..%2f..%2f..%2f" + revoke[1:]},
		{http.MethodPost, "/api/v1/auth/%2e%2e/%2e%2e/%2e%2e" + revoke},
		{http.MethodPost, "/api/v1/auth/../../.." + revoke},
		{http.MethodGet, "/internal/v1/usernames/sam"},
		{http.MethodGet, "/api/v1/users/..%2f..%2f..%2finternal/v1/usernames/sam"},
		{http.MethodGet, "/api/v1/users/%2e%2e/%2e%2e/%2e%2e/internal/v1/usernames/sam"},
	} {
		f := newFixture(t)

		resp := f.do(t, r.method, r.path, "", false)

		assert.GreaterOrEqual(t, resp.StatusCode, http.StatusBadRequest, "%s %s", r.method, r.path)

		for _, u := range []*upstream{f.auth, f.user, f.event, f.venue} {
			assert.Empty(t, u.got, "%s %s: %s must not see it", r.method, r.path, u.name)
		}
	}
}

func TestCreateUserStaysBlockedForEverySpelling(t *testing.T) {
	f := newFixture(t)

	for _, path := range []string{
		"/API/V1/USERS", "/api/v1/users//", "/api/v1//users", "/api/v1/%75sers",
		"/api/v1/users/.", "/api/v1/users/%2e", "/api/v1/users/me/..", "/api/v1/users%2f",
	} {
		resp := f.do(t, http.MethodPost, path, `{"username":"sam"}`, true)
		assert.GreaterOrEqual(t, resp.StatusCode, http.StatusBadRequest, path)
	}

	assert.Empty(t, f.user.got)
}

func TestPasskeyTokenRoutesShareTheLoginLimit(t *testing.T) {
	f := newFixture(t)

	for range 20 {
		require.Equal(t, http.StatusOK, f.do(t, http.MethodPost, "/api/v1/auth/passkeys/add/begin", "", true).StatusCode)
	}

	for _, r := range []struct{ method, path string }{
		{http.MethodPost, "/api/v1/auth/passkeys/add/finish"},
		{http.MethodDelete, "/api/v1/auth/passkeys/p1"},
		{http.MethodPost, "/api/v1/auth/passkeys/login/begin"},
	} {
		assert.Equal(t, http.StatusTooManyRequests, f.do(t, r.method, r.path, "", true).StatusCode, r.path)
	}

	assert.Equal(t, http.StatusOK, f.do(t, http.MethodGet, "/api/v1/auth/passkeys", "", true).StatusCode, "listing takes no token, so it has no limit")
}

func TestCORSPreflightAllowsRemovingAPasskey(t *testing.T) {
	f := newFixtureWithOrigins(t, []string{webOrigin})
	req := httptest.NewRequest(http.MethodOptions, "/api/v1/auth/passkeys/p1", nil)
	req.Header.Set("Origin", webOrigin)
	req.Header.Set("Access-Control-Request-Method", http.MethodDelete)
	req.Header.Set("Access-Control-Request-Headers", "authorization, x-add-passkey-token")

	resp, err := f.app.Test(req)
	require.NoError(t, err)

	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Access-Control-Allow-Headers"), api.AddPasskeyTokenHeader)
	assert.Empty(t, f.auth.got)
}

const forged = "forged-identity"

// capture is an upstream that keeps every header and trailer it is sent.
func capture(t *testing.T, u *upstream) *http.Header {
	t.Helper()

	got := http.Header{}
	u.srv.Config.Handler = http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)

		u.mu.Lock()
		defer u.mu.Unlock()

		for _, h := range []http.Header{r.Header, r.Trailer} {
			for k, v := range h {
				got[k] = append(got[k], v...)
			}
		}
	})

	return &got
}

// raw sends request bytes over a real connection, so that headers reach the
// gateway exactly as written.
func raw(t *testing.T, app *fiber.App, request string) int {
	t.Helper()

	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	done := make(chan error, 1)

	go func() { done <- app.Listener(listener, fiber.ListenConfig{DisableStartupMessage: true}) }()

	defer func() {
		require.NoError(t, app.Shutdown())
		require.NoError(t, <-done)
	}()

	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", listener.Addr().String())
	require.NoError(t, err)

	defer func() { _ = conn.Close() }()

	_, err = io.WriteString(conn, request)
	require.NoError(t, err)

	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	return resp.StatusCode
}

func TestClientIdentityHeadersNeverReachAnUpstream(t *testing.T) {
	spoofs := map[string]string{
		"Repeated": "X-User-ID: " + forged + "\r\nX-User-ID: " + forged + "\r\n" +
			"X-Internal-Caller: " + forged + "\r\nX-Internal-Caller: " + forged + "\r\n",
		"OddCase": "x-user-id: " + forged + "\r\nX-USER-ID: " + forged + "\r\nx-InTeRnAl-CaLlEr: " + forged + "\r\n",
		"Connection": "Connection: X-User-ID, X-Internal-Caller\r\nX-User-ID: " + forged + "\r\n" +
			"X-Internal-Caller: " + forged + "\r\n",
	}

	for name, headers := range spoofs {
		for _, signedIn := range []bool{false, true} {
			f := newFixture(t)
			u, path, want := f.auth, "/api/v1/auth/passkeys/login/begin", ""
			authorization := ""

			if signedIn {
				u, path = f.user, "/api/v1/users/me"
				authorization = "Authorization: Bearer " + f.token + "\r\n"

				// Naming X-User-ID in Connection may drop the gateway's own,
				// which leaves the upstream with no user at all.
				if name != "Connection" {
					want = userID
				}
			}

			got := capture(t, u)
			status := raw(t, f.app, "GET "+path+" HTTP/1.1\r\nHost: x\r\n"+authorization+headers+"\r\n")

			require.Equal(t, http.StatusOK, status, "%s %v", name, signedIn)
			assert.Empty(t, got.Values(sharedmw.InternalCallerHeader), "%s %v", name, signedIn)

			for _, value := range got.Values(sharedmw.UserIDHeader) {
				assert.Equal(t, userID, value, "%s %v", name, signedIn)
			}

			if want != "" {
				assert.Equal(t, []string{want}, got.Values(sharedmw.UserIDHeader), name)
			}
		}
	}
}

// A chunked request can carry headers after its body, which must not get past
// the stripping done on the ones before it.
func TestClientIdentityTrailersNeverReachAnUpstream(t *testing.T) {
	f := newFixture(t)
	got := capture(t, f.auth)

	status := raw(t, f.app, "POST /api/v1/auth/passkeys/login/finish HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\n"+
		"Transfer-Encoding: chunked\r\nTrailer: X-User-ID, X-Internal-Caller\r\n\r\n"+
		"2\r\n{}\r\n0\r\nX-User-ID: "+forged+"\r\nX-Internal-Caller: "+forged+"\r\n\r\n")

	require.Equal(t, http.StatusOK, status)
	assert.NotContains(t, strings.Join(got.Values(sharedmw.UserIDHeader), ","), forged)
	assert.NotContains(t, strings.Join(got.Values(sharedmw.InternalCallerHeader), ","), forged)
}

// Nothing a client puts in front of a signed-in passkey route opens it.
func TestSignedInPasskeyRoutesRejectBadAuthorization(t *testing.T) {
	f := newFixture(t)

	for _, authorization := range []string{"", "Bearer", "Bearer ", "bearer " + f.token, "Basic " + f.token, "Bearer " + f.token + "x"} {
		for _, r := range signedInPasskeyRoutes {
			req := httptest.NewRequest(r.method, r.path, nil)
			req.Header.Set("Authorization", authorization)
			req.Header.Set(sharedmw.UserIDHeader, userID)

			resp, err := f.app.Test(req)
			require.NoError(t, err)
			assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "%q %s %s", authorization, r.method, r.path)
		}
	}

	assert.Empty(t, f.auth.got)
}

// The routes only services call have no door through the gateway, signed in or
// not, however they are spelled.
func TestInternalRoutesAreNotRouted(t *testing.T) {
	f := newFixture(t)

	for _, path := range []string{
		"/internal/v1/users/" + userID + "/revoke",
		"/INTERNAL/v1/users/" + userID + "/revoke/",
		"//internal/v1/users/" + userID + "/revoke",
		"/api/v1/internal/v1/users/" + userID + "/revoke",
		"/api/v1/users/%252e%252e/internal",
	} {
		resp := f.do(t, http.MethodPost, path, "", true)

		for _, u := range []*upstream{f.auth, f.user, f.event, f.venue} {
			for _, s := range u.got {
				assert.NotContains(t, strings.ToLower(s.URI), "/revoke", "%s %d", path, resp.StatusCode)
				assert.True(t, strings.HasPrefix(s.URI, "/api/v1/"), s.URI)
			}
		}
	}
}
