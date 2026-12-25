package users

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/SamPariat/roundup/services/auth-service/internal/domain"
	sharedmw "github.com/SamPariat/roundup/shared/middleware"
	"github.com/SamPariat/roundup/shared/serviceclient"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const userID = "7dc92d84-1950-43d6-b676-debacf84d830"

var asha = domain.User{ID: userID, Username: "asha", Name: "Asha Rao"}

// userService answers every request with status and body after checking it
// names this service as the internal caller.
func userService(t *testing.T, status int, body string, check func(r *http.Request)) *UserServiceClient {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "auth-service", r.Header.Get(sharedmw.InternalCallerHeader))

		if check != nil {
			check(r)
		}

		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	return NewUserServiceClient(srv.URL)
}

func TestUsernameAvailable(t *testing.T) {
	for name, tt := range map[string]struct {
		status        int
		body          string
		want, wantErr bool
	}{
		"Free":       {status: 200, body: `{"success":true,"data":{"available":true}}`, want: true},
		"Taken":      {status: 200, body: `{"success":true,"data":{"available":false}}`},
		"NoField":    {status: 200, body: `{"success":true,"data":{}}`, wantErr: true},
		"NotJSON":    {status: 200, body: `<html>`, wantErr: true},
		"NotFound":   {status: 404, body: `{}`, wantErr: true},
		"ServerDown": {status: 500, body: `{}`, wantErr: true},
	} {
		t.Run(name, func(t *testing.T) {
			client := userService(t, tt.status, tt.body, func(r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, "/internal/v1/usernames/asha", r.URL.Path)
			})

			got, err := client.UsernameAvailable(t.Context(), "asha")

			if tt.wantErr {
				assert.ErrorIs(t, err, domain.ErrUserServiceUnavailable)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestCreateUser(t *testing.T) {
	for name, tt := range map[string]struct {
		status int
		want   error
	}{
		"Created":    {status: http.StatusCreated},
		"Retried":    {status: http.StatusOK},
		"Taken":      {status: http.StatusConflict, want: domain.ErrUsernameTaken},
		"BadRequest": {status: http.StatusBadRequest, want: domain.ErrUserServiceUnavailable},
		"ServerDown": {status: http.StatusInternalServerError, want: domain.ErrUserServiceUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			client := userService(t, tt.status, `{}`, func(r *http.Request) {
				assert.Equal(t, http.MethodPost, r.Method)
				assert.Equal(t, "/api/v1/users", r.URL.Path)

				var req map[string]string
				// A body that does not decode fails the comparison below.
				_ = json.NewDecoder(r.Body).Decode(&req)

				assert.Equal(t, map[string]string{"id": userID, "username": "asha", "name": "Asha Rao"}, req)
			})

			err := client.CreateUser(t.Context(), asha)

			assert.ErrorIs(t, err, tt.want)
		})
	}
}

func TestUser(t *testing.T) {
	ok := `{"success":true,"data":{"id":"` + userID + `","username":"asha","name":"Asha Rao"}}`

	for name, tt := range map[string]struct {
		status  int
		body    string
		wantErr bool
	}{
		"Found":      {status: 200, body: ok},
		"NotFound":   {status: 404, body: `{}`, wantErr: true},
		"OtherUser":  {status: 200, body: `{"success":true,"data":{"id":"x","username":"asha"}}`, wantErr: true},
		"NoUsername": {status: 200, body: `{"success":true,"data":{"id":"` + userID + `"}}`, wantErr: true},
		"NotJSON":    {status: 200, body: `<html>`, wantErr: true},
	} {
		t.Run(name, func(t *testing.T) {
			client := userService(t, tt.status, tt.body, func(r *http.Request) {
				assert.Equal(t, "/api/v1/users/me", r.URL.Path)
				assert.Equal(t, userID, r.Header.Get(sharedmw.UserIDHeader))
			})

			got, err := client.User(t.Context(), userID)

			if tt.wantErr {
				assert.ErrorIs(t, err, domain.ErrUserServiceUnavailable)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, &asha, got)
		})
	}
}

func TestUnreachable(t *testing.T) {
	client := NewUserServiceClient("http://127.0.0.1:1")

	_, err := client.UsernameAvailable(t.Context(), "asha")
	require.ErrorIs(t, err, domain.ErrUserServiceUnavailable)
	require.ErrorIs(t, client.CreateUser(t.Context(), asha), domain.ErrUserServiceUnavailable)
	_, err = client.User(t.Context(), userID)
	assert.ErrorIs(t, err, domain.ErrUserServiceUnavailable)
}

func TestTimesOut(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		time.Sleep(200 * time.Millisecond)
	}))
	t.Cleanup(srv.Close)
	client := &UserServiceClient{client: serviceclient.New(srv.URL, 50*time.Millisecond)}

	err := client.CreateUser(t.Context(), asha)

	assert.ErrorIs(t, err, domain.ErrUserServiceUnavailable)
}

func TestForwardsRequestID(t *testing.T) {
	var got string

	client := userService(t, http.StatusOK, `{}`, func(r *http.Request) { got = r.Header.Get(sharedmw.RequestIDHeader) })

	require.NoError(t, client.CreateUser(sharedmw.WithRequestID(t.Context(), "signup-req-1"), asha))
	assert.Equal(t, "signup-req-1", got)
}
