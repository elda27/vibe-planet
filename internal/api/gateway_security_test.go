package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/store"
)

// @owasp OWASP-A01-13, ASVS-V04-06
func TestBrowserWebSocketsRejectCrossOriginRequests(t *testing.T) {
	srv := newTestServer(t)
	user := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "session",
		SessionID:  "sess-1",
	}

	endpoints := []struct {
		name    string
		path    string
		handler http.HandlerFunc
		pathVal map[string]string
	}{
		{
			name:    "ws events",
			path:    "/api/v1/ws/events",
			handler: srv.handleUserEventsWS,
		},
		{
			name:    "workspace terminal ws",
			path:    "/api/v1/workspaces/ws-1/terminal/ws",
			handler: srv.handleWorkspaceTerminalWS,
			pathVal: map[string]string{"id": "ws-1"},
		},
		{
			name:    "agent terminal ws",
			path:    "/api/v1/agents/ag-1/terminal/ws",
			handler: srv.handleAgentTerminalWS,
			pathVal: map[string]string{"id": "ag-1"},
		},
		{
			name:    "provider login ws",
			path:    "/api/v1/agents/ag-1/provider-login/ws?provider=claude",
			handler: srv.handleAgentProviderLoginWS,
			pathVal: map[string]string{"id": "ag-1"},
		},
	}

	attackVectors := []struct {
		name         string
		origin       string
		secFetchSite string
	}{
		{"evil origin", "https://evil.example", ""},
		{"scheme downgrade origin", "http://vibe-planet.example.com", ""},
		{"cross-site sec-fetch-site without origin", "", "cross-site"},
		{"subdomain spoofing origin", "https://vibe-planet.example.com.evil.com", ""},
	}

	for _, ep := range endpoints {
		for _, vec := range attackVectors {
			t.Run(ep.name+"/"+vec.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodGet, ep.path, nil)
				req.Host = "vibe-planet.example.com"
				req.Header.Set("Connection", "Upgrade")
				req.Header.Set("Upgrade", "websocket")
				if vec.origin != "" {
					req.Header.Set("Origin", vec.origin)
				}
				if vec.secFetchSite != "" {
					req.Header.Set("Sec-Fetch-Site", vec.secFetchSite)
				}
				for k, v := range ep.pathVal {
					req.SetPathValue(k, v)
				}
				req = req.WithContext(auth.WithPrincipal(req.Context(), user))
				rec := httptest.NewRecorder()
				ep.handler(rec, req)
				if rec.Code != http.StatusForbidden {
					t.Fatalf("expected 403 Forbidden for %s (%s), got %d body=%s", ep.name, vec.name, rec.Code, rec.Body.String())
				}
			})
		}
	}
}

// @owasp OWASP-A01-14, ASVS-V03-06, ASVS-V03-09
func TestPostAuthRedirectSanitizationAndStrictNoWildcardCORS(t *testing.T) {
	t.Run("no CORS wildcard or reflected Origin headers", func(t *testing.T) {
		srv := newTestServer(t)
		h := srv.Handler()

		for _, method := range []string{http.MethodGet, http.MethodOptions, http.MethodPost} {
			req := httptest.NewRequest(method, "/api/v1/auth/config", nil)
			req.Host = "vibe-planet.example.com"
			req.Header.Set("Origin", "https://evil.example")
			req.Header.Set("Access-Control-Request-Method", "POST")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			for _, forbidden := range []string{
				"Access-Control-Allow-Origin",
				"Access-Control-Allow-Credentials",
				"Access-Control-Allow-Methods",
			} {
				if v := rec.Header().Get(forbidden); v != "" {
					t.Fatalf("%s /api/v1/auth/config must not set %s, got %q", method, forbidden, v)
				}
			}
		}
	})

	t.Run("post-auth redirect rejects external and protocol-relative targets", func(t *testing.T) {
		safeCases := []struct {
			in   string
			want string
		}{
			{"", "/"},
			{"/", "/"},
			{"/#kanban", "/#kanban"},
			{"/settings?tab=security", "/settings?tab=security"},
		}
		for _, tc := range safeCases {
			if got := auth.SanitizePostAuthRedirect(tc.in); got != tc.want {
				t.Errorf("SanitizePostAuthRedirect(%q) = %q, want %q", tc.in, got, tc.want)
			}
		}

		evilTargets := []string{
			"https://evil.example",
			"http://evil.example/phish",
			"//evil.example",
			"//evil.example/path",
			`/\evil.example`,
			"///evil.example",
			"javascript:alert(1)",
			"data:text/html,<script>alert(1)</script>",
			"evil.example/path",
			"/ok\r\nSet-Cookie: evil=1",
			"/ok\nLocation: https://evil.example",
		}
		for _, evil := range evilTargets {
			got := auth.SanitizePostAuthRedirect(evil)
			if got != "/" {
				t.Errorf("SanitizePostAuthRedirect(%q) = %q, want fallback \"/\"", evil, got)
			}
		}
	})
}

// @owasp ASVS-V14-02
func TestSensitiveAPIsSetCacheControlNoStore(t *testing.T) {
	srv := newTestServer(t)
	h := srv.Handler()

	paths := []string{
		"/api/v1/auth/config",
		"/api/v1/auth/me",
		"/api/v1/auth/pats",
		"/api/v1/settings/server",
		"/api/v1/audit-logs",
	}
	for _, path := range paths {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "vibe-planet.example.com"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		cc := strings.ToLower(rec.Header().Get("Cache-Control"))
		if !strings.Contains(cc, "no-store") {
			t.Errorf("GET %s (status %d): expected Cache-Control to include no-store, got %q", path, rec.Code, rec.Header().Get("Cache-Control"))
		}
		if pragma := strings.ToLower(rec.Header().Get("Pragma")); pragma != "no-cache" {
			t.Errorf("GET %s (status %d): expected Pragma: no-cache, got %q", path, rec.Code, pragma)
		}
	}
}
