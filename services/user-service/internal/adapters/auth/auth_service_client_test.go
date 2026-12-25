package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/SamPariat/roundup/services/user-service/internal/domain"
	"github.com/SamPariat/roundup/shared/api"
	sharedmw "github.com/SamPariat/roundup/shared/middleware"
	"github.com/SamPariat/roundup/shared/serviceclient"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const userID = "7dc92d84-1950-43d6-b676-debacf84d830"

func TestRevoke(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		wantErr bool
	}{
		{name: "Revoked", status: http.StatusNoContent},
		{name: "ServerError", status: http.StatusInternalServerError, wantErr: true},
		{name: "NotFound", status: http.StatusNotFound, wantErr: true},
		{name: "UnexpectedSuccess", status: http.StatusOK, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodPost, r.Method)
				assert.Equal(t, "/internal/v1/users/"+userID+"/revoke", r.URL.Path)
				assert.Equal(t, api.UserService, r.Header.Get(sharedmw.InternalCallerHeader))
				w.WriteHeader(tt.status)
			}))
			t.Cleanup(srv.Close)

			err := NewAuthServiceClient(srv.URL).Revoke(t.Context(), userID)

			if tt.wantErr {
				assert.ErrorIs(t, err, domain.ErrAuthServiceUnavailable)

				return
			}

			assert.NoError(t, err)
		})
	}
}

func TestRevokeUnreachable(t *testing.T) {
	err := NewAuthServiceClient("http://127.0.0.1:1").Revoke(t.Context(), userID)

	assert.ErrorIs(t, err, domain.ErrAuthServiceUnavailable)
}

func TestRevokeTimesOut(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		time.Sleep(200 * time.Millisecond)
	}))
	t.Cleanup(srv.Close)
	client := &AuthServiceClient{client: serviceclient.New(srv.URL, 50*time.Millisecond)}

	err := client.Revoke(t.Context(), userID)

	assert.ErrorIs(t, err, domain.ErrAuthServiceUnavailable)
}

func TestRevokeForwardsRequestID(t *testing.T) {
	var got string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get(sharedmw.RequestIDHeader)

		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)

	ctx := sharedmw.WithRequestID(t.Context(), "delete-req-1")

	require.NoError(t, NewAuthServiceClient(srv.URL).Revoke(ctx, userID))
	assert.Equal(t, "delete-req-1", got)
}
