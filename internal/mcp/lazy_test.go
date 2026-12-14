package mcp_test

import (
	"context"
	"errors"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/mock/gomock"

	"github.com/oustrix/achat-mcp/internal/config"
	"github.com/oustrix/achat-mcp/internal/express"
	"github.com/oustrix/achat-mcp/internal/mcp"
)

var _ = Describe("LazyReader", func() {
	var (
		d      deps
		builds int
		fail   error
		lazy   *mcp.LazyReader
	)

	BeforeEach(func() {
		d = newDeps()
		builds, fail = 0, nil
		lazy = &mcp.LazyReader{Build: func(context.Context) (mcp.Reader, error) {
			builds++
			if fail != nil {
				return nil, fail
			}

			return d.reader, nil
		}}
	})

	It("собирает читателя один раз и дальше переиспользует", func(ctx SpecContext) {
		d.reader.EXPECT().Chats(gomock.Any()).Return([]express.Chat{team}, nil).Times(2)

		_, err := lazy.Chats(ctx)
		Expect(err).NotTo(HaveOccurred())
		chats, err := lazy.Chats(ctx)

		Expect(err).NotTo(HaveOccurred())
		Expect(chats).To(Equal([]express.Chat{team}))
		Expect(builds).To(Equal(1))
	})

	Context("когда собрать не удалось", func() {
		It("возвращает ошибку сборки", func(ctx SpecContext) {
			fail = config.ErrNotLoggedIn

			_, err := lazy.Thread(ctx, threadID, 0)

			Expect(err).To(MatchError(config.ErrNotLoggedIn))
		})

		It("пробует собрать снова при следующем вызове", func(ctx SpecContext) {
			fail = errors.New("no network")
			_, err := lazy.FindChats(ctx, "команда")
			Expect(err).To(HaveOccurred())

			fail = nil
			d.reader.EXPECT().FindChats(gomock.Any(), "команда").Return([]express.Chat{team}, nil)
			chats, err := lazy.FindChats(ctx, "команда")

			Expect(err).NotTo(HaveOccurred())
			Expect(chats).To(Equal([]express.Chat{team}))
			Expect(builds).To(Equal(2))
		})
	})
})
