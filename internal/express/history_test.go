package express_test

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/oustrix/achat-mcp/internal/express"
)

func msgAt(syncID, insertedAt string) express.Message {
	return express.Message{SyncID: syncID, InsertedAt: insertedAt}
}

func syncIDs(msgs []express.Message) []string {
	out := []string{}
	for _, m := range msgs {
		out = append(out, m.SyncID)
	}

	return out
}

func mustTime(s string) time.Time {
	GinkgoHelper()

	t, err := time.Parse(time.RFC3339Nano, s)
	Expect(err).NotTo(HaveOccurred())

	return t
}

var _ = Describe("SliceHistory", func() {
	// Страница от сервера: от новых к старым.
	var page []express.Message

	BeforeEach(func() {
		page = []express.Message{
			msgAt("c", "2026-12-14T10:00:00Z"),
			msgAt("b", "2026-12-14T09:00:00.5Z"),
			msgAt("a", "2026-12-13T23:00:00Z"),
		}
	})

	It("отдаёт сообщения в хронологическом порядке", func() {
		got, _ := express.SliceHistory(page, express.PageInfo{}, time.Time{})

		Expect(syncIDs(got)).To(Equal([]string{"a", "b", "c"}))
	})

	It("понимает время без часового пояса как UTC", func() {
		mixed := []express.Message{msgAt("late", "2026-12-14T10:00:00"), msgAt("early", "2026-12-14T09:30:00Z")}

		got, _ := express.SliceHistory(mixed, express.PageInfo{}, time.Time{})

		Expect(syncIDs(got)).To(Equal([]string{"early", "late"}))
	})

	It("отбрасывает сообщения старше since", func() {
		got, _ := express.SliceHistory(page, express.PageInfo{}, mustTime("2026-12-14T09:00:00Z"))

		Expect(syncIDs(got)).To(Equal([]string{"b", "c"}))
	})

	It("оставляет сообщение ровно в момент since", func() {
		got, _ := express.SliceHistory(page, express.PageInfo{}, mustTime("2026-12-14T10:00:00Z"))

		Expect(syncIDs(got)).To(Equal([]string{"c"}))
	})

	Context("когда страница заполнена до лимита", func() {
		It("сообщает, что есть более старые сообщения", func() {
			_, hasMore := express.SliceHistory(page, express.PageInfo{Full: true}, time.Time{})

			Expect(hasMore).To(BeTrue())
		})

		It("не сообщает о старых, если граница since внутри страницы", func() {
			info := express.PageInfo{Full: true, Oldest: mustTime("2026-12-13T23:00:00Z")}

			_, hasMore := express.SliceHistory(page, info, mustTime("2026-12-14T09:00:00Z"))

			Expect(hasMore).To(BeFalse())
		})

		It("сообщает о старых, если since старше всей страницы", func() {
			info := express.PageInfo{Full: true, Oldest: mustTime("2026-12-13T23:00:00Z")}

			_, hasMore := express.SliceHistory(page, info, mustTime("2026-12-01T00:00:00Z"))

			Expect(hasMore).To(BeTrue())
		})
	})

	Context("когда страница неполная", func() {
		It("сообщает, что старых сообщений нет", func() {
			_, hasMore := express.SliceHistory(page, express.PageInfo{Full: false}, time.Time{})

			Expect(hasMore).To(BeFalse())
		})
	})
})

var _ = Describe("ParseSince", func() {
	var moscow *time.Location

	BeforeEach(func() {
		moscow = time.FixedZone("MSK", 3*60*60)
	})

	It("понимает дату YYYY-MM-DD как местную полночь", func() {
		got, err := express.ParseSince("2026-12-14", moscow)

		Expect(err).NotTo(HaveOccurred())
		Expect(got).To(BeTemporally("==", mustTime("2026-12-13T21:00:00Z")))
	})

	It("понимает дату-время ISO 8601 с часовым поясом", func() {
		got, err := express.ParseSince("2026-12-14T12:30:00+03:00", moscow)

		Expect(err).NotTo(HaveOccurred())
		Expect(got).To(BeTemporally("==", mustTime("2026-12-14T09:30:00Z")))
	})

	It("понимает дату-время без пояса как местное", func() {
		got, err := express.ParseSince("2026-12-14T12:30:00", moscow)

		Expect(err).NotTo(HaveOccurred())
		Expect(got).To(BeTemporally("==", mustTime("2026-12-14T09:30:00Z")))
	})

	Context("когда значение не дата", func() {
		It("возвращает ErrInvalidSince", func() {
			_, err := express.ParseSince("вчера", moscow)

			Expect(err).To(MatchError(express.ErrInvalidSince))
		})
	})
})
