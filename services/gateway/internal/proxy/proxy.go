// Package proxy forwards gateway requests to upstream services.
package proxy

import (
	"bytes"
	"errors"
	"net/url"
	"strings"
	"sync"
	"time"

	sharedmw "github.com/SamPariat/roundup/shared/middleware"
	"github.com/SamPariat/roundup/shared/response"
	"github.com/gofiber/fiber/v3"
	fiberproxy "github.com/gofiber/fiber/v3/middleware/proxy"
)

var allowInternal sync.Once

// allowInternalUpstreams relaxes Fiber's proxy policy, which by default
// refuses private and loopback addresses to stop SSRF. Upstream services are
// internal by design, and the policy has no per-host allowlist, so private
// addresses are allowed. This is safe only because To never lets a client
// choose the host: the URL is always a configured base URL plus the request
// path, which starts with "/". Every other default (hop-by-hop header
// stripping, http/https only, no HTTPS downgrade) stays on.
func allowInternalUpstreams() {
	allowInternal.Do(func() {
		policy := fiberproxy.DefaultSecurityPolicy()
		policy.AllowPrivateIPs = true
		fiberproxy.WithSecurityPolicy(policy)
	})
}

// errPathChanges refuses a request whose path would reach the upstream
// different from how it was matched.
var errPathChanges = errors.New("invalid path")

// pathChanges reports whether the path would arrive with other segments than
// the ones its route was matched on. Routes match the path as sent, but it is
// forwarded decoded and with ".." resolved: "/squads/..%2fusers" would pass as
// a squad and arrive at user-service's internal create route. Encoded
// characters inside a segment, such as the "%3A" of a push token, are fine.
func pathChanges(c fiber.Ctx) bool {
	matched := c.Path()

	decoded, err := url.PathUnescape(matched)
	if err != nil {
		return true
	}

	return decoded != string(c.Request().URI().Path()) || strings.Count(decoded, "/") != strings.Count(matched, "/")
}

// corsHeader is one response header the cors middleware set.
type corsHeader struct{ key, value []byte }

// corsHeaders copies the Access-Control-* and Vary headers already on the
// response, so they can be put back after the upstream's response replaces it.
func corsHeaders(c fiber.Ctx) []corsHeader {
	var saved []corsHeader

	for key, value := range c.Response().Header.All() {
		if bytes.HasPrefix(bytes.ToLower(key), []byte("access-control-")) || bytes.EqualFold(key, []byte(fiber.HeaderVary)) {
			saved = append(saved, corsHeader{bytes.Clone(key), bytes.Clone(value)})
		}
	}

	return saved
}

// To returns a handler that forwards the request unchanged — same method,
// path, query, headers and body — to the service at baseURL (from config,
// never from the request), and relays its response. The request ID is passed
// along so upstream logs can be matched with the gateway's. An unreachable or
// slow upstream yields 502; a path that would change on the way, or that the
// proxy refuses, yields 400.
func To(baseURL string, timeout time.Duration) fiber.Handler {
	allowInternalUpstreams()

	return func(c fiber.Ctx) error {
		if pathChanges(c) {
			return response.Error(c, fiber.StatusBadRequest, errPathChanges)
		}

		id := sharedmw.RequestIDFrom(c)
		if id != "" {
			c.Request().Header.Set(sharedmw.RequestIDHeader, id)
		}

		// Same for the CORS headers set before this handler ran.
		cors := corsHeaders(c)

		sharedmw.SetServiceURL(c, baseURL)

		target := baseURL + string(c.Request().URI().RequestURI())
		err := fiberproxy.DoTimeout(c, target, timeout)

		// The upstream's response replaces ours wholesale, so restore the
		// request ID the caller should see.
		if id != "" {
			c.Set(sharedmw.RequestIDHeader, id)
		}

		// A request the proxy refuses before sending leaves our response in
		// place, so drop these first or a browser sees each one twice.
		if err != nil {
			for _, h := range cors {
				c.Response().Header.DelBytes(h.key)
			}
		}

		for _, h := range cors {
			c.Response().Header.AddBytesKV(h.key, h.value)
		}

		// The proxy itself refuses malformed paths. That is the client's
		// mistake, so it must not count as an upstream failure.
		if errors.Is(err, fiber.ErrBadRequest) {
			return response.Error(c, fiber.StatusBadRequest, err)
		}

		if err != nil {
			return response.Error(c, fiber.StatusBadGateway, err)
		}

		return nil
	}
}
