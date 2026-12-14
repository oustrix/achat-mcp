package cts_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/mock/gomock"

	"github.com/oustrix/achat-mcp/internal/config"
	"github.com/oustrix/achat-mcp/internal/cts"
	"github.com/oustrix/achat-mcp/internal/cts/mocks"
)

const origin = "https://example.org"

func credsWith(token string) config.Credentials {
	return config.Credentials{
		AccessToken: token,
		CTS:         &config.KeyPair{KeyID: "cts-key-1"},
	}
}

// apiServer — поддельный REST: принимает только токен valid и пишет, что пришло.
type apiServer struct {
	srv *httptest.Server

	mu       sync.Mutex
	tokens   []string
	origins  []string
	bodies   []string
	types    []string
	valid    string
	response string
	status   int
}

func newAPIServer() *apiServer {
	GinkgoHelper()

	a := &apiServer{valid: "good", response: `{"result":{"name":"x"}}`, status: http.StatusOK}
	a.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer GinkgoRecover()

		raw, err := io.ReadAll(r.Body)
		Expect(err).NotTo(HaveOccurred())

		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")

		a.mu.Lock()
		a.tokens = append(a.tokens, token)
		a.origins = append(a.origins, r.Header.Get("Origin"))
		a.bodies = append(a.bodies, string(raw))
		a.types = append(a.types, r.Header.Get("Content-Type"))
		valid, status, response := a.valid, a.status, a.response
		a.mu.Unlock()

		if token != valid {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"reason":"token_expired"}`))

			return
		}

		w.WriteHeader(status)
		_, _ = w.Write([]byte(response))
	}))
	DeferCleanup(a.srv.Close)

	return a
}

func (a *apiServer) seenTokens() []string {
	a.mu.Lock()
	defer a.mu.Unlock()

	return append([]string(nil), a.tokens...)
}

var _ = Describe("API", func() {
	var (
		srv    *apiServer
		tokens *mocks.MockTokens
		api    *cts.API
	)

	BeforeEach(func() {
		srv = newAPIServer()
		tokens = mocks.NewMockTokens(gomock.NewController(GinkgoT()))
		api = &cts.API{BaseURL: srv.srv.URL, Origin: origin, Tokens: tokens, HTTP: srv.srv.Client()}
	})

	It("ходит с Bearer-токеном и Origin и разворачивает конверт result", func(ctx SpecContext) {
		tokens.EXPECT().Credentials(gomock.Any()).Return(credsWith("good"), nil)

		var out struct{ Name string }
		Expect(api.Get(ctx, "/api/v1/x", &out)).To(Succeed())

		Expect(out.Name).To(Equal("x"))
		Expect(srv.seenTokens()).To(Equal([]string{"good"}))
		Expect(srv.origins).To(Equal([]string{origin}))
	})

	It("шлёт тело POST как JSON", func(ctx SpecContext) {
		tokens.EXPECT().Credentials(gomock.Any()).Return(credsWith("good"), nil)

		Expect(api.Post(ctx, "/api/v1/x", map[string]any{"huids": []string{"h"}}, nil)).To(Succeed())

		Expect(srv.bodies[0]).To(MatchJSON(`{"huids":["h"]}`))
		Expect(srv.types[0]).To(Equal("application/json"))
	})

	Context("когда сервер отверг токен", func() {
		It("обновляет токен и повторяет запрос один раз", func(ctx SpecContext) {
			tokens.EXPECT().Credentials(gomock.Any()).Return(credsWith("stale"), nil)
			tokens.EXPECT().Refresh(gomock.Any()).Return(credsWith("good"), nil)

			Expect(api.Get(ctx, "/api/v1/x", nil)).To(Succeed())

			Expect(srv.seenTokens()).To(Equal([]string{"stale", "good"}))
		})

		It("не повторяет второй раз, если и новый токен отвергнут", func(ctx SpecContext) {
			tokens.EXPECT().Credentials(gomock.Any()).Return(credsWith("stale"), nil)
			tokens.EXPECT().Refresh(gomock.Any()).Return(credsWith("also-stale"), nil)

			err := api.Get(ctx, "/api/v1/x", nil)

			Expect(err).To(MatchError(ContainSubstring("401")))
			Expect(srv.seenTokens()).To(HaveLen(2))
		})
	})

	Context("когда сервер ответил ошибкой", func() {
		It("возвращает ошибку со статусом", func(ctx SpecContext) {
			srv.status = http.StatusInternalServerError
			tokens.EXPECT().Credentials(gomock.Any()).Return(credsWith("good"), nil)

			err := api.Get(ctx, "/api/v1/x", nil)

			Expect(err).To(MatchError(ContainSubstring("500")))
		})
	})

	Context("когда ответ не разобрать", func() {
		It("не кладёт тело ответа в ошибку", func(ctx SpecContext) {
			srv.response = `{"result":{"name":"private-data","n":"x"}}`
			tokens.EXPECT().Credentials(gomock.Any()).Return(credsWith("good"), nil)

			var out struct{ N int }
			err := api.Get(ctx, "/api/v1/x", &out)

			Expect(err).To(MatchError(ContainSubstring("decode")))
			Expect(err.Error()).NotTo(ContainSubstring("private-data"))
		})
	})

	Context("когда кредов нет", func() {
		It("возвращает ошибку хранилища", func(ctx SpecContext) {
			tokens.EXPECT().Credentials(gomock.Any()).Return(config.Credentials{}, config.ErrNotLoggedIn)

			err := api.Get(ctx, "/api/v1/x", nil)

			Expect(err).To(MatchError(config.ErrNotLoggedIn))
		})
	})
})

// socketServer — поддельный CTS-сокет: принимает только токен valid.
type socketServer struct {
	srv *httptest.Server

	mu     sync.Mutex
	keyIDs []string
	tokens []string
	valid  string
}

func newSocketServer() *socketServer {
	GinkgoHelper()

	s := &socketServer{valid: "good"}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer GinkgoRecover()

		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		Expect(err).NotTo(HaveOccurred())

		ctx := context.Background()

		for {
			_, data, err := c.Read(ctx)
			if err != nil {
				return
			}

			var in struct {
				Topic   string          `json:"topic"`
				Event   string          `json:"event"`
				Payload json.RawMessage `json:"payload"`
				Ref     json.RawMessage `json:"ref"`
			}
			Expect(json.Unmarshal(data, &in)).To(Succeed())

			if in.Event != "authenticate" {
				continue
			}

			var p struct{ Token string }
			Expect(json.Unmarshal(in.Payload, &p)).To(Succeed())

			s.mu.Lock()
			s.keyIDs = append(s.keyIDs, r.URL.Query().Get("key_id"))
			s.tokens = append(s.tokens, p.Token)
			s.mu.Unlock()

			status := "ok"
			if p.Token != s.valid {
				status = "error"
			}

			reply, err := json.Marshal(map[string]any{
				"topic": "phoenix", "event": "phx_reply", "ref": in.Ref,
				"payload": map[string]any{"status": status, "response": map[string]any{}},
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(c.Write(ctx, websocket.MessageText, reply)).To(Succeed())
		}
	}))
	DeferCleanup(s.srv.Close)

	return s
}

func (s *socketServer) seenTokens() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]string(nil), s.tokens...)
}

var _ = Describe("Dialer", func() {
	var (
		srv    *socketServer
		tokens *mocks.MockTokens
		dialer *cts.Dialer
	)

	BeforeEach(func() {
		srv = newSocketServer()
		tokens = mocks.NewMockTokens(gomock.NewController(GinkgoT()))
		dialer = &cts.Dialer{
			BaseURL: "ws" + strings.TrimPrefix(srv.srv.URL, "http"),
			Origin:  origin,
			Tokens:  tokens,
		}
	})

	It("подключается с токеном и нашим cts key_id", func(ctx SpecContext) {
		tokens.EXPECT().Credentials(gomock.Any()).Return(credsWith("good"), nil)

		sock, err := dialer.Dial(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(sock.Close()).To(Succeed())

		Expect(srv.seenTokens()).To(Equal([]string{"good"}))
		Expect(srv.keyIDs).To(Equal([]string{"cts-key-1"}))
	})

	It("подключается через свой HTTP-клиент", func(ctx SpecContext) {
		var d net.Dialer
		addr := srv.srv.Listener.Addr().String()
		dialer.BaseURL = "ws://achat.invalid"
		dialer.HTTP = &http.Client{Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return d.DialContext(ctx, network, addr)
			},
		}}
		tokens.EXPECT().Credentials(gomock.Any()).Return(credsWith("good"), nil)

		sock, err := dialer.Dial(ctx)

		Expect(err).NotTo(HaveOccurred())
		Expect(sock.Close()).To(Succeed())
	})

	Context("когда сокет уже открыт", func() {
		It("открывает следующий только после закрытия первого", func(ctx SpecContext) {
			tokens.EXPECT().Credentials(gomock.Any()).Return(credsWith("good"), nil).Times(2)

			first, err := dialer.Dial(ctx)
			Expect(err).NotTo(HaveOccurred())

			second := make(chan error, 1)
			go func() {
				sock, err := dialer.Dial(ctx)
				if err == nil {
					err = sock.Close()
				}
				second <- err
			}()

			Consistently(second, 200*time.Millisecond).ShouldNot(Receive())
			Expect(first.Close()).To(Succeed())
			Eventually(second, 5*time.Second).Should(Receive(BeNil()))
		})

		It("перестаёт ждать, когда истёк контекст", func(ctx SpecContext) {
			tokens.EXPECT().Credentials(gomock.Any()).Return(credsWith("good"), nil)

			first, err := dialer.Dial(ctx)
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(first.Close)

			short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
			defer cancel()

			_, err = dialer.Dial(short)

			Expect(err).To(MatchError(context.DeadlineExceeded))
		})

		It("отпускает очередь, даже если сокет закрыли дважды", func(ctx SpecContext) {
			tokens.EXPECT().Credentials(gomock.Any()).Return(credsWith("good"), nil).Times(3)

			first, err := dialer.Dial(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(first.Close()).To(Succeed())
			_ = first.Close()

			second, err := dialer.Dial(ctx)
			Expect(err).NotTo(HaveOccurred())

			third := make(chan error, 1)
			go func() {
				sock, err := dialer.Dial(ctx)
				if err == nil {
					err = sock.Close()
				}
				third <- err
			}()

			Consistently(third, 200*time.Millisecond).ShouldNot(Receive())
			Expect(second.Close()).To(Succeed())
			Eventually(third, 5*time.Second).Should(Receive(BeNil()))
		})
	})

	Context("когда подключиться не удалось", func() {
		It("не держит очередь для следующего подключения", func(ctx SpecContext) {
			gomock.InOrder(
				tokens.EXPECT().Credentials(gomock.Any()).Return(config.Credentials{}, config.ErrNotLoggedIn),
				tokens.EXPECT().Credentials(gomock.Any()).Return(credsWith("good"), nil),
			)
			_, err := dialer.Dial(ctx)
			Expect(err).To(MatchError(config.ErrNotLoggedIn))

			short, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			sock, err := dialer.Dial(short)

			Expect(err).NotTo(HaveOccurred())
			Expect(sock.Close()).To(Succeed())
		})
	})

	Context("когда сокет отверг токен", func() {
		It("обновляет токен и подключается заново", func(ctx SpecContext) {
			tokens.EXPECT().Credentials(gomock.Any()).Return(credsWith("stale"), nil)
			tokens.EXPECT().Refresh(gomock.Any()).Return(credsWith("good"), nil)

			sock, err := dialer.Dial(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(sock.Close()).To(Succeed())

			Expect(srv.seenTokens()).To(Equal([]string{"stale", "good"}))
		})
	})

	Context("когда обновить токен не удалось", func() {
		It("возвращает ошибку обновления", func(ctx SpecContext) {
			refreshErr := errors.New("refresh failed")
			tokens.EXPECT().Credentials(gomock.Any()).Return(credsWith("stale"), nil)
			tokens.EXPECT().Refresh(gomock.Any()).Return(config.Credentials{}, refreshErr)

			_, err := dialer.Dial(ctx)

			Expect(err).To(MatchError(refreshErr))
		})
	})

	Context("когда в кредах нет cts-ключа", func() {
		It("возвращает ErrNoCTSKey, не подключаясь", func(ctx SpecContext) {
			tokens.EXPECT().Credentials(gomock.Any()).Return(config.Credentials{AccessToken: "good"}, nil)

			_, err := dialer.Dial(ctx)

			Expect(err).To(MatchError(cts.ErrNoCTSKey))
			Expect(srv.seenTokens()).To(BeEmpty())
		})
	})
})
