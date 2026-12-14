package crypto_test

import (
	"crypto/rand"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/nacl/box"
	"golang.org/x/crypto/nacl/secretbox"
)

// Размеры из протокола eXpress (tweetnacl / libsodium).
const (
	nonceLen = 24
	keyLen   = 32
)

type keyPair struct {
	pub  *[keyLen]byte
	priv *[keyLen]byte
}

func newKeyPair() keyPair {
	GinkgoHelper()

	pub, priv, err := box.GenerateKey(rand.Reader)
	Expect(err).NotTo(HaveOccurred())

	return keyPair{pub: pub, priv: priv}
}

func randomBytes(n int) []byte {
	GinkgoHelper()

	b := make([]byte, n)
	_, err := rand.Read(b)
	Expect(err).NotTo(HaveOccurred())

	return b
}

func randomKey() *[keyLen]byte {
	GinkgoHelper()

	var k [keyLen]byte
	copy(k[:], randomBytes(keyLen))

	return &k
}

func randomNonce() *[nonceLen]byte {
	GinkgoHelper()

	var n [nonceLen]byte
	copy(n[:], randomBytes(nonceLen))

	return &n
}

// boxWire собирает nacl.box в раскладке провода: nonce(24) ‖ ciphertext.
func boxWire(msg []byte, recipientPub, senderPriv *[keyLen]byte) []byte {
	GinkgoHelper()

	nonce := randomNonce()

	return box.Seal(nonce[:], msg, nonce, recipientPub, senderPriv)
}

// secretboxWire собирает nacl.secretbox в раскладке провода: nonce(24) ‖ ciphertext.
func secretboxWire(msg []byte, key *[keyLen]byte) []byte {
	GinkgoHelper()

	nonce := randomNonce()

	return secretbox.Seal(nonce[:], msg, nonce, key)
}

// payloadWire шифрует тело сообщения как клиент eXpress:
// XChaCha20-Poly1305 IETF, nonce(24) ‖ ciphertext, AAD = "<group_chat_id>:<sync_id>".
func payloadWire(plaintext, key []byte, aad string) []byte {
	GinkgoHelper()

	aead, err := chacha20poly1305.NewX(key)
	Expect(err).NotTo(HaveOccurred())

	nonce := randomBytes(chacha20poly1305.NonceSizeX)

	return aead.Seal(nonce, nonce, plaintext, []byte(aad))
}
