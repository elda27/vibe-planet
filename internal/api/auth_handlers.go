package api

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/elda27/vibe-planet/internal/auth"
	vpcrypto "github.com/elda27/vibe-planet/internal/crypto"
	"github.com/elda27/vibe-planet/internal/store"
	"github.com/elda27/vibe-planet/internal/version"
)

func (s *Server) handleAuthConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"oidc_enabled":       s.auth.OIDCEnabled(),
		"oidc_display_name":  s.auth.OIDCDisplayName(),
		"passkey_enabled":    true,
		"allow_registration": s.auth.AllowRegistration(),
		"cf_access_enabled":  s.auth.CFAccessEnabled(),
		"trust_domain":       s.cfg.TrustDomain,
		"mtls_public_url":    s.cfg.MTLSPublicURL,
		"agent_relay_url":    s.cfg.AgentRelayURL,
		"base_url":           s.cfg.BaseURL,
		"ca_algorithm":       s.ca.AlgorithmName(),
		"ca_post_quantum":    s.ca.IsPostQuantum(),
		"ca_fingerprint":     s.ca.FingerprintSHA256(),
		"server_version":     version.DisplayVersion(),
	})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	fullUser, err := s.sec.GetUserByID(r.Context(), p.User.ID)
	hasPassword := false
	if err == nil {
		hasPassword = fullUser.PasswordHash != ""
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user":         p.User,
		"auth_method":  p.AuthMethod,
		"session_id":   p.SessionID,
		"has_password": hasPassword,
	})
}

func (s *Server) handleUpdateProfile(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	var req struct {
		DisplayName string `json:"display_name"`
		Email       string `json:"email"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	displayName := strings.TrimSpace(req.DisplayName)
	if displayName == "" {
		displayName = p.User.Username
	}
	if len(displayName) > 80 {
		writeError(w, http.StatusBadRequest, "display_name must be 80 characters or fewer")
		return
	}
	email := strings.TrimSpace(req.Email)
	if len(email) > 200 {
		writeError(w, http.StatusBadRequest, "email is too long")
		return
	}
	updated, err := s.store.UpdateUserProfile(r.Context(), p.User.ID, displayName, email)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	s.store.RecordAudit(r.Context(), p.User.ID, "user", "profile.update", "user", p.User.ID, s.clientIP(r), nil)
	writeJSON(w, http.StatusOK, map[string]any{"user": updated})
}

func (s *Server) handleReauth(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	ip := s.clientIP(r)
	if !s.auth.AllowAttempt("reauth:"+p.User.ID+":"+ip, 10, 10*time.Minute) {
		slog.Warn("security: rate limit exceeded", "action", "reauth", "user_id", p.User.ID, "ip", ip)
		writeError(w, http.StatusTooManyRequests, "too many re-authentication attempts")
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	user, err := s.sec.GetUserByID(r.Context(), p.User.ID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if user.Disabled || user.PasswordHash == "" || !auth.VerifyPassword(user.PasswordHash, req.Password) {
		slog.Warn("security: step-up re-authentication failed", "user_id", p.User.ID, "ip", ip)
		s.recordAudit(r.Context(), p.User.ID, "user", "auth.reauth_failed", "session", p.SessionID, ip, nil)
		writeError(w, http.StatusUnauthorized, "re-authentication failed")
		return
	}
	s.auth.MarkSessionReauthenticated(p.SessionID)
	s.recordAudit(r.Context(), p.User.ID, "user", "auth.reauth", "session", p.SessionID, ip, map[string]any{"method": "password"})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if p.AuthMethod == "pat" {
		writeError(w, http.StatusForbidden, "personal access tokens cannot change passwords")
		return
	}
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	user, err := s.sec.GetUserByID(r.Context(), p.User.ID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if user.PasswordHash != "" {
		if !auth.VerifyPassword(user.PasswordHash, req.CurrentPassword) {
			slog.Warn("security: password change rejected due to incorrect current password", "user_id", p.User.ID, "ip", s.clientIP(r))
			writeError(w, http.StatusUnauthorized, "current password is incorrect")
			return
		}
	}
	if err := auth.ValidatePasswordPolicy(req.NewPassword, user.Username, user.Email); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.sec.UpdateUserPassword(r.Context(), p.User.ID, hash); err != nil {
		handleStoreErr(w, err)
		return
	}
	// Revoke all existing sessions on password change, disconnect active WSs, and rotate the current session cookie
	// so any compromised/stolen session tokens are immediately invalidated.
	_ = s.sec.DeleteAllUserSessions(r.Context(), p.User.ID)
	if s.hub != nil {
		s.hub.DisconnectUser(p.User.ID, "password changed")
	}
	if p.AuthMethod == "session" {
		_, _ = s.auth.IssueSession(w, r, user, "password")
	}
	s.recordAudit(r.Context(), p.User.ID, "user", "password.change", "user", p.User.ID, s.clientIP(r), nil)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if !s.auth.AllowRegistration() {
		writeError(w, http.StatusForbidden, "self-registration is disabled")
		return
	}
	if !s.auth.AllowAttempt("register:"+s.clientIP(r), 10, 15*time.Minute) {
		slog.Warn("security: rate limit exceeded", "action", "register", "ip", s.clientIP(r))
		writeError(w, http.StatusTooManyRequests, "too many registration attempts")
		return
	}
	var req struct {
		Username    string `json:"username"`
		Email       string `json:"email"`
		DisplayName string `json:"display_name"`
		Password    string `json:"password"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	username := auth.NormalizeUsername(req.Username)
	if !auth.ValidUsername(username) {
		writeError(w, http.StatusBadRequest, "username must be 2-49 lowercase alphanumeric/._- characters")
		return
	}
	if err := auth.ValidatePasswordPolicy(req.Password, username, strings.TrimSpace(req.Email)); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	user, err := s.sec.CreateUser(r.Context(), store.User{
		Username:     username,
		Email:        strings.TrimSpace(req.Email),
		DisplayName:  strings.TrimSpace(req.DisplayName),
		PasswordHash: hash,
		Role:         "member",
	})
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if _, err := s.auth.IssueSession(w, r, user, "password"); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create session")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"user": user})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	if !s.auth.AllowAttempt("login:ip:"+ip, 25, 10*time.Minute) {
		slog.Warn("security: rate limit exceeded", "action", "login_ip", "ip", ip)
		writeError(w, http.StatusTooManyRequests, "too many login attempts; try again later")
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	username := auth.NormalizeUsername(req.Username)
	if username == "" || req.Password == "" {
		writeError(w, http.StatusBadRequest, "username and password are required")
		return
	}
	if !s.auth.AllowAttempt("login:user:"+username, 12, 10*time.Minute) {
		slog.Warn("security: rate limit exceeded", "action", "login_user", "username", username, "ip", ip)
		writeError(w, http.StatusTooManyRequests, "account temporarily rate-limited")
		return
	}
	user, err := s.sec.GetUserByUsername(r.Context(), username)
	pwOK := false
	if err == nil && !user.Disabled && user.PasswordHash != "" {
		pwOK = auth.VerifyPassword(user.PasswordHash, req.Password)
	} else {
		// Equalize Argon2id timing for unknown/disabled accounts to prevent user enumeration
		_ = auth.VerifyPassword(auth.DummyPasswordHash, req.Password)
	}
	if err != nil || user.Disabled || user.PasswordHash == "" || !pwOK {
		slog.Warn("security: login failed", "username", username, "ip", ip)
		if err == nil && user.ID != "" {
			s.recordAudit(r.Context(), user.ID, "user", "auth.login_failed", "user", user.ID, ip, map[string]any{"method": "password", "disabled": user.Disabled})
		}
		writeError(w, http.StatusUnauthorized, "invalid username or password")
		return
	}
	if _, err := s.auth.IssueSession(w, r, user, "password"); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create session")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": user})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if !s.auth.ValidSameOrigin(r) {
		slog.Warn("security: csrf origin check failed", "method", r.Method, "path", r.URL.Path, "ip", s.clientIP(r), "origin", r.Header.Get("Origin"))
		writeError(w, http.StatusForbidden, "cross-origin request blocked")
		return
	}
	s.auth.ClearSession(w, r)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleOIDCLogin(w http.ResponseWriter, r *http.Request) {
	if !s.auth.OIDCEnabled() {
		writeError(w, http.StatusNotFound, "OIDC is not enabled")
		return
	}
	if !s.auth.AllowAttempt("oidc:"+s.clientIP(r), 20, 5*time.Minute) {
		writeError(w, http.StatusTooManyRequests, "too many OIDC attempts")
		return
	}
	target, err := s.auth.BeginOIDCLogin(w, r)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to start OIDC login")
		return
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (s *Server) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	if !s.auth.OIDCEnabled() {
		writeError(w, http.StatusNotFound, "OIDC is not enabled")
		return
	}
	if _, err := s.auth.CompleteOIDCLogin(w, r); err != nil {
		slog.Warn("security: oidc login failed", "ip", s.clientIP(r), "error", err)
		http.Redirect(w, r, auth.SanitizePostAuthRedirect("/login?auth_error=oidc"), http.StatusSeeOther)
		return
	}
	next := auth.SanitizePostAuthRedirect(r.URL.Query().Get("next"))
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) handlePasskeyLoginBegin(w http.ResponseWriter, r *http.Request) {
	if !s.auth.AllowAttempt("passkey-login:"+s.clientIP(r), 20, 5*time.Minute) {
		writeError(w, http.StatusTooManyRequests, "too many passkey login attempts")
		return
	}
	var req struct {
		Username string `json:"username"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	opts, err := s.auth.BeginPasskeyLogin(w, r, req.Username)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to begin passkey login")
		return
	}
	writeJSON(w, http.StatusOK, opts)
}

func (s *Server) handlePasskeyLoginFinish(w http.ResponseWriter, r *http.Request) {
	user, err := s.auth.FinishPasskeyLogin(w, r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": user})
}

func (s *Server) handlePasskeyRegisterBegin(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	var req struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	opts, err := s.auth.BeginPasskeyRegistration(w, r, p.User.ID, strings.TrimSpace(req.Name))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to start passkey registration")
		return
	}
	writeJSON(w, http.StatusOK, opts)
}

func (s *Server) handlePasskeyRegisterFinish(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	rec, err := s.auth.FinishPasskeyRegistration(w, r, p.User.ID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, rec)
}

func (s *Server) handleListPasskeys(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	items, err := s.store.ListPasskeys(r.Context(), p.User.ID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"passkeys": items})
}

func (s *Server) handleDeletePasskey(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	id := r.PathValue("id")
	if err := s.store.DeletePasskey(r.Context(), p.User.ID, id); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.store.RecordAudit(r.Context(), p.User.ID, "user", "passkey.delete", "passkey", id, s.clientIP(r), nil)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	items, err := s.sec.ListSessions(r.Context(), p.User.ID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": items, "current_session_id": p.SessionID})
}

func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	id := r.PathValue("id")
	if err := s.sec.DeleteSessionByID(r.Context(), p.User.ID, id); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.auth.NotifySessionRevoked(p.User.ID, id)
	s.recordAudit(r.Context(), p.User.ID, "user", "session.revoke", "session", id, s.clientIP(r), nil)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRevokeAllSessions(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if err := s.sec.DeleteAllUserSessions(r.Context(), p.User.ID); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.auth.ClearSession(w, r)
	s.auth.NotifySessionRevoked(p.User.ID, "")
	s.recordAudit(r.Context(), p.User.ID, "user", "sessions.revoke_all", "user", p.User.ID, s.clientIP(r), nil)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleListPATs(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	items, err := s.sec.ListPATs(r.Context(), p.User.ID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": items})
}

var validPATScopes = map[string]bool{
	"workspace:read":  true,
	"workspace:write": true,
	"tasks:write":     true,
	"agents:manage":   true,
	"mcp:access":      true,
}

func (s *Server) handleCreatePAT(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if p.AuthMethod == "pat" {
		writeError(w, http.StatusForbidden, "personal access tokens cannot create other tokens")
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
		Name          string   `json:"name"`
		Scopes        []string `json:"scopes"`
		ExpiresInDays int      `json:"expires_in_days"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "token name is required")
		return
	}
	if len(req.Scopes) == 0 {
		req.Scopes = []string{"workspace:read", "workspace:write", "tasks:write", "agents:manage", "mcp:access"}
	} else {
		cleaned := make([]string, 0, len(req.Scopes))
		seen := make(map[string]bool, len(req.Scopes))
		for _, sc := range req.Scopes {
			sc = strings.TrimSpace(sc)
			if !validPATScopes[sc] {
				writeError(w, http.StatusBadRequest, "invalid PAT scope: "+sc)
				return
			}
			if !seen[sc] {
				seen[sc] = true
				cleaned = append(cleaned, sc)
			}
		}
		req.Scopes = cleaned
	}
	rawTok, err := vpcrypto.RandomToken("vpt_", 32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate token")
		return
	}
	var exp *time.Time
	if req.ExpiresInDays > 0 {
		t := time.Now().UTC().AddDate(0, 0, req.ExpiresInDays)
		exp = &t
	}
	pat, err := s.sec.CreatePAT(r.Context(), p.User.ID, name, vpcrypto.SHA256Hex(rawTok), rawTok[:12], req.Scopes, exp)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	s.recordAudit(r.Context(), p.User.ID, "user", "pat.create", "pat", pat.ID, s.clientIP(r), map[string]any{"name": name})
	writeJSON(w, http.StatusCreated, map[string]any{
		"token":  pat,
		"secret": rawTok,
	})
}

func (s *Server) handleDeletePAT(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	id := r.PathValue("id")
	if err := s.sec.DeletePAT(r.Context(), p.User.ID, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "token not found")
			return
		}
		handleStoreErr(w, err)
		return
	}
	s.recordAudit(r.Context(), p.User.ID, "user", "pat.delete", "pat", id, s.clientIP(r), nil)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleListAuditLogs(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	logs, err := s.sec.ListAuditLogs(r.Context(), p.User.ID, 100)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"audit_logs": logs})
}
