package agent

import (
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"

	"github.com/elda27/vibe-planet/internal/netproxy"
)

// ProxySettings configures enterprise proxy behavior for vibe-planet-agent.
// Control-plane communication defaults to "direct" (non-proxied) so direct mTLS
// and internal server links stay isolated from corporate internet proxies even
// when HTTP_PROXY / HTTPS_PROXY is set in the host environment.
type ProxySettings struct {
	ControlPlaneMode string   `json:"control_plane_mode,omitempty"` // direct (default), relay-only, env, custom
	ProxyURL         string   `json:"proxy_url,omitempty"`
	ProxyUsername    string   `json:"proxy_username,omitempty"`
	ProxyPassword    string   `json:"proxy_password,omitempty"`
	NoProxy          []string `json:"no_proxy,omitempty"`
	ChildHTTPProxy   string   `json:"child_http_proxy,omitempty"`
	ChildHTTPSProxy  string   `json:"child_https_proxy,omitempty"`
	ChildNoProxy     string   `json:"child_no_proxy,omitempty"`
}

func (p ProxySettings) Normalize() ProxySettings {
	cp := p.ToControlPlaneConfig().Normalize()
	out := ProxySettings{
		ControlPlaneMode: cp.Mode,
		ProxyURL:         cp.ProxyURL,
		ProxyUsername:    cp.Username,
		ProxyPassword:    cp.Password,
		NoProxy:          cp.NoProxy,
		ChildHTTPProxy:   strings.TrimSpace(p.ChildHTTPProxy),
		ChildHTTPSProxy:  strings.TrimSpace(p.ChildHTTPSProxy),
		ChildNoProxy:     strings.TrimSpace(p.ChildNoProxy),
	}
	return out
}

func (p ProxySettings) IsEmpty() bool {
	return strings.TrimSpace(p.ControlPlaneMode) == "" &&
		strings.TrimSpace(p.ProxyURL) == "" &&
		strings.TrimSpace(p.ProxyUsername) == "" &&
		p.ProxyPassword == "" &&
		len(p.NoProxy) == 0 &&
		strings.TrimSpace(p.ChildHTTPProxy) == "" &&
		strings.TrimSpace(p.ChildHTTPSProxy) == "" &&
		strings.TrimSpace(p.ChildNoProxy) == ""
}

func (p ProxySettings) Validate() error {
	return p.ToControlPlaneConfig().Validate()
}

func (p ProxySettings) ToControlPlaneConfig() netproxy.AgentProxyConfig {
	return netproxy.AgentProxyConfig{
		Mode:     p.ControlPlaneMode,
		ProxyURL: p.ProxyURL,
		Username: p.ProxyUsername,
		Password: p.ProxyPassword,
		NoProxy:  p.NoProxy,
	}.Normalize()
}

func (p ProxySettings) ProxyFunc(isMTLS bool) func(*http.Request) (*url.URL, error) {
	return p.ToControlPlaneConfig().ProxyFuncForEndpoint(isMTLS)
}

// ResolveEffectiveProxy merges persisted agent.json proxy settings with VP_AGENT_PROXY_*
// environment overrides and explicit CLI flag overrides (highest precedence).
func ResolveEffectiveProxy(saved, override ProxySettings) ProxySettings {
	res := saved

	// Apply environment variable overrides
	if v := strings.TrimSpace(os.Getenv("VP_AGENT_PROXY_MODE")); v != "" {
		res.ControlPlaneMode = v
	}
	if v := strings.TrimSpace(os.Getenv("VP_AGENT_PROXY_URL")); v != "" {
		res.ProxyURL = v
		if strings.TrimSpace(res.ControlPlaneMode) == "" || strings.EqualFold(strings.TrimSpace(res.ControlPlaneMode), netproxy.AgentProxyModeDirect) {
			if strings.TrimSpace(os.Getenv("VP_AGENT_PROXY_MODE")) == "" {
				res.ControlPlaneMode = netproxy.AgentProxyModeRelayOnly
			}
		}
	}
	if v := strings.TrimSpace(os.Getenv("VP_AGENT_PROXY_USERNAME")); v != "" {
		res.ProxyUsername = v
	}
	if v := os.Getenv("VP_AGENT_PROXY_PASSWORD"); v != "" {
		res.ProxyPassword = v
	}
	if v := strings.TrimSpace(os.Getenv("VP_AGENT_NO_PROXY")); v != "" {
		res.NoProxy = splitCSVStrings(v)
	}
	if v := strings.TrimSpace(os.Getenv("VP_CHILD_HTTP_PROXY")); v != "" {
		res.ChildHTTPProxy = v
	}
	if v := strings.TrimSpace(os.Getenv("VP_CHILD_HTTPS_PROXY")); v != "" {
		res.ChildHTTPSProxy = v
	}
	if v := strings.TrimSpace(os.Getenv("VP_CHILD_NO_PROXY")); v != "" {
		res.ChildNoProxy = v
	}

	// Apply explicit CLI/caller overrides
	if v := strings.TrimSpace(override.ControlPlaneMode); v != "" {
		res.ControlPlaneMode = v
	}
	if v := strings.TrimSpace(override.ProxyURL); v != "" {
		res.ProxyURL = v
		if strings.TrimSpace(override.ControlPlaneMode) == "" &&
			(strings.TrimSpace(res.ControlPlaneMode) == "" || strings.EqualFold(strings.TrimSpace(res.ControlPlaneMode), netproxy.AgentProxyModeDirect)) {
			res.ControlPlaneMode = netproxy.AgentProxyModeRelayOnly
		}
	}
	if v := strings.TrimSpace(override.ProxyUsername); v != "" {
		res.ProxyUsername = v
	}
	if override.ProxyPassword != "" {
		res.ProxyPassword = override.ProxyPassword
	}
	if len(override.NoProxy) > 0 {
		res.NoProxy = append([]string(nil), override.NoProxy...)
	}
	if v := strings.TrimSpace(override.ChildHTTPProxy); v != "" {
		res.ChildHTTPProxy = v
	}
	if v := strings.TrimSpace(override.ChildHTTPSProxy); v != "" {
		res.ChildHTTPSProxy = v
	}
	if v := strings.TrimSpace(override.ChildNoProxy); v != "" {
		res.ChildNoProxy = v
	}

	return res.Normalize()
}

func splitCSVStrings(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// CaptureProxyEnvFromOS collects standard and Vibe Planet proxy environment variables
// from the current host environment so `vibe-planet-agent service install` persists them
// cleanly into the OS background service definition (0600 owner-only).
func CaptureProxyEnvFromOS() map[string]string {
	keys := []string{
		"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY",
		"http_proxy", "https_proxy", "no_proxy", "all_proxy",
		"VP_AGENT_PROXY_MODE", "VP_AGENT_PROXY_URL", "VP_AGENT_PROXY_USERNAME", "VP_AGENT_PROXY_PASSWORD", "VP_AGENT_NO_PROXY",
		"VP_CHILD_HTTP_PROXY", "VP_CHILD_HTTPS_PROXY", "VP_CHILD_NO_PROXY",
	}
	out := make(map[string]string)
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

var (
	childProxyMu    sync.RWMutex
	childHTTPProxy  string
	childHTTPSProxy string
	childNoProxy    string
)

// SetChildProxyEnv configures process-wide external proxy overrides injected into spawned
// coding agents (claude, codex, copilot, gemini, git, gh) and PTY terminals by SanitizedEnv,
// independently of the agent daemon's own control-plane transport.
func SetChildProxyEnv(httpProxy, httpsProxy, noProxy string) {
	childProxyMu.Lock()
	childHTTPProxy = strings.TrimSpace(httpProxy)
	childHTTPSProxy = strings.TrimSpace(httpsProxy)
	childNoProxy = strings.TrimSpace(noProxy)
	childProxyMu.Unlock()
}

func getChildProxyEnv() (httpProxy, httpsProxy, noProxy string) {
	childProxyMu.RLock()
	httpProxy = childHTTPProxy
	httpsProxy = childHTTPSProxy
	noProxy = childNoProxy
	childProxyMu.RUnlock()
	if httpProxy == "" {
		httpProxy = strings.TrimSpace(os.Getenv("VP_CHILD_HTTP_PROXY"))
	}
	if httpsProxy == "" {
		httpsProxy = strings.TrimSpace(os.Getenv("VP_CHILD_HTTPS_PROXY"))
	}
	if noProxy == "" {
		noProxy = strings.TrimSpace(os.Getenv("VP_CHILD_NO_PROXY"))
	}
	return httpProxy, httpsProxy, noProxy
}
