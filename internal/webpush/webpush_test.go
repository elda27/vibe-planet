package webpush

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	vpcrypto "github.com/elda27/vibe-planet/internal/crypto"
	"golang.org/x/crypto/hkdf"
)

func generateSubscriberKeys(t *testing.T) (priv *ecdh.PrivateKey, p256dhB64, authB64 string, authRaw []byte) {
	t.Helper()
	var err error
	priv, err = ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate subscriber ecdh key: %v", err)
	}
	authRaw = make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, authRaw); err != nil {
		t.Fatalf("generate auth secret: %v", err)
	}
	return priv, base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes()), base64.RawURLEncoding.EncodeToString(authRaw), authRaw
}

func decryptRFC8291(t *testing.T, body []byte, subPriv *ecdh.PrivateKey, authSecret []byte) []byte {
	t.Helper()
	if len(body) < 16+4+1+65+16 {
		t.Fatalf("encrypted body too short: %d", len(body))
	}
	salt := body[:16]
	rs := binary.BigEndian.Uint32(body[16:20])
	if rs != 4096 {
		t.Fatalf("expected record size 4096, got %d", rs)
	}
	idLen := int(body[20])
	if idLen != 65 {
		t.Fatalf("expected 65-byte ephemeral public key, got %d", idLen)
	}
	asPubBytes := body[21 : 21+idLen]
	ciphertext := body[21+idLen:]

	asPub, err := ecdh.P256().NewPublicKey(asPubBytes)
	if err != nil {
		t.Fatalf("parse ephemeral pubkey: %v", err)
	}
	ecdhSecret, err := subPriv.ECDH(asPub)
	if err != nil {
		t.Fatalf("ecdh: %v", err)
	}

	// RFC 8291 Section 3.3
	prkKey := hkdf.Extract(sha256.New, ecdhSecret, authSecret)
	keyInfo := append([]byte("WebPush: info\x00"), subPriv.PublicKey().Bytes()...)
	keyInfo = append(keyInfo, asPubBytes...)
	ikm := make([]byte, 32)
	if _, err := io.ReadFull(hkdf.Expand(sha256.New, prkKey, keyInfo), ikm); err != nil {
		t.Fatalf("hkdf ikm: %v", err)
	}

	prk := hkdf.Extract(sha256.New, ikm, salt)
	cek := make([]byte, 16)
	if _, err := io.ReadFull(hkdf.Expand(sha256.New, prk, []byte("Content-Encoding: aes128gcm\x00")), cek); err != nil {
		t.Fatalf("hkdf cek: %v", err)
	}
	nonce := make([]byte, 12)
	if _, err := io.ReadFull(hkdf.Expand(sha256.New, prk, []byte("Content-Encoding: nonce\x00")), nonce); err != nil {
		t.Fatalf("hkdf nonce: %v", err)
	}

	block, err := aes.NewCipher(cek)
	if err != nil {
		t.Fatalf("aes: %v", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatalf("gcm: %v", err)
	}
	padded, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		t.Fatalf("gcm open: %v", err)
	}
	// Strip trailing 0x00 padding then 0x02 delimiter (RFC 8188)
	end := len(padded)
	for end > 0 && padded[end-1] == 0x00 {
		end--
	}
	if end == 0 || padded[end-1] != 0x02 {
		t.Fatalf("missing RFC 8188 0x02 final record delimiter: %x", padded)
	}
	return padded[:end-1]
}

// @owasp OWASP-A04-05, ASVS-V11-01
func TestVAPIDKeyPairGenerationEncryptionAndJWTVerification(t *testing.T) {
	kp, err := GenerateVAPIDKeys("mailto:notifications@vibe-planet.example")
	if err != nil {
		t.Fatalf("GenerateVAPIDKeys: %v", err)
	}
	pubRaw, err := base64.RawURLEncoding.DecodeString(kp.PublicKey)
	if err != nil || len(pubRaw) != 65 || pubRaw[0] != 0x04 {
		t.Fatalf("expected 65-byte uncompressed P-256 public key, len=%d err=%v", len(pubRaw), err)
	}

	// Encrypt private key at rest with master key and reload
	masterKey := vpcrypto.DeriveKey("test-master-secret")
	encPriv, err := kp.EncryptPrivateKey(masterKey)
	if err != nil {
		t.Fatalf("EncryptPrivateKey: %v", err)
	}
	reloaded, err := LoadVAPIDKeys(kp.PublicKey, kp.Subject, encPriv, masterKey)
	if err != nil {
		t.Fatalf("LoadVAPIDKeys: %v", err)
	}
	if reloaded.PublicKey != kp.PublicKey || reloaded.Subject != kp.Subject {
		t.Fatalf("reloaded key mismatch: %+v vs %+v", reloaded, kp)
	}

	// Verify VAPID ES256 JWT signature
	authHdr, err := reloaded.BuildAuthorizationHeader("https://fcm.googleapis.com/fcm/send/abc123", time.Now())
	if err != nil {
		t.Fatalf("BuildAuthorizationHeader: %v", err)
	}
	if !strings.HasPrefix(authHdr, "vapid t=") || !strings.Contains(authHdr, ", k="+kp.PublicKey) {
		t.Fatalf("unexpected Authorization header format: %q", authHdr)
	}
	jwtPart := strings.TrimPrefix(strings.Split(authHdr, ", k=")[0], "vapid t=")
	segs := strings.Split(jwtPart, ".")
	if len(segs) != 3 {
		t.Fatalf("expected 3 JWT segments, got %d", len(segs))
	}
	claimsRaw, err := base64.RawURLEncoding.DecodeString(segs[1])
	if err != nil {
		t.Fatalf("decode claims: %v", err)
	}
	var claims struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub"`
	}
	if err := json.Unmarshal(claimsRaw, &claims); err != nil {
		t.Fatalf("unmarshal claims: %v", err)
	}
	if claims.Aud != "https://fcm.googleapis.com" {
		t.Fatalf("expected aud=https://fcm.googleapis.com, got %q", claims.Aud)
	}
	if claims.Sub != kp.Subject {
		t.Fatalf("expected sub=%q, got %q", kp.Subject, claims.Sub)
	}
	sigRaw, err := base64.RawURLEncoding.DecodeString(segs[2])
	if err != nil || len(sigRaw) != 64 {
		t.Fatalf("expected 64-byte raw ES256 signature, len=%d err=%v", len(sigRaw), err)
	}
	ecdsaPub := &ecdsa.PublicKey{
		Curve: elliptic.P256(),
		X:     new(big.Int).SetBytes(pubRaw[1:33]),
		Y:     new(big.Int).SetBytes(pubRaw[33:65]),
	}
	digest := sha256.Sum256([]byte(segs[0] + "." + segs[1]))
	r := new(big.Int).SetBytes(sigRaw[:32])
	s := new(big.Int).SetBytes(sigRaw[32:])
	if !ecdsa.Verify(ecdsaPub, digest[:], r, s) {
		t.Fatal("VAPID ES256 JWT signature failed verification")
	}
}

func TestEncryptRFC8291RoundTrip(t *testing.T) {
	subPriv, p256dh, authB64, authRaw := generateSubscriberKeys(t)
	plaintext := []byte(`{"title":"セッション完了","body":"タスクが完了しました","url":"/#chat/s/s-1"}`)

	encrypted, err := EncryptPayload(plaintext, p256dh, authB64)
	if err != nil {
		t.Fatalf("EncryptPayload: %v", err)
	}
	decrypted := decryptRFC8291(t, encrypted, subPriv, authRaw)
	if string(decrypted) != string(plaintext) {
		t.Fatalf("decrypted mismatch: got %q, want %q", string(decrypted), string(plaintext))
	}
}

// @owasp OWASP-A01-16, ASVS-V04-06
func TestValidateEndpointURLSSRFProtection(t *testing.T) {
	valid := []string{
		"https://fcm.googleapis.com/fcm/send/example-token",
		"https://updates.push.services.mozilla.com/wpush/v2/example",
		"https://web.push.apple.com/QExample",
		"https://wns2-bl2p.notify.windows.com/w/?token=abc",
	}
	for _, u := range valid {
		if err := ValidateEndpointURL(u, false); err != nil {
			t.Errorf("expected valid endpoint %q, got error: %v", u, err)
		}
	}

	blocked := []string{
		"",
		"http://fcm.googleapis.com/fcm/send/abc",
		"file:///etc/passwd",
		"javascript:alert(1)",
		"https://127.0.0.1/push",
		"https://localhost/push",
		"https://[::1]/push",
		"https://169.254.169.254/latest/meta-data/",
		"https://10.0.0.5/internal",
		"https://172.16.0.1/internal",
		"https://192.168.1.10/internal",
		"https://100.64.0.1/cgnat",
		"https://[fe80::1]/link-local",
		"https://[fd00::1]/ula",
		"https://user:pass@fcm.googleapis.com/send",
		"https://fcm.googleapis.com:8443/send",
		"https://fcm.googleapis.com/send#frag",
		"https://fcm.googleapis.com/" + strings.Repeat("a", 2100),
	}
	for _, u := range blocked {
		if err := ValidateEndpointURL(u, false); err == nil {
			t.Errorf("expected SSRF/invalid endpoint %q to be rejected, but succeeded", u)
		}
	}
}

func TestValidateSubscriptionKeys(t *testing.T) {
	_, p256dh, authB64, _ := generateSubscriberKeys(t)
	if err := ValidateSubscriptionKeys(p256dh, authB64); err != nil {
		t.Fatalf("expected valid keys, got: %v", err)
	}
	if err := ValidateSubscriptionKeys("not-valid", authB64); err == nil {
		t.Fatal("expected invalid p256dh to be rejected")
	}
	if err := ValidateSubscriptionKeys(p256dh, base64.RawURLEncoding.EncodeToString([]byte("short"))); err == nil {
		t.Fatal("expected short auth secret to be rejected")
	}
}

// @owasp OWASP-A01-16, ASVS-V04-06
func TestClientSendDeliveryExpiryAndRedirectBlocking(t *testing.T) {
	kp, err := GenerateVAPIDKeys("mailto:test@vibe-planet.example")
	if err != nil {
		t.Fatalf("GenerateVAPIDKeys: %v", err)
	}
	subPriv, p256dh, authB64, authRaw := generateSubscriberKeys(t)

	var gotAuth, gotEncoding, gotUrgency string
	var gotBody []byte
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			gotAuth = r.Header.Get("Authorization")
			gotEncoding = r.Header.Get("Content-Encoding")
			gotUrgency = r.Header.Get("Urgency")
			gotBody, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusCreated)
		case "/gone":
			w.WriteHeader(http.StatusGone)
		case "/redirect":
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer ts.Close()

	// Default production client MUST reject local httptest server (SSRF defense)
	prodClient := NewClient(kp)
	if err := prodClient.Send(context.Background(), Subscription{
		Endpoint: ts.URL + "/ok",
		P256DH:   p256dh,
		Auth:     authB64,
	}, []byte(`{"title":"blocked"}`), SendOptions{Urgency: "high"}); err == nil {
		t.Fatal("expected production client to block loopback push endpoint")
	}

	// Test client allowing loopback for delivery verification
	testClient := NewClientWithLoopbackForTest(kp)
	payload := []byte(`{"title":"承認待ち","body":"bash 実行の承認が必要です"}`)
	if err := testClient.Send(context.Background(), Subscription{
		Endpoint: ts.URL + "/ok",
		P256DH:   p256dh,
		Auth:     authB64,
	}, payload, SendOptions{TTL: 3600, Urgency: "high"}); err != nil {
		t.Fatalf("Send /ok failed: %v", err)
	}
	if !strings.HasPrefix(gotAuth, "vapid t=") || gotEncoding != "aes128gcm" || gotUrgency != "high" {
		t.Fatalf("unexpected headers: auth=%q encoding=%q urgency=%q", gotAuth, gotEncoding, gotUrgency)
	}
	plain := decryptRFC8291(t, gotBody, subPriv, authRaw)
	if string(plain) != string(payload) {
		t.Fatalf("decrypted push payload mismatch: got %q want %q", string(plain), string(payload))
	}

	// 410 Gone returns ErrSubscriptionExpired
	err = testClient.Send(context.Background(), Subscription{
		Endpoint: ts.URL + "/gone",
		P256DH:   p256dh,
		Auth:     authB64,
	}, payload, SendOptions{})
	if !errors.Is(err, ErrSubscriptionExpired) {
		t.Fatalf("expected ErrSubscriptionExpired for 410 Gone, got %v", err)
	}

	// Redirect must be blocked (never followed to metadata IP)
	err = testClient.Send(context.Background(), Subscription{
		Endpoint: ts.URL + "/redirect",
		P256DH:   p256dh,
		Auth:     authB64,
	}, payload, SendOptions{})
	if err == nil {
		t.Fatal("expected redirect response to be rejected")
	}
}
