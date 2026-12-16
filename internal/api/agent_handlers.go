package api

import (
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/elda27/vibe-planet/internal/auth"
	vpcrypto "github.com/elda27/vibe-planet/internal/crypto"
	"github.com/elda27/vibe-planet/internal/store"
	"github.com/elda27/vibe-planet/internal/version"
	"github.com/google/uuid"
)

func (s *Server) handleGetCACert(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/x-pem-file")
	w.Header().Set("Content-Disposition", `inline; filename="vibe-planet-ca.crt"`)
	_, _ = w.Write(s.ca.CertPEM)
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func sanitizeAgentName(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	if len(s) > 80 {
		s = s[:80]
	}
	return s
}

func buildEnrollmentCommands(relayURL, mtlsURL, caSHA, name, rawTok string) (foregroundCmd, daemonCmd string) {
	enrollCmd := fmt.Sprintf("vibe-planet-agent enroll --server %s --mtls-server %s --ca-sha256 %s --name %s --token %s",
		shellSingleQuote(relayURL), shellSingleQuote(mtlsURL), caSHA, shellSingleQuote(name), rawTok)
	return enrollCmd + " && vibe-planet-agent run", enrollCmd + " && vibe-planet-agent service install"
}

// handleCreateEnrollmentToken generates a one-time short-lived enrollment token and
// zero-friction copy-pasteable pairing commands for the user's machine.
func (s *Server) handleCreateEnrollmentToken(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if err := s.auth.RequirePrivilegedMFA(p); err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	if err := s.auth.RequireRecentReauth(p); err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	var req struct {
		Name         string   `json:"name"`
		AllowedRoots []string `json:"allowed_roots"`
		TTLMinutes   int      `json:"ttl_minutes"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	name := sanitizeAgentName(req.Name)
	if name == "" {
		name = "devbox-" + time.Now().UTC().Format("0102-1504")
	}
	ttl := 15 * time.Minute
	if req.TTLMinutes > 0 && req.TTLMinutes <= 1440 {
		ttl = time.Duration(req.TTLMinutes) * time.Minute
	}

	rawTok, err := vpcrypto.RandomToken("vpe_", 32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "generate enrollment token")
		return
	}
	rec, err := s.sec.CreateEnrollmentToken(r.Context(), p.User.ID, name, vpcrypto.SHA256Hex(rawTok), req.AllowedRoots, ttl)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	s.recordAudit(r.Context(), p.User.ID, "user", "agent.enrollment_token.create", "enrollment_token", rec.ID, s.clientIP(r), map[string]any{"name": name})

	relayURL := s.cfg.AgentRelayURL
	if relayURL == "" {
		relayURL = s.cfg.MTLSPublicURL
	}
	if relayURL == "" {
		relayURL = s.cfg.BaseURL
	}
	caSHA := s.ca.FingerprintSHA256()

	cmd, daemonCmd := buildEnrollmentCommands(relayURL, s.cfg.MTLSPublicURL, caSHA, name, rawTok)

	writeJSON(w, http.StatusCreated, map[string]any{
		"enrollment":     rec,
		"token":          rawTok,
		"command":        cmd,
		"daemon_command": daemonCmd,
		"mtls_endpoint":  s.cfg.MTLSPublicURL,
		"server_url":     relayURL,
		"ca_sha256":      caSHA,
		"ca_algorithm":   s.ca.AlgorithmName(),
	})
}

func (s *Server) handleListEnrollmentTokens(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	items, err := s.store.ListEnrollmentTokens(r.Context(), p.User.ID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": items})
}

// handleAgentEnroll consumes a one-time enrollment token, validates the agent's locally generated CSR,
// signs an X.509 client certificate bound to (owner_user_id, agent_id) via SPIFFE SAN URI,
// and returns the certificate + CA bundle. Zero manual cert ops required!
func (s *Server) handleAgentEnroll(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	if !s.auth.AllowAttempt("agent-enroll:"+ip, 15, 10*time.Minute) {
		slog.Warn("security: rate limit exceeded", "action", "agent_enroll", "ip", ip)
		writeError(w, http.StatusTooManyRequests, "too many enrollment attempts")
		return
	}
	var req struct {
		Token        string   `json:"token"`
		Name         string   `json:"name"`
		Hostname     string   `json:"hostname"`
		OS           string   `json:"os"`
		Arch         string   `json:"arch"`
		Version      string   `json:"version"`
		BinarySHA256 string   `json:"binary_sha256"`
		Providers    []string `json:"providers"`
		AllowedRoots []string `json:"allowed_roots"`
		CSRPEM       string   `json:"csr_pem"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Token == "" || req.CSRPEM == "" {
		writeError(w, http.StatusBadRequest, "token and csr_pem are required")
		return
	}
	if !strings.HasPrefix(req.Token, "vpe_") || len(req.Token) < 20 {
		slog.Warn("security: malformed enrollment token rejected", "ip", ip)
		writeError(w, http.StatusUnauthorized, "enrollment token is invalid, expired, or already used")
		return
	}

	agentID := uuid.NewString()
	tokRec, err := s.sec.ConsumeEnrollmentToken(r.Context(), vpcrypto.SHA256Hex(req.Token), agentID)
	if err != nil {
		slog.Warn("security: enrollment token rejected", "ip", ip)
		writeError(w, http.StatusUnauthorized, "enrollment token is invalid, expired, or already used")
		return
	}

	certPEM, ident, err := s.ca.SignAgentCSR([]byte(req.CSRPEM), tokRec.OwnerUserID, agentID, s.auth.AgentCertTTL())
	if err != nil {
		slog.Warn("security: invalid agent CSR rejected", "ip", ip, "error", err)
		writeError(w, http.StatusBadRequest, "invalid CSR: "+err.Error())
		return
	}

	name := sanitizeAgentName(req.Name)
	if name == "" {
		name = tokRec.Name
	}
	// If the enrollment token specifies allowed_roots, enforce them and never allow
	// the enrolling client to widen the token's root restrictions.
	roots := tokRec.AllowedRoots
	if len(roots) == 0 {
		roots = req.AllowedRoots
	}

	agentRec, certRec, err := s.sec.CreateEnrolledAgent(r.Context(), store.Agent{
		ID:             agentID,
		OwnerUserID:    tokRec.OwnerUserID,
		Name:           name,
		Hostname:       req.Hostname,
		OS:             req.OS,
		Arch:           req.Arch,
		Version:        req.Version,
		BinarySHA256:   strings.ToLower(strings.TrimSpace(req.BinarySHA256)),
		Providers:      req.Providers,
		AllowedRoots:   roots,
		Status:         "pending",
		ConnectionMode: "mtls",
		LastIP:         ip,
	}, store.AgentCertificate{
		AgentID:     agentID,
		SerialHex:   ident.SerialHex,
		SPIFFEID:    ident.SPIFFEID,
		Fingerprint: ident.Fingerprint,
		CertPEM:     string(certPEM),
		NotBefore:   ident.NotBefore,
		NotAfter:    ident.NotAfter,
	})
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	s.recordAudit(r.Context(), tokRec.OwnerUserID, "agent", "agent.enrolled", "agent", agentID, ip, map[string]any{
		"name":      agentRec.Name,
		"spiffe_id": certRec.SPIFFEID,
		"serial":    certRec.SerialHex,
	})
	s.hub.Events().Publish(tokRec.OwnerUserID, "agent.enrolled", agentRec)

	relayURL := s.cfg.AgentRelayURL
	if relayURL == "" {
		relayURL = s.cfg.MTLSPublicURL
	}
	if relayURL == "" {
		relayURL = s.cfg.BaseURL
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"agent_id":        agentRec.ID,
		"user_id":         agentRec.OwnerUserID,
		"name":            agentRec.Name,
		"spiffe_id":       certRec.SPIFFEID,
		"serial_hex":      certRec.SerialHex,
		"algorithm":       ident.Algorithm,
		"ca_algorithm":    s.ca.AlgorithmName(),
		"expires_at":      certRec.NotAfter.Format(time.RFC3339),
		"client_cert_pem": string(certPEM),
		"ca_cert_pem":     string(s.ca.CertPEM),
		"mtls_endpoint":   s.cfg.MTLSPublicURL,
		"server_url":      relayURL,
		"allowed_roots":   roots,
	})
}

// handleAgentChallenge issues a fresh random nonce for X.509 Proof-of-Possession over Cloudflare Tunnel.
func (s *Server) handleAgentChallenge(w http.ResponseWriter, r *http.Request) {
	if !s.auth.AllowAttempt("agent-challenge:"+s.clientIP(r), 60, time.Minute) {
		slog.Warn("security: rate limit exceeded", "action", "agent_challenge", "ip", s.clientIP(r))
		writeError(w, http.StatusTooManyRequests, "rate limit exceeded")
		return
	}
	id, nonce, err := s.hub.IssuePoPChallenge()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "failed to create challenge")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"challenge_id": id,
		"nonce":        nonce,
	})
}

// handleAgentPoP verifies a CA-signed X.509 client certificate + signature + revocation state
// and issues a single-use 60s ticket to upgrade to WSS or renew the certificate through Cloudflare Tunnel.
func (s *Server) handleAgentPoP(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	if !s.auth.AllowAttempt("agent-pop:"+ip, 60, time.Minute) {
		slog.Warn("security: rate limit exceeded", "action", "agent_pop", "ip", ip)
		writeError(w, http.StatusTooManyRequests, "rate limit exceeded")
		return
	}
	var req struct {
		ChallengeID   string `json:"challenge_id"`
		ClientCertPEM string `json:"client_cert_pem"`
		SignatureB64  string `json:"signature_b64"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	nonce, ok := s.hub.ConsumePoPChallenge(req.ChallengeID)
	if !ok {
		slog.Warn("security: pop verification failed", "reason", "invalid_challenge", "ip", ip)
		writeError(w, http.StatusUnauthorized, "challenge expired or invalid")
		return
	}
	cert, ident, err := s.ca.VerifyClientCertPEM([]byte(req.ClientCertPEM))
	if err != nil {
		slog.Warn("security: pop verification failed", "reason", "invalid_cert", "ip", ip)
		writeError(w, http.StatusUnauthorized, "invalid client certificate: "+err.Error())
		return
	}
	sig, err := base64.StdEncoding.DecodeString(req.SignatureB64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid signature encoding")
		return
	}
	if err := vpcrypto.VerifyChallengeSignature(cert, nonce, sig); err != nil {
		slog.Warn("security: pop verification failed", "reason", "bad_signature", "agent_id", ident.AgentID, "ip", ip)
		writeError(w, http.StatusUnauthorized, "proof-of-possession signature failed")
		return
	}
	if err := s.sec.CheckActiveCertificate(r.Context(), ident.UserID, ident.AgentID, ident.SerialHex); err != nil {
		slog.Warn("security: pop verification failed", "reason", "cert_revoked", "agent_id", ident.AgentID, "ip", ip)
		writeError(w, http.StatusUnauthorized, "certificate revoked or agent disabled")
		return
	}
	ticket, err := s.hub.IssuePoPTicket(ident)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to issue ticket")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"ticket": ticket})
}

// authenticateAgentRequest verifies either a native TLS 1.3 mTLS client certificate (preferred!)
// or a single-use X.509 Proof-of-Possession ticket (for Cloudflare Tunnel).
func (s *Server) authenticateAgentRequest(r *http.Request) (ident vpcrypto.AgentIdentity, mode string, ok bool) {
	ip := s.clientIP(r)
	// 1. Native TLS 1.3 mTLS PeerCertificate
	if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
		id, err := s.ca.VerifyClientCert(r.TLS.PeerCertificates[0])
		if err != nil {
			slog.Warn("security: mtls verification failed", "reason", "invalid_cert", "ip", ip)
			return vpcrypto.AgentIdentity{}, "", false
		}
		if err := s.sec.CheckActiveCertificate(r.Context(), id.UserID, id.AgentID, id.SerialHex); err != nil {
			slog.Warn("security: mtls verification failed", "reason", "cert_revoked", "agent_id", id.AgentID, "ip", ip)
			return vpcrypto.AgentIdentity{}, "", false
		}
		return id, "mtls", true
	}

	// 2. X.509 Proof-of-Possession ticket (via query param for WS or header for HTTP renew)
	ticket := r.URL.Query().Get("pop_ticket")
	if ticket == "" {
		ticket = r.Header.Get("X-Agent-PoP-Ticket")
	}
	if ticket != "" {
		id, valid := s.hub.ConsumePoPTicket(ticket)
		if !valid {
			slog.Warn("security: pop ticket verification failed", "reason", "invalid_ticket", "ip", ip)
			return vpcrypto.AgentIdentity{}, "", false
		}
		if err := s.sec.CheckActiveCertificate(r.Context(), id.UserID, id.AgentID, id.SerialHex); err != nil {
			slog.Warn("security: pop ticket verification failed", "reason", "cert_revoked", "agent_id", id.AgentID, "ip", ip)
			return vpcrypto.AgentIdentity{}, "", false
		}
		return id, "tunnel_pop", true
	}

	slog.Warn("security: mtls/pop authentication missing credentials", "path", r.URL.Path, "ip", ip)
	return vpcrypto.AgentIdentity{}, "", false
}

// handleAgentRenew handles zero-downtime automatic client certificate rotation.
func (s *Server) handleAgentRenew(w http.ResponseWriter, r *http.Request) {
	ident, mode, ok := s.authenticateAgentRequest(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "mTLS client certificate or valid PoP ticket required")
		return
	}
	var req struct {
		CSRPEM string `json:"csr_pem"`
	}
	if !readJSON(w, r, &req) || req.CSRPEM == "" {
		writeError(w, http.StatusBadRequest, "csr_pem is required")
		return
	}
	certPEM, newIdent, err := s.ca.SignAgentCSR([]byte(req.CSRPEM), ident.UserID, ident.AgentID, s.auth.AgentCertTTL())
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid CSR: "+err.Error())
		return
	}
	certRec, err := s.store.IssueRenewedAgentCert(r.Context(), ident.UserID, store.AgentCertificate{
		AgentID:     ident.AgentID,
		SerialHex:   newIdent.SerialHex,
		SPIFFEID:    newIdent.SPIFFEID,
		Fingerprint: newIdent.Fingerprint,
		CertPEM:     string(certPEM),
		NotBefore:   newIdent.NotBefore,
		NotAfter:    newIdent.NotAfter,
	})
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	s.store.RecordAudit(r.Context(), ident.UserID, "agent", "agent.cert.renewed", "agent", ident.AgentID, s.clientIP(r), map[string]any{
		"mode":       mode,
		"old_serial": ident.SerialHex,
		"new_serial": certRec.SerialHex,
	})
	s.hub.Events().Publish(ident.UserID, "agent.cert_rotated", map[string]any{
		"agent_id":   ident.AgentID,
		"serial_hex": certRec.SerialHex,
		"not_after":  certRec.NotAfter,
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"client_cert_pem": string(certPEM),
		"ca_cert_pem":     string(s.ca.CertPEM),
		"serial_hex":      certRec.SerialHex,
		"expires_at":      certRec.NotAfter.Format(time.RFC3339),
	})
}

func (s *Server) handleAgentWS(w http.ResponseWriter, r *http.Request) {
	ident, mode, ok := s.authenticateAgentRequest(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "valid mTLS client certificate required")
		return
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	s.hub.ServeAgent(r.Context(), ws, ident, mode, s.clientIP(r))
}

func (s *Server) handleListAgents(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agents, err := s.store.ListAgents(r.Context(), p.User.ID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	releases := s.releases.List()
	releaseMap := make(map[string]struct {
		version string
		sha256  string
	}, len(releases))
	for _, rel := range releases {
		releaseMap[rel.OS+"/"+rel.Arch] = struct {
			version string
			sha256  string
		}{version: rel.Version, sha256: rel.SHA256}
	}

	for i := range agents {
		if agents[i].Status != "revoked" {
			if s.hub.IsOnline(p.User.ID, agents[i].ID) {
				agents[i].Status = "online"
			} else if agents[i].Status == "online" {
				agents[i].Status = "offline"
			}
		}
		key := strings.ToLower(strings.TrimSpace(agents[i].OS)) + "/" + strings.ToLower(strings.TrimSpace(agents[i].Arch))
		if rel, ok := releaseMap[key]; ok {
			agents[i].BinaryAvailable = true
			agents[i].LatestVersion = rel.version
			agents[i].LatestSHA256 = rel.sha256
			agents[i].UpdateAvailable = agents[i].BinarySHA256 == "" || !strings.EqualFold(agents[i].BinarySHA256, rel.sha256)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"agents":         agents,
		"releases":       releases,
		"server_version": version.DisplayVersion(),
	})
}

func (s *Server) handleListAgentCerts(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	certs, err := s.store.ListAgentCertificates(r.Context(), p.User.ID, r.PathValue("id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"certificates": certs})
}

func (s *Server) handleRotateAgentCert(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	if _, err := s.store.GetAgent(r.Context(), p.User.ID, agentID); err != nil {
		handleStoreErr(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	var res map[string]any
	if err := s.hub.Call(ctx, p.User.ID, agentID, "cert.rotate_now", map[string]any{}, &res); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleRevokeAgent(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	var req struct {
		Reason string `json:"reason"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if err := s.sec.RevokeAgent(r.Context(), p.User.ID, agentID, strings.TrimSpace(req.Reason)); err != nil {
		handleStoreErr(w, err)
		return
	}
	// Immediately drop active WebSocket and attached PTY streams!
	s.hub.KickAgent(p.User.ID, agentID)
	s.recordAudit(r.Context(), p.User.ID, "user", "agent.revoked", "agent", agentID, s.clientIP(r), map[string]any{"reason": req.Reason})
	s.hub.Events().Publish(p.User.ID, "agent.status", map[string]any{"agent_id": agentID, "status": "revoked"})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleDeleteAgent(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	s.hub.KickAgent(p.User.ID, agentID)
	if err := s.sec.DeleteAgent(r.Context(), p.User.ID, agentID); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.recordAudit(r.Context(), p.User.ID, "user", "agent.deleted", "agent", agentID, s.clientIP(r), nil)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
