package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/config"
	vpcrypto "github.com/elda27/vibe-planet/internal/crypto"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/store"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	cfg := config.ServerConfig{
		BaseURL:       "https://vibe-planet.example.com",
		MTLSPublicURL: "https://agent.vibe-planet.example.com",
		AgentRelayURL: "https://vibe-planet-agent.example.com",
		TrustDomain:   "vibe-planet.example.com",
	}
	ca, err := vpcrypto.GenerateCA(cfg.TrustDomain)
	if err != nil {
		t.Fatalf("GenerateCA: %v", err)
	}
	authSvc, err := auth.NewService(context.Background(), cfg, nil)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	return NewServer(cfg, nil, authSvc, ca, hub.NewHub(nil))
}

// @owasp OWASP-A01-08, ASVS-V08-09
func TestAgentHandlerBlocksUserEndpoints(t *testing.T) {
	srv := newTestServer(t)
	h := srv.AgentHandler()

	// Allowed agent/health routes
	for _, tc := range []struct {
		method string
		path   string
		want   int
	}{
		{http.MethodGet, "/healthz", http.StatusOK},
		{http.MethodGet, "/api/v1/pki/ca.crt", http.StatusOK},
		{http.MethodPost, "/api/v1/agent/challenge", http.StatusOK},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("AgentHandler %s %s: got %d want %d", tc.method, tc.path, rec.Code, tc.want)
		}
	}

	// Blocked Web UI and user API routes
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/"},
		{http.MethodGet, "/api/v1/auth/config"},
		{http.MethodPost, "/api/v1/auth/register"},
		{http.MethodPost, "/api/v1/auth/login"},
		{http.MethodGet, "/api/v1/projects"},
		{http.MethodGet, "/api/v1/settings/server"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("AgentHandler should block %s %s with 403, got %d", tc.method, tc.path, rec.Code)
		}
	}
}

// @owasp OWASP-A01-08, ASVS-V04-03, ASVS-V08-09
func TestAgentRelayGuardHostHardening(t *testing.T) {
	srv := newTestServer(t)
	h := srv.Handler()

	// Blocked hosts on non-agent endpoints (including trailing dot & mTLS host & unknown Host)
	for _, host := range []string{
		"vibe-planet-agent.example.com",
		"vibe-planet-agent.example.com.",
		"vibe-planet-agent.example.com:443",
		"agent.vibe-planet.example.com",
		"agent.vibe-planet.example.com:8443",
		"spoofed.evil.example",
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/config", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected Host=%q on /api/v1/auth/config to be blocked (403), got %d", host, rec.Code)
		}
	}

	// Allowed hosts on non-agent endpoints: base_url and localhost (port-forward)
	for _, host := range []string{"vibe-planet.example.com", "localhost:8080", "127.0.0.1:8080"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/config", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected Host=%q on /api/v1/auth/config to succeed (200), got %d", host, rec.Code)
		}
	}

	// Health probes and agent PKI endpoints remain allowed on relay host
	req := httptest.NewRequest(http.MethodGet, "/api/v1/pki/ca.crt", nil)
	req.Host = "vibe-planet-agent.example.com"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected /api/v1/pki/ca.crt on relay host to return 200, got %d", rec.Code)
	}
}

// @owasp OWASP-A01-05, OWASP-A01-06, ASVS-V08-02, ASVS-V08-03
func TestPATScopeAndInteractiveEnforcement(t *testing.T) {
	srv := newTestServer(t)

	// 1. requireInteractive blocks PATs, allows sessions
	called := false
	interactiveHandler := requireInteractive(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})
	patPrincipal := auth.Principal{
		User:       store.User{ID: "u1", Username: "admin", Role: "admin"},
		AuthMethod: "pat",
		Scopes:     []string{"workspace:read", "workspace:write", "tasks:write", "agents:manage", "mcp:access"},
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/pats", nil)
	req = req.WithContext(auth.WithPrincipal(req.Context(), patPrincipal))
	rec := httptest.NewRecorder()
	interactiveHandler(rec, req)
	if rec.Code != http.StatusForbidden || called {
		t.Fatalf("expected PAT to be blocked on interactive endpoint, got %d called=%v", rec.Code, called)
	}

	// 2. Direct handler defense-in-depth on handleCreatePAT and settings handlers
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/pats", bytes.NewBufferString(`{"name":"esc","scopes":["workspace:write"]}`))
	req = req.WithContext(auth.WithPrincipal(req.Context(), patPrincipal))
	srv.handleCreatePAT(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected handleCreatePAT to reject PAT, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/server", bytes.NewBufferString(`{"allow_registration":true}`))
	req = req.WithContext(auth.WithPrincipal(req.Context(), patPrincipal))
	srv.handleUpdateServerSettings(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected handleUpdateServerSettings to reject admin PAT, got %d", rec.Code)
	}

	// 3. handleCreatePAT rejects wildcard "*" and unknown scopes even for interactive sessions
	sessPrincipal := auth.Principal{
		User:       store.User{ID: "u1", Username: "alice", Role: "member"},
		AuthMethod: "session",
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/pats", bytes.NewBufferString(`{"name":"bad","scopes":["*"]}`))
	req = req.WithContext(auth.WithPrincipal(req.Context(), sessPrincipal))
	srv.handleCreatePAT(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected wildcard PAT scope to be rejected with 400, got %d", rec.Code)
	}

	// 4. Read-only PAT cannot access write-scoped handlers
	roPAT := auth.Principal{
		User:       store.User{ID: "u1", Username: "alice", Role: "member"},
		AuthMethod: "pat",
		Scopes:     []string{"workspace:read"},
	}
	writeHandler := requireScope("workspace:write", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/sessions", nil)
	req = req.WithContext(auth.WithPrincipal(req.Context(), roPAT))
	writeHandler(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected workspace:read PAT to be blocked from workspace:write, got %d", rec.Code)
	}
}

// @owasp OWASP-A05-02, OWASP-A05-05, ASVS-V01-02, ASVS-V01-09, ASVS-V05-01
func TestShellSingleQuoteAndAttachmentMIMEAllowlist(t *testing.T) {
	quoted := shellSingleQuote("$(id)`whoami`'evil'")
	if !strings.HasPrefix(quoted, "'") || !strings.HasSuffix(quoted, "'") || !strings.Contains(quoted, `'\''`) {
		t.Fatalf("unexpected shellSingleQuote output: %s", quoted)
	}

	// SVG preview_url must NOT be embedded
	svgB64 := base64.StdEncoding.EncodeToString([]byte(`<svg onload="alert(1)"/>`))
	meta, err := buildAttachmentEventMeta([]hub.SessionAttachment{
		{Name: "xss.svg", MimeType: "image/svg+xml", DataB64: svgB64},
	})
	if err != nil {
		t.Fatalf("buildAttachmentEventMeta: %v", err)
	}
	if _, hasPreview := meta[0]["preview_url"]; hasPreview {
		t.Fatalf("expected image/svg+xml preview_url to be omitted, got %+v", meta[0])
	}

	// Valid PNG gets preview_url
	pngB64 := base64.StdEncoding.EncodeToString([]byte{0x89, 'P', 'N', 'G'})
	meta2, err := buildAttachmentEventMeta([]hub.SessionAttachment{
		{Name: "ok.png", MimeType: "image/png", DataB64: pngB64},
	})
	if err != nil {
		t.Fatalf("buildAttachmentEventMeta png: %v", err)
	}
	if _, hasPreview := meta2[0]["preview_url"]; !hasPreview {
		t.Fatalf("expected image/png preview_url to be present")
	}
}

// @owasp OWASP-A01-01, OWASP-A10-01, ASVS-V03-01, ASVS-V08-01
func TestUnauthenticatedRequestsBlockedOnProtectedRoutes(t *testing.T) {
	srv := newTestServer(t)
	h := srv.Handler()

	protected := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/auth/me"},
		{http.MethodPut, "/api/v1/auth/profile"},
		{http.MethodPost, "/api/v1/auth/password"},
		{http.MethodGet, "/api/v1/auth/passkeys"},
		{http.MethodGet, "/api/v1/auth/sessions"},
		{http.MethodPost, "/api/v1/auth/sessions/revoke-all"},
		{http.MethodGet, "/api/v1/auth/pats"},
		{http.MethodPost, "/api/v1/auth/pats"},
		{http.MethodGet, "/api/v1/audit-logs"},
		{http.MethodGet, "/api/v1/settings/server"},
		{http.MethodPut, "/api/v1/settings/server"},
		{http.MethodGet, "/api/v1/projects"},
		{http.MethodPost, "/api/v1/projects"},
		{http.MethodGet, "/api/v1/agents"},
		{http.MethodGet, "/api/v1/tasks"},
		{http.MethodPost, "/api/v1/tasks"},
		{http.MethodPost, "/api/v1/mcp"},
	}

	for _, tc := range protected {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.Host = "vibe-planet.example.com"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without auth: got %d want 401", tc.method, tc.path, rec.Code)
		}
		if rec.Header().Get("X-Frame-Options") != "DENY" {
			t.Fatalf("%s %s missing X-Frame-Options: DENY header", tc.method, tc.path)
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s %s missing X-Content-Type-Options: nosniff header", tc.method, tc.path)
		}
	}
}

// @owasp OWASP-A01-12, ASVS-V03-05
func TestLogoutCSRFProtection(t *testing.T) {
	srv := newTestServer(t)
	h := srv.Handler()

	// Cross-origin logout must be blocked with 403
	evilReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	evilReq.Host = "vibe-planet.example.com"
	evilReq.Header.Set("Origin", "https://evil.example")
	evilReq.Header.Set("Sec-Fetch-Site", "cross-site")
	evilRec := httptest.NewRecorder()
	h.ServeHTTP(evilRec, evilReq)
	if evilRec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin logout: got %d want 403", evilRec.Code)
	}

	// Same-origin logout succeeds
	goodReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	goodReq.Host = "vibe-planet.example.com"
	goodReq.Header.Set("Origin", "https://vibe-planet.example.com")
	goodReq.Header.Set("Sec-Fetch-Site", "same-origin")
	goodRec := httptest.NewRecorder()
	h.ServeHTTP(goodRec, goodReq)
	if goodRec.Code != http.StatusOK {
		t.Fatalf("same-origin logout: got %d want 200", goodRec.Code)
	}
}

// @owasp OWASP-A02-02, OWASP-A06-01, ASVS-V02-08, ASVS-V13-06
func TestRegistrationDisabledAndLoginRateLimit(t *testing.T) {
	srv := newTestServer(t)
	h := srv.Handler()

	// Self-registration is disabled by default -> 403
	regReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register", bytes.NewBufferString(`{"username":"alice","password":"super-secret-password-123"}`))
	regReq.Host = "vibe-planet.example.com"
	regRec := httptest.NewRecorder()
	h.ServeHTTP(regRec, regReq)
	if regRec.Code != http.StatusForbidden {
		t.Fatalf("registration when disabled: got %d want 403", regRec.Code)
	}

	// Login enforces IP rate limit (25 attempts per 10m; 26th returns 429)
	for i := 0; i < 25; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"username":"","password":""}`))
		req.Host = "vibe-planet.example.com"
		req.RemoteAddr = "198.51.100.77:12345"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("login attempt %d: got %d want 400", i+1, rec.Code)
		}
	}
	limitedReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"username":"admin","password":"secret"}`))
	limitedReq.Host = "vibe-planet.example.com"
	limitedReq.RemoteAddr = "198.51.100.77:12345"
	limitedRec := httptest.NewRecorder()
	h.ServeHTTP(limitedRec, limitedReq)
	if limitedRec.Code != http.StatusTooManyRequests {
		t.Fatalf("26th login attempt from same IP: got %d want 429", limitedRec.Code)
	}
}

// @owasp OWASP-A06-02, OWASP-A08-04, ASVS-V01-10
func TestReadJSONBodySizeLimit(t *testing.T) {
	oversized := `{"name":"` + strings.Repeat("a", (2<<20)+128) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(oversized))
	rec := httptest.NewRecorder()
	var dst map[string]any
	if ok := readJSON(rec, req, &dst); ok {
		t.Fatal("expected oversized JSON payload (>2MiB) to be rejected")
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for oversized JSON payload, got %d", rec.Code)
	}
}

// @owasp OWASP-A01-09, ASVS-V05-07
func TestSPAHandlerPreventsPathTraversal(t *testing.T) {
	parentDir := t.TempDir()
	webDir := filepath.Join(parentDir, "dist")
	if err := os.MkdirAll(webDir, 0o755); err != nil {
		t.Fatalf("mkdir webDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(webDir, "index.html"), []byte("<html>ok</html>"), 0o644); err != nil {
		t.Fatalf("write index.html: %v", err)
	}
	secretContent := "SUPER_SECRET_OUTSIDE_WEBROOT"
	if err := os.WriteFile(filepath.Join(parentDir, "secret.txt"), []byte(secretContent), 0o644); err != nil {
		t.Fatalf("write secret.txt: %v", err)
	}

	srv := newTestServer(t)
	srv.cfg.WebDir = webDir
	h := srv.spaHandler()

	for _, rawPath := range []string{
		"/../secret.txt",
		"/../../etc/passwd",
		"/assets/../../secret.txt",
	} {
		req := httptest.NewRequest(http.MethodGet, "http://localhost:8080/", nil)
		req.URL.Path = rawPath
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if strings.Contains(rec.Body.String(), secretContent) {
			t.Fatalf("path traversal leaked secret file for %q", rawPath)
		}
		if rec.Code != http.StatusForbidden && rec.Code != http.StatusOK {
			t.Fatalf("unexpected status %d for %q", rec.Code, rawPath)
		}
	}
}

// @owasp OWASP-A01-05, OWASP-A01-06, OWASP-A01-07, ASVS-V08-02, ASVS-V08-03, ASVS-V08-06
func TestMCPAndPATScopeEnforcement(t *testing.T) {
	srv := newTestServer(t)

	// 1. PAT without mcp:access is rejected by handleMCP
	noMCP := auth.Principal{
		User:       store.User{ID: "u1", Username: "alice", Role: "member"},
		AuthMethod: "pat",
		Scopes:     []string{"workspace:read"},
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/mcp", bytes.NewBufferString(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req = req.WithContext(auth.WithPrincipal(req.Context(), noMCP))
	srv.handleMCP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("handleMCP without mcp:access: got %d want 403", rec.Code)
	}

	// 2. PAT with mcp:access only (no tasks:write) can list tools, but cannot create/move tasks
	readOnlyMCP := auth.Principal{
		User:       store.User{ID: "u1", Username: "alice", Role: "member"},
		AuthMethod: "pat",
		Scopes:     []string{"mcp:access"},
	}
	for _, toolName := range []string{"create_task", "move_task"} {
		body := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"` + toolName + `","arguments":{"project_id":"p1","task_id":"t1","title":"x","status":"done"}}}`
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodPost, "/api/v1/mcp", bytes.NewBufferString(body))
		req = req.WithContext(auth.WithPrincipal(req.Context(), readOnlyMCP))
		srv.handleMCP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("handleMCP %s expected JSON-RPC 200 envelope, got %d", toolName, rec.Code)
		}
		var rpcResp struct {
			Error *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &rpcResp); err != nil {
			t.Fatalf("unmarshal MCP response: %v", err)
		}
		if rpcResp.Error == nil || rpcResp.Error.Code != -32001 {
			t.Fatalf("handleMCP %s without tasks:write: expected JSON-RPC error -32001, got %+v", toolName, rpcResp.Error)
		}
	}

	// 3. PAT cannot change password directly via handleChangePassword
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/password", bytes.NewBufferString(`{"current_password":"a","new_password":"new-password-123"}`))
	req = req.WithContext(auth.WithPrincipal(req.Context(), readOnlyMCP))
	srv.handleChangePassword(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("handleChangePassword with PAT: got %d want 403", rec.Code)
	}

	// 4. requireAllScopes blocks PAT missing one of the required scopes
	partialPAT := auth.Principal{
		User:       store.User{ID: "u1", Username: "alice", Role: "member"},
		AuthMethod: "pat",
		Scopes:     []string{"tasks:write"},
	}
	allHandler := requireAllScopes([]string{"tasks:write", "workspace:write"}, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/tasks/t1/attempts", nil)
	req = req.WithContext(auth.WithPrincipal(req.Context(), partialPAT))
	allHandler(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("requireAllScopes with partial PAT: got %d want 403", rec.Code)
	}
}
