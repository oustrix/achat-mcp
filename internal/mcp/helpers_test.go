package mcp_test

import (
	"context"
	"encoding/json"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/mock/gomock"

	"github.com/oustrix/achat-mcp/internal/mcp"
	"github.com/oustrix/achat-mcp/internal/mcp/mocks"
)

const (
	teamID   = "77777777-7777-4777-8777-777777777777"
	opsID    = "88888888-8888-4888-8888-888888888888"
	threadID = "99999999-9999-4999-8999-999999999999"
	selfHUID = "44444444-4444-4444-8444-444444444444"
)

// zone отличается от местной зоны машины, чтобы тест ловил её подмену.
var zone = time.FixedZone("UTC+5", 5*60*60)

// now — текущее время сервера в тестах.
var now = time.Date(2026, 12, 14, 12, 0, 0, 0, zone)

type deps struct {
	reader *mocks.MockReader
	auth   *mocks.MockAuth
	// timeouts, если заданы, ограничивают вызовы инструментов.
	callTimeout, ownTimeout time.Duration
}

func newDeps() deps {
	ctrl := gomock.NewController(GinkgoT())

	return deps{reader: mocks.NewMockReader(ctrl), auth: mocks.NewMockAuth(ctrl)}
}

// readers отдаёт мок читателя на каждый вызов.
func (d deps) readers() mcp.Builder {
	return mcp.BuilderFunc(func(context.Context) (mcp.Reader, error) { return d.reader, nil })
}

// connect запускает сервер и подключает к нему клиента в памяти.
func (d deps) connect(ctx context.Context) *sdk.ClientSession {
	GinkgoHelper()

	return d.connectWith(ctx, d.readers())
}

// connectWith — то же со своим источником читателя.
func (d deps) connectWith(ctx context.Context, readers mcp.Builder) *sdk.ClientSession {
	GinkgoHelper()

	server := mcp.NewServer(mcp.Options{
		Readers: readers, Auth: d.auth, Location: zone, Now: func() time.Time { return now },
		CallTimeout: d.callTimeout, OwnCallTimeout: d.ownTimeout,
	})
	serverT, clientT := sdk.NewInMemoryTransports()

	ss, err := server.Connect(ctx, serverT, nil)
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(ss.Close)

	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil)
	cs, err := client.Connect(ctx, clientT, nil)
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(cs.Close)

	return cs
}

// call вызывает инструмент и возвращает результат вызова.
func (d deps) call(ctx context.Context, name string, args map[string]any) *sdk.CallToolResult {
	GinkgoHelper()

	return d.callWith(ctx, d.readers(), name, args)
}

// callWith вызывает инструмент на сервере со своим источником читателя.
func (d deps) callWith(ctx context.Context, readers mcp.Builder, name string, args map[string]any) *sdk.CallToolResult {
	GinkgoHelper()

	res, err := d.connectWith(ctx, readers).CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
	Expect(err).NotTo(HaveOccurred())

	return res
}

// output раскладывает структурированный ответ успешного вызова в out.
func output(res *sdk.CallToolResult, out any) {
	GinkgoHelper()

	Expect(res.IsError).To(BeFalse(), "ошибка инструмента: %s", errorText(res))

	raw, err := json.Marshal(res.StructuredContent)
	Expect(err).NotTo(HaveOccurred())
	Expect(json.Unmarshal(raw, out)).To(Succeed())
}

// errorText — текст ошибки, которую видит модель.
func errorText(res *sdk.CallToolResult) string {
	for _, c := range res.Content {
		if t, ok := c.(*sdk.TextContent); ok {
			return t.Text
		}
	}

	return ""
}
