// Package main is the supervisor for the single-container Render deploy.
//
// Roundup's five services run on one Render web service, which runs one
// process per container. The supervisor is that process: it starts the
// gateway on Render's PORT (the only public port) and the other four on
// their default ports bound to 127.0.0.1, so they are reachable only from
// inside the container. It wires each one's upstream URLs to those loopback
// addresses and hands each its own secrets, so one service never sees
// another's database password or signing key.
//
// The supervisor never restarts a service. If any exits, it stops the rest
// and exits non-zero, so Render restarts the whole container and its health
// check never passes against a half-running backend.
//
// It lives in the shared module because the values it must agree with the
// services on live there: their names and ports (api), the PORT and HOST keys
// (env) and the shutdown timeout (server).
package main

import (
	"context"
	"os"

	"github.com/SamPariat/roundup/shared/env"
	"github.com/SamPariat/roundup/shared/logger"
)

// binDir is where the image puts the service binaries (the root Dockerfile).
const binDir = "/"

func main() {
	s := &supervisor{
		binDir:      binDir,
		stopTimeout: stopTimeout,
		log:         logger.New("supervisor", env.Get(env.KeyLogLevel, env.DefaultLogLevel)),
	}

	os.Exit(s.run(context.Background()))
}
