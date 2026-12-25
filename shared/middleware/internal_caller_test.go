package middleware

import (
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInternalCaller(t *testing.T) {
	app := fiber.New()
	app.Post("/internal", InternalCaller(), func(c fiber.Ctx) error { return c.SendStatus(fiber.StatusNoContent) })

	for caller, want := range map[string]int{"": fiber.StatusNotFound, "auth-service": fiber.StatusNoContent} {
		req := httptest.NewRequestWithContext(t.Context(), fiber.MethodPost, "/internal", nil)
		if caller != "" {
			req.Header.Set(InternalCallerHeader, caller)
		}

		resp, err := app.Test(req)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())

		assert.Equal(t, want, resp.StatusCode, "caller %q", caller)
	}
}
