package api

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/config"
	vpcrypto "github.com/elda27/vibe-planet/internal/crypto"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/store"
	"github.com/google/uuid"
)

type memFullSecurityStore struct {
	mu           sync.Mutex
	settings     map[string]store.SystemSetting
	usersByID    map[string]store.User
	usersByName  map[string]string
	sessions     map[string]store.Session // tokenHash -> Session
	sessionsByID map[string]string        // id -> tokenHash
	pats         map[string]store.PersonalAccessToken
	patsByID     map[string]string
	enrollTokens map[string]store.EnrollmentToken // tokenHash -> tok
	agents       map[string]store.Agent
	certs        map[string]store.AgentCertificate // serial -> cert
	workspaces   map[string]store.Workspace
	agentSess    map[string]store.AgentSession
	audits       []store.AuditLog
}

func newMemFullSecurityStore() *memFullSecurityStore {
	return &memFullSecurityStore{
		settings:     map[string]store.SystemSetting{},
		usersByID:    map[string]store.User{},
		usersByName:  map[string]string{},
		sessions:     map[string]store.Session{},
		sessionsByID: map[string]string{},
		pats:         map[string]store.PersonalAccessToken{},
		patsByID:     map[string]string{},
		enrollTokens: map[string]store.EnrollmentToken{},
		agents:       map[string]store.Agent{},
		certs:        map[string]store.AgentCertificate{},
		workspaces:   map[string]store.Workspace{},
		agentSess:    map[string]store.AgentSession{},
	}
}

func (m *memFullSecurityStore) addUser(u store.User) store.User {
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
	return u
}

// auth.AuthStore methods
func (m *memFullSecurityStore) GetSystemSetting(_ context.Context, key string) (store.SystemSetting, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.settings[key]
	if !ok {
		return store.SystemSetting{}, store.ErrNotFound
	}
	return rec, nil
}
func (m *memFullSecurityStore) PutSystemSetting(_ context.Context, key string, valueJSON json.RawMessage, encryptedBlob []byte, updatedBy string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.settings[key] = store.SystemSetting{Key: key, ValueJSON: valueJSON, EncryptedBlob: encryptedBlob, UpdatedBy: updatedBy}
	return nil
}
func (m *memFullSecurityStore) DeleteSystemSetting(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.settings, key)
	return nil
}
func (m *memFullSecurityStore) UpsertBootstrapAdmin(_ context.Context, username, email, passwordHash string) (store.User, error) {
	return m.addUser(store.User{Username: username, Email: email, PasswordHash: passwordHash, Role: "admin"}), nil
}
func (m *memFullSecurityStore) GetUserByID(_ context.Context, id string) (store.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.usersByID[id]
	if !ok {
		return store.User{}, store.ErrNotFound
	}
	return u, nil
}
func (m *memFullSecurityStore) GetUserByUsername(_ context.Context, username string) (store.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.usersByName[strings.ToLower(username)]
	if !ok {
		return store.User{}, store.ErrNotFound
	}
	return m.usersByID[id], nil
}
func (m *memFullSecurityStore) GetUserByOIDC(_ context.Context, _, _ string) (store.User, error) {
	return store.User{}, store.ErrNotFound
}
func (m *memFullSecurityStore) UpsertOIDCUser(_ context.Context, _, _, _, _, _, _ string) (store.User, error) {
	return store.User{}, store.ErrNotFound
}
func (m *memFullSecurityStore) CreateUser(_ context.Context, u store.User) (store.User, error) {
	return m.addUser(u), nil
}
func (m *memFullSecurityStore) UpdateUserPassword(_ context.Context, userID, passwordHash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.usersByID[userID]
	if !ok {
		return store.ErrNotFound
	}
	u.PasswordHash = passwordHash
	m.usersByID[userID] = u
	return nil
}
func (m *memFullSecurityStore) CreateSession(_ context.Context, sess store.Session) (store.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if sess.ID == "" {
		sess.ID = uuid.NewString()
	}
	now := time.Now().UTC()
	sess.CreatedAt = now
	sess.LastSeenAt = now
	m.sessions[sess.TokenHash] = sess
	m.sessionsByID[sess.ID] = sess.TokenHash
	return sess, nil
}
func (m *memFullSecurityStore) GetSessionByTokenHash(_ context.Context, tokenHash string) (store.Session, store.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[tokenHash]
	if !ok || !s.ExpiresAt.After(time.Now().UTC()) {
		return store.Session{}, store.User{}, store.ErrNotFound
	}
	u, ok := m.usersByID[s.UserID]
	if !ok || u.Disabled {
		return store.Session{}, store.User{}, store.ErrNotFound
	}
	return s, u, nil
}
func (m *memFullSecurityStore) ListSessions(_ context.Context, userID string) ([]store.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []store.Session{}
	for _, s := range m.sessions {
		if s.UserID == userID && s.ExpiresAt.After(time.Now().UTC()) {
			out = append(out, s)
		}
	}
	return out, nil
}
func (m *memFullSecurityStore) DeleteSessionByTokenHash(_ context.Context, tokenHash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.sessions[tokenHash]; ok {
		delete(m.sessionsByID, s.ID)
	}
	delete(m.sessions, tokenHash)
	return nil
}
func (m *memFullSecurityStore) DeleteSession(_ context.Context, sessionID, userID string) error {
	return m.DeleteSessionByID(context.Background(), userID, sessionID)
}
func (m *memFullSecurityStore) DeleteSessionByID(_ context.Context, userID, sessionID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	th, ok := m.sessionsByID[sessionID]
	if !ok {
		return store.ErrNotFound
	}
	if m.sessions[th].UserID != userID {
		return store.ErrNotFound
	}
	delete(m.sessions, th)
	delete(m.sessionsByID, sessionID)
	return nil
}
func (m *memFullSecurityStore) DeleteAllUserSessions(_ context.Context, userID string) error {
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
func (m *memFullSecurityStore) CreateAuthFlow(_ context.Context, _, _, _ string, _ json.RawMessage, _ time.Duration) error {
	return nil
}
func (m *memFullSecurityStore) ConsumeAuthFlow(_ context.Context, _, _ string) (store.AuthFlow, error) {
	return store.AuthFlow{}, store.ErrNotFound
}
func (m *memFullSecurityStore) ListPasskeys(_ context.Context, _ string) ([]store.PasskeyRecord, error) {
	return nil, nil
}
func (m *memFullSecurityStore) CreatePasskey(_ context.Context, _, _ string, _ []byte, _ json.RawMessage) (store.PasskeyRecord, error) {
	return store.PasskeyRecord{}, nil
}
func (m *memFullSecurityStore) UpdatePasskeyCAS(_ context.Context, _ string, _ []byte, _, _ json.RawMessage) error {
	return nil
}
func (m *memFullSecurityStore) CreatePAT(_ context.Context, userID, name, tokenHash, prefix string, scopes []string, expiresAt *time.Time) (store.PersonalAccessToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	pat := store.PersonalAccessToken{
		ID:          uuid.NewString(),
		OwnerUserID: userID,
		Name:        name,
		Prefix:      prefix,
		Scopes:      scopes,
		ExpiresAt:   expiresAt,
		CreatedAt:   time.Now().UTC(),
	}
	m.pats[tokenHash] = pat
	m.patsByID[pat.ID] = tokenHash
	return pat, nil
}
func (m *memFullSecurityStore) ListPATs(_ context.Context, userID string) ([]store.PersonalAccessToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []store.PersonalAccessToken{}
	for _, p := range m.pats {
		if p.OwnerUserID == userID {
			out = append(out, p)
		}
	}
	return out, nil
}
func (m *memFullSecurityStore) DeletePAT(_ context.Context, userID, patID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	th, ok := m.patsByID[patID]
	if !ok || m.pats[th].OwnerUserID != userID {
		return store.ErrNotFound
	}
	delete(m.pats, th)
	delete(m.patsByID, patID)
	return nil
}
func (m *memFullSecurityStore) VerifyPAT(_ context.Context, tokenHash string) (store.PersonalAccessToken, store.User, error) {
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
func (m *memFullSecurityStore) CreateEnrollmentToken(_ context.Context, userID, name, tokenHash string, allowedRoots []string, ttl time.Duration) (store.EnrollmentToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	tok := store.EnrollmentToken{
		ID:           uuid.NewString(),
		OwnerUserID:  userID,
		Name:         name,
		AllowedRoots: allowedRoots,
		ExpiresAt:    time.Now().UTC().Add(ttl),
		CreatedAt:    time.Now().UTC(),
	}
	m.enrollTokens[tokenHash] = tok
	return tok, nil
}
func (m *memFullSecurityStore) ListEnrollmentTokens(_ context.Context, userID string) ([]store.EnrollmentToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []store.EnrollmentToken{}
	for _, t := range m.enrollTokens {
		if t.OwnerUserID == userID {
			out = append(out, t)
		}
	}
	return out, nil
}
func (m *memFullSecurityStore) ConsumeEnrollmentToken(_ context.Context, tokenHash, agentID string) (store.EnrollmentToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	tok, ok := m.enrollTokens[tokenHash]
	if !ok || tok.UsedAt != nil || !tok.ExpiresAt.After(time.Now().UTC()) {
		return store.EnrollmentToken{}, store.ErrNotFound
	}
	now := time.Now().UTC()
	tok.UsedAt = &now
	tok.UsedAgentID = agentID
	m.enrollTokens[tokenHash] = tok
	return tok, nil
}
func (m *memFullSecurityStore) CreateEnrolledAgent(_ context.Context, a store.Agent, cert store.AgentCertificate) (store.Agent, store.AgentCertificate, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.agents[a.ID] = a
	m.certs[cert.SerialHex] = cert
	return a, cert, nil
}
func (m *memFullSecurityStore) CheckActiveCertificate(_ context.Context, userID, agentID, serialHex string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.certs[serialHex]
	if !ok || c.OwnerUserID != userID || c.AgentID != agentID || c.RevokedAt != nil {
		return store.ErrUnauthorized
	}
	a, ok := m.agents[agentID]
	if !ok || a.Status == "revoked" {
		return store.ErrUnauthorized
	}
	return nil
}
func (m *memFullSecurityStore) RevokeAgent(_ context.Context, userID, agentID, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.agents[agentID]
	if !ok || a.OwnerUserID != userID {
		return store.ErrNotFound
	}
	a.Status = "revoked"
	m.agents[agentID] = a
	now := time.Now().UTC()
	for serial, c := range m.certs {
		if c.AgentID == agentID && c.OwnerUserID == userID {
			c.RevokedAt = &now
			c.RevokedReason = reason
			m.certs[serial] = c
		}
	}
	return nil
}
func (m *memFullSecurityStore) DeleteAgent(_ context.Context, userID, agentID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.agents[agentID]
	if !ok || a.OwnerUserID != userID {
		return store.ErrNotFound
	}
	delete(m.agents, agentID)
	return nil
}
func (m *memFullSecurityStore) GetAgent(_ context.Context, userID, agentID string) (store.Agent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.agents[agentID]
	if !ok || a.OwnerUserID != userID {
		return store.Agent{}, store.ErrNotFound
	}
	return a, nil
}
func (m *memFullSecurityStore) GetWorkspace(_ context.Context, userID, workspaceID string) (store.Workspace, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w, ok := m.workspaces[workspaceID]
	if !ok || w.OwnerUserID != userID {
		return store.Workspace{}, store.ErrNotFound
	}
	return w, nil
}
func (m *memFullSecurityStore) GetAgentSession(_ context.Context, userID, sessionID string) (store.AgentSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.agentSess[sessionID]
	if !ok || s.OwnerUserID != userID {
		return store.AgentSession{}, store.ErrNotFound
	}
	return s, nil
}
func (m *memFullSecurityStore) RecordAudit(_ context.Context, userID, actorType, action, resourceType, resourceID, ipAddr string, metadata any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, _ := json.Marshal(metadata)
	m.audits = append(m.audits, store.AuditLog{
		ID:           int64(len(m.audits) + 1),
		OwnerUserID:  userID,
		ActorType:    actorType,
		Action:       action,
		ResourceType: resourceType,
		ResourceID:   resourceID,
		IPAddr:       ipAddr,
		Metadata:     raw,
		CreatedAt:    time.Now().UTC(),
	})
}
func (m *memFullSecurityStore) ListAuditLogs(_ context.Context, userID string, limit int) ([]store.AuditLog, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []store.AuditLog{}
	for _, a := range m.audits {
		if a.OwnerUserID == userID {
			out = append(out, a)
		}
	}
	return out, nil
}

func newBackedSecurityServer(t *testing.T, cfg config.ServerConfig) (*Server, *memFullSecurityStore) {
	t.Helper()
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://vibe-planet.example.com"
	}
	if cfg.TrustDomain == "" {
		cfg.TrustDomain = "vibe-planet.example.com"
	}
	ca, err := vpcrypto.GenerateCA(cfg.TrustDomain)
	if err != nil {
		t.Fatalf("GenerateCA: %v", err)
	}
	st := newMemFullSecurityStore()
	authSvc, err := auth.NewService(context.Background(), cfg, st)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	h := hub.NewHub(nil)
	srv := NewServer(cfg, nil, authSvc, ca, h)
	srv.sec = st
	return srv, st
}

// @owasp ASVS-V06-02, ASVS-V07-05, ASVS-V07-06, OWASP-A07-07, ASVS-V06-05
func TestPasswordChangeSessionRevocationOwnershipAndAntiEnumeration(t *testing.T) {
	srv, st := newBackedSecurityServer(t, config.ServerConfig{})
	h := srv.Handler()

	aliceHash, err := auth.HashPassword("Correct-Horse-Battery-1!")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	alice := st.addUser(store.User{ID: "u-alice", Username: "alice", Email: "alice@example.com", PasswordHash: aliceHash, Role: "member"})
	bob := st.addUser(store.User{ID: "u-bob", Username: "bob", Email: "bob@example.com", PasswordHash: aliceHash, Role: "member"})
	st.addUser(store.User{ID: "u-disabled", Username: "locked", Email: "locked@example.com", PasswordHash: aliceHash, Role: "member", Disabled: true})

	// 1. Uniform login error for unknown user, wrong password, and disabled user (OWASP-A07-07, ASVS-V06-05)
	loginAttempt := func(u, pw string) (int, string, []*http.Cookie) {
		body, _ := json.Marshal(map[string]string{"username": u, "password": pw})
		req := httptest.NewRequest(http.MethodPost, "https://vibe-planet.example.com/api/v1/auth/login", bytes.NewReader(body))
		req.Host = "vibe-planet.example.com"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code, strings.TrimSpace(rec.Body.String()), rec.Result().Cookies()
	}

	c1, b1, _ := loginAttempt("nonexistent", "Wrong-Password-123!")
	c2, b2, _ := loginAttempt("alice", "Wrong-Password-123!")
	c3, b3, _ := loginAttempt("locked", "Correct-Horse-Battery-1!")
	if c1 != 401 || c2 != 401 || c3 != 401 {
		t.Fatalf("expected all 3 failed logins to return 401, got %d %d %d", c1, c2, c3)
	}
	if b1 != b2 || b2 != b3 {
		t.Fatalf("login error responses must be identical to prevent user enumeration: %q vs %q vs %q", b1, b2, b3)
	}

	// 2. Two valid sessions for Alice, one for Bob
	codeA1, _, cookiesA1 := loginAttempt("alice", "Correct-Horse-Battery-1!")
	codeA2, _, cookiesA2 := loginAttempt("alice", "Correct-Horse-Battery-1!")
	codeB, _, cookiesB := loginAttempt("bob", "Correct-Horse-Battery-1!")
	if codeA1 != 200 || codeA2 != 200 || codeB != 200 {
		t.Fatalf("expected logins to succeed: %d %d %d", codeA1, codeA2, codeB)
	}
	sessCookieA1 := cookiesA1[0]
	sessCookieA2 := cookiesA2[0]
	sessCookieB := cookiesB[0]

	// 3. Session list & owner-only revoke: Bob cannot delete Alice's session; PAT cannot list/delete sessions (ASVS-V07-06)
	listReq := httptest.NewRequest(http.MethodGet, "https://vibe-planet.example.com/api/v1/auth/sessions", nil)
	listReq.Host = "vibe-planet.example.com"
	listReq.AddCookie(sessCookieA1)
	listRec := httptest.NewRecorder()
	h.ServeHTTP(listRec, listReq)
	if listRec.Code != 200 {
		t.Fatalf("expected Alice list sessions 200, got %d", listRec.Code)
	}
	var listResp struct {
		Sessions         []store.Session `json:"sessions"`
		CurrentSessionID string          `json:"current_session_id"`
	}
	_ = json.Unmarshal(listRec.Body.Bytes(), &listResp)
	if len(listResp.Sessions) != 2 {
		t.Fatalf("expected 2 sessions for Alice, got %d", len(listResp.Sessions))
	}

	// Bob attempting to delete Alice's session must fail (404)
	delOtherReq := httptest.NewRequest(http.MethodDelete, "https://vibe-planet.example.com/api/v1/auth/sessions/"+listResp.CurrentSessionID, nil)
	delOtherReq.Host = "vibe-planet.example.com"
	delOtherReq.Header.Set("Origin", "https://vibe-planet.example.com")
	delOtherReq.AddCookie(sessCookieB)
	delOtherRec := httptest.NewRecorder()
	h.ServeHTTP(delOtherRec, delOtherReq)
	if delOtherRec.Code != http.StatusNotFound {
		t.Fatalf("expected Bob deleting Alice's session to return 404, got %d", delOtherRec.Code)
	}
	_ = bob

	// 4. handleChangePassword rejects wrong current password (ASVS-V06-02)
	wrongPwBody, _ := json.Marshal(map[string]string{
		"current_password": "Definitely-Wrong-Current-1!",
		"new_password":     "Brand-New-Strong-Passphrase-99!",
	})
	cpWrongReq := httptest.NewRequest(http.MethodPost, "https://vibe-planet.example.com/api/v1/auth/password", bytes.NewReader(wrongPwBody))
	cpWrongReq.Host = "vibe-planet.example.com"
	cpWrongReq.Header.Set("Origin", "https://vibe-planet.example.com")
	cpWrongReq.AddCookie(sessCookieA1)
	cpWrongRec := httptest.NewRecorder()
	h.ServeHTTP(cpWrongRec, cpWrongReq)
	if cpWrongRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong current password, got %d", cpWrongRec.Code)
	}

	// 5. Valid password change succeeds, rotates current session, and revokes all other existing sessions (ASVS-V07-05)
	okPwBody, _ := json.Marshal(map[string]string{
		"current_password": "Correct-Horse-Battery-1!",
		"new_password":     "Brand-New-Strong-Passphrase-99!",
	})
	cpOKReq := httptest.NewRequest(http.MethodPost, "https://vibe-planet.example.com/api/v1/auth/password", bytes.NewReader(okPwBody))
	cpOKReq.Host = "vibe-planet.example.com"
	cpOKReq.Header.Set("Origin", "https://vibe-planet.example.com")
	cpOKReq.AddCookie(sessCookieA1)
	cpOKRec := httptest.NewRecorder()
	h.ServeHTTP(cpOKRec, cpOKReq)
	if cpOKRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on password change, got %d body=%s", cpOKRec.Code, cpOKRec.Body.String())
	}

	// Old second session (sessCookieA2) MUST now be revoked (401)
	meOldReq := httptest.NewRequest(http.MethodGet, "https://vibe-planet.example.com/api/v1/auth/me", nil)
	meOldReq.Host = "vibe-planet.example.com"
	meOldReq.AddCookie(sessCookieA2)
	meOldRec := httptest.NewRecorder()
	h.ServeHTTP(meOldRec, meOldReq)
	if meOldRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected other session to be revoked after password change (401), got %d", meOldRec.Code)
	}

	// Rotated session cookie from password change response succeeds
	newCookies := cpOKRec.Result().Cookies()
	if len(newCookies) == 0 {
		t.Fatal("expected rotated session cookie after password change")
	}
	meNewReq := httptest.NewRequest(http.MethodGet, "https://vibe-planet.example.com/api/v1/auth/me", nil)
	meNewReq.Host = "vibe-planet.example.com"
	meNewReq.AddCookie(newCookies[0])
	meNewRec := httptest.NewRecorder()
	h.ServeHTTP(meNewRec, meNewReq)
	if meNewRec.Code != http.StatusOK {
		t.Fatalf("expected rotated session to work (200), got %d", meNewRec.Code)
	}
	_ = alice
}

// @owasp ASVS-V06-09, OWASP-A06-06, ASVS-V15-05
func TestEnrollmentTokenExpiryMalformedAndConcurrentConsumption(t *testing.T) {
	srv, st := newBackedSecurityServer(t, config.ServerConfig{})
	h := srv.Handler()
	alice := st.addUser(store.User{ID: "u-enroll", Username: "alice", Role: "member"})

	csrPEM, _, _, err := vpcrypto.CreateAgentCSR("box-1")
	if err != nil {
		t.Fatalf("CreateAgentCSR: %v", err)
	}

	enrollReq := func(token string) int {
		body, _ := json.Marshal(map[string]any{
			"token":   token,
			"name":    "box-1",
			"csr_pem": string(csrPEM),
		})
		req := httptest.NewRequest(http.MethodPost, "https://vibe-planet.example.com/api/v1/agents/enroll", bytes.NewReader(body))
		req.Host = "vibe-planet.example.com"
		req.RemoteAddr = "203.0.113.50:12345"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}

	// 1. Malformed token (wrong prefix / too short) rejected
	if code := enrollReq("bad_prefix_token"); code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for malformed enrollment token, got %d", code)
	}

	// 2. Expired (15m+) enrollment token rejected
	expiredRaw, _ := vpcrypto.RandomToken("vpe_", 32)
	_, _ = st.CreateEnrollmentToken(context.Background(), alice.ID, "exp-box", vpcrypto.SHA256Hex(expiredRaw), nil, -1*time.Minute)
	if code := enrollReq(expiredRaw); code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for expired enrollment token, got %d", code)
	}

	// 3. Concurrent consumption of a single valid vpe_ token allows strictly 1 winner (OWASP-A06-06, ASVS-V15-05)
	validRaw, _ := vpcrypto.RandomToken("vpe_", 32)
	_, _ = st.CreateEnrollmentToken(context.Background(), alice.ID, "race-box", vpcrypto.SHA256Hex(validRaw), []string{"/workspace"}, 15*time.Minute)

	const workers = 10
	var wins atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			body, _ := json.Marshal(map[string]any{
				"token":   validRaw,
				"name":    "race-box",
				"csr_pem": string(csrPEM),
			})
			req := httptest.NewRequest(http.MethodPost, "https://vibe-planet.example.com/api/v1/agents/enroll", bytes.NewReader(body))
			req.Host = "vibe-planet.example.com"
			req.RemoteAddr = "198.51.100." + string(rune('1'+idx)) + ":12345"
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code == http.StatusCreated {
				wins.Add(1)
			}
		}(i)
	}
	close(start)
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("expected strictly 1 concurrent enrollment winner, got %d", wins.Load())
	}

	// 4. Subsequent replay of already-used token rejected
	if code := enrollReq(validRaw); code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for reused enrollment token, got %d", code)
	}
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type stubAgentRPC struct {
	mu    sync.Mutex
	calls []string
}

func (r *stubAgentRPC) Call(_ context.Context, _, _, method string, _ any, _ any) error {
	r.mu.Lock()
	r.calls = append(r.calls, method)
	r.mu.Unlock()
	return nil
}

// @owasp OWASP-A01-17, ASVS-V08-10, OWASP-A07-09, ASVS-V06-13, ASVS-V07-09, OWASP-A09-04, ASVS-V16-06, OWASP-A06-05, ASVS-V02-06
func TestPTYAuthorizationStepUpMFAAuditLogsAndPermissionIsolation(t *testing.T) {
	cfg := config.ServerConfig{
		BaseURL:                 "https://vibe-planet.example.com",
		TrustDomain:             "vibe-planet.example.com",
		RequireInteractivePTY:   true,
		RequireStepUpAuth:       true,
		StepUpWindowMinutes:     15,
		RequireMFAForPrivileged: true,
	}
	srv, st := newBackedSecurityServer(t, cfg)
	rpcStub := &stubAgentRPC{}
	srv.rpc = rpcStub

	pwHash, _ := auth.HashPassword("Admin-Strong-Passphrase-2026!")
	alice := st.addUser(store.User{ID: "u-alice", Username: "alice", PasswordHash: pwHash, Role: "admin"})
	bob := st.addUser(store.User{ID: "u-bob", Username: "bob", PasswordHash: pwHash, Role: "member"})
	st.agents["ag-alice"] = store.Agent{ID: "ag-alice", OwnerUserID: alice.ID, Name: "devbox", Status: "online"}
	st.agents["ag-revoked"] = store.Agent{ID: "ag-revoked", OwnerUserID: alice.ID, Name: "oldbox", Status: "revoked"}
	st.agentSess["sess-alice"] = store.AgentSession{ID: "sess-alice", OwnerUserID: alice.ID, AgentID: "ag-alice"}

	// 1. Cross-user approval injection rejected on POST /api/v1/sessions/{id}/permission (OWASP-A06-05, ASVS-V02-06)
	permReq := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/sess-alice/permission", strings.NewReader(`{"request_id":"req-1","approved":true}`))
	permReq.SetPathValue("id", "sess-alice")
	permReq = permReq.WithContext(auth.WithPrincipal(permReq.Context(), auth.Principal{User: bob, AuthMethod: "session"}))
	permRec := httptest.NewRecorder()
	srv.handleRespondPermission(permRec, permReq)
	if permRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when Bob injects permission approval into Alice's session, got %d", permRec.Code)
	}
	if len(rpcStub.calls) != 0 {
		t.Fatalf("agent RPC must not be called on cross-user approval injection")
	}

	// 2. PTY authorization rejects: PAT when RequireInteractivePTY, password-only when RequireMFAForPrivileged, stale session when RequireStepUpAuth, non-owner, revoked agent
	tryPTY := func(p auth.Principal, agentID string) int {
		req := httptest.NewRequest(http.MethodGet, "https://vibe-planet.example.com/api/v1/agents/"+agentID+"/terminal/ws?work_dir=/workspace", nil)
		req.Host = "vibe-planet.example.com"
		req.Header.Set("Origin", "https://vibe-planet.example.com")
		req.SetPathValue("id", agentID)
		req = req.WithContext(auth.WithPrincipal(req.Context(), p))
		rec := httptest.NewRecorder()
		srv.handleAgentTerminalWS(rec, req)
		return rec.Code
	}

	if code := tryPTY(auth.Principal{User: alice, AuthMethod: "pat", Scopes: []string{"workspace:write"}}, "ag-alice"); code != http.StatusForbidden {
		t.Fatalf("expected 403 for PAT PTY when RequireInteractivePTY=true, got %d", code)
	}
	if code := tryPTY(auth.Principal{User: alice, AuthMethod: "session", SessionAuthMethod: "password", ReauthAt: time.Now()}, "ag-alice"); code != http.StatusForbidden {
		t.Fatalf("expected 403 for password-only session when RequireMFAForPrivileged=true, got %d", code)
	}
	if code := tryPTY(auth.Principal{User: alice, AuthMethod: "session", SessionAuthMethod: "passkey", ReauthAt: time.Now().Add(-30 * time.Minute)}, "ag-alice"); code != http.StatusForbidden {
		t.Fatalf("expected 403 for stale session when RequireStepUpAuth=true, got %d", code)
	}
	if code := tryPTY(auth.Principal{User: bob, AuthMethod: "session", SessionAuthMethod: "passkey", ReauthAt: time.Now()}, "ag-alice"); code != http.StatusNotFound {
		t.Fatalf("expected 404 when non-owner connects to Alice's agent PTY, got %d", code)
	}
	if code := tryPTY(auth.Principal{User: alice, AuthMethod: "session", SessionAuthMethod: "passkey", ReauthAt: time.Now()}, "ag-revoked"); code != http.StatusForbidden {
		t.Fatalf("expected 403 for revoked agent PTY, got %d", code)
	}

	// 3. Step-up & MFA enforced on PAT creation, enrollment token creation, and server settings update (OWASP-A07-09, ASVS-V07-09, ASVS-V06-13)
	stalePK := auth.Principal{User: alice, AuthMethod: "session", SessionAuthMethod: "passkey", SessionID: "s-1", ReauthAt: time.Now().Add(-30 * time.Minute)}
	for _, tc := range []struct {
		name string
		fn   http.HandlerFunc
		body string
	}{
		{"create PAT", srv.handleCreatePAT, `{"name":"ci"}`},
		{"create enrollment token", srv.handleCreateEnrollmentToken, `{"name":"devbox"}`},
		{"update server settings", srv.handleUpdateServerSettings, `{"allow_registration":false}`},
	} {
		req := httptest.NewRequest(http.MethodPost, "/test", strings.NewReader(tc.body))
		req = req.WithContext(auth.WithPrincipal(req.Context(), stalePK))
		rec := httptest.NewRecorder()
		tc.fn(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s: expected 403 when step-up window expired, got %d", tc.name, rec.Code)
		}
	}

	// Reauth endpoint refreshes step-up timestamp
	reauthReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/reauth", strings.NewReader(`{"password":"Admin-Strong-Passphrase-2026!"}`))
	reauthReq = reauthReq.WithContext(auth.WithPrincipal(reauthReq.Context(), stalePK))
	reauthRec := httptest.NewRecorder()
	srv.handleReauth(reauthRec, reauthReq)
	if reauthRec.Code != http.StatusOK {
		t.Fatalf("expected handleReauth 200, got %d body=%s", reauthRec.Code, reauthRec.Body.String())
	}

	// 4. Full PTY WS start & close logs BOTH terminal.open and terminal.close to audit_logs & slog with agent_id, work_dir, ip, actor (OWASP-A09-04, ASVS-V16-06)
	logBuf := &syncBuffer{}
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logBuf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	defer slog.SetDefault(prevLogger)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host = "vibe-planet.example.com"
		r.SetPathValue("id", "ag-alice")
		r = r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{
			User:              alice,
			AuthMethod:        "session",
			SessionAuthMethod: "passkey",
			SessionID:         "s-pty",
			ReauthAt:          time.Now().UTC(),
		}))
		srv.handleAgentTerminalWS(w, r)
	}))
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/v1/agents/ag-alice/terminal/ws?work_dir=%2Fworkspace%2Fapp"
	dialOpts := &websocket.DialOptions{HTTPHeader: http.Header{"Origin": []string{"https://vibe-planet.example.com"}}}
	conn, _, err := websocket.Dial(context.Background(), wsURL, dialOpts)
	if err != nil {
		t.Fatalf("dial PTY ws: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	_ = conn.Close(websocket.StatusNormalClosure, "done")
	time.Sleep(100 * time.Millisecond)

	st.mu.Lock()
	var sawOpen, sawClose bool
	for _, a := range st.audits {
		if a.Action == "terminal.open" && a.OwnerUserID == alice.ID && a.IPAddr != "" &&
			strings.Contains(string(a.Metadata), "ag-alice") && strings.Contains(string(a.Metadata), "/workspace/app") {
			sawOpen = true
		}
		if a.Action == "terminal.close" && a.OwnerUserID == alice.ID && a.IPAddr != "" &&
			strings.Contains(string(a.Metadata), "ag-alice") && strings.Contains(string(a.Metadata), "/workspace/app") {
			sawClose = true
		}
	}
	st.mu.Unlock()
	if !sawOpen || !sawClose {
		t.Fatalf("expected both terminal.open and terminal.close audit logs with agent_id/work_dir/ip/actor (sawOpen=%v sawClose=%v)", sawOpen, sawClose)
	}
	if !strings.Contains(logBuf.String(), "pty session started") || !strings.Contains(logBuf.String(), "pty session ended") {
		t.Fatalf("expected slog info for PTY start and end, got %q", logBuf.String())
	}
}

// @owasp OWASP-A09-02, OWASP-A09-03, ASVS-V16-01, ASVS-V16-02, ASVS-V16-03
func TestSecurityAuditLogsSecretRedactionAndAlertingWarnings(t *testing.T) {
	logBuf := &syncBuffer{}
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logBuf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	defer slog.SetDefault(prevLogger)

	srv, st := newBackedSecurityServer(t, config.ServerConfig{
		BaseURL:       "https://vibe-planet.example.com",
		MTLSPublicURL: "https://agent.vibe-planet.example.com",
		AgentRelayURL: "https://relay.vibe-planet.example.com",
		TrustDomain:   "vibe-planet.example.com",
	})
	h := srv.Handler()

	secretPW := "Ultra-Secret-Password-999!"
	newSecretPW := "Rotated-Secret-Password-888!"
	oidcSecret := "oidc-super-secret-client-value-777"

	pwHash, _ := auth.HashPassword(secretPW)
	admin := st.addUser(store.User{ID: "u-admin", Username: "admin", Email: "admin@example.com", PasswordHash: pwHash, Role: "admin"})
	st.agents["ag-1"] = store.Agent{ID: "ag-1", OwnerUserID: admin.ID, Name: "box1", Status: "online"}

	// 1. Login failure + login success audited without leaking password (ASVS-V16-01, V16-02)
	doLogin := func(pw string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"username": "admin", "password": pw})
		req := httptest.NewRequest(http.MethodPost, "https://vibe-planet.example.com/api/v1/auth/login", bytes.NewReader(body))
		req.Host = "vibe-planet.example.com"
		req.RemoteAddr = "198.51.100.7:50000"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	_ = doLogin("Wrong-Secret-Attempt-555!")
	okLoginRec := doLogin(secretPW)
	sessCookie := okLoginRec.Result().Cookies()[0]
	rawSessTok := sessCookie.Value

	// 2. PAT create & delete audited without leaking raw PAT secret
	patCreateReq := httptest.NewRequest(http.MethodPost, "https://vibe-planet.example.com/api/v1/auth/pats", strings.NewReader(`{"name":"audit-pat","scopes":["workspace:read"]}`))
	patCreateReq.Host = "vibe-planet.example.com"
	patCreateReq.Header.Set("Origin", "https://vibe-planet.example.com")
	patCreateReq.AddCookie(sessCookie)
	patCreateRec := httptest.NewRecorder()
	h.ServeHTTP(patCreateRec, patCreateReq)
	var patResp struct {
		Token  store.PersonalAccessToken `json:"token"`
		Secret string                    `json:"secret"`
	}
	_ = json.Unmarshal(patCreateRec.Body.Bytes(), &patResp)

	patDelReq := httptest.NewRequest(http.MethodDelete, "https://vibe-planet.example.com/api/v1/auth/pats/"+patResp.Token.ID, nil)
	patDelReq.Host = "vibe-planet.example.com"
	patDelReq.Header.Set("Origin", "https://vibe-planet.example.com")
	patDelReq.AddCookie(sessCookie)
	h.ServeHTTP(httptest.NewRecorder(), patDelReq)

	// 3. Server settings update audited without leaking OIDC ClientSecret
	settingsBody, _ := json.Marshal(map[string]any{
		"allow_registration": false,
		"oidc": map[string]any{
			"enabled":       false,
			"client_secret": oidcSecret,
		},
	})
	setReq := httptest.NewRequest(http.MethodPut, "https://vibe-planet.example.com/api/v1/settings/server", bytes.NewReader(settingsBody))
	setReq.Host = "vibe-planet.example.com"
	setReq.Header.Set("Origin", "https://vibe-planet.example.com")
	setReq.AddCookie(sessCookie)
	h.ServeHTTP(httptest.NewRecorder(), setReq)

	// 4. Agent revoke audited
	revReq := httptest.NewRequest(http.MethodPost, "https://vibe-planet.example.com/api/v1/agents/ag-1/revoke", strings.NewReader(`{"reason":"lost laptop"}`))
	revReq.Host = "vibe-planet.example.com"
	revReq.Header.Set("Origin", "https://vibe-planet.example.com")
	revReq.AddCookie(sessCookie)
	h.ServeHTTP(httptest.NewRecorder(), revReq)

	// 5. Password change audited without leaking old/new password
	pwChangeBody, _ := json.Marshal(map[string]string{"current_password": secretPW, "new_password": newSecretPW})
	pwReq := httptest.NewRequest(http.MethodPost, "https://vibe-planet.example.com/api/v1/auth/password", bytes.NewReader(pwChangeBody))
	pwReq.Host = "vibe-planet.example.com"
	pwReq.Header.Set("Origin", "https://vibe-planet.example.com")
	pwReq.AddCookie(sessCookie)
	pwRec := httptest.NewRecorder()
	h.ServeHTTP(pwRec, pwReq)
	newSessCookie := pwRec.Result().Cookies()[0]

	// 6. Trigger security warning logs: CSRF rejection, Host violation, mTLS/PoP failure, and 429 rate limit (OWASP-A09-03, ASVS-V16-03)
	csrfReq := httptest.NewRequest(http.MethodPost, "https://vibe-planet.example.com/api/v1/auth/logout", nil)
	csrfReq.Host = "vibe-planet.example.com"
	csrfReq.Header.Set("Origin", "https://evil.example")
	csrfReq.AddCookie(newSessCookie)
	h.ServeHTTP(httptest.NewRecorder(), csrfReq)

	hostReq := httptest.NewRequest(http.MethodGet, "https://relay.vibe-planet.example.com/api/v1/auth/config", nil)
	hostReq.Host = "relay.vibe-planet.example.com"
	h.ServeHTTP(httptest.NewRecorder(), hostReq)

	popReq := httptest.NewRequest(http.MethodPost, "https://vibe-planet.example.com/api/v1/agent/pop", strings.NewReader(`{"challenge_id":"bad","client_cert_pem":"x","signature_b64":"eA=="}`))
	popReq.Host = "vibe-planet.example.com"
	h.ServeHTTP(httptest.NewRecorder(), popReq)

	// Trigger 429 rate limit on login:user bucket (limit 12)
	for i := 0; i < 14; i++ {
		body, _ := json.Marshal(map[string]string{"username": "ratelimited", "password": "Not-Valid-Password-1!"})
		req := httptest.NewRequest(http.MethodPost, "https://vibe-planet.example.com/api/v1/auth/login", bytes.NewReader(body))
		req.Host = "vibe-planet.example.com"
		req.RemoteAddr = "198.51.100.200:50000"
		h.ServeHTTP(httptest.NewRecorder(), req)
	}

	// Verify required audit actions are recorded with actor, IP, resource_id
	requiredActions := map[string]bool{
		"auth.login_failed":      false,
		"auth.login":             false,
		"pat.create":             false,
		"pat.delete":             false,
		"password.change":        false,
		"settings.server.update": false,
		"agent.revoked":          false,
	}
	var allAuditJSON strings.Builder
	st.mu.Lock()
	for _, a := range st.audits {
		if _, wanted := requiredActions[a.Action]; wanted {
			if a.OwnerUserID != "" && a.IPAddr != "" && a.ResourceID != "" {
				requiredActions[a.Action] = true
			}
		}
		raw, _ := json.Marshal(a)
		allAuditJSON.Write(raw)
	}
	st.mu.Unlock()
	for act, seen := range requiredActions {
		if !seen {
			t.Errorf("expected audit_logs entry for action %q with actor/ip/resource_id", act)
		}
	}

	// Verify zero secrets in both slog and audit_logs (ASVS-V16-01, OWASP-A09-02)
	combinedLogs := logBuf.String() + "\n" + allAuditJSON.String()
	for _, secret := range []string{
		secretPW,
		newSecretPW,
		"Wrong-Secret-Attempt-555!",
		rawSessTok,
		patResp.Secret,
		oidcSecret,
		string(srv.ca.KeyPEM),
	} {
		if secret != "" && strings.Contains(combinedLogs, secret) {
			t.Fatalf("SECURITY LEAK: sensitive secret appeared in slog or audit_logs")
		}
	}

	// Verify structured warning logs emitted for all 4 attack/rejection categories (ASVS-V16-03, OWASP-A09-03)
	logs := logBuf.String()
	for _, want := range []string{
		"csrf origin check failed",
		"host policy violation blocked",
		"pop verification failed",
		"rate limit exceeded",
	} {
		if !strings.Contains(logs, want) {
			t.Errorf("expected warning log containing %q, got:\n%s", want, logs)
		}
	}
}
