package cts

//go:generate mockgen -source=tokens.go -destination=mocks/tokens.go -package=mocks

import (
	"context"

	"github.com/oustrix/achat-mcp/internal/config"
)

// Tokens hands out credentials with a fresh access token (see auth.Session).
type Tokens interface {
	Credentials(ctx context.Context) (config.Credentials, error)
	// Refresh refreshes the token after the server rejected it.
	Refresh(ctx context.Context) (config.Credentials, error)
}
