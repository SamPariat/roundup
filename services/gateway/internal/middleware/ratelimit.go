package middleware

import (
	"net/netip"
	"time"

	"github.com/SamPariat/roundup/shared/response"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/limiter"
)

const (
	// rateLimitWindow is the window both auth route limits count over.
	rateLimitWindow = 15 * time.Minute

	// authRateLimitMax is how many requests one client gets per window on the
	// login routes.
	authRateLimitMax = 20

	// sessionRateLimitMax is how many requests one client gets per window on
	// refresh and logout. It is loose because refresh tokens are 256-bit, so
	// guessing one is hopeless; access tokens last 5 minutes, so each active
	// user refreshes about 3 times per window; and many mobile users share one
	// IP address (carrier NAT).
	sessionRateLimitMax = 300

	// ipv6ClientBits is the prefix that identifies one IPv6 client: a
	// subscriber normally controls a whole /64, so counting each address would
	// hand them a fresh allowance for every one.
	ipv6ClientBits = 64
)

// AuthRateLimit limits how often one client may call the unauthenticated
// /auth/* routes. It complements auth-service's per-phone limits (3 codes per
// 15 minutes, 5 guesses per code), which can't stop one client cycling
// through many phone numbers. Counters are kept in memory, so each gateway
// instance limits independently; that is acceptable while beta runs few
// instances.
func AuthRateLimit() fiber.Handler {
	return rateLimit(authRateLimitMax)
}

// SessionRateLimit limits how often one client may call /auth/refresh and
// /auth/logout, counted apart from AuthRateLimit so that neither uses up the
// other's allowance.
func SessionRateLimit() fiber.Handler {
	return rateLimit(sessionRateLimitMax)
}

// rateLimit returns a limiter with its own counters.
func rateLimit(maxRequests int) fiber.Handler {
	return limiter.New(limiter.Config{
		Max:        maxRequests,
		Expiration: rateLimitWindow,
		KeyGenerator: func(c fiber.Ctx) string {
			return clientKey(c.IP())
		},
		LimitReached: func(c fiber.Ctx) error {
			return c.Status(fiber.StatusTooManyRequests).
				JSON(response.Fail[any]("too many requests, try again later"))
		},
	})
}

// clientKey is what a caller at ip is counted as: an IPv4 address (IPv4-mapped
// IPv6 included) on its own, an IPv6 address as its /64 network.
func clientKey(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}

	addr = addr.Unmap()
	if addr.Is4() {
		return addr.String()
	}

	return netip.PrefixFrom(addr, ipv6ClientBits).Masked().String()
}
