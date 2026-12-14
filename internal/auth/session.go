package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/oustrix/achat-mcp/internal/config"
)

const (
	pathTokenRefresh = "/api/v1/ad_integration/token/refresh"
	// refreshMargin refreshes a token this long before it expires.
	refreshMargin = 5 * time.Minute
)

// ErrRefreshFailed means the token could not be refreshed: log in again.
var ErrRefreshFailed = errors.New("auth: token refresh failed; run achat-mcp login")

// Session hands out stored credentials and keeps the access token fresh.
// It is safe for concurrent use.
type Session struct {
	Config config.Config
	Store  *config.Store
	HTTP   *http.Client
	// Now defaults to time.Now.
	Now func() time.Time

	mu sync.Mutex
}

// Credentials returns the stored credentials, refreshing a token that
// expires within five minutes.
func (s *Session) Credentials(ctx context.Context) (config.Credentials, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	creds, err := s.Store.Load()
	if err != nil {
		return config.Credentials{}, err
	}

	if !creds.TokenExpiresAt.IsZero() && s.now().Add(refreshMargin).Before(creds.TokenExpiresAt) {
		return creds, nil
	}

	return s.refresh(ctx, creds)
}

// Refresh refreshes the access token now, e.g. after the server rejected it.
func (s *Session) Refresh(ctx context.Context) (config.Credentials, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	creds, err := s.Store.Load()
	if err != nil {
		return config.Credentials{}, err
	}

	return s.refresh(ctx, creds)
}

func (s *Session) refresh(ctx context.Context, creds config.Credentials) (config.Credentials, error) {
	if creds.RefreshToken == "" {
		return config.Credentials{}, fmt.Errorf("%w: no refresh token", ErrRefreshFailed)
	}

	var res struct {
		AccessToken  string `json:"cts_access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
	}

	c := caller{origin: s.Config.WebOrigin(), client: s.HTTP}
	body := map[string]string{"refresh_token": creds.RefreshToken}

	if err := c.call(ctx, http.MethodPost, s.Config.BaseURL()+pathTokenRefresh, body, &res, bearer(creds.AccessToken)); err != nil {
		return config.Credentials{}, fmt.Errorf("%w: %w", ErrRefreshFailed, err)
	}

	if res.AccessToken == "" {
		return config.Credentials{}, fmt.Errorf("%w: no cts_access_token in the response", ErrRefreshFailed)
	}

	creds.AccessToken = res.AccessToken
	if res.RefreshToken != "" {
		creds.RefreshToken = res.RefreshToken
	}

	if res.ExpiresIn > 0 {
		creds.TokenExpiresAt = s.now().Add(time.Duration(res.ExpiresIn) * time.Second)
	}

	if err := s.Store.Save(creds); err != nil {
		return config.Credentials{}, err
	}

	return creds, nil
}

func (s *Session) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}

	return time.Now()
}
