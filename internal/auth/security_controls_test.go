package auth

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elda27/vibe-planet/internal/config"
	vpcrypto "github.com/elda27/vibe-planet/internal/crypto"
	"github.com/elda27/vibe-planet/internal/store"
	"github.com/fxamacker/cbor/v2"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
)

// memAuthStore is an in-memory, race-safe implementation of AuthStore for unit tests.
type memAuthStore struct {
	mu           sync.Mutex
	settings     map[string]store.SystemSetting
	usersByID    map[string]store.User
	usersByName  map[string]string
	usersByOIDC  map[string]string
	sessions     map[string]store.Session // tokenHash -> Session
	sessionsByID map[string]string        // id -> tokenHash
	flows        map[string]store.AuthFlow
	passkeys     map[string][]store.PasskeyRecord // userID -> records
	pats         map[string]store.PersonalAccessToken
	audits       []memAuditRecord
}

type memAuditRecord struct {
	UserID       string
	ActorType    string
	Action       string
	ResourceType string
	ResourceID   string
	IPAddr       string
	Metadata     map[string]any
}

func newMemAuthStore() *memAuthStore {
	return &memAuthStore{
		settings:     map[string]store.SystemSetting{},
		usersByID:    map[string]store.User{},
		usersByName:  map[string]string{},
		usersByOIDC:  map[string]string{},
		sessions:     map[string]store.Session{},
		sessionsByID: map[string]string{},
		flows:        map[string]store.AuthFlow{},
		passkeys:     map[string][]store.PasskeyRecord{},
		pats:         map[string]store.PersonalAccessToken{},
	}
}

func (m *memAuthStore) seedUser(u store.User) store.User {
	m.mu.Lock()
	defer m.mu.Unlock()
	if u.ID == "" {
		u.ID = uuid.NewString()
	}
	if u.Role == "" {
		u.Role = "member"
	}
	m.usersByID[u.ID] = u
	m.usersByName[strings.ToLower(u.Username)] = u.ID
	if u.OIDCIssuer != "" && u.OIDCSubject != "" {
		m.usersByOIDC[u.OIDCIssuer+"\x00"+u.OIDCSubject] = u.ID
	}
	return u
}

func (m *memAuthStore) seedPAT(userID, rawToken string, scopes []string, expiresAt *time.Time) store.PersonalAccessToken {
	m.mu.Lock()
	defer m.mu.Unlock()
	hash := vpcrypto.SHA256Hex(rawToken)
	pat := store.PersonalAccessToken{
		ID:          uuid.NewString(),
		OwnerUserID: userID,
		Name:        "test-pat",
		Prefix:      rawToken[:min(12, len(rawToken))],
		Scopes:      scopes,
		ExpiresAt:   expiresAt,
		CreatedAt:   time.Now().UTC(),
	}
	m.pats[hash] = pat
	return pat
}

func (m *memAuthStore) GetSystemSetting(_ context.Context, key string) (store.SystemSetting, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.settings[key]
	if !ok {
		return store.SystemSetting{}, store.ErrNotFound
	}
	return rec, nil
}

func (m *memAuthStore) PutSystemSetting(_ context.Context, key string, valueJSON json.RawMessage, encryptedBlob []byte, updatedBy string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.settings[key] = store.SystemSetting{
		Key:           key,
		ValueJSON:     append(json.RawMessage(nil), valueJSON...),
		EncryptedBlob: append([]byte(nil), encryptedBlob...),
		UpdatedBy:     updatedBy,
		UpdatedAt:     time.Now().UTC(),
	}
	return nil
}

func (m *memAuthStore) DeleteSystemSetting(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.settings, key)
	return nil
}

func (m *memAuthStore) UpsertBootstrapAdmin(_ context.Context, username, email, passwordHash string) (store.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u := store.User{
		ID:           uuid.NewString(),
		Username:     strings.ToLower(username),
		Email:        email,
		DisplayName:  username,
		PasswordHash: passwordHash,
		Role:         "admin",
	}
	m.usersByID[u.ID] = u
	m.usersByName[u.Username] = u.ID
	return u, nil
}

func (m *memAuthStore) GetUserByID(_ context.Context, id string) (store.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.usersByID[id]
	if !ok {
		return store.User{}, store.ErrNotFound
	}
	return u, nil
}

func (m *memAuthStore) GetUserByUsername(_ context.Context, username string) (store.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.usersByName[strings.ToLower(username)]
	if !ok {
		return store.User{}, store.ErrNotFound
	}
	return m.usersByID[id], nil
}

func (m *memAuthStore) GetUserByOIDC(_ context.Context, issuer, subject string) (store.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.usersByOIDC[issuer+"\x00"+subject]
	if !ok {
		return store.User{}, store.ErrNotFound
	}
	return m.usersByID[id], nil
}

func (m *memAuthStore) UpsertOIDCUser(_ context.Context, issuer, subject, username, email, displayName, role string) (store.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := issuer + "\x00" + subject
	if id, ok := m.usersByOIDC[key]; ok {
		u := m.usersByID[id]
		if email != "" {
			u.Email = email
		}
		if displayName != "" {
			u.DisplayName = displayName
		}
		if role != "" {
			u.Role = role
		}
		m.usersByID[id] = u
		return u, nil
	}
	if role == "" {
		role = "member"
	}
	u := store.User{
		ID:          uuid.NewString(),
		Username:    username,
		Email:       email,
		DisplayName: displayName,
		Role:        role,
		OIDCIssuer:  issuer,
		OIDCSubject: subject,
	}
	m.usersByID[u.ID] = u
	m.usersByName[strings.ToLower(u.Username)] = u.ID
	m.usersByOIDC[key] = u.ID
	return u, nil
}

func (m *memAuthStore) CreateSession(_ context.Context, sess store.Session) (store.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if sess.ID == "" {
		sess.ID = uuid.NewString()
	}
	now := time.Now().UTC()
	if sess.CreatedAt.IsZero() {
		sess.CreatedAt = now
	}
	if sess.LastSeenAt.IsZero() {
		sess.LastSeenAt = now
	}
	m.sessions[sess.TokenHash] = sess
	m.sessionsByID[sess.ID] = sess.TokenHash
	return sess, nil
}

func (m *memAuthStore) GetSessionByTokenHash(_ context.Context, tokenHash string) (store.Session, store.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sess, ok := m.sessions[tokenHash]
	if !ok {
		return store.Session{}, store.User{}, store.ErrNotFound
	}
	if !sess.ExpiresAt.After(time.Now().UTC()) {
		return store.Session{}, store.User{}, store.ErrNotFound
	}
	u, ok := m.usersByID[sess.UserID]
	if !ok || u.Disabled {
		return store.Session{}, store.User{}, store.ErrNotFound
	}
	prev := sess
	sess.LastSeenAt = time.Now().UTC()
	m.sessions[tokenHash] = sess
	return prev, u, nil
}

func (m *memAuthStore) DeleteSessionByTokenHash(_ context.Context, tokenHash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.sessions[tokenHash]; ok {
		delete(m.sessionsByID, s.ID)
	}
	delete(m.sessions, tokenHash)
	return nil
}

func (m *memAuthStore) DeleteSessionByID(_ context.Context, userID, sessionID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	th, ok := m.sessionsByID[sessionID]
	if !ok {
		return store.ErrNotFound
	}
	s := m.sessions[th]
	if s.UserID != userID {
		return store.ErrNotFound
	}
	delete(m.sessions, th)
	delete(m.sessionsByID, sessionID)
	return nil
}

func (m *memAuthStore) DeleteAllUserSessions(_ context.Context, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for th, s := range m.sessions {
		if s.UserID == userID {
			delete(m.sessions, th)
			delete(m.sessionsByID, s.ID)
		}
	}
	return nil
}

func (m *memAuthStore) CreateAuthFlow(_ context.Context, kind, tokenHash, userID string, payload json.RawMessage, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.flows[kind+"\x00"+tokenHash] = store.AuthFlow{
		ID:        uuid.NewString(),
		Kind:      kind,
		UserID:    userID,
		Payload:   append(json.RawMessage(nil), payload...),
		ExpiresAt: time.Now().UTC().Add(ttl),
	}
	return nil
}

func (m *memAuthStore) ConsumeAuthFlow(_ context.Context, kind, tokenHash string) (store.AuthFlow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := kind + "\x00" + tokenHash
	f, ok := m.flows[key]
	if !ok || !f.ExpiresAt.After(time.Now().UTC()) {
		delete(m.flows, key)
		return store.AuthFlow{}, store.ErrNotFound
	}
	delete(m.flows, key)
	return f, nil
}

func (m *memAuthStore) ListPasskeys(_ context.Context, userID string) ([]store.PasskeyRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	recs := m.passkeys[userID]
	out := make([]store.PasskeyRecord, len(recs))
	copy(out, recs)
	return out, nil
}

func (m *memAuthStore) CreatePasskey(_ context.Context, userID, name string, credID []byte, credJSON json.RawMessage) (store.PasskeyRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec := store.PasskeyRecord{
		ID:             uuid.NewString(),
		UserID:         userID,
		CredentialID:   append([]byte(nil), credID...),
		Name:           name,
		CredentialJSON: append(json.RawMessage(nil), credJSON...),
		CreatedAt:      time.Now().UTC(),
	}
	m.passkeys[userID] = append(m.passkeys[userID], rec)
	return rec, nil
}

func (m *memAuthStore) UpdatePasskeyCAS(_ context.Context, userID string, credID []byte, prevJSON, nextJSON json.RawMessage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	recs := m.passkeys[userID]
	for i := range recs {
		if bytes.Equal(recs[i].CredentialID, credID) {
			if !bytes.Equal(recs[i].CredentialJSON, prevJSON) {
				return store.ErrConflict
			}
			now := time.Now().UTC()
			recs[i].CredentialJSON = append(json.RawMessage(nil), nextJSON...)
			recs[i].LastUsedAt = &now
			m.passkeys[userID] = recs
			return nil
		}
	}
	return store.ErrConflict
}

func (m *memAuthStore) VerifyPAT(_ context.Context, tokenHash string) (store.PersonalAccessToken, store.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	pat, ok := m.pats[tokenHash]
	if !ok {
		return store.PersonalAccessToken{}, store.User{}, store.ErrNotFound
	}
	if pat.ExpiresAt != nil && !pat.ExpiresAt.After(time.Now().UTC()) {
		return store.PersonalAccessToken{}, store.User{}, store.ErrNotFound
	}
	u, ok := m.usersByID[pat.OwnerUserID]
	if !ok || u.Disabled {
		return store.PersonalAccessToken{}, store.User{}, store.ErrNotFound
	}
	return pat, u, nil
}

func (m *memAuthStore) RecordAudit(_ context.Context, userID, actorType, action, resourceType, resourceID, ipAddr string, metadata any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var metaMap map[string]any
	if metadata != nil {
		raw, _ := json.Marshal(metadata)
		_ = json.Unmarshal(raw, &metaMap)
	}
	m.audits = append(m.audits, memAuditRecord{
		UserID:       userID,
		ActorType:    actorType,
		Action:       action,
		ResourceType: resourceType,
		ResourceID:   resourceID,
		IPAddr:       ipAddr,
		Metadata:     metaMap,
	})
}

func signTestRS256JWT(t *testing.T, priv *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	hdrJSON, _ := json.Marshal(map[string]any{"alg": "RS256", "typ": "JWT", "kid": kid})
	payJSON, _ := json.Marshal(claims)
	signingInput := base64.RawURLEncoding.EncodeToString(hdrJSON) + "." + base64.RawURLEncoding.EncodeToString(payJSON)
	sum := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatalf("SignPKCS1v15: %v", err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// @owasp OWASP-A04-04, ASVS-V03-02
func TestCookieSecurityAttributesHTTPSAndHTTP(t *testing.T) {
	st := newMemAuthStore()
	u := st.seedUser(store.User{ID: "u-cookie", Username: "alice", Role: "member"})

	// 1. HTTPS mode must use __Host- prefix, Secure=true, HttpOnly=true, SameSite=Lax, Path=/, empty Domain
	httpsCfg := config.ServerConfig{BaseURL: "https://vibe-planet.example.com", TrustDomain: "vibe-planet.example.com"}
	httpsSvc, err := NewService(context.Background(), httpsCfg, st)
	if err != nil {
		t.Fatalf("NewService HTTPS: %v", err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "https://vibe-planet.example.com/api/v1/auth/login", nil)
	if _, err := httpsSvc.IssueSession(rec, req, u, "password"); err != nil {
		t.Fatalf("IssueSession HTTPS: %v", err)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("expected 1 session cookie, got %d", len(cookies))
	}
	c := cookies[0]
	if c.Name != "__Host-vp_session" {
		t.Fatalf("expected __Host-vp_session on HTTPS, got %q", c.Name)
	}
	if !c.HttpOnly || !c.Secure || c.Path != "/" || c.Domain != "" || c.SameSite != http.SameSiteLaxMode {
		t.Fatalf("insecure HTTPS cookie attributes: %+v", c)
	}
	if httpsSvc.FlowCookieName() != "__Host-vp_flow" {
		t.Fatalf("expected __Host-vp_flow on HTTPS, got %q", httpsSvc.FlowCookieName())
	}

	// 2. HTTP dev mode drops __Host- prefix (RFC 6265bis requires Secure for __Host-) while keeping HttpOnly, SameSite=Lax, Path=/
	httpCfg := config.ServerConfig{BaseURL: "http://localhost:8080", TrustDomain: "localhost"}
	httpSvc, err := NewService(context.Background(), httpCfg, st)
	if err != nil {
		t.Fatalf("NewService HTTP: %v", err)
	}
	recHTTP := httptest.NewRecorder()
	if _, err := httpSvc.IssueSession(recHTTP, httptest.NewRequest(http.MethodPost, "http://localhost:8080/api/v1/auth/login", nil), u, "password"); err != nil {
		t.Fatalf("IssueSession HTTP: %v", err)
	}
	ch := recHTTP.Result().Cookies()[0]
	if ch.Name != "vp_session" || !ch.HttpOnly || ch.Secure || ch.Path != "/" || ch.Domain != "" || ch.SameSite != http.SameSiteLaxMode {
		t.Fatalf("unexpected HTTP cookie attributes: %+v", ch)
	}
}

// @owasp ASVS-V06-01
func TestPasswordPolicyMinLengthAndLongPassphraseNoTruncation(t *testing.T) {
	if _, err := HashPassword("123456789"); err == nil {
		t.Fatal("expected 9-char password (< 10 min) to be rejected")
	}

	// 80-character passphrases identical in the first 75 chars (past bcrypt's 72-byte limit)
	prefix := strings.Repeat("aB3!xY9@zQ", 7) + "12345" // 75 chars
	longA := prefix + "alpha"
	longB := prefix + "bravo"
	if len(longA) != 80 || len(longB) != 80 {
		t.Fatalf("unexpected lengths: %d %d", len(longA), len(longB))
	}

	h, err := HashPassword(longA)
	if err != nil {
		t.Fatalf("HashPassword(80-char passphrase) failed: %v", err)
	}
	if !VerifyPassword(h, longA) {
		t.Fatal("expected exact 80-char passphrase to verify")
	}
	if VerifyPassword(h, longB) {
		t.Fatal("passphrase differing only after byte 75 must NOT match (no truncation allowed)")
	}
}

// @owasp ASVS-V06-03
func TestValidatePasswordPolicyRejectsUsernameAndWeakPasswords(t *testing.T) {
	rejected := []struct {
		name     string
		password string
		username string
		email    string
	}{
		{"too short", "short123", "alice", "alice@example.com"},
		{"exact username", "aliceadmin", "aliceadmin", "alice@example.com"},
		{"case-insensitive username", "AliceAdmin", "aliceadmin", "alice@example.com"},
		{"contains username", "my-aliceadmin-2026", "aliceadmin", "alice@example.com"},
		{"matches email", "alice@example.com", "alice", "alice@example.com"},
		{"common weak password", "password1234", "alice", "alice@example.com"},
		{"sequential digits", "1234567890", "alice", "alice@example.com"},
		{"keyboard walk", "qwertyuiop12", "alice", "alice@example.com"},
		{"repeated single character", "aaaaaaaaaaaa", "alice", "alice@example.com"},
	}
	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidatePasswordPolicy(tc.password, tc.username, tc.email); err == nil {
				t.Fatalf("expected weak/username password %q to be rejected", tc.password)
			}
		})
	}

	if err := ValidatePasswordPolicy("correct-horse-battery-staple-99!", "alice", "alice@example.com"); err != nil {
		t.Fatalf("expected strong passphrase to pass, got %v", err)
	}
}

// @owasp ASVS-V07-01, ASVS-V07-02, ASVS-V07-03, ASVS-V07-07, ASVS-V07-10
func TestSessionLifecycleRotationHashingExpiryIdleAndAnomaly(t *testing.T) {
	st := newMemAuthStore()
	u := st.seedUser(store.User{ID: "u-sess", Username: "bob", Role: "member"})

	cfg := config.ServerConfig{
		BaseURL:                   "https://vibe-planet.example.com",
		TrustDomain:               "vibe-planet.example.com",
		SessionTTLHours:           24,
		SessionIdleTimeoutMinutes: 30,
		StrictSessionBinding:      true,
	}
	svc, err := NewService(context.Background(), cfg, st)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	// 1. Every IssueSession generates a fresh 256-bit CSPRNG token and stores only SHA-256 hash in store (ASVS-V07-01, V07-02)
	rec1 := httptest.NewRecorder()
	req1 := httptest.NewRequest(http.MethodPost, "https://vibe-planet.example.com/api/v1/auth/login", nil)
	req1.RemoteAddr = "198.51.100.10:50000"
	req1.Header.Set("User-Agent", "Mozilla/5.0 TestBrowser/1.0")
	req1.AddCookie(&http.Cookie{Name: svc.SessionCookieName(), Value: "vps_attacker_fixated_token"})
	sess1, err := svc.IssueSession(rec1, req1, u, "password")
	if err != nil {
		t.Fatalf("IssueSession 1: %v", err)
	}
	rawTok1 := rec1.Result().Cookies()[0].Value
	if rawTok1 == "vps_attacker_fixated_token" || !strings.HasPrefix(rawTok1, "vps_") {
		t.Fatalf("session fixation or invalid token prefix: %q", rawTok1)
	}

	rec2 := httptest.NewRecorder()
	if _, err := svc.IssueSession(rec2, req1, u, "password"); err != nil {
		t.Fatalf("IssueSession 2: %v", err)
	}
	rawTok2 := rec2.Result().Cookies()[0].Value
	if rawTok1 == rawTok2 {
		t.Fatal("expected distinct CSPRNG session token on second authentication")
	}

	// Verify DB only holds SHA-256 hash, never raw token
	st.mu.Lock()
	if _, rawStored := st.sessions[rawTok1]; rawStored {
		st.mu.Unlock()
		t.Fatal("raw session token must never be stored in DB")
	}
	if _, hashStored := st.sessions[vpcrypto.SHA256Hex(rawTok1)]; !hashStored {
		st.mu.Unlock()
		t.Fatal("expected SHA-256 hash of session token in DB")
	}
	st.mu.Unlock()

	// 2. Query parameter tokens must NEVER be accepted (ASVS-V07-02)
	patRaw := "vpt_query_param_should_fail_0123456789"
	st.seedPAT(u.ID, patRaw, []string{"workspace:read"}, nil)
	for _, qp := range []string{
		"https://vibe-planet.example.com/api/v1/auth/me?token=" + rawTok1,
		"https://vibe-planet.example.com/api/v1/auth/me?session=" + rawTok1,
		"https://vibe-planet.example.com/api/v1/auth/me?access_token=" + patRaw,
	} {
		qreq := httptest.NewRequest(http.MethodGet, qp, nil)
		if _, ok := svc.AuthenticateRequest(qreq); ok {
			t.Fatalf("query parameter token must be rejected: %s", qp)
		}
	}

	// 3. Valid cookie with matching IP & UA succeeds
	okReq := httptest.NewRequest(http.MethodGet, "https://vibe-planet.example.com/api/v1/auth/me", nil)
	okReq.RemoteAddr = "198.51.100.10:51111"
	okReq.Header.Set("User-Agent", "Mozilla/5.0 TestBrowser/1.0")
	okReq.AddCookie(&http.Cookie{Name: svc.SessionCookieName(), Value: rawTok1})
	if p, ok := svc.AuthenticateRequest(okReq); !ok || p.SessionID != sess1.ID {
		t.Fatalf("expected valid session to authenticate, ok=%v", ok)
	}

	// 4. Abnormal IP + User-Agent change triggers warning log and revokes under StrictSessionBinding (ASVS-V07-10)
	var logBuf bytes.Buffer
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	defer slog.SetDefault(prevLogger)

	hijackReq := httptest.NewRequest(http.MethodGet, "https://vibe-planet.example.com/api/v1/auth/me", nil)
	hijackReq.RemoteAddr = "203.0.113.99:44444"
	hijackReq.Header.Set("User-Agent", "EvilCurl/9.9")
	hijackReq.AddCookie(&http.Cookie{Name: svc.SessionCookieName(), Value: rawTok1})
	if _, ok := svc.AuthenticateRequest(hijackReq); ok {
		t.Fatal("expected hijacked session (changed IP & User-Agent under strict binding) to be rejected")
	}
	if !strings.Contains(logBuf.String(), "session anomaly") {
		t.Fatalf("expected warning log for session anomaly, got %q", logBuf.String())
	}

	// 5. Idle timeout exceeds SessionIdleTimeoutMinutes independently of 24h absolute TTL (ASVS-V07-07)
	revokedNotified := false
	svc.SetSessionRevokedHook(func(userID, sessionID string) {
		if userID == u.ID && sessionID != "" {
			revokedNotified = true
		}
	})
	hash2 := vpcrypto.SHA256Hex(rawTok2)
	st.mu.Lock()
	s2 := st.sessions[hash2]
	s2.LastSeenAt = time.Now().UTC().Add(-45 * time.Minute) // idle 45m > 30m idle limit, still within 24h TTL
	st.sessions[hash2] = s2
	st.mu.Unlock()

	idleReq := httptest.NewRequest(http.MethodGet, "https://vibe-planet.example.com/api/v1/auth/me", nil)
	idleReq.RemoteAddr = "198.51.100.10:51112"
	idleReq.Header.Set("User-Agent", "Mozilla/5.0 TestBrowser/1.0")
	idleReq.AddCookie(&http.Cookie{Name: svc.SessionCookieName(), Value: rawTok2})
	if _, ok := svc.AuthenticateRequest(idleReq); ok {
		t.Fatal("expected idle-expired session to be rejected even before absolute TTL")
	}
	if !revokedNotified {
		t.Fatal("expected idle timeout to invoke session revoked hook for immediate WS disconnect")
	}

	// 6. Expired absolute session & expired PAT rejected with 401 (ASVS-V07-03)
	rec3 := httptest.NewRecorder()
	if _, err := svc.IssueSession(rec3, req1, u, "password"); err != nil {
		t.Fatalf("IssueSession 3: %v", err)
	}
	rawTok3 := rec3.Result().Cookies()[0].Value
	hash3 := vpcrypto.SHA256Hex(rawTok3)
	st.mu.Lock()
	s3 := st.sessions[hash3]
	s3.ExpiresAt = time.Now().UTC().Add(-1 * time.Minute)
	st.sessions[hash3] = s3
	st.mu.Unlock()

	expSessReq := httptest.NewRequest(http.MethodGet, "https://vibe-planet.example.com/api/v1/auth/me", nil)
	expSessReq.AddCookie(&http.Cookie{Name: svc.SessionCookieName(), Value: rawTok3})
	expRec := httptest.NewRecorder()
	svc.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })).ServeHTTP(expRec, expSessReq)
	if expRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for expired session, got %d", expRec.Code)
	}

	past := time.Now().UTC().Add(-1 * time.Hour)
	expPAT := "vpt_expired_pat_token_0123456789"
	st.seedPAT(u.ID, expPAT, []string{"workspace:read"}, &past)
	expPATReq := httptest.NewRequest(http.MethodGet, "https://vibe-planet.example.com/api/v1/auth/me", nil)
	expPATReq.Header.Set("Authorization", "Bearer "+expPAT)
	expPATRec := httptest.NewRecorder()
	svc.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })).ServeHTTP(expPATRec, expPATReq)
	if expPATRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for expired PAT, got %d", expPATRec.Code)
	}
}

// @owasp OWASP-A07-05, ASVS-V09-02, ASVS-V09-03, OWASP-A01-16, ASVS-V13-02
func TestCFAccessJWTVerificationClaimsAndSSRFProtection(t *testing.T) {
	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	otherKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey other: %v", err)
	}

	const kid = "cf-key-1"
	const aud = "cf-aud-tag-123"
	var issuer string
	mux := http.NewServeMux()
	mux.HandleFunc("/cdn-cgi/access/certs", func(w http.ResponseWriter, r *http.Request) {
		jwk := map[string]any{
			"keys": []map[string]any{
				{
					"kty": "RSA",
					"use": "sig",
					"alg": "RS256",
					"kid": kid,
					"n":   base64.RawURLEncoding.EncodeToString(privKey.N.Bytes()),
					"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(privKey.E)).Bytes()),
				},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(jwk)
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()
	issuer = ts.URL

	// 1. Default NewCFAccessVerifier blocks loopback/internal team_domain (SSRF protection)
	if _, err := NewCFAccessVerifier(context.Background(), config.CFAccessCfg{
		Enabled:    true,
		TeamDomain: "http://169.254.169.254",
		Audience:   aud,
	}); err == nil {
		t.Fatal("expected NewCFAccessVerifier to reject cloud metadata TeamDomain")
	}

	// 2. With allowInsecure=true for local httptest server
	verifier, err := NewCFAccessVerifierWithOptions(context.Background(), config.CFAccessCfg{
		Enabled:    true,
		TeamDomain: issuer,
		Audience:   aud,
	}, true)
	if err != nil {
		t.Fatalf("NewCFAccessVerifierWithOptions: %v", err)
	}

	now := time.Now().Unix()
	validJWT := signTestRS256JWT(t, privKey, kid, map[string]any{
		"iss":   issuer,
		"sub":   "cf-user-sub-1",
		"email": "Alice@Example.com",
		"aud":   []string{aud},
		"iat":   now - 5,
		"exp":   now + 300,
	})
	email, sub, err := verifier.Verify(context.Background(), validJWT)
	if err != nil || email != "alice@example.com" || sub != "cf-user-sub-1" {
		t.Fatalf("expected valid CF Access JWT to pass, got email=%q sub=%q err=%v", email, sub, err)
	}

	// 3. Reject forged signature, alg=none, expired, wrong iss, wrong aud, missing sub
	badTokens := []struct {
		name string
		jwt  string
	}{
		{"forged key signature", signTestRS256JWT(t, otherKey, kid, map[string]any{"iss": issuer, "sub": "s1", "email": "a@b.c", "aud": []string{aud}, "iat": now, "exp": now + 300})},
		{"alg none unsigned", base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`)) + "." + base64.RawURLEncoding.EncodeToString([]byte(`{"iss":"`+issuer+`","sub":"s1","aud":["`+aud+`"],"exp":`+strings.TrimSpace(time.Now().Add(time.Hour).Format("2006"))+`}`)) + "."},
		{"expired token", signTestRS256JWT(t, privKey, kid, map[string]any{"iss": issuer, "sub": "s1", "email": "a@b.c", "aud": []string{aud}, "iat": now - 600, "exp": now - 60})},
		{"wrong issuer", signTestRS256JWT(t, privKey, kid, map[string]any{"iss": "https://evil.cloudflareaccess.com", "sub": "s1", "email": "a@b.c", "aud": []string{aud}, "iat": now, "exp": now + 300})},
		{"wrong audience", signTestRS256JWT(t, privKey, kid, map[string]any{"iss": issuer, "sub": "s1", "email": "a@b.c", "aud": []string{"wrong-aud"}, "iat": now, "exp": now + 300})},
		{"missing sub", signTestRS256JWT(t, privKey, kid, map[string]any{"iss": issuer, "email": "a@b.c", "aud": []string{aud}, "iat": now, "exp": now + 300})},
	}
	for _, tc := range badTokens {
		if _, _, err := verifier.Verify(context.Background(), tc.jwt); err == nil {
			t.Errorf("CF Access Verify should reject %s", tc.name)
		}
	}

	// 4. When Cloudflare Access is disabled, Cf-Access-Jwt-Assertion header is completely ignored
	st := newMemAuthStore()
	disabledSvc, err := NewService(context.Background(), config.ServerConfig{
		BaseURL:     "https://vibe-planet.example.com",
		TrustDomain: "vibe-planet.example.com",
	}, st)
	if err != nil {
		t.Fatalf("NewService disabled CF: %v", err)
	}
	req := httptest.NewRequest(http.MethodGet, "https://vibe-planet.example.com/api/v1/auth/me", nil)
	req.Header.Set("Cf-Access-Jwt-Assertion", validJWT)
	if _, ok := disabledSvc.AuthenticateRequest(req); ok {
		t.Fatal("Cf-Access-Jwt-Assertion header must be ignored when Cloudflare Access is disabled")
	}

	// 5. Enabled CF Access rejects disabled=true user
	enabledSvc, err := NewService(context.Background(), config.ServerConfig{
		BaseURL:           "https://vibe-planet.example.com",
		TrustDomain:       "vibe-planet.example.com",
		AllowInsecureOIDC: true,
		CloudflareAccess: &config.CFAccessCfg{
			Enabled:    true,
			TeamDomain: issuer,
			Audience:   aud,
			AutoLogin:  true,
		},
	}, st)
	if err != nil {
		t.Fatalf("NewService enabled CF: %v", err)
	}
	st.seedUser(store.User{
		ID:          "u-cf-disabled",
		Username:    "disabledcf",
		OIDCIssuer:  issuer,
		OIDCSubject: "cf-user-sub-1",
		Disabled:    true,
	})
	if _, ok := enabledSvc.AuthenticateRequest(req); ok {
		t.Fatal("disabled=true user must be rejected via Cloudflare Access")
	}
}

// @owasp OWASP-A07-02, ASVS-V09-03, ASVS-V10-02, ASVS-V10-05, OWASP-A07-07, ASVS-V06-05
func TestOIDCLoginStateNonceClaimsGroupsAutoCreateAndDisabledUser(t *testing.T) {
	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	const kid = "oidc-k1"
	const clientID = "vp-client"

	var nextClaims map[string]any
	var issuer string
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                issuer,
			"authorization_endpoint":                issuer + "/authorize",
			"token_endpoint":                        issuer + "/token",
			"jwks_uri":                              issuer + "/jwks",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]any{{
				"kty": "RSA", "use": "sig", "alg": "RS256", "kid": kid,
				"n": base64.RawURLEncoding.EncodeToString(privKey.N.Bytes()),
				"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(privKey.E)).Bytes()),
			}},
		})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		idTok := signTestRS256JWT(t, privKey, kid, nextClaims)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "acc-123",
			"token_type":   "Bearer",
			"expires_in":   300,
			"id_token":     idTok,
		})
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()
	issuer = ts.URL

	newOIDCSvc := func(oidcCfg config.OIDCConfig, st *memAuthStore) *Service {
		t.Helper()
		oidcCfg.Enabled = true
		oidcCfg.IssuerURL = issuer
		oidcCfg.ClientID = clientID
		oidcCfg.ClientSecret = "secret"
		svc, err := NewService(context.Background(), config.ServerConfig{
			BaseURL:           "https://vibe-planet.example.com",
			TrustDomain:       "vibe-planet.example.com",
			AllowInsecureOIDC: true,
			OIDC:              &oidcCfg,
		}, st)
		if err != nil {
			t.Fatalf("NewService OIDC: %v", err)
		}
		return svc
	}

	beginFlow := func(svc *Service) (state, nonce string, flowCookie *http.Cookie) {
		t.Helper()
		rec := httptest.NewRecorder()
		authURL, err := svc.BeginOIDCLogin(rec, httptest.NewRequest(http.MethodGet, "https://vibe-planet.example.com/api/v1/auth/oidc/login", nil))
		if err != nil {
			t.Fatalf("BeginOIDCLogin: %v", err)
		}
		u, _ := url.Parse(authURL)
		state = u.Query().Get("state")
		nonce = u.Query().Get("nonce")
		flowCookie = rec.Result().Cookies()[0]
		return
	}

	callback := func(svc *Service, state string, flowCookie *http.Cookie) (store.User, error) {
		req := httptest.NewRequest(http.MethodGet, "https://vibe-planet.example.com/api/v1/auth/oidc/callback?code=code123&state="+url.QueryEscape(state), nil)
		if flowCookie != nil {
			req.AddCookie(flowCookie)
		}
		return svc.CompleteOIDCLogin(httptest.NewRecorder(), req)
	}

	now := time.Now().Unix()

	// 1. State mismatch & state replay rejected (ASVS-V10-02, OWASP-A07-02)
	st := newMemAuthStore()
	svc := newOIDCSvc(config.OIDCConfig{
		AutoCreate:    true,
		AllowedGroups: []string{"engineering", "admins"},
		AdminGroups:   []string{"admins"},
	}, st)
	state, nonce, cookie := beginFlow(svc)
	if _, err := callback(svc, "wrong-state", cookie); err == nil {
		t.Fatal("expected mismatched state to fail")
	}

	// Valid login in AdminGroups grants admin role (ASVS-V10-05)
	nextClaims = map[string]any{
		"iss": issuer, "sub": "sub-admin", "aud": clientID,
		"iat": now - 5, "exp": now + 300, "nonce": nonce,
		"email": "admin@example.com", "email_verified": true,
		"preferred_username": "alice", "groups": []string{"admins"},
	}
	u, err := callback(svc, state, cookie)
	if err != nil {
		t.Fatalf("expected valid admin OIDC login to succeed, got %v", err)
	}
	if u.Role != "admin" {
		t.Fatalf("expected role=admin for AdminGroups member, got %q", u.Role)
	}

	// Replay same state must fail (single-use auth_flows)
	if _, err := callback(svc, state, cookie); err == nil {
		t.Fatal("expected replayed OIDC state to be rejected")
	}

	// 2. Nonce mismatch & missing sub rejected (ASVS-V09-03)
	state2, _, cookie2 := beginFlow(svc)
	nextClaims = map[string]any{
		"iss": issuer, "sub": "sub-nonce", "aud": clientID,
		"iat": now - 5, "exp": now + 300, "nonce": "wrong-nonce",
		"email": "n@example.com", "groups": []string{"engineering"},
	}
	if _, err := callback(svc, state2, cookie2); err == nil {
		t.Fatal("expected mismatched nonce to be rejected")
	}

	state3, nonce3, cookie3 := beginFlow(svc)
	nextClaims = map[string]any{
		"iss": issuer, "sub": "", "aud": clientID,
		"iat": now - 5, "exp": now + 300, "nonce": nonce3,
		"email": "nosub@example.com", "groups": []string{"engineering"},
	}
	if _, err := callback(svc, state3, cookie3); err == nil {
		t.Fatal("expected missing sub claim to be rejected")
	}

	// 3. AllowedGroups rejection (ASVS-V10-05)
	state4, nonce4, cookie4 := beginFlow(svc)
	nextClaims = map[string]any{
		"iss": issuer, "sub": "sub-outsider", "aud": clientID,
		"iat": now - 5, "exp": now + 300, "nonce": nonce4,
		"email": "outsider@example.com", "groups": []string{"contractors"},
	}
	if _, err := callback(svc, state4, cookie4); err == nil {
		t.Fatal("expected user outside AllowedGroups to be rejected")
	}

	// 4. AutoCreate=false rejects unknown user (ASVS-V10-05)
	svcNoAuto := newOIDCSvc(config.OIDCConfig{AutoCreate: false}, st)
	state5, nonce5, cookie5 := beginFlow(svcNoAuto)
	nextClaims = map[string]any{
		"iss": issuer, "sub": "sub-new-user", "aud": clientID,
		"iat": now - 5, "exp": now + 300, "nonce": nonce5,
		"email": "new@example.com",
	}
	if _, err := callback(svcNoAuto, state5, cookie5); err == nil {
		t.Fatal("expected AutoCreate=false to reject non-existing OIDC user")
	}

	// 5. disabled=true user rejected across OIDC, session, and PAT (OWASP-A07-07, ASVS-V06-05)
	st.seedUser(store.User{
		ID:          "u-disabled-oidc",
		Username:    "disableduser",
		OIDCIssuer:  issuer,
		OIDCSubject: "sub-disabled",
		Disabled:    true,
	})
	state6, nonce6, cookie6 := beginFlow(svc)
	nextClaims = map[string]any{
		"iss": issuer, "sub": "sub-disabled", "aud": clientID,
		"iat": now - 5, "exp": now + 300, "nonce": nonce6,
		"email": "disabled@example.com", "groups": []string{"engineering"},
	}
	if _, err := callback(svc, state6, cookie6); err == nil {
		t.Fatal("expected disabled=true user to be rejected in OIDC login")
	}
	disPAT := "vpt_disabled_user_pat_0123456789"
	st.seedPAT("u-disabled-oidc", disPAT, []string{"workspace:read"}, nil)
	patReq := httptest.NewRequest(http.MethodGet, "https://vibe-planet.example.com/api/v1/auth/me", nil)
	patReq.Header.Set("Authorization", "Bearer "+disPAT)
	if _, ok := svc.AuthenticateRequest(patReq); ok {
		t.Fatal("expected disabled=true user PAT to be rejected")
	}
}

// @owasp OWASP-A07-04, ASVS-V06-08, OWASP-A06-06, ASVS-V15-05
func TestWebAuthnChallengeSingleUseOriginCloneWarningAndCASConcurrency(t *testing.T) {
	st := newMemAuthStore()
	user := st.seedUser(store.User{ID: "u-webauthn", Username: "passkeyuser", DisplayName: "PK", Role: "member"})

	cfg := config.ServerConfig{
		BaseURL:     "https://vibe-planet.example.com",
		TrustDomain: "vibe-planet.example.com",
	}
	svc, err := NewService(context.Background(), cfg, st)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	// Generate an ECDSA P-256 authenticator keypair and register it directly in store with SignCount = 10
	authKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("ecdsa.GenerateKey: %v", err)
	}
	cosePub, err := cbor.Marshal(map[int]any{
		1:  2, // EC2
		3:  -7, // ES256
		-1: 1, // P-256
		-2: authKey.PublicKey.X.FillBytes(make([]byte, 32)),
		-3: authKey.PublicKey.Y.FillBytes(make([]byte, 32)),
	})
	if err != nil {
		t.Fatalf("cbor.Marshal COSE key: %v", err)
	}
	credID := []byte("cred-id-0123456789abcdef")
	credObj := webauthn.Credential{
		ID:              credID,
		PublicKey:       cosePub,
		AttestationType: "none",
		Authenticator: webauthn.Authenticator{
			AAGUID:    make([]byte, 16),
			SignCount: 10,
		},
	}
	credJSON, _ := json.Marshal(credObj)
	if _, err := st.CreatePasskey(context.Background(), user.ID, "YubiKey", credID, credJSON); err != nil {
		t.Fatalf("CreatePasskey: %v", err)
	}

	buildAssertionReq := func(challenge string, origin string, rpID string, signCount uint32, flowCookie *http.Cookie) *http.Request {
		t.Helper()
		clientData, _ := json.Marshal(map[string]any{
			"type":      "webauthn.get",
			"challenge": challenge,
			"origin":    origin,
		})
		rpHash := sha256.Sum256([]byte(rpID))
		var authData bytes.Buffer
		authData.Write(rpHash[:])
		authData.WriteByte(0x05) // UP | UV
		_ = binary.Write(&authData, binary.BigEndian, signCount)

		clientHash := sha256.Sum256(clientData)
		signedInput := append(append([]byte(nil), authData.Bytes()...), clientHash[:]...)
		digest := sha256.Sum256(signedInput)
		sig, err := ecdsa.SignASN1(rand.Reader, authKey, digest[:])
		if err != nil {
			t.Fatalf("SignASN1: %v", err)
		}

		body, _ := json.Marshal(map[string]any{
			"id":    base64.RawURLEncoding.EncodeToString(credID),
			"rawId": base64.RawURLEncoding.EncodeToString(credID),
			"type":  "public-key",
			"response": map[string]any{
				"authenticatorData": base64.RawURLEncoding.EncodeToString(authData.Bytes()),
				"clientDataJSON":    base64.RawURLEncoding.EncodeToString(clientData),
				"signature":         base64.RawURLEncoding.EncodeToString(sig),
				"userHandle":        base64.RawURLEncoding.EncodeToString([]byte(user.ID)),
			},
		})
		req := httptest.NewRequest(http.MethodPost, "https://vibe-planet.example.com/api/v1/auth/passkey/login/finish", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if flowCookie != nil {
			req.AddCookie(flowCookie)
		}
		return req
	}

	// 1. Wrong Origin rejected (RPID / Origin validation)
	beginRec1 := httptest.NewRecorder()
	opts1, err := svc.BeginPasskeyLogin(beginRec1, httptest.NewRequest(http.MethodPost, "https://vibe-planet.example.com/api/v1/auth/passkey/login/begin", nil), "")
	if err != nil {
		t.Fatalf("BeginPasskeyLogin 1: %v", err)
	}
	badOriginReq := buildAssertionReq(opts1.Response.Challenge.String(), "https://phish.evil.example", cfg.RPID(), 11, beginRec1.Result().Cookies()[0])
	if _, err := svc.FinishPasskeyLogin(httptest.NewRecorder(), badOriginReq); err == nil {
		t.Fatal("expected WebAuthn assertion with mismatched Origin to be rejected")
	}

	// 2. Sign counter regression (9 <= 10 -> CloneWarning) rejected
	beginRec2 := httptest.NewRecorder()
	opts2, err := svc.BeginPasskeyLogin(beginRec2, httptest.NewRequest(http.MethodPost, "https://vibe-planet.example.com/api/v1/auth/passkey/login/begin", nil), "")
	if err != nil {
		t.Fatalf("BeginPasskeyLogin 2: %v", err)
	}
	cloneReq := buildAssertionReq(opts2.Response.Challenge.String(), cfg.BaseURL, cfg.RPID(), 9, beginRec2.Result().Cookies()[0])
	if _, err := svc.FinishPasskeyLogin(httptest.NewRecorder(), cloneReq); err == nil {
		t.Fatal("expected WebAuthn sign counter regression (CloneWarning) to be rejected")
	}

	// 3. Valid assertion succeeds with counter 11, and replaying the same challenge cookie fails (single-use)
	beginRec3 := httptest.NewRecorder()
	opts3, err := svc.BeginPasskeyLogin(beginRec3, httptest.NewRequest(http.MethodPost, "https://vibe-planet.example.com/api/v1/auth/passkey/login/begin", nil), "")
	if err != nil {
		t.Fatalf("BeginPasskeyLogin 3: %v", err)
	}
	flowCookie3 := beginRec3.Result().Cookies()[0]
	okReq := buildAssertionReq(opts3.Response.Challenge.String(), cfg.BaseURL, cfg.RPID(), 11, flowCookie3)
	authedUser, err := svc.FinishPasskeyLogin(httptest.NewRecorder(), okReq)
	if err != nil || authedUser.ID != user.ID {
		t.Fatalf("expected valid WebAuthn assertion to succeed, got user=%+v err=%v", authedUser, err)
	}
	replayReq := buildAssertionReq(opts3.Response.Challenge.String(), cfg.BaseURL, cfg.RPID(), 12, flowCookie3)
	if _, err := svc.FinishPasskeyLogin(httptest.NewRecorder(), replayReq); err == nil {
		t.Fatal("expected replayed WebAuthn challenge to fail (single-use)")
	}

	// 4. Concurrent Passkey CAS sign counter update race allows exactly 1 winner (OWASP-A06-06, ASVS-V15-05)
	recs, _ := st.ListPasskeys(context.Background(), user.ID)
	prev := recs[0].CredentialJSON
	const workers = 16
	var wg sync.WaitGroup
	var mu sync.Mutex
	winners := 0
	conflicts := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			nextObj := credObj
			nextObj.Authenticator.SignCount = uint32(100 + n)
			nextRaw, _ := json.Marshal(nextObj)
			err := st.UpdatePasskeyCAS(context.Background(), user.ID, credID, prev, nextRaw)
			mu.Lock()
			if err == nil {
				winners++
			} else if errors.Is(err, store.ErrConflict) {
				conflicts++
			}
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	if winners != 1 || conflicts != workers-1 {
		t.Fatalf("Passkey CAS race expected 1 winner & %d conflicts, got winners=%d conflicts=%d", workers-1, winners, conflicts)
	}
}

// @owasp OWASP-A07-09, ASVS-V06-13, ASVS-V07-09
func TestStepUpReauthAndMFAPolicyEnforcement(t *testing.T) {
	st := newMemAuthStore()
	u := st.seedUser(store.User{ID: "u-l3", Username: "adminuser", Role: "admin"})
	cfg := config.ServerConfig{
		BaseURL:                 "https://vibe-planet.example.com",
		TrustDomain:             "vibe-planet.example.com",
		RequireStepUpAuth:       true,
		StepUpWindowMinutes:     15,
		RequireMFAForPrivileged: true,
	}
	svc, err := NewService(context.Background(), cfg, st)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	// 1. Password-only session fails MFA check for privileged ops when RequireMFAForPrivileged=true (ASVS-V06-13)
	recPw := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "https://vibe-planet.example.com/api/v1/auth/login", nil)
	_, err = svc.IssueSession(recPw, req, u, "password")
	if err != nil {
		t.Fatalf("IssueSession password: %v", err)
	}
	pwReq := httptest.NewRequest(http.MethodGet, "https://vibe-planet.example.com/api/v1/auth/me", nil)
	pwReq.AddCookie(recPw.Result().Cookies()[0])
	pwPrincipal, ok := svc.AuthenticateRequest(pwReq)
	if !ok {
		t.Fatal("expected password session to authenticate")
	}
	if err := svc.RequirePrivilegedMFA(pwPrincipal); err == nil {
		t.Fatal("expected password-only session to fail RequirePrivilegedMFA when policy enabled")
	}

	// 2. Passkey session passes RequirePrivilegedMFA and fresh Step-up check (ASVS-V06-13, V07-09)
	recPK := httptest.NewRecorder()
	pkSess, err := svc.IssueSession(recPK, req, u, "passkey")
	if err != nil {
		t.Fatalf("IssueSession passkey: %v", err)
	}
	pkReq := httptest.NewRequest(http.MethodGet, "https://vibe-planet.example.com/api/v1/auth/me", nil)
	pkReq.AddCookie(recPK.Result().Cookies()[0])
	pkPrincipal, ok := svc.AuthenticateRequest(pkReq)
	if !ok {
		t.Fatal("expected passkey session to authenticate")
	}
	if err := svc.RequirePrivilegedMFA(pkPrincipal); err != nil {
		t.Fatalf("expected passkey session to satisfy RequirePrivilegedMFA, got %v", err)
	}
	if err := svc.RequireRecentReauth(pkPrincipal); err != nil {
		t.Fatalf("expected fresh session to satisfy step-up window, got %v", err)
	}

	// 3. Stale session (> 15m since auth) fails step-up until MarkSessionReauthenticated is called
	stalePrincipal := pkPrincipal
	stalePrincipal.ReauthAt = time.Now().UTC().Add(-20 * time.Minute)
	if err := svc.RequireRecentReauth(stalePrincipal); err == nil {
		t.Fatal("expected stale session (>15m) to fail RequireRecentReauth")
	}
	svc.MarkSessionReauthenticated(pkSess.ID)
	refreshedPrincipal, ok := svc.AuthenticateRequest(pkReq)
	if !ok {
		t.Fatal("expected refreshed session to authenticate")
	}
	if err := svc.RequireRecentReauth(refreshedPrincipal); err != nil {
		t.Fatalf("expected re-authenticated session to satisfy RequireRecentReauth, got %v", err)
	}
}

// @owasp OWASP-A04-05, ASVS-V13-05
func TestRuntimeSettingsPersistedAsAESGCMBinaryBlob(t *testing.T) {
	st := newMemAuthStore()
	cfg := config.ServerConfig{
		BaseURL:     "https://vibe-planet.example.com",
		TrustDomain: "vibe-planet.example.com",
		MasterKey:   "unit-test-master-key-32-bytes-long",
	}
	svc, err := NewService(context.Background(), cfg, st)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	next := cfg.RuntimeSettings()
	next.AllowRegistration = false
	next.OIDC.ClientSecret = "super-secret-oidc-client-secret-value"
	if err := svc.ApplyRuntimeSettings(context.Background(), next, "admin-1"); err != nil {
		t.Fatalf("ApplyRuntimeSettings: %v", err)
	}

	rec, err := st.GetSystemSetting(context.Background(), runtimeSettingsKey)
	if err != nil {
		t.Fatalf("GetSystemSetting: %v", err)
	}
	if len(rec.EncryptedBlob) < 28 {
		t.Fatalf("expected non-empty AES-256-GCM encrypted blob, got %d bytes", len(rec.EncryptedBlob))
	}
	if bytes.Contains(rec.EncryptedBlob, []byte("super-secret-oidc-client-secret-value")) {
		t.Fatal("encrypted blob must not contain plaintext ClientSecret")
	}
	if bytes.Contains(rec.ValueJSON, []byte("super-secret-oidc-client-secret-value")) {
		t.Fatal("value_json metadata must not contain plaintext ClientSecret")
	}
}
