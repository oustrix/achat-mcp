package express_test

import (
	"encoding/base64"
	"errors"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/mock/gomock"

	"github.com/oustrix/achat-mcp/internal/express"
)

func historyPayload(chatID string, limit int, before string) map[string]any {
	p := map[string]any{
		"direction":               "backward",
		"group_chat_id":           chatID,
		"limit":                   limit,
		"skip_non_affecting_rc":   true,
		"skip_to_sync_id_event":   true,
		"last_ignore_messages_at": nil,
	}
	if before != "" {
		p["sync_id"] = before
	}

	return p
}

// expectHistory ждёт подписку на чат и events_history; events — от новых к старым.
func (d clientDeps) expectHistory(chatID string, limit int, before string, events ...express.Event) {
	gomock.InOrder(d.expectSubscribe(chatID), d.expectPage(chatID, limit, before, events))
}

func (d clientDeps) expectSubscribe(chatID string) *gomock.Call {
	return d.socket.EXPECT().
		Request(gomock.Any(), "groupchat:"+chatID, "subscribe_to_chat_activities", jsonEq(map[string]any{"group_chat_id": chatID})).
		Return(mustJSON(map[string]any{}), nil)
}

func (d clientDeps) expectPage(chatID string, limit int, before string, events []express.Event) *gomock.Call {
	return d.expectRawPage(chatID, limit, before, events)
}

// expectRawPage — то же, но события заданы как есть, в форме сервера.
func (d clientDeps) expectRawPage(chatID string, limit int, before string, events any) *gomock.Call {
	return d.socket.EXPECT().
		Request(gomock.Any(), "groupchat:"+chatID, "events_history", jsonEq(historyPayload(chatID, limit, before))).
		Return(mustJSON(map[string]any{"history": events}), nil)
}

func (d clientDeps) expectSenderKey() {
	d.api.EXPECT().
		Get(gomock.Any(), kdcKeysPath+senderKeyID, gomock.Any()).
		DoAndReturn(fillGet([]map[string]any{{
			"id": senderKeyID, "body": base64.StdEncoding.EncodeToString(d.f.sender.pub[:]), "user_huid": senderHUID,
		}}))
}

func (d clientDeps) expectSenderName() {
	d.expectProfiles([]string{senderHUID}, map[string]string{senderHUID: "Петров Пётр"})
}

// ownEvent — сообщение с другого нашего устройства: тот же общий cts-ключ.
func (d clientDeps) ownEvent(syncID, insertedAt, body string) express.Event {
	GinkgoHelper()

	return d.ownIn(testChatID, syncID, insertedAt, body)
}

func (d clientDeps) textEvent(syncID, insertedAt, body string) express.Event {
	GinkgoHelper()

	ev := d.f.event(syncID, textPayload(body))
	ev.InsertedAt = insertedAt

	return ev
}

func serviceEvent(syncID, insertedAt string) express.Event {
	return express.Event{SyncID: syncID, EventType: "added_to_chat", GroupChatID: testChatID, InsertedAt: insertedAt}
}

func messageTexts(page express.Page) []string {
	out := []string{}
	for _, m := range page.Messages {
		out = append(out, m.Message)
	}

	return out
}

var _ = Describe("Client.Messages", func() {
	var d clientDeps

	BeforeEach(func() {
		d = newClientDeps()
		d.expectSocket()
	})

	It("расшифровывает сообщения и отдаёт их по порядку с именами отправителей", func(ctx SpecContext) {
		d.expectHistory(testChatID, 20, "",
			d.textEvent("s2", "2026-12-14T09:05:00Z", "второе"),
			d.textEvent("s1", "2026-12-14T09:00:00Z", "первое"),
		)
		d.expectSenderKey()
		d.expectSenderName()

		page, err := d.client().Messages(ctx, testChatID, express.MessagesOptions{})

		Expect(err).NotTo(HaveOccurred())
		Expect(messageTexts(page)).To(Equal([]string{"первое", "второе"}))
		Expect(page.Messages[0].Sender).To(Equal("Петров Пётр"))
		Expect(page.Messages[0].SenderHUID).To(Equal(senderHUID))
		Expect(page.Messages[0].SyncID).To(Equal("s1"))
		Expect(page.Count).To(Equal(2))
	})

	Context("когда сервер отказал в подписке на чат", func() {
		It("всё равно читает историю", func(ctx SpecContext) {
			topic := "groupchat:" + testChatID
			gomock.InOrder(
				d.socket.EXPECT().
					Request(gomock.Any(), topic, "subscribe_to_chat_activities", gomock.Any()).
					Return(nil, errors.New(`subscribe_to_chat_activities replied error: {"reason":"unmatched topic"}`)),
				d.socket.EXPECT().
					Request(gomock.Any(), topic, "events_history", jsonEq(historyPayload(testChatID, 20, ""))).
					Return(mustJSON(map[string]any{"history": []express.Event{
						d.textEvent("s1", "2026-12-14T09:00:00Z", "первое"),
					}}), nil),
			)
			d.expectSenderKey()
			d.expectSenderName()

			page, err := d.client().Messages(ctx, testChatID, express.MessagesOptions{})

			Expect(err).NotTo(HaveOccurred())
			Expect(messageTexts(page)).To(Equal([]string{"первое"}))
		})
	})

	Context("когда у события payload — объект, а не шифротекст", func() {
		It("пропускает служебное событие и читает остальные", func(ctx SpecContext) {
			gomock.InOrder(d.expectSubscribe(testChatID), d.expectRawPage(testChatID, 20, "", []any{
				map[string]any{
					"sync_id": "s2", "event_type": "added_to_chat", "group_chat_id": testChatID,
					"inserted_at": "2026-12-14T09:05:00Z", "payload": map[string]any{"members": []string{senderHUID}},
				},
				d.textEvent("s1", "2026-12-14T09:00:00Z", "первое"),
			}))
			d.expectSenderKey()
			d.expectSenderName()

			page, err := d.client().Messages(ctx, testChatID, express.MessagesOptions{})

			Expect(err).NotTo(HaveOccurred())
			Expect(messageTexts(page)).To(Equal([]string{"первое"}))
		})

		It("показывает незашифрованное сообщение как есть", func(ctx SpecContext) {
			gomock.InOrder(d.expectSubscribe(testChatID), d.expectRawPage(testChatID, 20, "", []any{
				map[string]any{
					"sync_id": "s1", "event_type": "message_new", "group_chat_id": testChatID,
					"sender": senderHUID, "inserted_at": "2026-12-14T09:00:00Z",
					"payload": map[string]any{"type": "text", "body": "сборка упала"},
				},
			}))
			d.expectSenderName()

			page, err := d.client().Messages(ctx, testChatID, express.MessagesOptions{})

			Expect(err).NotTo(HaveOccurred())
			Expect(messageTexts(page)).To(Equal([]string{"сборка упала"}))
			Expect(page.Messages[0].Sender).To(Equal("Петров Пётр"))
		})
	})

	It("ставит время в UTC и местное время", func(ctx SpecContext) {
		d.expectHistory(testChatID, 20, "", d.textEvent("s1", "2026-12-14T09:00:00.123456Z", "x"))
		d.expectSenderKey()
		d.expectSenderName()

		page, err := d.client().Messages(ctx, testChatID, express.MessagesOptions{})

		Expect(err).NotTo(HaveOccurred())
		Expect(page.Messages[0].Time).To(Equal("2026-12-14T09:00:00Z"))
		Expect(page.Messages[0].LocalTime).To(Equal("2026-12-14 12:00:00"))
	})

	It("расшифровывает свои сообщения своим cts-ключом без запроса в KDC", func(ctx SpecContext) {
		d.expectHistory(testChatID, 20, "", d.ownEvent("s1", "2026-12-14T09:00:00Z", "моё"))
		d.expectProfiles([]string{selfHUID}, map[string]string{selfHUID: "Я Сам"})

		page, err := d.client().Messages(ctx, testChatID, express.MessagesOptions{})

		Expect(err).NotTo(HaveOccurred())
		Expect(page.Messages[0].Message).To(Equal("моё"))
		Expect(page.Messages[0].Own).To(BeTrue())
	})

	It("показывает упоминания как @Имя", func(ctx SpecContext) {
		ev := d.f.event("s1", map[string]any{
			"type": "text",
			"body": "@{mention:m-1} глянь",
			"mentions": []map[string]any{{
				"mention_type": "user", "mention_id": "m-1",
				"mention_data": map[string]any{"user_huid": mentionedHID},
			}},
		})
		d.expectHistory(testChatID, 20, "", ev)
		d.expectSenderKey()
		d.expectProfiles([]string{senderHUID, mentionedHID},
			map[string]string{senderHUID: "Петров Пётр", mentionedHID: "Сидорова Анна"})

		page, err := d.client().Messages(ctx, testChatID, express.MessagesOptions{})

		Expect(err).NotTo(HaveOccurred())
		Expect(page.Messages[0].Message).To(Equal("@Сидорова Анна глянь"))
		Expect(page.Messages[0].Mentions).To(Equal([]string{mentionedHID}))
	})

	It("пропускает служебные события, но учитывает их в лимите", func(ctx SpecContext) {
		d.expectHistory(testChatID, 2, "",
			d.textEvent("s2", "2026-12-14T09:05:00Z", "текст"),
			serviceEvent("s1", "2026-12-14T09:00:00Z"),
		)
		d.expectSenderKey()
		d.expectSenderName()

		page, err := d.client().Messages(ctx, testChatID, express.MessagesOptions{Limit: 2})

		Expect(err).NotTo(HaveOccurred())
		Expect(messageTexts(page)).To(Equal([]string{"текст"}))
		Expect(page.HasMore).To(BeTrue())
	})

	It("читает назад от before_message_id, не включая сам курсор", func(ctx SpecContext) {
		d.expectHistory(testChatID, 20, "s3",
			d.textEvent("s3", "2026-12-14T09:10:00Z", "курсор"),
			d.textEvent("s2", "2026-12-14T09:05:00Z", "раньше"),
		)
		d.expectSenderKey()
		d.expectSenderName()

		page, err := d.client().Messages(ctx, testChatID, express.MessagesOptions{BeforeID: "s3"})

		Expect(err).NotTo(HaveOccurred())
		Expect(messageTexts(page)).To(Equal([]string{"раньше"}))
	})

	It("с since читает окно в 200 событий и отбрасывает более старые", func(ctx SpecContext) {
		d.expectHistory(testChatID, 200, "",
			d.textEvent("s2", "2026-12-14T09:05:00Z", "новое"),
			d.textEvent("s1", "2026-12-13T09:00:00Z", "старое"),
		)
		d.expectSenderKey()
		d.expectSenderName()

		since := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
		page, err := d.client().Messages(ctx, testChatID, express.MessagesOptions{Since: since})

		Expect(err).NotTo(HaveOccurred())
		Expect(messageTexts(page)).To(Equal([]string{"новое"}))
		Expect(page.HasMore).To(BeFalse())
	})

	It("не прерывается на сообщении, которое не расшифровать", func(ctx SpecContext) {
		broken := d.textEvent("s1", "2026-12-14T09:00:00Z", "x")
		broken.Key.KeyID = "someone-else"
		d.expectHistory(testChatID, 20, "", broken)
		d.api.EXPECT().Get(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(fillGet([]any{})).AnyTimes()
		d.expectSenderName()

		page, err := d.client().Messages(ctx, testChatID, express.MessagesOptions{})

		Expect(err).NotTo(HaveOccurred())
		Expect(page.Messages[0].Message).To(HavePrefix("[decrypt failed:"))
	})

	It("добавляет число ответов к сообщению, с которого начат тред", func(ctx SpecContext) {
		ev := d.textEvent("s1", "2026-12-14T09:00:00Z", "обсудим?")
		ev.Meta.ThreadStarted = true
		d.expectHistory(testChatID, 20, "", ev)
		d.expectThreadList(testChatID, map[string]any{"thread_id": "s1", "counter": 3})
		d.expectSenderKey()
		d.expectSenderName()

		page, err := d.client().Messages(ctx, testChatID, express.MessagesOptions{})

		Expect(err).NotTo(HaveOccurred())
		Expect(page.Messages[0].ThreadStarted).To(BeTrue())
		Expect(page.Messages[0].ThreadReplies).To(HaveValue(Equal(3)))
	})

	It("переносит цитату ответа с именем автора", func(ctx SpecContext) {
		ev := d.f.event("s2", map[string]any{
			"type": "text", "body": "да",
			"reply": map[string]any{"sync_id": "s1", "payload": map[string]any{"from": mentionedHID, "body": "вопрос?"}},
		})
		d.expectHistory(testChatID, 20, "", ev)
		d.expectSenderKey()
		d.expectProfiles([]string{senderHUID, mentionedHID},
			map[string]string{senderHUID: "Петров Пётр", mentionedHID: "Сидорова Анна"})

		page, err := d.client().Messages(ctx, testChatID, express.MessagesOptions{})

		Expect(err).NotTo(HaveOccurred())
		Expect(page.Messages[0].ReplyTo).To(Equal(&express.ItemReply{
			MessageID: "s1", Sender: "Сидорова Анна", SenderHUID: mentionedHID, Text: "вопрос?",
		}))
	})
})

var _ = Describe("Client.Messages, цитата с упоминанием", func() {
	It("показывает в цитате имя, если исходное сообщение есть на странице", func(ctx SpecContext) {
		d := newClientDeps()
		d.expectSocket()
		question := d.f.event("s1", map[string]any{
			"type": "text", "body": "@{mention:m-1} глянь",
			"mentions": []map[string]any{{
				"mention_type": "user", "mention_id": "m-1",
				"mention_data": map[string]any{"user_huid": mentionedHID},
			}},
		})
		question.InsertedAt = "2026-12-14T09:00:00Z"
		answer := d.f.event("s2", map[string]any{
			"type": "text", "body": "ок",
			"reply": map[string]any{"sync_id": "s1", "payload": map[string]any{"from": senderHUID, "body": "@{mention:m-1} глянь"}},
		})
		answer.InsertedAt = "2026-12-14T09:05:00Z"
		d.expectHistory(testChatID, 20, "", answer, question)
		d.expectSenderKey()
		d.expectProfiles([]string{senderHUID, mentionedHID},
			map[string]string{senderHUID: "Петров Пётр", mentionedHID: "Сидорова Анна"})

		page, err := d.client().Messages(ctx, testChatID, express.MessagesOptions{})

		Expect(err).NotTo(HaveOccurred())
		Expect(page.Messages[1].ReplyTo.Text).To(Equal("@Сидорова Анна глянь"))
	})
})

var _ = Describe("Client.Thread", func() {
	var d clientDeps

	BeforeEach(func() {
		d = newClientDeps()
		d.expectSocket()
	})

	It("читает тред как чат по thread_id с окном в 50 событий", func(ctx SpecContext) {
		d.expectHistory(testChatID, 50, "", d.textEvent("t1", "2026-12-14T09:00:00Z", "ответ в треде"))
		d.expectSenderKey()
		d.expectSenderName()

		page, err := d.client().Thread(ctx, testChatID, 0)

		Expect(err).NotTo(HaveOccurred())
		Expect(messageTexts(page)).To(Equal([]string{"ответ в треде"}))
	})

	Context("когда у треда нет событий", func() {
		It("возвращает ErrThreadNotFound", func(ctx SpecContext) {
			d.expectHistory(testChatID, 50, "")

			_, err := d.client().Thread(ctx, testChatID, 0)

			Expect(err).To(MatchError(express.ErrThreadNotFound))
		})
	})
})
