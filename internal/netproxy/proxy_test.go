package netproxy

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elda27/vibe-planet/internal/config"
)

func TestMatchNoProxyEnterprisePatterns(t *testing.T) {
	patterns := []string{
		"localhost",
		"127.0.0.1",
		"10.0.0.0/8",
		"172.16.0.0/12",
		"fd00::/8",
		".corp.local",
		"*.internal.example.com",
		"idp.example.org:8443",
		"exact.host.test",
	}

	mustMatch := []string{
		"https://localhost/api",
		"http://127.0.0.1:8080/healthz",
		"https://10.42.1.5:8443/ws",
		"https://172.20.5.10/api",
		"https://[fd12::1]/api",
		"https://gitlab.corp.local/api",
		"https://corp.local/api",
		"https://sso.internal.example.com/realms/main",
		"https://idp.example.org:8443/oauth",
		"https://exact.host.test/v1",
		"https://sub.exact.host.test/v1",
	}
	for _, raw := range mustMatch {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("parse %q: %v", raw, err)
		}
		if !MatchNoProxy(u, patterns) {
			t.Errorf("expected %q to match no_proxy %v", raw, patterns)
		}
	}

	mustNotMatch := []string{
		"https://fcm.googleapis.com/fcm/send/abc",
		"https://api.github.com/repos/a/b",
		"https://idp.example.org:443/oauth", // wrong port for idp.example.org:8443
		"https://notcorp.local/api",
		"https://192.168.1.5/api",
		"https://8.8.8.8/",
	}
	for _, raw := range mustNotMatch {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("parse %q: %v", raw, err)
		}
		if MatchNoProxy(u, patterns) {
			t.Errorf("expected %q NOT to match no_proxy %v", raw, patterns)
		}
	}

	// Wildcard "*" bypasses everything
	u, _ := url.Parse("https://fcm.googleapis.com/send")
	if !MatchNoProxy(u, []string{"*"}) {
		t.Fatal("expected wildcard * to match any host")
	}
}

func TestResolvePerServiceOverridesAndBasicAuth(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://env-proxy.corp.local:8080")
	t.Setenv("NO_PROXY", ".env-bypass.local")

	cfg := config.OutboundProxyConfig{
		Mode:       config.ProxyModeCustom,
		HTTPSProxy: "http://global-proxy.corp.local:8080",
		HTTPProxy:  "http://global-http.corp.local:8080",
		Username:   "global-user",
		Password:   "global-secret",
		NoProxy:    []string{".intranet.corp", "10.0.0.0/8"},
		WebPush: config.ServiceProxyOverride{
			Mode:     config.ProxyModeCustom,
			ProxyURL: "http://push-proxy.corp.local:3128",
			Username: "push-user",
			Password: "push-secret",
		},
		GitHub: config.ServiceProxyOverride{
			Mode: config.ProxyModeInherit,
		},
		OIDC: config.ServiceProxyOverride{
			Mode: config.ProxyModeDirect,
		},
		CFAccess: config.ServiceProxyOverride{
			Mode: config.ProxyModeEnv,
		},
	}

	// 1. WebPush uses its dedicated custom proxy + credentials
	pushURL, _ := url.Parse("https://fcm.googleapis.com/fcm/send/xyz")
	p, err := ResolveFromConfig(cfg, ServiceWebPush, pushURL)
	if err != nil || p == nil {
		t.Fatalf("resolve webpush: proxy=%v err=%v", p, err)
	}
	if p.Host != "push-proxy.corp.local:3128" || p.User == nil || p.User.Username() != "push-user" {
		t.Fatalf("unexpected webpush proxy: %v", p)
	}
	if pass, ok := p.User.Password(); !ok || pass != "push-secret" {
		t.Fatalf("missing webpush proxy password")
	}

	// 2. GitHub inherits global custom proxy + credentials, honoring global NoProxy
	ghURL, _ := url.Parse("https://api.github.com/repos/org/repo")
	p, err = ResolveFromConfig(cfg, ServiceGitHub, ghURL)
	if err != nil || p == nil || p.Host != "global-proxy.corp.local:8080" {
		t.Fatalf("unexpected github proxy: %v (err=%v)", p, err)
	}
	if p.User == nil || p.User.Username() != "global-user" {
		t.Fatalf("expected global proxy user for github, got %v", p.User)
	}
	intranetURL, _ := url.Parse("https://ghe.intranet.corp/api/v3")
	p, err = ResolveFromConfig(cfg, ServiceGitHub, intranetURL)
	if err != nil || p != nil {
		t.Fatalf("expected no_proxy bypass for intranet URL, got proxy=%v err=%v", p, err)
	}

	// 3. OIDC explicitly set to direct bypasses global proxy
	oidcURL, _ := url.Parse("https://sso.external.example/realms/main")
	p, err = ResolveFromConfig(cfg, ServiceOIDC, oidcURL)
	if err != nil || p != nil {
		t.Fatalf("expected direct (nil) proxy for OIDC override=direct, got %v (err=%v)", p, err)
	}

	// 4. CF Access explicitly set to env uses HTTPS_PROXY env var
	cfURL, _ := url.Parse("https://team.cloudflareaccess.com/cdn-cgi/access/certs")
	p, err = ResolveFromConfig(cfg, ServiceCFAccess, cfURL)
	if err != nil || p == nil || p.Host != "env-proxy.corp.local:8080" {
		t.Fatalf("expected env proxy for cf_access, got %v (err=%v)", p, err)
	}
}

// @owasp OWASP-A02-07, ASVS-V13-10
func TestRedactURLAndErrorNeverLeaksProxyPassword(t *testing.T) {
	raw := "http://corpuser:TopSecretP@ss!99@proxy.corp.local:8080"
	redacted := RedactURLString(raw)
	if strings.Contains(redacted, "TopSecretP@ss!99") {
		t.Fatalf("RedactURLString leaked password: %q", redacted)
	}
	if !strings.Contains(redacted, "proxy.corp.local:8080") {
		t.Fatalf("RedactURLString dropped host: %q", redacted)
	}

	err := errors.New(`Post "https://fcm.googleapis.com/send": proxyconnect tcp: dial tcp http://admin:UltraSecret42@10.0.0.5:8080: i/o timeout`)
	safeMsg := RedactError(err)
	if strings.Contains(safeMsg, "UltraSecret42") {
		t.Fatalf("RedactError leaked password: %q", safeMsg)
	}
	if !strings.Contains(safeMsg, "10.0.0.5:8080") {
		t.Fatalf("RedactError lost host context: %q", safeMsg)
	}
}

// startTestCONNECTProxy starts an HTTP CONNECT proxy that optionally enforces Basic Auth
// and forwards CONNECT tunnels to overrideTargetAddr (so tests can use a local TLS backend
// while targeting a public hostname like https://fcm.googleapis.com/send without real internet!).
func startTestCONNECTProxy(t *testing.T, wantUser, wantPass, overrideTargetAddr string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var connectCount atomic.Int32
	wantAuth := ""
	if wantUser != "" || wantPass != "" {
		wantAuth = "Basic " + base64.StdEncoding.EncodeToString([]byte(wantUser+":"+wantPass))
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if wantAuth != "" && r.Header.Get("Proxy-Authorization") != wantAuth {
			w.Header().Set("Proxy-Authenticate", `Basic realm="corp-proxy"`)
			http.Error(w, "Proxy Authentication Required", http.StatusProxyAuthRequired)
			return
		}
		if r.Method != http.MethodConnect {
			http.Error(w, "CONNECT required", http.StatusMethodNotAllowed)
			return
		}
		connectCount.Add(1)
		dest := r.Host
		if overrideTargetAddr != "" {
			dest = overrideTargetAddr
		}
		backendConn, err := net.DialTimeout("tcp", dest, 3*time.Second)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		hj, ok := w.(http.Hijacker)
		if !ok {
			backendConn.Close()
			http.Error(w, "hijack unsupported", http.StatusInternalServerError)
			return
		}
		clientConn, bufRW, err := hj.Hijack()
		if err != nil {
			backendConn.Close()
			return
		}
		_, _ = clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
		go func() {
			defer backendConn.Close()
			defer clientConn.Close()
			if bufRW.Reader.Buffered() > 0 {
				_, _ = io.CopyN(backendConn, bufRW.Reader, int64(bufRW.Reader.Buffered()))
			}
			_, _ = io.Copy(backendConn, clientConn)
		}()
		go func() {
			defer backendConn.Close()
			defer clientConn.Close()
			_, _ = io.Copy(clientConn, backendConn)
		}()
	}))
	t.Cleanup(srv.Close)
	return srv, &connectCount
}

// @owasp OWASP-A01-21, OWASP-A02-07, ASVS-V13-09, ASVS-V13-10
func TestSafeTransportProxiesAuthenticatedHTTPSAndStillEnforcesTargetSSRF(t *testing.T) {
	// Target HTTPS server (simulating external fcm.googleapis.com / api.github.com behind proxy)
	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok-via-proxy"))
	}))
	defer backend.Close()
	backendAddr := strings.TrimPrefix(backend.URL, "https://")

	proxySrv, hits := startTestCONNECTProxy(t, "proxyuser", "proxypass-secret", backendAddr)

	mgr := NewManager(config.OutboundProxyConfig{
		Mode:       config.ProxyModeCustom,
		HTTPSProxy: proxySrv.URL,
		Username:   "proxyuser",
		Password:   "proxypass-secret",
	})

	tr := NewSafeTransport(SafeTransportOptions{
		Service: ServiceWebPush,
		Manager: mgr,
		Policy:  StrictExternalPolicy(443),
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: true, //nolint:gosec // local httptest self-signed cert only
		},
	})
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}

	// 1. Legitimate external HTTPS host succeeds through authenticated proxy even when proxy is on loopback/private IP
	req, _ := http.NewRequest(http.MethodPost, "https://fcm.googleapis.com/fcm/send/token123", strings.NewReader("payload"))
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("expected proxied request to succeed, got error: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "ok-via-proxy" {
		t.Fatalf("unexpected proxied response: status=%d body=%q", resp.StatusCode, string(body))
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 CONNECT hit on proxy, got %d", hits.Load())
	}

	// 2. Internal/SSRF target URLs MUST STILL BE BLOCKED BEFORE touching proxy!
	blockedTargets := []string{
		"https://169.254.169.254/latest/meta-data/",
		"https://10.0.0.10/secret",
		"https://127.0.0.1/admin",
		"https://localhost/admin",
		"https://vibe-planet/api/v1/auth/me", // single-label internal K8s service name
		"https://vibe-planet.vibe-planet.svc.cluster.local/",
		"https://intranet.local/secret",
		"https://fcm.googleapis.com:8443/send", // non-443 port
		"http://fcm.googleapis.com/send",       // plaintext HTTP
	}
	beforeHits := hits.Load()
	for _, target := range blockedTargets {
		r, _ := http.NewRequest(http.MethodPost, target, nil)
		if _, err := client.Do(r); err == nil {
			t.Errorf("expected SSRF target %q to be blocked even with proxy enabled", target)
		}
	}
	if hits.Load() != beforeHits {
		t.Fatalf("blocked SSRF targets must NEVER reach proxy (proxy hits increased from %d to %d)", beforeHits, hits.Load())
	}

	// 3. Wrong proxy password returns 407 and NEVER leaks password in error message
	mgr.Update(config.OutboundProxyConfig{
		Mode:       config.ProxyModeCustom,
		HTTPSProxy: proxySrv.URL,
		Username:   "proxyuser",
		Password:   "wrong-secret-password-xyz",
	})
	badReq, _ := http.NewRequest(http.MethodPost, "https://fcm.googleapis.com/fcm/send/token456", nil)
	_, err = client.Do(badReq)
	if err == nil {
		t.Fatal("expected 407 proxy auth failure with wrong password")
	}
	if strings.Contains(err.Error(), "wrong-secret-password-xyz") {
		t.Fatalf("error leaked proxy password: %v", err)
	}

	// 4. Direct DialDirectContext blocks internal/private/metadata IPs
	for _, addr := range []string{"127.0.0.1:443", "10.0.0.1:443", "169.254.169.254:80", "[::1]:443"} {
		conn, derr := tr.DialDirectContext(context.Background(), "tcp", addr)
		if derr == nil {
			_ = conn.Close()
			t.Errorf("expected DialDirectContext to block %s", addr)
		}
	}
}

// @owasp OWASP-A02-07, ASVS-V12-07
func TestAgentProxyConfigDefaultDirectAndRelayOnlySeparation(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://corp-proxy.local:8080")
	t.Setenv("HTTP_PROXY", "http://corp-proxy.local:8080")

	mtlsReq, _ := http.NewRequest(http.MethodGet, "https://agent.corp.example:8443/api/v1/agent/ws", nil)
	relayReq, _ := http.NewRequest(http.MethodGet, "https://vibe-planet-agent.example.com/api/v1/agent/ws", nil)

	// 1. Default (zero value) = direct (non-proxy) for BOTH mTLS and Relay, even when HTTPS_PROXY is set in host env!
	var defCfg AgentProxyConfig
	if p, err := defCfg.ProxyFuncForEndpoint(true)(mtlsReq); err != nil || p != nil {
		t.Fatalf("default agent mTLS must be direct (nil), got proxy=%v err=%v", p, err)
	}
	if p, err := defCfg.ProxyFuncForEndpoint(false)(relayReq); err != nil || p != nil {
		t.Fatalf("default agent relay must be direct (nil), got proxy=%v err=%v", p, err)
	}

	// 2. relay-only: mTLS stays strictly direct, Relay uses configured proxy (with Basic auth)
	relayOnly := AgentProxyConfig{
		Mode:     AgentProxyModeRelayOnly,
		ProxyURL: "http://relay-proxy.corp.local:3128",
		Username: "aguser",
		Password: "agpass",
	}
	if p, err := relayOnly.ProxyFuncForEndpoint(true)(mtlsReq); err != nil || p != nil {
		t.Fatalf("relay-only mTLS must stay direct (nil), got proxy=%v err=%v", p, err)
	}
	p, err := relayOnly.ProxyFuncForEndpoint(false)(relayReq)
	if err != nil || p == nil || p.Host != "relay-proxy.corp.local:3128" {
		t.Fatalf("relay-only relay expected configured proxy, got %v (err=%v)", p, err)
	}
	if p.User == nil || p.User.Username() != "aguser" {
		t.Fatalf("expected Basic auth user on relay proxy URL, got %v", p.User)
	}

	// 3. relay-only without explicit ProxyURL falls back to host HTTPS_PROXY for Relay only, keeping mTLS direct
	relayEnv := AgentProxyConfig{Mode: AgentProxyModeRelayOnly}
	if p, err := relayEnv.ProxyFuncForEndpoint(true)(mtlsReq); err != nil || p != nil {
		t.Fatalf("relay-only (env) mTLS must stay direct, got %v (err=%v)", p, err)
	}
	if p, err := relayEnv.ProxyFuncForEndpoint(false)(relayReq); err != nil || p == nil || p.Host != "corp-proxy.local:8080" {
		t.Fatalf("relay-only (env) relay expected host HTTPS_PROXY, got %v (err=%v)", p, err)
	}

	// 4. custom mode with NoProxy bypasses internal mTLS host while proxying external relay
	customCfg := AgentProxyConfig{
		Mode:     AgentProxyModeCustom,
		ProxyURL: "http://corp-proxy.local:8080",
		NoProxy:  []string{".corp.example"},
	}
	if p, err := customCfg.ProxyFuncForEndpoint(true)(mtlsReq); err != nil || p != nil {
		t.Fatalf("custom mode with no_proxy should bypass .corp.example, got %v (err=%v)", p, err)
	}
	if p, err := customCfg.ProxyFuncForEndpoint(false)(relayReq); err != nil || p == nil || p.Host != "corp-proxy.local:8080" {
		t.Fatalf("custom mode should proxy non-matching relay, got %v (err=%v)", p, err)
	}

	// Ensure bufio import stays used if needed later — verify simple CONNECT read helper works
	_ = bufio.NewReader
}
