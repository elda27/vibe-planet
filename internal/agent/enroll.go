package agent

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	vpcrypto "github.com/elda27/vibe-planet/internal/crypto"
	"github.com/elda27/vibe-planet/internal/netproxy"
	"github.com/elda27/vibe-planet/internal/version"
)

// AgentVersion returns the current build version string of vibe-planet-agent.
func AgentVersion() string {
	return version.DisplayVersion()
}

// State holds the agent's enrolled endpoints and metadata persisted in stateDir/agent.json.
type State struct {
	AgentID         string   `json:"agent_id"`
	UserID          string   `json:"user_id"`
	Name            string   `json:"name"`
	ServerURL       string   `json:"server_url"`
	MTLSEndpoint    string   `json:"mtls_endpoint"`
	AllowedRoots    []string `json:"allowed_roots"`
	WorktreeMode    string   `json:"worktree_mode,omitempty"`
	WorktreeBaseDir string   `json:"worktree_base_dir,omitempty"`
	SPIFFEID        string   `json:"spiffe_id"`
	CertSerial      string   `json:"cert_serial"`
	CertAlgorithm   string        `json:"cert_algorithm,omitempty"`
	CAAlgorithm     string        `json:"ca_algorithm,omitempty"`
	CertExpiresAt   string        `json:"cert_expires_at"`
	Proxy           ProxySettings `json:"proxy,omitempty"`
}

type EnrollOptions struct {
	ServerURL       string
	MTLSEndpoint    string
	CASHA256        string // Optional pinned SHA-256 fingerprint of the Post-Quantum Root CA
	Token           string
	Name            string
	AllowedRoots    []string
	WorktreeMode    string
	WorktreeBaseDir string
	StateDir        string
	InsecureTLS     bool // Only for local dev testing without --ca-sha256
	Proxy           ProxySettings
}

// Enroll performs zero-friction Post-Quantum (ML-DSA-65) mTLS agent enrollment:
// 1. Generates an ML-DSA-65 private key locally (never leaves this host).
// 2. Builds a PKCS#10 CSR and submits it with the one-time enrollment token over verified HTTPS.
//    Tries --mtls-server first (verified via --ca-sha256 pin), then falls back to --server relay.
// 3. Persists the signed X.509 client certificate, private key (0600), and ML-DSA-87 Root CA bundle.
func Enroll(ctx context.Context, opts EnrollOptions) (State, error) {
	if opts.ServerURL == "" && opts.MTLSEndpoint == "" {
		return State{}, errors.New("at least one of --server or --mtls-server is required")
	}
	if opts.Token == "" {
		return State{}, errors.New("enrollment token is required")
	}
	if opts.StateDir == "" {
		opts.StateDir = DefaultStateDir()
	}
	if err := os.MkdirAll(opts.StateDir, 0o700); err != nil {
		return State{}, fmt.Errorf("create state dir: %w", err)
	}

	hostname, _ := os.Hostname()
	name := strings.TrimSpace(opts.Name)
	if name == "" {
		name = hostname
	}

	csrPEM, keyPEM, _, err := vpcrypto.CreateAgentCSR(name)
	if err != nil {
		return State{}, err
	}

	selfSHA, _ := version.SelfSHA256()
	reqBody := map[string]any{
		"token":         opts.Token,
		"name":          name,
		"hostname":      hostname,
		"os":            runtime.GOOS,
		"arch":          runtime.GOARCH,
		"version":       AgentVersion(),
		"binary_sha256": selfSHA,
		"providers":     DetectProviders(),
		"allowed_roots": opts.AllowedRoots,
		"csr_pem":       string(csrPEM),
	}
	rawBody, _ := json.Marshal(reqBody)

	effectiveProxy := ResolveEffectiveProxy(ProxySettings{}, opts.Proxy)
	if err := effectiveProxy.Validate(); err != nil {
		return State{}, fmt.Errorf("invalid proxy configuration: %w", err)
	}

	// Build prioritized candidate endpoints: direct mTLS endpoint first, then public relay/server URL
	type enrollCandidate struct {
		base   string
		isMTLS bool
	}
	candidates := make([]enrollCandidate, 0, 2)
	if ep := normalizeEndpointURL(opts.MTLSEndpoint); ep != "" {
		candidates = append(candidates, enrollCandidate{base: ep, isMTLS: true})
	}
	if ep := normalizeEndpointURL(opts.ServerURL); ep != "" {
		if len(candidates) == 0 || !strings.EqualFold(candidates[0].base, ep) {
			candidates = append(candidates, enrollCandidate{base: ep, isMTLS: false})
		}
	}
	if len(candidates) == 0 {
		return State{}, errors.New("at least one of --server or --mtls-server is required")
	}

	expectedPin := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(opts.CASHA256, "sha256:")))

	var lastErr error
	var body []byte
	var usedEndpoint string

	for _, cand := range candidates {
		base := cand.base
		hc, err := buildEnrollHTTPClient(ctx, base, expectedPin, opts.InsecureTLS, cand.isMTLS, effectiveProxy)
		if err != nil {
			slog.Warn("enrollment endpoint unavailable; trying next", "endpoint", base, "err", netproxy.RedactError(err))
			lastErr = fmt.Errorf("%s: %s", base, netproxy.RedactError(err))
			continue
		}
		endpoint := base + "/api/v1/agents/enroll"
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("Content-Type", "application/json")

		resp, err := hc.Do(req)
		if err != nil {
			slog.Warn("enrollment request failed; trying next", "endpoint", base, "err", netproxy.RedactError(err))
			lastErr = fmt.Errorf("%s: %s", base, netproxy.RedactError(err))
			continue
		}
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()

		// Detect Cloudflare Access or OIDC HTML redirect cleanly!
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			loc := resp.Header.Get("Location")
			lastErr = fmt.Errorf("%s redirected (%d -> %s); endpoint appears gated by Cloudflare Access/SSO", base, resp.StatusCode, loc)
			slog.Warn("enrollment endpoint redirected; trying next", "endpoint", base, "location", loc)
			continue
		}
		if ct := strings.ToLower(resp.Header.Get("Content-Type")); strings.Contains(ct, "text/html") || bytes.HasPrefix(bytes.TrimSpace(respBody), []byte("<")) {
			lastErr = fmt.Errorf("%s returned HTML instead of JSON (HTTP %d); check Cloudflare Access or endpoint URL", base, resp.StatusCode)
			slog.Warn("enrollment endpoint returned HTML; trying next", "endpoint", base, "status", resp.StatusCode)
			continue
		}
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
			return State{}, fmt.Errorf("enroll failed (%d from %s): %s", resp.StatusCode, base, strings.TrimSpace(string(respBody)))
		}
		body = respBody
		usedEndpoint = base
		break
	}

	if len(body) == 0 {
		if lastErr != nil {
			return State{}, lastErr
		}
		return State{}, errors.New("no reachable enrollment endpoint succeeded")
	}

	var res struct {
		AgentID       string   `json:"agent_id"`
		UserID        string   `json:"user_id"`
		Name          string   `json:"name"`
		SPIFFEID      string   `json:"spiffe_id"`
		SerialHex     string   `json:"serial_hex"`
		Algorithm     string   `json:"algorithm"`
		CAAlgorithm   string   `json:"ca_algorithm"`
		ExpiresAt     string   `json:"expires_at"`
		ClientCertPEM string   `json:"client_cert_pem"`
		CACertPEM     string   `json:"ca_cert_pem"`
		MTLSEndpoint  string   `json:"mtls_endpoint"`
		ServerURL     string   `json:"server_url"`
		AllowedRoots  []string `json:"allowed_roots"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return State{}, fmt.Errorf("decode enroll response from %s: %w", usedEndpoint, err)
	}

	// Verify returned CA certificate against pinned --ca-sha256 if provided
	if expectedPin != "" {
		caCert, err := vpcrypto.ParseCertPEM([]byte(res.CACertPEM))
		if err != nil {
			return State{}, fmt.Errorf("invalid ca_cert_pem in enroll response: %w", err)
		}
		gotPin := vpcrypto.CertFingerprintSHA256(caCert)
		if gotPin != expectedPin {
			return State{}, fmt.Errorf("Root CA fingerprint mismatch! got %s want %s", gotPin, expectedPin)
		}
	}

	mtlsEP, srvURL := resolveEnrolledEndpoints(opts, res.MTLSEndpoint, res.ServerURL)
	roots := opts.AllowedRoots
	if len(roots) == 0 {
		roots = res.AllowedRoots
	}
	if len(roots) == 0 {
		if home, err := os.UserHomeDir(); err == nil {
			roots = []string{home}
		}
	}

	state := State{
		AgentID:         res.AgentID,
		UserID:          res.UserID,
		Name:            res.Name,
		ServerURL:       strings.TrimRight(srvURL, "/"),
		MTLSEndpoint:    strings.TrimRight(mtlsEP, "/"),
		AllowedRoots:    roots,
		WorktreeMode:    strings.TrimSpace(opts.WorktreeMode),
		WorktreeBaseDir: strings.TrimSpace(opts.WorktreeBaseDir),
		SPIFFEID:        res.SPIFFEID,
		CertSerial:      res.SerialHex,
		CertAlgorithm:   res.Algorithm,
		CAAlgorithm:     res.CAAlgorithm,
		CertExpiresAt:   res.ExpiresAt,
		Proxy:           effectiveProxy,
	}

	if err := SaveCredentials(opts.StateDir, state, []byte(res.CACertPEM), []byte(res.ClientCertPEM), keyPEM); err != nil {
		return State{}, err
	}
	return state, nil
}

// buildEnrollHTTPClient prepares an HTTP client for enrollment:
//   - Never follows redirects (prevents silent Cloudflare Access HTML redirects).
//   - If expectedCAPin is set and the endpoint uses Vibe Planet's internal Root CA,
//     fetches /api/v1/pki/ca.crt, verifies its SHA-256 against expectedCAPin, and pins
//     TLS 1.3 RootCAs to that exact verified Post-Quantum Root CA!
func buildEnrollHTTPClient(ctx context.Context, baseURL, expectedCAPin string, insecure, isMTLS bool, proxyCfg ProxySettings) (*http.Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil || u.Hostname() == "" {
		return nil, fmt.Errorf("invalid endpoint URL %q", baseURL)
	}
	proxyFn := proxyCfg.ProxyFunc(isMTLS)
	noRedirect := func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}
	if insecure {
		return &http.Client{
			Timeout:       20 * time.Second,
			CheckRedirect: noRedirect,
			Transport: &http.Transport{
				Proxy: proxyFn,
				TLSClientConfig: &tls.Config{
					MinVersion:         tls.VersionTLS12,
					CurvePreferences:   vpcrypto.PostQuantumCurvePreferences,
					InsecureSkipVerify: true, //nolint:gosec
					ServerName:         u.Hostname(),
				},
			},
		}, nil
	}

	// Default system-root HTTPS client (works for public Cloudflare HTTPS relay)
	sysClient := &http.Client{
		Timeout:       12 * time.Second,
		CheckRedirect: noRedirect,
		Transport: &http.Transport{
			Proxy: proxyFn,
			TLSClientConfig: &tls.Config{
				MinVersion:       tls.VersionTLS12,
				CurvePreferences: vpcrypto.PostQuantumCurvePreferences,
				ServerName:       u.Hostname(),
			},
		},
	}

	if expectedCAPin == "" {
		return sysClient, nil
	}

	// Check if endpoint is already trusted by system CAs OR uses our pinned internal Root CA.
	// ALWAYS verify the server's Root CA SHA-256 fingerprint before returning any client so
	// Enroll never sends the CSR or one-time token to an untrusted/MITM endpoint.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/v1/pki/ca.crt", nil)
	if err != nil {
		return nil, err
	}
	if resp, err := sysClient.Do(req); err == nil {
		caPEM, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			caCert, perr := vpcrypto.ParseCertPEM(caPEM)
			if perr != nil {
				return nil, fmt.Errorf("parse server CA cert: %w", perr)
			}
			gotPin := vpcrypto.CertFingerprintSHA256(caCert)
			if gotPin != expectedCAPin {
				return nil, fmt.Errorf("server Root CA SHA-256 mismatch (possible MITM): got %s want %s", gotPin, expectedCAPin)
			}
			return sysClient, nil
		}
	}

	// Bootstrap internal Root CA and cryptographically verify its SHA-256 fingerprint!
	bootClient := &http.Client{
		Timeout:       12 * time.Second,
		CheckRedirect: noRedirect,
		Transport: &http.Transport{
			Proxy: proxyFn,
			TLSClientConfig: &tls.Config{
				MinVersion:         tls.VersionTLS13,
				CurvePreferences:   vpcrypto.PostQuantumCurvePreferences,
				InsecureSkipVerify: true, //nolint:gosec // Strictly followed by SHA-256 pin verification below
				ServerName:         u.Hostname(),
			},
		},
	}
	bootReq, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/v1/pki/ca.crt", nil)
	if err != nil {
		return nil, err
	}
	resp, err := bootClient.Do(bootReq)
	if err != nil {
		return nil, err
	}
	caPEM, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch CA cert returned HTTP %d", resp.StatusCode)
	}
	caCert, err := vpcrypto.ParseCertPEM(caPEM)
	if err != nil {
		return nil, fmt.Errorf("parse bootstrapped CA cert: %w", err)
	}
	gotPin := vpcrypto.CertFingerprintSHA256(caCert)
	if gotPin != expectedCAPin {
		return nil, fmt.Errorf("bootstrapped Root CA SHA-256 mismatch: got %s want %s", gotPin, expectedCAPin)
	}

	pool := x509.NewCertPool()
	pool.AddCert(caCert)
	return &http.Client{
		Timeout:       20 * time.Second,
		CheckRedirect: noRedirect,
		Transport: &http.Transport{
			Proxy: proxyFn,
			TLSClientConfig: &tls.Config{
				MinVersion:       tls.VersionTLS13,
				CurvePreferences: vpcrypto.PostQuantumCurvePreferences,
				RootCAs:          pool,
				ServerName:       u.Hostname(),
			},
		},
	}, nil
}

// normalizeEndpointURL trims whitespace and trailing slashes, and prepends https://
// if a bare host or host:port value was supplied without an explicit scheme.
func normalizeEndpointURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	return strings.TrimRight(s, "/")
}

// resolveEnrolledEndpoints preserves user-supplied endpoints (including explicit ports)
// rather than letting the server's default/portless URLs overwrite them. When only one
// endpoint was specified with an explicit port and the server's URL for the other endpoint
// targets the same host/scheme without a port, the explicit port is inherited.
func resolveEnrolledEndpoints(opts EnrollOptions, resMTLS, resServer string) (mtlsEP, srvURL string) {
	optMTLS := normalizeEndpointURL(opts.MTLSEndpoint)
	optServer := normalizeEndpointURL(opts.ServerURL)
	srvMTLS := normalizeEndpointURL(resMTLS)
	srvRelay := normalizeEndpointURL(resServer)

	mtlsEP = optMTLS
	if mtlsEP == "" {
		mtlsEP = inheritPortIfSameHost(srvMTLS, optServer)
	}

	srvURL = optServer
	if srvURL == "" {
		srvURL = inheritPortIfSameHost(srvRelay, optMTLS)
	}
	if srvURL == "" {
		srvURL = mtlsEP
	}
	return mtlsEP, srvURL
}

func inheritPortIfSameHost(targetURL, sourceURL string) string {
	if targetURL == "" || sourceURL == "" {
		return targetURL
	}
	tu, err1 := url.Parse(targetURL)
	su, err2 := url.Parse(sourceURL)
	if err1 != nil || err2 != nil {
		return targetURL
	}
	if tu.Port() != "" || su.Port() == "" {
		return targetURL
	}
	if !strings.EqualFold(tu.Scheme, su.Scheme) || !strings.EqualFold(tu.Hostname(), su.Hostname()) {
		return targetURL
	}
	tu.Host = net.JoinHostPort(tu.Hostname(), su.Port())
	return strings.TrimRight(tu.String(), "/")
}

// buildAgentHTTPClient creates an HTTP client that trusts both the OS system CA pool
// (for public Cloudflare/TLS relays) and the agent's pinned internal Post-Quantum Root CA
// (for direct HTTPS endpoints on custom ports), applying the configured agent proxy policy.
func buildAgentHTTPClient(targetURL string, caPEM []byte, timeout time.Duration, followRedirects bool, proxyCfg ProxySettings) *http.Client {
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if len(caPEM) > 0 {
		pool.AppendCertsFromPEM(caPEM)
	}
	tlsCfg := &tls.Config{
		MinVersion:       tls.VersionTLS12,
		CurvePreferences: vpcrypto.PostQuantumCurvePreferences,
		RootCAs:          pool,
	}
	if u, err := url.Parse(targetURL); err == nil && u.Hostname() != "" {
		tlsCfg.ServerName = u.Hostname()
	}
	hc := &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:           proxyCfg.ProxyFunc(false),
			TLSClientConfig: tlsCfg,
		},
	}
	if !followRedirects {
		hc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		}
	}
	return hc
}

// SaveCredentials atomically writes CA cert, client cert, private key (0600 / owner-only ACL), and agent.json.
func SaveCredentials(stateDir string, st State, caPEM, certPEM, keyPEM []byte) error {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	if err := restrictOwnerOnly(stateDir, true); err != nil {
		return err
	}
	if err := writeAtomic(filepath.Join(stateDir, "ca.crt"), caPEM, 0o600); err != nil {
		return err
	}
	if err := writeAtomic(filepath.Join(stateDir, "client.crt"), certPEM, 0o600); err != nil {
		return err
	}
	if err := writeAtomic(filepath.Join(stateDir, "client.key"), keyPEM, 0o600); err != nil {
		return err
	}
	rawState, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(stateDir, "agent.json"), rawState, 0o600)
}

func LoadCredentials(stateDir string) (st State, caPEM, certPEM, keyPEM []byte, err error) {
	raw, err := os.ReadFile(filepath.Join(stateDir, "agent.json"))
	if err != nil {
		return State{}, nil, nil, nil, err
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return State{}, nil, nil, nil, err
	}
	caPEM, err = os.ReadFile(filepath.Join(stateDir, "ca.crt"))
	if err != nil {
		return State{}, nil, nil, nil, err
	}
	certPEM, err = os.ReadFile(filepath.Join(stateDir, "client.crt"))
	if err != nil {
		return State{}, nil, nil, nil, err
	}
	keyPEM, err = os.ReadFile(filepath.Join(stateDir, "client.key"))
	if err != nil {
		return State{}, nil, nil, nil, err
	}
	return st, caPEM, certPEM, keyPEM, nil
}

// NeedsRenewal returns true when the client certificate has passed 2/3 of its validity window.
func NeedsRenewal(certPEM []byte) bool {
	cert, err := vpcrypto.ParseCertPEM(certPEM)
	if err != nil {
		return true
	}
	total := cert.NotAfter.Sub(cert.NotBefore)
	if total <= 0 {
		return true
	}
	renewAt := cert.NotBefore.Add(total * 2 / 3)
	return time.Now().UTC().After(renewAt)
}

// RenewCertificate generates a brand-new ML-DSA-65 keypair + CSR and requests a fresh mTLS client cert
// over the currently valid Post-Quantum mTLS channel (or HTTPS PoP fallback).
func RenewCertificate(ctx context.Context, stateDir string) (State, error) {
	st, caPEM, certPEM, keyPEM, err := LoadCredentials(stateDir)
	if err != nil {
		return State{}, err
	}
	newCSRPEM, newKeyPEM, _, err := vpcrypto.CreateAgentCSR(st.Name)
	if err != nil {
		return State{}, err
	}

	reqPayload, _ := json.Marshal(map[string]any{"csr_pem": string(newCSRPEM)})
	effectiveProxy := ResolveEffectiveProxy(st.Proxy, ProxySettings{})

	// Try native Post-Quantum mTLS endpoint first (direct / non-proxied by default)
	if st.MTLSEndpoint != "" {
		if u, err := url.Parse(st.MTLSEndpoint); err == nil {
			tlsCfg, err := vpcrypto.BuildAgentMTLSClientConfig(caPEM, certPEM, keyPEM, u.Hostname())
			if err == nil {
				hc := &http.Client{
					Timeout: 20 * time.Second,
					Transport: &http.Transport{
						Proxy:           effectiveProxy.ProxyFunc(true),
						TLSClientConfig: tlsCfg,
					},
				}
				req, _ := http.NewRequestWithContext(ctx, http.MethodPost, st.MTLSEndpoint+"/api/v1/agent/renew", bytes.NewReader(reqPayload))
				req.Header.Set("Content-Type", "application/json")
				if resp, err := hc.Do(req); err == nil {
					defer resp.Body.Close()
					if resp.StatusCode == http.StatusOK {
						return applyRenewalResponse(stateDir, st, caPEM, newKeyPEM, resp.Body)
					}
				}
			}
		}
	}

	// Fallback: HTTPS Proof-of-Possession renewal through public agent relay
	ticket, err := acquirePoPTicket(ctx, st.ServerURL, caPEM, certPEM, keyPEM, effectiveProxy)
	if err != nil {
		return State{}, fmt.Errorf("renew pop auth failed: %w", err)
	}
	hc := buildAgentHTTPClient(st.ServerURL, caPEM, 20*time.Second, false, effectiveProxy)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(st.ServerURL, "/")+"/api/v1/agent/renew", bytes.NewReader(reqPayload))
	if err != nil {
		return State{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Agent-PoP-Ticket", ticket)
	resp, err := hc.Do(req)
	if err != nil {
		return State{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return State{}, fmt.Errorf("renew failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return applyRenewalResponse(stateDir, st, caPEM, newKeyPEM, resp.Body)
}

func applyRenewalResponse(stateDir string, st State, caPEM, newKeyPEM []byte, body io.Reader) (State, error) {
	var res struct {
		ClientCertPEM string `json:"client_cert_pem"`
		CACertPEM     string `json:"ca_cert_pem"`
		SerialHex     string `json:"serial_hex"`
		ExpiresAt     string `json:"expires_at"`
	}
	if err := json.NewDecoder(io.LimitReader(body, 1<<20)).Decode(&res); err != nil {
		return State{}, err
	}
	// Never silently replace the pinned Root CA from an unverified renewal response.
	// Only accept ca_cert_pem if its SHA-256 fingerprint matches the already-pinned CA.
	if res.CACertPEM != "" {
		existingCA, err1 := vpcrypto.ParseCertPEM(caPEM)
		returnedCA, err2 := vpcrypto.ParseCertPEM([]byte(res.CACertPEM))
		if err1 == nil && err2 == nil && vpcrypto.CertFingerprintSHA256(existingCA) == vpcrypto.CertFingerprintSHA256(returnedCA) {
			caPEM = []byte(res.CACertPEM)
		}
	}
	st.CertSerial = res.SerialHex
	st.CertExpiresAt = res.ExpiresAt
	if err := SaveCredentials(stateDir, st, caPEM, []byte(res.ClientCertPEM), newKeyPEM); err != nil {
		return State{}, err
	}
	return st, nil
}

func DefaultStateDir() string {
	if env := strings.TrimSpace(os.Getenv("VP_AGENT_STATE_DIR")); env != "" {
		return env
	}
	if cfgDir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(cfgDir, "vibe-planet", "agent")
	}
	return filepath.Join(os.TempDir(), "vibe-planet-agent")
}

func writeAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmpFile, err := os.CreateTemp(dir, ".vp-atomic-*.tmp")
	if err != nil {
		return err
	}
	tmp := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	if perm == 0o600 {
		if err := restrictOwnerOnly(tmp, false); err != nil {
			return err
		}
	} else if err := os.Chmod(tmp, perm); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	cleanup = false
	if perm == 0o600 {
		_ = restrictOwnerOnly(path, false)
	}
	return nil
}
