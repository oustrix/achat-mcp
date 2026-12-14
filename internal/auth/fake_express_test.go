package auth_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"golang.org/x/crypto/nacl/box"
	"golang.org/x/crypto/nacl/secretbox"
)

// Значения, которые выдаёт поддельный сервер.
const (
	fakeUserHUID     = "huid-1"
	fakeCTSTempToken = "cts-temp"
	fakeRTSTempToken = "rts-temp"
	fakeETSAuthToken = "ets-auth"
	fakeAccessToken  = "cts-access"
	fakeRefreshToken = "cts-refresh"
	fakeRTSAuthToken = "rts-auth"
	fakeExpiresIn    = 3600
	fakeCTSKeyID     = "cts-key-1"
	fakeRTSKeyID     = "rts-key-1"
	qrRequestPath    = "/api/v1/authentication/qr/mobile_to_web/request"
	etsConfirmPath   = "/api/v1/authentication/register_confirm/qr"
	ctsConfirmPath   = "/api/v1/ad_integration/register_confirm/qr"
	deviceTokenPath  = "/api/v1/ad_integration/token"
	kdcKeysPath      = "/api/v2/kdc/keys/" + fakeUserHUID
	kdcStartPath     = "/api/v1/kdc/start"
	activationPath   = "/api/v1/apigw/api/v1/authentication/activation"
)

type recordedRequest struct {
	Method string
	Path   string
	Body   map[string]any
	Bearer string
}

// fakeExpress — поддельные ETS и CTS на одном TLS-сервере плюс «телефон»,
// который сканирует QR и отдаёт registration_data.
type fakeExpress struct {
	srv *httptest.Server

	mu         sync.Mutex
	requests   []recordedRequest
	sigErrors  []string
	regID      string
	regPub     ed25519.PublicKey
	signing    map[string]ed25519.PublicKey
	activated  bool
	qrPayloads chan string

	// Ключи аккаунта, которые телефон передаёт в registration_data.
	ctsPub, ctsPriv *[32]byte
	rtsPub, rtsPriv *[32]byte
	// Ключ сервера из kdc/start.
	serverPub, serverPriv *[32]byte

	// Настройки сценария.
	registrationData map[string]any // nil — не отдавать registration_data
	omitCTSTempToken bool
	kdcStartStatus   int
	omitAccessToken  bool
}

func newFakeExpress() *fakeExpress {
	GinkgoHelper()

	f := &fakeExpress{
		signing:        map[string]ed25519.PublicKey{},
		qrPayloads:     make(chan string, 1),
		kdcStartStatus: http.StatusOK,
	}

	var err error
	f.ctsPub, f.ctsPriv, err = box.GenerateKey(rand.Reader)
	Expect(err).NotTo(HaveOccurred())
	f.rtsPub, f.rtsPriv, err = box.GenerateKey(rand.Reader)
	Expect(err).NotTo(HaveOccurred())
	f.serverPub, f.serverPriv, err = box.GenerateKey(rand.Reader)
	Expect(err).NotTo(HaveOccurred())

	f.registrationData = map[string]any{
		"cts_priv_key_body": b64(f.ctsPriv[:]),
		"cts_pub_key_id":    fakeCTSKeyID,
		"rts_priv_key_body": b64(f.rtsPriv[:]),
		"rts_pub_key_id":    fakeRTSKeyID,
	}

	f.srv = httptest.NewTLSServer(http.HandlerFunc(f.handle))
	DeferCleanup(f.srv.Close)

	return f
}

func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

// scanQR — ShowQR для логина: «телефон» получает содержимое QR.
func (f *fakeExpress) scanQR(payload string) error {
	f.qrPayloads <- payload
	return nil
}

func (f *fakeExpress) recorded() []recordedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]recordedRequest(nil), f.requests...)
}

func (f *fakeExpress) paths() []string {
	var out []string
	for _, r := range f.recorded() {
		out = append(out, r.Path)
	}

	return out
}

func (f *fakeExpress) signatureErrors() []string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]string(nil), f.sigErrors...)
}

func (f *fakeExpress) wasActivated() bool {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.activated
}

func (f *fakeExpress) registeredSigningKey(id string) ed25519.PublicKey {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.signing[id]
}

func (f *fakeExpress) handle(w http.ResponseWriter, r *http.Request) {
	defer GinkgoRecover()

	raw, err := io.ReadAll(r.Body)
	Expect(err).NotTo(HaveOccurred())

	var body map[string]any
	if len(raw) > 0 {
		Expect(json.Unmarshal(raw, &body)).To(Succeed())
	}

	f.mu.Lock()
	f.requests = append(f.requests, recordedRequest{
		Method: r.Method,
		Path:   r.URL.Path,
		Body:   body,
		Bearer: strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "),
	})
	f.mu.Unlock()

	switch {
	case r.Method == http.MethodPost && r.URL.Path == qrRequestPath:
		f.handleQRRequest(w, r, raw, body)
	case r.Method == http.MethodPost && r.URL.Path == etsConfirmPath:
		if !f.verifyRegistration(w, r, raw) {
			return
		}

		Expect(body["temp_token"]).To(Equal(fakeRTSTempToken))
		writeJSON(w, map[string]any{"result": map[string]any{"user_huid": fakeUserHUID, "auth_token": fakeETSAuthToken}})
	case r.Method == http.MethodPost && r.URL.Path == ctsConfirmPath:
		if !f.verifyRegistration(w, r, raw) {
			return
		}

		Expect(body["temp_token"]).To(Equal(fakeCTSTempToken))
		f.handleCTSConfirm(w)
	case r.Method == http.MethodPut && r.URL.Path == deviceTokenPath:
		writeJSON(w, map[string]any{"result": "ok"})
	case r.Method == http.MethodPost && r.URL.Path == kdcKeysPath:
		f.handleKDCKey(body)
		writeJSON(w, map[string]any{"result": "ok"})
	case r.Method == http.MethodGet && r.URL.Path == kdcStartPath:
		if f.kdcStartStatus != http.StatusOK {
			w.WriteHeader(f.kdcStartStatus)
			return
		}

		writeJSON(w, map[string]any{"result": b64(f.serverPub[:])})
	case r.Method == http.MethodPut && r.URL.Path == activationPath:
		f.handleActivation(w, r, raw)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeExpress) handleQRRequest(w http.ResponseWriter, r *http.Request, raw []byte, body map[string]any) {
	pub, err := base64.StdEncoding.DecodeString(body["sign_pub_key"].(string))
	Expect(err).NotTo(HaveOccurred())

	f.mu.Lock()
	f.regID = body["registration_id"].(string)
	f.regPub = pub
	f.mu.Unlock()

	if !f.verifyRegistration(w, r, raw) {
		return
	}

	var payload string
	select {
	case payload = <-f.qrPayloads:
	case <-r.Context().Done():
		return
	}

	var qr map[string]any
	Expect(json.Unmarshal([]byte(payload), &qr)).To(Succeed())
	Expect(qr["registration_id"]).To(Equal(body["registration_id"]))

	result := map[string]any{"rts_registration_token": fakeRTSTempToken}
	if !f.omitCTSTempToken {
		result["cts_registration_token"] = fakeCTSTempToken
	}

	if f.registrationData != nil {
		keyRaw, err := base64.StdEncoding.DecodeString(qr["registration_key"].(string))
		Expect(err).NotTo(HaveOccurred())
		Expect(keyRaw).To(HaveLen(32))

		plain, err := json.Marshal(f.registrationData)
		Expect(err).NotTo(HaveOccurred())

		var key [32]byte
		var nonce [24]byte
		copy(key[:], keyRaw)
		_, err = rand.Read(nonce[:])
		Expect(err).NotTo(HaveOccurred())

		result["registration_data"] = b64(secretbox.Seal(nonce[:], plain, &nonce, &key))
	}

	writeJSON(w, map[string]any{"status": "ok", "result": result})
}

func (f *fakeExpress) handleCTSConfirm(w http.ResponseWriter) {
	var nonce [24]byte
	_, err := rand.Read(nonce[:])
	Expect(err).NotTo(HaveOccurred())

	encRTS := box.Seal(nonce[:], []byte(fakeRTSAuthToken), &nonce, f.rtsPub, f.serverPriv)

	result := map[string]any{
		"refresh_token":       fakeRefreshToken,
		"expires_in":          fakeExpiresIn,
		"encrypted_rts_token": b64(encRTS),
	}
	if !f.omitAccessToken {
		result["access_token"] = fakeAccessToken
	}

	writeJSON(w, map[string]any{"result": result})
}

func (f *fakeExpress) handleKDCKey(body map[string]any) {
	if body["kind"] != "ed25519" {
		return
	}

	pub, err := base64.StdEncoding.DecodeString(body["key"].(string))
	Expect(err).NotTo(HaveOccurred())

	f.mu.Lock()
	f.signing[body["id"].(string)] = pub
	f.mu.Unlock()
}

func (f *fakeExpress) handleActivation(w http.ResponseWriter, r *http.Request, raw []byte) {
	sig, err := parseSignature(r.Header.Get("Signature"))
	Expect(err).NotTo(HaveOccurred())

	pub := f.registeredSigningKey(sig.KeyID)
	if pub == nil {
		f.fail(w, "activation signed by an unregistered key "+sig.KeyID)
		return
	}

	if err := verifyRequest(r, raw, pub, fakeETSAuthToken); err != nil {
		f.fail(w, "activation: "+err.Error())
		return
	}

	if r.Header.Get("Express-Proxy-Authorization") != "Bearer "+fakeAccessToken {
		f.fail(w, "activation: bad Express-Proxy-Authorization")
		return
	}

	// Authorization: keyId="<rts key id>",token="<box(ets token) для сервера>"
	authz := r.Header.Get("Authorization")
	if !strings.HasPrefix(authz, `keyId="`+fakeRTSKeyID+`",token="`) {
		f.fail(w, "activation: bad Authorization "+authz)
		return
	}

	sealed, err := base64.StdEncoding.DecodeString(strings.TrimSuffix(strings.SplitN(authz, `token="`, 2)[1], `"`))
	Expect(err).NotTo(HaveOccurred())

	var nonce [24]byte
	copy(nonce[:], sealed[:24])

	token, ok := box.Open(nil, sealed[24:], &nonce, f.rtsPub, f.serverPriv)
	if !ok || string(token) != fakeETSAuthToken {
		f.fail(w, "activation: Authorization token does not open to the ETS token")
		return
	}

	f.mu.Lock()
	f.activated = true
	f.mu.Unlock()

	writeJSON(w, map[string]any{"result": "ok"})
}

// verifyRegistration проверяет подпись запроса QR-регистрации ключом из QR.
func (f *fakeExpress) verifyRegistration(w http.ResponseWriter, r *http.Request, raw []byte) bool {
	f.mu.Lock()
	regID, regPub := f.regID, f.regPub
	f.mu.Unlock()

	sig, err := parseSignature(r.Header.Get("Signature"))
	if err != nil || sig.KeyID != regID {
		f.fail(w, r.URL.Path+": signature keyId is not the registration_id")
		return false
	}

	if err := verifyRequest(r, raw, regPub, ""); err != nil {
		f.fail(w, r.URL.Path+": "+err.Error())
		return false
	}

	return true
}

func (f *fakeExpress) fail(w http.ResponseWriter, msg string) {
	f.mu.Lock()
	f.sigErrors = append(f.sigErrors, msg)
	f.mu.Unlock()

	w.WriteHeader(http.StatusUnauthorized)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	Expect(json.NewEncoder(w).Encode(v)).To(Succeed())
}
