package auth_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/oustrix/achat-mcp/internal/auth"
)

var _ = Describe("SigningString", func() {
	It("собирает строки в порядке target, created, token, nonce, digest", func() {
		text, headers := auth.SigningString("POST", "/api/v1/x?a=1", 1700000000, "NONCE", "TOKEN", "DIGEST")

		Expect(text).To(Equal("(request-target): post /api/v1/x?a=1\n" +
			"(created): 1700000000\n" +
			"(rts-access-token): TOKEN\n" +
			"express-request-nonce: NONCE\n" +
			"digest: SHA-256=DIGEST"))
		Expect(headers).To(Equal("(request-target) (created) (rts-access-token) express-request-nonce digest"))
	})

	Context("когда токена нет", func() {
		It("не включает строку (rts-access-token)", func() {
			text, headers := auth.SigningString("POST", "/p", 1, "N", "", "D")

			Expect(text).To(Equal("(request-target): post /p\n(created): 1\nexpress-request-nonce: N\ndigest: SHA-256=D"))
			Expect(headers).To(Equal("(request-target) (created) express-request-nonce digest"))
		})
	})

	Context("когда тела нет", func() {
		It("не включает строку digest", func() {
			text, headers := auth.SigningString("GET", "/p", 1, "N", "", "")

			Expect(text).To(Equal("(request-target): get /p\n(created): 1\nexpress-request-nonce: N"))
			Expect(headers).To(Equal("(request-target) (created) express-request-nonce"))
		})
	})
})

var _ = Describe("Digest", func() {
	It("возвращает base64 от SHA-256 тела", func() {
		Expect(auth.Digest([]byte("hello"))).To(Equal("LPJNul+wow4m6DsqxbninhsWHlwfp0JecwQzYpOLmCQ="))
	})
})

var _ = Describe("Signer", func() {
	var (
		pub    ed25519.PublicKey
		signer auth.Signer
		body   []byte
	)

	BeforeEach(func() {
		var priv ed25519.PrivateKey
		var err error
		pub, priv, err = ed25519.GenerateKey(rand.Reader)
		Expect(err).NotTo(HaveOccurred())

		signer = auth.Signer{
			KeyID: "reg-1",
			Seed:  priv.Seed(),
			Now:   func() time.Time { return time.Unix(1700000000, 0) },
		}
		body = []byte(`{"a":1}`)
	})

	newRequest := func() *http.Request {
		GinkgoHelper()

		req, err := http.NewRequest(http.MethodPost, "https://ets.example.org/api/v1/x?q=1", bytes.NewReader(body))
		Expect(err).NotTo(HaveOccurred())

		return req
	}

	It("ставит подпись, которую сервер проверяет публичным ключом", func() {
		req := newRequest()

		Expect(signer.Sign(req, body, "")).To(Succeed())

		Expect(verifyRequest(req, body, pub, "")).To(Succeed())
	})

	It("подписывает токен строкой (rts-access-token)", func() {
		req := newRequest()

		Expect(signer.Sign(req, body, "ets-token")).To(Succeed())

		Expect(verifyRequest(req, body, pub, "ets-token")).To(Succeed())
		Expect(verifyRequest(req, body, pub, "other")).NotTo(Succeed())
	})

	It("указывает keyId, алгоритм и время подписи", func() {
		req := newRequest()

		Expect(signer.Sign(req, body, "")).To(Succeed())

		sig, err := parseSignature(req.Header.Get("Signature"))
		Expect(err).NotTo(HaveOccurred())
		Expect(sig.KeyID).To(Equal("reg-1"))
		Expect(sig.Algorithm).To(Equal("ed25519"))
		Expect(sig.Created).To(Equal(int64(1700000000)))
	})

	It("ставит Content-Type application/json для запроса с телом", func() {
		req := newRequest()

		Expect(signer.Sign(req, body, "")).To(Succeed())

		Expect(req.Header.Get("Content-Type")).To(Equal("application/json"))
	})

	It("берёт свежий 32-байтный nonce для каждого запроса", func() {
		first, second := newRequest(), newRequest()

		Expect(signer.Sign(first, body, "")).To(Succeed())
		Expect(signer.Sign(second, body, "")).To(Succeed())

		raw, err := base64.StdEncoding.DecodeString(first.Header.Get("Express-Request-Nonce"))
		Expect(err).NotTo(HaveOccurred())
		Expect(raw).To(HaveLen(32))
		Expect(first.Header.Get("Express-Request-Nonce")).NotTo(Equal(second.Header.Get("Express-Request-Nonce")))
	})

	Context("когда тела нет", func() {
		It("не ставит Digest", func() {
			req, err := http.NewRequest(http.MethodGet, "https://ets.example.org/p", nil)
			Expect(err).NotTo(HaveOccurred())

			Expect(signer.Sign(req, nil, "")).To(Succeed())

			Expect(req.Header.Get("Digest")).To(BeEmpty())
			Expect(verifyRequest(req, nil, pub, "")).To(Succeed())
		})
	})
})
