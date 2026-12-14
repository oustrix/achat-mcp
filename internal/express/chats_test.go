package express_test

import (
	"errors"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/mock/gomock"

	"github.com/oustrix/achat-mcp/internal/express"
)

var _ = Describe("Client.Chats", func() {
	var d clientDeps

	BeforeEach(func() {
		d = newClientDeps()
	})

	It("запрашивает chat_list и отдаёт чаты с типом и числом участников", func(ctx SpecContext) {
		d.expectSocket()
		d.socket.EXPECT().
			Request(gomock.Any(), "system", "chat_list", gomock.Cond(func(p any) bool {
				return payloadOf(p) == `{"request_version":6,"since":null}`
			})).
			Return(mustJSON(map[string]any{"chat_list": []map[string]any{
				chat(teamID, "Команда", "group_chat", selfHUID, otherHUID),
			}}), nil)

		chats, err := d.client().Chats(ctx)

		Expect(err).NotTo(HaveOccurred())
		Expect(chats).To(Equal([]express.Chat{{ID: teamID, Name: "Команда", Type: express.ChatGroup, Members: 2}}))
	})

	It("называет личный чат ФИО собеседника", func(ctx SpecContext) {
		d.expectSocket()
		d.expectChatList(chat(dmChatID, "personal chat", "chat", selfHUID, otherHUID))
		d.expectProfiles([]string{otherHUID}, map[string]string{otherHUID: "Иванов Иван"})

		chats, err := d.client().Chats(ctx)

		Expect(err).NotTo(HaveOccurred())
		Expect(chats[0].Name).To(Equal("Иванов Иван"))
		Expect(chats[0].Type).To(Equal(express.ChatDM))
	})

	It("различает каналы", func(ctx SpecContext) {
		d.expectSocket()
		d.expectChatList(chat(opsID, "Новости", "channel"))

		chats, err := d.client().Chats(ctx)

		Expect(err).NotTo(HaveOccurred())
		Expect(chats[0].Type).To(Equal(express.ChatChannel))
	})

	It("пропускает служебные чаты, которые нельзя читать", func(ctx SpecContext) {
		d.expectSocket()
		d.expectChatList(
			chat(teamID, "Команда", "group_chat"),
			chat(otherChatID, "Общий", "global"),
			chat(opsID, "Звонок", "voex_call"),
			chat(notesID, "Заметки", "notes"),
		)

		chats, err := d.client().Chats(ctx)

		Expect(err).NotTo(HaveOccurred())
		Expect(chats).To(Equal([]express.Chat{
			{ID: teamID, Name: "Команда", Type: express.ChatGroup},
			{ID: notesID, Name: "Заметки", Type: express.ChatNotes},
		}))
	})

	Context("когда профили не удалось получить", func() {
		It("оставляет у личного чата имя от сервера", func(ctx SpecContext) {
			d.expectSocket()
			d.expectChatList(chat(dmChatID, "personal chat", "chat", selfHUID, otherHUID))
			d.api.EXPECT().Post(gomock.Any(), profilesPath, gomock.Any(), gomock.Any()).Return(errors.New("boom"))

			chats, err := d.client().Chats(ctx)

			Expect(err).NotTo(HaveOccurred())
			Expect(chats[0].Name).To(Equal("personal chat"))
		})
	})

	Context("когда сокет не открылся", func() {
		It("возвращает ошибку подключения", func(ctx SpecContext) {
			dialErr := errors.New("no route")
			d.dialer.EXPECT().Dial(gomock.Any()).Return(nil, dialErr)

			_, err := d.client().Chats(ctx)

			Expect(err).To(MatchError(dialErr))
		})
	})
})

var _ = Describe("Client.FindChats", func() {
	var d clientDeps

	BeforeEach(func() {
		d = newClientDeps()
		d.expectSocket()
		d.expectChatList(
			chat(teamID, "Команда платформы", "group_chat"),
			chat(opsID, "Дежурства", "group_chat"),
		)
	})

	It("находит чаты по части имени без учёта регистра", func(ctx SpecContext) {
		chats, err := d.client().FindChats(ctx, "КОМАНДА")

		Expect(err).NotTo(HaveOccurred())
		Expect(chats).To(HaveLen(1))
		Expect(chats[0].ID).To(Equal(teamID))
	})

	It("возвращает пустой список, если совпадений нет", func(ctx SpecContext) {
		chats, err := d.client().FindChats(ctx, "бухгалтерия")

		Expect(err).NotTo(HaveOccurred())
		Expect(chats).To(BeEmpty())
	})
})

var _ = Describe("Client.ResolveChat", func() {
	var d clientDeps

	BeforeEach(func() {
		d = newClientDeps()
	})

	expectTwoChats := func() {
		d.expectSocket()
		d.expectChatList(
			chat(teamID, "Команда платформы", "group_chat"),
			chat(opsID, "Команда дежурств", "group_chat"),
		)
	}

	It("находит чат по уникальной части имени", func(ctx SpecContext) {
		expectTwoChats()

		got, err := d.client().ResolveChat(ctx, "дежурств")

		Expect(err).NotTo(HaveOccurred())
		Expect(got.ID).To(Equal(opsID))
	})

	It("находит чат по полному chat_id", func(ctx SpecContext) {
		expectTwoChats()

		got, err := d.client().ResolveChat(ctx, teamID)

		Expect(err).NotTo(HaveOccurred())
		Expect(got.Name).To(Equal("Команда платформы"))
	})

	It("принимает незнакомый полный UUID как id чата или треда", func(ctx SpecContext) {
		expectTwoChats()
		const threadID = "99999999-9999-4999-8999-999999999999"

		got, err := d.client().ResolveChat(ctx, threadID)

		Expect(err).NotTo(HaveOccurred())
		Expect(got.ID).To(Equal(threadID))
	})

	Context("когда имя подходит нескольким чатам", func() {
		It("возвращает AmbiguousChatError со всеми совпадениями", func(ctx SpecContext) {
			expectTwoChats()

			_, err := d.client().ResolveChat(ctx, "команда")

			ambiguous, ok := errors.AsType[*express.AmbiguousChatError](err)
			Expect(ok).To(BeTrue())
			Expect(ambiguous.Matches).To(HaveLen(2))
		})
	})

	Context("когда чата нет", func() {
		It("возвращает ErrChatNotFound и ничего не создаёт", func(ctx SpecContext) {
			expectTwoChats()

			_, err := d.client().ResolveChat(ctx, "бухгалтерия")

			Expect(err).To(MatchError(express.ErrChatNotFound))
		})
	})
})
