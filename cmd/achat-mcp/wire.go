package main

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/oustrix/achat-mcp/internal/auth"
	"github.com/oustrix/achat-mcp/internal/config"
	"github.com/oustrix/achat-mcp/internal/crypto"
	"github.com/oustrix/achat-mcp/internal/cts"
	"github.com/oustrix/achat-mcp/internal/express"
)

const httpTimeout = 30 * time.Second

// newReader builds the read-only client from the stored credentials.
func newReader(ctx context.Context, cfg config.Config) (*express.Client, *auth.Session, error) {
	httpClient := &http.Client{Timeout: httpTimeout}
	session := &auth.Session{Config: cfg, Store: config.NewStore(cfg.StateDir), HTTP: httpClient}

	creds, err := session.Credentials(ctx)
	if err != nil {
		return nil, nil, err
	}

	if creds.CTS == nil || len(creds.CTS.Private) != crypto.KeySize || len(creds.CTS.Public) != crypto.KeySize {
		return nil, nil, fmt.Errorf("%w (or it is malformed)", cts.ErrNoCTSKey)
	}

	client := &express.Client{
		Dialer: &cts.Dialer{BaseURL: "wss://" + cfg.Host, Origin: cfg.WebOrigin(), Tokens: session},
		API:    &cts.API{BaseURL: cfg.BaseURL(), Origin: cfg.WebOrigin(), Tokens: session, HTTP: httpClient},
		Keys: express.Keys{
			CTSKeyID:   creds.CTS.KeyID,
			CTSPrivate: (*[crypto.KeySize]byte)(creds.CTS.Private),
		},
		CTSPublic: creds.CTS.Public,
		SelfHUID:  creds.UserHUID,
	}

	return client, session, nil
}
