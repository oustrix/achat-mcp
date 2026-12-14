package mcp_test

import (
	"context"
	"errors"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/mock/gomock"

	"github.com/oustrix/achat-mcp/internal/config"
	"github.com/oustrix/achat-mcp/internal/express"
	"github.com/oustrix/achat-mcp/internal/mcp"
)

var (
	team = express.Chat{ID: teamID, Name: "Команда", Type: express.ChatGroup, Members: 5}
	ops  = express.Chat{ID: opsID, Name: "Команда эксплуатации", Type: express.ChatGroup, Members: 9}
	page = express.Page{Count: 1, HasMore: true, Messages: []express.Item{{SyncID: "s1", Sender: "Петров Пётр", Message: "привет"}}}
)

var _ = Describe("Сервер", func() {
	var d deps

	BeforeEach(func() {
		d = newDeps()
	})

	It("объявляет шесть инструментов, все только для чтения", func(ctx SpecContext) {
		res, err := d.connect(ctx).ListTools(ctx, nil)

		Expect(err).NotTo(HaveOccurred())

		names := make([]string, 0, len(res.Tools))
		for _, t := range res.Tools {
			names = append(names, t.Name)
			Expect(t.Annotations).NotTo(BeNil(), t.Name)
			Expect(t.Annotations.ReadOnlyHint).To(BeTrue(), t.Name)
		}

		Expect(names).To(ConsistOf("chats_list", "chats_find", "messages_list", "thread_read", "my_messages", "status"))
	})
})

var _ = Describe("chats_list", func() {
	var d deps

	BeforeEach(func() {
		d = newDeps()
	})

	It("отдаёт чаты и их число", func(ctx SpecContext) {
		d.reader.EXPECT().Chats(gomock.Any()).Return([]express.Chat{team, ops}, nil)

		var out mcp.ChatsOutput
		output(d.call(ctx, "chats_list", nil), &out)

		Expect(out).To(Equal(mcp.ChatsOutput{Count: 2, Chats: []express.Chat{team, ops}}))
	})

	Context("когда чтение не удалось", func() {
		It("возвращает модели ошибку инструмента", func(ctx SpecContext) {
			d.reader.EXPECT().Chats(gomock.Any()).Return(nil, errors.New("socket closed"))

			res := d.call(ctx, "chats_list", nil)

			Expect(res.IsError).To(BeTrue())
			Expect(errorText(res)).To(ContainSubstring("socket closed"))
		})
	})

	Context("когда пользователь не вошёл", func() {
		It("подсказывает выполнить login", func(ctx SpecContext) {
			d.reader.EXPECT().Chats(gomock.Any()).Return(nil, config.ErrNotLoggedIn)

			res := d.call(ctx, "chats_list", nil)

			Expect(res.IsError).To(BeTrue())
			Expect(errorText(res)).To(ContainSubstring("achat-mcp login"))
		})
	})
})

var _ = Describe("chats_find", func() {
	var d deps

	BeforeEach(func() {
		d = newDeps()
	})

	It("ищет чаты по части имени", func(ctx SpecContext) {
		d.reader.EXPECT().FindChats(gomock.Any(), "эксплуат").Return([]express.Chat{ops}, nil)

		var out mcp.ChatsOutput
		output(d.call(ctx, "chats_find", map[string]any{"query": "эксплуат"}), &out)

		Expect(out).To(Equal(mcp.ChatsOutput{Count: 1, Chats: []express.Chat{ops}}))
	})

	Context("когда запрос пустой", func() {
		It("отказывает, не читая чаты", func(ctx SpecContext) {
			res := d.call(ctx, "chats_find", map[string]any{"query": "  "})

			Expect(res.IsError).To(BeTrue())
			Expect(errorText(res)).To(ContainSubstring("query"))
		})
	})
})

var _ = Describe("messages_list", func() {
	var d deps

	BeforeEach(func() {
		d = newDeps()
	})

	It("находит чат по имени и отдаёт его сообщения", func(ctx SpecContext) {
		d.reader.EXPECT().ResolveChat(gomock.Any(), "эксплуат").Return(ops, nil)
		d.reader.EXPECT().Messages(gomock.Any(), opsID, express.MessagesOptions{}).Return(page, nil)

		var out mcp.MessagesOutput
		output(d.call(ctx, "messages_list", map[string]any{"chat": "эксплуат"}), &out)

		Expect(out).To(Equal(mcp.MessagesOutput{
			ChatID: opsID, Chat: "Команда эксплуатации", Count: 1, HasMore: true, Messages: page.Messages,
		}))
	})

	It("передаёт limit и before_message_id", func(ctx SpecContext) {
		d.reader.EXPECT().ResolveChat(gomock.Any(), teamID).Return(team, nil)
		d.reader.EXPECT().
			Messages(gomock.Any(), teamID, express.MessagesOptions{Limit: 50, BeforeID: "s9"}).
			Return(page, nil)

		var out mcp.MessagesOutput
		output(d.call(ctx, "messages_list", map[string]any{
			"chat": teamID, "limit": 50, "before_message_id": "s9",
		}), &out)

		Expect(out.Count).To(Equal(1))
	})

	It("читает дату в since как местную полночь", func(ctx SpecContext) {
		d.reader.EXPECT().ResolveChat(gomock.Any(), teamID).Return(team, nil)
		d.reader.EXPECT().
			Messages(gomock.Any(), teamID, gomock.Cond(func(o express.MessagesOptions) bool {
				return o.Since.Equal(time.Date(2026, 12, 10, 0, 0, 0, 0, zone))
			})).
			Return(page, nil)

		var out mcp.MessagesOutput
		output(d.call(ctx, "messages_list", map[string]any{"chat": teamID, "since": "2026-12-10"}), &out)

		Expect(out.Count).To(Equal(1))
	})

	Context("когда since не разобрать", func() {
		It("отказывает, не читая историю", func(ctx SpecContext) {
			res := d.call(ctx, "messages_list", map[string]any{"chat": teamID, "since": "вчера"})

			Expect(res.IsError).To(BeTrue())
			Expect(errorText(res)).To(ContainSubstring("since"))
		})
	})

	Context("когда чат не указан", func() {
		It("отказывает, не читая чаты", func(ctx SpecContext) {
			res := d.call(ctx, "messages_list", map[string]any{"chat": ""})

			Expect(res.IsError).To(BeTrue())
			Expect(errorText(res)).To(ContainSubstring("chat"))
		})
	})

	Context("когда имени подходят несколько чатов", func() {
		It("перечисляет их chat_id в ошибке", func(ctx SpecContext) {
			d.reader.EXPECT().ResolveChat(gomock.Any(), "команда").
				Return(express.Chat{}, &express.AmbiguousChatError{Query: "команда", Matches: []express.Chat{team, ops}})

			res := d.call(ctx, "messages_list", map[string]any{"chat": "команда"})

			Expect(res.IsError).To(BeTrue())
			Expect(errorText(res)).To(And(ContainSubstring(teamID), ContainSubstring(opsID)))
		})
	})
})

var _ = Describe("thread_read", func() {
	var d deps

	BeforeEach(func() {
		d = newDeps()
	})

	It("читает тред по message_id корневого сообщения", func(ctx SpecContext) {
		d.reader.EXPECT().Thread(gomock.Any(), threadID, 30).Return(page, nil)

		var out mcp.ThreadOutput
		output(d.call(ctx, "thread_read", map[string]any{"message_id": threadID, "limit": 30}), &out)

		Expect(out).To(Equal(mcp.ThreadOutput{ThreadID: threadID, Count: 1, HasMore: true, Messages: page.Messages}))
	})

	Context("когда message_id не указан", func() {
		It("отказывает, не читая тред", func(ctx SpecContext) {
			res := d.call(ctx, "thread_read", map[string]any{"message_id": ""})

			Expect(res.IsError).To(BeTrue())
			Expect(errorText(res)).To(ContainSubstring("message_id"))
		})
	})
})

var _ = Describe("status", func() {
	var d deps

	BeforeEach(func() {
		d = newDeps()
	})

	It("сообщает пользователя и срок действия токена", func(ctx SpecContext) {
		expires := time.Date(2026, 12, 14, 16, 0, 0, 0, time.UTC)
		d.auth.EXPECT().Credentials(gomock.Any()).
			Return(config.Credentials{UserHUID: selfHUID, AccessToken: "secret", TokenExpiresAt: expires}, nil)

		res := d.call(ctx, "status", nil)

		var out mcp.StatusOutput
		output(res, &out)
		Expect(out).To(Equal(mcp.StatusOutput{
			LoggedIn: true, UserHUID: selfHUID, TokenExpiresAt: "2026-12-14T21:00:00+05:00",
		}))
		Expect(errorText(res)).NotTo(ContainSubstring("secret"))
	})

	Context("когда пользователь не вошёл", func() {
		It("сообщает это и подсказывает выполнить login", func(ctx SpecContext) {
			d.auth.EXPECT().Credentials(gomock.Any()).Return(config.Credentials{}, config.ErrNotLoggedIn)

			var out mcp.StatusOutput
			output(d.call(ctx, "status", nil), &out)

			Expect(out.LoggedIn).To(BeFalse())
			Expect(out.Error).To(ContainSubstring("achat-mcp login"))
		})
	})
})

var _ = Describe("my_messages", func() {
	var (
		d    deps
		mine express.OwnResult
	)

	BeforeEach(func() {
		d = newDeps()
		mine = express.OwnResult{
			Scanned:    7,
			Incomplete: []string{"Команда эксплуатации"},
			Messages: []express.OwnItem{{
				ChatID: teamID, Chat: "Команда", Item: express.Item{SyncID: "s1", Own: true, Message: "готово"},
			}},
		}
	})

	It("собирает свои сообщения по всем чатам с начала периода", func(ctx SpecContext) {
		d.reader.EXPECT().
			OwnMessages(gomock.Any(), gomock.Cond(func(o express.OwnOptions) bool {
				return o.Chat == "" && o.Since.Equal(time.Date(2026, 12, 7, 0, 0, 0, 0, zone))
			})).
			Return(mine, nil)

		var out mcp.OwnOutput
		output(d.call(ctx, "my_messages", map[string]any{"since": "2026-12-07"}), &out)

		Expect(out).To(Equal(mcp.OwnOutput{
			Since: "2026-12-07T00:00:00+05:00", Count: 1, Scanned: 7,
			Incomplete: []string{"Команда эксплуатации"}, Messages: mine.Messages,
		}))
	})

	It("с chat ищет только в этом чате", func(ctx SpecContext) {
		d.reader.EXPECT().
			OwnMessages(gomock.Any(), gomock.Cond(func(o express.OwnOptions) bool { return o.Chat == "команда" })).
			Return(mine, nil)

		var out mcp.OwnOutput
		output(d.call(ctx, "my_messages", map[string]any{"since": "2026-12-07", "chat": "команда"}), &out)

		Expect(out.Count).To(Equal(1))
	})

	Context("когда since не указан", func() {
		It("отказывает, ничего не читая", func(ctx SpecContext) {
			res := d.call(ctx, "my_messages", map[string]any{"since": ""})

			Expect(res.IsError).To(BeTrue())
			Expect(errorText(res)).To(ContainSubstring("since"))
		})
	})

	Context("когда период длиннее 30 дней", func() {
		It("отказывает, ничего не читая", func(ctx SpecContext) {
			res := d.call(ctx, "my_messages", map[string]any{"since": "2026-11-13"})

			Expect(res.IsError).To(BeTrue())
			Expect(errorText(res)).To(ContainSubstring("30 days"))
		})
	})

	Context("когда since — дата ровно 30 дней назад", func() {
		It("читает с полуночи этой даты", func(ctx SpecContext) {
			d.reader.EXPECT().
				OwnMessages(gomock.Any(), gomock.Cond(func(o express.OwnOptions) bool {
					return o.Since.Equal(time.Date(2026, 11, 14, 0, 0, 0, 0, zone))
				})).
				Return(mine, nil)

			var out mcp.OwnOutput
			output(d.call(ctx, "my_messages", map[string]any{"since": "2026-11-14"}), &out)

			Expect(out.Count).To(Equal(1))
		})
	})

	Context("когда since на секунду раньше полуночи 30 дней назад", func() {
		It("отказывает, ничего не читая", func(ctx SpecContext) {
			res := d.call(ctx, "my_messages", map[string]any{"since": "2026-11-13T23:59:59+05:00"})

			Expect(res.IsError).To(BeTrue())
			Expect(errorText(res)).To(ContainSubstring("30 days"))
		})
	})

	Context("когда начало периода ровно 30 дней назад", func() {
		It("читает", func(ctx SpecContext) {
			d.reader.EXPECT().OwnMessages(gomock.Any(), gomock.Any()).Return(mine, nil)

			var out mcp.OwnOutput
			output(d.call(ctx, "my_messages", map[string]any{"since": "2026-11-14T12:00:00+05:00"}), &out)

			Expect(out.Count).To(Equal(1))
		})
	})
})

// untilDone ждёт отмены контекста, как зависший запрос к серверу.
func untilDone[T any](ctx context.Context) (T, error) {
	<-ctx.Done()

	var zero T

	return zero, ctx.Err()
}

var _ = Describe("Тайм-аут вызова", func() {
	var d deps

	BeforeEach(func() {
		d = newDeps()
	})

	Context("когда сервер не отвечает на чтение", func() {
		It("обрывает вызов по тайм-ауту", func(ctx SpecContext) {
			d.callTimeout = 50 * time.Millisecond
			d.reader.EXPECT().Chats(gomock.Any()).DoAndReturn(untilDone[[]express.Chat])

			res := d.call(ctx, "chats_list", nil)

			Expect(res.IsError).To(BeTrue())
			Expect(errorText(res)).To(ContainSubstring("deadline"))
		})
	})

	Context("когда my_messages читает дольше обычного тайм-аута", func() {
		It("ограничивает его своим, более длинным тайм-аутом", func(ctx SpecContext) {
			d.callTimeout = 10 * time.Millisecond
			d.ownTimeout = 5 * time.Second
			var left time.Duration
			d.reader.EXPECT().OwnMessages(gomock.Any(), gomock.Any()).
				DoAndReturn(func(ctx context.Context, _ express.OwnOptions) (express.OwnResult, error) {
					if deadline, ok := ctx.Deadline(); ok {
						left = time.Until(deadline)
					}

					return express.OwnResult{}, nil
				})

			var out mcp.OwnOutput
			output(d.call(ctx, "my_messages", map[string]any{"since": "2026-12-07"}), &out)

			Expect(left).To(BeNumerically(">", time.Second))
		})
	})
})
