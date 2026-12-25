// Package http registers the gateway's HTTP routes: which paths are public,
// which need an access token, and which upstream service each one goes to.
package http

import (
	"time"

	"github.com/SamPariat/roundup/services/gateway/internal/config"
	"github.com/SamPariat/roundup/services/gateway/internal/middleware"
	"github.com/SamPariat/roundup/services/gateway/internal/proxy"
	"github.com/SamPariat/roundup/shared/api"
	"github.com/SamPariat/roundup/shared/authtoken"
	"github.com/SamPariat/roundup/shared/response"
	"github.com/gofiber/fiber/v3"
)

// RegisterRoutes mounts the /api/v1 routes. Client-sent identity headers must
// already be stripped (middleware.StripIdentity, mounted globally).
func RegisterRoutes(app *fiber.App, upstreams config.Upstreams, keys authtoken.KeySet, timeout time.Duration) {
	auth := middleware.RequireAuth(keys)
	v1 := app.Group(api.V1)

	// Logging out everywhere and managing passkeys act on the signed-in user,
	// unlike the other /auth routes, so they need a token. Registered before
	// the public routes so they win. The passkey routes that take a second
	// token count against the login limit, so that token cannot be guessed at
	// without bound.
	login := middleware.AuthRateLimit()

	v1.Delete("/auth/sessions", auth, proxy.To(upstreams.Auth, timeout))
	v1.All("/auth/passkeys/add/*", auth, login, proxy.To(upstreams.Auth, timeout))
	v1.Get("/auth/passkeys", auth, proxy.To(upstreams.Auth, timeout))
	v1.Delete("/auth/passkeys/:passkeyID", auth, login, proxy.To(upstreams.Auth, timeout))

	// Public: login and token refresh are how a client gets a token. Being
	// unauthenticated, they are rate limited per client IP; refresh and logout,
	// which every signed-in client calls, more loosely.
	session := middleware.SessionRateLimit()
	v1.All("/auth/refresh", session, proxy.To(upstreams.Auth, timeout))
	v1.All("/auth/logout", session, proxy.To(upstreams.Auth, timeout))
	v1.All("/auth/*", login, proxy.To(upstreams.Auth, timeout))

	// Creating users is internal: auth-service calls user-service directly at
	// signup. Registered before the /users group so it wins.
	app.Post(api.UsersPath, notFoundHandler)

	v1.Group("/users", auth).All("/*", proxy.To(upstreams.User, timeout))

	v1.Group("/venues", auth).All("/*", proxy.To(upstreams.Venue, timeout))

	// A squad's favorites and history live in venue-service and its events in
	// event-service; the squad itself and its members live in user-service. The specific groups are registered
	// first so they win over the /squads catch-all.
	v1.Group("/squads/:squadID/favorites", auth).All("/*", proxy.To(upstreams.Venue, timeout))
	v1.Group("/squads/:squadID/history", auth).All("/*", proxy.To(upstreams.Venue, timeout))
	v1.Group("/squads/:squadID/events", auth).All("/*", proxy.To(upstreams.Event, timeout))
	v1.Group("/squads", auth).All("/*", proxy.To(upstreams.User, timeout))

	v1.Group("/events", auth).All("/*", proxy.To(upstreams.Event, timeout))

	// Services that don't exist yet.
	for _, name := range []string{"billing", "media", "realtime"} {
		v1.All("/"+name+"/*", notImplementedHandler)
	}
}

// notFoundHandler answers 404 for routes the gateway deliberately hides, such
// as the internal POST /api/v1/users.
func notFoundHandler(c fiber.Ctx) error {
	return c.Status(fiber.StatusNotFound).JSON(response.Fail[any]("not found"))
}

// notImplementedHandler answers for route groups whose service isn't built yet.
func notImplementedHandler(c fiber.Ctx) error {
	return c.Status(fiber.StatusNotImplemented).JSON(response.Fail[any]("not implemented yet"))
}
