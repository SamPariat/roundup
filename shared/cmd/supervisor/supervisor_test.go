package main

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// The test binary doubles as every fake service: the supervisor runs it
// through symlinks named after the services, and TestMain turns it into a
// fake when fakeChildKey is set.
const (
	// fakeChildKey holds the directory a fake writes its markers to. It has
	// no service prefix, so every child receives it.
	fakeChildKey = "SUPERVISOR_TEST_MARKERS"

	// fakeExitKey makes a fake exit at once with the given code. Sent with
	// a service prefix, so only that service sees it.
	fakeExitKey = "FAKE_EXIT"

	// fakeIgnoreTermKey makes a fake survive SIGTERM, so it must be killed.
	fakeIgnoreTermKey = "FAKE_IGNORE_TERM"

	// runDeadline bounds every run in these tests, so a supervisor that never
	// returns fails the test instead of hanging it.
	runDeadline = 10 * time.Second
)

func TestMain(m *testing.M) {
	if dir := os.Getenv(fakeChildKey); dir != "" {
		os.Exit(fakeChild(dir))
	}

	os.Exit(m.Run())
}

// fakeChild plays a service: it writes <name>.ready once it handles SIGTERM,
// then on SIGTERM writes <name>.term and exits 0.
func fakeChild(dir string) int {
	if code := os.Getenv(fakeExitKey); code != "" {
		n, _ := strconv.Atoi(code)

		return n
	}

	name := filepath.Base(os.Args[0])
	terms := make(chan os.Signal, 1)
	signal.Notify(terms, syscall.SIGTERM)

	_ = os.WriteFile(filepath.Join(dir, name+".ready"), nil, 0o600)

	if os.Getenv(fakeIgnoreTermKey) != "" {
		time.Sleep(time.Hour)
	}

	<-terms

	_ = os.WriteFile(filepath.Join(dir, name+".term"), nil, 0o600)

	return 0
}

// newTestSupervisor links every service name to the test binary and returns
// a supervisor running them, with fakes writing markers to the returned
// directory.
func newTestSupervisor(t *testing.T) (*supervisor, string) {
	t.Helper()

	self, err := os.Executable()
	require.NoError(t, err)

	bin := t.TempDir()
	for _, svc := range services {
		require.NoError(t, os.Symlink(self, filepath.Join(bin, svc.name)))
	}

	markers := t.TempDir()
	t.Setenv(fakeChildKey, markers)

	return &supervisor{
		binDir:      bin,
		stopTimeout: stopTimeout,
		log:         zap.NewNop(),
	}, markers
}

// runAsync runs s in the background and returns its exit code channel.
func runAsync(t *testing.T, s *supervisor) <-chan int {
	t.Helper()

	code := make(chan int, 1)

	go func() { code <- s.run(t.Context()) }()

	return code
}

// waitCode returns the exit code, failing if the supervisor does not return.
func waitCode(t *testing.T, code <-chan int) int {
	t.Helper()

	select {
	case c := <-code:
		return c
	case <-time.After(runDeadline):
		t.Fatal("supervisor did not return")

		return -1
	}
}

// markers lists the services that wrote the given marker.
func markers(t *testing.T, dir, kind string) []string {
	t.Helper()

	paths, err := filepath.Glob(filepath.Join(dir, "*."+kind))
	require.NoError(t, err)

	names := make([]string, 0, len(paths))
	for _, p := range paths {
		names = append(names, strings.TrimSuffix(filepath.Base(p), "."+kind))
	}

	return names
}

// serviceNames lists every service's name.
func serviceNames() []string {
	names := make([]string, 0, len(services))
	for _, svc := range services {
		names = append(names, svc.name)
	}

	return names
}

func envMap(vars []string) map[string]string {
	m := make(map[string]string, len(vars))

	for _, kv := range vars {
		key, value, _ := strings.Cut(kv, "=")
		m[key] = value
	}

	return m
}

func TestChildEnv(t *testing.T) {
	s := &supervisor{}
	auth, gateway := services[0], services[len(services)-1]
	parent := []string{
		"APP_ENV=beta",
		"LOG_LEVEL=info",
		"PORT=10000",
		"HOST=0.0.0.0",
		"USER_SERVICE_URL=https://elsewhere.example",
		"AUTH__POSTGRES_DSN=postgres://auth",
		"AUTH__LOG_LEVEL=debug",
		"AUTH__PORT=9999",
		"AUTH__JWT_PRIVATE_KEY=private",
		"VENUE__GOOGLE_MAPS_API_KEY=maps",
		"GATEWAY__JWT_PUBLIC_KEYS=public",
		"OTHER__KEY=kept",
	}

	urls := map[string]string{
		"AUTH_SERVICE_URL":  "http://127.0.0.1:3001",
		"USER_SERVICE_URL":  "http://127.0.0.1:3002",
		"EVENT_SERVICE_URL": "http://127.0.0.1:3003",
		"VENUE_SERVICE_URL": "http://127.0.0.1:3006",
	}

	t.Run("InternalService", func(t *testing.T) {
		got := envMap(s.childEnv(parent, auth))

		assert.Equal(t, "postgres://auth", got["POSTGRES_DSN"], "own prefix is stripped")
		assert.Equal(t, "private", got["JWT_PRIVATE_KEY"])
		assert.Equal(t, "debug", got["LOG_LEVEL"], "own value wins over the shared one")
		assert.Equal(t, "beta", got["APP_ENV"], "shared values pass through")
		assert.Equal(t, "kept", got["OTHER__KEY"], "only service prefixes are special")
		assert.Equal(t, "3001", got["PORT"], "the supervisor's port wins over PORT and AUTH__PORT")
		assert.Equal(t, "127.0.0.1", got["HOST"], "internal services listen on loopback only")

		for key, url := range urls {
			assert.Equal(t, url, got[key], key)
		}

		for key := range got {
			assert.False(t, strings.HasPrefix(key, "AUTH__") || strings.HasPrefix(key, "VENUE__") ||
				strings.HasPrefix(key, "GATEWAY__"), "prefixed key %s leaked", key)
		}

		assert.NotContains(t, got, "GOOGLE_MAPS_API_KEY", "another service's secret")
		assert.NotContains(t, got, "JWT_PUBLIC_KEYS", "another service's secret")
	})

	t.Run("Gateway", func(t *testing.T) {
		got := envMap(s.childEnv(parent, gateway))

		assert.Equal(t, "10000", got["PORT"], "the gateway takes Render's PORT")
		assert.Contains(t, got, "HOST")
		assert.Empty(t, got["HOST"], "the gateway listens on every interface")
		assert.Equal(t, "public", got["JWT_PUBLIC_KEYS"])
		assert.Equal(t, "info", got["LOG_LEVEL"])
		assert.NotContains(t, got, "POSTGRES_DSN")
		assert.NotContains(t, got, "JWT_PRIVATE_KEY")

		for key, url := range urls {
			assert.Equal(t, url, got[key], key)
		}
	})

	t.Run("GatewayDefaultsPort", func(t *testing.T) {
		got := envMap(s.childEnv([]string{"APP_ENV=beta"}, gateway))

		assert.Equal(t, "8080", got["PORT"])
	})
}

func TestRunStopsOnSignal(t *testing.T) {
	s, dir := newTestSupervisor(t)
	code := runAsync(t, s)

	require.Eventually(t, func() bool { return len(markers(t, dir, "ready")) == len(services) },
		runDeadline, 10*time.Millisecond, "every service starts")

	require.NoError(t, syscall.Kill(syscall.Getpid(), syscall.SIGTERM))

	assert.Equal(t, 0, waitCode(t, code), "a requested shutdown with clean exits is a success")
	assert.ElementsMatch(t, serviceNames(), markers(t, dir, "term"), "every service got SIGTERM")
}

func TestRunStopsAllWhenOneExits(t *testing.T) {
	for _, exitCode := range []string{"0", "3"} {
		t.Run("ExitCode"+exitCode, func(t *testing.T) {
			s, _ := newTestSupervisor(t)
			t.Setenv("AUTH__"+fakeExitKey, exitCode)

			assert.Equal(t, exitFailure, waitCode(t, runAsync(t, s)),
				"any service exiting on its own fails the container, even cleanly")
		})
	}
}

func TestRunKillsServicesThatIgnoreSIGTERM(t *testing.T) {
	s, dir := newTestSupervisor(t)
	s.stopTimeout = 200 * time.Millisecond

	t.Setenv("VENUE__"+fakeIgnoreTermKey, "true")

	ctx, cancel := context.WithCancel(t.Context())
	code := make(chan int, 1)

	go func() { code <- s.run(ctx) }()

	require.Eventually(t, func() bool { return len(markers(t, dir, "ready")) == len(services) },
		runDeadline, 10*time.Millisecond, "every service starts")

	cancel()

	assert.Equal(t, exitFailure, waitCode(t, code), "a killed service is not a clean shutdown")
	assert.NotContains(t, markers(t, dir, "term"), "venue-service")
}

func TestRunFailsWhenAServiceCannotStart(t *testing.T) {
	s, _ := newTestSupervisor(t)
	require.NoError(t, os.Remove(filepath.Join(s.binDir, "event-service")))

	assert.Equal(t, exitFailure, waitCode(t, runAsync(t, s)))
}
