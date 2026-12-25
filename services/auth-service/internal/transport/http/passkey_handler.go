package http

import (
	"github.com/SamPariat/roundup/services/auth-service/internal/application"
	"github.com/SamPariat/roundup/services/auth-service/internal/transport/http/dtos"
	"github.com/SamPariat/roundup/shared/api"
	"github.com/SamPariat/roundup/shared/middleware"
	"github.com/SamPariat/roundup/shared/response"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

// PasskeyHandler handles HTTP requests for signup, login, recovery, and managing
// passkeys. Signing up, logging in and recovering are public, since they are how
// a client gets a token in the first place.
type PasskeyHandler struct {
	passkeys     *application.PasskeyUseCase
	cookieSecure bool
}

// NewPasskeyHandler constructs a PasskeyHandler with the given use case.
// cookieSecure is the same as for NewAuthHandler.
func NewPasskeyHandler(passkeys *application.PasskeyUseCase, cookieSecure bool) *PasskeyHandler {
	return &PasskeyHandler{passkeys: passkeys, cookieSecure: cookieSecure}
}

// BeginRegistration handles POST /api/v1/auth/passkeys/register/begin.
func (h *PasskeyHandler) BeginRegistration(c fiber.Ctx) error {
	var req dtos.BeginRegistrationRequest
	if err := c.Bind().Body(&req); err != nil {
		return response.Error(c, fiber.StatusBadRequest, err)
	}

	challenge, err := h.passkeys.BeginSignup(c.Context(), req.Name, req.Username)
	if err != nil {
		return response.Error(c, authErrorStatus(err), err)
	}

	return c.Status(fiber.StatusOK).JSON(response.OK(dtos.ChallengeToResponse(challenge)))
}

// FinishRegistration handles POST /api/v1/auth/passkeys/register/finish, which
// ends both a signup and a recovery.
func (h *PasskeyHandler) FinishRegistration(c fiber.Ctx) error {
	var req dtos.FinishPasskeyRequest
	if err := c.Bind().Body(&req); err != nil {
		return response.Error(c, fiber.StatusBadRequest, err)
	}

	result, err := h.passkeys.FinishRegistration(c.Context(), req.ChallengeToken, req.Credential)
	if err != nil {
		return response.Error(c, authErrorStatus(err), err)
	}

	signup := dtos.SignupToResponse(result)
	moveRefreshTokenToCookie(c, &signup.TokenPairResponse, h.cookieSecure)

	return c.Status(fiber.StatusCreated).JSON(response.OK(signup))
}

// BeginLogin handles POST /api/v1/auth/passkeys/login/begin.
func (h *PasskeyHandler) BeginLogin(c fiber.Ctx) error {
	challenge, err := h.passkeys.BeginLogin(c.Context())
	if err != nil {
		return response.Error(c, authErrorStatus(err), err)
	}

	return c.Status(fiber.StatusOK).JSON(response.OK(dtos.ChallengeToResponse(challenge)))
}

// FinishLogin handles POST /api/v1/auth/passkeys/login/finish.
func (h *PasskeyHandler) FinishLogin(c fiber.Ctx) error {
	var req dtos.FinishPasskeyRequest
	if err := c.Bind().Body(&req); err != nil {
		return response.Error(c, fiber.StatusBadRequest, err)
	}

	result, err := h.passkeys.FinishLogin(c.Context(), req.ChallengeToken, req.Credential)
	if err != nil {
		return response.Error(c, authErrorStatus(err), err)
	}

	login := dtos.LoginToResponse(result)
	moveRefreshTokenToCookie(c, &login.TokenPairResponse, h.cookieSecure)

	return c.Status(fiber.StatusOK).JSON(response.OK(login))
}

// BeginRecovery handles POST /api/v1/auth/recovery/begin.
func (h *PasskeyHandler) BeginRecovery(c fiber.Ctx) error {
	var req dtos.BeginRecoveryRequest
	if err := c.Bind().Body(&req); err != nil {
		return response.Error(c, fiber.StatusBadRequest, err)
	}

	challenge, err := h.passkeys.BeginRecovery(c.Context(), req.RecoveryCode)
	if err != nil {
		return response.Error(c, authErrorStatus(err), err)
	}

	return c.Status(fiber.StatusOK).JSON(response.OK(dtos.ChallengeToResponse(challenge)))
}

// BeginAddPasskey handles POST /api/v1/auth/passkeys/add/begin.
func (h *PasskeyHandler) BeginAddPasskey(c fiber.Ctx) error {
	var req dtos.BeginAddPasskeyRequest
	if err := c.Bind().Body(&req); err != nil {
		return response.Error(c, fiber.StatusBadRequest, err)
	}

	challenge, err := h.passkeys.BeginAdd(c.Context(), middleware.UserIDFrom(c), req.AddPasskeyToken)
	if err != nil {
		return response.Error(c, authErrorStatus(err), err)
	}

	return c.Status(fiber.StatusOK).JSON(response.OK(dtos.ChallengeToResponse(challenge)))
}

// FinishAddPasskey handles POST /api/v1/auth/passkeys/add/finish.
func (h *PasskeyHandler) FinishAddPasskey(c fiber.Ctx) error {
	var req dtos.FinishPasskeyRequest
	if err := c.Bind().Body(&req); err != nil {
		return response.Error(c, fiber.StatusBadRequest, err)
	}

	passkey, err := h.passkeys.FinishAdd(c.Context(), middleware.UserIDFrom(c), req.ChallengeToken, req.Credential)
	if err != nil {
		return response.Error(c, authErrorStatus(err), err)
	}

	return c.Status(fiber.StatusCreated).JSON(response.OK(dtos.PasskeyToResponse(*passkey)))
}

// ListPasskeys handles GET /api/v1/auth/passkeys.
func (h *PasskeyHandler) ListPasskeys(c fiber.Ctx) error {
	passkeys, err := h.passkeys.List(c.Context(), middleware.UserIDFrom(c))
	if err != nil {
		return response.Error(c, authErrorStatus(err), err)
	}

	return c.Status(fiber.StatusOK).JSON(response.OK(dtos.PasskeysToResponse(passkeys)))
}

// RemovePasskey handles DELETE /api/v1/auth/passkeys/:passkeyID.
func (h *PasskeyHandler) RemovePasskey(c fiber.Ctx) error {
	err := h.passkeys.Remove(c.Context(), middleware.UserIDFrom(c), c.Params("passkeyID"), c.Get(api.AddPasskeyTokenHeader))
	if err != nil {
		return response.Error(c, authErrorStatus(err), err)
	}

	return c.SendStatus(fiber.StatusNoContent)
}

// RevokeUser handles POST /internal/v1/users/:userID/revoke, which
// user-service calls when an account is deleted.
func (h *PasskeyHandler) RevokeUser(c fiber.Ctx) error {
	userID, err := uuid.Parse(c.Params("userID"))
	if err != nil {
		return response.Error(c, fiber.StatusBadRequest, err)
	}

	if err := h.passkeys.RevokeAccount(c.Context(), userID.String()); err != nil {
		return response.Error(c, authErrorStatus(err), err)
	}

	return c.SendStatus(fiber.StatusNoContent)
}
