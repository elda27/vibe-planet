package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLoadServerConfigOutboundProxyEnvAndCredentialExtraction(t *testing.T) {
	t.Setenv("VP_DATABASE_URL", "postgres://user:pass@localhost:5432/vibe_planet")
	t.Setenv("VP_BASE_URL", "https://vibe.example.com")
	t.Setenv("VP_PROXY_MODE", "custom")
	t.Setenv("VP_PROXY_HTTPS", "http://corpuser:s3cr3tPass@proxy.corp.local:8080")
	t.Setenv("VP_PROXY_HTTP", "http://proxy.corp.local:8080")
	t.Setenv("VP_PROXY_NO_PROXY", "localhost, 10.0.0.0/8, .corp.local")
	t.Setenv("VP_PROXY_WEBPUSH_MODE", "custom")
	t.Setenv("VP_PROXY_WEBPUSH_URL", "http://pushuser:pushpass@push-proxy.corp.local:3128")
	t.Setenv("VP_PROXY_OIDC_MODE", "direct")
	t.Setenv("VP_PROXY_GITHUB_MODE", "inherit")
	t.Setenv("VP_PROXY_CF_ACCESS_MODE", "env")

	cfg, err := LoadServerConfig("")
	if err != nil {
		t.Fatalf("LoadServerConfig failed: %v", err)
	}
	if cfg.OutboundProxy == nil {
		t.Fatal("expected OutboundProxy to be populated")
	}

	rs := cfg.RuntimeSettings()
	p := rs.OutboundProxy
	if p.Mode != ProxyModeCustom {
		t.Fatalf("Mode = %q, want %q", p.Mode, ProxyModeCustom)
	}
	// Embedded credentials must be extracted into Username/Password and stripped from stored URL
	if p.HTTPSProxy != "http://proxy.corp.local:8080" {
		t.Fatalf("HTTPSProxy = %q, want stripped URL without credentials", p.HTTPSProxy)
	}
	if p.Username != "corpuser" || p.Password != "s3cr3tPass" {
		t.Fatalf("extracted credentials = (%q, %q), want (corpuser, s3cr3tPass)", p.Username, p.Password)
	}
	if !slices.Equal(p.NoProxy, []string{"localhost", "10.0.0.0/8", ".corp.local"}) {
		t.Fatalf("NoProxy = %v, want [localhost 10.0.0.0/8 .corp.local]", p.NoProxy)
	}
	if p.WebPush.Mode != ProxyModeCustom || p.WebPush.ProxyURL != "http://push-proxy.corp.local:3128" ||
		p.WebPush.Username != "pushuser" || p.WebPush.Password != "pushpass" {
		t.Fatalf("unexpected WebPush override: %+v", p.WebPush)
	}
	if p.OIDC.Mode != ProxyModeDirect {
		t.Fatalf("OIDC.Mode = %q, want direct", p.OIDC.Mode)
	}
	if p.GitHub.Mode != ProxyModeInherit {
		t.Fatalf("GitHub.Mode = %q, want inherit", p.GitHub.Mode)
	}
	if p.CFAccess.Mode != ProxyModeEnv {
		t.Fatalf("CFAccess.Mode = %q, want env", p.CFAccess.Mode)
	}
}

func TestLoadServerConfigOutboundProxyJSONAndDefaults(t *testing.T) {
	t.Setenv("VP_DATABASE_URL", "postgres://user:pass@localhost:5432/vibe_planet")
	t.Setenv("VP_BASE_URL", "https://vibe.example.com")

	// Default runtime settings without proxy env or JSON uses mode="env" and per-service "inherit"
	cfgDefault, err := LoadServerConfig("")
	if err != nil {
		t.Fatalf("LoadServerConfig default failed: %v", err)
	}
	rsDefault := cfgDefault.RuntimeSettings()
	if rsDefault.OutboundProxy.Mode != ProxyModeEnv {
		t.Fatalf("default OutboundProxy.Mode = %q, want %q", rsDefault.OutboundProxy.Mode, ProxyModeEnv)
	}
	if rsDefault.OutboundProxy.WebPush.Mode != ProxyModeInherit ||
		rsDefault.OutboundProxy.GitHub.Mode != ProxyModeInherit ||
		rsDefault.OutboundProxy.OIDC.Mode != ProxyModeInherit ||
		rsDefault.OutboundProxy.CFAccess.Mode != ProxyModeInherit {
		t.Fatalf("expected all default service overrides to be inherit: %+v", rsDefault.OutboundProxy)
	}

	// JSON file config loads outbound_proxy block cleanly
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "server.json")
	raw := `{
		"database_url": "postgres://user:pass@localhost:5432/vibe_planet",
		"base_url": "https://vibe.example.com",
		"outbound_proxy": {
			"mode": "custom",
			"https_proxy": "http://10.20.30.40:8080",
			"no_proxy": [".internal.corp", "10.0.0.0/8"],
			"oidc": { "mode": "direct" }
		}
	}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfgFile, err := LoadServerConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadServerConfig(file) failed: %v", err)
	}
	rsFile := cfgFile.RuntimeSettings()
	if rsFile.OutboundProxy.Mode != ProxyModeCustom || rsFile.OutboundProxy.HTTPSProxy != "http://10.20.30.40:8080" {
		t.Fatalf("unexpected JSON outbound_proxy: %+v", rsFile.OutboundProxy)
	}
	if rsFile.OutboundProxy.OIDC.Mode != ProxyModeDirect {
		t.Fatalf("expected JSON OIDC override direct, got %q", rsFile.OutboundProxy.OIDC.Mode)
	}
}

// @owasp OWASP-A01-21, ASVS-V13-09
func TestValidateOutboundProxyConfigRejectsUnsafeAndInvalidValues(t *testing.T) {
	validCases := []OutboundProxyConfig{
		{Mode: ProxyModeEnv},
		{Mode: ProxyModeDirect},
		{Mode: ProxyModeCustom, HTTPSProxy: "http://10.0.0.5:8080", NoProxy: []string{"10.0.0.0/8", ".corp.local"}},
		{Mode: ProxyModeCustom, HTTPSProxy: "https://proxy.corp.example:8443", Username: "u", Password: "p"},
		{Mode: ProxyModeCustom, HTTPProxy: "http://127.0.0.1:3128"},
		{Mode: ProxyModeDirect, WebPush: ServiceProxyOverride{Mode: ProxyModeCustom, ProxyURL: "http://192.168.1.50:8080"}},
	}
	for i, tc := range validCases {
		if err := ValidateOutboundProxyConfig(tc); err != nil {
			t.Errorf("valid case %d (%+v) rejected: %v", i, tc, err)
		}
	}

	invalidCases := []struct {
		name string
		cfg  OutboundProxyConfig
	}{
		{"unknown global mode", OutboundProxyConfig{Mode: "pac"}},
		{"custom global missing url", OutboundProxyConfig{Mode: ProxyModeCustom}},
		{"metadata IPv4 proxy", OutboundProxyConfig{Mode: ProxyModeCustom, HTTPSProxy: "http://169.254.169.254:80"}},
		{"metadata IPv6 proxy", OutboundProxyConfig{Mode: ProxyModeCustom, HTTPSProxy: "http://[fd00:ec2::254]:80"}},
		{"alibaba metadata proxy", OutboundProxyConfig{Mode: ProxyModeCustom, HTTPSProxy: "http://100.100.100.200:80"}},
		{"link local proxy", OutboundProxyConfig{Mode: ProxyModeCustom, HTTPSProxy: "http://169.254.10.20:8080"}},
		{"unspecified proxy", OutboundProxyConfig{Mode: ProxyModeCustom, HTTPSProxy: "http://0.0.0.0:8080"}},
		{"file scheme proxy", OutboundProxyConfig{Mode: ProxyModeCustom, HTTPSProxy: "file:///etc/passwd"}},
		{"socks5 unsupported scheme", OutboundProxyConfig{Mode: ProxyModeCustom, HTTPSProxy: "socks5://10.0.0.5:1080"}},
		{"proxy with query", OutboundProxyConfig{Mode: ProxyModeCustom, HTTPSProxy: "http://proxy.corp:8080/?a=1"}},
		{"proxy with path", OutboundProxyConfig{Mode: ProxyModeCustom, HTTPSProxy: "http://proxy.corp:8080/evil"}},
		{"proxy with CRLF", OutboundProxyConfig{Mode: ProxyModeCustom, HTTPSProxy: "http://proxy.corp:8080\r\nX-Injected: 1"}},
		{"unknown service mode", OutboundProxyConfig{Mode: ProxyModeEnv, WebPush: ServiceProxyOverride{Mode: "magic"}}},
		{"service custom missing url", OutboundProxyConfig{Mode: ProxyModeEnv, GitHub: ServiceProxyOverride{Mode: ProxyModeCustom}}},
		{"service custom metadata url", OutboundProxyConfig{Mode: ProxyModeEnv, OIDC: ServiceProxyOverride{Mode: ProxyModeCustom, ProxyURL: "http://169.254.169.254:80"}}},
		{"username with control char", OutboundProxyConfig{Mode: ProxyModeCustom, HTTPSProxy: "http://10.0.0.5:8080", Username: "bad\r\nuser"}},
	}
	for _, tc := range invalidCases {
		err := ValidateOutboundProxyConfig(tc.cfg)
		if err == nil {
			t.Errorf("invalid case %q: expected error, got nil", tc.name)
			continue
		}
		if strings.Contains(err.Error(), "s3cr3t") {
			t.Errorf("error leaked secret: %v", err)
		}
	}
}
