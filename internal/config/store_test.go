package config_test

import (
	"os"
	"path/filepath"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/oustrix/achat-mcp/internal/config"
)

// Имя файла кредов в каталоге состояния (дублируем неэкспортированную константу).
const credentialsFile = "credentials.json"

func sampleCredentials() config.Credentials {
	return config.Credentials{
		AccessToken:       "access",
		RefreshToken:      "refresh",
		RTSToken:          "rts",
		ETSToken:          "ets",
		TokenExpiresAt:    time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC),
		UserHUID:          "huid-1",
		Signing:           config.KeyPair{KeyID: "sig-1", Private: []byte{1, 2}, Public: []byte{3, 4}},
		Encryption:        config.KeyPair{KeyID: "enc-1", Private: []byte{5}, Public: []byte{6}},
		CTS:               &config.KeyPair{KeyID: "cts-1", Private: []byte{7}, Public: []byte{8}},
		ServerPublicKey:   []byte{9, 10},
		ServerPublicKeyID: "srv-1",
	}
}

var _ = Describe("Store", func() {
	var (
		dir   string
		store *config.Store
	)

	BeforeEach(func() {
		dir = filepath.Join(GinkgoT().TempDir(), "state")
		store = config.NewStore(dir)
	})

	It("загружает ровно то, что сохранено", func() {
		creds := sampleCredentials()

		Expect(store.Save(creds)).To(Succeed())
		got, err := store.Load()

		Expect(err).NotTo(HaveOccurred())
		Expect(got).To(Equal(creds))
	})

	It("создаёт каталог состояния с правами 0700", func() {
		Expect(store.Save(sampleCredentials())).To(Succeed())

		info, err := os.Stat(dir)
		Expect(err).NotTo(HaveOccurred())
		Expect(info.Mode().Perm()).To(Equal(os.FileMode(0o700)))
	})

	It("пишет файл кредов с правами 0600", func() {
		Expect(store.Save(sampleCredentials())).To(Succeed())

		info, err := os.Stat(filepath.Join(dir, credentialsFile))
		Expect(err).NotTo(HaveOccurred())
		Expect(info.Mode().Perm()).To(Equal(os.FileMode(0o600)))
	})

	It("перезаписывает прежние креды целиком", func() {
		Expect(store.Save(sampleCredentials())).To(Succeed())
		next := config.Credentials{AccessToken: "new"}

		Expect(store.Save(next)).To(Succeed())
		got, err := store.Load()

		Expect(err).NotTo(HaveOccurred())
		Expect(got).To(Equal(next))
	})

	Context("когда кредов ещё нет", func() {
		It("возвращает ErrNotLoggedIn", func() {
			_, err := store.Load()

			Expect(err).To(MatchError(config.ErrNotLoggedIn))
		})
	})

	Context("когда файл кредов доступен не только владельцу", func() {
		It("отказывается загружать с ErrInsecurePermissions", func() {
			Expect(store.Save(sampleCredentials())).To(Succeed())
			Expect(os.Chmod(filepath.Join(dir, credentialsFile), 0o644)).To(Succeed())

			_, err := store.Load()

			Expect(err).To(MatchError(config.ErrInsecurePermissions))
		})
	})

	Context("когда файл кредов повреждён", func() {
		It("возвращает ошибку разбора", func() {
			Expect(os.MkdirAll(dir, 0o700)).To(Succeed())
			Expect(os.WriteFile(filepath.Join(dir, credentialsFile), []byte("{"), 0o600)).To(Succeed())

			_, err := store.Load()

			Expect(err).To(MatchError(ContainSubstring("parse credentials")))
		})
	})
})
