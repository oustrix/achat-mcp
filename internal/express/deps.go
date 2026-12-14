package express

//go:generate mockgen -source=deps.go -destination=mocks/deps.go -package=mocks

import (
	"context"
	"encoding/json"
)

// Socket is an authenticated CTS socket (see internal/ws).
type Socket interface {
	Request(ctx context.Context, topic, event string, payload any) (json.RawMessage, error)
	Close() error
}

// Dialer opens a short-lived socket for one read.
type Dialer interface {
	Dial(ctx context.Context) (Socket, error)
}

// API is the authenticated CTS REST API. Out receives the response "result"
// (or the whole body when there is no envelope).
type API interface {
	Get(ctx context.Context, path string, out any) error
	Post(ctx context.Context, path string, body, out any) error
}
