// Package auth implements the QR login: our device is registered by scanning a
// QR code with the messenger's mobile app.
//
// Safety rule: the account's E2E (cts) key is shared by all of its devices.
// This package never creates or publishes a cts key (nor an rts key): it only
// takes the existing ones from the QR handshake and fails without them.
package auth

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/curve25519"

	"github.com/oustrix/achat-mcp/internal/config"
	"github.com/oustrix/achat-mcp/internal/crypto"
)

// Device identity sent at registration: a desktop browser web client.
const (
	appVersion     = "3.66.47"
	deviceName     = "Chrome 149.0"
	deviceSoftware = "macOS 10.15.7"
	manufacturer   = "Google"
	platform       = "web"
	userAgent      = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 " +
		"(KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36"
)

const (
	pathQRRequest    = "/api/v1/authentication/qr/mobile_to_web/request"
	pathETSConfirm   = "/api/v1/authentication/register_confirm/qr"
	pathCTSConfirm   = "/api/v1/ad_integration/register_confirm/qr"
	pathDeviceToken  = "/api/v1/ad_integration/token"
	pathKDCKeys      = "/api/v2/kdc/keys/"
	pathKDCStart     = "/api/v1/kdc/start"
	pathActivation   = "/api/v1/apigw/api/v1/authentication/activation"
	registrationSize = 64
	errorSnippetSize = 300
)

var (
	// ErrNoPlatformPackageID means ACHAT_PLATFORM_PACKAGE_ID is not set.
	ErrNoPlatformPackageID = errors.New("auth: " + config.EnvPlatformPackageID + " is not set")
	// ErrNoSharedKeys means the QR handshake did not hand over the account's
	// cts and rts keys. We never mint them: that would break the other devices.
	ErrNoSharedKeys = errors.New("auth: QR handshake did not provide the account's shared cts/rts keys")
	// ErrUnsupportedDeployment means the server issued no CTS registration token.
	ErrUnsupportedDeployment = errors.New("auth: server issued no cts_registration_token; only CTS deployments are supported")
)

// QRLogin registers this device by QR code.
type QRLogin struct {
	Config config.Config
	HTTP   *http.Client
	// Log receives progress; nil discards it.
	Log *slog.Logger
	// ShowQR displays the QR payload for the phone to scan.
	ShowQR func(payload string) error
	// Now defaults to time.Now.
	Now func() time.Time
}

// registrationKeys are the account keys the phone sends in registration_data.
type registrationKeys struct {
	CTSPrivate string `json:"cts_priv_key_body"`
	CTSKeyID   string `json:"cts_pub_key_id"`
	RTSPrivate string `json:"rts_priv_key_body"`
	RTSKeyID   string `json:"rts_pub_key_id"`
}

type qrResult struct {
	CTSRegistrationToken string `json:"cts_registration_token"`
	RTSRegistrationToken string `json:"rts_registration_token"`
	RegistrationData     string `json:"registration_data"`
}

type etsConfirmResult struct {
	UserHUID  string `json:"user_huid"`
	AuthToken string `json:"auth_token"`
}

type ctsConfirmResult struct {
	AccessToken       string `json:"access_token"`
	RefreshToken      string `json:"refresh_token"`
	ExpiresIn         int64  `json:"expires_in"`
	EncryptedRTSToken string `json:"encrypted_rts_token"`
}

// Run performs the login and returns the credentials to store.
func (l *QRLogin) Run(ctx context.Context) (config.Credentials, error) {
	if l.Config.PlatformPackageID == "" {
		return config.Credentials{}, ErrNoPlatformPackageID
	}

	reg, err := newRegistration()
	if err != nil {
		return config.Credentials{}, err
	}

	if err := l.ShowQR(reg.qrPayload); err != nil {
		return config.Credentials{}, fmt.Errorf("auth: show QR: %w", err)
	}

	l.log().Info("waiting for the QR code to be scanned")

	qr, err := l.waitForScan(ctx, reg)
	if err != nil {
		return config.Credentials{}, err
	}

	if qr.CTSRegistrationToken == "" {
		return config.Credentials{}, ErrUnsupportedDeployment
	}

	// The shared keys are checked before any confirmation or KDC write.
	cts, rts, err := sharedKeys(qr.RegistrationData, reg.encryptionKey)
	if err != nil {
		return config.Credentials{}, err
	}

	l.log().Info("QR scanned, confirming registration")

	ets, err := l.confirmETS(ctx, reg, qr.RTSRegistrationToken)
	if err != nil {
		return config.Credentials{}, err
	}

	ctsTokens, err := l.confirmCTS(ctx, reg, qr.CTSRegistrationToken)
	if err != nil {
		return config.Credentials{}, err
	}

	creds := config.Credentials{
		AccessToken:  ctsTokens.AccessToken,
		RefreshToken: ctsTokens.RefreshToken,
		ETSToken:     ets.AuthToken,
		UserHUID:     ets.UserHUID,
		Encryption:   rts,
		CTS:          &cts,
	}
	if ctsTokens.ExpiresIn > 0 {
		creds.TokenExpiresAt = l.now().Add(time.Duration(ctsTokens.ExpiresIn) * time.Second)
	}

	l.registerDevice(ctx, creds.AccessToken)

	if err := l.registerKeys(ctx, &creds); err != nil {
		return config.Credentials{}, err
	}

	if ctsTokens.EncryptedRTSToken != "" {
		creds.RTSToken, err = openRTSToken(ctsTokens.EncryptedRTSToken, creds)
		if err != nil {
			l.log().Warn("could not decrypt encrypted_rts_token", "error", err)
		}
	}

	l.activate(ctx, creds)
	l.log().Info("QR login complete", "user_huid", creds.UserHUID)

	return creds, nil
}

type registration struct {
	id            string
	token         string
	encryptionKey [crypto.KeySize]byte
	signer        Signer
	signPub       ed25519.PublicKey
	udid          string
	qrPayload     string
}

func newRegistration() (registration, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return registration{}, fmt.Errorf("auth: registration key: %w", err)
	}

	id, err := newUUID()
	if err != nil {
		return registration{}, err
	}

	udid, err := newUUID()
	if err != nil {
		return registration{}, err
	}

	token := make([]byte, registrationSize)
	if _, err := rand.Read(token); err != nil {
		return registration{}, fmt.Errorf("auth: registration token: %w", err)
	}

	reg := registration{
		id:      id,
		token:   b64(token),
		signer:  Signer{KeyID: id, Seed: priv.Seed()},
		signPub: pub,
		udid:    udid,
	}

	if _, err := rand.Read(reg.encryptionKey[:]); err != nil {
		return registration{}, fmt.Errorf("auth: registration key: %w", err)
	}

	payload, err := json.Marshal(map[string]any{
		"registration_id":    reg.id,
		"registration_token": reg.token,
		"registration_key":   b64(reg.encryptionKey[:]),
		"version":            1,
	})
	if err != nil {
		return registration{}, fmt.Errorf("auth: QR payload: %w", err)
	}

	reg.qrPayload = string(payload)

	return reg, nil
}

func (l *QRLogin) waitForScan(ctx context.Context, reg registration) (qrResult, error) {
	body := l.deviceInfo()
	body["registration_id"] = reg.id
	body["registration_token"] = reg.token
	body["sign_pub_key"] = b64(reg.signPub)
	body["udid"] = reg.udid

	var res qrResult

	err := l.call(ctx, http.MethodPost, l.Config.ETSBaseURL()+pathQRRequest, body, &res, signedBy(reg.signer, ""))
	if err != nil {
		return qrResult{}, fmt.Errorf("auth: QR request: %w", err)
	}

	if res.CTSRegistrationToken == "" && res.RTSRegistrationToken == "" {
		return qrResult{}, errors.New("auth: QR request returned no registration tokens (QR not scanned in time?)")
	}

	return res, nil
}

// sharedKeys opens registration_data and returns the account's cts and rts keys.
func sharedKeys(registrationData string, key [crypto.KeySize]byte) (cts, rts config.KeyPair, err error) {
	if registrationData == "" {
		return cts, rts, fmt.Errorf("%w: no registration_data", ErrNoSharedKeys)
	}

	sealed, err := base64.StdEncoding.DecodeString(registrationData)
	if err != nil {
		return cts, rts, fmt.Errorf("%w: registration_data: %w", ErrNoSharedKeys, err)
	}

	plain, err := crypto.OpenSecretBox(sealed, &key)
	if err != nil {
		return cts, rts, fmt.Errorf("%w: registration_data: %w", ErrNoSharedKeys, err)
	}

	var keys registrationKeys
	if err := json.Unmarshal(plain, &keys); err != nil {
		return cts, rts, fmt.Errorf("%w: registration_data: %w", ErrNoSharedKeys, err)
	}

	if cts, err = boxKeyPair("cts", keys.CTSKeyID, keys.CTSPrivate); err != nil {
		return cts, rts, err
	}

	if rts, err = boxKeyPair("rts", keys.RTSKeyID, keys.RTSPrivate); err != nil {
		return cts, rts, err
	}

	return cts, rts, nil
}

func boxKeyPair(kind, id, privateB64 string) (config.KeyPair, error) {
	if id == "" || privateB64 == "" {
		return config.KeyPair{}, fmt.Errorf("%w: %s key is missing", ErrNoSharedKeys, kind)
	}

	priv, err := base64.StdEncoding.DecodeString(privateB64)
	if err != nil || len(priv) != crypto.KeySize {
		return config.KeyPair{}, fmt.Errorf("%w: %s private key is malformed", ErrNoSharedKeys, kind)
	}

	pub, err := curve25519.X25519(priv, curve25519.Basepoint)
	if err != nil {
		return config.KeyPair{}, fmt.Errorf("%w: %s public key: %w", ErrNoSharedKeys, kind, err)
	}

	return config.KeyPair{KeyID: id, Private: priv, Public: pub}, nil
}

func (l *QRLogin) confirmETS(ctx context.Context, reg registration, rtsTempToken string) (etsConfirmResult, error) {
	var res etsConfirmResult

	body := map[string]any{"registration_id": reg.id, "temp_token": rtsTempToken}
	if err := l.call(ctx, http.MethodPost, l.Config.ETSBaseURL()+pathETSConfirm, body, &res, signedBy(reg.signer, "")); err != nil {
		return res, fmt.Errorf("auth: ETS confirm: %w", err)
	}

	if res.UserHUID == "" || res.AuthToken == "" {
		return res, errors.New("auth: ETS confirm returned no user_huid or auth_token")
	}

	return res, nil
}

func (l *QRLogin) confirmCTS(ctx context.Context, reg registration, ctsTempToken string) (ctsConfirmResult, error) {
	var res ctsConfirmResult

	body := map[string]any{"rts_registration_id": reg.id, "temp_token": ctsTempToken, "ets": true}
	if err := l.call(ctx, http.MethodPost, l.Config.BaseURL()+pathCTSConfirm, body, &res, signedBy(reg.signer, "")); err != nil {
		return res, fmt.Errorf("auth: CTS confirm: %w", err)
	}

	if res.AccessToken == "" {
		return res, errors.New("auth: CTS confirm returned no access_token")
	}

	return res, nil
}

func (l *QRLogin) registerDevice(ctx context.Context, accessToken string) {
	err := l.call(ctx, http.MethodPut, l.Config.BaseURL()+pathDeviceToken, l.deviceInfo(), nil, bearer(accessToken))
	if err != nil {
		l.log().Warn("device token registration failed", "error", err)
	}
}

// registerKeys creates our own Ed25519 signing key, publishes it and the rts
// key received from the phone (same id) to KDC, and fetches the server key.
func (l *QRLogin) registerKeys(ctx context.Context, creds *config.Credentials) error {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return fmt.Errorf("auth: signing key: %w", err)
	}

	id, err := newUUID()
	if err != nil {
		return err
	}

	creds.Signing = config.KeyPair{KeyID: id, Private: priv.Seed(), Public: pub}

	l.publishKey(ctx, *creds, map[string]any{"key": b64(pub), "kind": "ed25519", "algo": "ed25519", "id": id})
	l.publishKey(ctx, *creds, map[string]any{
		"key": b64(creds.Encryption.Public), "kind": "rts", "algo": "xsalsa20", "id": creds.Encryption.KeyID,
	})

	var serverKey string
	if err := l.call(ctx, http.MethodGet, l.Config.ETSBaseURL()+pathKDCStart, nil, &serverKey, nil); err != nil {
		return fmt.Errorf("auth: kdc/start: %w", err)
	}

	creds.ServerPublicKey, err = base64.StdEncoding.DecodeString(serverKey)
	if err != nil || len(creds.ServerPublicKey) != crypto.KeySize {
		return fmt.Errorf("auth: kdc/start returned a malformed server key")
	}

	creds.ServerPublicKeyID = "kdc-start-ets"

	return nil
}

// publishKey posts a key to both the CTS and ETS KDC; failures are warnings.
// It is called only for our signing key and the phone's rts key: never for cts.
func (l *QRLogin) publishKey(ctx context.Context, creds config.Credentials, key map[string]any) {
	targets := []struct{ base, token string }{
		{l.Config.BaseURL(), creds.AccessToken},
		{l.Config.ETSBaseURL(), creds.ETSToken},
	}

	for _, t := range targets {
		if err := l.call(ctx, http.MethodPost, t.base+pathKDCKeys+creds.UserHUID, key, nil, bearer(t.token)); err != nil {
			l.log().Warn("KDC key registration failed", "kind", key["kind"], "host", t.base, "error", err)
		}
	}
}

func openRTSToken(encrypted string, creds config.Credentials) (string, error) {
	sealed, err := base64.StdEncoding.DecodeString(encrypted)
	if err != nil {
		return "", fmt.Errorf("auth: encrypted_rts_token: %w", err)
	}

	token, err := crypto.OpenBox(sealed, (*[crypto.KeySize]byte)(creds.ServerPublicKey), (*[crypto.KeySize]byte)(creds.Encryption.Private))
	if err != nil {
		return "", fmt.Errorf("auth: encrypted_rts_token: %w", err)
	}

	return string(token), nil
}

// activate activates the apigw session through ETS; failure is a warning.
func (l *QRLogin) activate(ctx context.Context, creds config.Credentials) {
	token := creds.ETSToken

	sealed, err := crypto.SealBox([]byte(token), (*[crypto.KeySize]byte)(creds.ServerPublicKey),
		(*[crypto.KeySize]byte)(creds.Encryption.Private))
	if err != nil {
		l.log().Warn("apigw activation failed", "error", err)
		return
	}

	body := map[string]any{
		"app_version":     appVersion,
		"locale":          l.Config.Locale,
		"device_meta":     deviceMeta(),
		"device_hostname": nil,
	}

	signer := Signer{KeyID: creds.Signing.KeyID, Seed: creds.Signing.Private, Now: l.Now}
	prepare := func(req *http.Request, raw []byte) error {
		req.Header.Set("Authorization", fmt.Sprintf(`keyId="%s",token="%s"`, creds.Encryption.KeyID, b64(sealed)))
		req.Header.Set("Express-Proxy-Authorization", "Bearer "+creds.AccessToken)

		return signer.Sign(req, raw, token)
	}

	if err := l.call(ctx, http.MethodPut, l.Config.ETSBaseURL()+pathActivation, body, nil, prepare); err != nil {
		l.log().Warn("apigw activation failed", "error", err)
	}
}

func (l *QRLogin) deviceInfo() map[string]any {
	return map[string]any{
		"app_version":         appVersion,
		"device":              deviceName,
		"device_software":     deviceSoftware,
		"device_hostname":     nil,
		"device_meta":         deviceMeta(),
		"locale":              l.Config.Locale,
		"manufacturer":        manufacturer,
		"platform":            platform,
		"platform_package_id": l.Config.PlatformPackageID,
	}
}

func deviceMeta() map[string]any {
	return map[string]any{
		"pushes":      false,
		"timezone":    localTimezone(),
		"permissions": map[string]any{"notifications": false},
	}
}

// localTimezone returns the IANA name of the local time zone, or "UTC".
func localTimezone() string {
	if tz := os.Getenv("TZ"); tz != "" {
		return tz
	}

	if name := time.Local.String(); name != "Local" {
		return name
	}

	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if _, name, ok := strings.Cut(target, "zoneinfo/"); ok {
			return name
		}

		return filepath.Base(target)
	}

	return "UTC"
}

// prepareFunc authenticates a request; raw is its exact body.
type prepareFunc func(req *http.Request, raw []byte) error

func signedBy(s Signer, token string) prepareFunc {
	return func(req *http.Request, raw []byte) error { return s.Sign(req, raw, token) }
}

func bearer(token string) prepareFunc {
	return func(req *http.Request, raw []byte) error {
		req.Header.Set("Authorization", "Bearer "+token)

		if len(raw) > 0 {
			req.Header.Set("Content-Type", "application/json")
		}

		return nil
	}
}

// call sends a JSON request and decodes the response's "result" (or the whole
// body when there is no envelope) into out, unless out is nil.
func (l *QRLogin) call(ctx context.Context, method, url string, body, out any, prepare prepareFunc) error {
	var raw []byte

	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
	}

	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}

	origin := l.Config.WebOrigin()
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Origin", origin)
	req.Header.Set("Referer", origin+"/")
	req.Header.Set("User-Agent", userAgent)

	if prepare != nil {
		if err := prepare(req, raw); err != nil {
			return err
		}
	}

	resp, err := l.client().Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, req.URL.Path, err)
	}
	defer resp.Body.Close() //nolint:errcheck // read-only body

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("%s %s: read response: %w", method, req.URL.Path, err)
	}

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("%s %s: status %d: %s", method, req.URL.Path, resp.StatusCode, snippet(data))
	}

	if out == nil {
		return nil
	}

	return decodeResult(data, out)
}

func decodeResult(data []byte, out any) error {
	var envelope struct {
		Result json.RawMessage `json:"result"`
	}

	if err := json.Unmarshal(data, &envelope); err == nil && len(envelope.Result) > 0 {
		data = envelope.Result
	}

	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("decode response: %w: %s", err, snippet(data))
	}

	return nil
}

func snippet(b []byte) string {
	if len(b) > errorSnippetSize {
		return string(b[:errorSnippetSize]) + "…"
	}

	return string(b)
}

func (l *QRLogin) client() *http.Client {
	if l.HTTP != nil {
		return l.HTTP
	}

	return http.DefaultClient
}

func (l *QRLogin) log() *slog.Logger {
	if l.Log != nil {
		return l.Log
	}

	return slog.New(slog.DiscardHandler)
}

func (l *QRLogin) now() time.Time {
	if l.Now != nil {
		return l.Now()
	}

	return time.Now()
}

func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

// newUUID returns a random (version 4) UUID.
func newUUID() (string, error) {
	var u [16]byte
	if _, err := rand.Read(u[:]); err != nil {
		return "", fmt.Errorf("auth: uuid: %w", err)
	}

	u[6] = u[6]&0x0f | 0x40
	u[8] = u[8]&0x3f | 0x80

	return fmt.Sprintf("%x-%x-%x-%x-%x", u[0:4], u[4:6], u[6:8], u[8:10], u[10:]), nil
}
