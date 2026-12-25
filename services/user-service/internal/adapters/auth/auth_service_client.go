// Package auth provides a client for auth-service, implementing
// domain.CredentialRevoker.
package auth

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/SamPariat/roundup/services/user-service/internal/domain"
	"github.com/SamPariat/roundup/shared/api"
	"github.com/SamPariat/roundup/shared/domainerr"
	"github.com/SamPariat/roundup/shared/middleware"
	"github.com/SamPariat/roundup/shared/serviceclient"
)

// requestTimeout bounds each call so a slow auth-service fails an account
// deletion fast instead of hanging it.
const requestTimeout = 3 * time.Second

// AuthServiceClient implements domain.CredentialRevoker by calling
// auth-service's internal revoke endpoint directly (not through the gateway,
// which does not route it).
type AuthServiceClient struct {
	client *serviceclient.Client
}

// NewAuthServiceClient constructs a client for the auth-service at baseURL,
// e.g. "http://localhost:3001".
func NewAuthServiceClient(baseURL string) *AuthServiceClient {
	return &AuthServiceClient{client: serviceclient.New(baseURL, requestTimeout,
		serviceclient.WithHeader(middleware.InternalCallerHeader, api.UserService))}
}

// Revoke removes the user's passkeys, recovery code and sessions. auth-service
// answers 204; anything else, including a timeout, is
// ErrAuthServiceUnavailable.
func (c *AuthServiceClient) Revoke(ctx context.Context, userID string) error {
	path := api.InternalUsersPath + "/" + url.PathEscape(userID) + "/revoke"

	resp, err := c.client.Do(ctx, http.MethodPost, path, "", nil)
	if err != nil {
		return unavailable(err.Error())
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusNoContent {
		return unavailable(fmt.Sprintf("unexpected status %d", resp.StatusCode))
	}

	return nil
}

// unavailable wraps ErrAuthServiceUnavailable with what went wrong.
func unavailable(detail string) error {
	return domainerr.New(domain.ErrAuthServiceUnavailable, detail)
}
