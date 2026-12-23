package server

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/SamPariat/roundup/shared/middleware"
	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestHealthIgnoresDependencies(t *testing.T) {
	app := fiber.New()
	Health(app, zap.NewNop(), map[string]Check{
		"postgres": func(context.Context) error { return errors.New("down") },
	})

	resp, err := app.Test(httptest.NewRequest("GET", "/health", nil))
	require.NoError(t, err)

	assert.Equal(t, http.StatusOK, resp.StatusCode, "liveness must not depend on the database")
}

func TestReady(t *testing.T) {
	tests := []struct {
		name       string
		checkErr   error
		wantStatus int
		wantBody   string
	}{
		{"AllChecksPass", nil, http.StatusOK, "ready"},
		{"CheckFailsHidesError", errors.New("dial tcp 10.0.0.7:5432: refused"), http.StatusServiceUnavailable, "postgres not ready"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := fiber.New()
			Health(app, zap.NewNop(), map[string]Check{
				"postgres": func(context.Context) error { return tt.checkErr },
			})

			resp, err := app.Test(httptest.NewRequest("GET", "/ready", nil))
			require.NoError(t, err)

			body, _ := io.ReadAll(resp.Body)

			assert.Equal(t, tt.wantStatus, resp.StatusCode)
			assert.Contains(t, string(body), tt.wantBody)
		})
	}
}

func TestMetricsServesTheDefaultRegistry(t *testing.T) {
	app := fiber.New()
	app.Use(middleware.Metrics())
	Metrics(app)
	app.Get("/venues", func(c fiber.Ctx) error {
		return c.SendStatus(fiber.StatusOK)
	})

	_, err := app.Test(httptest.NewRequest("GET", "/venues", nil))
	require.NoError(t, err)

	resp, err := app.Test(httptest.NewRequest("GET", "/metrics", nil))
	require.NoError(t, err)

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, string(body), `http_requests_total{method="GET",route="/venues",status="200"}`)
	assert.Contains(t, string(body), "go_goroutines", "runtime metrics come with the default registry")
	assert.NotContains(t, string(body), `route="/metrics"`, "scrapes are not counted")
}

func TestRunDrainsInFlightRequestOnSIGTERM(t *testing.T) {
	port := freePort(t)
	started := make(chan struct{})

	app := fiber.New()
	app.Get("/slow", func(c fiber.Ctx) error {
		close(started)
		time.Sleep(300 * time.Millisecond)

		return c.SendString("finished")
	})

	runErr := make(chan error, 1)
	go func() { runErr <- Run(app, "", port, zap.NewNop()) }()

	waitForPort(t, port)

	type result struct {
		body string
		err  error
	}

	got := make(chan result, 1)

	go func() {
		resp, err := http.Get("http://127.0.0.1:" + port + "/slow")
		if err != nil {
			got <- result{err: err}

			return
		}
		defer func() { _ = resp.Body.Close() }()

		b, err := io.ReadAll(resp.Body)
		got <- result{string(b), err}
	}()

	<-started
	require.NoError(t, syscall.Kill(syscall.Getpid(), syscall.SIGTERM))

	r := <-got
	require.NoError(t, r.err)
	assert.Equal(t, "finished", r.body, "a request already running must complete")

	select {
	case err := <-runErr:
		require.NoError(t, err)
	case <-time.After(ShutdownTimeout + time.Second):
		t.Fatal("Run did not return after SIGTERM")
	}
}

func TestRunDoesNotEchoHeadersOfMalformedRequests(t *testing.T) {
	port := freePort(t)

	runErr := make(chan error, 1)
	go func() { runErr <- Run(fiber.New(), "", port, zap.NewNop()) }()

	waitForPort(t, port)

	conn, err := net.Dial("tcp", "127.0.0.1:"+port)
	require.NoError(t, err)

	defer func() { _ = conn.Close() }()

	require.NoError(t, conn.SetDeadline(time.Now().Add(ShutdownTimeout)))

	_, err = io.WriteString(conn, "GET /x#fragment HTTP/1.1\r\nHost: test\r\n"+
		"Authorization: Bearer secret-token\r\nCookie: roundup_refresh=secret-cookie\r\nConnection: close\r\n\r\n")
	require.NoError(t, err)

	reply, err := io.ReadAll(conn)
	require.NoError(t, err)

	assert.Contains(t, string(reply), "400 Bad Request")
	assert.NotContains(t, string(reply), "secret-", "page scripts could read the httpOnly cookie from the body")

	require.NoError(t, syscall.Kill(syscall.Getpid(), syscall.SIGTERM))
	require.NoError(t, <-runErr)
}

func TestRunListensOnHost(t *testing.T) {
	external := nonLoopbackIPv4(t)

	tests := []struct {
		name         string
		host         string
		wantExternal bool
	}{
		{"EmptyIsEveryInterface", "", true},
		{"LoopbackIsUnreachableFromOutside", "127.0.0.1", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			port := freePort(t)

			runErr := make(chan error, 1)
			go func() { runErr <- Run(fiber.New(), tt.host, port, zap.NewNop()) }()

			waitForPort(t, port)

			conn, err := net.DialTimeout("tcp", net.JoinHostPort(external, port), time.Second)
			if err == nil {
				_ = conn.Close()
			}

			assert.Equal(t, tt.wantExternal, err == nil, "reachable on %s", external)

			require.NoError(t, syscall.Kill(syscall.Getpid(), syscall.SIGTERM))
			require.NoError(t, <-runErr)
		})
	}
}

// nonLoopbackIPv4 returns one of this machine's addresses other than
// loopback, the address a service bound to 127.0.0.1 must not answer on.
func nonLoopbackIPv4(t *testing.T) string {
	t.Helper()

	addrs, err := net.InterfaceAddrs()
	require.NoError(t, err)

	for _, addr := range addrs {
		if ipNet, ok := addr.(*net.IPNet); ok && !ipNet.IP.IsLoopback() && ipNet.IP.To4() != nil {
			return ipNet.IP.String()
		}
	}

	t.Skip("no non-loopback IPv4 address to dial")

	return ""
}

func freePort(t *testing.T) string {
	t.Helper()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	defer func() { _ = l.Close() }()

	return strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
}

func waitForPort(t *testing.T, port string) {
	t.Helper()
	require.Eventually(t, func() bool {
		conn, err := net.Dial("tcp", "127.0.0.1:"+port)
		if err == nil {
			_ = conn.Close()
		}

		return err == nil
	}, 2*time.Second, 10*time.Millisecond)
}
