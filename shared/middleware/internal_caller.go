package middleware

import (
	"github.com/SamPariat/roundup/shared/response"
	"github.com/gofiber/fiber/v3"
)

// InternalCallerHeader names the service making an internal call. The gateway
// deletes it from every client request, so only a service calling another
// directly can send it.
const InternalCallerHeader = "X-Internal-Caller"

// InternalCaller hides a route from everyone but other services: without
// InternalCallerHeader it answers 404. It backs up the gateway, which does not
// route internal paths, in case one is ever let through by mistake.
func InternalCaller() fiber.Handler {
	return func(c fiber.Ctx) error {
		if c.Get(InternalCallerHeader) == "" {
			return c.Status(fiber.StatusNotFound).JSON(response.Fail[any]("not found"))
		}

		return c.Next()
	}
}
