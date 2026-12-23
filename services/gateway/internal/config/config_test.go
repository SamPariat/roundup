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

func setRequired(t *testing.T) {
	t.Helper()

	pub, _, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	der, err := x509.MarshalPKIXPublicKey(pub)
	require.NoError(t, err)

	t.Setenv("APP_ENV", "beta")
	t.Setenv("AUTH_SERVICE_URL", "http://localhost:3001")
	t.Setenv("USER_SERVICE_URL", "http://localhost:3002")
	t.Setenv("EVENT_SERVICE_URL", "http://localhost:3003")
	t.Setenv("VENUE_SERVICE_URL", "http://localhost:3006")
	t.Setenv("JWT_PUBLIC_KEYS", string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})))
}

func TestLoadDefaults(t *testing.T) {
	setRequired(t)

	cfg := Load()

	assert.Equal(t, "8080", cfg.Port)
	assert.Empty(t, cfg.Host, "listen on every interface unless HOST is set")
	assert.Equal(t, 10*time.Second, cfg.UpstreamTimeout)
	assert.Equal(t, "http://localhost:3002", cfg.Upstreams.User)
	assert.Len(t, cfg.JWTPublicKeys, 1)
	assert.Empty(t, cfg.CORSAllowedOrigins, "CORS is off unless origins are configured")
}

func TestLoadCORSAllowedOrigins(t *testing.T) {
	setRequired(t)
	t.Setenv("CORS_ALLOWED_ORIGINS", "http://localhost:8081, https://app.example.com")

	assert.Equal(t, []string{"http://localhost:8081", "https://app.example.com"}, Load().CORSAllowedOrigins)
}

func TestLoadPanics(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"MissingEventURL": {"EVENT_SERVICE_URL": ""},
		"MissingVenueURL": {"VENUE_SERVICE_URL": ""},
		"BadPublicKey":    {"JWT_PUBLIC_KEYS": "not a key"},
		"OldKeyNameOnly":  {"JWT_PUBLIC_KEYS": "", "JWT_PUBLIC_KEY": "not read"},
		"BadTimeout":      {"UPSTREAM_TIMEOUT": "ten seconds"},
	} {
		t.Run(name, func(t *testing.T) {
			setRequired(t)

			for k, v := range env {
				t.Setenv(k, v)
			}

			assert.Panics(t, func() { Load() })
		})
	}
}
