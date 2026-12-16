package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/config"
	vpcrypto "github.com/elda27/vibe-planet/internal/crypto"
	"github.com/elda27/vibe-planet/internal/store"
)

// @owasp OWASP-A01-04, OWASP-A02-06, ASVS-V08-04, ASVS-V13-04
func TestSettingsHandlersRBACAndSecretRetention(t *testing.T) {
	// Mock OIDC discovery server
	var issuerURL string
	oidcMux := http.NewServeMux()
	oidcMux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                 issuerURL,
			"authorization_endpoint": issuerURL + "/auth",
			"token_endpoint":         issuerURL + "/token",
			"jwks_uri":               issuerURL + "/jwks",
		})
	})
	ts := httptest.NewServer(oidcMux)
	defer ts.Close()
	issuerURL = ts.URL

	cfg := config.ServerConfig{
		BaseURL:           "https://vibe-planet.example",
		TrustDomain:       "vibe-planet.example",
		AllowRegistration: true,
		AllowInsecureOIDC: true,
		SessionTTLHours:   168,
		AgentCertTTLDays:  14,
	}
	ca, err := vpcrypto.GenerateCA(cfg.TrustDomain)
	if err != nil {
		t.Fatalf("GenerateCA: %v", err)
	}
	authSvc, err := auth.NewService(context.Background(), cfg, nil)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	srv := NewServer(cfg, nil, authSvc, ca, nil)

	// 1. Non-admin gets read-only redacted view and 403 on PUT
	memberPrincipal := auth.Principal{User: store.User{ID: "u-member", Username: "bob", Role: "member"}}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/settings/server", nil)
	req = req.WithContext(auth.WithPrincipal(req.Context(), memberPrincipal))
	rec := httptest.NewRecorder()
	srv.handleGetServerSettings(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for member GET, got %d", rec.Code)
	}
	var memberResp serverSettingsResponse
	if err := json.NewDecoder(rec.Body).Decode(&memberResp); err != nil {
		t.Fatalf("decode member response: %v", err)
	}
	if memberResp.CanEdit {
		t.Fatal("expected can_edit=false for non-admin")
	}

	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/settings/server", bytes.NewBufferString(`{"allow_registration":false}`))
	putReq = putReq.WithContext(auth.WithPrincipal(putReq.Context(), memberPrincipal))
	putRec := httptest.NewRecorder()
	srv.handleUpdateServerSettings(putRec, putReq)
	if putRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for member PUT, got %d", putRec.Code)
	}

	// 2. Admin can test OIDC discovery
	adminPrincipal := auth.Principal{User: store.User{ID: "u-admin", Username: "admin", Role: "admin"}}
	testBody, _ := json.Marshal(map[string]string{"issuer_url": issuerURL})
	testReq := httptest.NewRequest(http.MethodPost, "/api/v1/settings/oidc/test", bytes.NewReader(testBody))
	testReq = testReq.WithContext(auth.WithPrincipal(testReq.Context(), adminPrincipal))
	testRec := httptest.NewRecorder()
	srv.handleTestOIDC(testRec, testReq)
	if testRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for OIDC test, got %d: %s", testRec.Code, testRec.Body.String())
	}

	// 3. Admin updates OIDC with secret, then updates display_name without resending secret -> secret retained
	update1, _ := json.Marshal(map[string]any{
		"allow_registration": false,
		"session_ttl_hours":  48,
		"agent_cert_ttl_days": 7,
		"oidc": map[string]any{
			"enabled":       true,
			"display_name":  "Keycloak",
			"issuer_url":    issuerURL,
			"client_id":     "vp-client",
			"client_secret": "super-secret-value",
			"auto_create":   true,
		},
	})
	req1 := httptest.NewRequest(http.MethodPut, "/api/v1/settings/server", bytes.NewReader(update1))
	req1 = req1.WithContext(auth.WithPrincipal(req1.Context(), adminPrincipal))
	rec1 := httptest.NewRecorder()
	srv.handleUpdateServerSettings(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("expected 200 on admin PUT, got %d: %s", rec1.Code, rec1.Body.String())
	}
	var resp1 serverSettingsResponse
	_ = json.NewDecoder(rec1.Body).Decode(&resp1)
	if !resp1.OIDC.Enabled || !resp1.OIDC.ClientSecretSet || resp1.AllowRegistration {
		t.Fatalf("unexpected settings after update1: %+v", resp1)
	}

	update2, _ := json.Marshal(map[string]any{
		"oidc": map[string]any{
			"enabled":      true,
			"display_name": "Keycloak Prod",
			"issuer_url":   issuerURL,
			"client_id":    "vp-client",
			"auto_create":  false,
		},
	})
	req2 := httptest.NewRequest(http.MethodPut, "/api/v1/settings/server", bytes.NewReader(update2))
	req2 = req2.WithContext(auth.WithPrincipal(req2.Context(), adminPrincipal))
	rec2 := httptest.NewRecorder()
	srv.handleUpdateServerSettings(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 on admin PUT 2, got %d: %s", rec2.Code, rec2.Body.String())
	}
	rs, _ := authSvc.RuntimeSettings()
	if rs.OIDC.ClientSecret != "super-secret-value" {
		t.Fatalf("expected existing client_secret to be preserved when omitted, got %q", rs.OIDC.ClientSecret)
	}
	if rs.OIDC.DisplayName != "Keycloak Prod" || rs.OIDC.AutoCreate {
		t.Fatalf("unexpected updated OIDC config: %+v", rs.OIDC)
	}
}
