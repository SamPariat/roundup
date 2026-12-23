// Package config loads service configuration from environment variables.
// Call Load once in main.go; the resulting Config is passed into constructors
// and never read from the environment again outside this package.
package config

import (
	"fmt"
	"time"

	"github.com/SamPariat/roundup/shared/api"
	"github.com/SamPariat/roundup/shared/authtoken"
	"github.com/SamPariat/roundup/shared/env"
)

// defaultUpstreamTimeout is used when UPSTREAM_TIMEOUT is unset.
const defaultUpstreamTimeout = "10s"

// Config holds all runtime configuration for the gateway.
// Fields are populated once at startup and treated as read-only thereafter.
type Config struct {
	// Env is the deployment environment from APP_ENV: "beta" or "prod".
	Env string

	// Port is the HTTP listen port. Defaults to 8080.
	Port string

	// Host is the HTTP listen address. Defaults to every interface.
	Host string

	// LogLevel controls zap verbosity: debug, info, warn, or error. Defaults to info.
	LogLevel string

	// Upstreams are the base URLs requests are forwarded to. Required.
	Upstreams Upstreams

	// JWTPublicKeys verify access tokens minted by auth-service. Parsed from
	// the PEM blocks in JWT_PUBLIC_KEYS (see `make jwt-keys`); there are two
	// while the signing key is being replaced. Required.
	JWTPublicKeys authtoken.KeySet

	// UpstreamTimeout bounds each forwarded request. Defaults to defaultUpstreamTimeout.
	UpstreamTimeout time.Duration

	// DocsEnabled serves Swagger UI at /docs. True only when DOCS_ENABLED is
	// exactly "true" (set in .env.beta); anything else, or unset, is false.
	DocsEnabled bool

	// MetricsEnabled serves Prometheus metrics at /metrics. True only when
	// METRICS_ENABLED is exactly "true" (only docker-compose sets it: the
	// deployed gateway is public); anything else, or unset, is false.
	MetricsEnabled bool

	// CORSAllowedOrigins are the web origins allowed to call the gateway from
	// a browser, from CORS_ALLOWED_ORIGINS (comma separated, e.g.
	// "http://localhost:8081"). Empty by default, which turns CORS off. Native
	// apps send no Origin and are unaffected.
	CORSAllowedOrigins []string
}

// Upstreams holds each service's base URL, e.g. "http://localhost:3002".
type Upstreams struct {
	// Auth is auth-service, from AUTH_SERVICE_URL.
	Auth string

	// User is user-service, from USER_SERVICE_URL.
	User string

	// Event is event-service, from EVENT_SERVICE_URL.
	Event string

	// Venue is venue-service, from VENUE_SERVICE_URL.
	Venue string
}

// Load reads environment variables into a Config.
// It first loads .env.<APP_ENV> from the working directory (no-op if absent,
// e.g. in a deployed container).
// Panics immediately if a required variable is missing, empty, or invalid.
func Load() *Config {
	appEnv := env.Load()

	publicKeys, err := authtoken.ParsePublicKeysPEM(env.Require("JWT_PUBLIC_KEYS"))
	if err != nil {
		panic(fmt.Sprintf("JWT_PUBLIC_KEYS: %v", err))
	}

	return &Config{
		Env:      appEnv,
		Port:     env.Get(env.KeyPort, api.GatewayPort),
		Host:     env.Get(env.KeyHost, ""),
		LogLevel: env.Get(env.KeyLogLevel, env.DefaultLogLevel),
		Upstreams: Upstreams{
			Auth:  env.Require("AUTH_SERVICE_URL"),
			User:  env.Require("USER_SERVICE_URL"),
			Event: env.Require("EVENT_SERVICE_URL"),
			Venue: env.Require("VENUE_SERVICE_URL"),
		},
		JWTPublicKeys:      publicKeys,
		UpstreamTimeout:    env.Duration("UPSTREAM_TIMEOUT", defaultUpstreamTimeout),
		DocsEnabled:        env.Get("DOCS_ENABLED", "") == "true",
		MetricsEnabled:     env.Get("METRICS_ENABLED", "") == "true",
		CORSAllowedOrigins: env.List("CORS_ALLOWED_ORIGINS"),
	}
}
