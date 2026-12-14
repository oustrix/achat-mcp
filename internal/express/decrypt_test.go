package express_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/oustrix/achat-mcp/internal/crypto"
	"github.com/oustrix/achat-mcp/internal/express"
)

var _ = Describe("DecryptEvent", func() {
	var f eventFactory

	BeforeEach(func() {
		f = newEventFactory()
	})

	It("расшифровывает текст сообщения", func() {
		ev := f.event("sync-1", textPayload("привет"))

		msg, err := express.DecryptEvent(ev, f.keys(), f.sender.pub[:])

		Expect(err).NotTo(HaveOccurred())
		Expect(msg.Body).To(Equal("привет"))
		Expect(msg.Type).To(Equal("text"))
	})

	It("переносит идентификаторы, отправителя и время события", func() {
		ev := f.event("sync-1", textPayload("x"))

		msg, err := express.DecryptEvent(ev, f.keys(), f.sender.pub[:])

		Expect(err).NotTo(HaveOccurred())
		Expect(msg.SyncID).To(Equal("sync-1"))
		Expect(msg.ChatID).To(Equal(testChatID))
		Expect(msg.Sender).To(Equal(senderHUID))
		Expect(msg.InsertedAt).To(Equal("2026-12-14T09:00:00.000000Z"))
	})

	It("переписывает токены упоминаний в huid и перечисляет упомянутых", func() {
		ev := f.event("sync-1", map[string]any{
			"type": "text",
			"body": "@{mention:m-1} глянь",
			"mentions": []map[string]any{{
				"mention_type": "user",
				"mention_id":   "m-1",
				"mention_data": map[string]any{"user_huid": mentionedHID, "name": "Имя"},
			}},
		})

		msg, err := express.DecryptEvent(ev, f.keys(), f.sender.pub[:])

		Expect(err).NotTo(HaveOccurred())
		Expect(msg.Body).To(Equal("@{mention:" + mentionedHID + "} глянь"))
		Expect(msg.Mentions).To(Equal([]string{mentionedHID}))
	})

	It("переписывает упоминание @all в служебный huid", func() {
		ev := f.event("sync-1", map[string]any{
			"type":     "text",
			"body":     "@{mention:m-all} всем",
			"mentions": []map[string]any{{"mention_type": "all", "mention_id": "m-all"}},
		})

		msg, err := express.DecryptEvent(ev, f.keys(), f.sender.pub[:])

		Expect(err).NotTo(HaveOccurred())
		Expect(msg.Mentions).To(Equal([]string{express.AllMentionHUID}))
	})

	It("достаёт цитату ответа", func() {
		ev := f.event("sync-2", map[string]any{
			"type": "text",
			"body": "да",
			"reply": map[string]any{
				"sync_id": "sync-1",
				"payload": map[string]any{"from": mentionedHID, "body": "вопрос?"},
			},
		})

		msg, err := express.DecryptEvent(ev, f.keys(), f.sender.pub[:])

		Expect(err).NotTo(HaveOccurred())
		Expect(msg.Reply).To(Equal(&express.Reply{SyncID: "sync-1", Sender: mentionedHID, Body: "вопрос?"}))
	})

	It("описывает вложение именем, типом и размером", func() {
		ev := f.event("sync-1", map[string]any{
			"type": "file",
			"body": "",
			"payload": map[string]any{
				"file_name":      "report.pdf",
				"file_mime_type": "application/pdf",
				"file_size":      1024,
			},
		})

		msg, err := express.DecryptEvent(ev, f.keys(), f.sender.pub[:])

		Expect(err).NotTo(HaveOccurred())
		Expect(msg.Attachment).To(Equal(&express.Attachment{FileName: "report.pdf", MimeType: "application/pdf", Size: 1024}))
	})

	It("берёт начало треда и реакции из meta события", func() {
		ev := f.event("sync-1", textPayload("x"))
		ev.Meta.ThreadStarted = true
		ev.Meta.Activities.ReactionCounters = "✅:2"

		msg, err := express.DecryptEvent(ev, f.keys(), f.sender.pub[:])

		Expect(err).NotTo(HaveOccurred())
		Expect(msg.ThreadStarted).To(BeTrue())
		Expect(msg.Reactions).To(Equal("✅:2"))
	})

	It("переносит время правки", func() {
		ev := f.event("sync-1", textPayload("x"))
		edited := "2026-12-14T10:00:00Z"
		ev.EditedAt = &edited

		msg, err := express.DecryptEvent(ev, f.keys(), f.sender.pub[:])

		Expect(err).NotTo(HaveOccurred())
		Expect(msg.EditedAt).To(Equal(edited))
	})

	Context("когда ключ сообщения адресован другому key_id", func() {
		It("возвращает ErrKeyNotForUs", func() {
			ev := f.event("sync-1", textPayload("x"))
			ev.Key.KeyID = "someone-else"

			_, err := express.DecryptEvent(ev, f.keys(), f.sender.pub[:])

			Expect(err).To(MatchError(express.ErrKeyNotForUs))
		})
	})

	Context("когда у события нет ключа", func() {
		It("возвращает ErrNoKey", func() {
			ev := f.event("sync-1", textPayload("x"))
			ev.Key = nil

			_, err := express.DecryptEvent(ev, f.keys(), f.sender.pub[:])

			Expect(err).To(MatchError(express.ErrNoKey))
		})
	})

	Context("когда публичный ключ отправителя не тот", func() {
		It("возвращает crypto.ErrDecrypt", func() {
			ev := f.event("sync-1", textPayload("x"))

			_, err := express.DecryptEvent(ev, f.keys(), newBoxKeys().pub[:])

			Expect(err).To(MatchError(crypto.ErrDecrypt))
		})
	})

	Context("когда group_chat_id не совпадает с AAD отправителя", func() {
		It("возвращает crypto.ErrDecrypt", func() {
			ev := f.event("sync-1", textPayload("x"))
			ev.GroupChatID = "other-chat"

			_, err := express.DecryptEvent(ev, f.keys(), f.sender.pub[:])

			Expect(err).To(MatchError(crypto.ErrDecrypt))
		})
	})

	Context("когда публичный ключ отправителя не 32 байта", func() {
		It("возвращает crypto.ErrMalformed", func() {
			ev := f.event("sync-1", textPayload("x"))

			_, err := express.DecryptEvent(ev, f.keys(), []byte{1, 2, 3})

			Expect(err).To(MatchError(crypto.ErrMalformed))
		})
	})
})
