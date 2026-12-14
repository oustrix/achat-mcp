package mcp_test

import (
	"errors"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/mock/gomock"

	"github.com/oustrix/achat-mcp/internal/config"
	"github.com/oustrix/achat-mcp/internal/mcp"
	"github.com/oustrix/achat-mcp/internal/mcp/mocks"
)

var _ = Describe("Memo", func() {
	var (
		d       deps
		builder *mocks.MockBuilder
		memo    *mcp.Memo
	)

	BeforeEach(func() {
		d = newDeps()
		builder = mocks.NewMockBuilder(gomock.NewController(GinkgoT()))
		memo = &mcp.Memo{Builder: builder}
	})

	It("собирает читателя один раз и дальше отдаёт его же", func(ctx SpecContext) {
		builder.EXPECT().Build(gomock.Any()).Return(d.reader, nil)

		_, err := memo.Build(ctx)
		Expect(err).NotTo(HaveOccurred())
		r, err := memo.Build(ctx)

		Expect(err).NotTo(HaveOccurred())
		Expect(r).To(BeIdenticalTo(d.reader))
	})

	Context("когда собрать не удалось", func() {
		It("возвращает ошибку сборки", func(ctx SpecContext) {
			builder.EXPECT().Build(gomock.Any()).Return(nil, config.ErrNotLoggedIn)

			_, err := memo.Build(ctx)

			Expect(err).To(MatchError(config.ErrNotLoggedIn))
		})

		It("пробует собрать снова при следующем вызове", func(ctx SpecContext) {
			gomock.InOrder(
				builder.EXPECT().Build(gomock.Any()).Return(nil, errors.New("no network")),
				builder.EXPECT().Build(gomock.Any()).Return(d.reader, nil),
			)

			_, err := memo.Build(ctx)
			Expect(err).To(HaveOccurred())
			r, err := memo.Build(ctx)

			Expect(err).NotTo(HaveOccurred())
			Expect(r).To(BeIdenticalTo(d.reader))
		})
	})
})

var _ = Describe("Сборка читателя", func() {
	Context("когда пользователь не вошёл", func() {
		It("инструменты подсказывают выполнить login", func(ctx SpecContext) {
			d := newDeps()
			builder := mocks.NewMockBuilder(gomock.NewController(GinkgoT()))
			builder.EXPECT().Build(gomock.Any()).Return(nil, config.ErrNotLoggedIn)

			res := d.callWith(ctx, builder, "chats_list", nil)

			Expect(res.IsError).To(BeTrue())
			Expect(errorText(res)).To(ContainSubstring("achat-mcp login"))
		})
	})
})
