package ws_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/oustrix/achat-mcp/internal/ws"
)

func options(f *fakeServer) ws.Options {
	return ws.Options{
		BaseURL: f.baseURL(),
		Origin:  "https://example.org",
		Token:   fakeToken,
		KeyID:   "cts-key-1",
	}
}

func dial(ctx context.Context, opts ws.Options) *ws.Conn {
	GinkgoHelper()

	c, err := ws.Dial(ctx, opts)
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(c.Close)

	return c
}

// echoField достаёт поле из ответа answerAll.
func echoField(raw json.RawMessage, field string) any {
	GinkgoHelper()

	var resp map[string]any
	Expect(json.Unmarshal(raw, &resp)).To(Succeed())

	return resp[field]
}

var _ = Describe("Dial", func() {
	var f *fakeServer

	BeforeEach(func() {
		f = newFakeServer()
	})

	It("аутентифицируется токеном первым кадром в топике phoenix", func(ctx SpecContext) {
		dial(ctx, options(f))

		first := f.frames()[0]
		Expect(first.Topic).To(Equal("phoenix"))
		Expect(first.Event).To(Equal("authenticate"))
		Expect(string(first.Payload)).To(MatchJSON(`{"token":"` + fakeToken + `"}`))
	})

	It("передаёт key_id и версию протокола в URL", func(ctx SpecContext) {
		dial(ctx, options(f))

		q := f.requestQuery()
		Expect(q.Get("key_id")).To(Equal("cts-key-1"))
		Expect(q.Get("vsn")).To(Equal("1.0.0"))
		Expect(q.Get("version")).To(Equal("6"))
		Expect(q.Get("instance_id")).NotTo(BeEmpty())
	})

	It("ставит заголовок Origin", func(ctx SpecContext) {
		dial(ctx, options(f))

		Expect(f.requestOrigin()).To(Equal("https://example.org"))
	})

	Context("когда сервер не принимает токен", func() {
		It("возвращает ErrAuth", func(ctx SpecContext) {
			opts := options(f)
			opts.Token = "expired"

			_, err := ws.Dial(ctx, opts)

			Expect(err).To(MatchError(ws.ErrAuth))
		})
	})

	Context("когда сервер недоступен", func() {
		It("возвращает ошибку", func(ctx SpecContext) {
			opts := options(f)
			f.srv.Close()

			_, err := ws.Dial(ctx, opts)

			Expect(err).To(HaveOccurred())
		})
	})
})

var _ = Describe("Conn", func() {
	var f *fakeServer

	BeforeEach(func() {
		f = newFakeServer()
	})

	Describe("Request", func() {
		It("отправляет кадр с топиком, событием и payload", func(ctx SpecContext) {
			c := dial(ctx, options(f))

			_, err := c.Request(ctx, "system", "chat_list", map[string]any{"since": nil, "request_version": 6})
			Expect(err).NotTo(HaveOccurred())

			last := f.frames()[len(f.frames())-1]
			Expect(last.Topic).To(Equal("system"))
			Expect(last.Event).To(Equal("chat_list"))
			Expect(string(last.Payload)).To(MatchJSON(`{"since":null,"request_version":6}`))
		})

		It("возвращает response из phx_reply", func(ctx SpecContext) {
			c := dial(ctx, options(f))

			resp, err := c.Request(ctx, "system", "chat_list", map[string]any{})

			Expect(err).NotTo(HaveOccurred())
			Expect(echoField(resp, "event")).To(Equal("chat_list"))
		})

		It("сопоставляет ответы по ref, даже если они пришли не по порядку", func(ctx SpecContext) {
			c := dial(ctx, options(f))

			var held []frame
			var mu sync.Mutex
			f.setResponder(func(in frame) []frame {
				mu.Lock()
				defer mu.Unlock()

				held = append(held, in)
				if len(held) < 2 {
					return nil
				}

				// Отвечаем на оба запроса в обратном порядке.
				return []frame{
					reply(held[1], "ok", map[string]any{"event": held[1].Event}),
					reply(held[0], "ok", map[string]any{"event": held[0].Event}),
				}
			})

			results := make(chan string, 2)
			for _, event := range []string{"chat_list", "thread_list"} {
				go func() {
					defer GinkgoRecover()

					resp, err := c.Request(ctx, "system", event, map[string]any{})
					Expect(err).NotTo(HaveOccurred())
					results <- event + "=" + echoField(resp, "event").(string)
				}()
			}

			var got []string
			for range 2 {
				var r string
				Eventually(results).Should(Receive(&r))
				got = append(got, r)
			}

			Expect(got).To(ConsistOf("chat_list=chat_list", "thread_list=thread_list"))
		})

		It("понимает ref, присланный строкой", func(ctx SpecContext) {
			c := dial(ctx, options(f))
			f.setResponder(func(in frame) []frame {
				out := reply(in, "ok", map[string]any{"event": in.Event})
				out.Ref = json.RawMessage(`"` + string(in.Ref) + `"`)

				return []frame{out}
			})

			resp, err := c.Request(ctx, "system", "chat_list", map[string]any{})

			Expect(err).NotTo(HaveOccurred())
			Expect(echoField(resp, "event")).To(Equal("chat_list"))
		})

		It("пропускает пуши сервера без ref", func(ctx SpecContext) {
			c := dial(ctx, options(f))
			f.setResponder(func(in frame) []frame {
				push := frame{Topic: "system", Event: "message_new", Payload: json.RawMessage(`{}`), Ref: json.RawMessage(`null`)}

				return []frame{push, reply(in, "ok", map[string]any{"event": in.Event})}
			})

			resp, err := c.Request(ctx, "system", "chat_list", map[string]any{})

			Expect(err).NotTo(HaveOccurred())
			Expect(echoField(resp, "event")).To(Equal("chat_list"))
		})

		Context("когда сервер ответил ошибкой", func() {
			It("возвращает ReplyError с событием и ответом сервера", func(ctx SpecContext) {
				c := dial(ctx, options(f))
				f.setResponder(func(in frame) []frame {
					return []frame{reply(in, "error", map[string]any{"reason": "chat_not_found"})}
				})

				_, err := c.Request(ctx, "system", "chat_info", map[string]any{})

				var replyErr *ws.ReplyError
				Expect(errors.As(err, &replyErr)).To(BeTrue())
				Expect(replyErr.Event).To(Equal("chat_info"))
				Expect(string(replyErr.Response)).To(MatchJSON(`{"reason":"chat_not_found"}`))
			})
		})

		Context("когда ответа нет до отмены контекста", func() {
			It("возвращает ошибку контекста", func(ctx SpecContext) {
				c := dial(ctx, options(f))
				f.setResponder(func(frame) []frame { return nil })

				reqCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
				defer cancel()

				_, err := c.Request(reqCtx, "system", "chat_list", map[string]any{})

				Expect(err).To(MatchError(context.DeadlineExceeded))
			})
		})

		Context("когда сервер разорвал соединение", func() {
			It("возвращает ErrClosed ожидающему запросу", func(ctx SpecContext) {
				c := dial(ctx, options(f))
				srv := f
				f.setResponder(func(frame) []frame {
					go srv.dropConnections()
					return nil
				})

				_, err := c.Request(ctx, "system", "chat_list", map[string]any{})

				Expect(err).To(MatchError(ws.ErrClosed))
			})
		})

		Context("когда соединение закрыто клиентом", func() {
			It("возвращает ErrClosed", func(ctx SpecContext) {
				c := dial(ctx, options(f))
				Expect(c.Close()).To(Succeed())

				_, err := c.Request(ctx, "system", "chat_list", map[string]any{})

				Expect(err).To(MatchError(ws.ErrClosed))
			})
		})
	})

	It("шлёт heartbeat в топик phoenix, пока соединение открыто", func(ctx SpecContext) {
		opts := options(f)
		opts.HeartbeatInterval = 20 * time.Millisecond

		dial(ctx, opts)

		Eventually(f.events).Should(ContainElement("phoenix/heartbeat"))
	})
})

// via — HTTP-клиент, который любой адрес соединяет с addr: так видно, что
// подключение шло через переданный клиент.
func via(addr string) *http.Client {
	var d net.Dialer

	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return d.DialContext(ctx, network, addr)
		},
	}}
}

var _ = Describe("Dial с HTTPClient", func() {
	It("подключается через переданный HTTP-клиент", func(ctx SpecContext) {
		f := newFakeServer()
		opts := options(f)
		opts.BaseURL = "ws://achat.invalid"
		opts.HTTPClient = via(f.srv.Listener.Addr().String())

		c := dial(ctx, opts)

		Expect(c).NotTo(BeNil())
	})
})
