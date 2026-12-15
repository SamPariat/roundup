package middleware

import (
	"errors"

	"github.com/gofiber/fiber/v3"
)

// statusOf is the status the client receives. Fiber runs the error handler
// only after the whole chain has returned, so when err is non-nil the
// response still holds the status from before it (usually 200). The status is
// then the one fiber.DefaultErrorHandler, which every service uses, will
// write: a *fiber.Error's code, else 500.
func statusOf(c fiber.Ctx, err error) int {
	if err == nil {
		return c.Response().StatusCode()
	}

	if fiberErr, ok := errors.AsType[*fiber.Error](err); ok {
		return fiberErr.Code
	}

	return fiber.StatusInternalServerError
}
