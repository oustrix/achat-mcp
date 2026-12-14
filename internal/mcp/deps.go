package mcp

//go:generate mockgen -source=deps.go -destination=mocks/deps.go -package=mocks

import (
	"context"

	"github.com/oustrix/achat-mcp/internal/config"
	"github.com/oustrix/achat-mcp/internal/express"
)

// Reader reads chats and messages (see express.Client).
type Reader interface {
	Chats(ctx context.Context) ([]express.Chat, error)
	FindChats(ctx context.Context, query string) ([]express.Chat, error)
	ResolveChat(ctx context.Context, query string) (express.Chat, error)
	Messages(ctx context.Context, chatID string, opts express.MessagesOptions) (express.Page, error)
	Thread(ctx context.Context, threadID string, limit int) (express.Page, error)
	OwnMessages(ctx context.Context, opts express.OwnOptions) (express.OwnResult, error)
}

// Auth hands out valid credentials, refreshing them when needed (see auth.Session).
type Auth interface {
	Credentials(ctx context.Context) (config.Credentials, error)
}

// Builder builds the reader, e.g. from the stored credentials.
type Builder interface {
	Build(ctx context.Context) (Reader, error)
}

// BuilderFunc is a function used as a Builder.
type BuilderFunc func(ctx context.Context) (Reader, error)

// Build calls f.
func (f BuilderFunc) Build(ctx context.Context) (Reader, error) { return f(ctx) }
