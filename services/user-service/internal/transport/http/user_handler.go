package http

import (
	"github.com/SamPariat/roundup/services/user-service/internal/application"
	"github.com/SamPariat/roundup/services/user-service/internal/domain"
	"github.com/SamPariat/roundup/services/user-service/internal/transport/http/dtos"
	"github.com/SamPariat/roundup/shared/middleware"
	"github.com/SamPariat/roundup/shared/response"
	"github.com/gofiber/fiber/v3"
)

// UserHandler handles HTTP requests for the user endpoints. On /me routes the
// caller's user ID comes from the X-User-ID header via middleware.UserIDFrom.
type UserHandler struct {
	uc *application.UserUseCase
}

// NewUserHandler constructs a UserHandler with the given use case.
func NewUserHandler(uc *application.UserUseCase) *UserHandler {
	return &UserHandler{uc: uc}
}

// Create handles POST /api/v1/users, called by auth-service at signup. Returns
// 201 for a new user and 200 if the ID already existed.
func (h *UserHandler) Create(c fiber.Ctx) error {
	var req dtos.CreateUserRequest
	if err := c.Bind().Body(&req); err != nil {
		return response.Error(c, fiber.StatusBadRequest, err)
	}

	user, created, err := h.uc.Create(c.Context(), domain.CreateUserCommand{
		ID:       req.ID,
		Username: req.Username,
		Name:     req.Name,
	})
	if err != nil {
		return response.Error(c, errorStatus(err), err)
	}

	status := fiber.StatusOK
	if created {
		status = fiber.StatusCreated
	}

	return c.Status(status).JSON(response.OK(dtos.UserToResponse(user)))
}

// UsernameAvailability handles GET /internal/v1/usernames/:username, called by
// auth-service before it asks for a passkey.
func (h *UserHandler) UsernameAvailability(c fiber.Ctx) error {
	available, err := h.uc.UsernameAvailable(c.Context(), c.Params("username"))
	if err != nil {
		return response.Error(c, errorStatus(err), err)
	}

	return c.Status(fiber.StatusOK).JSON(response.OK(dtos.UsernameAvailabilityResponse{Available: available}))
}

// GetMe handles GET /api/v1/users/me.
func (h *UserHandler) GetMe(c fiber.Ctx) error {
	user, err := h.uc.Get(c.Context(), middleware.UserIDFrom(c))
	if err != nil {
		return response.Error(c, errorStatus(err), err)
	}

	return c.Status(fiber.StatusOK).JSON(response.OK(dtos.UserToResponse(user)))
}

// UpdateMe handles PATCH /api/v1/users/me.
func (h *UserHandler) UpdateMe(c fiber.Ctx) error {
	var req dtos.UpdateProfileRequest
	if err := c.Bind().Body(&req); err != nil {
		return response.Error(c, fiber.StatusBadRequest, err)
	}

	user, err := h.uc.UpdateProfile(c.Context(), domain.UpdateProfileCommand{
		UserID:    middleware.UserIDFrom(c),
		Name:      req.Name,
		AvatarURL: req.AvatarURL,
	})
	if err != nil {
		return response.Error(c, errorStatus(err), err)
	}

	return c.Status(fiber.StatusOK).JSON(response.OK(dtos.UserToResponse(user)))
}

// DeleteMe handles DELETE /api/v1/users/me.
func (h *UserHandler) DeleteMe(c fiber.Ctx) error {
	if err := h.uc.Delete(c.Context(), middleware.UserIDFrom(c)); err != nil {
		return response.Error(c, errorStatus(err), err)
	}

	return c.SendStatus(fiber.StatusNoContent)
}
