package api

import (
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/elda27/vibe-planet/internal/agentdist"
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

func powerShellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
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

type enrollmentCommands struct {
	Command                           string
	DaemonCommand                     string
	EnrollOnlyCommand                 string
	EnrollOnlyDaemonCommand           string
	DownloadIncluded                  bool
	Platforms                         []string
	PowerShellCommand                 string
	PowerShellDaemonCommand           string
	PowerShellEnrollOnlyCommand       string
	PowerShellEnrollOnlyDaemonCommand string
	PowerShellDownloadIncluded        bool
	WindowsPlatforms                  []string
}

func isValidSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func buildEnrollArgs(relayURL, mtlsURL, caSHA, name, rawTok string) string {
	return fmt.Sprintf("enroll --server %s --mtls-server %s --ca-sha256 %s --name %s --token %s",
		shellSingleQuote(relayURL), shellSingleQuote(mtlsURL), caSHA, shellSingleQuote(name), rawTok)
}

func buildPowerShellEnrollArgs(relayURL, mtlsURL, caSHA, name, rawTok string) string {
	return fmt.Sprintf("enroll --server %s --mtls-server %s --ca-sha256 %s --name %s --token %s",
		powerShellSingleQuote(relayURL), powerShellSingleQuote(mtlsURL), caSHA, powerShellSingleQuote(name), rawTok)
}

func buildEnrollmentCommands(relayURL, mtlsURL, caSHA, name, rawTok string) (foregroundCmd, daemonCmd string) {
	enrollCmd := "vibe-planet-agent " + buildEnrollArgs(relayURL, mtlsURL, caSHA, name, rawTok)
	return enrollCmd + " && vibe-planet-agent run", enrollCmd + " && vibe-planet-agent service install"
}

func buildPowerShellEnrollmentCommands(relayURL, mtlsURL, caSHA, name, rawTok string) (foregroundCmd, daemonCmd string) {
	enrollCmd := `.\vibe-planet-agent.exe ` + buildPowerShellEnrollArgs(relayURL, mtlsURL, caSHA, name, rawTok)
	return enrollCmd + `; if ($?) { .\vibe-planet-agent.exe run }`, enrollCmd + `; if ($?) { .\vibe-planet-agent.exe service install }`
}

func buildEnrollmentCommandsWithReleases(downloadBaseURL, relayURL, mtlsURL, caSHA, name, rawTok string, releases []agentdist.Release) enrollmentCommands {
	enrollOnlyFg, enrollOnlyDaemon := buildEnrollmentCommands(relayURL, mtlsURL, caSHA, name, rawTok)
	psEnrollOnlyFg, psEnrollOnlyDaemon := buildPowerShellEnrollmentCommands(relayURL, mtlsURL, caSHA, name, rawTok)
	res := enrollmentCommands{
		Command:                           enrollOnlyFg,
		DaemonCommand:                     enrollOnlyDaemon,
		EnrollOnlyCommand:                 enrollOnlyFg,
		EnrollOnlyDaemonCommand:           enrollOnlyDaemon,
		PowerShellCommand:                 psEnrollOnlyFg,
		PowerShellDaemonCommand:           psEnrollOnlyDaemon,
		PowerShellEnrollOnlyCommand:       psEnrollOnlyFg,
		PowerShellEnrollOnlyDaemonCommand: psEnrollOnlyDaemon,
	}

	downloadBase := strings.TrimRight(strings.TrimSpace(downloadBaseURL), "/")
	if downloadBase == "" || len(releases) == 0 {
		return res
	}

	type verifiedRelease struct {
		key    string
		sha256 string
	}
	seen := make(map[string]struct{}, len(releases))
	unixValid := make([]verifiedRelease, 0, len(releases))
	winValid := make([]verifiedRelease, 0, len(releases))
	for _, rel := range releases {
		goos := strings.ToLower(strings.TrimSpace(rel.OS))
		goarch := strings.ToLower(strings.TrimSpace(rel.Arch))
		sha := strings.ToLower(strings.TrimSpace(rel.SHA256))
		if !agentdist.ValidPlatformToken(goos) || !agentdist.ValidPlatformToken(goarch) || !isValidSHA256Hex(sha) {
			continue
		}
		key := goos + "/" + goarch
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		entry := verifiedRelease{key: key, sha256: sha}
		if goos == "windows" {
			winValid = append(winValid, entry)
		} else {
			unixValid = append(unixValid, entry)
		}
	}

	if len(unixValid) > 0 {
		sort.Slice(unixValid, func(i, j int) bool {
			return unixValid[i].key < unixValid[j].key
		})

		platforms := make([]string, 0, len(unixValid))
		var caseLines strings.Builder
		for _, v := range unixValid {
			platforms = append(platforms, v.key)
			fmt.Fprintf(&caseLines, "  %s) WANT=%s;;\n", v.key, v.sha256)
		}

		prefix := strings.Join([]string{
			`(set -eu`,
			`OS="$(uname -s | tr '[:upper:]' '[:lower:]')"`,
			`case "$(uname -m)" in x86_64|amd64) ARCH=amd64;; aarch64|arm64) ARCH=arm64;; *) ARCH="$(uname -m)";; esac`,
			`case "${OS}/${ARCH}" in`,
			strings.TrimSuffix(caseLines.String(), "\n"),
			`  *) echo "Unsupported platform: ${OS}/${ARCH}" >&2; exit 1;;`,
			`esac`,
			`DIR="${VP_INSTALL_DIR:-$HOME/.local/bin}"`,
			`BIN="$DIR/vibe-planet-agent"`,
			`URL=` + shellSingleQuote(downloadBase) + `"/api/v1/agents/releases/${OS}/${ARCH}/download"`,
			`mkdir -p "$DIR"`,
			`TMP="$(mktemp "$DIR/.vibe-planet-agent.XXXXXX")"`,
			`trap 'rm -f "$TMP"' EXIT`,
			`if command -v curl >/dev/null 2>&1; then curl -fsSL "$URL" -o "$TMP"; elif command -v wget >/dev/null 2>&1; then wget -qO "$TMP" "$URL"; else echo "curl or wget is required" >&2; exit 1; fi`,
			`if command -v sha256sum >/dev/null 2>&1; then GOT="$(sha256sum "$TMP" | awk '{print $1}')"; elif command -v shasum >/dev/null 2>&1; then GOT="$(shasum -a 256 "$TMP" | awk '{print $1}')"; else echo "sha256sum or shasum is required" >&2; exit 1; fi`,
			`[ "$GOT" = "$WANT" ] || { echo "SHA-256 mismatch: got $GOT want $WANT" >&2; exit 1; }`,
			`chmod 0755 "$TMP" && mv -f "$TMP" "$BIN" && trap - EXIT`,
			`export PATH="$DIR${PATH:+:$PATH}"`,
		}, "\n")

		enrollArgs := buildEnrollArgs(relayURL, mtlsURL, caSHA, name, rawTok)
		res.Command = prefix + "\n" + `"$BIN" ` + enrollArgs + ` && "$BIN" run)`
		res.DaemonCommand = prefix + "\n" + `"$BIN" ` + enrollArgs + ` && "$BIN" service install)`
		res.DownloadIncluded = true
		res.Platforms = platforms
	}

	if len(winValid) > 0 {
		sort.Slice(winValid, func(i, j int) bool {
			return winValid[i].key < winValid[j].key
		})

		winPlatforms := make([]string, 0, len(winValid))
		var switchLines strings.Builder
		for _, v := range winValid {
			winPlatforms = append(winPlatforms, v.key)
			fmt.Fprintf(&switchLines, "    '%s' { '%s' }\n", v.key, v.sha256)
		}

		psPrefix := strings.Join([]string{
			`& {`,
			`  $ErrorActionPreference = 'Stop'`,
			`  $arch = switch ($env:PROCESSOR_ARCHITECTURE) { 'ARM64' { 'arm64' } 'AMD64' { 'amd64' } default { [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLower() } }`,
			`  $want = switch ("windows/$arch") {`,
			strings.TrimSuffix(switchLines.String(), "\n"),
			`    default { throw "Unsupported platform: windows/$arch" }`,
			`  }`,
			`  $dir = if ($env:VP_INSTALL_DIR) { $env:VP_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'Programs\vibe-planet' }`,
			`  $bin = Join-Path $dir 'vibe-planet-agent.exe'`,
			`  $url = ` + powerShellSingleQuote(downloadBase) + ` + "/api/v1/agents/releases/windows/$arch/download"`,
			`  New-Item -ItemType Directory -Force -Path $dir | Out-Null`,
			`  $tmp = Join-Path $dir (".vibe-planet-agent-" + [guid]::NewGuid().ToString('N') + ".exe")`,
			`  try {`,
			`    Invoke-WebRequest -UseBasicParsing -Uri $url -OutFile $tmp`,
			`    $got = (Get-FileHash -Algorithm SHA256 -Path $tmp).Hash.ToLowerInvariant()`,
			`    if ($got -ne $want) { throw "SHA-256 mismatch: got $got want $want" }`,
			`    Move-Item -Force -Path $tmp -Destination $bin`,
			`  } finally {`,
			`    if (Test-Path -LiteralPath $tmp) { Remove-Item -Force -LiteralPath $tmp -ErrorAction SilentlyContinue }`,
			`  }`,
			`  if (-not (($env:Path -split ';') -contains $dir)) { $env:Path = "$dir;$env:Path" }`,
		}, "\n")

		psEnrollArgs := buildPowerShellEnrollArgs(relayURL, mtlsURL, caSHA, name, rawTok)
		res.PowerShellCommand = psPrefix + "\n  & $bin " + psEnrollArgs + "\n  if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }\n  & $bin run\n}"
		res.PowerShellDaemonCommand = psPrefix + "\n  & $bin " + psEnrollArgs + "\n  if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }\n  & $bin service install\n}"
		res.PowerShellDownloadIncluded = true
		res.WindowsPlatforms = winPlatforms
	}

	return res
}

func (s *Server) agentDownloadBaseURL() string {
	if u := strings.TrimSpace(s.cfg.AgentRelayURL); u != "" {
		return u
	}
	if u := strings.TrimSpace(s.cfg.BaseURL); u != "" {
		return u
	}
	return strings.TrimSpace(s.cfg.MTLSPublicURL)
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

	var releases []agentdist.Release
	if s.releases != nil {
		releases = s.releases.List()
	}
	cmds := buildEnrollmentCommandsWithReleases(s.agentDownloadBaseURL(), relayURL, s.cfg.MTLSPublicURL, caSHA, name, rawTok, releases)

	writeJSON(w, http.StatusCreated, map[string]any{
		"enrollment":                           rec,
		"token":                                rawTok,
		"command":                              cmds.Command,
		"daemon_command":                       cmds.DaemonCommand,
		"enroll_only_command":                  cmds.EnrollOnlyCommand,
		"enroll_only_daemon_command":           cmds.EnrollOnlyDaemonCommand,
		"download_included":                    cmds.DownloadIncluded,
		"platforms":                            cmds.Platforms,
		"powershell_command":                   cmds.PowerShellCommand,
		"powershell_daemon_command":            cmds.PowerShellDaemonCommand,
		"powershell_enroll_only_command":       cmds.PowerShellEnrollOnlyCommand,
		"powershell_enroll_only_daemon_command": cmds.PowerShellEnrollOnlyDaemonCommand,
		"powershell_download_included":         cmds.PowerShellDownloadIncluded,
		"windows_platforms":                    cmds.WindowsPlatforms,
		"mtls_endpoint":                        s.cfg.MTLSPublicURL,
		"server_url":                           relayURL,
		"ca_sha256":                            caSHA,
		"ca_algorithm":                         s.ca.AlgorithmName(),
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
