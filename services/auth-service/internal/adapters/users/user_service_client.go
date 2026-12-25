// Package users provides a client for user-service, implementing
// domain.UserDirectory.
package users

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/SamPariat/roundup/services/auth-service/internal/domain"
	"github.com/SamPariat/roundup/shared/api"
	"github.com/SamPariat/roundup/shared/domainerr"
	"github.com/SamPariat/roundup/shared/middleware"
	"github.com/SamPariat/roundup/shared/serviceclient"
)

// requestTimeout bounds each call so a slow user-service fails a signup fast
// instead of hanging it.
const requestTimeout = 3 * time.Second

// profile is the part of user-service's user we read.
type profile struct {
	// ID is the user's UUID.
	ID string `json:"id"`

	// Username is how other users find them.
	Username string `json:"username"`

	// Name is shown to other users.
	Name string `json:"name"`
}

// UserServiceClient implements domain.UserDirectory by calling user-service
// directly (not through the gateway, which blocks the internal routes).
type UserServiceClient struct {
	client *serviceclient.Client
}

// NewUserServiceClient constructs a client for the user-service at baseURL,
// e.g. "http://localhost:3002".
func NewUserServiceClient(baseURL string) *UserServiceClient {
	return &UserServiceClient{client: serviceclient.New(baseURL, requestTimeout,
		serviceclient.WithHeader(middleware.InternalCallerHeader, api.AuthService))}
}

// UsernameAvailable reports whether nobody has username.
func (c *UserServiceClient) UsernameAvailable(ctx context.Context, username string) (bool, error) {
	var out struct {
		Available *bool `json:"available"`
	}

	path := api.UsernamesPath + "/" + url.PathEscape(username)
	if err := c.get(ctx, path, "", &out); err != nil {
		return false, err
	}

	if out.Available == nil {
		return false, unavailable("response has no availability")
	}

	return *out.Available, nil
}

// CreateUser creates user. user-service answers 201 for a new user, 200 if the
// ID already exists (a retried signup) and 409 if the username is taken.
func (c *UserServiceClient) CreateUser(ctx context.Context, user domain.User) error {
	body := profile{ID: user.ID, Username: user.Username, Name: user.Name}

	resp, err := c.client.Do(ctx, http.MethodPost, api.UsersPath, "", body)
	if err != nil {
		return unavailable(err.Error())
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusCreated, http.StatusOK:
		return nil
	case http.StatusConflict:
		return domain.ErrUsernameTaken
	default:
		return unavailable(fmt.Sprintf("unexpected status %d", resp.StatusCode))
	}
}

// User returns the user with this ID, asking as that user.
func (c *UserServiceClient) User(ctx context.Context, userID string) (*domain.User, error) {
	var out profile
	if err := c.get(ctx, api.UsersPath+"/me", userID, &out); err != nil {
		return nil, err
	}

	// Another ID would put the passkey on the wrong account.
	if out.ID != userID || out.Username == "" {
		return nil, unavailable("response is not the user")
	}

	return &domain.User{ID: out.ID, Username: out.Username, Name: out.Name}, nil
}

// get decodes the data of a 200 answer into out.
func (c *UserServiceClient) get(ctx context.Context, path, userID string, out any) error {
	resp, err := c.client.Do(ctx, http.MethodGet, path, userID, nil)
	if err != nil {
		return unavailable(err.Error())
	}

	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return unavailable(fmt.Sprintf("unexpected status %d", resp.StatusCode))
	}

	if err := serviceclient.DecodeData(resp.Body, out); err != nil {
		return unavailable(err.Error())
	}

	return nil
}

// unavailable wraps ErrUserServiceUnavailable with what went wrong.
func unavailable(detail string) error {
	return domainerr.New(domain.ErrUserServiceUnavailable, detail)
}
