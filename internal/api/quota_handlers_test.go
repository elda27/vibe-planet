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
func TestGetAgentQuotaTenantIsolationAndStatus(t *testing.T) {
	srv := newTestServer(t)
	fake := newFakeTenantResourceStore()
	srv.resources = fake

	alice := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "session",
	}

	// 1. Cross-tenant access to Bob's agent must be rejected with 404
	reqCross := httptest.NewRequest(http.MethodGet, "/api/v1/agents/agent-bob/quota?provider=agy", nil)
	reqCross.SetPathValue("id", "agent-bob")
	reqCross = reqCross.WithContext(auth.WithPrincipal(reqCross.Context(), alice))
	recCross := httptest.NewRecorder()
	srv.handleGetAgentQuota(recCross, reqCross)
	if recCross.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-tenant agent quota request, got %d (body=%s)", recCross.Code, recCross.Body.String())
	}

	// 2. Owner requesting quota for supported providers on an offline agent returns clean offline state
	for _, tc := range []struct {
		query string
		want  string
	}{
		{"agy", "agy"},
		{"agy-acp", "agy"},
		{"codex", "codex"},
	} {
		t.Run("offline_"+tc.query, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/agents/agent-alice/quota?provider="+tc.query, nil)
			req.SetPathValue("id", "agent-alice")
			req = req.WithContext(auth.WithPrincipal(req.Context(), alice))
			rec := httptest.NewRecorder()
			srv.handleGetAgentQuota(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200 offline response for %s, got %d (body=%s)", tc.query, rec.Code, rec.Body.String())
			}
			var res hub.ProviderQuotaResult
			if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if res.Provider != tc.want || !res.Supported || res.Available || res.Source != "offline" {
				t.Fatalf("unexpected offline response: %+v", res)
			}
		})
	}

	// 3. Unsupported providers return clean unsupported state
	reqUnsupported := httptest.NewRequest(http.MethodGet, "/api/v1/agents/agent-alice/quota?provider=claude", nil)
	reqUnsupported.SetPathValue("id", "agent-alice")
	reqUnsupported = reqUnsupported.WithContext(auth.WithPrincipal(reqUnsupported.Context(), alice))
	recUnsupported := httptest.NewRecorder()
	srv.handleGetAgentQuota(recUnsupported, reqUnsupported)
	if recUnsupported.Code != http.StatusOK {
		t.Fatalf("expected 200 for unsupported provider, got %d", recUnsupported.Code)
	}
	var unsupportedRes hub.ProviderQuotaResult
	if err := json.Unmarshal(recUnsupported.Body.Bytes(), &unsupportedRes); err != nil {
		t.Fatalf("decode unsupported response: %v", err)
	}
	if unsupportedRes.Supported || unsupportedRes.Available || unsupportedRes.Source != "unsupported" {
		t.Fatalf("unexpected unsupported response: %+v", unsupportedRes)
	}
}
