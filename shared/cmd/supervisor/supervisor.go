package main

import (
	"cmp"
	"context"
	"maps"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/SamPariat/roundup/shared/api"
	"github.com/SamPariat/roundup/shared/env"
	"github.com/SamPariat/roundup/shared/server"
	"go.uber.org/zap"
)

// stopTimeout bounds how long the services may take to stop after SIGTERM
// before they are killed: their own drain time plus a margin to close pools
// and exit. Render waits 30s after its SIGTERM before killing the container.
const stopTimeout = server.ShutdownTimeout + 2*time.Second

// exitFailure is the supervisor's exit code when any service failed to
// start, exited on its own, or did not stop cleanly.
const exitFailure = 1

// loopback is the address internal services listen on and are called at.
const loopback = "127.0.0.1"

// prefixSeparator joins a service's prefix to a key: AUTH__POSTGRES_DSN is
// POSTGRES_DSN for auth-service only.
const prefixSeparator = "__"

// service is one binary the supervisor runs.
type service struct {
	// name is the binary's file name in binDir.
	name string

	// prefix marks the variables only this service receives, e.g. AUTH for
	// AUTH__POSTGRES_DSN.
	prefix string

	// port is the fixed port it listens on at loopback. Empty marks the
	// public service: it takes Render's PORT on every interface.
	port string

	// urlKey is the variable other services read its base URL from. Empty if
	// no service calls it.
	urlKey string
}

// services are the binaries in the image, in start order. The gateway, the
// public one, starts last: it serves Render's health check, so the services
// it proxies to should already be coming up when that check starts passing.
var services = []service{
	{name: api.AuthService, prefix: "AUTH", port: api.AuthPort, urlKey: "AUTH_SERVICE_URL"},
	{name: api.UserService, prefix: "USER", port: api.UserPort, urlKey: "USER_SERVICE_URL"},
	{name: api.EventService, prefix: "EVENT", port: api.EventPort, urlKey: "EVENT_SERVICE_URL"},
	{name: api.VenueService, prefix: "VENUE", port: api.VenuePort, urlKey: "VENUE_SERVICE_URL"},
	{name: api.Gateway, prefix: "GATEWAY"},
}

// supervisor runs services as child processes until a signal or the first
// one exits.
type supervisor struct {
	// binDir holds one binary per service, named after it.
	binDir string

	// stopTimeout bounds how long children may take to exit after SIGTERM.
	stopTimeout time.Duration

	// log reports the supervisor's own events; children write their logs to
	// its stdout and stderr directly.
	log *zap.Logger
}

// exit is how one child ended: err is nil for exit status 0.
type exit struct {
	name string
	err  error
}

// run starts every service, waits for SIGINT, SIGTERM or the first service
// to exit, then stops the rest and returns the process exit code: 0 only if
// a signal asked for the shutdown and every service exited cleanly.
func (s *supervisor) run(ctx context.Context) int {
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	exits := make(chan exit, len(services))
	parent := os.Environ()

	var started []*exec.Cmd

	failed := false

	for _, svc := range services {
		cmd := exec.Command(filepath.Join(s.binDir, svc.name))
		cmd.Env = s.childEnv(parent, svc)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr

		if err := cmd.Start(); err != nil {
			s.log.Error("service failed to start", zap.String("service", svc.name), zap.Error(err))

			failed = true

			break
		}

		started = append(started, cmd)

		go func() { exits <- exit{svc.name, cmd.Wait()} }()
	}

	pending := len(started)

	if !failed {
		select {
		case <-ctx.Done():
			s.log.Info("shutdown requested, stopping services")
		case e := <-exits:
			// Even a clean exit is a failure: a service must run until asked
			// to stop, and Render restarts the container only if it exits.
			s.log.Error("service exited on its own, stopping the rest", zap.String("service", e.name), zap.Error(e.err))

			failed = true
			pending--
		}
	}

	if !s.stop(started, exits, pending) || failed {
		return exitFailure
	}

	return 0
}

// stop sends SIGTERM to every started child, waits for the pending ones to
// exit, and kills them all if that takes longer than stopTimeout. It reports
// whether every pending child exited with status 0.
func (s *supervisor) stop(started []*exec.Cmd, exits <-chan exit, pending int) bool {
	// SIGTERM whatever the supervisor received: the services treat SIGINT
	// and SIGTERM alike. A child that already exited returns an error, which
	// is expected.
	for _, cmd := range started {
		_ = cmd.Process.Signal(syscall.SIGTERM)
	}

	timer := time.NewTimer(s.stopTimeout)
	defer timer.Stop()

	timeout := timer.C
	clean := true

	for pending > 0 {
		select {
		case e := <-exits:
			pending--

			if e.err != nil {
				s.log.Error("service did not exit cleanly", zap.String("service", e.name), zap.Error(e.err))

				clean = false
			}
		case <-timeout:
			s.log.Error("services did not stop in time, killing them", zap.Duration("timeout", s.stopTimeout))

			for _, cmd := range started {
				_ = cmd.Process.Kill()
			}

			clean = false
			timeout = nil
		}
	}

	return clean
}

// childEnv is the environment svc runs with, given the supervisor's own:
//   - every variable without a service prefix, e.g. APP_ENV and LOG_LEVEL;
//   - svc's own prefixed variables with the prefix removed, winning over the
//     unprefixed ones (AUTH__LOG_LEVEL beats LOG_LEVEL for auth-service);
//   - none of the other services' prefixed variables, so a service holds
//     only its own secrets;
//   - PORT, HOST and every other service's base URL, set here and winning
//     over everything, since the layout inside the container is fixed.
func (s *supervisor) childEnv(parent []string, svc service) []string {
	vars := make(map[string]string, len(parent))
	own := make(map[string]string)

	for _, kv := range parent {
		key, value, _ := strings.Cut(kv, "=")

		prefix, rest, found := strings.Cut(key, prefixSeparator)
		if found && rest != "" && isPrefix(prefix) {
			if prefix == svc.prefix {
				own[rest] = value
			}

			continue
		}

		vars[key] = value
	}

	publicPort := cmp.Or(vars[env.KeyPort], api.GatewayPort)

	maps.Copy(vars, own)

	vars[env.KeyHost] = loopback
	vars[env.KeyPort] = svc.port

	if svc.port == "" {
		vars[env.KeyHost] = ""
		vars[env.KeyPort] = publicPort
	}

	for _, other := range services {
		if other.urlKey != "" {
			vars[other.urlKey] = "http://" + net.JoinHostPort(loopback, other.port)
		}
	}

	out := make([]string, 0, len(vars))
	for _, key := range slices.Sorted(maps.Keys(vars)) {
		out = append(out, key+"="+vars[key])
	}

	return out
}

// isPrefix reports whether prefix belongs to one of the services.
func isPrefix(prefix string) bool {
	return slices.ContainsFunc(services, func(svc service) bool { return svc.prefix == prefix })
}
