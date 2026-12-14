package cts_test

import (
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestCTS(t *testing.T) {
	RegisterFailHandler(Fail)

	// Сетевые ожидания не должны вешать прогон: зависание — падение.
	suiteConfig, reporterConfig := GinkgoConfiguration()
	suiteConfig.Timeout = 30 * time.Second

	RunSpecs(t, "CTS", suiteConfig, reporterConfig)
}
