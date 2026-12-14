package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// prepareFunc authenticates a request; raw is its exact body.
type prepareFunc func(req *http.Request, raw []byte) error

func signedBy(s Signer, token string) prepareFunc {
	return func(req *http.Request, raw []byte) error { return s.Sign(req, raw, token) }
}

func bearer(token string) prepareFunc {
	return func(req *http.Request, raw []byte) error {
		req.Header.Set("Authorization", "Bearer "+token)

		if len(raw) > 0 {
			req.Header.Set("Content-Type", "application/json")
		}

		return nil
	}
}

// caller sends JSON requests as the web client does.
type caller struct {
	origin string
	client *http.Client
}

// call sends a JSON request and decodes the response's "result" (or the whole
// body when there is no envelope) into out, unless out is nil.
func (c caller) call(ctx context.Context, method, url string, body, out any, prepare prepareFunc) error {
	var raw []byte

	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
	}

	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}

	origin := c.origin
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Origin", origin)
	req.Header.Set("Referer", origin+"/")
	req.Header.Set("User-Agent", userAgent)

	if prepare != nil {
		if err := prepare(req, raw); err != nil {
			return err
		}
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, req.URL.Path, err)
	}
	defer resp.Body.Close() //nolint:errcheck // read-only body

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("%s %s: read response: %w", method, req.URL.Path, err)
	}

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("%s %s: status %d: %s", method, req.URL.Path, resp.StatusCode, snippet(data))
	}

	if out == nil {
		return nil
	}

	return decodeResult(data, out)
}

func decodeResult(data []byte, out any) error {
	var envelope struct {
		Result json.RawMessage `json:"result"`
	}

	if err := json.Unmarshal(data, &envelope); err == nil && len(envelope.Result) > 0 {
		data = envelope.Result
	}

	// The body is left out: a successful response may carry tokens or keys.
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}

	return nil
}

func snippet(b []byte) string {
	if len(b) > errorSnippetSize {
		return string(b[:errorSnippetSize]) + "…"
	}

	return string(b)
}

func (c caller) httpClient() *http.Client {
	if c.client != nil {
		return c.client
	}

	return http.DefaultClient
}
