package webpush

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/elda27/vibe-planet/internal/config"
	vpcrypto "github.com/elda27/vibe-planet/internal/crypto"
	"github.com/elda27/vibe-planet/internal/netproxy"
	"golang.org/x/crypto/hkdf"
)

var (
	// ErrSubscriptionExpired indicates the push service returned 404 or 410 and the subscription must be removed.
	ErrSubscriptionExpired = errors.New("push subscription expired or gone")
	// ErrInvalidEndpoint indicates the push subscription endpoint failed SSRF/format validation.
	ErrInvalidEndpoint = errors.New("invalid or disallowed push endpoint")
	// ErrInvalidSubscriptionKeys indicates invalid p256dh or auth keys.
	ErrInvalidSubscriptionKeys = errors.New("invalid push subscription keys")
)

const (
	maxEndpointURLLength = 2048
	maxPushPayloadBytes  = 3800
	defaultRecordSize    = 4096
	defaultTTLSeconds    = 86400
)

// VAPIDKeys holds an ECDSA P-256 VAPID keypair for RFC 8292 authentication.
type VAPIDKeys struct {
	PublicKey  string // 65-byte uncompressed point, base64url (no padding)
	Subject    string // mailto:... or https://...
	privateKey *ecdsa.PrivateKey
}

// Subscription holds the browser PushSubscription endpoint and encryption keys.
type Subscription struct {
	Endpoint string
	P256DH   string
	Auth     string
}

// SendOptions configures delivery headers for a Web Push request.
type SendOptions struct {
	TTL     int    // seconds; defaults to 86400
	Urgency string // "very-low", "low", "normal", "high"
	Topic   string // optional deduplication topic
}

// GenerateVAPIDKeys creates a fresh ECDSA P-256 VAPID keypair.
func GenerateVAPIDKeys(subject string) (*VAPIDKeys, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate vapid p256 key: %w", err)
	}
	pubBytes := encodeUncompressedP256PublicKey(&priv.PublicKey)
	sub := normalizeVAPIDSubject(subject)
	return &VAPIDKeys{
		PublicKey:  base64.RawURLEncoding.EncodeToString(pubBytes),
		Subject:    sub,
		privateKey: priv,
	}, nil
}

func normalizeVAPIDSubject(subject string) string {
	s := strings.TrimSpace(subject)
	if strings.HasPrefix(s, "mailto:") || strings.HasPrefix(s, "https://") {
		return s
	}
	return "mailto:notifications@vibe-planet.local"
}

func encodeUncompressedP256PublicKey(pub *ecdsa.PublicKey) []byte {
	out := make([]byte, 65)
	out[0] = 0x04
	pub.X.FillBytes(out[1:33])
	pub.Y.FillBytes(out[33:65])
	return out
}

// EncryptPrivateKey encrypts the raw 32-byte P-256 scalar with AES-256-GCM for DB storage.
func (k *VAPIDKeys) EncryptPrivateKey(masterKey [32]byte) ([]byte, error) {
	if k == nil || k.privateKey == nil {
		return nil, errors.New("vapid private key is nil")
	}
	raw := make([]byte, 32)
	k.privateKey.D.FillBytes(raw)
	return vpcrypto.Encrypt(masterKey, raw)
}

// LoadVAPIDKeys decrypts a persisted VAPID private key and validates it against pubB64.
func LoadVAPIDKeys(pubB64, subject string, encryptedPriv []byte, masterKey [32]byte) (*VAPIDKeys, error) {
	rawPriv, err := vpcrypto.Decrypt(masterKey, encryptedPriv)
	if err != nil {
		return nil, fmt.Errorf("decrypt vapid private key: %w", err)
	}
	if len(rawPriv) != 32 {
		return nil, errors.New("invalid vapid private key length")
	}
	ecdhPriv, err := ecdh.P256().NewPrivateKey(rawPriv)
	if err != nil {
		return nil, fmt.Errorf("parse vapid p256 private key: %w", err)
	}
	pubBytes := ecdhPriv.PublicKey().Bytes()
	derivedPubB64 := base64.RawURLEncoding.EncodeToString(pubBytes)
	if pubB64 != "" && pubB64 != derivedPubB64 {
		return nil, errors.New("vapid public key does not match decrypted private key")
	}
	priv := &ecdsa.PrivateKey{
		PublicKey: ecdsa.PublicKey{
			Curve: elliptic.P256(),
			X:     new(big.Int).SetBytes(pubBytes[1:33]),
			Y:     new(big.Int).SetBytes(pubBytes[33:65]),
		},
		D: new(big.Int).SetBytes(rawPriv),
	}
	return &VAPIDKeys{
		PublicKey:  derivedPubB64,
		Subject:    normalizeVAPIDSubject(subject),
		privateKey: priv,
	}, nil
}

// BuildAuthorizationHeader creates an RFC 8292 `Authorization: vapid t=<jwt>, k=<pub>` header.
func (k *VAPIDKeys) BuildAuthorizationHeader(endpoint string, now time.Time) (string, error) {
	if k == nil || k.privateKey == nil {
		return "", errors.New("vapid keys not initialized")
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("%w: invalid endpoint URL", ErrInvalidEndpoint)
	}
	aud := u.Scheme + "://" + u.Host

	headerJSON := `{"typ":"JWT","alg":"ES256"}`
	claimsBytes, err := json.Marshal(struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub"`
	}{
		Aud: aud,
		Exp: now.Add(12 * time.Hour).Unix(),
		Sub: k.Subject,
	})
	if err != nil {
		return "", err
	}

	signingInput := base64.RawURLEncoding.EncodeToString([]byte(headerJSON)) + "." +
		base64.RawURLEncoding.EncodeToString(claimsBytes)
	digest := sha256.Sum256([]byte(signingInput))

	r, s, err := ecdsa.Sign(rand.Reader, k.privateKey, digest[:])
	if err != nil {
		return "", fmt.Errorf("sign vapid jwt: %w", err)
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])

	jwtToken := signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
	return fmt.Sprintf("vapid t=%s, k=%s", jwtToken, k.PublicKey), nil
}

func decodeBase64URL(s string) ([]byte, error) {
	trimmed := strings.TrimSpace(s)
	trimmed = strings.TrimRight(trimmed, "=")
	return base64.RawURLEncoding.DecodeString(trimmed)
}

// ValidateSubscriptionKeys verifies that p256dh is a valid 65-byte uncompressed P-256 point
// and auth is a valid 16-byte Web Push authentication secret.
func ValidateSubscriptionKeys(p256dhB64, authB64 string) error {
	pubBytes, err := decodeBase64URL(p256dhB64)
	if err != nil || len(pubBytes) != 65 || pubBytes[0] != 0x04 {
		return fmt.Errorf("%w: p256dh must be a 65-byte uncompressed P-256 public key", ErrInvalidSubscriptionKeys)
	}
	if _, err := ecdh.P256().NewPublicKey(pubBytes); err != nil {
		return fmt.Errorf("%w: invalid p256dh curve point", ErrInvalidSubscriptionKeys)
	}
	authBytes, err := decodeBase64URL(authB64)
	if err != nil || len(authBytes) != 16 {
		return fmt.Errorf("%w: auth must be 16 bytes", ErrInvalidSubscriptionKeys)
	}
	return nil
}

// EncryptPayload encrypts plaintext according to RFC 8291 (Message Encryption for Web Push)
// and RFC 8188 (aes128gcm content coding).
func EncryptPayload(plaintext []byte, p256dhB64, authB64 string) ([]byte, error) {
	if len(plaintext) > maxPushPayloadBytes {
		return nil, fmt.Errorf("push payload exceeds maximum length (%d bytes)", maxPushPayloadBytes)
	}
	subPubBytes, err := decodeBase64URL(p256dhB64)
	if err != nil || len(subPubBytes) != 65 || subPubBytes[0] != 0x04 {
		return nil, fmt.Errorf("%w: invalid p256dh key", ErrInvalidSubscriptionKeys)
	}
	subPub, err := ecdh.P256().NewPublicKey(subPubBytes)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid p256dh point", ErrInvalidSubscriptionKeys)
	}
	authSecret, err := decodeBase64URL(authB64)
	if err != nil || len(authSecret) != 16 {
		return nil, fmt.Errorf("%w: invalid auth secret", ErrInvalidSubscriptionKeys)
	}

	asPriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate ephemeral p256 key: %w", err)
	}
	asPubBytes := asPriv.PublicKey().Bytes()

	ecdhSecret, err := asPriv.ECDH(subPub)
	if err != nil {
		return nil, fmt.Errorf("ecdh shared secret: %w", err)
	}

	salt := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, fmt.Errorf("generate salt: %w", err)
	}

	// RFC 8291 Section 3.3:
	// PRK_key = HMAC-SHA-256(auth_secret, ecdh_secret)
	// key_info = "WebPush: info" || 0x00 || ua_public || as_public
	// IKM = HKDF-Expand(PRK_key, key_info, 32)
	prkKey := hkdf.Extract(sha256.New, ecdhSecret, authSecret)
	keyInfo := make([]byte, 0, len("WebPush: info\x00")+len(subPubBytes)+len(asPubBytes))
	keyInfo = append(keyInfo, "WebPush: info\x00"...)
	keyInfo = append(keyInfo, subPubBytes...)
	keyInfo = append(keyInfo, asPubBytes...)
	ikm := make([]byte, 32)
	if _, err := io.ReadFull(hkdf.Expand(sha256.New, prkKey, keyInfo), ikm); err != nil {
		return nil, fmt.Errorf("hkdf expand ikm: %w", err)
	}

	// RFC 8188 Section 2.2-2.3:
	prk := hkdf.Extract(sha256.New, ikm, salt)
	cek := make([]byte, 16)
	if _, err := io.ReadFull(hkdf.Expand(sha256.New, prk, []byte("Content-Encoding: aes128gcm\x00")), cek); err != nil {
		return nil, fmt.Errorf("hkdf expand cek: %w", err)
	}
	nonce := make([]byte, 12)
	if _, err := io.ReadFull(hkdf.Expand(sha256.New, prk, []byte("Content-Encoding: nonce\x00")), nonce); err != nil {
		return nil, fmt.Errorf("hkdf expand nonce: %w", err)
	}

	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, fmt.Errorf("aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("aes gcm: %w", err)
	}

	record := make([]byte, len(plaintext)+1)
	copy(record, plaintext)
	record[len(plaintext)] = 0x02 // RFC 8188 final record delimiter

	ciphertext := gcm.Seal(nil, nonce, record, nil)

	// RFC 8188 content coding header: salt(16) || rs(4 BE) || idlen(1) || keyid(65) || ciphertext
	out := make([]byte, 0, 16+4+1+len(asPubBytes)+len(ciphertext))
	out = append(out, salt...)
	var rsBuf [4]byte
	binary.BigEndian.PutUint32(rsBuf[:], defaultRecordSize)
	out = append(out, rsBuf[:]...)
	out = append(out, byte(len(asPubBytes)))
	out = append(out, asPubBytes...)
	out = append(out, ciphertext...)
	return out, nil
}

func isBlockedPushIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
		// CGNAT 100.64.0.0/10 (includes cloud metadata 100.100.100.200)
		if ip[0] == 100 && ip[1] >= 64 && ip[1] <= 127 {
			return true
		}
	}
	if ip.IsUnspecified() || ip.IsLoopback() || ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsInterfaceLocalMulticast() {
		return true
	}
	if ip.Equal(net.ParseIP("fd00:ec2::254")) {
		return true
	}
	return false
}

// ValidateEndpointURL enforces strict SSRF protection on browser-supplied Web Push endpoints.
func ValidateEndpointURL(raw string, allowLoopbackForTest bool) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > maxEndpointURLLength {
		return fmt.Errorf("%w: empty or oversized endpoint", ErrInvalidEndpoint)
	}
	if strings.ContainsAny(trimmed, "\r\n\x00") {
		return fmt.Errorf("%w: control characters in endpoint", ErrInvalidEndpoint)
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidEndpoint, err)
	}
	if u.User != nil {
		return fmt.Errorf("%w: credentials not allowed in endpoint", ErrInvalidEndpoint)
	}
	if u.Fragment != "" {
		return fmt.Errorf("%w: fragment not allowed in endpoint", ErrInvalidEndpoint)
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return fmt.Errorf("%w: missing host", ErrInvalidEndpoint)
	}

	if allowLoopbackForTest {
		if u.Scheme != "http" && u.Scheme != "https" {
			return fmt.Errorf("%w: unsupported scheme %q", ErrInvalidEndpoint, u.Scheme)
		}
		return nil
	}

	if u.Scheme != "https" {
		return fmt.Errorf("%w: only https endpoints are permitted", ErrInvalidEndpoint)
	}
	if p := u.Port(); p != "" && p != "443" {
		return fmt.Errorf("%w: only standard port 443 is permitted", ErrInvalidEndpoint)
	}
	if netproxy.IsInternalHostname(host) {
		return fmt.Errorf("%w: internal hostname rejected", ErrInvalidEndpoint)
	}
	if ip := net.ParseIP(host); ip != nil && isBlockedPushIP(ip) {
		return fmt.Errorf("%w: non-public IP rejected", ErrInvalidEndpoint)
	}
	return nil
}

// EndpointHost returns a redacted display host for UI device lists.
func EndpointHost(endpoint string) string {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// Client delivers encrypted RFC 8291 Web Push messages with VAPID auth and SSRF-safe dialing.
type Client struct {
	vapid         *VAPIDKeys
	httpClient    *http.Client
	allowLoopback bool
}

// NewClient constructs a production SSRF-hardened Web Push client honoring outbound proxy env vars.
func NewClient(vapid *VAPIDKeys) *Client {
	return newClient(vapid, false, nil, nil)
}

// NewClientWithProxyManager constructs a production SSRF-hardened Web Push client wired to
// a hot-reloadable enterprise outbound proxy manager.
func NewClientWithProxyManager(vapid *VAPIDKeys, proxyMgr *netproxy.Manager) *Client {
	return newClient(vapid, false, proxyMgr, nil)
}

// NewClientWithProxyManagerAndTLSForTest constructs a Web Push client wired to proxyMgr with
// a custom TLS config (for unit tests verifying HTTPS CONNECT tunneling against local httptest backends).
func NewClientWithProxyManagerAndTLSForTest(vapid *VAPIDKeys, proxyMgr *netproxy.Manager, tlsCfg *tls.Config) *Client {
	return newClient(vapid, false, proxyMgr, tlsCfg)
}

// NewClientWithLoopbackForTest constructs a client permitting loopback httptest servers in unit tests.
func NewClientWithLoopbackForTest(vapid *VAPIDKeys) *Client {
	return newClient(vapid, true, nil, nil)
}

func newClient(vapid *VAPIDKeys, allowLoopback bool, proxyMgr *netproxy.Manager, tlsCfg *tls.Config) *Client {
	var rt http.RoundTripper
	if allowLoopback {
		directCfg := config.OutboundProxyConfig{Mode: config.ProxyModeDirect}
		rt = netproxy.NewSafeTransport(netproxy.SafeTransportOptions{
			Service:      netproxy.ServiceWebPush,
			StaticConfig: &directCfg,
			Policy: netproxy.TargetPolicy{
				AllowLoopbackDirect: true,
			},
			TLSClientConfig:     tlsCfg,
			MaxIdleConns:        16,
			IdleConnTimeout:     30 * time.Second,
			TLSHandshakeTimeout: 8 * time.Second,
			DialTimeout:         8 * time.Second,
		})
	} else {
		rt = netproxy.NewSafeTransport(netproxy.SafeTransportOptions{
			Service:             netproxy.ServiceWebPush,
			Manager:             proxyMgr,
			Policy:              netproxy.StrictExternalPolicy(443),
			TLSClientConfig:     tlsCfg,
			MaxIdleConns:        16,
			IdleConnTimeout:     30 * time.Second,
			TLSHandshakeTimeout: 8 * time.Second,
			DialTimeout:         8 * time.Second,
		})
	}
	return &Client{
		vapid:         vapid,
		allowLoopback: allowLoopback,
		httpClient: &http.Client{
			Timeout:   10 * time.Second,
			Transport: rt,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return errors.New("redirects are disallowed for web push endpoints")
			},
		},
	}
}

func (c *Client) PublicKey() string {
	if c == nil || c.vapid == nil {
		return ""
	}
	return c.vapid.PublicKey
}

func (c *Client) Send(ctx context.Context, sub Subscription, payload []byte, opts SendOptions) error {
	if c == nil || c.vapid == nil {
		return errors.New("web push client not configured")
	}
	if err := ValidateEndpointURL(sub.Endpoint, c.allowLoopback); err != nil {
		return err
	}
	body, err := EncryptPayload(payload, sub.P256DH, sub.Auth)
	if err != nil {
		return err
	}
	authHeader, err := c.vapid.BuildAuthorizationHeader(sub.Endpoint, time.Now())
	if err != nil {
		return err
	}

	ttl := opts.TTL
	if ttl <= 0 {
		ttl = defaultTTLSeconds
	}
	urgency := opts.Urgency
	switch urgency {
	case "very-low", "low", "normal", "high":
	default:
		urgency = "normal"
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", authHeader)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", strconv.Itoa(ttl))
	req.Header.Set("Urgency", urgency)
	if topic := strings.TrimSpace(opts.Topic); topic != "" && len(topic) <= 32 {
		req.Header.Set("Topic", topic)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("web push http request: %s", netproxy.RedactError(err))
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return fmt.Errorf("%w (HTTP %d)", ErrSubscriptionExpired, resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("push service rejected request with HTTP %d", resp.StatusCode)
	}
	return nil
}
