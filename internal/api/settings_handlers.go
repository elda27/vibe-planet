package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/config"
)

type oidcSettingsResponse struct {
	Enabled         bool     `json:"enabled"`
	DisplayName     string   `json:"display_name"`
	IssuerURL       string   `json:"issuer_url"`
	ClientID        string   `json:"client_id"`
	ClientSecretSet bool     `json:"client_secret_set"`
	Scopes          []string `json:"scopes"`
	AdminGroups     []string `json:"admin_groups"`
	AllowedGroups   []string `json:"allowed_groups"`
	GroupsClaim     string   `json:"groups_claim"`
	AutoCreate      bool     `json:"auto_create"`
	CallbackURL     string   `json:"callback_url"`
	InitError       string   `json:"init_error,omitempty"`
}

type cfAccessSettingsResponse struct {
	Enabled    bool   `json:"enabled"`
	TeamDomain string `json:"team_domain"`
	Audience   string `json:"audience"`
	AutoLogin  bool   `json:"auto_login"`
}

type serverSettingsResponse struct {
	CanEdit           bool                     `json:"can_edit"`
	DBOverride        bool                     `json:"db_override"`
	AllowRegistration bool                     `json:"allow_registration"`
	SessionTTLHours   int                      `json:"session_ttl_hours"`
	AgentCertTTLDays  int                      `json:"agent_cert_ttl_days"`
	OIDC              oidcSettingsResponse     `json:"oidc"`
	CloudflareAccess  cfAccessSettingsResponse `json:"cloudflare_access"`
	System            map[string]any           `json:"system"`
}

func (s *Server) buildServerSettingsResponse(isAdmin bool) serverSettingsResponse {
	rs, dbOverride := s.auth.RuntimeSettings()
	callbackURL := strings.TrimRight(s.cfg.BaseURL, "/") + "/api/v1/auth/oidc/callback"

	resp := serverSettingsResponse{
		CanEdit:           isAdmin,
		DBOverride:        dbOverride,
		AllowRegistration: rs.AllowRegistration,
		SessionTTLHours:   rs.SessionTTLHours,
		AgentCertTTLDays:  rs.AgentCertTTLDays,
		OIDC: oidcSettingsResponse{
			Enabled:         rs.OIDC.Enabled,
			DisplayName:     rs.OIDC.DisplayName,
			ClientSecretSet: rs.OIDC.ClientSecret != "",
			CallbackURL:     callbackURL,
			AutoCreate:      rs.OIDC.AutoCreate,
		},
		CloudflareAccess: cfAccessSettingsResponse{
			Enabled:   rs.CloudflareAccess.Enabled,
			AutoLogin: rs.CloudflareAccess.AutoLogin,
		},
		System: map[string]any{
			"base_url":        s.cfg.BaseURL,
			"trust_domain":    s.cfg.TrustDomain,
			"mtls_public_url": s.cfg.MTLSPublicURL,
			"agent_relay_url": s.cfg.AgentRelayURL,
			"ca_algorithm":    s.ca.AlgorithmName(),
			"ca_post_quantum": s.ca.IsPostQuantum(),
			"ca_fingerprint":  s.ca.FingerprintSHA256(),
		},
	}

	if isAdmin {
		resp.OIDC.IssuerURL = rs.OIDC.IssuerURL
		resp.OIDC.ClientID = rs.OIDC.ClientID
		resp.OIDC.Scopes = rs.OIDC.Scopes
		resp.OIDC.AdminGroups = rs.OIDC.AdminGroups
		resp.OIDC.AllowedGroups = rs.OIDC.AllowedGroups
		resp.OIDC.GroupsClaim = rs.OIDC.GroupsClaim
		resp.OIDC.InitError = s.auth.OIDCInitError()
		resp.CloudflareAccess.TeamDomain = rs.CloudflareAccess.TeamDomain
		resp.CloudflareAccess.Audience = rs.CloudflareAccess.Audience
	}

	return resp
}

func (s *Server) handleGetServerSettings(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	writeJSON(w, http.StatusOK, s.buildServerSettingsResponse(p.User.Role == "admin"))
}

func (s *Server) handleUpdateServerSettings(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if p.AuthMethod == "pat" {
		writeError(w, http.StatusForbidden, "personal access tokens cannot modify server settings")
		return
	}
	if p.User.Role != "admin" {
		writeError(w, http.StatusForbidden, "admin role is required to modify server settings")
		return
	}
	if err := s.auth.RequirePrivilegedMFA(p); err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	if err := s.auth.RequireRecentReauth(p); err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}

	var req struct {
		AllowRegistration *bool `json:"allow_registration"`
		SessionTTLHours   *int  `json:"session_ttl_hours"`
		AgentCertTTLDays  *int  `json:"agent_cert_ttl_days"`
		OIDC              *struct {
			Enabled           bool     `json:"enabled"`
			DisplayName       string   `json:"display_name"`
			IssuerURL         string   `json:"issuer_url"`
			ClientID          string   `json:"client_id"`
			ClientSecret      string   `json:"client_secret"`
			ClearClientSecret bool     `json:"clear_client_secret"`
			Scopes            []string `json:"scopes"`
			AdminGroups       []string `json:"admin_groups"`
			AllowedGroups     []string `json:"allowed_groups"`
			GroupsClaim       string   `json:"groups_claim"`
			AutoCreate        bool     `json:"auto_create"`
		} `json:"oidc"`
		CloudflareAccess *struct {
			Enabled    bool   `json:"enabled"`
			TeamDomain string `json:"team_domain"`
			Audience   string `json:"audience"`
			AutoLogin  bool   `json:"auto_login"`
		} `json:"cloudflare_access"`
	}
	if !readJSON(w, r, &req) {
		return
	}

	cur, _ := s.auth.RuntimeSettings()
	next := cur

	if req.AllowRegistration != nil {
		next.AllowRegistration = *req.AllowRegistration
	}
	if req.SessionTTLHours != nil {
		next.SessionTTLHours = *req.SessionTTLHours
	}
	if req.AgentCertTTLDays != nil {
		next.AgentCertTTLDays = *req.AgentCertTTLDays
	}

	if req.OIDC != nil {
		secret := cur.OIDC.ClientSecret
		if req.OIDC.ClearClientSecret {
			secret = ""
		} else if strings.TrimSpace(req.OIDC.ClientSecret) != "" {
			secret = strings.TrimSpace(req.OIDC.ClientSecret)
		}
		next.OIDC = config.OIDCConfig{
			Enabled:       req.OIDC.Enabled,
			DisplayName:   req.OIDC.DisplayName,
			IssuerURL:     req.OIDC.IssuerURL,
			ClientID:      req.OIDC.ClientID,
			ClientSecret:  secret,
			Scopes:        req.OIDC.Scopes,
			AdminGroups:   req.OIDC.AdminGroups,
			AllowedGroups: req.OIDC.AllowedGroups,
			GroupsClaim:   req.OIDC.GroupsClaim,
			AutoCreate:    req.OIDC.AutoCreate,
		}
	}

	if req.CloudflareAccess != nil {
		next.CloudflareAccess = config.CFAccessCfg{
			Enabled:    req.CloudflareAccess.Enabled,
			TeamDomain: req.CloudflareAccess.TeamDomain,
			Audience:   req.CloudflareAccess.Audience,
			AutoLogin:  req.CloudflareAccess.AutoLogin,
		}
	}

	if err := s.auth.ApplyRuntimeSettings(r.Context(), next, p.User.Username); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	s.recordAudit(r.Context(), p.User.ID, "user", "settings.server.update", "system_settings", "runtime_settings", s.clientIP(r), map[string]any{
		"oidc_enabled":        next.OIDC.Enabled,
		"cf_access_enabled":   next.CloudflareAccess.Enabled,
		"allow_registration":  next.AllowRegistration,
		"session_ttl_hours":   next.SessionTTLHours,
		"agent_cert_ttl_days": next.AgentCertTTLDays,
	})

	writeJSON(w, http.StatusOK, s.buildServerSettingsResponse(true))
}

func (s *Server) handleResetServerSettings(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if p.AuthMethod == "pat" {
		writeError(w, http.StatusForbidden, "personal access tokens cannot reset server settings")
		return
	}
	if p.User.Role != "admin" {
		writeError(w, http.StatusForbidden, "admin role is required to reset server settings")
		return
	}
	if err := s.auth.RequirePrivilegedMFA(p); err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	if err := s.auth.RequireRecentReauth(p); err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	if err := s.auth.ResetRuntimeSettings(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(r.Context(), p.User.ID, "user", "settings.server.reset", "system_settings", "runtime_settings", s.clientIP(r), nil)
	writeJSON(w, http.StatusOK, s.buildServerSettingsResponse(true))
}

func (s *Server) handleTestOIDC(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if p.AuthMethod == "pat" {
		writeError(w, http.StatusForbidden, "personal access tokens cannot test OIDC discovery")
		return
	}
	if p.User.Role != "admin" {
		writeError(w, http.StatusForbidden, "admin role is required to test OIDC discovery")
		return
	}
	var req struct {
		IssuerURL string `json:"issuer_url"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	info, err := auth.DiscoverOIDCWithOptions(ctx, req.IssuerURL, s.cfg.AllowInsecureOIDC)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"discovery": info,
	})
}
