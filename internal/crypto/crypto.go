// Package crypto implements the eXpress messenger wire cryptography.
//
// Every sealed value on the wire is laid out as nonce(24) ‖ ciphertext.
// Base64 encoding/decoding is the caller's job: this package works on bytes.
package crypto

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"

	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/nacl/box"
	"golang.org/x/crypto/nacl/secretbox"
)

// KeySize is the size of Curve25519 keys and symmetric keys used by the protocol.
const KeySize = 32

const nonceSize = 24

var (
	// ErrDecrypt means authentication failed: wrong key, wrong AAD or tampered data.
	ErrDecrypt = errors.New("crypto: decrypt failed")
	// ErrMalformed means the input has an invalid length.
	ErrMalformed = errors.New("crypto: malformed input")
)

// OpenBox opens a nacl.box (Curve25519 + XSalsa20-Poly1305) sealed by peerPub for priv.
// Used for message keys and encrypted_rts_token.
func OpenBox(sealed []byte, peerPub, priv *[KeySize]byte) ([]byte, error) {
	if len(sealed) < nonceSize+box.Overhead {
		return nil, fmt.Errorf("%w: box is %d bytes", ErrMalformed, len(sealed))
	}

	nonce := (*[nonceSize]byte)(sealed[:nonceSize])

	plain, ok := box.Open(nil, sealed[nonceSize:], nonce, peerPub, priv)
	if !ok {
		return nil, ErrDecrypt
	}

	return plain, nil
}

// SealBox seals msg with nacl.box for peerPub using priv and a fresh random nonce.
func SealBox(msg []byte, peerPub, priv *[KeySize]byte) ([]byte, error) {
	var nonce [nonceSize]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, fmt.Errorf("crypto: nonce: %w", err)
	}

	return box.Seal(nonce[:], msg, &nonce, peerPub, priv), nil
}

// OpenSecretBox opens a nacl.secretbox (XSalsa20-Poly1305). Used for QR registration_data.
func OpenSecretBox(sealed []byte, key *[KeySize]byte) ([]byte, error) {
	if len(sealed) < nonceSize+secretbox.Overhead {
		return nil, fmt.Errorf("%w: secretbox is %d bytes", ErrMalformed, len(sealed))
	}

	nonce := (*[nonceSize]byte)(sealed[:nonceSize])

	plain, ok := secretbox.Open(nil, sealed[nonceSize:], nonce, key)
	if !ok {
		return nil, ErrDecrypt
	}

	return plain, nil
}

// OpenPayload decrypts a message body: XChaCha20-Poly1305 IETF with the
// mandatory AAD "<groupChatID>:<syncID>".
func OpenPayload(sealed, key []byte, groupChatID, syncID string) ([]byte, error) {
	if len(key) != chacha20poly1305.KeySize {
		return nil, fmt.Errorf("%w: payload key is %d bytes", ErrMalformed, len(key))
	}

	if len(sealed) < chacha20poly1305.NonceSizeX+chacha20poly1305.Overhead {
		return nil, fmt.Errorf("%w: payload is %d bytes", ErrMalformed, len(sealed))
	}

	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrMalformed, err)
	}

	nonce, ct := sealed[:chacha20poly1305.NonceSizeX], sealed[chacha20poly1305.NonceSizeX:]

	plain, err := aead.Open(nil, nonce, ct, []byte(groupChatID+":"+syncID))
	if err != nil {
		return nil, ErrDecrypt
	}

	return plain, nil
}

// Sign signs msg with Ed25519 using a 32-byte seed (the stored private key form).
func Sign(seed, msg []byte) ([]byte, error) {
	if len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("%w: ed25519 seed is %d bytes", ErrMalformed, len(seed))
	}

	return ed25519.Sign(ed25519.NewKeyFromSeed(seed), msg), nil
}
