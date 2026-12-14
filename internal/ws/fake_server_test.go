package ws_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"

	"github.com/coder/websocket"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

const fakeToken = "cts-access"

// frame — сообщение Phoenix (vsn 1.0.0). Ref держим как сырой JSON:
// сервер может прислать его и числом, и строкой.
type frame struct {
	Topic   string          `json:"topic"`
	Event   string          `json:"event"`
	Payload json.RawMessage `json:"payload"`
	Ref     json.RawMessage `json:"ref"`
}

// responder решает, что ответить на входящий кадр клиента.
type responder func(in frame) []frame

// fakeServer — поддельный CTS-сокет.
type fakeServer struct {
	srv *httptest.Server

	mu       sync.Mutex
	received []frame
	query    url.Values
	origin   string
	conns    []*websocket.Conn

	respond responder
}

func newFakeServer() *fakeServer {
	GinkgoHelper()

	f := &fakeServer{respond: answerAll}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	DeferCleanup(f.srv.Close)

	return f
}

// baseURL — адрес в форме, которую ждёт ws.Options.BaseURL.
func (f *fakeServer) baseURL() string {
	return "ws" + strings.TrimPrefix(f.srv.URL, "http")
}

func (f *fakeServer) setResponder(r responder) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.respond = r
}

func (f *fakeServer) frames() []frame {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]frame(nil), f.received...)
}

func (f *fakeServer) events() []string {
	var out []string
	for _, fr := range f.frames() {
		out = append(out, fr.Topic+"/"+fr.Event)
	}

	return out
}

func (f *fakeServer) requestQuery() url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.query
}

func (f *fakeServer) requestOrigin() string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.origin
}

// dropConnections рвёт все соединения со стороны сервера.
func (f *fakeServer) dropConnections() {
	f.mu.Lock()
	defer f.mu.Unlock()

	for _, c := range f.conns {
		_ = c.CloseNow()
	}
}

func (f *fakeServer) handle(w http.ResponseWriter, r *http.Request) {
	defer GinkgoRecover()

	if r.URL.Path != "/socket/user/websocket" {
		w.WriteHeader(http.StatusNotFound)
		return
	}

	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	Expect(err).NotTo(HaveOccurred())

	f.mu.Lock()
	f.query = r.URL.Query()
	f.origin = r.Header.Get("Origin")
	f.conns = append(f.conns, c)
	f.mu.Unlock()

	ctx := context.Background()

	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			return
		}

		var in frame
		Expect(json.Unmarshal(data, &in)).To(Succeed())

		f.mu.Lock()
		f.received = append(f.received, in)
		respond := f.respond
		f.mu.Unlock()

		for _, out := range respond(in) {
			raw, err := json.Marshal(out)
			Expect(err).NotTo(HaveOccurred())

			if err := c.Write(ctx, websocket.MessageText, raw); err != nil {
				return
			}
		}
	}
}

// reply строит phx_reply на кадр in.
func reply(in frame, status string, response any) frame {
	GinkgoHelper()

	payload, err := json.Marshal(map[string]any{"status": status, "response": response})
	Expect(err).NotTo(HaveOccurred())

	return frame{Topic: in.Topic, Event: "phx_reply", Payload: payload, Ref: in.Ref}
}

// answerAll принимает токен fakeToken и отвечает ok на каждый запрос,
// возвращая в response имя события и присланный payload.
func answerAll(in frame) []frame {
	if in.Topic == "phoenix" && in.Event == "authenticate" {
		var p struct {
			Token string `json:"token"`
		}
		Expect(json.Unmarshal(in.Payload, &p)).To(Succeed())

		if p.Token != fakeToken {
			return []frame{reply(in, "error", map[string]any{"reason": "invalid_token"})}
		}

		return []frame{reply(in, "ok", map[string]any{})}
	}

	if in.Event == "heartbeat" {
		return []frame{reply(in, "ok", map[string]any{})}
	}

	return []frame{reply(in, "ok", map[string]any{"event": in.Event, "echo": in.Payload})}
}
