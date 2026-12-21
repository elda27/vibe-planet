package netproxy

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/elda27/vibe-planet/internal/config"
)

// Service identifies an outbound traffic class on vibe-planet-server.
type Service string

const (
	ServiceDefault  Service = "default"
	ServiceWebPush  Service = "web_push"
	ServiceGitHub   Service = "github"
	ServiceOIDC     Service = "oidc"
	ServiceCFAccess Service = "cf_access"
)

const (
	AgentProxyModeDirect    = "direct"
	AgentProxyModeRelayOnly = "relay-only"
	AgentProxyModeEnv       = "env"
	AgentProxyModeCustom    = "custom"
)

// Manager holds the active enterprise OutboundProxyConfig with thread-safe hot reload.
type Manager struct {
	mu  sync.RWMutex
	cfg config.OutboundProxyConfig
	gen uint64
}

// NewManager creates a hot-reloadable outbound proxy manager initialized with cfg.
func NewManager(cfg config.OutboundProxyConfig) *Manager {
	return &Manager{
		cfg: config.NormalizeOutboundProxyConfig(cfg),
		gen: 1,
	}
}

// Update replaces the active outbound proxy configuration atomically and bumps the generation
// so transports immediately evict cached idle connections to previous proxies/credentials.
func (m *Manager) Update(cfg config.OutboundProxyConfig) {
	if m == nil {
		return
	}
	norm := config.NormalizeOutboundProxyConfig(cfg)
	m.mu.Lock()
	m.cfg = norm
	m.gen++
	m.mu.Unlock()
}

// Config returns a copy of the active normalized outbound proxy configuration.
func (m *Manager) Config() config.OutboundProxyConfig {
	if m == nil {
		return config.DefaultOutboundProxyConfig()
	}
	m.mu.RLock()
	cfg := m.cfg
	if len(cfg.NoProxy) > 0 {
		cfg.NoProxy = append([]string(nil), cfg.NoProxy...)
	}
	m.mu.RUnlock()
	return cfg
}

// Generation returns the monotonically increasing config version counter.
func (m *Manager) Generation() uint64 {
	if m == nil {
		return 0
	}
	m.mu.RLock()
	g := m.gen
	m.mu.RUnlock()
	return g
}

// Resolve determines the proxy URL (with Basic auth userinfo attached if configured)
// for a given service category and target URL. Returning (nil, nil) means direct connection.
func (m *Manager) Resolve(svc Service, target *url.URL) (*url.URL, error) {
	return ResolveFromConfig(m.Config(), svc, target)
}

// ResolveFromConfig evaluates global + per-service proxy overrides and NoProxy rules.
func ResolveFromConfig(rawCfg config.OutboundProxyConfig, svc Service, target *url.URL) (*url.URL, error) {
	if target == nil {
		return nil, nil
	}
	cfg := config.NormalizeOutboundProxyConfig(rawCfg)

	var ov config.ServiceProxyOverride
	switch svc {
	case ServiceWebPush:
		ov = cfg.WebPush
	case ServiceGitHub:
		ov = cfg.GitHub
	case ServiceOIDC:
		ov = cfg.OIDC
	case ServiceCFAccess:
		ov = cfg.CFAccess
	default:
		ov = config.ServiceProxyOverride{Mode: config.ProxyModeInherit}
	}

	mode := ov.Mode
	if mode == "" || mode == config.ProxyModeInherit {
		return resolveGlobalProxy(cfg, target)
	}

	switch mode {
	case config.ProxyModeDirect:
		return nil, nil
	case config.ProxyModeEnv:
		return resolveEnvProxy(target)
	case config.ProxyModeCustom:
		if MatchNoProxy(target, cfg.NoProxy) {
			return nil, nil
		}
		if ov.ProxyURL == "" {
			return nil, nil
		}
		return buildProxyURLWithAuth(ov.ProxyURL, ov.Username, ov.Password)
	default:
		return nil, fmt.Errorf("unsupported proxy mode %q", mode)
	}
}

func resolveGlobalProxy(cfg config.OutboundProxyConfig, target *url.URL) (*url.URL, error) {
	switch cfg.Mode {
	case config.ProxyModeDirect:
		return nil, nil
	case "", config.ProxyModeEnv:
		return resolveEnvProxy(target)
	case config.ProxyModeCustom:
		if MatchNoProxy(target, cfg.NoProxy) {
			return nil, nil
		}
		rawProxy := ""
		switch strings.ToLower(target.Scheme) {
		case "https", "wss":
			rawProxy = cfg.HTTPSProxy
			if rawProxy == "" {
				rawProxy = cfg.HTTPProxy
			}
		default:
			rawProxy = cfg.HTTPProxy
			if rawProxy == "" {
				rawProxy = cfg.HTTPSProxy
			}
		}
		if rawProxy == "" {
			return nil, nil
		}
		return buildProxyURLWithAuth(rawProxy, cfg.Username, cfg.Password)
	default:
		return nil, fmt.Errorf("unsupported global proxy mode %q", cfg.Mode)
	}
}

func resolveEnvProxy(target *url.URL) (*url.URL, error) {
	if target == nil {
		return nil, nil
	}
	// Standard loopback bypass (matches golang.org/x/net/http/httpproxy behavior).
	host := strings.ToLower(strings.TrimSpace(target.Hostname()))
	if host == "localhost" {
		return nil, nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil, nil
	}

	noProxyRaw := envFirst("NO_PROXY", "no_proxy")
	if noProxyRaw != "" {
		parts := strings.Split(noProxyRaw, ",")
		if MatchNoProxy(target, parts) {
			return nil, nil
		}
	}

	var rawProxy string
	switch strings.ToLower(target.Scheme) {
	case "https", "wss":
		rawProxy = envFirst("HTTPS_PROXY", "https_proxy")
	case "http", "ws":
		rawProxy = envFirst("HTTP_PROXY", "http_proxy")
	default:
		return nil, nil
	}
	if rawProxy == "" {
		return nil, nil
	}
	if !strings.Contains(rawProxy, "://") {
		rawProxy = "http://" + rawProxy
	}
	u, err := url.Parse(rawProxy)
	if err != nil {
		return nil, err
	}
	if err := config.ValidateProxyURL(stripUserCopy(u)); err != nil {
		return nil, err
	}
	return u, nil
}

func envFirst(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

func stripUserCopy(u *url.URL) string {
	if u == nil {
		return ""
	}
	cp := *u
	cp.User = nil
	return cp.String()
}

func buildProxyURLWithAuth(rawURL, username, password string) (*url.URL, error) {
	if err := config.ValidateProxyURL(rawURL); err != nil {
		return nil, err
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, err
	}
	if username != "" || password != "" {
		u.User = url.UserPassword(username, password)
	} else {
		u.User = nil
	}
	return u, nil
}

// MatchNoProxy reports whether target matches any enterprise NO_PROXY pattern
// (wildcard "*", exact IP, CIDR block, exact host, domain suffix ".corp.local" / "*.corp.local" / "corp.local",
// or host:port).
func MatchNoProxy(target *url.URL, patterns []string) bool {
	if target == nil || len(patterns) == 0 {
		return false
	}
	targetHost := strings.ToLower(strings.TrimRight(strings.TrimSpace(target.Hostname()), "."))
	if targetHost == "" {
		return false
	}
	targetPort := target.Port()
	if targetPort == "" {
		switch strings.ToLower(target.Scheme) {
		case "https", "wss":
			targetPort = "443"
		case "http", "ws":
			targetPort = "80"
		}
	}
	targetIP := net.ParseIP(targetHost)

	for _, raw := range patterns {
		entry := strings.ToLower(strings.TrimSpace(raw))
		if entry == "" {
			continue
		}
		if entry == "*" {
			return true
		}

		// CIDR match (e.g. 10.0.0.0/8, fd00::/8)
		if strings.Contains(entry, "/") {
			if targetIP != nil {
				if _, ipNet, err := net.ParseCIDR(entry); err == nil && ipNet.Contains(targetIP) {
					return true
				}
			}
			continue
		}

		// Split optional port from pattern (handling IPv6 brackets like [::1]:8443)
		patHost := entry
		patPort := ""
		if h, p, err := net.SplitHostPort(entry); err == nil {
			patHost = h
			patPort = p
		} else {
			patHost = strings.TrimPrefix(strings.TrimSuffix(entry, "]"), "[")
		}
		if patPort != "" && patPort != targetPort {
			continue
		}

		// Exact IP literal match
		if patIP := net.ParseIP(patHost); patIP != nil {
			if targetIP != nil && patIP.Equal(targetIP) {
				return true
			}
			continue
		}

		// Normalize wildcard "*.corp.local" -> ".corp.local"
		patHost = strings.TrimRight(patHost, ".")
		if strings.HasPrefix(patHost, "*.") {
			patHost = patHost[1:]
		}
		if patHost == "" {
			continue
		}

		if strings.HasPrefix(patHost, ".") {
			bare := strings.TrimPrefix(patHost, ".")
			if targetHost == bare || strings.HasSuffix(targetHost, patHost) {
				return true
			}
		} else {
			if targetHost == patHost || strings.HasSuffix(targetHost, "."+patHost) {
				return true
			}
		}
	}
	return false
}

// RedactProxyDisplay returns a safe display string (scheme://host or scheme://user@host)
// guaranteed never to contain a password.
func RedactProxyDisplay(u *url.URL) string {
	if u == nil {
		return ""
	}
	cp := *u
	if cp.User != nil {
		if user := cp.User.Username(); user != "" {
			cp.User = url.User(user)
		} else {
			cp.User = nil
		}
	}
	return cp.String()
}

// RedactURLString strips any embedded password from a raw URL string for safe logging/UI display.
func RedactURLString(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err == nil && u.Host != "" {
		return RedactProxyDisplay(u)
	}
	return reEmbeddedCreds.ReplaceAllString(trimmed, "${1}***@")
}

var reEmbeddedCreds = regexp.MustCompile(`(https?://)[^/\s@]+@`)

// RedactError returns err.Error() with any embedded URL credentials masked.
func RedactError(err error) string {
	if err == nil {
		return ""
	}
	return reEmbeddedCreds.ReplaceAllString(err.Error(), "${1}***@")
}

type redactedError struct {
	msg string
	err error
}

func (e redactedError) Error() string { return e.msg }
func (e redactedError) Unwrap() error { return e.err }

func sanitizeTransportErr(err error) error {
	if err == nil {
		return nil
	}
	clean := RedactError(err)
	if clean == err.Error() {
		return err
	}
	return redactedError{msg: clean, err: err}
}

// IsBlockedPublicExternalIP blocks all non-public IPs (loopback, RFC1918 private, CGNAT,
// link-local, unspecified, multicast, ULA, cloud metadata) for strict external targets (WebPush, GitHub).
func IsBlockedPublicExternalIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
		// CGNAT 100.64.0.0/10 (includes Alibaba metadata 100.100.100.200)
		if ip[0] == 100 && ip[1] >= 64 && ip[1] <= 127 {
			return true
		}
	}
	if ip.IsUnspecified() || ip.IsLoopback() || ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsInterfaceLocalMulticast() {
		return true
	}
	if ip.Equal(net.ParseIP("fd00:ec2::254")) {
		return true
	}
	return false
}

// IsBlockedOIDCIP blocks unspecified, link-local, multicast, cloud metadata, and (unless allowLoopback)
// loopback IPs, while allowing RFC1918 private IPs for on-prem corporate IdPs.
func IsBlockedOIDCIP(ip net.IP, allowLoopback bool) bool {
	if ip == nil {
		return true
	}
	if config.IsBlockedProxyIP(ip) {
		return true
	}
	if ip.IsLoopback() && !allowLoopback {
		return true
	}
	return false
}

// IsInternalHostname reports whether host is an internal/local/cluster or single-label hostname
// that must never be reached by strict public external clients (even through a corporate proxy).
func IsInternalHostname(host string) bool {
	h := strings.ToLower(strings.TrimRight(strings.TrimSpace(host), "."))
	if h == "" {
		return true
	}
	if h == "localhost" ||
		strings.HasSuffix(h, ".localhost") ||
		strings.HasSuffix(h, ".local") ||
		strings.HasSuffix(h, ".internal") ||
		strings.HasSuffix(h, ".svc") ||
		strings.HasSuffix(h, ".cluster.local") ||
		strings.HasSuffix(h, ".home.arpa") {
		return true
	}
	// Reject single-label hostnames (e.g. "vibe-planet", "metadata", "postgres") which an internal
	// corporate proxy's DNS search path could resolve to intranet/Kubernetes services.
	if net.ParseIP(h) == nil && !strings.Contains(h, ".") {
		return true
	}
	return false
}

// TargetPolicy defines SSRF target validation rules for SafeTransport.
type TargetPolicy struct {
	ValidateTargetURL   func(u *url.URL) error
	IsBlockedDirectIP   func(ip net.IP) bool
	AllowLoopbackDirect bool
}

// StrictExternalPolicy enforces HTTPS-only public FQDNs/IPs with optional requiredPort (e.g. 443 for WebPush, 0 for any HTTPS port).
func StrictExternalPolicy(requiredPort int) TargetPolicy {
	return TargetPolicy{
		ValidateTargetURL: func(u *url.URL) error {
			if u == nil {
				return errors.New("missing target URL")
			}
			if !strings.EqualFold(u.Scheme, "https") {
				return fmt.Errorf("blocked non-HTTPS external URL scheme %q", u.Scheme)
			}
			if u.User != nil {
				return errors.New("blocked external URL with embedded credentials")
			}
			if u.Fragment != "" {
				return errors.New("blocked external URL with fragment")
			}
			host := strings.ToLower(strings.TrimSpace(u.Hostname()))
			if IsInternalHostname(host) {
				return fmt.Errorf("blocked internal host %q", host)
			}
			if ip := net.ParseIP(host); ip != nil && IsBlockedPublicExternalIP(ip) {
				return fmt.Errorf("blocked non-public IP %s", ip.String())
			}
			if requiredPort > 0 {
				if p := u.Port(); p != "" && p != fmt.Sprintf("%d", requiredPort) {
					return fmt.Errorf("only port %d is permitted", requiredPort)
				}
			}
			return nil
		},
		IsBlockedDirectIP: IsBlockedPublicExternalIP,
	}
}

// OIDCPolicy enforces OIDC / Cloudflare Access SSRF rules (HTTPS required unless allowInsecure;
// allows on-prem RFC1918 IdPs while blocking cloud metadata, link-local, unspecified, and loopback).
func OIDCPolicy(allowInsecure bool) TargetPolicy {
	return TargetPolicy{
		ValidateTargetURL: func(u *url.URL) error {
			if u == nil || u.Host == "" {
				return errors.New("target URL is required")
			}
			if u.User != nil {
				return errors.New("target URL must not contain credentials")
			}
			scheme := strings.ToLower(u.Scheme)
			if scheme != "https" {
				if !allowInsecure || scheme != "http" {
					return errors.New("target URL must use https://")
				}
			}
			host := strings.ToLower(strings.TrimSpace(u.Hostname()))
			if host == "" {
				return errors.New("target URL host is empty")
			}
			if ip := net.ParseIP(host); ip != nil {
				if IsBlockedOIDCIP(ip, allowInsecure) {
					return fmt.Errorf("blocked SSRF target IP %s", ip.String())
				}
			} else if strings.EqualFold(host, "localhost") && !allowInsecure {
				return errors.New("target URL cannot target localhost")
			}
			return nil
		},
		IsBlockedDirectIP: func(ip net.IP) bool {
			return IsBlockedOIDCIP(ip, allowInsecure)
		},
		AllowLoopbackDirect: allowInsecure,
	}
}

// SafeTransportOptions configures an SSRF-hardened, enterprise-proxy-aware HTTP RoundTripper.
type SafeTransportOptions struct {
	Service             Service
	Manager             *Manager
	StaticConfig        *config.OutboundProxyConfig
	Policy              TargetPolicy
	TLSClientConfig     *tls.Config
	MaxIdleConns        int
	IdleConnTimeout     time.Duration
	TLSHandshakeTimeout time.Duration
	DialTimeout         time.Duration
}

// SafeTransport separates direct SSRF-checked dialing from trusted corporate proxy tunneling
// while strictly validating every target URL before either path is taken.
type SafeTransport struct {
	opts     SafeTransportOptions
	dialer   *net.Dialer
	directTR *http.Transport

	mu       sync.Mutex
	proxyGen uint64
	proxyTR  *http.Transport
}

// NewSafeTransport constructs an SSRF-hardened RoundTripper with hot-reloadable enterprise proxy routing.
func NewSafeTransport(opts SafeTransportOptions) *SafeTransport {
	if opts.DialTimeout <= 0 {
		opts.DialTimeout = 8 * time.Second
	}
	if opts.TLSHandshakeTimeout <= 0 {
		opts.TLSHandshakeTimeout = 8 * time.Second
	}
	if opts.IdleConnTimeout <= 0 {
		opts.IdleConnTimeout = 30 * time.Second
	}
	if opts.MaxIdleConns <= 0 {
		opts.MaxIdleConns = 16
	}
	dialer := &net.Dialer{
		Timeout:   opts.DialTimeout,
		KeepAlive: 30 * time.Second,
	}
	st := &SafeTransport{
		opts:   opts,
		dialer: dialer,
	}
	st.directTR = &http.Transport{
		Proxy:               nil,
		MaxIdleConns:        opts.MaxIdleConns,
		IdleConnTimeout:     opts.IdleConnTimeout,
		TLSHandshakeTimeout: opts.TLSHandshakeTimeout,
		TLSClientConfig:     cloneTLSConfig(opts.TLSClientConfig),
		DialContext:         st.DialDirectContext,
	}
	return st
}

func cloneTLSConfig(cfg *tls.Config) *tls.Config {
	if cfg == nil {
		return nil
	}
	return cfg.Clone()
}

// DialDirectContext dials addr directly while enforcing DNS-rebinding-safe target IP SSRF blocking.
func (s *SafeTransport) DialDirectContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if s.opts.Policy.AllowLoopbackDirect && s.opts.Policy.IsBlockedDirectIP == nil {
		return s.dialer.DialContext(ctx, network, addr)
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("invalid dial target %q: %w", addr, err)
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(ips) == 0 {
		if err != nil {
			return nil, fmt.Errorf("resolve host %s: %w", host, err)
		}
		return nil, fmt.Errorf("no IP addresses resolved for %s", host)
	}
	blockedFn := s.opts.Policy.IsBlockedDirectIP
	if blockedFn == nil {
		blockedFn = IsBlockedPublicExternalIP
	}
	for _, ipAddr := range ips {
		if blockedFn(ipAddr.IP) {
			return nil, fmt.Errorf("blocked connection to non-public/internal address %s", ipAddr.IP.String())
		}
	}
	var lastErr error
	for _, ipAddr := range ips {
		conn, derr := s.dialer.DialContext(ctx, network, net.JoinHostPort(ipAddr.IP.String(), port))
		if derr == nil {
			return conn, nil
		}
		lastErr = derr
	}
	return nil, lastErr
}

func (s *SafeTransport) dialProxyContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("invalid proxy dial target: %w", err)
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(ips) == 0 {
		if err != nil {
			return nil, fmt.Errorf("resolve proxy host %s: %w", host, err)
		}
		return nil, fmt.Errorf("no IP addresses resolved for proxy host %s", host)
	}
	for _, ipAddr := range ips {
		if config.IsBlockedProxyIP(ipAddr.IP) {
			return nil, fmt.Errorf("blocked proxy dial to disallowed address %s", ipAddr.IP.String())
		}
	}
	var lastErr error
	for _, ipAddr := range ips {
		conn, derr := s.dialer.DialContext(ctx, network, net.JoinHostPort(ipAddr.IP.String(), port))
		if derr == nil {
			return conn, nil
		}
		lastErr = derr
	}
	return nil, lastErr
}

func (s *SafeTransport) resolveProxy(req *http.Request) (*url.URL, error) {
	if s.opts.Manager != nil {
		return s.opts.Manager.Resolve(s.opts.Service, req.URL)
	}
	if s.opts.StaticConfig != nil {
		return ResolveFromConfig(*s.opts.StaticConfig, s.opts.Service, req.URL)
	}
	return ResolveFromConfig(config.DefaultOutboundProxyConfig(), s.opts.Service, req.URL)
}

func (s *SafeTransport) getProxyTransport() *http.Transport {
	var curGen uint64
	if s.opts.Manager != nil {
		curGen = s.opts.Manager.Generation()
	}

	s.mu.Lock()
	if s.proxyTR != nil && s.proxyGen == curGen {
		tr := s.proxyTR
		s.mu.Unlock()
		return tr
	}
	oldTR := s.proxyTR
	newTR := &http.Transport{
		Proxy:               s.resolveProxy,
		MaxIdleConns:        s.opts.MaxIdleConns,
		IdleConnTimeout:     s.opts.IdleConnTimeout,
		TLSHandshakeTimeout: s.opts.TLSHandshakeTimeout,
		TLSClientConfig:     cloneTLSConfig(s.opts.TLSClientConfig),
		DialContext:         s.dialProxyContext,
	}
	s.proxyTR = newTR
	s.proxyGen = curGen
	s.mu.Unlock()

	if oldTR != nil {
		oldTR.CloseIdleConnections()
	}
	return newTR
}

// RoundTrip validates target SSRF policy first, then routes cleanly via either the direct
// SSRF-checked transport or the enterprise proxy transport.
func (s *SafeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return nil, errors.New("nil request or URL")
	}
	if s.opts.Policy.ValidateTargetURL != nil {
		if err := s.opts.Policy.ValidateTargetURL(req.URL); err != nil {
			return nil, err
		}
	}
	proxyURL, err := s.resolveProxy(req)
	if err != nil {
		return nil, sanitizeTransportErr(err)
	}
	if proxyURL == nil {
		resp, rerr := s.directTR.RoundTrip(req)
		return resp, sanitizeTransportErr(rerr)
	}
	tr := s.getProxyTransport()
	resp, rerr := tr.RoundTrip(req)
	return resp, sanitizeTransportErr(rerr)
}

// CloseIdleConnections closes idle connections on both direct and proxy transports.
func (s *SafeTransport) CloseIdleConnections() {
	if s.directTR != nil {
		s.directTR.CloseIdleConnections()
	}
	s.mu.Lock()
	tr := s.proxyTR
	s.mu.Unlock()
	if tr != nil {
		tr.CloseIdleConnections()
	}
}

// AgentProxyConfig controls how vibe-planet-agent and vibe-planet-cli connect to the control plane.
// Default mode is "direct" (non-proxied) so direct Post-Quantum TLS 1.3 mTLS and internal
// control-plane traffic are never inadvertently routed through a corporate internet proxy.
type AgentProxyConfig struct {
	Mode     string   `json:"control_plane_mode,omitempty"`
	ProxyURL string   `json:"proxy_url,omitempty"`
	Username string   `json:"proxy_username,omitempty"`
	Password string   `json:"proxy_password,omitempty"`
	NoProxy  []string `json:"no_proxy,omitempty"`
}

// Normalize cleans mode, extracts embedded URL credentials, and deduplicates NoProxy.
func (c AgentProxyConfig) Normalize() AgentProxyConfig {
	out := c
	out.Mode = strings.ToLower(strings.TrimSpace(out.Mode))
	if out.Mode == "" {
		out.Mode = AgentProxyModeDirect
	}
	out.Username = strings.TrimSpace(out.Username)
	cleanURL, u, p, hasCreds := config.StripProxyURLCredentials(out.ProxyURL)
	out.ProxyURL = cleanURL
	if hasCreds {
		if out.Username == "" {
			out.Username = u
		}
		if out.Password == "" {
			out.Password = p
		}
	}
	if len(out.NoProxy) > 0 {
		seen := make(map[string]struct{}, len(out.NoProxy))
		clean := make([]string, 0, len(out.NoProxy))
		for _, raw := range out.NoProxy {
			for _, part := range strings.Split(raw, ",") {
				s := strings.TrimSpace(part)
				if s == "" {
					continue
				}
				k := strings.ToLower(s)
				if _, ok := seen[k]; ok {
					continue
				}
				seen[k] = struct{}{}
				clean = append(clean, s)
			}
		}
		out.NoProxy = clean
	}
	return out
}

// Validate validates the agent proxy configuration.
func (c AgentProxyConfig) Validate() error {
	norm := c.Normalize()
	switch norm.Mode {
	case AgentProxyModeDirect, AgentProxyModeRelayOnly, AgentProxyModeEnv, AgentProxyModeCustom:
	default:
		return fmt.Errorf("invalid agent proxy mode %q (expected direct, relay-only, env, or custom)", norm.Mode)
	}
	if norm.ProxyURL != "" {
		if err := config.ValidateProxyURL(norm.ProxyURL); err != nil {
			return err
		}
	}
	if norm.Mode == AgentProxyModeCustom && norm.ProxyURL == "" {
		return errors.New("agent proxy custom mode requires --proxy / VP_AGENT_PROXY_URL")
	}
	return nil
}

// ProxyFuncForEndpoint returns a net/http Transport.Proxy function appropriate for either
// the direct mTLS listener (isMTLS=true) or the HTTPS Relay / PoP endpoint (isMTLS=false).
func (c AgentProxyConfig) ProxyFuncForEndpoint(isMTLS bool) func(*http.Request) (*url.URL, error) {
	norm := c.Normalize()
	return func(req *http.Request) (*url.URL, error) {
		if req == nil || req.URL == nil {
			return nil, nil
		}
		switch norm.Mode {
		case "", AgentProxyModeDirect:
			return nil, nil
		case AgentProxyModeRelayOnly:
			if isMTLS {
				return nil, nil
			}
			if MatchNoProxy(req.URL, norm.NoProxy) {
				return nil, nil
			}
			if norm.ProxyURL != "" {
				return buildProxyURLWithAuth(norm.ProxyURL, norm.Username, norm.Password)
			}
			return resolveEnvProxy(req.URL)
		case AgentProxyModeEnv:
			if MatchNoProxy(req.URL, norm.NoProxy) {
				return nil, nil
			}
			return resolveEnvProxy(req.URL)
		case AgentProxyModeCustom:
			if MatchNoProxy(req.URL, norm.NoProxy) {
				return nil, nil
			}
			if norm.ProxyURL == "" {
				return nil, nil
			}
			return buildProxyURLWithAuth(norm.ProxyURL, norm.Username, norm.Password)
		default:
			return nil, fmt.Errorf("unsupported agent proxy mode %q", norm.Mode)
		}
	}
}
