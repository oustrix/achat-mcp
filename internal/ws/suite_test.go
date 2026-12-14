package ws_test

import (
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestWS(t *testing.T) {
	RegisterFailHandler(Fail)

	// Сетевые ожидания без дедлайна не должны вешать прогон: зависание — падение.
	suiteConfig, reporterConfig := GinkgoConfiguration()
	suiteConfig.Timeout = 30 * time.Second

	RunSpecs(t, "WS", suiteConfig, reporterConfig)
}
