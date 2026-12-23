package http

import (
	"github.com/SamPariat/roundup/shared/api"
	"github.com/SamPariat/roundup/shared/middleware"
	"github.com/gofiber/fiber/v3"
)

// Handlers group all HTTP handlers for dependency injection into RegisterRoutes.
// Add new handlers here as features are built — one field per handler.
type Handlers struct {
	Auth *AuthHandler
}

// RegisterRoutes mounts all route groups onto the Fiber app.
// All routes are versioned under /api/v1. They are public, except that ending
// every session needs the caller's ID from the gateway.
func RegisterRoutes(app *fiber.App, h *Handlers) {
	auth := app.Group(api.V1 + "/auth")

	auth.Post("/otp/request", h.Auth.RequestOTP)
	auth.Post("/otp/verify", h.Auth.VerifyOTP)
	auth.Post("/refresh", h.Auth.Refresh)
	auth.Post("/logout", h.Auth.Logout)
	auth.Delete("/sessions", middleware.UserID(), h.Auth.LogoutAll)
}
