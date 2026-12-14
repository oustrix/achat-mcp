package mcp

import (
	"context"
	"sync"
)

// Memo builds the reader on first use and keeps it while the login stays the
// same, so the server starts before login and follows a new login (another
// user or cts key) without a restart.
type Memo struct {
	Builder Builder
	// Auth tells which login the kept reader was built for.
	Auth Auth

	mu     sync.Mutex
	reader Reader
	login  string
}

// Build returns the kept reader, building it if there is none yet or the
// login changed since.
func (m *Memo) Build(ctx context.Context) (Reader, error) {
	creds, err := m.Auth.Credentials(ctx)
	if err != nil {
		return nil, err
	}

	login := creds.UserHUID
	if creds.CTS != nil {
		login += "/" + creds.CTS.KeyID
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if m.reader == nil || m.login != login {
		r, err := m.Builder.Build(ctx)
		if err != nil {
			return nil, err
		}

		m.reader, m.login = r, login
	}

	return m.reader, nil
}
