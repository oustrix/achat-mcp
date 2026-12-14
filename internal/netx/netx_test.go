package netx_test

import (
	"net/http"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/oustrix/achat-mcp/internal/netx"
)

var _ = Describe("Direct", func() {
	It("не берёт прокси из окружения", func() {
		client := netx.Direct(time.Minute)

		transport, ok := client.Transport.(*http.Transport)
		Expect(ok).To(BeTrue())
		Expect(transport.Proxy).To(BeNil())
	})

	It("ставит тайм-аут запроса", func() {
		Expect(netx.Direct(time.Minute).Timeout).To(Equal(time.Minute))
	})

	It("не трогает общий транспорт по умолчанию", func() {
		_ = netx.Direct(time.Minute)

		Expect(http.DefaultTransport.(*http.Transport).Proxy).NotTo(BeNil())
	})
})
