package mcp_test

import (
	"errors"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/mock/gomock"

	"github.com/oustrix/achat-mcp/internal/config"
	"github.com/oustrix/achat-mcp/internal/express"
	"github.com/oustrix/achat-mcp/internal/mcp"
	"github.com/oustrix/achat-mcp/internal/mcp/mocks"
)

var _ = Describe("LazyReader", func() {
	var (
		d       deps
		builder *mocks.MockBuilder
		lazy    *mcp.LazyReader
	)

	BeforeEach(func() {
		d = newDeps()
		builder = mocks.NewMockBuilder(gomock.NewController(GinkgoT()))
		lazy = &mcp.LazyReader{Builder: builder}
	})

	It("собирает читателя один раз и дальше переиспользует", func(ctx SpecContext) {
		builder.EXPECT().Build(gomock.Any()).Return(d.reader, nil)
		d.reader.EXPECT().Chats(gomock.Any()).Return([]express.Chat{team}, nil).Times(2)

		_, err := lazy.Chats(ctx)
		Expect(err).NotTo(HaveOccurred())
		chats, err := lazy.Chats(ctx)

		Expect(err).NotTo(HaveOccurred())
		Expect(chats).To(Equal([]express.Chat{team}))
	})

	Context("когда собрать не удалось", func() {
		It("возвращает ошибку сборки", func(ctx SpecContext) {
			builder.EXPECT().Build(gomock.Any()).Return(nil, config.ErrNotLoggedIn)

			_, err := lazy.Thread(ctx, threadID, 0)

			Expect(err).To(MatchError(config.ErrNotLoggedIn))
		})

		It("пробует собрать снова при следующем вызове", func(ctx SpecContext) {
			gomock.InOrder(
				builder.EXPECT().Build(gomock.Any()).Return(nil, errors.New("no network")),
				builder.EXPECT().Build(gomock.Any()).Return(d.reader, nil),
			)
			d.reader.EXPECT().FindChats(gomock.Any(), "команда").Return([]express.Chat{team}, nil)

			_, err := lazy.FindChats(ctx, "команда")
			Expect(err).To(HaveOccurred())
			chats, err := lazy.FindChats(ctx, "команда")

			Expect(err).NotTo(HaveOccurred())
			Expect(chats).To(Equal([]express.Chat{team}))
		})
	})
})
