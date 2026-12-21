package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"
)

// ServerConfig holds all configuration for vibe-planet-server.
type ServerConfig struct {
	ListenAddr         string         `json:"listen_addr"`
	MTLSListenAddr     string         `json:"mtls_listen_addr"`
	BaseURL            string         `json:"base_url"`
	MTLSPublicURL      string         `json:"mtls_public_url"`
	AgentRelayURL      string         `json:"agent_relay_url"`
	MTLSDNSNames       []string       `json:"mtls_dns_names"`
	TrustDomain        string         `json:"trust_domain"`
	WebDir             string         `json:"web_dir"`
	AgentBinDir        string         `json:"agent_bin_dir,omitempty"`
	DatabaseURL        string         `json:"database_url"`
	MasterKey          string         `json:"master_key"`
	BootstrapUsername  string         `json:"bootstrap_username"`
	BootstrapPassword  string         `json:"bootstrap_password"`
	BootstrapEmail     string         `json:"bootstrap_email"`
	AllowRegistration         bool         `json:"allow_registration"`
	SessionTTLHours           int          `json:"session_ttl_hours"`
	SessionIdleTimeoutMinutes int          `json:"session_idle_timeout_minutes,omitempty"`
	StrictSessionBinding      bool         `json:"strict_session_binding,omitempty"`
	RequireStepUpAuth         bool         `json:"require_step_up_auth,omitempty"`
	StepUpWindowMinutes       int          `json:"step_up_window_minutes,omitempty"`
	RequireMFAForPrivileged   bool         `json:"require_mfa_for_privileged,omitempty"`
	RequireInteractivePTY     bool         `json:"require_interactive_pty,omitempty"`
	MaxPTYsPerUser            int          `json:"max_ptys_per_user,omitempty"`
	PTYIdleTimeoutMinutes     int          `json:"pty_idle_timeout_minutes,omitempty"`
	AgentCertTTLDays          int          `json:"agent_cert_ttl_days"`
	OIDC               *OIDCConfig          `json:"oidc,omitempty"`
	CloudflareAccess   *CFAccessCfg         `json:"cloudflare_access,omitempty"`
	OutboundProxy      *OutboundProxyConfig `json:"outbound_proxy,omitempty"`
	TrustedProxyCIDRs  []string             `json:"trusted_proxy_cidrs,omitempty"`
	AllowInsecureOIDC  bool                 `json:"allow_insecure_oidc,omitempty"`
}

// OIDCConfig configures an OpenID Connect identity provider.
type OIDCConfig struct {
	Enabled       bool     `json:"enabled"`
	DisplayName   string   `json:"display_name"`
	IssuerURL     string   `json:"issuer_url"`
	ClientID      string   `json:"client_id"`
	ClientSecret  string   `json:"client_secret"`
	Scopes        []string `json:"scopes"`
	AdminGroups   []string `json:"admin_groups"`
	AllowedGroups []string `json:"allowed_groups"`
	GroupsClaim   string   `json:"groups_claim"`
	AutoCreate    bool     `json:"auto_create"`
}

// CFAccessCfg optionally verifies Cloudflare Access JWTs (Cf-Access-Jwt-Assertion).
type CFAccessCfg struct {
	Enabled    bool   `json:"enabled"`
	TeamDomain string `json:"team_domain"` // e.g. https://myteam.cloudflareaccess.com
	Audience   string `json:"audience"`    // Cloudflare Access Application AUD tag
	AutoLogin  bool   `json:"auto_login"`  // If true, verified CF Access email can auto-provision/sign in
}

func DefaultServerConfig() ServerConfig {
	return ServerConfig{
		ListenAddr:        ":8080",
		MTLSListenAddr:    ":8443",
		BaseURL:           "http://localhost:8080",
		MTLSPublicURL:     "https://localhost:8443",
		MTLSDNSNames:      []string{"localhost", "vibe-planet", "vibe-planet.vibe-planet.svc", "vibe-planet.vibe-planet.svc.cluster.local"},
		TrustDomain:       "",
		WebDir:            "./web/dist",
		AllowRegistration: false,
		SessionTTLHours:   168, // 7 days
		AgentCertTTLDays:  14,
	}
}

// LoadServerConfig loads config from optional JSON file and applies environment variable overrides.
func LoadServerConfig(path string) (ServerConfig, error) {
	cfg := DefaultServerConfig()
	if path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return cfg, fmt.Errorf("read config %s: %w", path, err)
		}
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return cfg, fmt.Errorf("parse config %s: %w", path, err)
		}
	}

	applyEnv(&cfg.ListenAddr, "VP_LISTEN_ADDR")
	applyEnv(&cfg.MTLSListenAddr, "VP_MTLS_LISTEN_ADDR")
	applyEnv(&cfg.BaseURL, "VP_BASE_URL")
	applyEnv(&cfg.MTLSPublicURL, "VP_MTLS_PUBLIC_URL")
	applyEnv(&cfg.AgentRelayURL, "VP_AGENT_RELAY_URL")
	applyEnv(&cfg.TrustDomain, "VP_TRUST_DOMAIN")
	applyEnv(&cfg.WebDir, "VP_WEB_DIR")
	applyEnv(&cfg.AgentBinDir, "VP_AGENT_BIN_DIR")
	applyEnv(&cfg.DatabaseURL, "VP_DATABASE_URL")
	applyEnv(&cfg.MasterKey, "VP_MASTER_KEY")
	applyEnv(&cfg.BootstrapUsername, "VP_BOOTSTRAP_USERNAME")
	applyEnv(&cfg.BootstrapPassword, "VP_BOOTSTRAP_PASSWORD")
	applyEnv(&cfg.BootstrapEmail, "VP_BOOTSTRAP_EMAIL")

	if v := strings.TrimSpace(os.Getenv("VP_MTLS_DNS_NAMES")); v != "" {
		parts := strings.Split(v, ",")
		names := make([]string, 0, len(parts))
		for _, p := range parts {
			if s := strings.TrimSpace(p); s != "" {
				names = append(names, s)
			}
		}
		if len(names) > 0 {
			cfg.MTLSDNSNames = names
		}
	}

	if v := strings.TrimSpace(os.Getenv("VP_ALLOW_REGISTRATION")); v != "" {
		cfg.AllowRegistration = strings.EqualFold(v, "true") || v == "1"
	}
	if v := strings.TrimSpace(os.Getenv("VP_TRUSTED_PROXY_CIDRS")); v != "" {
		cfg.TrustedProxyCIDRs = splitCSV(v)
	}
	if v := strings.TrimSpace(os.Getenv("VP_OIDC_ALLOW_INSECURE")); v != "" {
		cfg.AllowInsecureOIDC = strings.EqualFold(v, "true") || v == "1"
	}

	// OIDC env overrides
	if issuer := strings.TrimSpace(os.Getenv("VP_OIDC_ISSUER_URL")); issuer != "" {
		if cfg.OIDC == nil {
			cfg.OIDC = &OIDCConfig{AutoCreate: true, GroupsClaim: "groups"}
		}
		cfg.OIDC.Enabled = true
		cfg.OIDC.IssuerURL = issuer
		applyEnv(&cfg.OIDC.ClientID, "VP_OIDC_CLIENT_ID")
		applyEnv(&cfg.OIDC.ClientSecret, "VP_OIDC_CLIENT_SECRET")
		applyEnv(&cfg.OIDC.DisplayName, "VP_OIDC_DISPLAY_NAME")
		applyEnv(&cfg.OIDC.GroupsClaim, "VP_OIDC_GROUPS_CLAIM")
		if v := strings.TrimSpace(os.Getenv("VP_OIDC_ADMIN_GROUPS")); v != "" {
			cfg.OIDC.AdminGroups = splitCSV(v)
		}
		if v := strings.TrimSpace(os.Getenv("VP_OIDC_ALLOWED_GROUPS")); v != "" {
			cfg.OIDC.AllowedGroups = splitCSV(v)
		}
	}

	// Cloudflare Access env overrides
	if aud := strings.TrimSpace(os.Getenv("VP_CF_ACCESS_AUD")); aud != "" {
		if cfg.CloudflareAccess == nil {
			cfg.CloudflareAccess = &CFAccessCfg{}
		}
		cfg.CloudflareAccess.Enabled = true
		cfg.CloudflareAccess.Audience = aud
		applyEnv(&cfg.CloudflareAccess.TeamDomain, "VP_CF_ACCESS_TEAM_DOMAIN")
		if v := strings.TrimSpace(os.Getenv("VP_CF_ACCESS_AUTO_LOGIN")); v != "" {
			cfg.CloudflareAccess.AutoLogin = strings.EqualFold(v, "true") || v == "1"
		}
	}

	// Enterprise outbound proxy env overrides
	applyOutboundProxyEnv(&cfg)

	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	cfg.MTLSPublicURL = strings.TrimRight(cfg.MTLSPublicURL, "/")
	cfg.AgentRelayURL = strings.TrimRight(cfg.AgentRelayURL, "/")

	if cfg.SessionTTLHours <= 0 {
		cfg.SessionTTLHours = 168
	}
	if cfg.AgentCertTTLDays <= 0 {
		cfg.AgentCertTTLDays = 14
	}
	if cfg.TrustDomain == "" {
		if u, err := url.Parse(cfg.BaseURL); err == nil && u.Hostname() != "" {
			cfg.TrustDomain = u.Hostname()
		} else {
			cfg.TrustDomain = "vibe-planet.local"
		}
	}

	// Ensure MTLS public URL, relay URL, and base URL hostnames are in server cert SANs
	if u, err := url.Parse(cfg.MTLSPublicURL); err == nil && u.Hostname() != "" {
		cfg.MTLSDNSNames = appendUnique(cfg.MTLSDNSNames, u.Hostname())
	}
	if u, err := url.Parse(cfg.AgentRelayURL); err == nil && u.Hostname() != "" {
		cfg.MTLSDNSNames = appendUnique(cfg.MTLSDNSNames, u.Hostname())
	}
	if u, err := url.Parse(cfg.BaseURL); err == nil && u.Hostname() != "" {
		cfg.MTLSDNSNames = appendUnique(cfg.MTLSDNSNames, u.Hostname())
	}

	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func (c ServerConfig) Validate() error {
	if c.DatabaseURL == "" {
		return errors.New("database_url (or VP_DATABASE_URL) is required")
	}
	if _, err := url.ParseRequestURI(c.BaseURL); err != nil {
		return fmt.Errorf("invalid base_url: %w", err)
	}
	if c.OIDC != nil && c.OIDC.Enabled {
		if c.OIDC.IssuerURL == "" || c.OIDC.ClientID == "" {
			return errors.New("oidc enabled but issuer_url or client_id is missing")
		}
	}
	if c.CloudflareAccess != nil && c.CloudflareAccess.Enabled {
		if c.CloudflareAccess.TeamDomain == "" || c.CloudflareAccess.Audience == "" {
			return errors.New("cloudflare_access enabled but team_domain or audience is missing")
		}
	}
	if c.OutboundProxy != nil {
		if err := ValidateOutboundProxyConfig(*c.OutboundProxy); err != nil {
			return err
		}
	}
	return nil
}

func (c ServerConfig) IsHTTPS() bool {
	u, err := url.Parse(c.BaseURL)
	return err == nil && strings.EqualFold(u.Scheme, "https")
}

func (c ServerConfig) RPID() string {
	u, err := url.Parse(c.BaseURL)
	if err != nil {
		return "localhost"
	}
	return u.Hostname()
}

func (c ServerConfig) SessionTTL() time.Duration {
	return time.Duration(c.SessionTTLHours) * time.Hour
}

// MasterEncryptionKey derives the 32-byte encryption key material seed used for
// encrypting the Root CA private key and persisted sensitive settings (such as OIDC secrets).
func (c ServerConfig) MasterSecret() string {
	if c.MasterKey != "" {
		return c.MasterKey
	}
	return c.DatabaseURL + "|" + c.TrustDomain
}

// RuntimeSettings represents server settings that can be modified dynamically via the Settings UI
// and persisted encrypted in PostgreSQL.
type RuntimeSettings struct {
	AllowRegistration         bool        `json:"allow_registration"`
	SessionTTLHours           int         `json:"session_ttl_hours"`
	SessionIdleTimeoutMinutes int         `json:"session_idle_timeout_minutes,omitempty"`
	StrictSessionBinding      bool        `json:"strict_session_binding,omitempty"`
	RequireStepUpAuth         bool        `json:"require_step_up_auth,omitempty"`
	StepUpWindowMinutes       int         `json:"step_up_window_minutes,omitempty"`
	RequireMFAForPrivileged   bool        `json:"require_mfa_for_privileged,omitempty"`
	RequireInteractivePTY     bool        `json:"require_interactive_pty,omitempty"`
	MaxPTYsPerUser            int         `json:"max_ptys_per_user,omitempty"`
	PTYIdleTimeoutMinutes     int         `json:"pty_idle_timeout_minutes,omitempty"`
	AgentCertTTLDays          int                 `json:"agent_cert_ttl_days"`
	OIDC                      OIDCConfig          `json:"oidc"`
	CloudflareAccess          CFAccessCfg         `json:"cloudflare_access"`
	OutboundProxy             OutboundProxyConfig `json:"outbound_proxy"`
}

// RuntimeSettingsFromConfig extracts editable runtime settings from a ServerConfig.
func (c ServerConfig) RuntimeSettings() RuntimeSettings {
	rs := RuntimeSettings{
		AllowRegistration:         c.AllowRegistration,
		SessionTTLHours:           c.SessionTTLHours,
		SessionIdleTimeoutMinutes: c.SessionIdleTimeoutMinutes,
		StrictSessionBinding:      c.StrictSessionBinding,
		RequireStepUpAuth:         c.RequireStepUpAuth,
		StepUpWindowMinutes:       c.StepUpWindowMinutes,
		RequireMFAForPrivileged:   c.RequireMFAForPrivileged,
		RequireInteractivePTY:     c.RequireInteractivePTY,
		MaxPTYsPerUser:            c.MaxPTYsPerUser,
		PTYIdleTimeoutMinutes:     c.PTYIdleTimeoutMinutes,
		AgentCertTTLDays:          c.AgentCertTTLDays,
		OIDC: OIDCConfig{
			Enabled:     false,
			DisplayName: "SSO (OIDC)",
			Scopes:      []string{"openid", "profile", "email"},
			GroupsClaim: "groups",
			AutoCreate:  true,
		},
		CloudflareAccess: CFAccessCfg{},
		OutboundProxy:    DefaultOutboundProxyConfig(),
	}
	if rs.SessionTTLHours <= 0 {
		rs.SessionTTLHours = 168
	}
	if rs.AgentCertTTLDays <= 0 {
		rs.AgentCertTTLDays = 14
	}
	if c.OIDC != nil {
		rs.OIDC = *c.OIDC
		if rs.OIDC.DisplayName == "" {
			rs.OIDC.DisplayName = "SSO (OIDC)"
		}
		if len(rs.OIDC.Scopes) == 0 {
			rs.OIDC.Scopes = []string{"openid", "profile", "email"}
		}
		if rs.OIDC.GroupsClaim == "" {
			rs.OIDC.GroupsClaim = "groups"
		}
	}
	if c.CloudflareAccess != nil {
		rs.CloudflareAccess = *c.CloudflareAccess
	}
	if c.OutboundProxy != nil {
		rs.OutboundProxy = NormalizeOutboundProxyConfig(*c.OutboundProxy)
	}
	return rs
}

func (c ServerConfig) AgentCertTTL() time.Duration {
	return time.Duration(c.AgentCertTTLDays) * 24 * time.Hour
}

func applyEnv(dst *string, key string) {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		*dst = v
	}
}

func splitCSV(v string) []string {
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func appendUnique(slice []string, item string) []string {
	for _, s := range slice {
		if strings.EqualFold(s, item) {
			return slice
		}
	}
	return append(slice, item)
}
