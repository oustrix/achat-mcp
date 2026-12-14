package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/oustrix/achat-mcp/internal/crypto"
)

const requestNonceSize = 32

// SigningString builds the HTTP-signature text signed by ETS/apigw requests and
// the list of signed header names. token and digest are skipped when empty.
func SigningString(method, target string, created int64, nonce, token, digest string) (text, headers string) {
	lines := []string{
		"(request-target): " + strings.ToLower(method) + " " + target,
		"(created): " + strconv.FormatInt(created, 10),
	}
	names := []string{"(request-target)", "(created)"}

	if token != "" {
		lines = append(lines, "(rts-access-token): "+token)
		names = append(names, "(rts-access-token)")
	}

	lines = append(lines, "express-request-nonce: "+nonce)
	names = append(names, "express-request-nonce")

	if digest != "" {
		lines = append(lines, "digest: SHA-256="+digest)
		names = append(names, "digest")
	}

	return strings.Join(lines, "\n"), strings.Join(names, " ")
}

// Digest is the base64 SHA-256 of a request body.
func Digest(body []byte) string {
	sum := sha256.Sum256(body)

	return base64.StdEncoding.EncodeToString(sum[:])
}

// Signer signs requests with an Ed25519 key.
type Signer struct {
	KeyID string
	// Seed is the 32-byte Ed25519 private key seed.
	Seed []byte
	// Now defaults to time.Now.
	Now func() time.Time
}

// Sign sets the nonce, digest and signature headers of req. body must be the
// exact request body; token, when set, is signed as (rts-access-token).
func (s Signer) Sign(req *http.Request, body []byte, token string) error {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}

	created := now().Unix()

	rawNonce := make([]byte, requestNonceSize)
	if _, err := rand.Read(rawNonce); err != nil {
		return fmt.Errorf("auth: nonce: %w", err)
	}

	nonce := base64.StdEncoding.EncodeToString(rawNonce)

	var digest string
	if len(body) > 0 {
		digest = Digest(body)
	}

	text, headers := SigningString(req.Method, req.URL.RequestURI(), created, nonce, token, digest)

	sig, err := crypto.Sign(s.Seed, []byte(text))
	if err != nil {
		return fmt.Errorf("auth: sign request: %w", err)
	}

	req.Header.Set("Express-Request-Nonce", nonce)

	if digest != "" {
		req.Header.Set("Digest", "SHA-256="+digest)
		req.Header.Set("Content-Type", "application/json")
	}

	req.Header.Set("Signature", fmt.Sprintf(`keyId="%s",algorithm="ed25519",headers="%s",signature="%s",created=%d`,
		s.KeyID, headers, base64.StdEncoding.EncodeToString(sig), created))

	return nil
}
