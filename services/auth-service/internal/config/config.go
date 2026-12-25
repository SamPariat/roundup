// Package config loads service configuration from environment variables.
// Call Load once in main.go; the resulting Config is passed into constructors
// and never read from the environment again outside this package.
package config

import (
	"crypto/ed25519"
	"fmt"
	"time"

	"github.com/SamPariat/roundup/shared/api"
	"github.com/SamPariat/roundup/shared/authtoken"
	"github.com/SamPariat/roundup/shared/env"
)

// Config holds all runtime configuration for the auth-service.
// Fields are populated once at startup and treated as read-only thereafter.
type Config struct {
	// Env is the deployment environment from APP_ENV: "beta" or "prod".
	Env string

	// Port is the HTTP listen port. Defaults to 3001.
	Port string

	// Host is the HTTP listen address. Defaults to every interface.
	Host string

	// PostgresDSN is the full Postgres connection string. Required.
	PostgresDSN string

	// UserServiceURL is user-service's base URL, called directly (not via the
	// gateway) to create users at signup and read their profiles. Required.
	UserServiceURL string

	// JWTPrivateKey signs access tokens. Parsed from the PEM in
	// JWT_PRIVATE_KEY (see `make jwt-keys`). Required.
	JWTPrivateKey ed25519.PrivateKey

	// AccessTokenTTL is the access token lifetime. Defaults to 5m.
	AccessTokenTTL time.Duration

	// RefreshTokenTTL is the refresh token lifetime. Defaults to 720h (30 days).
	RefreshTokenTTL time.Duration

	// SessionMaxAge is how long after login a session ends, however often it
	// was refreshed. Defaults to 2160h (90 days).
	SessionMaxAge time.Duration

	// WebAuthnRPID is the domain passkeys belong to, e.g. "localhost" or
	// "roundup.example". Changing it invalidates every passkey. Required.
	WebAuthnRPID string

	// WebAuthnOrigins are where passkey responses may come from: web origins
	// and "android:apk-key-hash:..." app origins, from the comma-separated
	// WEBAUTHN_ORIGINS. Required.
	WebAuthnOrigins []string

	// CookieSecure sets the Secure attribute of the web refresh cookie. True
	// unless AUTH_COOKIE_SECURE is exactly "false", which is only for plain-http
	// local development, where browsers would drop a Secure cookie.
	CookieSecure bool

	// LogLevel controls zap verbosity: debug, info, warn, or error. Defaults to info.
	LogLevel string
}

// Load reads environment variables into a Config.
// It first loads .env.<APP_ENV> from the working directory (no-op if absent,
// e.g. in a deployed container).
// Panics immediately if a required variable is missing, empty, or invalid.
func Load() *Config {
	appEnv := env.Load()

	privateKey, err := authtoken.ParsePrivateKeyPEM(env.Require("JWT_PRIVATE_KEY"))
	if err != nil {
		panic(fmt.Sprintf("JWT_PRIVATE_KEY: %v", err))
	}

	cfg := &Config{
		Env:             appEnv,
		Port:            env.Get(env.KeyPort, api.AuthPort),
		Host:            env.Get(env.KeyHost, ""),
		PostgresDSN:     env.Require(env.KeyPostgresDSN),
		UserServiceURL:  env.Require("USER_SERVICE_URL"),
		JWTPrivateKey:   privateKey,
		AccessTokenTTL:  env.Duration("ACCESS_TOKEN_TTL", "5m"),
		RefreshTokenTTL: env.Duration("REFRESH_TOKEN_TTL", "720h"),
		SessionMaxAge:   env.Duration("SESSION_MAX_AGE", "2160h"),
		WebAuthnRPID:    env.Require("WEBAUTHN_RP_ID"),
		WebAuthnOrigins: env.List("WEBAUTHN_ORIGINS"),
		CookieSecure:    env.Get("AUTH_COOKIE_SECURE", "") != "false",
		LogLevel:        env.Get(env.KeyLogLevel, env.DefaultLogLevel),
	}

	if len(cfg.WebAuthnOrigins) == 0 {
		panic("required environment variable WEBAUTHN_ORIGINS has no origin")
	}

	return cfg
}
