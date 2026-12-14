package crypto_test

import (
	"crypto/ed25519"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"golang.org/x/crypto/nacl/box"

	"github.com/oustrix/achat-mcp/internal/crypto"
)

var _ = Describe("OpenBox", func() {
	var sender, recipient keyPair

	BeforeEach(func() {
		sender = newKeyPair()
		recipient = newKeyPair()
	})

	It("открывает ключ сообщения, запечатанный отправителем для нас", func() {
		msgKey := randomBytes(keyLen)
		sealed := boxWire(msgKey, recipient.pub, sender.priv)

		got, err := crypto.OpenBox(sealed, sender.pub, recipient.priv)

		Expect(err).NotTo(HaveOccurred())
		Expect(got).To(Equal(msgKey))
	})

	Context("когда приватный ключ чужой", func() {
		It("возвращает ErrDecrypt", func() {
			sealed := boxWire(randomBytes(keyLen), recipient.pub, sender.priv)

			_, err := crypto.OpenBox(sealed, sender.pub, newKeyPair().priv)

			Expect(err).To(MatchError(crypto.ErrDecrypt))
		})
	})

	Context("когда шифротекст повреждён", func() {
		It("возвращает ErrDecrypt", func() {
			sealed := boxWire(randomBytes(keyLen), recipient.pub, sender.priv)
			sealed[len(sealed)-1] ^= 0xff

			_, err := crypto.OpenBox(sealed, sender.pub, recipient.priv)

			Expect(err).To(MatchError(crypto.ErrDecrypt))
		})
	})

	Context("когда данных меньше, чем nonce и тег", func() {
		It("возвращает ErrMalformed", func() {
			_, err := crypto.OpenBox(make([]byte, nonceLen+box.Overhead-1), sender.pub, recipient.priv)

			Expect(err).To(MatchError(crypto.ErrMalformed))
		})
	})
})

var _ = Describe("SealBox", func() {
	It("запечатывает так, что получатель открывает стандартным nacl.box", func() {
		our := newKeyPair()
		server := newKeyPair()
		token := []byte("rts-access-token")

		sealed, err := crypto.SealBox(token, server.pub, our.priv)
		Expect(err).NotTo(HaveOccurred())

		var nonce [nonceLen]byte
		copy(nonce[:], sealed[:nonceLen])
		got, ok := box.Open(nil, sealed[nonceLen:], &nonce, our.pub, server.priv)
		Expect(ok).To(BeTrue())
		Expect(got).To(Equal(token))
	})

	It("использует новый nonce при каждом вызове", func() {
		our := newKeyPair()
		server := newKeyPair()

		first, err := crypto.SealBox([]byte("t"), server.pub, our.priv)
		Expect(err).NotTo(HaveOccurred())
		second, err := crypto.SealBox([]byte("t"), server.pub, our.priv)
		Expect(err).NotTo(HaveOccurred())

		Expect(first[:nonceLen]).NotTo(Equal(second[:nonceLen]))
	})
})

var _ = Describe("OpenSecretBox", func() {
	It("открывает registration_data ключом из QR", func() {
		key := randomKey()
		data := []byte(`{"cts_pub_key_id":"k1"}`)

		got, err := crypto.OpenSecretBox(secretboxWire(data, key), key)

		Expect(err).NotTo(HaveOccurred())
		Expect(got).To(Equal(data))
	})

	Context("когда ключ неверный", func() {
		It("возвращает ErrDecrypt", func() {
			sealed := secretboxWire([]byte("x"), randomKey())

			_, err := crypto.OpenSecretBox(sealed, randomKey())

			Expect(err).To(MatchError(crypto.ErrDecrypt))
		})
	})

	Context("когда данных меньше, чем nonce", func() {
		It("возвращает ErrMalformed", func() {
			_, err := crypto.OpenSecretBox(make([]byte, nonceLen-1), randomKey())

			Expect(err).To(MatchError(crypto.ErrMalformed))
		})
	})
})

var _ = Describe("OpenPayload", func() {
	const (
		groupChatID = "a1b2c3d4-0000-0000-0000-000000000001"
		syncID      = "e5f6a7b8-0000-0000-0000-000000000002"
	)

	var (
		key       []byte
		plaintext []byte
	)

	BeforeEach(func() {
		key = randomBytes(keyLen)
		plaintext = []byte(`{"type":"text","body":"привет"}`)
	})

	It("расшифровывает тело с AAD «group_chat_id:sync_id»", func() {
		sealed := payloadWire(plaintext, key, groupChatID+":"+syncID)

		got, err := crypto.OpenPayload(sealed, key, groupChatID, syncID)

		Expect(err).NotTo(HaveOccurred())
		Expect(got).To(Equal(plaintext))
	})

	Context("когда тело зашифровано без AAD", func() {
		It("возвращает ErrDecrypt", func() {
			sealed := payloadWire(plaintext, key, "")

			_, err := crypto.OpenPayload(sealed, key, groupChatID, syncID)

			Expect(err).To(MatchError(crypto.ErrDecrypt))
		})
	})

	Context("когда sync_id не совпадает с AAD отправителя", func() {
		It("возвращает ErrDecrypt", func() {
			sealed := payloadWire(plaintext, key, groupChatID+":"+syncID)

			_, err := crypto.OpenPayload(sealed, key, groupChatID, "other-sync-id")

			Expect(err).To(MatchError(crypto.ErrDecrypt))
		})
	})

	Context("когда ключ не 32 байта", func() {
		It("возвращает ErrMalformed", func() {
			sealed := payloadWire(plaintext, key, groupChatID+":"+syncID)

			_, err := crypto.OpenPayload(sealed, key[:16], groupChatID, syncID)

			Expect(err).To(MatchError(crypto.ErrMalformed))
		})
	})

	Context("когда данных меньше, чем nonce и тег", func() {
		It("возвращает ErrMalformed", func() {
			_, err := crypto.OpenPayload(make([]byte, nonceLen+15), key, groupChatID, syncID)

			Expect(err).To(MatchError(crypto.ErrMalformed))
		})
	})
})

var _ = Describe("Sign", func() {
	It("подписывает Ed25519 по 32-байтному seed", func() {
		seed := randomBytes(ed25519.SeedSize)
		msg := []byte("(request-target): post /api/v1/x\n(created): 1700000000")

		sig, err := crypto.Sign(seed, msg)

		Expect(err).NotTo(HaveOccurred())
		pub := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
		Expect(ed25519.Verify(pub, msg, sig)).To(BeTrue())
	})

	Context("когда seed не 32 байта", func() {
		It("возвращает ErrMalformed", func() {
			_, err := crypto.Sign(randomBytes(64), []byte("m"))

			Expect(err).To(MatchError(crypto.ErrMalformed))
		})
	})
})
