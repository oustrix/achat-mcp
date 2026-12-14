package express_test

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/nacl/box"

	"github.com/oustrix/achat-mcp/internal/express"
)

const (
	testChatID   = "11111111-1111-4111-8111-111111111111"
	ourCTSKeyID  = "cts-key-ours"
	senderKeyID  = "cts-key-sender"
	senderHUID   = "22222222-2222-4222-8222-222222222222"
	mentionedHID = "33333333-3333-4333-8333-333333333333"
)

type boxKeys struct {
	pub, priv *[32]byte
}

func newBoxKeys() boxKeys {
	GinkgoHelper()

	pub, priv, err := box.GenerateKey(rand.Reader)
	Expect(err).NotTo(HaveOccurred())

	return boxKeys{pub: pub, priv: priv}
}

// eventFactory шифрует события так, как это делает клиент отправителя.
type eventFactory struct {
	ours   boxKeys
	sender boxKeys
}

func newEventFactory() eventFactory {
	GinkgoHelper()

	return eventFactory{ours: newBoxKeys(), sender: newBoxKeys()}
}

func (f eventFactory) keys() express.Keys {
	return express.Keys{CTSKeyID: ourCTSKeyID, CTSPrivate: f.ours.priv}
}

// event собирает message_new с payload, зашифрованным для нашего cts-ключа.
func (f eventFactory) event(syncID string, payload map[string]any) express.Event {
	GinkgoHelper()

	return f.eventIn(testChatID, syncID, payload)
}

// eventIn — то же для события из чата (или треда) chatID.
func (f eventFactory) eventIn(chatID, syncID string, payload map[string]any) express.Event {
	GinkgoHelper()

	msgKey := make([]byte, 32)
	_, err := rand.Read(msgKey)
	Expect(err).NotTo(HaveOccurred())

	var nonce [24]byte
	_, err = rand.Read(nonce[:])
	Expect(err).NotTo(HaveOccurred())

	sealedKey := box.Seal(nonce[:], msgKey, &nonce, f.ours.pub, f.sender.priv)

	plain, err := json.Marshal(payload)
	Expect(err).NotTo(HaveOccurred())

	aead, err := chacha20poly1305.NewX(msgKey)
	Expect(err).NotTo(HaveOccurred())

	bodyNonce := make([]byte, chacha20poly1305.NonceSizeX)
	_, err = rand.Read(bodyNonce)
	Expect(err).NotTo(HaveOccurred())

	sealedBody := aead.Seal(bodyNonce, bodyNonce, plain, []byte(chatID+":"+syncID))

	return express.Event{
		SyncID:      syncID,
		EventType:   "message_new",
		GroupChatID: chatID,
		Sender:      senderHUID,
		SenderKeyID: senderKeyID,
		InsertedAt:  "2026-12-14T09:00:00.000000Z",
		Payload:     base64.StdEncoding.EncodeToString(sealedBody),
		Key: &express.EventKey{
			Algo:  "xsalsa20",
			Key:   base64.StdEncoding.EncodeToString(sealedKey),
			KeyID: ourCTSKeyID,
		},
	}
}

func textPayload(body string) map[string]any {
	return map[string]any{"type": "text", "body": body}
}
