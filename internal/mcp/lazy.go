package mcp

import (
	"context"
	"sync"
)

// Memo builds the reader on first use and keeps it once built, so the server
// starts before login and works after it without a restart.
type Memo struct {
	Builder Builder

	mu     sync.Mutex
	reader Reader
}

// Build returns the kept reader, building it if there is none yet.
func (m *Memo) Build(ctx context.Context) (Reader, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.reader == nil {
		r, err := m.Builder.Build(ctx)
		if err != nil {
			return nil, err
		}

		m.reader = r
	}

	return m.reader, nil
}
