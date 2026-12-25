package http

import (
	"context"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SamPariat/roundup/services/user-service/internal/application"
	"github.com/SamPariat/roundup/services/user-service/internal/domain"
	"github.com/SamPariat/roundup/services/user-service/internal/policy"
	"github.com/SamPariat/roundup/shared/api"
	"github.com/SamPariat/roundup/shared/authz"
	"github.com/SamPariat/roundup/shared/middleware"
	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// user_handler_test.go drives the user routes and squad member adds through
// the router, with real use cases over in-memory fakes of the ports.

const callerID = "7dc92d84-1950-43d6-b676-debacf84d830"

// stubUsers answers every UserRepository call from its fields. Methods the
// tests never reach come from the embedded nil interface.
type stubUsers struct {
	domain.UserRepository

	user    *domain.User
	created bool
	taken   bool
	err     error
}

func (s *stubUsers) Create(context.Context, domain.CreateUserCommand) (*domain.User, bool, error) {
	return s.user, s.created, s.err
}

func (s *stubUsers) GetByID(context.Context, string) (*domain.User, error) { return s.user, s.err }

func (s *stubUsers) GetByUsername(context.Context, string) (*domain.User, error) {
	return s.user, s.err
}

func (s *stubUsers) UsernameTaken(context.Context, string) (bool, error) { return s.taken, s.err }

func (s *stubUsers) Exists(context.Context, string) (bool, error) { return s.user != nil, nil }

func (s *stubUsers) SoftDelete(context.Context, string) error { return nil }

type stubTokens struct{ domain.DeviceTokenRepository }

func (stubTokens) DeleteAllForUser(context.Context, string) error { return nil }

type stubRevoker struct{ err error }

func (s stubRevoker) Revoke(context.Context, string) error { return s.err }

type stubSquads struct{ domain.SquadRepository }

func (stubSquads) GetMember(context.Context, string, string) (*domain.SquadMember, error) {
	return &domain.SquadMember{Role: domain.RoleMember}, nil
}

func (stubSquads) AddMember(_ context.Context, _, userID string, _ int) (*domain.SquadMember, error) {
	return &domain.SquadMember{UserID: userID, Role: domain.RoleMember}, nil
}

func newApp(t *testing.T, users *stubUsers, revoker stubRevoker) *fiber.App {
	t.Helper()

	authorizer, err := authz.New[domain.Role, domain.Action](policy.CSV)
	require.NoError(t, err)

	app := fiber.New()
	RegisterRoutes(app, &Handlers{
		User:        NewUserHandler(application.NewUserUseCase(users, stubTokens{}, revoker)),
		DeviceToken: &DeviceTokenHandler{},
		Squad:       NewSquadHandler(application.NewSquadUseCase(stubSquads{}, users, authorizer)),
	})

	return app
}

// send makes a request as the caller, marked as an internal call when
// internal is set, and returns the status and body.
func send(t *testing.T, app *fiber.App, method, path, body string, internal bool) (int, string) {
	t.Helper()

	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(middleware.UserIDHeader, callerID)

	if internal {
		req.Header.Set(middleware.InternalCallerHeader, api.AuthService)
	}

	resp, err := app.Test(req)
	require.NoError(t, err)

	defer func() { _ = resp.Body.Close() }()

	got, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	return resp.StatusCode, string(got)
}

var asha = &domain.User{ID: callerID, Username: "asha", Name: "Asha"}

const createBody = `{"id":"` + callerID + `","username":"asha","name":"Asha"}`

func TestCreateUser(t *testing.T) {
	tests := []struct {
		name  string
		users stubUsers
		body  string
		want  int
	}{
		{name: "Created", users: stubUsers{user: asha, created: true}, body: createBody, want: fiber.StatusCreated},
		{name: "Retry", users: stubUsers{user: asha}, body: createBody, want: fiber.StatusOK},
		{name: "BadJSON", body: `{`, want: fiber.StatusBadRequest},
		{name: "BadUsername", body: `{"id":"` + callerID + `","username":"a","name":"Asha"}`, want: fiber.StatusBadRequest},
		{name: "BadName", body: `{"id":"` + callerID + `","username":"asha","name":" "}`, want: fiber.StatusBadRequest},
		{name: "BadID", users: stubUsers{err: domain.ErrInvalidUserID}, body: createBody, want: fiber.StatusBadRequest},
		{name: "UsernameTaken", users: stubUsers{err: domain.ErrUsernameTaken}, body: createBody, want: fiber.StatusConflict},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, body := send(t, newApp(t, &tt.users, stubRevoker{}), "POST", "/api/v1/users", tt.body, true)

			assert.Equal(t, tt.want, status, body)

			if status < fiber.StatusBadRequest {
				assert.Contains(t, body, `"username":"asha"`)
			}
		})
	}
}

func TestUsernameAvailability(t *testing.T) {
	for taken, want := range map[bool]string{false: `"available":true`, true: `"available":false`} {
		status, body := send(t, newApp(t, &stubUsers{taken: taken}, stubRevoker{}), "GET", "/internal/v1/usernames/asha", "", true)

		assert.Equal(t, fiber.StatusOK, status)
		assert.Contains(t, body, want)
	}

	status, _ := send(t, newApp(t, &stubUsers{}, stubRevoker{}), "GET", "/internal/v1/usernames/a-b", "", true)
	assert.Equal(t, fiber.StatusBadRequest, status)
}

func TestInternalRoutesAreHiddenWithoutInternalCaller(t *testing.T) {
	app := newApp(t, &stubUsers{user: asha, created: true}, stubRevoker{})

	for _, route := range []struct{ method, path, body string }{
		{"POST", "/api/v1/users", createBody},
		{"POST", "/api/v1/users/", createBody},
		{"POST", "/API/V1/USERS", createBody},
		{"GET", "/internal/v1/usernames/asha", ""},
		{"GET", "/Internal/V1/Usernames/asha/", ""},
	} {
		status, body := send(t, app, route.method, route.path, route.body, false)

		assert.Equal(t, fiber.StatusNotFound, status, route.path)
		assert.NotContains(t, body, "asha", route.path)
	}
}

func TestContactLookupIsGone(t *testing.T) {
	status, _ := send(t, newApp(t, &stubUsers{}, stubRevoker{}), "POST", "/api/v1/users/lookup", `{}`, true)

	assert.Equal(t, fiber.StatusNotFound, status)
}

func TestGetMeReturnsUsername(t *testing.T) {
	status, body := send(t, newApp(t, &stubUsers{user: asha}, stubRevoker{}), "GET", "/api/v1/users/me", "", false)

	assert.Equal(t, fiber.StatusOK, status)
	assert.Contains(t, body, `"username":"asha"`)
	assert.NotContains(t, body, "phone")
}

func TestUpdateMeRejectsLongName(t *testing.T) {
	body := `{"name":"` + strings.Repeat("a", 51) + `"}`

	status, _ := send(t, newApp(t, &stubUsers{user: asha}, stubRevoker{}), "PATCH", "/api/v1/users/me", body, false)

	assert.Equal(t, fiber.StatusBadRequest, status)
}

func TestDeleteMe(t *testing.T) {
	tests := []struct {
		name    string
		users   stubUsers
		revoker stubRevoker
		want    int
	}{
		{name: "Deleted", users: stubUsers{user: asha}, want: fiber.StatusNoContent},
		{name: "UnknownUser", want: fiber.StatusNotFound},
		{
			name:    "AuthServiceDown",
			users:   stubUsers{user: asha},
			revoker: stubRevoker{err: domain.ErrAuthServiceUnavailable},
			want:    fiber.StatusServiceUnavailable,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, body := send(t, newApp(t, &tt.users, tt.revoker), "DELETE", "/api/v1/users/me", "", false)

			assert.Equal(t, tt.want, status, body)
		})
	}
}

func TestAddMemberByUsername(t *testing.T) {
	tests := []struct {
		name  string
		users stubUsers
		body  string
		want  int
	}{
		{name: "Added", users: stubUsers{user: asha}, body: `{"username":"asha"}`, want: fiber.StatusCreated},
		{name: "InvalidUsername", body: `{"username":"a"}`, want: fiber.StatusBadRequest},
		{name: "NoUsername", body: `{}`, want: fiber.StatusBadRequest},
		{name: "UnknownUsername", users: stubUsers{err: domain.ErrUserNotFound}, body: `{"username":"asha"}`, want: fiber.StatusNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, body := send(t, newApp(t, &tt.users, stubRevoker{}), "POST", "/api/v1/squads/s1/members", tt.body, false)

			assert.Equal(t, tt.want, status, body)
		})
	}
}
