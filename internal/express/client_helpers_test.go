package express_test

import (
	"context"
	"encoding/json"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/mock/gomock"

	"github.com/oustrix/achat-mcp/internal/express"
	"github.com/oustrix/achat-mcp/internal/express/mocks"
)

// Неэкспортированные пути API дублируем в тесте.
const (
	profilesPath = "/api/v1/phonebook/cts_profiles/query"
	kdcKeysPath  = "/api/v1/kdc/keys/?ids="
)

const (
	selfHUID    = "44444444-4444-4444-8444-444444444444"
	otherHUID   = "55555555-5555-4555-8555-555555555555"
	dmChatID    = "66666666-6666-4666-8666-666666666666"
	teamID      = "77777777-7777-4777-8777-777777777777"
	opsID       = "88888888-8888-4888-8888-888888888888"
	otherChatID = "99999999-9999-4999-8999-999999999999"
	notesID     = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
)

var msk = time.FixedZone("MSK", 3*60*60)

type clientDeps struct {
	ctrl   *gomock.Controller
	dialer *mocks.MockDialer
	socket *mocks.MockSocket
	api    *mocks.MockAPI
	f      eventFactory
}

func newClientDeps() clientDeps {
	GinkgoHelper()

	ctrl := gomock.NewController(GinkgoT())

	return clientDeps{
		ctrl:   ctrl,
		dialer: mocks.NewMockDialer(ctrl),
		socket: mocks.NewMockSocket(ctrl),
		api:    mocks.NewMockAPI(ctrl),
		f:      newEventFactory(),
	}
}

func (d clientDeps) client() *express.Client {
	return &express.Client{
		Dialer:    d.dialer,
		API:       d.api,
		Keys:      d.f.keys(),
		CTSPublic: d.f.ours.pub[:],
		SelfHUID:  selfHUID,
		Location:  msk,
	}
}

// fill возвращает DoAndReturn-функцию, которая кладёт v в out как ответ API.
func fillGet(v any) func(context.Context, string, any) error {
	return func(_ context.Context, _ string, out any) error {
		return json.Unmarshal(mustJSON(v), out)
	}
}

func fillPost(v any) func(context.Context, string, any, any) error {
	return func(_ context.Context, _ string, _, out any) error {
		return json.Unmarshal(mustJSON(v), out)
	}
}

func mustJSON(v any) json.RawMessage {
	GinkgoHelper()

	raw, err := json.Marshal(v)
	Expect(err).NotTo(HaveOccurred())

	return raw
}

// payloadOf — payload запроса в сокет как JSON, для MatchJSON.
func payloadOf(v any) string {
	return string(mustJSON(v))
}

// jsonEq сравнивает аргумент с want по JSON-представлению.
func jsonEq(want any) gomock.Matcher {
	return gomock.Cond(func(got any) bool { return payloadOf(got) == payloadOf(want) })
}

// expectSocket ждёт одного подключения и его закрытия.
func (d clientDeps) expectSocket() {
	d.dialer.EXPECT().Dial(gomock.Any()).Return(d.socket, nil)
	d.socket.EXPECT().Close().Return(nil)
}

func (d clientDeps) expectChatList(chats ...map[string]any) {
	d.socket.EXPECT().
		Request(gomock.Any(), "system", "chat_list", gomock.Any()).
		Return(mustJSON(map[string]any{"chat_list": chats}), nil)
}

func (d clientDeps) expectProfiles(huids []string, names map[string]string) {
	profiles := []map[string]any{}
	for huid, name := range names {
		profiles = append(profiles, map[string]any{"user_huid": huid, "name": name})
	}

	d.api.EXPECT().
		Post(gomock.Any(), profilesPath, jsonEq(map[string]any{"huids": huids}), gomock.Any()).
		DoAndReturn(fillPost([]map[string]any{{"cts_profiles": profiles}}))
}

func chat(id, name, kind string, members ...string) map[string]any {
	return map[string]any{
		"group_chat_id": id,
		"name":          name,
		"chat_type":     kind,
		"members_count": len(members),
		"member_huids":  members,
	}
}
