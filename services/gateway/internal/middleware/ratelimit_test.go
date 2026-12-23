package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// limited returns a function that sends one request from ip through limit and
// returns the status. The app takes c.IP() as main.go's does, from the header
// a private-network proxy sets.
func limited(t *testing.T, limit fiber.Handler) func(ip string) int {
	t.Helper()

	config := ClientIPConfig()
	config.TrustProxyConfig.Proxies = []string{"0.0.0.0"} // app.Test's peer
	app := fiber.New(config)
	app.Post("/", limit, func(c fiber.Ctx) error {
		return c.SendStatus(fiber.StatusAccepted)
	})

	return func(ip string) int {
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		req.Header.Set(clientIPHeader, ip)

		resp, err := app.Test(req)
		require.NoError(t, err)

		return resp.StatusCode
	}
}

func TestRateLimitsBlockAfterMax(t *testing.T) {
	for name, tt := range map[string]struct {
		limit fiber.Handler
		max   int
	}{
		"Auth":    {AuthRateLimit(), 20},
		"Session": {SessionRateLimit(), 300},
	} {
		t.Run(name, func(t *testing.T) {
			call := limited(t, tt.limit)

			for i := range tt.max {
				require.Equal(t, fiber.StatusAccepted, call("203.0.113.1"), "request %d is within the limit", i+1)
			}

			assert.Equal(t, fiber.StatusTooManyRequests, call("203.0.113.1"))
			assert.Equal(t, fiber.StatusAccepted, call("203.0.113.2"), "another client has its own allowance")
		})
	}
}

func TestClientKey(t *testing.T) {
	for name, tt := range map[string]struct {
		a, b string
		same bool
	}{
		"IPv6SameSlash64":       {"2001:db8:1:2::1", "2001:db8:1:2:ffff:ffff:ffff:ffff", true},
		"IPv6OtherSlash64":      {"2001:db8:1:2::1", "2001:db8:1:3::1", false},
		"IPv4PerAddress":        {"203.0.113.1", "203.0.113.2", false},
		"IPv4MappedIsIPv4":      {"::ffff:203.0.113.1", "203.0.113.1", true},
		"IPv4MappedPerAddress":  {"::ffff:203.0.113.1", "::ffff:203.0.113.2", false},
		"IPv6ZoneIgnored":       {"fe80::1%eth0", "fe80::2%eth1", true},
		"NotAnAddressKeptWhole": {"a", "b", false},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.same, clientKey(tt.a) == clientKey(tt.b), "%s / %s", clientKey(tt.a), clientKey(tt.b))
		})
	}
}

func TestRateLimitCountsAnIPv6NetworkOnce(t *testing.T) {
	call := limited(t, AuthRateLimit())

	for range 20 {
		require.Equal(t, fiber.StatusAccepted, call("2001:db8::1"))
	}

	assert.Equal(t, fiber.StatusTooManyRequests, call("2001:db8::2"))
}
