package config

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setRequired(t *testing.T, appEnv string) {
	t.Helper()

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	require.NoError(t, err)

	t.Setenv("APP_ENV", appEnv)
	t.Setenv("POSTGRES_DSN", "postgres://x")
	t.Setenv("USER_SERVICE_URL", "http://localhost:3002")
	t.Setenv("WEBAUTHN_RP_ID", "localhost")
	t.Setenv("WEBAUTHN_ORIGINS", "http://localhost:8081")
	t.Setenv("JWT_PRIVATE_KEY", string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})))
}

func TestLoadDefaults(t *testing.T) {
	setRequired(t, "beta")

	cfg := Load()

	assert.Equal(t, "beta", cfg.Env)
	assert.Equal(t, "3001", cfg.Port)
	assert.Empty(t, cfg.Host, "listen on every interface unless HOST is set")
	assert.Equal(t, 5*time.Minute, cfg.AccessTokenTTL)
	assert.Equal(t, 720*time.Hour, cfg.RefreshTokenTTL)
	assert.Equal(t, 2160*time.Hour, cfg.SessionMaxAge)
	assert.NotNil(t, cfg.JWTPrivateKey)
	assert.True(t, cfg.CookieSecure, "the web cookie is Secure unless turned off")
}

func TestLoadCookieSecureCanBeTurnedOff(t *testing.T) {
	setRequired(t, "prod")
	t.Setenv("AUTH_COOKIE_SECURE", "false")

	assert.False(t, Load().CookieSecure)
}

func TestLoadCookieSecureStaysOnUnlessExactlyFalse(t *testing.T) {
	setRequired(t, "prod")
	t.Setenv("AUTH_COOKIE_SECURE", "no")

	assert.True(t, Load().CookieSecure, "only the exact value false turns Secure off")
}

func TestLoadWebAuthn(t *testing.T) {
	setRequired(t, "prod")
	t.Setenv("WEBAUTHN_RP_ID", "roundup.example")
	t.Setenv("WEBAUTHN_ORIGINS", " https://roundup.example , android:apk-key-hash:abc,")

	cfg := Load()

	assert.Equal(t, "roundup.example", cfg.WebAuthnRPID)
	assert.Equal(t, []string{"https://roundup.example", "android:apk-key-hash:abc"}, cfg.WebAuthnOrigins)
}

func TestLoadPanics(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
	}{
		{"MissingRPID", map[string]string{"WEBAUTHN_RP_ID": ""}},
		{"MissingOrigins", map[string]string{"WEBAUTHN_ORIGINS": ""}},
		{"OnlyCommasInOrigins", map[string]string{"WEBAUTHN_ORIGINS": " , "}},
		{"BadPrivateKey", map[string]string{"JWT_PRIVATE_KEY": "not a key"}},
		{"BadTTL", map[string]string{"ACCESS_TOKEN_TTL": "five minutes"}},
		{"NegativeTTL", map[string]string{"REFRESH_TOKEN_TTL": "-1h"}},
		{"BadSessionMaxAge", map[string]string{"SESSION_MAX_AGE": "90d"}},
		{"MissingUserServiceURL", map[string]string{"USER_SERVICE_URL": ""}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setRequired(t, "beta")

			for k, v := range tt.env {
				t.Setenv(k, v)
			}

			assert.Panics(t, func() { Load() })
		})
	}
}
