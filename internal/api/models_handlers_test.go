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
func TestListAgentModelsTenantIsolationAndFallback(t *testing.T) {
	srv := newTestServer(t)
	fake := newFakeTenantResourceStore()
	srv.resources = fake

	alice := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "session",
	}

	// 1. Cross-tenant access to Bob's agent must be rejected with 404
	reqCross := httptest.NewRequest(http.MethodGet, "/api/v1/agents/agent-bob/models?provider=claude", nil)
	reqCross.SetPathValue("id", "agent-bob")
	reqCross = reqCross.WithContext(auth.WithPrincipal(reqCross.Context(), alice))
	recCross := httptest.NewRecorder()
	srv.handleListAgentModels(recCross, reqCross)
	if recCross.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-tenant agent models request, got %d (body=%s)", recCross.Code, recCross.Body.String())
	}

	// 2. Owner requesting models for an offline agent returns curated fallback presets cleanly
	for _, provider := range []string{"agy", "claude", "codex", "gemini", "copilot"} {
		t.Run("fallback_"+provider, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/agents/agent-alice/models?provider="+provider, nil)
			req.SetPathValue("id", "agent-alice")
			req = req.WithContext(auth.WithPrincipal(req.Context(), alice))
			rec := httptest.NewRecorder()
			srv.handleListAgentModels(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200 fallback for %s, got %d (body=%s)", provider, rec.Code, rec.Body.String())
			}
			var res hub.ListModelsResult
			if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if res.Provider != provider {
				t.Fatalf("expected provider=%q, got %q", provider, res.Provider)
			}
			if res.Source != "fallback" {
				t.Fatalf("expected source=fallback when agent is offline, got %q", res.Source)
			}
			if len(res.Models) == 0 {
				t.Fatalf("expected non-empty fallback models for %s", provider)
			}
		})
	}

	// 3. Shell provider returns empty models list
	reqShell := httptest.NewRequest(http.MethodGet, "/api/v1/agents/agent-alice/models?provider=shell", nil)
	reqShell.SetPathValue("id", "agent-alice")
	reqShell = reqShell.WithContext(auth.WithPrincipal(reqShell.Context(), alice))
	recShell := httptest.NewRecorder()
	srv.handleListAgentModels(recShell, reqShell)
	if recShell.Code != http.StatusOK {
		t.Fatalf("expected 200 for shell models, got %d", recShell.Code)
	}
	var shellRes hub.ListModelsResult
	if err := json.Unmarshal(recShell.Body.Bytes(), &shellRes); err != nil {
		t.Fatalf("decode shell response: %v", err)
	}
	if len(shellRes.Models) != 0 {
		t.Fatalf("expected 0 models for shell, got %+v", shellRes.Models)
	}
}

func TestResolveSessionModelUpdate(t *testing.T) {
	strPtr := func(s string) *string { return &s }

	tests := []struct {
		name      string
		existing  string
		requested *string
		want      string
		changed   bool
	}{
		{"omitted keeps existing", "gemini-4-neon-high", nil, "gemini-4-neon-high", false},
		{"explicit empty resets to default", "gemini-4-neon-high", strPtr(""), "", true},
		{"explicit whitespace resets to default", "opus", strPtr("   "), "", true},
		{"explicit new model switches", "opus", strPtr("sonnet"), "sonnet", true},
		{"same model no change", "gpt-6.3-astra", strPtr("gpt-6.3-astra"), "gpt-6.3-astra", false},
		{"from empty to model", "", strPtr("claude-fable-5-1[1m]"), "claude-fable-5-1[1m]", true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, changed := resolveSessionModelUpdate(tc.existing, tc.requested)
			if got != tc.want || changed != tc.changed {
				t.Fatalf("resolveSessionModelUpdate(%q, %v) = (%q, %v), want (%q, %v)", tc.existing, tc.requested, got, changed, tc.want, tc.changed)
			}
		})
	}
}

func TestResolveSessionEffortUpdate(t *testing.T) {
	strPtr := func(s string) *string { return &s }

	tests := []struct {
		name      string
		existing  string
		requested *string
		want      string
		changed   bool
	}{
		{"omitted keeps existing", "high", nil, "high", false},
		{"explicit empty resets to default", "high", strPtr(""), "", true},
		{"explicit new effort normalizes", "medium", strPtr("Extra"), "xhigh", true},
		{"same effort no change", "xhigh", strPtr("xhigh"), "xhigh", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, changed := resolveSessionEffortUpdate(tc.existing, tc.requested)
			if got != tc.want || changed != tc.changed {
				t.Fatalf("resolveSessionEffortUpdate(%q, %v) = (%q, %v), want (%q, %v)", tc.existing, tc.requested, got, changed, tc.want, tc.changed)
			}
		})
	}
}
