package mcp

import (
	"context"
	"sync"

	"github.com/oustrix/achat-mcp/internal/express"
)

// LazyReader builds the reader on first use and keeps it once built, so the
// server starts before login and works after it without a restart.
type LazyReader struct {
	Builder Builder

	mu     sync.Mutex
	reader Reader
}

func (l *LazyReader) get(ctx context.Context) (Reader, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.reader == nil {
		r, err := l.Builder.Build(ctx)
		if err != nil {
			return nil, err
		}

		l.reader = r
	}

	return l.reader, nil
}

// Chats lists the chats (see Reader).

func (l *LazyReader) Chats(ctx context.Context) ([]express.Chat, error) {
	r, err := l.get(ctx)
	if err != nil {
		return nil, err
	}

	return r.Chats(ctx)
}

// FindChats finds chats by name (see Reader).
func (l *LazyReader) FindChats(ctx context.Context, query string) ([]express.Chat, error) {
	r, err := l.get(ctx)
	if err != nil {
		return nil, err
	}

	return r.FindChats(ctx, query)
}

// ResolveChat resolves a chat (see Reader).
func (l *LazyReader) ResolveChat(ctx context.Context, query string) (express.Chat, error) {
	r, err := l.get(ctx)
	if err != nil {
		return express.Chat{}, err
	}

	return r.ResolveChat(ctx, query)
}

// Messages reads a chat (see Reader).
func (l *LazyReader) Messages(ctx context.Context, chatID string, opts express.MessagesOptions) (express.Page, error) {
	r, err := l.get(ctx)
	if err != nil {
		return express.Page{}, err
	}

	return r.Messages(ctx, chatID, opts)
}

// Thread reads a thread (see Reader).
func (l *LazyReader) Thread(ctx context.Context, threadID string, limit int) (express.Page, error) {
	r, err := l.get(ctx)
	if err != nil {
		return express.Page{}, err
	}

	return r.Thread(ctx, threadID, limit)
}

// OwnMessages collects the user's own messages (see Reader).
func (l *LazyReader) OwnMessages(ctx context.Context, opts express.OwnOptions) (express.OwnResult, error) {
	r, err := l.get(ctx)
	if err != nil {
		return express.OwnResult{}, err
	}

	return r.OwnMessages(ctx, opts)
}
