package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/store"
)

// @owasp OWASP-A01-01, OWASP-A10-01, ASVS-V04-01, ASVS-V08-01
func TestUnauthenticatedRequestsRejectedAcrossProtectedEndpoints(t *testing.T) {
	srv := newTestServer(t)
	h := srv.Handler()

	protected := []struct {
		method string
		path   string
	}{
		// Account, Profile, Passkeys, Sessions, PATs, Audit Logs, Server Settings
		{http.MethodGet, "/api/v1/auth/me"},
		{http.MethodPut, "/api/v1/auth/profile"},
		{http.MethodPost, "/api/v1/auth/password"},
		{http.MethodPost, "/api/v1/auth/passkeys/register/begin"},
		{http.MethodPost, "/api/v1/auth/passkeys/register/finish"},
		{http.MethodGet, "/api/v1/auth/passkeys"},
		{http.MethodDelete, "/api/v1/auth/passkeys/pk-1"},
		{http.MethodGet, "/api/v1/auth/sessions"},
		{http.MethodDelete, "/api/v1/auth/sessions/sess-1"},
		{http.MethodPost, "/api/v1/auth/sessions/revoke-all"},
		{http.MethodGet, "/api/v1/auth/pats"},
		{http.MethodPost, "/api/v1/auth/pats"},
		{http.MethodDelete, "/api/v1/auth/pats/pat-1"},
		{http.MethodGet, "/api/v1/audit-logs"},
		{http.MethodGet, "/api/v1/settings/server"},
		{http.MethodPut, "/api/v1/settings/server"},
		{http.MethodPost, "/api/v1/settings/server/reset"},
		{http.MethodPost, "/api/v1/settings/oidc/test"},
		{http.MethodGet, "/api/v1/settings/user"},
		{http.MethodPut, "/api/v1/settings/user"},
		{http.MethodGet, "/api/v1/notifications"},
		{http.MethodPost, "/api/v1/notifications/read-all"},
		{http.MethodPost, "/api/v1/notifications/read-by-target"},
		{http.MethodPost, "/api/v1/notifications/n-1/read"},
		{http.MethodDelete, "/api/v1/notifications/n-1"},
		{http.MethodDelete, "/api/v1/notifications"},
		{http.MethodGet, "/api/v1/notifications/settings"},
		{http.MethodPut, "/api/v1/notifications/settings"},
		{http.MethodPost, "/api/v1/notifications/push/subscribe"},
		{http.MethodPost, "/api/v1/notifications/push/unsubscribe"},
		{http.MethodDelete, "/api/v1/notifications/push/subscriptions/sub-1"},
		{http.MethodPost, "/api/v1/notifications/test"},

		// Agent Fleet & PKI Management
		{http.MethodGet, "/api/v1/agents"},
		{http.MethodGet, "/api/v1/agents/releases"},
		{http.MethodPost, "/api/v1/agents/update-all"},
		{http.MethodPost, "/api/v1/agents/enrollment-tokens"},
		{http.MethodGet, "/api/v1/agents/enrollment-tokens"},
		{http.MethodGet, "/api/v1/agents/ag-1/certificates"},
		{http.MethodPost, "/api/v1/agents/ag-1/rotate"},
		{http.MethodPost, "/api/v1/agents/ag-1/update"},
		{http.MethodPost, "/api/v1/agents/ag-1/revoke"},
		{http.MethodDelete, "/api/v1/agents/ag-1"},
		{http.MethodGet, "/api/v1/agents/ag-1/local-history/session"},
		{http.MethodGet, "/api/v1/agents/ag-1/models"},
		{http.MethodGet, "/api/v1/agents/ag-1/commands"},
		{http.MethodGet, "/api/v1/agents/ag-1/files"},
		{http.MethodGet, "/api/v1/agents/ag-1/file"},
		{http.MethodGet, "/api/v1/agents/ag-1/quota"},
		{http.MethodGet, "/api/v1/agents/ag-1/fs/list"},
		{http.MethodGet, "/api/v1/agents/ag-1/git/changes"},
		{http.MethodPost, "/api/v1/agents/ag-1/git/apply"},
		{http.MethodPost, "/api/v1/agents/ag-1/git/commit-message"},
		{http.MethodPost, "/api/v1/agents/ag-1/git/revert"},
		{http.MethodGet, "/api/v1/agents/ag-1/git/worktrees"},
		{http.MethodPost, "/api/v1/agents/ag-1/git/worktrees"},
		{http.MethodDelete, "/api/v1/agents/ag-1/git/worktrees"},
		{http.MethodGet, "/api/v1/agents/ag-1/git/worktrees/compare"},
		{http.MethodPost, "/api/v1/agents/ag-1/git/worktrees/merge"},
		{http.MethodPost, "/api/v1/agents/ag-1/git/worktrees/push"},
		{http.MethodPost, "/api/v1/agents/ag-1/git/worktrees/pr"},
		{http.MethodGet, "/api/v1/agents/ag-1/provider-login/ws"},
		{http.MethodGet, "/api/v1/agents/ag-1/terminal/ws"},
		{http.MethodGet, "/api/v1/terminals"},
		{http.MethodDelete, "/api/v1/terminals/t-1"},

		// Projects, Workspaces, Files, Git, Sessions, Local History
		{http.MethodGet, "/api/v1/projects"},
		{http.MethodPost, "/api/v1/projects"},
		{http.MethodGet, "/api/v1/projects/discover"},
		{http.MethodPost, "/api/v1/projects/import"},
		{http.MethodGet, "/api/v1/projects/p-1"},
		{http.MethodPut, "/api/v1/projects/p-1"},
		{http.MethodDelete, "/api/v1/projects/p-1"},
		{http.MethodGet, "/api/v1/workspaces"},
		{http.MethodPost, "/api/v1/workspaces"},
		{http.MethodGet, "/api/v1/workspaces/w-1"},
		{http.MethodDelete, "/api/v1/workspaces/w-1"},
		{http.MethodGet, "/api/v1/workspaces/w-1/files"},
		{http.MethodGet, "/api/v1/workspaces/w-1/file"},
		{http.MethodPut, "/api/v1/workspaces/w-1/file"},
		{http.MethodGet, "/api/v1/workspaces/w-1/git/status"},
		{http.MethodGet, "/api/v1/workspaces/w-1/git/diff"},
		{http.MethodPost, "/api/v1/workspaces/w-1/git/commit"},
		{http.MethodPost, "/api/v1/workspaces/w-1/git/commit-message"},
		{http.MethodGet, "/api/v1/workspaces/w-1/terminal/ws"},
		{http.MethodGet, "/api/v1/workspaces/w-1/comments"},
		{http.MethodPost, "/api/v1/workspaces/w-1/comments"},
		{http.MethodPost, "/api/v1/workspaces/w-1/comments/send-to-agent"},
		{http.MethodGet, "/api/v1/sessions"},
		{http.MethodPost, "/api/v1/sessions"},
		{http.MethodGet, "/api/v1/sessions/s-1"},
		{http.MethodGet, "/api/v1/sessions/s-1/events"},
		{http.MethodPost, "/api/v1/sessions/s-1/prompt"},
		{http.MethodPost, "/api/v1/sessions/s-1/stop"},
		{http.MethodPost, "/api/v1/sessions/s-1/permission"},
		{http.MethodGet, "/api/v1/local-history"},

		// Kanban Tasks, Workspaces, CEL & GitHub Sync
		{http.MethodGet, "/api/v1/tasks"},
		{http.MethodPost, "/api/v1/tasks"},
		{http.MethodGet, "/api/v1/tasks/t-1"},
		{http.MethodPut, "/api/v1/tasks/t-1"},
		{http.MethodDelete, "/api/v1/tasks/t-1"},
		{http.MethodPost, "/api/v1/tasks/t-1/move"},
		{http.MethodGet, "/api/v1/tasks/t-1/attempts"},
		{http.MethodPost, "/api/v1/tasks/t-1/attempts"},
		{http.MethodGet, "/api/v1/kanban/workspaces"},
		{http.MethodPost, "/api/v1/kanban/workspaces"},
		{http.MethodPut, "/api/v1/kanban/workspaces/kw-1"},
		{http.MethodDelete, "/api/v1/kanban/workspaces/kw-1"},
		{http.MethodPost, "/api/v1/kanban/workspaces/kw-1/sync-skills"},
		{http.MethodGet, "/api/v1/kanban/workspaces/kw-1/schedule-runs"},
		{http.MethodGet, "/api/v1/kanban/workspaces/kw-1/sessions"},
		{http.MethodPost, "/api/v1/kanban/workspaces/kw-1/chat"},
		{http.MethodPost, "/api/v1/kanban/workspaces/kw-1/schedules/s-1/toggle"},
		{http.MethodDelete, "/api/v1/kanban/workspaces/kw-1/schedules/s-1"},
		{http.MethodPost, "/api/v1/kanban/workspaces/kw-1/schedules/s-1/run"},
		{http.MethodPost, "/api/v1/kanban/workspaces/kw-1/schedules/defaults"},
		{http.MethodPost, "/api/v1/kanban/workspaces/kw-1/triggers/in_review/h-1/toggle"},
		{http.MethodDelete, "/api/v1/kanban/workspaces/kw-1/triggers/in_review/h-1"},
		{http.MethodPost, "/api/v1/kanban/cel/generate"},
		{http.MethodPost, "/api/v1/kanban/github/sync"},

		// Events WS & MCP
		{http.MethodGet, "/api/v1/ws/events"},
		{http.MethodPost, "/api/v1/mcp"},
	}

	for _, tc := range protected {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			req.Host = "vibe-planet.example.com"
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("expected 401 without credentials, got %d (body=%s)", rec.Code, rec.Body.String())
			}

			// Malformed/non-vpt Bearer header must also be rejected with 401
			reqBad := httptest.NewRequest(tc.method, tc.path, nil)
			reqBad.Host = "vibe-planet.example.com"
			reqBad.Header.Set("Authorization", "Bearer not-a-valid-token")
			recBad := httptest.NewRecorder()
			h.ServeHTTP(recBad, reqBad)
			if recBad.Code != http.StatusUnauthorized {
				t.Fatalf("expected 401 with malformed Bearer token, got %d", recBad.Code)
			}
		})
	}
}

// @owasp OWASP-A07-03, OWASP-A10-01, ASVS-V04-07
func TestAgentCryptographicEndpointsRequireMTLSOrPoP(t *testing.T) {
	srv := newTestServer(t)

	agentAuthRequired := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/v1/agent/renew", `{"csr_pem":"dummy"}`},
		{http.MethodGet, "/api/v1/agent/ws", ""},
		{http.MethodGet, "/api/v1/agent/releases/latest?os=linux&arch=amd64", ""},
		{http.MethodGet, "/api/v1/agent/releases/download?os=linux&arch=amd64", ""},
	}

	for _, handlerEntry := range []struct {
		name string
		h    http.Handler
		host string
	}{
		{"main_handler_base_host", srv.Handler(), "vibe-planet.example.com"},
		{"main_handler_relay_host", srv.Handler(), "vibe-planet-agent.example.com"},
		{"mtls_agent_handler", srv.AgentHandler(), "agent.vibe-planet.example.com"},
	} {
		for _, tc := range agentAuthRequired {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			req.Host = handlerEntry.host
			rec := httptest.NewRecorder()
			handlerEntry.h.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s %s %s: expected 401 without mTLS/PoP, got %d (body=%s)",
					handlerEntry.name, tc.method, tc.path, rec.Code, rec.Body.String())
			}

			// Bogus PoP ticket must also be rejected with 401
			reqBad := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			reqBad.Host = handlerEntry.host
			reqBad.Header.Set("X-Agent-PoP-Ticket", "invalid-ticket")
			recBad := httptest.NewRecorder()
			handlerEntry.h.ServeHTTP(recBad, reqBad)
			if recBad.Code != http.StatusUnauthorized {
				t.Fatalf("%s %s %s (bogus ticket): expected 401, got %d",
					handlerEntry.name, tc.method, tc.path, recBad.Code)
			}
		}

		// PoP verification endpoint rejects unknown/expired challenge IDs with 401
		popReq := httptest.NewRequest(http.MethodPost, "/api/v1/agent/pop",
			strings.NewReader(`{"challenge_id":"unknown","client_cert_pem":"bad","signature_b64":"AA=="}`))
		popReq.Host = handlerEntry.host
		popRec := httptest.NewRecorder()
		handlerEntry.h.ServeHTTP(popRec, popReq)
		if popRec.Code != http.StatusUnauthorized {
			t.Fatalf("%s POST /api/v1/agent/pop: expected 401 for unknown challenge, got %d",
				handlerEntry.name, popRec.Code)
		}

		// Enroll rejects missing token / CSR with 400
		enrollReq := httptest.NewRequest(http.MethodPost, "/api/v1/agents/enroll", strings.NewReader(`{}`))
		enrollReq.Host = handlerEntry.host
		enrollRec := httptest.NewRecorder()
		handlerEntry.h.ServeHTTP(enrollRec, enrollReq)
		if enrollRec.Code != http.StatusBadRequest {
			t.Fatalf("%s POST /api/v1/agents/enroll empty: expected 400, got %d",
				handlerEntry.name, enrollRec.Code)
		}
	}
}

// @owasp OWASP-A01-08, OWASP-A01-09, ASVS-V04-03, ASVS-V08-09
func TestAgentRelayGuardBlocksPathTraversalAndAllUserRoutes(t *testing.T) {
	srv := newTestServer(t)
	h := srv.Handler()

	// Path traversal attempts under /api/v1/agent/ on the relay host must be blocked immediately with 403
	traversalPaths := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/agent/../auth/config"},
		{http.MethodPost, "/api/v1/agent/../auth/login"},
		{http.MethodGet, "/api/v1/agent/../../healthz/../api/v1/auth/config"},
		{http.MethodGet, "/api/v1/agent/foo/../../projects"},
		{http.MethodGet, "/api/v1/agent//../auth/config"},
		{http.MethodGet, "/api/v1/agents/releases/../enrollment-tokens/download"},
		{http.MethodGet, "/api/v1/agents/releases/linux/../../auth/config"},
		{http.MethodGet, "/api/v1/agents/releases/linux/amd64"},
	}
	for _, tc := range traversalPaths {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.Host = "vibe-planet-agent.example.com"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("relay host traversal %s %s: expected 403, got %d (Location=%q)",
				tc.method, tc.path, rec.Code, rec.Header().Get("Location"))
		}
	}

	// Non-agent routes must be blocked on both AgentHandler and relay/mTLS/unknown hosts
	blockedRoutes := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/"},
		{http.MethodGet, "/login"},
		{http.MethodGet, "/api/v1/auth/config"},
		{http.MethodPost, "/api/v1/auth/register"},
		{http.MethodPost, "/api/v1/auth/login"},
		{http.MethodPost, "/api/v1/auth/logout"},
		{http.MethodGet, "/api/v1/auth/oidc/login"},
		{http.MethodGet, "/api/v1/auth/oidc/callback"},
		{http.MethodPost, "/api/v1/auth/passkeys/login/begin"},
		{http.MethodPost, "/api/v1/auth/passkeys/login/finish"},
		{http.MethodGet, "/api/v1/auth/me"},
		{http.MethodGet, "/api/v1/agents"},
		{http.MethodPost, "/api/v1/agents/enrollment-tokens"},
		{http.MethodGet, "/api/v1/projects"},
		{http.MethodGet, "/api/v1/workspaces"},
		{http.MethodGet, "/api/v1/tasks"},
		{http.MethodGet, "/api/v1/sessions"},
		{http.MethodGet, "/api/v1/ws/events"},
		{http.MethodPost, "/api/v1/mcp"},
		{http.MethodGet, "/api/v1/settings/server"},
	}

	for _, tc := range blockedRoutes {
		for _, host := range []string{
			"vibe-planet-agent.example.com",
			"VIBE-PLANET-AGENT.EXAMPLE.COM:443",
			"agent.vibe-planet.example.com",
			"unknown.attacker.example",
		} {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			req.Host = host
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("Host=%q %s %s: expected 403, got %d", host, tc.method, tc.path, rec.Code)
			}
		}

		reqMTLS := httptest.NewRequest(tc.method, tc.path, nil)
		recMTLS := httptest.NewRecorder()
		srv.AgentHandler().ServeHTTP(recMTLS, reqMTLS)
		if recMTLS.Code != http.StatusForbidden {
			t.Fatalf("AgentHandler %s %s: expected 403, got %d", tc.method, tc.path, recMTLS.Code)
		}
	}
}

// @owasp OWASP-A01-12, OWASP-A02-02, ASVS-V03-05, ASVS-V06-12, ASVS-V13-06
func TestPublicAuthEndpointGuardsAndCSRF(t *testing.T) {
	srv := newTestServer(t)
	h := srv.Handler()

	// 1. Self-registration is disabled by default -> 403
	regReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register",
		strings.NewReader(`{"username":"newuser","password":"a-very-strong-password"}`))
	regReq.Host = "vibe-planet.example.com"
	regRec := httptest.NewRecorder()
	h.ServeHTTP(regRec, regReq)
	if regRec.Code != http.StatusForbidden {
		t.Fatalf("POST /api/v1/auth/register when disabled: expected 403, got %d", regRec.Code)
	}

	// 2. OIDC login & callback return 404 when OIDC is disabled
	for _, path := range []string{"/api/v1/auth/oidc/login", "/api/v1/auth/oidc/callback"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "vibe-planet.example.com"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s when OIDC disabled: expected 404, got %d", path, rec.Code)
		}
	}

	// 3. Logout blocks cross-origin CSRF attempts
	for _, tc := range []struct {
		name   string
		origin string
		sfs    string
		ref    string
	}{
		{"evil_origin", "https://evil.example", "cross-site", ""},
		{"cross_site_fetch", "", "cross-site", ""},
		{"evil_referer", "", "", "https://evil.example/attack"},
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
		req.Host = "vibe-planet.example.com"
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		if tc.sfs != "" {
			req.Header.Set("Sec-Fetch-Site", tc.sfs)
		}
		if tc.ref != "" {
			req.Header.Set("Referer", tc.ref)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("POST /api/v1/auth/logout (%s): expected 403, got %d", tc.name, rec.Code)
		}
	}

	// 4. Logout succeeds for same-origin request
	okLogout := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	okLogout.Host = "vibe-planet.example.com"
	okLogout.Header.Set("Origin", "https://vibe-planet.example.com")
	okLogout.Header.Set("Sec-Fetch-Site", "same-origin")
	okRec := httptest.NewRecorder()
	h.ServeHTTP(okRec, okLogout)
	if okRec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/auth/logout same-origin: expected 200, got %d", okRec.Code)
	}
}

// @owasp OWASP-A02-01, ASVS-V03-01, ASVS-V03-03, ASVS-V03-04
func TestSecurityHeadersPresentOnMainAndAgentHandlers(t *testing.T) {
	srv := newTestServer(t)

	cases := []struct {
		name string
		h    http.Handler
		host string
		path string
	}{
		{"main_handler", srv.Handler(), "vibe-planet.example.com", "/healthz"},
		{"agent_handler", srv.AgentHandler(), "agent.vibe-planet.example.com", "/healthz"},
	}

	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		req.Host = tc.host
		rec := httptest.NewRecorder()
		tc.h.ServeHTTP(rec, req)

		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s missing X-Content-Type-Options: nosniff", tc.name)
		}
		if rec.Header().Get("X-Frame-Options") != "DENY" {
			t.Fatalf("%s missing X-Frame-Options: DENY", tc.name)
		}
		if rec.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Fatalf("%s missing Referrer-Policy: no-referrer", tc.name)
		}
		csp := rec.Header().Get("Content-Security-Policy")
		if !strings.Contains(csp, "default-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") {
			t.Fatalf("%s unexpected CSP: %q", tc.name, csp)
		}
		if rec.Header().Get("Strict-Transport-Security") == "" {
			t.Fatalf("%s missing HSTS header", tc.name)
		}
	}
}

// @owasp OWASP-A01-09, OWASP-A10-02, ASVS-V04-01, ASVS-V05-07, ASVS-V16-05
func TestSPAHandlerBlocksTraversalAndUnknownAPIPathsReturn404JSON(t *testing.T) {
	srv := newTestServer(t)
	webDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(webDir, "index.html"), []byte("<html>ok</html>"), 0o644); err != nil {
		t.Fatalf("write index.html: %v", err)
	}
	srv.cfg.WebDir = webDir
	spa := srv.spaHandler()

	// Unknown /api/* path must return 404 JSON rather than index.html
	apiReq := httptest.NewRequest(http.MethodGet, "/api/v2/does-not-exist", nil)
	apiRec := httptest.NewRecorder()
	spa.ServeHTTP(apiRec, apiReq)
	if apiRec.Code != http.StatusNotFound {
		t.Fatalf("unknown /api path: expected 404, got %d", apiRec.Code)
	}
	if !strings.Contains(apiRec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("unknown /api path: expected JSON response, got %q", apiRec.Header().Get("Content-Type"))
	}

	// Direct traversal passed to spaHandler must be blocked with 403
	travReq := httptest.NewRequest(http.MethodGet, "/../../etc/passwd", nil)
	travRec := httptest.NewRecorder()
	spa.ServeHTTP(travRec, travReq)
	if travRec.Code != http.StatusForbidden {
		t.Fatalf("spaHandler traversal: expected 403, got %d (body=%s)", travRec.Code, travRec.Body.String())
	}
}

// @owasp OWASP-A01-07, ASVS-V08-06
func TestMCPScopeEnforcement(t *testing.T) {
	srv := newTestServer(t)

	// 1. PAT without mcp:access is rejected with 403
	noMCP := auth.Principal{
		User:       store.User{ID: "u1", Username: "alice", Role: "member"},
		AuthMethod: "pat",
		Scopes:     []string{"workspace:read", "tasks:write"},
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/mcp", bytes.NewBufferString(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	req = req.WithContext(auth.WithPrincipal(req.Context(), noMCP))
	rec := httptest.NewRecorder()
	srv.handleMCP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("MCP without mcp:access: expected 403, got %d", rec.Code)
	}

	// 2. PAT with mcp:access but WITHOUT tasks:write can call initialize/tools/list,
	//    but is blocked from create_task and move_task with JSON-RPC error -32001.
	mcpOnly := auth.Principal{
		User:       store.User{ID: "u1", Username: "alice", Role: "member"},
		AuthMethod: "pat",
		Scopes:     []string{"mcp:access"},
	}
	initReq := httptest.NewRequest(http.MethodPost, "/api/v1/mcp", bytes.NewBufferString(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	initReq = initReq.WithContext(auth.WithPrincipal(initReq.Context(), mcpOnly))
	initRec := httptest.NewRecorder()
	srv.handleMCP(initRec, initReq)
	if initRec.Code != http.StatusOK {
		t.Fatalf("MCP initialize with mcp:access: expected 200, got %d", initRec.Code)
	}

	for _, tool := range []string{"create_task", "move_task"} {
		body := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"` + tool + `","arguments":{}}}`
		callReq := httptest.NewRequest(http.MethodPost, "/api/v1/mcp", bytes.NewBufferString(body))
		callReq = callReq.WithContext(auth.WithPrincipal(callReq.Context(), mcpOnly))
		callRec := httptest.NewRecorder()
		srv.handleMCP(callRec, callReq)
		if callRec.Code != http.StatusOK {
			t.Fatalf("MCP %s: expected 200 JSON-RPC envelope, got %d", tool, callRec.Code)
		}
		var rpcResp struct {
			Error *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(callRec.Body.Bytes(), &rpcResp); err != nil {
			t.Fatalf("decode MCP response: %v", err)
		}
		if rpcResp.Error == nil || rpcResp.Error.Code != -32001 {
			t.Fatalf("MCP %s without tasks:write: expected JSON-RPC error -32001, got %+v", tool, rpcResp.Error)
		}
	}
}

// @owasp OWASP-A01-05, OWASP-A01-06, OWASP-A09-01, ASVS-V05-08, ASVS-V08-02, ASVS-V08-03, ASVS-V16-04
func TestAuthedRouteTableInteractiveAndPATScopeEnforcement(t *testing.T) {
	srv := newTestServer(t)
	authed := srv.authedMux()

	doWithPrincipal := func(method, path string, p auth.Principal) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req = req.WithContext(auth.WithPrincipal(req.Context(), p))
		rec := httptest.NewRecorder()
		authed.ServeHTTP(rec, req)
		return rec
	}

	// 1. Interactive-only endpoints must reject even a full-scope admin PAT with 403
	fullAdminPAT := auth.Principal{
		User:       store.User{ID: "u-admin", Username: "admin", Role: "admin"},
		AuthMethod: "pat",
		Scopes:     []string{"workspace:read", "workspace:write", "tasks:write", "agents:manage", "mcp:access"},
	}
	interactiveOnlyRoutes := []struct {
		method string
		path   string
	}{
		{http.MethodPut, "/api/v1/auth/profile"},
		{http.MethodPost, "/api/v1/auth/password"},
		{http.MethodPost, "/api/v1/auth/passkeys/register/begin"},
		{http.MethodPost, "/api/v1/auth/passkeys/register/finish"},
		{http.MethodGet, "/api/v1/auth/passkeys"},
		{http.MethodDelete, "/api/v1/auth/passkeys/pk-1"},
		{http.MethodGet, "/api/v1/auth/sessions"},
		{http.MethodDelete, "/api/v1/auth/sessions/sess-1"},
		{http.MethodPost, "/api/v1/auth/sessions/revoke-all"},
		{http.MethodGet, "/api/v1/auth/pats"},
		{http.MethodPost, "/api/v1/auth/pats"},
		{http.MethodDelete, "/api/v1/auth/pats/pat-1"},
		{http.MethodGet, "/api/v1/audit-logs"},
		{http.MethodGet, "/api/v1/settings/server"},
		{http.MethodPut, "/api/v1/settings/server"},
		{http.MethodPost, "/api/v1/settings/server/reset"},
		{http.MethodPost, "/api/v1/settings/oidc/test"},
		{http.MethodPost, "/api/v1/settings/proxy/test"},
		{http.MethodPut, "/api/v1/settings/user"},
		{http.MethodPost, "/api/v1/notifications/read-all"},
		{http.MethodPost, "/api/v1/notifications/read-by-target"},
		{http.MethodPost, "/api/v1/notifications/n-1/read"},
		{http.MethodDelete, "/api/v1/notifications/n-1"},
		{http.MethodDelete, "/api/v1/notifications"},
		{http.MethodPut, "/api/v1/notifications/settings"},
		{http.MethodPost, "/api/v1/notifications/push/subscribe"},
		{http.MethodPost, "/api/v1/notifications/push/unsubscribe"},
		{http.MethodDelete, "/api/v1/notifications/push/subscriptions/sub-1"},
		{http.MethodPost, "/api/v1/notifications/test"},
		{http.MethodGet, "/api/v1/agents/ag-1/provider-login/ws"},
	}
	for _, tc := range interactiveOnlyRoutes {
		rec := doWithPrincipal(tc.method, tc.path, fullAdminPAT)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("interactive route %s %s with full admin PAT: expected 403, got %d", tc.method, tc.path, rec.Code)
		}
	}

	// 2. agents:manage routes reject PATs missing agents:manage
	noAgentsManagePAT := auth.Principal{
		User:       store.User{ID: "u1", Username: "alice", Role: "member"},
		AuthMethod: "pat",
		Scopes:     []string{"workspace:read", "workspace:write", "tasks:write", "mcp:access"},
	}
	agentsManageRoutes := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v1/agents/update-all"},
		{http.MethodPost, "/api/v1/agents/enrollment-tokens"},
		{http.MethodGet, "/api/v1/agents/enrollment-tokens"},
		{http.MethodGet, "/api/v1/agents/ag-1/certificates"},
		{http.MethodPost, "/api/v1/agents/ag-1/rotate"},
		{http.MethodPost, "/api/v1/agents/ag-1/update"},
		{http.MethodPost, "/api/v1/agents/ag-1/revoke"},
		{http.MethodDelete, "/api/v1/agents/ag-1"},
	}
	for _, tc := range agentsManageRoutes {
		rec := doWithPrincipal(tc.method, tc.path, noAgentsManagePAT)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("agents:manage route %s %s without scope: expected 403, got %d", tc.method, tc.path, rec.Code)
		}
	}

	// 3. workspace:write routes reject workspace:read-only PATs
	readOnlyPAT := auth.Principal{
		User:       store.User{ID: "u1", Username: "alice", Role: "member"},
		AuthMethod: "pat",
		Scopes:     []string{"workspace:read"},
	}
	workspaceWriteRoutes := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v1/projects"},
		{http.MethodPost, "/api/v1/projects/import"},
		{http.MethodPut, "/api/v1/projects/p-1"},
		{http.MethodDelete, "/api/v1/projects/p-1"},
		{http.MethodPost, "/api/v1/workspaces"},
		{http.MethodDelete, "/api/v1/workspaces/w-1"},
		{http.MethodPut, "/api/v1/workspaces/w-1/file"},
		{http.MethodPost, "/api/v1/workspaces/w-1/git/commit"},
		{http.MethodPost, "/api/v1/workspaces/w-1/git/commit-message"},
		{http.MethodGet, "/api/v1/workspaces/w-1/terminal/ws"},
		{http.MethodPost, "/api/v1/workspaces/w-1/comments"},
		{http.MethodPost, "/api/v1/workspaces/w-1/comments/send-to-agent"},
		{http.MethodPost, "/api/v1/sessions"},
		{http.MethodPost, "/api/v1/sessions/s-1/prompt"},
		{http.MethodPost, "/api/v1/sessions/s-1/stop"},
		{http.MethodPost, "/api/v1/sessions/s-1/permission"},
		{http.MethodPost, "/api/v1/agents/ag-1/git/apply"},
		{http.MethodPost, "/api/v1/agents/ag-1/git/commit-message"},
		{http.MethodPost, "/api/v1/agents/ag-1/git/revert"},
		{http.MethodGet, "/api/v1/agents/ag-1/terminal/ws"},
		{http.MethodDelete, "/api/v1/terminals/t-1"},
	}
	for _, tc := range workspaceWriteRoutes {
		rec := doWithPrincipal(tc.method, tc.path, readOnlyPAT)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("workspace:write route %s %s with read-only PAT: expected 403, got %d", tc.method, tc.path, rec.Code)
		}
	}

	// 4. workspace:read routes reject MCP-only PATs
	mcpOnlyPAT := auth.Principal{
		User:       store.User{ID: "u1", Username: "alice", Role: "member"},
		AuthMethod: "pat",
		Scopes:     []string{"mcp:access"},
	}
	workspaceReadRoutes := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/projects"},
		{http.MethodGet, "/api/v1/projects/discover"},
		{http.MethodGet, "/api/v1/projects/p-1"},
		{http.MethodGet, "/api/v1/workspaces"},
		{http.MethodGet, "/api/v1/workspaces/w-1"},
		{http.MethodGet, "/api/v1/workspaces/w-1/files"},
		{http.MethodGet, "/api/v1/workspaces/w-1/file"},
		{http.MethodGet, "/api/v1/workspaces/w-1/git/status"},
		{http.MethodGet, "/api/v1/workspaces/w-1/git/diff"},
		{http.MethodGet, "/api/v1/workspaces/w-1/comments"},
		{http.MethodGet, "/api/v1/sessions"},
		{http.MethodGet, "/api/v1/sessions/s-1"},
		{http.MethodGet, "/api/v1/sessions/s-1/events"},
		{http.MethodGet, "/api/v1/local-history"},
		{http.MethodGet, "/api/v1/terminals"},
		{http.MethodGet, "/api/v1/agents/ag-1/local-history/session"},
		{http.MethodGet, "/api/v1/agents/ag-1/models"},
		{http.MethodGet, "/api/v1/agents/ag-1/commands"},
		{http.MethodGet, "/api/v1/agents/ag-1/files"},
		{http.MethodGet, "/api/v1/agents/ag-1/file"},
		{http.MethodGet, "/api/v1/agents/ag-1/quota"},
		{http.MethodGet, "/api/v1/agents/ag-1/fs/list"},
		{http.MethodGet, "/api/v1/agents/ag-1/git/changes"},
		{http.MethodGet, "/api/v1/settings/user"},
		{http.MethodGet, "/api/v1/ws/events"},
	}
	for _, tc := range workspaceReadRoutes {
		rec := doWithPrincipal(tc.method, tc.path, mcpOnlyPAT)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("workspace:read route %s %s with mcp-only PAT: expected 403, got %d", tc.method, tc.path, rec.Code)
		}
	}

	// 5. tasks:write routes reject workspace:read-only PATs
	tasksWriteRoutes := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v1/tasks"},
		{http.MethodPut, "/api/v1/tasks/t-1"},
		{http.MethodDelete, "/api/v1/tasks/t-1"},
		{http.MethodPost, "/api/v1/tasks/t-1/move"},
		{http.MethodPost, "/api/v1/kanban/workspaces"},
		{http.MethodPut, "/api/v1/kanban/workspaces/kw-1"},
		{http.MethodDelete, "/api/v1/kanban/workspaces/kw-1"},
		{http.MethodPost, "/api/v1/kanban/workspaces/kw-1/schedules/s-1/toggle"},
		{http.MethodPost, "/api/v1/kanban/workspaces/kw-1/schedules/defaults"},
		{http.MethodPost, "/api/v1/kanban/github/sync"},
	}
	for _, tc := range tasksWriteRoutes {
		rec := doWithPrincipal(tc.method, tc.path, readOnlyPAT)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("tasks:write route %s %s with read-only PAT: expected 403, got %d", tc.method, tc.path, rec.Code)
		}
	}

	// 6. requireAllScopes on POST /api/v1/tasks/{id}/attempts requires BOTH tasks:write and workspace:write
	tasksOnlyPAT := auth.Principal{
		User:       store.User{ID: "u1", Username: "alice", Role: "member"},
		AuthMethod: "pat",
		Scopes:     []string{"tasks:write"},
	}
	wsWriteOnlyPAT := auth.Principal{
		User:       store.User{ID: "u1", Username: "alice", Role: "member"},
		AuthMethod: "pat",
		Scopes:     []string{"workspace:write"},
	}
	if rec := doWithPrincipal(http.MethodPost, "/api/v1/tasks/t-1/attempts", tasksOnlyPAT); rec.Code != http.StatusForbidden {
		t.Fatalf("POST /api/v1/tasks/t-1/attempts with tasks:write only: expected 403, got %d", rec.Code)
	}
	if rec := doWithPrincipal(http.MethodPost, "/api/v1/tasks/t-1/attempts", wsWriteOnlyPAT); rec.Code != http.StatusForbidden {
		t.Fatalf("POST /api/v1/tasks/t-1/attempts with workspace:write only: expected 403, got %d", rec.Code)
	}
	if rec := doWithPrincipal(http.MethodPost, "/api/v1/kanban/workspaces/kw-1/schedules/s-1/run", tasksOnlyPAT); rec.Code != http.StatusForbidden {
		t.Fatalf("POST /api/v1/kanban/workspaces/kw-1/schedules/s-1/run with tasks:write only: expected 403, got %d", rec.Code)
	}
	if rec := doWithPrincipal(http.MethodPost, "/api/v1/kanban/workspaces/kw-1/schedules/s-1/run", wsWriteOnlyPAT); rec.Code != http.StatusForbidden {
		t.Fatalf("POST /api/v1/kanban/workspaces/kw-1/schedules/s-1/run with workspace:write only: expected 403, got %d", rec.Code)
	}

	// 7. requireAnyScope on agents & tasks read endpoints
	for _, tc := range []struct {
		method string
		path   string
		denied auth.Principal
	}{
		{http.MethodGet, "/api/v1/agents", tasksOnlyPAT},
		{http.MethodGet, "/api/v1/agents/releases", tasksOnlyPAT},
		{http.MethodGet, "/api/v1/tasks", mcpOnlyPAT},
		{http.MethodGet, "/api/v1/tasks/t-1", mcpOnlyPAT},
		{http.MethodGet, "/api/v1/tasks/t-1/attempts", mcpOnlyPAT},
		{http.MethodGet, "/api/v1/kanban/workspaces", mcpOnlyPAT},
		{http.MethodGet, "/api/v1/kanban/workspaces/kw-1/schedule-runs", mcpOnlyPAT},
		{http.MethodPost, "/api/v1/kanban/cel/generate", mcpOnlyPAT},
	} {
		rec := doWithPrincipal(tc.method, tc.path, tc.denied)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("requireAnyScope %s %s with insufficient PAT: expected 403, got %d", tc.method, tc.path, rec.Code)
		}
	}

	// Positive check on requireAnyScope: GET /api/v1/agents/releases allows either workspace:read or agents:manage
	for _, scope := range []string{"workspace:read", "agents:manage"} {
		p := auth.Principal{
			User:       store.User{ID: "u1", Username: "alice", Role: "member"},
			AuthMethod: "pat",
			Scopes:     []string{scope},
		}
		if rec := doWithPrincipal(http.MethodGet, "/api/v1/agents/releases", p); rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/agents/releases with scope %q: expected 200, got %d", scope, rec.Code)
		}
	}
}

// @owasp OWASP-A01-04, ASVS-V08-04
func TestServerSettingsAdminRBACThroughRouter(t *testing.T) {
	srv := newTestServer(t)
	authed := srv.authedMux()

	memberSession := auth.Principal{
		User:       store.User{ID: "u-mem", Username: "bob", Role: "member"},
		AuthMethod: "session",
	}

	// Non-admin member cannot mutate, reset, or test OIDC discovery
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPut, "/api/v1/settings/server", `{"allow_registration":true}`},
		{http.MethodPost, "/api/v1/settings/server/reset", `{}`},
		{http.MethodPost, "/api/v1/settings/oidc/test", `{"issuer_url":"https://sso.example.com"}`},
		{http.MethodPost, "/api/v1/settings/proxy/test", `{"service":"web_push"}`},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req = req.WithContext(auth.WithPrincipal(req.Context(), memberSession))
		rec := httptest.NewRecorder()
		authed.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("member %s %s: expected 403, got %d", tc.method, tc.path, rec.Code)
		}
	}

	// Non-admin member GET /api/v1/settings/server returns can_edit=false with admin details redacted
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/settings/server", nil)
	getReq = getReq.WithContext(auth.WithPrincipal(getReq.Context(), memberSession))
	getRec := httptest.NewRecorder()
	authed.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("member GET /api/v1/settings/server: expected 200, got %d", getRec.Code)
	}
	var resp serverSettingsResponse
	if err := json.Unmarshal(getRec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode settings response: %v", err)
	}
	if resp.CanEdit {
		t.Fatalf("expected member can_edit=false")
	}
	if resp.OIDC.IssuerURL != "" || resp.OIDC.ClientID != "" || resp.CloudflareAccess.TeamDomain != "" || resp.CloudflareAccess.Audience != "" {
		t.Fatalf("expected admin-only OIDC/CF fields to be redacted for member, got %+v", resp)
	}
}
