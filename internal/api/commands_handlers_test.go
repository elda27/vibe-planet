package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/store"
)

// @owasp OWASP-A01-02, ASVS-V08-05
func TestListAgentCommandsTenantIsolationAndFallback(t *testing.T) {
	srv := newTestServer(t)
	fake := newFakeTenantResourceStore()
	srv.resources = fake

	alice := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "session",
	}

	// 1. Cross-tenant access to Bob's agent must be rejected with 404
	reqCross := httptest.NewRequest(http.MethodGet, "/api/v1/agents/agent-bob/commands?provider=claude", nil)
	reqCross.SetPathValue("id", "agent-bob")
	reqCross = reqCross.WithContext(auth.WithPrincipal(reqCross.Context(), alice))
	recCross := httptest.NewRecorder()
	srv.handleListAgentCommands(recCross, reqCross)
	if recCross.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-tenant agent commands request, got %d (body=%s)", recCross.Code, recCross.Body.String())
	}

	// 2. Owner requesting commands for an offline agent gets curated fallback commands per harness
	for _, tc := range []struct {
		provider     string
		wantTrigger  string
		wantCmdName  string
		wantHasDol   bool
	}{
		{"agy", "/", "compact", false},
		{"claude", "/", "code-review", false},
		{"codex", "/", "review", true},
		{"opencode", "/", "compact", false},
		{"copilot", "/", "explain", false},
		{"gemini", "/", "compress", false},
	} {
		t.Run("fallback_"+tc.provider, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/agents/agent-alice/commands?provider="+tc.provider, nil)
			req.SetPathValue("id", "agent-alice")
			req = req.WithContext(auth.WithPrincipal(req.Context(), alice))
			rec := httptest.NewRecorder()
			srv.handleListAgentCommands(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200 fallback for %s, got %d (body=%s)", tc.provider, rec.Code, rec.Body.String())
			}
			var res hub.ListCommandsResult
			if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if res.Provider != tc.provider {
				t.Fatalf("expected provider=%q, got %q", tc.provider, res.Provider)
			}
			if res.Source != "fallback" {
				t.Fatalf("expected source=fallback, got %q", res.Source)
			}
			found := false
			for _, cmd := range res.Commands {
				if cmd.Trigger == tc.wantTrigger && cmd.Name == tc.wantCmdName {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("expected %s%s in fallback commands for %s, got %+v", tc.wantTrigger, tc.wantCmdName, tc.provider, res.Commands)
			}
			hasDollar := false
			for _, tr := range res.Triggers {
				if tr == "$" {
					hasDollar = true
				}
			}
			if hasDollar != tc.wantHasDol {
				t.Fatalf("provider %s triggers=%v, want $=%v", tc.provider, res.Triggers, tc.wantHasDol)
			}
		})
	}

	// 3. Shell provider returns empty triggers & commands
	reqShell := httptest.NewRequest(http.MethodGet, "/api/v1/agents/agent-alice/commands?provider=shell", nil)
	reqShell.SetPathValue("id", "agent-alice")
	reqShell = reqShell.WithContext(auth.WithPrincipal(reqShell.Context(), alice))
	recShell := httptest.NewRecorder()
	srv.handleListAgentCommands(recShell, reqShell)
	if recShell.Code != http.StatusOK {
		t.Fatalf("expected 200 for shell commands, got %d", recShell.Code)
	}
	var shellRes hub.ListCommandsResult
	if err := json.Unmarshal(recShell.Body.Bytes(), &shellRes); err != nil {
		t.Fatalf("decode shell response: %v", err)
	}
	if len(shellRes.Commands) != 0 || len(shellRes.Triggers) != 0 {
		t.Fatalf("expected empty shell commands/triggers, got %+v", shellRes)
	}
}

// @owasp OWASP-A01-02, ASVS-V08-05
func TestSearchAgentFilesTenantIsolation(t *testing.T) {
	srv := newTestServer(t)
	fake := newFakeTenantResourceStore()
	srv.resources = fake

	alice := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "session",
	}

	reqCross := httptest.NewRequest(http.MethodGet, "/api/v1/agents/agent-bob/files?q=README", nil)
	reqCross.SetPathValue("id", "agent-bob")
	reqCross = reqCross.WithContext(auth.WithPrincipal(reqCross.Context(), alice))
	recCross := httptest.NewRecorder()
	srv.handleSearchAgentFiles(recCross, reqCross)
	if recCross.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-tenant agent files search, got %d (body=%s)", recCross.Code, recCross.Body.String())
	}

	// Owner with offline agent gets 502 (ErrAgentOffline)
	reqOffline := httptest.NewRequest(http.MethodGet, "/api/v1/agents/agent-alice/files?q=README", nil)
	reqOffline.SetPathValue("id", "agent-alice")
	reqOffline = reqOffline.WithContext(auth.WithPrincipal(reqOffline.Context(), alice))
	recOffline := httptest.NewRecorder()
	srv.handleSearchAgentFiles(recOffline, reqOffline)
	if recOffline.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 for offline agent files search, got %d (body=%s)", recOffline.Code, recOffline.Body.String())
	}
}

// @owasp OWASP-A01-02, ASVS-V08-05
func TestReadAgentFileTenantIsolationAndValidation(t *testing.T) {
	srv := newTestServer(t)
	fake := newFakeTenantResourceStore()
	srv.resources = fake

	alice := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "session",
	}

	// 1. Cross-tenant access to Bob's agent must be rejected with 404
	reqCross := httptest.NewRequest(http.MethodGet, "/api/v1/agents/agent-bob/file?work_dir=/repo&path=README.md", nil)
	reqCross.SetPathValue("id", "agent-bob")
	reqCross = reqCross.WithContext(auth.WithPrincipal(reqCross.Context(), alice))
	recCross := httptest.NewRecorder()
	srv.handleReadAgentFile(recCross, reqCross)
	if recCross.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-tenant agent file read, got %d (body=%s)", recCross.Code, recCross.Body.String())
	}

	// 2. Missing work_dir or path query parameters must be rejected with 400
	for _, tc := range []struct {
		name  string
		query string
	}{
		{"missing_work_dir", "path=README.md"},
		{"missing_path", "work_dir=/repo"},
		{"missing_both", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/agents/agent-alice/file?"+tc.query, nil)
			req.SetPathValue("id", "agent-alice")
			req = req.WithContext(auth.WithPrincipal(req.Context(), alice))
			rec := httptest.NewRecorder()
			srv.handleReadAgentFile(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected 400 for %s, got %d (body=%s)", tc.name, rec.Code, rec.Body.String())
			}
		})
	}

	// 3. Owner with offline agent gets 502 (ErrAgentOffline)
	reqOffline := httptest.NewRequest(http.MethodGet, "/api/v1/agents/agent-alice/file?work_dir=/repo&path=README.md", nil)
	reqOffline.SetPathValue("id", "agent-alice")
	reqOffline = reqOffline.WithContext(auth.WithPrincipal(reqOffline.Context(), alice))
	recOffline := httptest.NewRecorder()
	srv.handleReadAgentFile(recOffline, reqOffline)
	if recOffline.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 for offline agent file read, got %d (body=%s)", recOffline.Code, recOffline.Body.String())
	}
}
