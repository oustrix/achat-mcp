package auth_test

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/oustrix/achat-mcp/internal/auth"
	"github.com/oustrix/achat-mcp/internal/config"
)

var loginNow = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

func newLogin(f *fakeExpress) *auth.QRLogin {
	GinkgoHelper()

	u, err := url.Parse(f.srv.URL)
	Expect(err).NotTo(HaveOccurred())

	return &auth.QRLogin{
		Config: config.Config{
			Host:              u.Host,
			ETSHost:           f.srv.URL,
			PlatformPackageID: "org.example.app",
			Locale:            "ru",
		},
		HTTP:   f.srv.Client(),
		ShowQR: f.scanQR,
		Now:    func() time.Time { return loginNow },
	}
}

func runLogin(ctx context.Context, l *auth.QRLogin) (config.Credentials, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	return l.Run(ctx)
}

func kdcKinds(f *fakeExpress) []string {
	var kinds []string

	for _, r := range f.recorded() {
		if r.Path == kdcKeysPath {
			kinds = append(kinds, r.Body["kind"].(string))
		}
	}

	return kinds
}

var _ = Describe("QRLogin", func() {
	var f *fakeExpress

	BeforeEach(func() {
		f = newFakeExpress()
	})

	Context("когда телефон сканирует QR", func() {
		It("возвращает токены CTS, ETS и RTS", func(ctx SpecContext) {
			creds, err := runLogin(ctx, newLogin(f))

			Expect(err).NotTo(HaveOccurred())
			Expect(creds.AccessToken).To(Equal(fakeAccessToken))
			Expect(creds.RefreshToken).To(Equal(fakeRefreshToken))
			Expect(creds.ETSToken).To(Equal(fakeETSAuthToken))
			Expect(creds.RTSToken).To(Equal(fakeRTSAuthToken))
			Expect(creds.UserHUID).To(Equal(fakeUserHUID))
		})

		It("берёт общий cts-ключ аккаунта из QR-handshake", func(ctx SpecContext) {
			creds, err := runLogin(ctx, newLogin(f))

			Expect(err).NotTo(HaveOccurred())
			Expect(creds.CTS).NotTo(BeNil())
			Expect(creds.CTS.KeyID).To(Equal(fakeCTSKeyID))
			Expect(creds.CTS.Private).To(Equal(f.ctsPriv[:]))
			Expect(creds.CTS.Public).To(Equal(f.ctsPub[:]))
		})

		It("берёт rts-ключ из QR-handshake", func(ctx SpecContext) {
			creds, err := runLogin(ctx, newLogin(f))

			Expect(err).NotTo(HaveOccurred())
			Expect(creds.Encryption.KeyID).To(Equal(fakeRTSKeyID))
			Expect(creds.Encryption.Private).To(Equal(f.rtsPriv[:]))
			Expect(creds.Encryption.Public).To(Equal(f.rtsPub[:]))
		})

		It("никогда не публикует в KDC ключ вида cts", func(ctx SpecContext) {
			_, err := runLogin(ctx, newLogin(f))

			Expect(err).NotTo(HaveOccurred())
			Expect(kdcKinds(f)).NotTo(ContainElement("cts"))
		})

		It("регистрирует свой ed25519-ключ подписи в KDC", func(ctx SpecContext) {
			creds, err := runLogin(ctx, newLogin(f))

			Expect(err).NotTo(HaveOccurred())
			want := ed25519.NewKeyFromSeed(creds.Signing.Private).Public()
			Expect(f.registeredSigningKey(creds.Signing.KeyID)).To(Equal(want))
			Expect(creds.Signing.Public).To(Equal([]byte(want.(ed25519.PublicKey))))
		})

		It("сохраняет публичный ключ сервера из kdc/start", func(ctx SpecContext) {
			creds, err := runLogin(ctx, newLogin(f))

			Expect(err).NotTo(HaveOccurred())
			Expect(creds.ServerPublicKey).To(Equal(f.serverPub[:]))
		})

		It("ставит срок жизни токена по expires_in", func(ctx SpecContext) {
			creds, err := runLogin(ctx, newLogin(f))

			Expect(err).NotTo(HaveOccurred())
			Expect(creds.TokenExpiresAt).To(Equal(loginNow.Add(fakeExpiresIn * time.Second)))
		})

		It("подписывает запросы QR-регистрации ключом из QR", func(ctx SpecContext) {
			_, err := runLogin(ctx, newLogin(f))

			Expect(err).NotTo(HaveOccurred())
			Expect(f.signatureErrors()).To(BeEmpty())
			Expect(f.paths()).To(ContainElements(qrRequestPath, etsConfirmPath, ctsConfirmPath))
		})

		It("активирует apigw токеном ETS, зашифрованным для сервера", func(ctx SpecContext) {
			_, err := runLogin(ctx, newLogin(f))

			Expect(err).NotTo(HaveOccurred())
			Expect(f.signatureErrors()).To(BeEmpty())
			Expect(f.wasActivated()).To(BeTrue())
		})
	})

	It("показывает QR с registration_id, registration_token, registration_key и version 1", func(ctx SpecContext) {
		l := newLogin(f)
		var shown string
		l.ShowQR = func(p string) error {
			shown = p
			return f.scanQR(p)
		}

		_, err := runLogin(ctx, l)
		Expect(err).NotTo(HaveOccurred())

		var qr map[string]any
		Expect(json.Unmarshal([]byte(shown), &qr)).To(Succeed())
		Expect(qr).To(HaveKey("registration_id"))
		Expect(qr).To(HaveKey("registration_token"))
		key, err := base64.StdEncoding.DecodeString(qr["registration_key"].(string))
		Expect(err).NotTo(HaveOccurred())
		Expect(key).To(HaveLen(32))
		Expect(qr["version"]).To(BeEquivalentTo(1))
	})

	Context("когда в registration_data нет cts-ключа", func() {
		It("прерывает логин до подтверждений и записей в KDC", func(ctx SpecContext) {
			delete(f.registrationData, "cts_priv_key_body")

			_, err := runLogin(ctx, newLogin(f))

			Expect(err).To(MatchError(auth.ErrNoSharedKeys))
			Expect(f.paths()).To(Equal([]string{qrRequestPath}))
		})
	})

	Context("когда в registration_data нет rts-ключа", func() {
		It("прерывает логин до подтверждений и записей в KDC", func(ctx SpecContext) {
			delete(f.registrationData, "rts_pub_key_id")

			_, err := runLogin(ctx, newLogin(f))

			Expect(err).To(MatchError(auth.ErrNoSharedKeys))
			Expect(f.paths()).To(Equal([]string{qrRequestPath}))
		})
	})

	Context("когда сервер не прислал registration_data", func() {
		It("прерывает логин с ErrNoSharedKeys", func(ctx SpecContext) {
			f.registrationData = nil

			_, err := runLogin(ctx, newLogin(f))

			Expect(err).To(MatchError(auth.ErrNoSharedKeys))
			Expect(f.paths()).To(Equal([]string{qrRequestPath}))
		})
	})

	Context("когда сервер не выдал cts_registration_token", func() {
		It("возвращает ErrUnsupportedDeployment", func(ctx SpecContext) {
			f.omitCTSTempToken = true

			_, err := runLogin(ctx, newLogin(f))

			Expect(err).To(MatchError(auth.ErrUnsupportedDeployment))
			Expect(f.paths()).To(Equal([]string{qrRequestPath}))
		})
	})

	Context("когда CTS не выдал access_token", func() {
		It("возвращает ошибку", func(ctx SpecContext) {
			f.omitAccessToken = true

			_, err := runLogin(ctx, newLogin(f))

			Expect(err).To(MatchError(ContainSubstring("access_token")))
		})
	})

	Context("когда kdc/start недоступен", func() {
		It("возвращает ошибку", func(ctx SpecContext) {
			f.kdcStartStatus = 500

			_, err := runLogin(ctx, newLogin(f))

			Expect(err).To(MatchError(ContainSubstring("kdc/start")))
		})
	})

	Context("когда не задан platform package id", func() {
		It("возвращает ErrNoPlatformPackageID, не показывая QR", func(ctx SpecContext) {
			l := newLogin(f)
			l.Config.PlatformPackageID = ""
			shown := false
			l.ShowQR = func(string) error { shown = true; return nil }

			_, err := runLogin(ctx, l)

			Expect(err).To(MatchError(auth.ErrNoPlatformPackageID))
			Expect(shown).To(BeFalse())
			Expect(f.paths()).To(BeEmpty())
		})
	})

	Context("когда показать QR не удалось", func() {
		It("возвращает эту ошибку, не обращаясь к серверу", func(ctx SpecContext) {
			l := newLogin(f)
			showErr := errors.New("no terminal")
			l.ShowQR = func(string) error { return showErr }

			_, err := runLogin(ctx, l)

			Expect(err).To(MatchError(showErr))
			Expect(f.paths()).To(BeEmpty())
		})
	})
})
