// Package cts connects the reading logic (internal/express) to the CTS server:
// the REST API and the user socket, with token refresh on rejection.
package cts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/oustrix/achat-mcp/internal/config"
	"github.com/oustrix/achat-mcp/internal/express"
	"github.com/oustrix/achat-mcp/internal/ws"
)

const (
	errorSnippetSize = 300
	userAgent        = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 " +
		"(KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36"
)

// ErrNoCTSKey means the credentials hold no cts key: log in again.
var ErrNoCTSKey = errors.New("cts: no cts key in the credentials; run achat-mcp login")

// errUnauthorized marks a 401 so the request is retried after a refresh.
var errUnauthorized = errors.New("status 401")

// API is the CTS REST API with a Bearer token. It implements express.API.
type API struct {
	// BaseURL is e.g. https://cts1.example.org.
	BaseURL string
	Origin  string
	Tokens  Tokens
	HTTP    *http.Client
}

// Get sends a GET request.
func (a *API) Get(ctx context.Context, path string, out any) error {
	return a.do(ctx, http.MethodGet, path, nil, out)
}

// Post sends body as JSON.
func (a *API) Post(ctx context.Context, path string, body, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("cts: encode %s: %w", path, err)
	}

	return a.do(ctx, http.MethodPost, path, raw, out)
}

func (a *API) do(ctx context.Context, method, path string, body []byte, out any) error {
	creds, err := a.Tokens.Credentials(ctx)
	if err != nil {
		return err
	}

	err = a.send(ctx, method, path, body, out, creds.AccessToken)
	if !errors.Is(err, errUnauthorized) {
		return err
	}

	if creds, err = a.Tokens.Refresh(ctx); err != nil {
		return err
	}

	return a.send(ctx, method, path, body, out, creds.AccessToken)
}

func (a *API) send(ctx context.Context, method, path string, body []byte, out any, token string) error {
	req, err := http.NewRequestWithContext(ctx, method, a.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("cts: %s %s: %w", method, path, err)
	}

	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Origin", a.Origin)
	req.Header.Set("User-Agent", userAgent)

	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	client := a.HTTP
	if client == nil {
		client = http.DefaultClient
	}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("cts: %s %s: %w", method, path, err)
	}
	defer resp.Body.Close() //nolint:errcheck // read-only body

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("cts: %s %s: read: %w", method, path, err)
	}

	if resp.StatusCode == http.StatusUnauthorized {
		return fmt.Errorf("cts: %s %s: %w: %s", method, path, errUnauthorized, snippet(data))
	}

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("cts: %s %s: status %d: %s", method, path, resp.StatusCode, snippet(data))
	}

	if out == nil {
		return nil
	}

	var envelope struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(data, &envelope); err == nil && len(envelope.Result) > 0 {
		data = envelope.Result
	}

	// The body is left out: a successful response may carry personal data.
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("cts: %s %s: decode: %w", method, path, err)
	}

	return nil
}

func snippet(b []byte) string {
	if len(b) > errorSnippetSize {
		return string(b[:errorSnippetSize]) + "…"
	}

	return string(b)
}

// Dialer opens authenticated user sockets. It implements express.Dialer.
//
// One socket is open at a time: the server closes the older socket when a new
// one opens with the same key id, so concurrent reads wait for each other.
type Dialer struct {
	// BaseURL is e.g. wss://cts1.example.org.
	BaseURL string
	Origin  string
	Tokens  Tokens
	// HeartbeatInterval defaults to the ws package default.
	HeartbeatInterval time.Duration
	// HTTP makes the socket handshake; nil means http.DefaultClient.
	HTTP *http.Client

	once sync.Once
	slot chan struct{}
}

// Dial waits until no other socket of this Dialer is open, then opens one,
// refreshing the token once if the server rejects it. Closing the socket
// lets the next Dial through.
func (d *Dialer) Dial(ctx context.Context) (express.Socket, error) {
	d.once.Do(func() { d.slot = make(chan struct{}, 1) })

	select {
	case d.slot <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	sock, err := d.open(ctx)
	if err != nil {
		<-d.slot

		return nil, err
	}

	return &slotSocket{Socket: sock, release: func() { <-d.slot }}, nil
}

func (d *Dialer) open(ctx context.Context) (express.Socket, error) {
	creds, err := d.Tokens.Credentials(ctx)
	if err != nil {
		return nil, err
	}

	conn, err := d.dial(ctx, creds)
	if !errors.Is(err, ws.ErrAuth) {
		return conn, err
	}

	if creds, err = d.Tokens.Refresh(ctx); err != nil {
		return nil, err
	}

	return d.dial(ctx, creds)
}

// slotSocket frees the Dialer's slot when it is closed, once.
type slotSocket struct {
	express.Socket

	once    sync.Once
	release func()
}

func (s *slotSocket) Close() error {
	err := s.Socket.Close()
	s.once.Do(s.release)

	return err
}

func (d *Dialer) dial(ctx context.Context, creds config.Credentials) (express.Socket, error) {
	if creds.CTS == nil || creds.CTS.KeyID == "" {
		return nil, ErrNoCTSKey
	}

	conn, err := ws.Dial(ctx, ws.Options{
		BaseURL:           d.BaseURL,
		Origin:            d.Origin,
		Token:             creds.AccessToken,
		KeyID:             creds.CTS.KeyID,
		HeartbeatInterval: d.HeartbeatInterval,
		HTTPClient:        d.HTTP,
	})
	if err != nil {
		return nil, err
	}

	return conn, nil
}
