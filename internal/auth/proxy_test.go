package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/elda27/vibe-planet/internal/config"
	"github.com/elda27/vibe-planet/internal/netproxy"
)

// @owasp OWASP-A01-21, ASVS-V13-09
func TestOIDCDiscoveryWithProxyAndDirectOverride(t *testing.T) {
	// Mock HTTP OIDC issuer (AllowInsecure=true for unit testing plain HTTP proxy forwarding)
	issuerURL := "http://idp.corp.example"
	var proxyHits atomic.Int32
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("oidcuser:oidcsecret"))

	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != wantAuth {
			w.Header().Set("Proxy-Authenticate", `Basic realm="corp"`)
			http.Error(w, "Proxy Authentication Required", http.StatusProxyAuthRequired)
			return
		}
		proxyHits.Add(1)
		if r.URL.Path == "/.well-known/openid-configuration" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 issuerURL,
				"authorization_endpoint": issuerURL + "/auth",
				"token_endpoint":         issuerURL + "/token",
				"jwks_uri":               issuerURL + "/jwks",
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer proxySrv.Close()

	mgr := netproxy.NewManager(config.OutboundProxyConfig{
		Mode:      config.ProxyModeCustom,
		HTTPProxy: proxySrv.URL,
		Username:  "oidcuser",
		Password:  "oidcsecret",
	})

	// 1. OIDC discovery succeeds through authenticated proxy
	info, err := DiscoverOIDCWithProxy(context.Background(), issuerURL, true, mgr)
	if err != nil {
		t.Fatalf("DiscoverOIDCWithProxy failed: %v", err)
	}
	if info.Issuer != issuerURL || info.TokenEndpoint != issuerURL+"/token" {
		t.Fatalf("unexpected discovery info: %+v", info)
	}
	if proxyHits.Load() != 1 {
		t.Fatalf("expected 1 proxy hit, got %d", proxyHits.Load())
	}

	// 2. Local direct OIDC server with global custom proxy + oidc.mode="direct" bypasses proxy completely
	var directIssuer string
	directMux := http.NewServeMux()
	directMux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"issuer":"`+directIssuer+`","authorization_endpoint":"`+directIssuer+`/auth","token_endpoint":"`+directIssuer+`/token","jwks_uri":"`+directIssuer+`/jwks"}`)
	})
	directSrv := httptest.NewServer(directMux)
	defer directSrv.Close()
	directIssuer = directSrv.URL

	svc, err := NewService(context.Background(), config.ServerConfig{
		BaseURL:           "https://vibe-planet.example.com",
		AllowInsecureOIDC: true,
		SessionTTLHours:   168,
		AgentCertTTLDays:  14,
	}, nil)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	// Apply global proxy (pointing to unreachable dead proxy) + oidc.mode="direct" -> OIDC connects directly!
	err = svc.ApplyRuntimeSettings(context.Background(), config.RuntimeSettings{
		SessionTTLHours:  168,
		AgentCertTTLDays: 14,
		OIDC: config.OIDCConfig{
			Enabled:     true,
			DisplayName: "On-Prem Keycloak",
			IssuerURL:   directIssuer,
			ClientID:    "vp-client",
		},
		OutboundProxy: config.OutboundProxyConfig{
			Mode:       config.ProxyModeCustom,
			HTTPSProxy: "http://127.0.0.1:1",
			HTTPProxy:  "http://127.0.0.1:1",
			OIDC:       config.ServiceProxyOverride{Mode: config.ProxyModeDirect},
		},
	}, "admin")
	if err != nil {
		t.Fatalf("ApplyRuntimeSettings with oidc.mode=direct failed: %v", err)
	}
	if svc.ProxyManager() == nil || svc.ProxyManager().Config().OIDC.Mode != config.ProxyModeDirect {
		t.Fatalf("expected Service.ProxyManager() to reflect applied direct override, got %+v", svc.ProxyManager().Config())
	}
	if !svc.OIDCEnabled() {
		t.Fatal("expected OIDC to be enabled after direct discovery")
	}

	// Reset restores default proxy config
	if err := svc.ResetRuntimeSettings(context.Background()); err != nil {
		t.Fatalf("ResetRuntimeSettings: %v", err)
	}
	if svc.ProxyManager().Config().Mode != config.ProxyModeEnv {
		t.Fatalf("expected reset ProxyManager mode=env, got %q", svc.ProxyManager().Config().Mode)
	}
	_ = strings.TrimSpace
}
