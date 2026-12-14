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
		memo = &mcp.Memo{Builder: builder, Auth: d.auth}
	})

	logged := func(huid, keyID string) config.Credentials {
		return config.Credentials{UserHUID: huid, CTS: &config.KeyPair{KeyID: keyID}}
	}

	It("собирает читателя один раз и дальше отдаёт его же", func(ctx SpecContext) {
		d.auth.EXPECT().Credentials(gomock.Any()).Return(logged("u1", "k1"), nil).Times(2)
		builder.EXPECT().Build(gomock.Any()).Return(d.reader, nil)

		_, err := memo.Build(ctx)
		Expect(err).NotTo(HaveOccurred())
		r, err := memo.Build(ctx)

		Expect(err).NotTo(HaveOccurred())
		Expect(r).To(BeIdenticalTo(d.reader))
	})

	Context("когда после нового входа сменился пользователь", func() {
		It("собирает читателя заново", func(ctx SpecContext) {
			other := mocks.NewMockReader(gomock.NewController(GinkgoT()))
			gomock.InOrder(
				d.auth.EXPECT().Credentials(gomock.Any()).Return(logged("u1", "k1"), nil),
				d.auth.EXPECT().Credentials(gomock.Any()).Return(logged("u2", "k1"), nil),
			)
			gomock.InOrder(
				builder.EXPECT().Build(gomock.Any()).Return(d.reader, nil),
				builder.EXPECT().Build(gomock.Any()).Return(other, nil),
			)

			_, err := memo.Build(ctx)
			Expect(err).NotTo(HaveOccurred())
			r, err := memo.Build(ctx)

			Expect(err).NotTo(HaveOccurred())
			Expect(r).To(BeIdenticalTo(other))
		})
	})

	Context("когда после нового входа сменился cts-ключ", func() {
		It("собирает читателя заново", func(ctx SpecContext) {
			other := mocks.NewMockReader(gomock.NewController(GinkgoT()))
			gomock.InOrder(
				d.auth.EXPECT().Credentials(gomock.Any()).Return(logged("u1", "k1"), nil),
				d.auth.EXPECT().Credentials(gomock.Any()).Return(logged("u1", "k2"), nil),
			)
			gomock.InOrder(
				builder.EXPECT().Build(gomock.Any()).Return(d.reader, nil),
				builder.EXPECT().Build(gomock.Any()).Return(other, nil),
			)

			_, err := memo.Build(ctx)
			Expect(err).NotTo(HaveOccurred())
			r, err := memo.Build(ctx)

			Expect(err).NotTo(HaveOccurred())
			Expect(r).To(BeIdenticalTo(other))
		})
	})

	Context("когда пользователь не вошёл", func() {
		It("возвращает ошибку кредов, не собирая читателя", func(ctx SpecContext) {
			d.auth.EXPECT().Credentials(gomock.Any()).Return(config.Credentials{}, config.ErrNotLoggedIn)

			_, err := memo.Build(ctx)

			Expect(err).To(MatchError(config.ErrNotLoggedIn))
		})
	})

	Context("когда собрать не удалось", func() {
		It("возвращает ошибку сборки", func(ctx SpecContext) {
			d.auth.EXPECT().Credentials(gomock.Any()).Return(logged("u1", "k1"), nil)
			builder.EXPECT().Build(gomock.Any()).Return(nil, errors.New("bad key"))

			_, err := memo.Build(ctx)

			Expect(err).To(MatchError("bad key"))
		})

		It("пробует собрать снова при следующем вызове", func(ctx SpecContext) {
			d.auth.EXPECT().Credentials(gomock.Any()).Return(logged("u1", "k1"), nil).Times(2)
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
