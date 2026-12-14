package auth_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"sync/atomic"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/oustrix/achat-mcp/internal/auth"
	"github.com/oustrix/achat-mcp/internal/config"
)

const refreshPath = "/api/v1/ad_integration/token/refresh"

var sessionNow = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

// refreshServer — поддельный CTS с эндпоинтом обновления токена.
type refreshServer struct {
	srv    *httptest.Server
	calls  atomic.Int32
	status int
	// raw, если задан, уходит вместо обычного ответа.
	raw string
}

func newRefreshServer() *refreshServer {
	GinkgoHelper()

	r := &refreshServer{status: http.StatusOK}
	r.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		defer GinkgoRecover()

		r.calls.Add(1)

		if req.Method != http.MethodPost || req.URL.Path != refreshPath {
			w.WriteHeader(http.StatusNotFound)
			return
		}

		raw, err := io.ReadAll(req.Body)
		Expect(err).NotTo(HaveOccurred())

		var body map[string]string
		Expect(json.Unmarshal(raw, &body)).To(Succeed())

		if r.status != http.StatusOK || req.Header.Get("Authorization") != "Bearer old-access" || body["refresh_token"] != "old-refresh" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		w.Header().Set("Content-Type", "application/json")

		if r.raw != "" {
			_, _ = w.Write([]byte(r.raw))
			return
		}

		Expect(json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{
			"cts_access_token": "new-access",
			"refresh_token":    "new-refresh",
			"expires_in":       7200,
		}})).To(Succeed())
	}))
	DeferCleanup(r.srv.Close)

	return r
}

func storedCredentials(expiresAt time.Time) config.Credentials {
	return config.Credentials{
		AccessToken:    "old-access",
		RefreshToken:   "old-refresh",
		TokenExpiresAt: expiresAt,
		UserHUID:       "huid-1",
		CTS:            &config.KeyPair{KeyID: "cts-1", Private: []byte{1}, Public: []byte{2}},
	}
}

var _ = Describe("Session", func() {
	var (
		srv     *refreshServer
		store   *config.Store
		session *auth.Session
	)

	BeforeEach(func() {
		srv = newRefreshServer()
		store = config.NewStore(filepath.Join(GinkgoT().TempDir(), "state"))

		u, err := url.Parse(srv.srv.URL)
		Expect(err).NotTo(HaveOccurred())

		session = &auth.Session{
			Config: config.Config{Host: u.Host},
			Store:  store,
			HTTP:   srv.srv.Client(),
			Now:    func() time.Time { return sessionNow },
		}
	})

	Describe("Credentials", func() {
		It("отдаёт сохранённые креды, пока токен ещё долго живёт", func(ctx SpecContext) {
			Expect(store.Save(storedCredentials(sessionNow.Add(time.Hour)))).To(Succeed())

			creds, err := session.Credentials(ctx)

			Expect(err).NotTo(HaveOccurred())
			Expect(creds.AccessToken).To(Equal("old-access"))
			Expect(srv.calls.Load()).To(BeZero())
		})

		Context("когда токен истекает в ближайшие 5 минут", func() {
			It("обновляет токен и срок его жизни", func(ctx SpecContext) {
				Expect(store.Save(storedCredentials(sessionNow.Add(4 * time.Minute)))).To(Succeed())

				creds, err := session.Credentials(ctx)

				Expect(err).NotTo(HaveOccurred())
				Expect(creds.AccessToken).To(Equal("new-access"))
				Expect(creds.RefreshToken).To(Equal("new-refresh"))
				Expect(creds.TokenExpiresAt).To(Equal(sessionNow.Add(2 * time.Hour)))
			})

			It("сохраняет новые токены, не трогая ключи", func(ctx SpecContext) {
				Expect(store.Save(storedCredentials(sessionNow.Add(4 * time.Minute)))).To(Succeed())

				_, err := session.Credentials(ctx)
				Expect(err).NotTo(HaveOccurred())

				saved, err := store.Load()
				Expect(err).NotTo(HaveOccurred())
				Expect(saved.AccessToken).To(Equal("new-access"))
				Expect(saved.CTS).To(Equal(storedCredentials(time.Time{}).CTS))
				Expect(saved.UserHUID).To(Equal("huid-1"))
			})
		})

		Context("когда входа ещё не было", func() {
			It("возвращает config.ErrNotLoggedIn", func(ctx SpecContext) {
				_, err := session.Credentials(ctx)

				Expect(err).To(MatchError(config.ErrNotLoggedIn))
			})
		})
	})

	Describe("Refresh", func() {
		It("обновляет токен, даже если срок ещё не вышел", func(ctx SpecContext) {
			Expect(store.Save(storedCredentials(sessionNow.Add(time.Hour)))).To(Succeed())

			creds, err := session.Refresh(ctx)

			Expect(err).NotTo(HaveOccurred())
			Expect(creds.AccessToken).To(Equal("new-access"))
		})

		Context("когда сервер отказал в обновлении", func() {
			It("возвращает ErrRefreshFailed", func(ctx SpecContext) {
				srv.status = http.StatusUnauthorized
				Expect(store.Save(storedCredentials(sessionNow.Add(time.Hour)))).To(Succeed())

				_, err := session.Refresh(ctx)

				Expect(err).To(MatchError(auth.ErrRefreshFailed))
			})
		})

		Context("когда ответ сервера не разобрать", func() {
			It("не кладёт тело ответа с токенами в ошибку", func(ctx SpecContext) {
				srv.raw = `{"result":{"cts_access_token":"leaked-access","refresh_token":"leaked-refresh","expires_in":"7200"}}`
				Expect(store.Save(storedCredentials(sessionNow.Add(time.Hour)))).To(Succeed())

				_, err := session.Refresh(ctx)

				Expect(err).To(MatchError(auth.ErrRefreshFailed))
				Expect(err.Error()).NotTo(ContainSubstring("leaked"))
			})
		})

		Context("когда refresh-токена нет", func() {
			It("возвращает ErrRefreshFailed, не обращаясь к серверу", func(ctx SpecContext) {
				creds := storedCredentials(sessionNow.Add(time.Hour))
				creds.RefreshToken = ""
				Expect(store.Save(creds)).To(Succeed())

				_, err := session.Refresh(ctx)

				Expect(err).To(MatchError(auth.ErrRefreshFailed))
				Expect(srv.calls.Load()).To(BeZero())
			})
		})
	})
})
