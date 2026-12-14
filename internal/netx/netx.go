// Package netx builds the HTTP client used for every request to the server.
package netx

import (
	"net/http"
	"time"
)

// Direct returns a client that connects to the server directly. It ignores
// HTTP_PROXY, HTTPS_PROXY and ALL_PROXY: MCP clients may start the server
// with a proxy in its environment that cannot reach the messenger.
func Direct(timeout time.Duration) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone() //nolint:forcetypeassert // the standard library's own type
	transport.Proxy = nil

	return &http.Client{Timeout: timeout, Transport: transport}
}
