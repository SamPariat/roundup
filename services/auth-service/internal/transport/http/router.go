package http

import (
	"github.com/SamPariat/roundup/shared/api"
	"github.com/SamPariat/roundup/shared/middleware"
	"github.com/gofiber/fiber/v3"
)

// Handlers group all HTTP handlers for dependency injection into RegisterRoutes.
// Add new handlers here as features are built — one field per handler.
type Handlers struct {
	Auth     *AuthHandler
	Passkeys *PasskeyHandler
}

// RegisterRoutes mounts all route groups onto the Fiber app.
// Public routes are versioned under /api/v1; those managing passkeys or ending
// every session need the caller's ID from the gateway. The revoke route is for
// user-service only.
func RegisterRoutes(app *fiber.App, h *Handlers) {
	auth := app.Group(api.V1 + "/auth")

	auth.Post("/passkeys/register/begin", h.Passkeys.BeginRegistration)
	auth.Post("/passkeys/register/finish", h.Passkeys.FinishRegistration)
	auth.Post("/passkeys/login/begin", h.Passkeys.BeginLogin)
	auth.Post("/passkeys/login/finish", h.Passkeys.FinishLogin)
	auth.Post("/recovery/begin", h.Passkeys.BeginRecovery)
	auth.Post("/passkeys/add/begin", middleware.UserID(), h.Passkeys.BeginAddPasskey)
	auth.Post("/passkeys/add/finish", middleware.UserID(), h.Passkeys.FinishAddPasskey)
	auth.Get("/passkeys", middleware.UserID(), h.Passkeys.ListPasskeys)
	auth.Delete("/passkeys/:passkeyID", middleware.UserID(), h.Passkeys.RemovePasskey)
	auth.Post("/refresh", h.Auth.Refresh)
	auth.Post("/logout", h.Auth.Logout)
	auth.Delete("/sessions", middleware.UserID(), h.Auth.LogoutAll)

	app.Post(api.InternalUsersPath+"/:userID/revoke", middleware.InternalCaller(), h.Passkeys.RevokeUser)
}
