package main

import (
	"context"
	"fmt"
	"time"

	"github.com/oustrix/achat-mcp/internal/auth"
	"github.com/oustrix/achat-mcp/internal/config"
	"github.com/oustrix/achat-mcp/internal/crypto"
	"github.com/oustrix/achat-mcp/internal/cts"
	"github.com/oustrix/achat-mcp/internal/express"
	"github.com/oustrix/achat-mcp/internal/netx"
)

const httpTimeout = 30 * time.Second

// newSession serves the stored credentials and refreshes the token; its HTTP
// client, direct and without proxies, is shared by everything built on it.
func newSession(cfg config.Config) *auth.Session {
	return &auth.Session{Config: cfg, Store: config.NewStore(cfg.StateDir), HTTP: netx.Direct(httpTimeout)}
}

// newClient builds the read-only client from the stored credentials.
func newClient(ctx context.Context, cfg config.Config, session *auth.Session) (*express.Client, error) {
	creds, err := session.Credentials(ctx)
	if err != nil {
		return nil, err
	}

	if creds.CTS == nil || len(creds.CTS.Private) != crypto.KeySize || len(creds.CTS.Public) != crypto.KeySize {
		return nil, fmt.Errorf("%w (or it is malformed)", cts.ErrNoCTSKey)
	}

	return &express.Client{
		Dialer: &cts.Dialer{BaseURL: "wss://" + cfg.Host, Origin: cfg.WebOrigin(), Tokens: session, HTTP: session.HTTP},
		API:    &cts.API{BaseURL: cfg.BaseURL(), Origin: cfg.WebOrigin(), Tokens: session, HTTP: session.HTTP},
		Keys: express.Keys{
			CTSKeyID:   creds.CTS.KeyID,
			CTSPrivate: (*[crypto.KeySize]byte)(creds.CTS.Private),
		},
		CTSPublic: creds.CTS.Public,
		SelfHUID:  creds.UserHUID,
	}, nil
}
