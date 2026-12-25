package http

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SamPariat/roundup/shared/api"
	"github.com/SamPariat/roundup/shared/api/apitest"
	"github.com/SamPariat/roundup/shared/middleware"
	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestRoutesAreDocumented(t *testing.T) {
	app := fiber.New()
	RegisterRoutes(app, &Handlers{Event: &EventHandler{}})

	apitest.AssertRoutesDocumented(t, app, api.EventService)
}

// Only other services may call the /internal routes.
func TestInternalRoutesNeedACaller(t *testing.T) {
	app := fiber.New()
	// The handlers have no use-case, so reaching one panics and answers 500.
	app.Use(middleware.Recover(zap.NewNop()))
	RegisterRoutes(app, &Handlers{Event: &EventHandler{}})

	for _, path := range []string{"/internal/v1/events/confirm-due", "/internal/v1/events/close-due"} {
		for caller, want := range map[string]int{"": fiber.StatusNotFound, "scheduler-service": fiber.StatusInternalServerError} {
			req := httptest.NewRequest(http.MethodPost, path, nil)
			if caller != "" {
				req.Header.Set(middleware.InternalCallerHeader, caller)
			}

			resp, err := app.Test(req)
			require.NoError(t, err)
			assert.Equal(t, want, resp.StatusCode, "%s caller %q", path, caller)
		}
	}
}
