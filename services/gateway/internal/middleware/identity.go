// Package middleware holds the gateway's own middleware: identity, the only
// place where a caller's identity is established for the rest of the system,
// plus CORS, the auth rate limits and the client-IP config.
package middleware

import (
	"strings"

	"github.com/SamPariat/roundup/shared/authtoken"
	sharedmw "github.com/SamPariat/roundup/shared/middleware"
	"github.com/SamPariat/roundup/shared/response"
	"github.com/gofiber/fiber/v3"
)

// StripIdentity removes any X-User-ID or X-Internal-Caller the client sent.
// Upstream services trust both completely: only RequireAuth may set the first,
// and only a service calling another directly may send the second. Mount it
// globally, before any route.
func StripIdentity() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Request().Header.Del(sharedmw.UserIDHeader)
		c.Request().Header.Del(sharedmw.InternalCallerHeader)

		return c.Next()
	}
}

// RequireAuth verifies the "Authorization: Bearer <access token>" header with
// keys and forwards the token's user as X-User-ID. Requests without a valid
// token get 401 and never reach an upstream service.
func RequireAuth(keys authtoken.KeySet) fiber.Handler {
	return func(c fiber.Ctx) error {
		token, ok := strings.CutPrefix(c.Get(fiber.HeaderAuthorization), "Bearer ")
		if !ok || token == "" {
			return unauthorized(c, "missing bearer token")
		}

		claims, err := authtoken.Verify(keys, token)
		if err != nil {
			return unauthorized(c, "invalid or expired access token")
		}

		c.Request().Header.Set(sharedmw.UserIDHeader, claims.UserID)
		sharedmw.SetUserID(c, claims.UserID)

		return c.Next()
	}
}

func unauthorized(c fiber.Ctx, msg string) error {
	c.Set(fiber.HeaderWWWAuthenticate, "Bearer")

	return c.Status(fiber.StatusUnauthorized).JSON(response.Fail[any](msg))
}
