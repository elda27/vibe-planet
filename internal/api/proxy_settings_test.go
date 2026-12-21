package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/config"
	vpcrypto "github.com/elda27/vibe-planet/internal/crypto"
	"github.com/elda27/vibe-planet/internal/store"
)

func startAPITestCONNECTProxy(t *testing.T, wantUser, wantPass, targetAddr string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte(wantUser+":"+wantPass))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != wantAuth {
			w.Header().Set("Proxy-Authenticate", `Basic realm="corp-proxy"`)
			http.Error(w, "Proxy Authentication Required", http.StatusProxyAuthRequired)
			return
		}
		if r.Method != http.MethodConnect {
			http.Error(w, "CONNECT required", http.StatusMethodNotAllowed)
			return
		}
		hits.Add(1)
		backend, err := net.DialTimeout("tcp", targetAddr, 3*time.Second)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		hj, ok := w.(http.Hijacker)
		if !ok {
			backend.Close()
			http.Error(w, "no hijack", http.StatusInternalServerError)
			return
		}
		clientConn, bufRW, err := hj.Hijack()
		if err != nil {
			backend.Close()
			return
		}
		_, _ = clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
		go func() {
			defer backend.Close()
			defer clientConn.Close()
			if bufRW.Reader.Buffered() > 0 {
				_, _ = io.CopyN(backend, bufRW.Reader, int64(bufRW.Reader.Buffered()))
			}
			_, _ = io.Copy(backend, clientConn)
		}()
		go func() {
			defer backend.Close()
			defer clientConn.Close()
			_, _ = io.Copy(clientConn, backend)
		}()
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

// @owasp OWASP-A01-21, OWASP-A02-07, ASVS-V13-09, ASVS-V13-10
func TestOutboundProxySettingsCRUDMaskingSecretRetentionAndConnectivityTest(t *testing.T) {
	cfg := config.ServerConfig{
		BaseURL:           "https://vibe-planet.example",
		TrustDomain:       "vibe-planet.example",
		AllowRegistration: false,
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
	srv.proxyTestTLSConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // local httptest cert

	// Local TLS target simulating external push / GitHub service
	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer backend.Close()
	backendAddr := strings.TrimPrefix(backend.URL, "https://")
	proxySrv, proxyHits := startAPITestCONNECTProxy(t, "svc-proxy", "UltraSecretProxyPass#9", backendAddr)

	admin := auth.Principal{User: store.User{ID: "u-admin", Username: "admin", Role: "admin"}, AuthMethod: "session"}
	member := auth.Principal{User: store.User{ID: "u-mem", Username: "bob", Role: "member"}, AuthMethod: "session"}
	adminPAT := auth.Principal{User: store.User{ID: "u-admin", Username: "admin", Role: "admin"}, AuthMethod: "pat", Scopes: []string{"workspace:read", "workspace:write", "agents:manage"}}

	// 1. Admin saves global + per-service proxy settings with Basic auth passwords
	put1Payload, _ := json.Marshal(map[string]any{
		"outbound_proxy": map[string]any{
			"mode":        "custom",
			"https_proxy": proxySrv.URL,
			"no_proxy":    []string{"10.0.0.0/8", ".corp.local"},
			"username":    "svc-proxy",
			"password":    "UltraSecretProxyPass#9",
			"web_push": map[string]any{
				"mode":      "custom",
				"proxy_url": proxySrv.URL,
				"username":  "svc-proxy",
				"password":  "UltraSecretProxyPass#9",
			},
			"github":    map[string]any{"mode": "inherit"},
			"oidc":      map[string]any{"mode": "direct"},
			"cf_access": map[string]any{"mode": "env"},
		},
	})
	req1 := httptest.NewRequest(http.MethodPut, "/api/v1/settings/server", bytes.NewReader(put1Payload))
	req1 = req1.WithContext(auth.WithPrincipal(req1.Context(), admin))
	rec1 := httptest.NewRecorder()
	srv.handleUpdateServerSettings(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("PUT outbound_proxy: expected 200, got %d: %s", rec1.Code, rec1.Body.String())
	}
	if strings.Contains(rec1.Body.String(), "UltraSecretProxyPass#9") {
		t.Fatalf("PUT response leaked raw proxy password: %s", rec1.Body.String())
	}
	var resp1 serverSettingsResponse
	if err := json.Unmarshal(rec1.Body.Bytes(), &resp1); err != nil {
		t.Fatalf("decode resp1: %v", err)
	}
	if resp1.OutboundProxy.Mode != "custom" || !resp1.OutboundProxy.PasswordSet || !resp1.OutboundProxy.WebPush.PasswordSet {
		t.Fatalf("unexpected outbound_proxy response: %+v", resp1.OutboundProxy)
	}
	if resp1.OutboundProxy.OIDC.Mode != "direct" || resp1.OutboundProxy.CFAccess.Mode != "env" {
		t.Fatalf("unexpected per-service modes: %+v", resp1.OutboundProxy)
	}

	// 2. Non-admin member GET /api/v1/settings/server must redact proxy URLs, usernames, no_proxy, and password_set
	memReq := httptest.NewRequest(http.MethodGet, "/api/v1/settings/server", nil)
	memReq = memReq.WithContext(auth.WithPrincipal(memReq.Context(), member))
	memRec := httptest.NewRecorder()
	srv.handleGetServerSettings(memRec, memReq)
	if memRec.Code != http.StatusOK {
		t.Fatalf("member GET settings: expected 200, got %d", memRec.Code)
	}
	if strings.Contains(memRec.Body.String(), "svc-proxy") || strings.Contains(memRec.Body.String(), "UltraSecretProxyPass#9") || strings.Contains(memRec.Body.String(), proxySrv.URL) {
		t.Fatalf("member GET response leaked admin proxy details: %s", memRec.Body.String())
	}
	var memResp serverSettingsResponse
	_ = json.Unmarshal(memRec.Body.Bytes(), &memResp)
	if memResp.OutboundProxy.HTTPProxy != "" || memResp.OutboundProxy.HTTPSProxy != "" || memResp.OutboundProxy.Username != "" || memResp.OutboundProxy.PasswordSet || len(memResp.OutboundProxy.NoProxy) > 0 {
		t.Fatalf("expected member outbound_proxy sensitive fields redacted, got %+v", memResp.OutboundProxy)
	}

	// 3. Partial update omitting password retains saved password; updating unrelated setting retains entire proxy config
	put2Payload, _ := json.Marshal(map[string]any{
		"outbound_proxy": map[string]any{
			"mode":        "custom",
			"https_proxy": proxySrv.URL,
			"no_proxy":    []string{"10.0.0.0/8", ".corp.local", "172.16.0.0/12"},
			"username":    "svc-proxy",
			"web_push": map[string]any{
				"mode":           "custom",
				"proxy_url":      proxySrv.URL,
				"username":       "svc-proxy",
				"clear_password": true,
			},
			"github":    map[string]any{"mode": "inherit"},
			"oidc":      map[string]any{"mode": "direct"},
			"cf_access": map[string]any{"mode": "env"},
		},
	})
	req2 := httptest.NewRequest(http.MethodPut, "/api/v1/settings/server", bytes.NewReader(put2Payload))
	req2 = req2.WithContext(auth.WithPrincipal(req2.Context(), admin))
	rec2 := httptest.NewRecorder()
	srv.handleUpdateServerSettings(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("PUT 2 failed (%d): %s", rec2.Code, rec2.Body.String())
	}
	rs, _ := authSvc.RuntimeSettings()
	if rs.OutboundProxy.Password != "UltraSecretProxyPass#9" {
		t.Fatalf("expected global proxy password retained when omitted, got %q", rs.OutboundProxy.Password)
	}
	if rs.OutboundProxy.WebPush.Password != "" {
		t.Fatalf("expected web_push password cleared when clear_password=true, got %q", rs.OutboundProxy.WebPush.Password)
	}

	// 4. Member & admin PAT are rejected on POST /api/v1/settings/proxy/test with 403
	for _, p := range []auth.Principal{member, adminPAT} {
		tReq := httptest.NewRequest(http.MethodPost, "/api/v1/settings/proxy/test", bytes.NewBufferString(`{"service":"github"}`))
		tReq = tReq.WithContext(auth.WithPrincipal(tReq.Context(), p))
		tRec := httptest.NewRecorder()
		srv.handleTestProxy(tRec, tReq)
		if tRec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for %s/%s on proxy test, got %d", p.User.Role, p.AuthMethod, tRec.Code)
		}
	}

	// 5. Admin tests connectivity using saved global proxy password (draft omits password -> inherits saved password!)
	testOKBody, _ := json.Marshal(map[string]any{
		"service":    "github",
		"target_url": "https://api.github.com",
		"outbound_proxy": map[string]any{
			"mode":        "custom",
			"https_proxy": proxySrv.URL,
			"username":    "svc-proxy",
			"github":      map[string]any{"mode": "inherit"},
		},
	})
	tReqOK := httptest.NewRequest(http.MethodPost, "/api/v1/settings/proxy/test", bytes.NewReader(testOKBody))
	tReqOK = tReqOK.WithContext(auth.WithPrincipal(tReqOK.Context(), admin))
	tRecOK := httptest.NewRecorder()
	srv.handleTestProxy(tRecOK, tReqOK)
	if tRecOK.Code != http.StatusOK {
		t.Fatalf("proxy test expected 200, got %d: %s", tRecOK.Code, tRecOK.Body.String())
	}
	if strings.Contains(tRecOK.Body.String(), "UltraSecretProxyPass#9") {
		t.Fatalf("proxy test response leaked password: %s", tRecOK.Body.String())
	}
	var testOKRes struct {
		OK         bool   `json:"ok"`
		Route      string `json:"route"`
		ProxyURL   string `json:"proxy_url"`
		StatusCode int    `json:"status_code"`
	}
	if err := json.Unmarshal(tRecOK.Body.Bytes(), &testOKRes); err != nil {
		t.Fatalf("decode testOKRes: %v", err)
	}
	if !testOKRes.OK || testOKRes.Route != "proxy" || testOKRes.StatusCode != 200 {
		t.Fatalf("unexpected proxy test success payload: %+v", testOKRes)
	}
	if proxyHits.Load() != 1 {
		t.Fatalf("expected 1 CONNECT hit on proxy, got %d", proxyHits.Load())
	}

	// 6. Wrong proxy password reports proxy_auth_required=true and NEVER leaks wrong password
	testBadPass, _ := json.Marshal(map[string]any{
		"service":    "web_push",
		"target_url": "https://fcm.googleapis.com",
		"outbound_proxy": map[string]any{
			"mode": "direct",
			"web_push": map[string]any{
				"mode":      "custom",
				"proxy_url": proxySrv.URL,
				"username":  "svc-proxy",
				"password":  "WrongPassMustNotLeak777",
			},
		},
	})
	tReqBad := httptest.NewRequest(http.MethodPost, "/api/v1/settings/proxy/test", bytes.NewReader(testBadPass))
	tReqBad = tReqBad.WithContext(auth.WithPrincipal(tReqBad.Context(), admin))
	tRecBad := httptest.NewRecorder()
	srv.handleTestProxy(tRecBad, tReqBad)
	if tRecBad.Code != http.StatusOK {
		t.Fatalf("expected 200 diagnostic response on 407 auth failure, got %d: %s", tRecBad.Code, tRecBad.Body.String())
	}
	if strings.Contains(tRecBad.Body.String(), "WrongPassMustNotLeak777") {
		t.Fatalf("proxy test error leaked password: %s", tRecBad.Body.String())
	}
	var badRes struct {
		OK                bool   `json:"ok"`
		ProxyAuthRequired bool   `json:"proxy_auth_required"`
		Error             string `json:"error"`
	}
	_ = json.Unmarshal(tRecBad.Body.Bytes(), &badRes)
	if badRes.OK || !badRes.ProxyAuthRequired {
		t.Fatalf("expected ok=false and proxy_auth_required=true, got %+v", badRes)
	}

	// 7. SSRF targets and metadata proxy URLs are rejected with 400 BEFORE touching proxy
	hitsBeforeSSRF := proxyHits.Load()
	for _, tc := range []string{
		`{"service":"web_push","target_url":"https://169.254.169.254/latest/meta-data/"}`,
		`{"service":"web_push","target_url":"https://vibe-planet/api/v1/auth/me"}`,
		`{"service":"github","target_url":"https://10.0.0.10/repos"}`,
		`{"service":"github","target_url":"https://api.github.com","outbound_proxy":{"mode":"custom","https_proxy":"http://169.254.169.254:80"}}`,
	} {
		sReq := httptest.NewRequest(http.MethodPost, "/api/v1/settings/proxy/test", strings.NewReader(tc))
		sReq = sReq.WithContext(auth.WithPrincipal(sReq.Context(), admin))
		sRec := httptest.NewRecorder()
		srv.handleTestProxy(sRec, sReq)
		if sRec.Code != http.StatusBadRequest {
			t.Errorf("SSRF payload %s: expected 400, got %d: %s", tc, sRec.Code, sRec.Body.String())
		}
	}
	if proxyHits.Load() != hitsBeforeSSRF {
		t.Fatalf("SSRF test targets must never reach proxy (hits changed %d -> %d)", hitsBeforeSSRF, proxyHits.Load())
	}
}
