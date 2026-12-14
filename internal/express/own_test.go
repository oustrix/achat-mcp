package express_test

import (
	"errors"
	"fmt"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/mock/gomock"

	"github.com/oustrix/achat-mcp/internal/express"
)

const (
	ownThreadID = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	oldThreadID = "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
	recent      = "2026-12-14T08:00:00Z"
	longAgo     = "2026-11-01T08:00:00Z"
)

// ownSince — начало периода: 7 декабря, полночь по Москве.
var ownSince = time.Date(2026, 12, 7, 0, 0, 0, 0, msk)

func activeChat(id, name, lastEvent string) map[string]any {
	c := chat(id, name, "group_chat")
	c["last_event_inserted_at"] = lastEvent

	return c
}

func thread(id, chatID, lastEvent string) map[string]any {
	return map[string]any{"thread_id": id, "group_chat_id": chatID, "counter": 1, "last_event_inserted_at": lastEvent}
}

func (d clientDeps) expectThreadList(chatID any, threads ...map[string]any) {
	d.socket.EXPECT().
		Request(gomock.Any(), "system", "thread_list",
			jsonEq(map[string]any{"group_chat_id": chatID, "limit": 200, "request_version": 2})).
		Return(mustJSON(map[string]any{"thread_list": threads}), nil)
}

// expectPages ждёт подписку на чат и по странице events_history из 200 событий
// на каждый набор; курсор следующей страницы — последнее событие предыдущей.
func (d clientDeps) expectPages(chatID string, pages ...[]express.Event) {
	calls := []any{d.expectSubscribe(chatID)}

	before := ""
	for _, events := range pages {
		calls = append(calls, d.expectPage(chatID, 200, before, events))

		if len(events) > 0 {
			before = events[len(events)-1].SyncID
		}
	}

	gomock.InOrder(calls...)
}

func (d clientDeps) expectSelfName() {
	d.expectProfiles([]string{selfHUID}, map[string]string{selfHUID: "Сидоров Сидор"})
}

func (d clientDeps) ownIn(chatID, syncID, insertedAt, body string) express.Event {
	GinkgoHelper()

	own := eventFactory{ours: d.f.ours, sender: d.f.ours}
	ev := own.eventIn(chatID, syncID, textPayload(body))
	ev.Sender = selfHUID
	ev.SenderKeyID = ourCTSKeyID
	ev.InsertedAt = insertedAt

	return ev
}

// filler — служебные события после since, чтобы страница была полной.
func filler(prefix string, n int) []express.Event {
	events := make([]express.Event, 0, n)
	for i := range n {
		events = append(events, serviceEvent(fmt.Sprintf("%s%d", prefix, i), "2026-12-10T08:00:00Z"))
	}

	return events
}

func ownTexts(res express.OwnResult) []string {
	texts := make([]string, 0, len(res.Messages))
	for _, m := range res.Messages {
		texts = append(texts, m.Message)
	}

	return texts
}

var _ = Describe("Client.OwnMessages", func() {
	var d clientDeps

	BeforeEach(func() {
		d = newClientDeps()
	})

	It("собирает только свои сообщения за период, по порядку и с названием чата", func(ctx SpecContext) {
		d.expectSocket()
		d.expectChatList(activeChat(teamID, "Команда", recent))
		d.expectThreadList(nil)
		other := d.f.eventIn(teamID, "s2", textPayload("чужое"))
		other.InsertedAt = "2026-12-13T10:00:00Z"
		d.expectPages(teamID, []express.Event{
			d.ownIn(teamID, "s3", "2026-12-14T09:00:00Z", "второе"),
			other,
			d.ownIn(teamID, "s1", "2026-12-13T09:00:00Z", "первое"),
			d.ownIn(teamID, "s0", "2026-12-01T09:00:00Z", "до периода"),
		})
		d.expectSelfName()

		res, err := d.client().OwnMessages(ctx, express.OwnOptions{Since: ownSince})

		Expect(err).NotTo(HaveOccurred())
		Expect(ownTexts(res)).To(Equal([]string{"первое", "второе"}))
		Expect(res.Messages[0].ChatID).To(Equal(teamID))
		Expect(res.Messages[0].Chat).To(Equal("Команда"))
		Expect(res.Messages[0].Own).To(BeTrue())
		Expect(res.Messages[0].Sender).To(Equal("Сидоров Сидор"))
		Expect(res.Scanned).To(Equal(1))
		Expect(res.Incomplete).To(BeEmpty())
	})

	It("ставит сообщения одной секунды по их точному времени", func(ctx SpecContext) {
		d.expectSocket()
		d.expectChatList(activeChat(teamID, "Команда", recent))
		d.expectThreadList(nil)
		d.expectPages(teamID, []express.Event{
			d.ownIn(teamID, "s2", "2026-12-14T09:00:00.900000Z", "подпись"),
			d.ownIn(teamID, "s1", "2026-12-14T09:00:00.100000Z", "файл"),
		})
		d.expectSelfName()

		res, err := d.client().OwnMessages(ctx, express.OwnOptions{Since: ownSince})

		Expect(err).NotTo(HaveOccurred())
		Expect(ownTexts(res)).To(Equal([]string{"файл", "подпись"}))
	})

	It("сохраняет порядок сервера для сообщений с одинаковым временем", func(ctx SpecContext) {
		d.expectSocket()
		d.expectChatList(activeChat(teamID, "Команда", recent))
		d.expectThreadList(nil)
		d.expectPages(teamID, []express.Event{
			d.ownIn(teamID, "s2", "2026-12-14T09:00:00.500000Z", "второе"),
			d.ownIn(teamID, "s1", "2026-12-14T09:00:00.500000Z", "первое"),
		})
		d.expectSelfName()

		res, err := d.client().OwnMessages(ctx, express.OwnOptions{Since: ownSince})

		Expect(err).NotTo(HaveOccurred())
		Expect(ownTexts(res)).To(Equal([]string{"первое", "второе"}))
	})

	It("упорядочивает сообщения разных чатов между собой", func(ctx SpecContext) {
		d.expectSocket()
		d.expectChatList(activeChat(teamID, "Команда", recent), activeChat(opsID, "Эксплуатация", recent))
		d.expectThreadList(nil)
		d.expectPages(teamID, []express.Event{
			d.ownIn(teamID, "t3", "2026-12-14T09:00:03Z", "третье"),
			d.ownIn(teamID, "t1", "2026-12-14T09:00:01Z", "первое"),
		})
		d.expectPages(opsID, []express.Event{d.ownIn(opsID, "o2", "2026-12-14T09:00:02Z", "второе")})
		d.expectSelfName()

		res, err := d.client().OwnMessages(ctx, express.OwnOptions{Since: ownSince})

		Expect(err).NotTo(HaveOccurred())
		Expect(ownTexts(res)).To(Equal([]string{"первое", "второе", "третье"}))
	})

	It("не читает чаты без активности за период", func(ctx SpecContext) {
		d.expectSocket()
		d.expectChatList(activeChat(teamID, "Команда", recent), activeChat(opsID, "Архив", longAgo))
		d.expectThreadList(nil)
		d.expectPages(teamID, []express.Event{d.ownIn(teamID, "s1", recent, "моё")})
		d.expectSelfName()

		res, err := d.client().OwnMessages(ctx, express.OwnOptions{Since: ownSince})

		Expect(err).NotTo(HaveOccurred())
		Expect(ownTexts(res)).To(Equal([]string{"моё"}))
		Expect(res.Scanned).To(Equal(1))
	})

	It("читает чат, у которого сервер не указал время активности", func(ctx SpecContext) {
		d.expectSocket()
		d.expectChatList(chat(teamID, "Команда", "group_chat"))
		d.expectThreadList(nil)
		d.expectPages(teamID, []express.Event{d.ownIn(teamID, "s1", recent, "моё")})
		d.expectSelfName()

		res, err := d.client().OwnMessages(ctx, express.OwnOptions{Since: ownSince})

		Expect(err).NotTo(HaveOccurred())
		Expect(ownTexts(res)).To(Equal([]string{"моё"}))
	})

	It("листает историю назад, пока не дойдёт до начала периода", func(ctx SpecContext) {
		d.expectSocket()
		d.expectChatList(activeChat(teamID, "Команда", recent))
		d.expectThreadList(nil)
		page1 := append([]express.Event{d.ownIn(teamID, "new", recent, "новое")}, filler("x", 199)...)
		page2 := []express.Event{
			page1[len(page1)-1],
			d.ownIn(teamID, "old", "2026-12-08T09:00:00Z", "старое"),
			serviceEvent("y0", "2026-12-05T09:00:00Z"),
		}
		d.expectPages(teamID, page1, page2)
		d.expectSelfName()

		res, err := d.client().OwnMessages(ctx, express.OwnOptions{Since: ownSince})

		Expect(err).NotTo(HaveOccurred())
		Expect(ownTexts(res)).To(Equal([]string{"старое", "новое"}))
		Expect(res.Incomplete).To(BeEmpty())
	})

	It("не листает дальше полной страницы, которая уже дошла до начала периода", func(ctx SpecContext) {
		d.expectSocket()
		d.expectChatList(activeChat(teamID, "Команда", recent))
		d.expectThreadList(nil)
		page := append([]express.Event{d.ownIn(teamID, "new", recent, "новое")}, filler("x", 198)...)
		page = append(page, serviceEvent("old", "2026-12-01T09:00:00Z"))
		d.expectPages(teamID, page)
		d.expectSelfName()

		res, err := d.client().OwnMessages(ctx, express.OwnOptions{Since: ownSince})

		Expect(err).NotTo(HaveOccurred())
		Expect(ownTexts(res)).To(Equal([]string{"новое"}))
		Expect(res.Incomplete).To(BeEmpty())
	})

	It("находит свои сообщения в тредах и указывает тред и его чат", func(ctx SpecContext) {
		d.expectSocket()
		d.expectChatList(activeChat(teamID, "Команда", recent))
		d.expectThreadList(nil, thread(ownThreadID, teamID, recent), thread(oldThreadID, teamID, longAgo))
		d.expectPages(teamID, []express.Event{})
		d.expectPages(ownThreadID, []express.Event{d.ownIn(ownThreadID, "t1", recent, "в треде")})
		d.expectSelfName()

		res, err := d.client().OwnMessages(ctx, express.OwnOptions{Since: ownSince})

		Expect(err).NotTo(HaveOccurred())
		Expect(ownTexts(res)).To(Equal([]string{"в треде"}))
		Expect(res.Messages[0].ThreadID).To(Equal(ownThreadID))
		Expect(res.Messages[0].ChatID).To(Equal(teamID))
		Expect(res.Messages[0].Chat).To(Equal("Команда"))
		Expect(res.Scanned).To(Equal(2))
	})

	It("с chat_id читает только этот чат и его треды", func(ctx SpecContext) {
		d.expectSocket()
		d.expectChatList(activeChat(teamID, "Команда", recent), activeChat(opsID, "Эксплуатация", recent))
		d.expectThreadList(teamID)
		d.expectPages(teamID, []express.Event{d.ownIn(teamID, "s1", recent, "моё")})
		d.expectSelfName()

		res, err := d.client().OwnMessages(ctx, express.OwnOptions{Since: ownSince, Chat: teamID})

		Expect(err).NotTo(HaveOccurred())
		Expect(ownTexts(res)).To(Equal([]string{"моё"}))
		Expect(res.Scanned).To(Equal(1))
	})

	It("относит тред без group_chat_id к выбранному чату", func(ctx SpecContext) {
		d.expectSocket()
		d.expectChatList(activeChat(teamID, "Команда", recent))
		d.expectThreadList(teamID, map[string]any{"thread_id": ownThreadID, "last_event_inserted_at": recent})
		d.expectPages(teamID, []express.Event{})
		d.expectPages(ownThreadID, []express.Event{d.ownIn(ownThreadID, "t1", recent, "в треде")})
		d.expectSelfName()

		res, err := d.client().OwnMessages(ctx, express.OwnOptions{Since: ownSince, Chat: teamID})

		Expect(err).NotTo(HaveOccurred())
		Expect(res.Messages[0].Chat).To(Equal("Команда"))
	})

	It("находит чат по части имени в том же списке чатов", func(ctx SpecContext) {
		d.expectSocket()
		d.expectChatList(activeChat(teamID, "Команда", recent), activeChat(opsID, "Эксплуатация", recent))
		d.expectThreadList(opsID)
		d.expectPages(opsID, []express.Event{d.ownIn(opsID, "s1", recent, "моё")})
		d.expectSelfName()

		res, err := d.client().OwnMessages(ctx, express.OwnOptions{Since: ownSince, Chat: "эксплуат"})

		Expect(err).NotTo(HaveOccurred())
		Expect(res.Messages[0].Chat).To(Equal("Эксплуатация"))
	})

	Context("когда имени подходят несколько чатов", func() {
		It("возвращает AmbiguousChatError, ничего не читая", func(ctx SpecContext) {
			d.expectSocket()
			d.expectChatList(activeChat(teamID, "Команда", recent), activeChat(opsID, "Команда эксплуатации", recent))

			_, err := d.client().OwnMessages(ctx, express.OwnOptions{Since: ownSince, Chat: "команда"})

			var ambiguous *express.AmbiguousChatError
			Expect(errors.As(err, &ambiguous)).To(BeTrue())
		})
	})

	Context("когда историю чата прочитать не удалось", func() {
		It("продолжает с другими чатами и называет непрочитанный", func(ctx SpecContext) {
			d.expectSocket()
			d.expectChatList(activeChat(teamID, "Команда", recent), activeChat(opsID, "Эксплуатация", recent))
			d.expectThreadList(nil)
			gomock.InOrder(
				d.expectSubscribe(teamID),
				d.socket.EXPECT().Request(gomock.Any(), "groupchat:"+teamID, "events_history", gomock.Any()).
					Return(nil, errors.New("timeout")),
			)
			d.expectPages(opsID, []express.Event{d.ownIn(opsID, "s1", recent, "моё")})
			d.expectSelfName()

			res, err := d.client().OwnMessages(ctx, express.OwnOptions{Since: ownSince})

			Expect(err).NotTo(HaveOccurred())
			Expect(ownTexts(res)).To(Equal([]string{"моё"}))
			Expect(res.Incomplete).To(ConsistOf(And(ContainSubstring("Команда"), ContainSubstring("timeout"))))
		})
	})

	Context("когда список тредов не получен", func() {
		It("читает чаты и сообщает, что треды не просмотрены", func(ctx SpecContext) {
			d.expectSocket()
			d.expectChatList(activeChat(teamID, "Команда", recent))
			d.socket.EXPECT().Request(gomock.Any(), "system", "thread_list", gomock.Any()).
				Return(nil, errors.New("timeout"))
			d.expectPages(teamID, []express.Event{d.ownIn(teamID, "s1", recent, "моё")})
			d.expectSelfName()

			res, err := d.client().OwnMessages(ctx, express.OwnOptions{Since: ownSince})

			Expect(err).NotTo(HaveOccurred())
			Expect(ownTexts(res)).To(Equal([]string{"моё"}))
			Expect(res.Incomplete).To(ConsistOf(ContainSubstring("threads")))
		})
	})

	Context("когда список тредов упёрся в лимит", func() {
		It("сообщает, что треды просмотрены не все", func(ctx SpecContext) {
			d.expectSocket()
			d.expectChatList(activeChat(teamID, "Команда", recent))
			threads := make([]map[string]any, 0, 200)
			for i := range 200 {
				threads = append(threads, thread(fmt.Sprintf("old-%d", i), teamID, longAgo))
			}
			d.expectThreadList(nil, threads...)
			d.expectPages(teamID, []express.Event{d.ownIn(teamID, "s1", recent, "моё")})
			d.expectSelfName()

			res, err := d.client().OwnMessages(ctx, express.OwnOptions{Since: ownSince})

			Expect(err).NotTo(HaveOccurred())
			Expect(res.Incomplete).To(ConsistOf(ContainSubstring("threads")))
		})
	})

	Context("когда chat — UUID, которого нет среди чатов", func() {
		It("возвращает ErrChatNotFound, ничего не читая", func(ctx SpecContext) {
			d.expectSocket()
			d.expectChatList(activeChat(teamID, "Команда", recent))

			_, err := d.client().OwnMessages(ctx, express.OwnOptions{Since: ownSince, Chat: ownThreadID})

			Expect(err).To(MatchError(express.ErrChatNotFound))
		})
	})

	Context("когда в чате слишком много событий за период", func() {
		It("останавливается на десяти страницах и называет чат неполным", func(ctx SpecContext) {
			d.expectSocket()
			d.expectChatList(activeChat(teamID, "Команда", recent))
			d.expectThreadList(nil)
			pages := make([][]express.Event, 0, 10)
			for i := range 10 {
				pages = append(pages, filler(fmt.Sprintf("p%d-", i), 200))
			}
			d.expectPages(teamID, pages...)

			res, err := d.client().OwnMessages(ctx, express.OwnOptions{Since: ownSince})

			Expect(err).NotTo(HaveOccurred())
			Expect(res.Messages).To(BeEmpty())
			Expect(res.Incomplete).To(ConsistOf(And(ContainSubstring("Команда"), ContainSubstring("2000 events"))))
		})
	})

	Context("когда сокет не открылся", func() {
		It("возвращает ошибку подключения", func(ctx SpecContext) {
			d.dialer.EXPECT().Dial(gomock.Any()).Return(nil, errors.New("no route"))

			_, err := d.client().OwnMessages(ctx, express.OwnOptions{Since: ownSince})

			Expect(err).To(MatchError(ContainSubstring("no route")))
		})
	})
})
