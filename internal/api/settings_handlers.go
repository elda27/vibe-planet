package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/config"
	"github.com/elda27/vibe-planet/internal/netproxy"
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

type serviceProxySettingsResponse struct {
	Mode        string `json:"mode"`
	ProxyURL    string `json:"proxy_url,omitempty"`
	Username    string `json:"username,omitempty"`
	PasswordSet bool   `json:"password_set"`
}

type outboundProxySettingsResponse struct {
	Mode        string                       `json:"mode"`
	HTTPProxy   string                       `json:"http_proxy,omitempty"`
	HTTPSProxy  string                       `json:"https_proxy,omitempty"`
	NoProxy     []string                     `json:"no_proxy,omitempty"`
	Username    string                       `json:"username,omitempty"`
	PasswordSet bool                         `json:"password_set"`
	WebPush     serviceProxySettingsResponse `json:"web_push"`
	GitHub      serviceProxySettingsResponse `json:"github"`
	OIDC        serviceProxySettingsResponse `json:"oidc"`
	CFAccess    serviceProxySettingsResponse `json:"cf_access"`
}

type serverSettingsResponse struct {
	CanEdit           bool                          `json:"can_edit"`
	DBOverride        bool                          `json:"db_override"`
	AllowRegistration bool                          `json:"allow_registration"`
	SessionTTLHours   int                           `json:"session_ttl_hours"`
	AgentCertTTLDays  int                           `json:"agent_cert_ttl_days"`
	OIDC              oidcSettingsResponse          `json:"oidc"`
	CloudflareAccess  cfAccessSettingsResponse      `json:"cloudflare_access"`
	OutboundProxy     outboundProxySettingsResponse `json:"outbound_proxy"`
	System            map[string]any                `json:"system"`
}

func buildOutboundProxySettingsResponse(cfg config.OutboundProxyConfig, isAdmin bool) outboundProxySettingsResponse {
	norm := config.NormalizeOutboundProxyConfig(cfg)
	buildSvc := func(ov config.ServiceProxyOverride) serviceProxySettingsResponse {
		r := serviceProxySettingsResponse{Mode: ov.Mode}
		if isAdmin {
			r.ProxyURL = ov.ProxyURL
			r.Username = ov.Username
			r.PasswordSet = ov.Password != ""
		}
		return r
	}
	res := outboundProxySettingsResponse{
		Mode:     norm.Mode,
		WebPush:  buildSvc(norm.WebPush),
		GitHub:   buildSvc(norm.GitHub),
		OIDC:     buildSvc(norm.OIDC),
		CFAccess: buildSvc(norm.CFAccess),
	}
	if isAdmin {
		res.HTTPProxy = norm.HTTPProxy
		res.HTTPSProxy = norm.HTTPSProxy
		if len(norm.NoProxy) > 0 {
			res.NoProxy = append([]string(nil), norm.NoProxy...)
		} else {
			res.NoProxy = []string{}
		}
		res.Username = norm.Username
		res.PasswordSet = norm.Password != ""
	}
	return res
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
		OutboundProxy: buildOutboundProxySettingsResponse(rs.OutboundProxy, isAdmin),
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

type serviceProxyUpdateRequest struct {
	Mode          string `json:"mode"`
	ProxyURL      string `json:"proxy_url"`
	Username      string `json:"username"`
	Password      string `json:"password"`
	ClearPassword bool   `json:"clear_password"`
}

type outboundProxyUpdateRequest struct {
	Mode          string                     `json:"mode"`
	HTTPProxy     string                     `json:"http_proxy"`
	HTTPSProxy    string                     `json:"https_proxy"`
	NoProxy       []string                   `json:"no_proxy"`
	Username      string                     `json:"username"`
	Password      string                     `json:"password"`
	ClearPassword bool                       `json:"clear_password"`
	WebPush       *serviceProxyUpdateRequest `json:"web_push"`
	GitHub        *serviceProxyUpdateRequest `json:"github"`
	OIDC          *serviceProxyUpdateRequest `json:"oidc"`
	CFAccess      *serviceProxyUpdateRequest `json:"cf_access"`
}

func mergeServiceProxyUpdate(cur config.ServiceProxyOverride, req *serviceProxyUpdateRequest) config.ServiceProxyOverride {
	if req == nil {
		return cur
	}
	cleanURL, embUser, embPass, hasEmb := config.StripProxyURLCredentials(req.ProxyURL)
	user := strings.TrimSpace(req.Username)
	if user == "" && hasEmb {
		user = embUser
	}
	pass := cur.Password
	if req.ClearPassword {
		pass = ""
	} else if req.Password != "" {
		pass = req.Password
	} else if hasEmb && embPass != "" {
		pass = embPass
	}
	return config.ServiceProxyOverride{
		Mode:     req.Mode,
		ProxyURL: cleanURL,
		Username: user,
		Password: pass,
	}
}

func mergeOutboundProxyUpdate(cur config.OutboundProxyConfig, req *outboundProxyUpdateRequest) config.OutboundProxyConfig {
	if req == nil {
		return cur
	}
	cleanHTTPS, uHTTPS, pHTTPS, hasHTTPS := config.StripProxyURLCredentials(req.HTTPSProxy)
	cleanHTTP, uHTTP, pHTTP, hasHTTP := config.StripProxyURLCredentials(req.HTTPProxy)
	user := strings.TrimSpace(req.Username)
	if user == "" {
		if hasHTTPS && uHTTPS != "" {
			user = uHTTPS
		} else if hasHTTP && uHTTP != "" {
			user = uHTTP
		}
	}
	pass := cur.Password
	if req.ClearPassword {
		pass = ""
	} else if req.Password != "" {
		pass = req.Password
	} else if hasHTTPS && pHTTPS != "" {
		pass = pHTTPS
	} else if hasHTTP && pHTTP != "" {
		pass = pHTTP
	}

	next := config.OutboundProxyConfig{
		Mode:       req.Mode,
		HTTPProxy:  cleanHTTP,
		HTTPSProxy: cleanHTTPS,
		NoProxy:    req.NoProxy,
		Username:   user,
		Password:   pass,
		WebPush:    mergeServiceProxyUpdate(cur.WebPush, req.WebPush),
		GitHub:     mergeServiceProxyUpdate(cur.GitHub, req.GitHub),
		OIDC:       mergeServiceProxyUpdate(cur.OIDC, req.OIDC),
		CFAccess:   mergeServiceProxyUpdate(cur.CFAccess, req.CFAccess),
	}
	return config.NormalizeOutboundProxyConfig(next)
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
		OutboundProxy *outboundProxyUpdateRequest `json:"outbound_proxy"`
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

	if req.OutboundProxy != nil {
		next.OutboundProxy = mergeOutboundProxyUpdate(cur.OutboundProxy, req.OutboundProxy)
	}

	if err := s.auth.ApplyRuntimeSettings(r.Context(), next, p.User.Username); err != nil {
		writeError(w, http.StatusBadRequest, netproxy.RedactError(err))
		return
	}

	s.recordAudit(r.Context(), p.User.ID, "user", "settings.server.update", "system_settings", "runtime_settings", s.clientIP(r), map[string]any{
		"oidc_enabled":          next.OIDC.Enabled,
		"cf_access_enabled":     next.CloudflareAccess.Enabled,
		"allow_registration":    next.AllowRegistration,
		"session_ttl_hours":     next.SessionTTLHours,
		"agent_cert_ttl_days":   next.AgentCertTTLDays,
		"outbound_proxy_mode":   next.OutboundProxy.Mode,
		"web_push_proxy_mode":   next.OutboundProxy.WebPush.Mode,
		"github_proxy_mode":     next.OutboundProxy.GitHub.Mode,
		"oidc_proxy_mode":       next.OutboundProxy.OIDC.Mode,
		"cf_access_proxy_mode":  next.OutboundProxy.CFAccess.Mode,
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
	info, err := auth.DiscoverOIDCWithProxy(ctx, req.IssuerURL, s.cfg.AllowInsecureOIDC, s.auth.ProxyManager())
	if err != nil {
		writeError(w, http.StatusBadRequest, netproxy.RedactError(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"discovery": info,
	})
}

func (s *Server) handleTestProxy(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if p.AuthMethod == "pat" {
		writeError(w, http.StatusForbidden, "personal access tokens cannot test outbound proxy")
		return
	}
	if p.User.Role != "admin" {
		writeError(w, http.StatusForbidden, "admin role is required to test outbound proxy")
		return
	}

	var req struct {
		Service       string                      `json:"service"`
		TargetURL     string                      `json:"target_url"`
		OutboundProxy *outboundProxyUpdateRequest `json:"outbound_proxy"`
	}
	if !readJSONLimit(w, r, &req, 64*1024) {
		return
	}

	cur, _ := s.auth.RuntimeSettings()
	testCfg := cur.OutboundProxy
	if req.OutboundProxy != nil {
		testCfg = mergeOutboundProxyUpdate(cur.OutboundProxy, req.OutboundProxy)
	}
	if err := config.ValidateOutboundProxyConfig(testCfg); err != nil {
		writeError(w, http.StatusBadRequest, netproxy.RedactError(err))
		return
	}

	svcName := strings.ToLower(strings.TrimSpace(req.Service))
	if svcName == "" {
		svcName = string(netproxy.ServiceWebPush)
	}

	var svc netproxy.Service
	var policy netproxy.TargetPolicy
	defaultTarget := ""
	switch svcName {
	case string(netproxy.ServiceWebPush):
		svc = netproxy.ServiceWebPush
		policy = netproxy.StrictExternalPolicy(443)
		defaultTarget = "https://fcm.googleapis.com"
	case string(netproxy.ServiceGitHub):
		svc = netproxy.ServiceGitHub
		policy = netproxy.StrictExternalPolicy(0)
		defaultTarget = "https://api.github.com"
	case string(netproxy.ServiceOIDC):
		svc = netproxy.ServiceOIDC
		policy = netproxy.OIDCPolicy(s.cfg.AllowInsecureOIDC)
		defaultTarget = cur.OIDC.IssuerURL
	case string(netproxy.ServiceCFAccess):
		svc = netproxy.ServiceCFAccess
		policy = netproxy.OIDCPolicy(false)
		defaultTarget = cur.CloudflareAccess.TeamDomain
	default:
		writeError(w, http.StatusBadRequest, "invalid service (expected web_push, github, oidc, or cf_access)")
		return
	}

	targetRaw := strings.TrimSpace(req.TargetURL)
	if targetRaw == "" {
		targetRaw = strings.TrimSpace(defaultTarget)
	}
	if targetRaw == "" {
		writeError(w, http.StatusBadRequest, "target_url is required for this service")
		return
	}
	parsedTarget, err := url.Parse(targetRaw)
	if err != nil || parsedTarget.Host == "" {
		writeError(w, http.StatusBadRequest, "invalid target_url")
		return
	}
	if err := policy.ValidateTargetURL(parsedTarget); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	resolvedProxy, err := netproxy.ResolveFromConfig(testCfg, svc, parsedTarget)
	if err != nil {
		writeError(w, http.StatusBadRequest, netproxy.RedactError(err))
		return
	}

	route := "direct"
	redactedProxy := ""
	if resolvedProxy != nil {
		route = "proxy"
		redactedProxy = netproxy.RedactProxyDisplay(resolvedProxy)
	}

	tr := netproxy.NewSafeTransport(netproxy.SafeTransportOptions{
		Service:         svc,
		StaticConfig:    &testCfg,
		Policy:          policy,
		TLSClientConfig: s.proxyTestTLSConfig,
		DialTimeout:     6 * time.Second,
	})
	defer tr.CloseIdleConnections()

	client := &http.Client{
		Timeout:   8 * time.Second,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	probeCtx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	probeReq, err := http.NewRequestWithContext(probeCtx, http.MethodHead, parsedTarget.String(), nil)
	if err != nil {
		writeError(w, http.StatusBadRequest, "failed to construct probe request")
		return
	}
	probeReq.Header.Set("User-Agent", "vibe-planet-proxy-check")

	start := time.Now()
	resp, err := client.Do(probeReq)
	latencyMS := time.Since(start).Milliseconds()
	if err != nil {
		safeErr := netproxy.RedactError(err)
		authReq := strings.Contains(strings.ToLower(safeErr), "proxy authentication required") ||
			strings.Contains(safeErr, "407")
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":                  false,
			"service":             svcName,
			"target_url":          parsedTarget.String(),
			"route":               route,
			"proxy_url":           redactedProxy,
			"proxy_auth_required": authReq,
			"latency_ms":          latencyMS,
			"error":               safeErr,
		})
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()

	if resp.StatusCode == http.StatusProxyAuthRequired {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":                  false,
			"service":             svcName,
			"target_url":          parsedTarget.String(),
			"route":               route,
			"proxy_url":           redactedProxy,
			"status_code":         resp.StatusCode,
			"proxy_auth_required": true,
			"latency_ms":          latencyMS,
			"error":               errors.New("proxy authentication required (HTTP 407)").Error(),
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                  true,
		"service":             svcName,
		"target_url":          parsedTarget.String(),
		"route":               route,
		"proxy_url":           redactedProxy,
		"status_code":         resp.StatusCode,
		"proxy_auth_required": false,
		"latency_ms":          latencyMS,
	})
}
