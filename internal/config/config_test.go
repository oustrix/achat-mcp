package config_test

import (
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/oustrix/achat-mcp/internal/config"
)

// env — подменённое окружение для config.Load.
func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

var _ = Describe("Load", func() {
	It("берёт CTS-хост из ACHAT_HOST", func() {
		cfg, err := config.Load(env(map[string]string{"ACHAT_HOST": "cts1.example.org"}))

		Expect(err).NotTo(HaveOccurred())
		Expect(cfg.BaseURL()).To(Equal("https://cts1.example.org"))
	})

	It("обрезает пробелы вокруг значений", func() {
		cfg, err := config.Load(env(map[string]string{"ACHAT_HOST": " cts1.example.org \n"}))

		Expect(err).NotTo(HaveOccurred())
		Expect(cfg.BaseURL()).To(Equal("https://cts1.example.org"))
	})

	Context("когда ACHAT_HOST не задан", func() {
		It("использует хост по умолчанию cts1.achat24.ru", func() {
			cfg, err := config.Load(env(nil))

			Expect(err).NotTo(HaveOccurred())
			Expect(cfg.BaseURL()).To(Equal("https://cts1.achat24.ru"))
			Expect(cfg.ETSBaseURL()).To(Equal("https://ets.achat24.ru"))
		})
	})

	Context("когда ACHAT_ETS_HOST не задан", func() {
		It("выводит ETS-хост как ets.<домен CTS-хоста>", func() {
			cfg, err := config.Load(env(map[string]string{"ACHAT_HOST": "cts1.example.org"}))

			Expect(err).NotTo(HaveOccurred())
			Expect(cfg.ETSBaseURL()).To(Equal("https://ets.example.org"))
		})
	})

	Context("когда CTS-хост из двух меток", func() {
		It("ставит ets. перед всем хостом", func() {
			cfg, err := config.Load(env(map[string]string{"ACHAT_HOST": "example.org"}))

			Expect(err).NotTo(HaveOccurred())
			Expect(cfg.ETSBaseURL()).To(Equal("https://ets.example.org"))
		})
	})

	Context("когда ACHAT_ETS_HOST задан голым хостом", func() {
		It("использует его со схемой https", func() {
			cfg, err := config.Load(env(map[string]string{
				"ACHAT_HOST":     "cts1.example.org",
				"ACHAT_ETS_HOST": "auth.example.net",
			}))

			Expect(err).NotTo(HaveOccurred())
			Expect(cfg.ETSBaseURL()).To(Equal("https://auth.example.net"))
		})
	})

	Context("когда ACHAT_ETS_HOST задан полным URL со слэшем на конце", func() {
		It("использует его без завершающего слэша", func() {
			cfg, err := config.Load(env(map[string]string{
				"ACHAT_HOST":     "cts1.example.org",
				"ACHAT_ETS_HOST": "http://localhost:8080/",
			}))

			Expect(err).NotTo(HaveOccurred())
			Expect(cfg.ETSBaseURL()).To(Equal("http://localhost:8080"))
		})
	})

	It("выводит web origin как https://<домен CTS-хоста>", func() {
		cfg, err := config.Load(env(map[string]string{"ACHAT_HOST": "cts1.example.org"}))

		Expect(err).NotTo(HaveOccurred())
		Expect(cfg.WebOrigin()).To(Equal("https://example.org"))
	})

	It("берёт platform package id из ACHAT_PLATFORM_PACKAGE_ID", func() {
		cfg, err := config.Load(env(map[string]string{
			"ACHAT_HOST":                "cts1.example.org",
			"ACHAT_PLATFORM_PACKAGE_ID": "org.example.app",
		}))

		Expect(err).NotTo(HaveOccurred())
		Expect(cfg.PlatformPackageID).To(Equal("org.example.app"))
	})

	Context("когда ACHAT_PLATFORM_PACKAGE_ID не задан", func() {
		It("использует package id по умолчанию", func() {
			cfg, err := config.Load(env(nil))

			Expect(err).NotTo(HaveOccurred())
			Expect(cfg.PlatformPackageID).To(Equal("com.pyligrim.alphach"))
		})
	})

	Context("когда ACHAT_LOCALE не задан", func() {
		It("ставит локаль ru", func() {
			cfg, err := config.Load(env(map[string]string{"ACHAT_HOST": "cts1.example.org"}))

			Expect(err).NotTo(HaveOccurred())
			Expect(cfg.Locale).To(Equal("ru"))
		})
	})

	It("берёт каталог состояния из ACHAT_STATE_DIR", func() {
		cfg, err := config.Load(env(map[string]string{
			"ACHAT_HOST":      "cts1.example.org",
			"ACHAT_STATE_DIR": "/var/lib/achat",
		}))

		Expect(err).NotTo(HaveOccurred())
		Expect(cfg.StateDir).To(Equal("/var/lib/achat"))
	})

	Context("когда ACHAT_STATE_DIR не задан", func() {
		It("использует подкаталог achat-mcp пользовательского конфига", func() {
			cfg, err := config.Load(env(map[string]string{"ACHAT_HOST": "cts1.example.org"}))

			Expect(err).NotTo(HaveOccurred())
			Expect(filepath.Base(cfg.StateDir)).To(Equal("achat-mcp"))
			Expect(filepath.IsAbs(cfg.StateDir)).To(BeTrue())
		})
	})
})
