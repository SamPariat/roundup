package http

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sharedmw "github.com/SamPariat/roundup/shared/middleware"
	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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
		<-done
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
