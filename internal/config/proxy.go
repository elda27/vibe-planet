package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
)

const (
	ProxyModeInherit = "inherit"
	ProxyModeEnv     = "env"
	ProxyModeDirect  = "direct"
	ProxyModeCustom  = "custom"
)

// ServiceProxyOverride allows overriding the global outbound proxy policy for a specific
// external integration category (Web Push, GitHub API, OIDC, Cloudflare Access).
type ServiceProxyOverride struct {
	Mode     string `json:"mode,omitempty"`      // inherit (default), direct, env, custom
	ProxyURL string `json:"proxy_url,omitempty"` // explicit http:// or https:// proxy URL (credentials stripped on normalize)
	Username string `json:"username,omitempty"`  // optional Basic auth username
	Password string `json:"password,omitempty"`  // optional Basic auth password (encrypted at rest; never exposed in API/logs)
}

// OutboundProxyConfig configures enterprise outbound HTTP/HTTPS proxy routing for vibe-planet-server.
// Agent <-> Server communications remain direct (non-proxied) by default and are configured independently on the agent.
type OutboundProxyConfig struct {
	Mode       string               `json:"mode,omitempty"` // env (default), direct, custom
	HTTPProxy  string               `json:"http_proxy,omitempty"`
	HTTPSProxy string               `json:"https_proxy,omitempty"`
	NoProxy    []string             `json:"no_proxy,omitempty"`
	Username   string               `json:"username,omitempty"`
	Password   string               `json:"password,omitempty"`
	WebPush    ServiceProxyOverride `json:"web_push,omitempty"`
	GitHub     ServiceProxyOverride `json:"github,omitempty"`
	OIDC       ServiceProxyOverride `json:"oidc,omitempty"`
	CFAccess   ServiceProxyOverride `json:"cf_access,omitempty"`
}

// DefaultOutboundProxyConfig returns the default outbound proxy policy:
// honor standard HTTP_PROXY/HTTPS_PROXY/NO_PROXY environment variables globally,
// with all service categories inheriting the global setting.
func DefaultOutboundProxyConfig() OutboundProxyConfig {
	return OutboundProxyConfig{
		Mode:     ProxyModeEnv,
		WebPush:  ServiceProxyOverride{Mode: ProxyModeInherit},
		GitHub:   ServiceProxyOverride{Mode: ProxyModeInherit},
		OIDC:     ServiceProxyOverride{Mode: ProxyModeInherit},
		CFAccess: ServiceProxyOverride{Mode: ProxyModeInherit},
	}
}

// StripProxyURLCredentials separates embedded Basic auth userinfo (http://user:pass@host:port)
// from a proxy URL so credentials are stored exclusively in Username/Password fields and never
// echoed back inside URL strings.
func StripProxyURLCredentials(raw string) (cleanURL, username, password string, hasCreds bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", "", false
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.User == nil {
		return trimmed, "", "", false
	}
	username = u.User.Username()
	password, _ = u.User.Password()
	hasCreds = username != "" || password != ""
	u.User = nil
	return u.String(), username, password, hasCreds
}

// NormalizeOutboundProxyConfig trims strings, normalizes modes, deduplicates NoProxy entries,
// and extracts any embedded credentials from proxy URLs into Username/Password fields.
func NormalizeOutboundProxyConfig(in OutboundProxyConfig) OutboundProxyConfig {
	out := in
	out.Mode = strings.ToLower(strings.TrimSpace(out.Mode))
	if out.Mode == "" {
		out.Mode = ProxyModeEnv
	}
	out.Username = strings.TrimSpace(out.Username)

	cleanHTTPS, uHTTPS, pHTTPS, hasHTTPS := StripProxyURLCredentials(out.HTTPSProxy)
	out.HTTPSProxy = cleanHTTPS
	cleanHTTP, uHTTP, pHTTP, hasHTTP := StripProxyURLCredentials(out.HTTPProxy)
	out.HTTPProxy = cleanHTTP
	if hasHTTPS {
		if out.Username == "" {
			out.Username = uHTTPS
		}
		if out.Password == "" {
			out.Password = pHTTPS
		}
	}
	if hasHTTP {
		if out.Username == "" {
			out.Username = uHTTP
		}
		if out.Password == "" {
			out.Password = pHTTP
		}
	}

	out.NoProxy = normalizeNoProxyList(out.NoProxy)
	out.WebPush = normalizeServiceProxyOverride(out.WebPush)
	out.GitHub = normalizeServiceProxyOverride(out.GitHub)
	out.OIDC = normalizeServiceProxyOverride(out.OIDC)
	out.CFAccess = normalizeServiceProxyOverride(out.CFAccess)
	return out
}

func normalizeServiceProxyOverride(in ServiceProxyOverride) ServiceProxyOverride {
	out := in
	out.Mode = strings.ToLower(strings.TrimSpace(out.Mode))
	if out.Mode == "" {
		out.Mode = ProxyModeInherit
	}
	out.Username = strings.TrimSpace(out.Username)
	cleanURL, u, p, hasCreds := StripProxyURLCredentials(out.ProxyURL)
	out.ProxyURL = cleanURL
	if hasCreds {
		if out.Username == "" {
			out.Username = u
		}
		if out.Password == "" {
			out.Password = p
		}
	}
	return out
}

func normalizeNoProxyList(entries []string) []string {
	if len(entries) == 0 {
		return nil
	}
	out := make([]string, 0, len(entries))
	seen := make(map[string]struct{}, len(entries))
	for _, raw := range entries {
		for _, part := range strings.Split(raw, ",") {
			s := strings.TrimSpace(part)
			if s == "" {
				continue
			}
			key := strings.ToLower(s)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// IsBlockedProxyIP reports whether an IP address must never be dialed as a proxy server
// (cloud metadata endpoints, link-local, unspecified, or multicast).
// RFC1918 private IPs, ULA, and loopback ARE permitted so enterprise internal proxies and
// localhost sidecar proxies work reliably.
func IsBlockedProxyIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
		// Alibaba Cloud metadata endpoint 100.100.100.200
		if ip[0] == 100 && ip[1] == 100 && ip[2] == 100 && ip[3] == 200 {
			return true
		}
	}
	if ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsInterfaceLocalMulticast() {
		return true
	}
	// AWS IPv6 IMDS
	if ip.Equal(net.ParseIP("fd00:ec2::254")) {
		return true
	}
	return false
}

func hasControlChars(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// ValidateProxyURL validates an enterprise HTTP/HTTPS proxy server URL.
func ValidateProxyURL(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return errors.New("proxy URL is empty")
	}
	if len(trimmed) > 512 {
		return errors.New("proxy URL exceeds maximum length")
	}
	if hasControlChars(trimmed) {
		return errors.New("proxy URL must not contain control characters")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("invalid proxy URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("unsupported proxy scheme %q (only http and https are supported)", u.Scheme)
	}
	host := strings.TrimSpace(u.Hostname())
	if host == "" {
		return errors.New("proxy URL missing hostname")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return errors.New("proxy URL must not contain query parameters or fragments")
	}
	if u.Path != "" && u.Path != "/" {
		return errors.New("proxy URL must not contain a path")
	}
	if portStr := u.Port(); portStr != "" {
		p, err := strconv.Atoi(portStr)
		if err != nil || p < 1 || p > 65535 {
			return fmt.Errorf("invalid proxy port %q", portStr)
		}
	}
	if ip := net.ParseIP(host); ip != nil && IsBlockedProxyIP(ip) {
		return fmt.Errorf("proxy URL targets blocked address %s", ip.String())
	}
	return nil
}

// ValidateOutboundProxyConfig validates global and per-service enterprise outbound proxy settings.
func ValidateOutboundProxyConfig(in OutboundProxyConfig) error {
	cfg := NormalizeOutboundProxyConfig(in)
	switch cfg.Mode {
	case ProxyModeEnv, ProxyModeDirect, ProxyModeCustom:
	default:
		return fmt.Errorf("invalid outbound_proxy.mode %q (expected env, direct, or custom)", cfg.Mode)
	}

	if hasControlChars(cfg.Username) || hasControlChars(cfg.Password) {
		return errors.New("outbound_proxy credentials must not contain control characters")
	}
	if cfg.HTTPProxy != "" {
		if err := ValidateProxyURL(cfg.HTTPProxy); err != nil {
			return fmt.Errorf("outbound_proxy.http_proxy: %w", err)
		}
	}
	if cfg.HTTPSProxy != "" {
		if err := ValidateProxyURL(cfg.HTTPSProxy); err != nil {
			return fmt.Errorf("outbound_proxy.https_proxy: %w", err)
		}
	}
	if cfg.Mode == ProxyModeCustom && cfg.HTTPProxy == "" && cfg.HTTPSProxy == "" {
		return errors.New("outbound_proxy custom mode requires http_proxy or https_proxy")
	}
	for _, entry := range cfg.NoProxy {
		if hasControlChars(entry) {
			return errors.New("outbound_proxy.no_proxy entries must not contain control characters")
		}
		if strings.Contains(entry, "/") {
			if _, _, err := net.ParseCIDR(entry); err != nil {
				return fmt.Errorf("invalid CIDR in outbound_proxy.no_proxy %q: %w", entry, err)
			}
		}
	}

	services := []struct {
		name string
		ov   ServiceProxyOverride
	}{
		{"web_push", cfg.WebPush},
		{"github", cfg.GitHub},
		{"oidc", cfg.OIDC},
		{"cf_access", cfg.CFAccess},
	}
	for _, svc := range services {
		if err := validateServiceProxyOverride(svc.name, svc.ov); err != nil {
			return err
		}
	}
	return nil
}

func validateServiceProxyOverride(name string, ov ServiceProxyOverride) error {
	switch ov.Mode {
	case ProxyModeInherit, ProxyModeEnv, ProxyModeDirect, ProxyModeCustom:
	default:
		return fmt.Errorf("invalid outbound_proxy.%s.mode %q (expected inherit, env, direct, or custom)", name, ov.Mode)
	}
	if hasControlChars(ov.Username) || hasControlChars(ov.Password) {
		return fmt.Errorf("outbound_proxy.%s credentials must not contain control characters", name)
	}
	if ov.ProxyURL != "" {
		if err := ValidateProxyURL(ov.ProxyURL); err != nil {
			return fmt.Errorf("outbound_proxy.%s.proxy_url: %w", name, err)
		}
	}
	if ov.Mode == ProxyModeCustom && ov.ProxyURL == "" {
		return fmt.Errorf("outbound_proxy.%s custom mode requires proxy_url", name)
	}
	return nil
}

func applyOutboundProxyEnv(cfg *ServerConfig) {
	ensureProxy := func() *OutboundProxyConfig {
		if cfg.OutboundProxy == nil {
			def := DefaultOutboundProxyConfig()
			cfg.OutboundProxy = &def
		}
		return cfg.OutboundProxy
	}

	explicitMode := strings.TrimSpace(os.Getenv("VP_PROXY_MODE"))
	if explicitMode != "" {
		ensureProxy().Mode = explicitMode
	}

	httpProxy := firstEnv("VP_PROXY_HTTP", "VP_HTTP_PROXY")
	httpsProxy := firstEnv("VP_PROXY_HTTPS", "VP_HTTPS_PROXY")
	if httpProxy != "" {
		p := ensureProxy()
		p.HTTPProxy = httpProxy
		if explicitMode == "" && (p.Mode == "" || p.Mode == ProxyModeEnv) {
			p.Mode = ProxyModeCustom
		}
	}
	if httpsProxy != "" {
		p := ensureProxy()
		p.HTTPSProxy = httpsProxy
		if explicitMode == "" && (p.Mode == "" || p.Mode == ProxyModeEnv) {
			p.Mode = ProxyModeCustom
		}
	}
	if noProxy := firstEnv("VP_PROXY_NO_PROXY", "VP_NO_PROXY"); noProxy != "" {
		ensureProxy().NoProxy = splitCSV(noProxy)
	}
	if user := strings.TrimSpace(os.Getenv("VP_PROXY_USERNAME")); user != "" {
		ensureProxy().Username = user
	}
	if pass := os.Getenv("VP_PROXY_PASSWORD"); pass != "" {
		ensureProxy().Password = pass
	}

	applyServiceOverrideEnv := func(prefix string, selectDst func(*OutboundProxyConfig) *ServiceProxyOverride) {
		mode := strings.TrimSpace(os.Getenv(prefix + "_MODE"))
		rawURL := strings.TrimSpace(os.Getenv(prefix + "_URL"))
		user := strings.TrimSpace(os.Getenv(prefix + "_USERNAME"))
		pass := os.Getenv(prefix + "_PASSWORD")
		if mode == "" && rawURL == "" && user == "" && pass == "" {
			return
		}
		dst := selectDst(ensureProxy())
		if mode != "" {
			dst.Mode = mode
		}
		if rawURL != "" {
			dst.ProxyURL = rawURL
			if mode == "" && (dst.Mode == "" || dst.Mode == ProxyModeInherit) {
				dst.Mode = ProxyModeCustom
			}
		}
		if user != "" {
			dst.Username = user
		}
		if pass != "" {
			dst.Password = pass
		}
	}

	applyServiceOverrideEnv("VP_PROXY_WEBPUSH", func(p *OutboundProxyConfig) *ServiceProxyOverride { return &p.WebPush })
	applyServiceOverrideEnv("VP_PROXY_GITHUB", func(p *OutboundProxyConfig) *ServiceProxyOverride { return &p.GitHub })
	applyServiceOverrideEnv("VP_PROXY_OIDC", func(p *OutboundProxyConfig) *ServiceProxyOverride { return &p.OIDC })
	applyServiceOverrideEnv("VP_PROXY_CF_ACCESS", func(p *OutboundProxyConfig) *ServiceProxyOverride { return &p.CFAccess })

	if cfg.OutboundProxy != nil {
		norm := NormalizeOutboundProxyConfig(*cfg.OutboundProxy)
		cfg.OutboundProxy = &norm
	}
}

func firstEnv(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}
