package http

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SamPariat/roundup/shared/api"
	"github.com/SamPariat/roundup/shared/api/apitest"
	"github.com/SamPariat/roundup/shared/middleware"
	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRoutesAreDocumented(t *testing.T) {
	app := fiber.New()
	RegisterRoutes(app, &Handlers{Venue: &VenueHandler{}, Favorite: &FavoriteHandler{}, History: &HistoryHandler{}})

	apitest.AssertRoutesDocumented(t, app, api.VenueService)
}

// Only other services may call the /internal routes.
func TestInternalRoutesNeedACaller(t *testing.T) {
	app := fiber.New()
	RegisterRoutes(app, &Handlers{Venue: &VenueHandler{}, Favorite: &FavoriteHandler{}, History: &HistoryHandler{}})

	for caller, want := range map[string]int{"": fiber.StatusNotFound, api.EventService: fiber.StatusBadRequest} {
		req := httptest.NewRequest(http.MethodPost, api.VenuePhotoURLsPath, strings.NewReader("not json"))
		req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)

		if caller != "" {
			req.Header.Set(middleware.InternalCallerHeader, caller)
		}

		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, want, resp.StatusCode, "caller %q", caller)
	}
}
