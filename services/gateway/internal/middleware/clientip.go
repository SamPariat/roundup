package middleware

import "github.com/gofiber/fiber/v3"

// clientIPHeader carries the caller's address on Render. Render serves every
// service through Cloudflare (render.com/docs/ddos-protection), which sets
// CF-Connecting-IP to the address that connected to it
// (developers.cloudflare.com/fundamentals/reference/http-headers).
//
// X-Forwarded-For is not used: Render's proxy appends to whatever the client
// sent, so its leftmost entry (what Fiber returns) is client-controlled, and
// its rightmost entry is a Cloudflare edge address, so a right-to-left walk
// would need Cloudflare's IP ranges kept here as trusted proxies.
// True-Client-IP carries the same value, but Cloudflare documents it for
// Enterprise plans only.
const clientIPHeader = "CF-Connecting-IP"

// ClientIPConfig makes c.IP() the caller's real address, which the auth rate
// limit and the access log key on; otherwise every caller would share the
// address of Render's proxy.
//
// The header is believed only from a private-network peer: on Render that is
// always its proxy (a 10.x address), while a direct public peer cannot
// exist, and if one did its header would be ignored. Without the header, as
// under docker-compose, c.IP() is the peer's address. IP validation makes a
// malformed header fall back to the peer too, never become one shared key.
func ClientIPConfig() fiber.Config {
	return fiber.Config{
		TrustProxy:         true,
		TrustProxyConfig:   fiber.TrustProxyConfig{Private: true},
		ProxyHeader:        clientIPHeader,
		EnableIPValidation: true,
	}
}
