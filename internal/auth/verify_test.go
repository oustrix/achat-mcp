package auth_test

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// parsedSignature — разобранный заголовок Signature:
// keyId="…",algorithm="ed25519",headers="…",signature="…",created=N
type parsedSignature struct {
	KeyID     string
	Algorithm string
	Headers   []string
	Signature []byte
	Created   int64
}

var signatureAttr = regexp.MustCompile(`(\w+)=(?:"([^"]*)"|(\d+))`)

func parseSignature(h string) (parsedSignature, error) {
	var p parsedSignature

	for _, m := range signatureAttr.FindAllStringSubmatch(h, -1) {
		val := m[2]
		if val == "" {
			val = m[3]
		}

		switch m[1] {
		case "keyId":
			p.KeyID = val
		case "algorithm":
			p.Algorithm = val
		case "headers":
			p.Headers = strings.Fields(val)
		case "signature":
			sig, err := base64.StdEncoding.DecodeString(val)
			if err != nil {
				return p, fmt.Errorf("signature: %w", err)
			}

			p.Signature = sig
		case "created":
			created, err := strconv.ParseInt(val, 10, 64)
			if err != nil {
				return p, fmt.Errorf("created: %w", err)
			}

			p.Created = created
		}
	}

	return p, nil
}

// verifyRequest проверяет подпись запроса так, как это делает сервер eXpress.
// token — значение (rts-access-token), если он подписан.
func verifyRequest(r *http.Request, body []byte, pub ed25519.PublicKey, token string) error {
	sig, err := parseSignature(r.Header.Get("Signature"))
	if err != nil {
		return err
	}

	if sig.Algorithm != "ed25519" {
		return fmt.Errorf("algorithm %q", sig.Algorithm)
	}

	lines := make([]string, 0, len(sig.Headers))

	for _, name := range sig.Headers {
		switch name {
		case "(request-target)":
			lines = append(lines, "(request-target): "+strings.ToLower(r.Method)+" "+r.URL.RequestURI())
		case "(created)":
			lines = append(lines, "(created): "+strconv.FormatInt(sig.Created, 10))
		case "(rts-access-token)":
			lines = append(lines, "(rts-access-token): "+token)
		case "express-request-nonce":
			lines = append(lines, "express-request-nonce: "+r.Header.Get("Express-Request-Nonce"))
		case "digest":
			sum := sha256.Sum256(body)
			want := "SHA-256=" + base64.StdEncoding.EncodeToString(sum[:])

			if r.Header.Get("Digest") != want {
				return fmt.Errorf("digest header %q, body gives %q", r.Header.Get("Digest"), want)
			}

			lines = append(lines, "digest: "+want)
		default:
			return fmt.Errorf("unexpected signed header %q", name)
		}
	}

	if !ed25519.Verify(pub, []byte(strings.Join(lines, "\n")), sig.Signature) {
		return fmt.Errorf("bad signature")
	}

	return nil
}
