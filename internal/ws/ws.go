// Package ws is a minimal client for the eXpress CTS user socket: the Phoenix
// channel protocol (vsn 1.0.0) over WebSocket.
//
// The server drops the older socket when a new one opens with the same key_id,
// so callers should keep connections short: dial, make a few requests, close.
package ws

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

const (
	socketPath = "/socket/user/websocket"
	// DefaultHeartbeatInterval is the Phoenix heartbeat period.
	DefaultHeartbeatInterval = 25 * time.Second
	// readLimit caps one incoming frame: history replies can be large.
	readLimit = 64 << 20
	userAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 " +
		"(KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36"
)

var (
	// ErrAuth means the server rejected the token (e.g. it expired).
	ErrAuth = errors.New("ws: authentication rejected")
	// ErrClosed means the connection is closed.
	ErrClosed = errors.New("ws: connection closed")
)

// ReplyError is a phx_reply with a status other than ok.
type ReplyError struct {
	Event    string
	Status   string
	Response json.RawMessage
}

func (e *ReplyError) Error() string {
	return fmt.Sprintf("ws: %s replied %s: %s", e.Event, e.Status, e.Response)
}

// Options configure Dial.
type Options struct {
	// BaseURL is the socket origin, e.g. wss://cts1.example.org.
	BaseURL string
	// Origin is sent as the Origin header.
	Origin string
	// Token is the CTS access token.
	Token string
	// KeyID is the cts key id; history keys are filtered to it.
	KeyID string
	// HeartbeatInterval defaults to DefaultHeartbeatInterval.
	HeartbeatInterval time.Duration
	// HTTPClient makes the handshake; nil means http.DefaultClient.
	HTTPClient *http.Client
}

// Conn is an authenticated socket. It is safe for concurrent use.
type Conn struct {
	ws   *websocket.Conn
	ref  atomic.Uint64
	done chan struct{} // closed when the reader stops

	mu      sync.Mutex
	pending map[uint64]chan frame

	stopHeartbeat context.CancelFunc
	closeOnce     sync.Once
}

type frame struct {
	Topic   string          `json:"topic"`
	Event   string          `json:"event"`
	Payload json.RawMessage `json:"payload"`
	Ref     json.RawMessage `json:"ref"`
}

type replyPayload struct {
	Status   string          `json:"status"`
	Response json.RawMessage `json:"response"`
}

// Dial opens the socket and authenticates with the token.
func Dial(ctx context.Context, opts Options) (*Conn, error) {
	u, err := socketURL(opts)
	if err != nil {
		return nil, err
	}

	header := http.Header{}
	header.Set("Origin", opts.Origin)
	header.Set("User-Agent", userAgent)

	wsConn, _, err := websocket.Dial(ctx, u, &websocket.DialOptions{HTTPHeader: header, HTTPClient: opts.HTTPClient}) //nolint:bodyclose // closed by the library
	if err != nil {
		return nil, fmt.Errorf("ws: dial: %w", err)
	}

	wsConn.SetReadLimit(readLimit)

	c := &Conn{
		ws:      wsConn,
		done:    make(chan struct{}),
		pending: map[uint64]chan frame{},
	}

	go c.readLoop()

	if _, err := c.Request(ctx, "phoenix", "authenticate", map[string]string{"token": opts.Token}); err != nil {
		_ = c.Close()

		if replyErr, ok := errors.AsType[*ReplyError](err); ok {
			return nil, fmt.Errorf("%w: %s", ErrAuth, replyErr.Response)
		}

		return nil, fmt.Errorf("ws: authenticate: %w", err)
	}

	interval := opts.HeartbeatInterval
	if interval <= 0 {
		interval = DefaultHeartbeatInterval
	}

	hbCtx, stop := context.WithCancel(context.Background())
	c.stopHeartbeat = stop

	go c.heartbeat(hbCtx, interval)

	return c, nil
}

func socketURL(opts Options) (string, error) {
	instanceID, err := newUUID()
	if err != nil {
		return "", err
	}

	q := url.Values{}
	q.Set("vsn", "1.0.0")
	q.Set("auto_join", "true")
	q.Set("key_id", opts.KeyID)
	q.Set("version", "6")
	q.Set("background", "false")
	q.Set("instance_id", instanceID)

	return strings.TrimRight(opts.BaseURL, "/") + socketPath + "?" + q.Encode(), nil
}

// Request sends an event and returns the response of its phx_reply.
func (c *Conn) Request(ctx context.Context, topic, event string, payload any) (json.RawMessage, error) {
	ref := c.ref.Add(1)
	replies := make(chan frame, 1)

	c.mu.Lock()
	c.pending[ref] = replies
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.pending, ref)
		c.mu.Unlock()
	}()

	select {
	case <-c.done:
		return nil, ErrClosed
	default:
	}

	if err := c.send(ctx, topic, event, payload, ref); err != nil {
		return nil, err
	}

	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("ws: %s: %w", event, ctx.Err())
	case <-c.done:
		return nil, ErrClosed
	case f := <-replies:
		var p replyPayload
		if err := json.Unmarshal(f.Payload, &p); err != nil {
			return nil, fmt.Errorf("ws: %s: decode reply: %w", event, err)
		}

		if p.Status != "ok" {
			return nil, &ReplyError{Event: event, Status: p.Status, Response: p.Response}
		}

		return p.Response, nil
	}
}

// Close closes the connection; it is safe to call more than once.
func (c *Conn) Close() error {
	c.closeOnce.Do(func() {
		if c.stopHeartbeat != nil {
			c.stopHeartbeat()
		}

		_ = c.ws.Close(websocket.StatusNormalClosure, "")
		<-c.done
	})

	return nil
}

func (c *Conn) send(ctx context.Context, topic, event string, payload any, ref uint64) error {
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("ws: %s: encode payload: %w", event, err)
	}

	data, err := json.Marshal(frame{
		Topic:   topic,
		Event:   event,
		Payload: rawPayload,
		Ref:     json.RawMessage(strconv.FormatUint(ref, 10)),
	})
	if err != nil {
		return fmt.Errorf("ws: %s: encode frame: %w", event, err)
	}

	if err := c.ws.Write(ctx, websocket.MessageText, data); err != nil {
		select {
		case <-c.done:
			return ErrClosed
		default:
			return fmt.Errorf("ws: %s: write: %w", event, err)
		}
	}

	return nil
}

// readLoop routes replies to waiting requests and drops pushes.
func (c *Conn) readLoop() {
	defer close(c.done)

	for {
		_, data, err := c.ws.Read(context.Background())
		if err != nil {
			return
		}

		var f frame
		if err := json.Unmarshal(data, &f); err != nil || f.Event != "phx_reply" {
			continue
		}

		ref, ok := parseRef(f.Ref)
		if !ok {
			continue
		}

		c.mu.Lock()
		replies := c.pending[ref]
		c.mu.Unlock()

		if replies != nil {
			replies <- f // buffered; one reply per ref
		}
	}
}

func (c *Conn) heartbeat(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-c.done:
			return
		case <-ticker.C:
			// The reply is not awaited: nobody registers its ref.
			if err := c.send(ctx, "phoenix", "heartbeat", struct{}{}, c.ref.Add(1)); err != nil {
				return
			}
		}
	}
}

// parseRef accepts a ref sent as a number or as a string.
func parseRef(raw json.RawMessage) (uint64, bool) {
	s := strings.Trim(string(raw), `"`)
	if s == "" || s == "null" {
		return 0, false
	}

	ref, err := strconv.ParseUint(s, 10, 64)

	return ref, err == nil
}

// newUUID returns a random (version 4) UUID.
func newUUID() (string, error) {
	var u [16]byte
	if _, err := rand.Read(u[:]); err != nil {
		return "", fmt.Errorf("ws: uuid: %w", err)
	}

	u[6] = u[6]&0x0f | 0x40
	u[8] = u[8]&0x3f | 0x80

	return fmt.Sprintf("%x-%x-%x-%x-%x", u[0:4], u[4:6], u[6:8], u[8:10], u[10:]), nil
}
