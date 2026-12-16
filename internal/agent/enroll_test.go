package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	vpcrypto "github.com/elda27/vibe-planet/internal/crypto"
)

func newMockEnrollTLSServer(t *testing.T, respMTLS, respServer string) (*httptest.Server, *vpcrypto.CA, *[]string) {
	t.Helper()
	ca, err := vpcrypto.GenerateCA("vibe-planet.test")
	if err != nil {
		t.Fatalf("GenerateCA: %v", err)
	}
	serverCert, _, _, err := ca.IssueServerCert([]string{"localhost", "127.0.0.1"}, nil, 24*time.Hour)
	if err != nil {
		t.Fatalf("IssueServerCert: %v", err)
	}

	var requestedHosts []string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/pki/ca.crt", func(w http.ResponseWriter, r *http.Request) {
		requestedHosts = append(requestedHosts, "GET "+r.Host+r.URL.Path)
		w.Header().Set("Content-Type", "application/x-pem-file")
		_, _ = w.Write(ca.CertPEM)
	})
	mux.HandleFunc("POST /api/v1/agents/enroll", func(w http.ResponseWriter, r *http.Request) {
		requestedHosts = append(requestedHosts, "POST "+r.Host+r.URL.Path)
		var req struct {
			Token  string `json:"token"`
			Name   string `json:"name"`
			CSRPEM string `json:"csr_pem"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		certPEM, ident, err := ca.SignAgentCSR([]byte(req.CSRPEM), "user-1", "agent-1", 24*time.Hour)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"agent_id":        "agent-1",
			"user_id":         "user-1",
			"name":            req.Name,
			"spiffe_id":       ident.SPIFFEID,
			"serial_hex":      ident.SerialHex,
			"algorithm":       ident.Algorithm,
			"ca_algorithm":    ca.AlgorithmName(),
			"expires_at":      ident.NotAfter.Format(time.RFC3339),
			"client_cert_pem": string(certPEM),
			"ca_cert_pem":     string(ca.CertPEM),
			"mtls_endpoint":   respMTLS,
			"server_url":      respServer,
			"allowed_roots":   []string{"/tmp"},
		})
	})

	ts := httptest.NewUnstartedServer(mux)
	ts.TLS = ca.BuildMTLSServerConfig(serverCert, false, nil)
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return ts, ca, &requestedHosts
}

func TestEnrollPreservesExplicitPortOverServerResponse(t *testing.T) {
	// Server config has no port in mtls_endpoint / server_url, while user specifies custom port.
	ts, ca, requestedHosts := newMockEnrollTLSServer(t, "https://localhost", "https://localhost")
	endpointWithPort := strings.Replace(ts.URL, "127.0.0.1", "localhost", 1)
	stateDir := t.TempDir()

	st, err := Enroll(context.Background(), EnrollOptions{
		ServerURL:    endpointWithPort,
		MTLSEndpoint: endpointWithPort,
		CASHA256:     ca.FingerprintSHA256(),
		Token:        "vpe_test_token",
		Name:         "port-agent",
		StateDir:     stateDir,
	})
	if err != nil {
		t.Fatalf("Enroll failed: %v", err)
	}

	if st.MTLSEndpoint != endpointWithPort {
		t.Fatalf("MTLSEndpoint lost port: got %q want %q", st.MTLSEndpoint, endpointWithPort)
	}
	if st.ServerURL != endpointWithPort {
		t.Fatalf("ServerURL lost port (overwritten by server response): got %q want %q", st.ServerURL, endpointWithPort)
	}

	loaded, _, _, _, err := LoadCredentials(stateDir)
	if err != nil {
		t.Fatalf("LoadCredentials failed: %v", err)
	}
	if loaded.ServerURL != endpointWithPort || loaded.MTLSEndpoint != endpointWithPort {
		t.Fatalf("persisted credentials lost port: server=%q mtls=%q want=%q", loaded.ServerURL, loaded.MTLSEndpoint, endpointWithPort)
	}

	if len(*requestedHosts) < 2 {
		t.Fatalf("expected CA fetch and enroll requests, got %v", *requestedHosts)
	}
	wantHost := strings.TrimPrefix(endpointWithPort, "https://")
	for _, h := range *requestedHosts {
		if !strings.Contains(h, wantHost) {
			t.Fatalf("request did not target explicit host:port %q: %q", wantHost, h)
		}
	}
}

func TestEnrollServerOnlyWithPortInheritsPortForSameHostMTLS(t *testing.T) {
	ts, ca, _ := newMockEnrollTLSServer(t, "https://localhost", "https://localhost")
	endpointWithPort := strings.Replace(ts.URL, "127.0.0.1", "localhost", 1)

	st, err := Enroll(context.Background(), EnrollOptions{
		ServerURL: endpointWithPort,
		CASHA256:  ca.FingerprintSHA256(),
		Token:     "vpe_test_token",
		Name:      "server-only-port",
		StateDir:  t.TempDir(),
	})
	if err != nil {
		t.Fatalf("Enroll failed: %v", err)
	}
	if st.ServerURL != endpointWithPort {
		t.Fatalf("ServerURL mismatch: got %q want %q", st.ServerURL, endpointWithPort)
	}
	if st.MTLSEndpoint != endpointWithPort {
		t.Fatalf("MTLSEndpoint should inherit explicit port for same host: got %q want %q", st.MTLSEndpoint, endpointWithPort)
	}
}

func TestEnrollMTLSOnlyWithPortInheritsPortForSameHostServer(t *testing.T) {
	ts, ca, _ := newMockEnrollTLSServer(t, "https://localhost", "https://localhost")
	endpointWithPort := strings.Replace(ts.URL, "127.0.0.1", "localhost", 1)

	st, err := Enroll(context.Background(), EnrollOptions{
		MTLSEndpoint: endpointWithPort,
		CASHA256:     ca.FingerprintSHA256(),
		Token:        "vpe_test_token",
		Name:         "mtls-only-port",
		StateDir:     t.TempDir(),
	})
	if err != nil {
		t.Fatalf("Enroll failed: %v", err)
	}
	if st.MTLSEndpoint != endpointWithPort {
		t.Fatalf("MTLSEndpoint mismatch: got %q want %q", st.MTLSEndpoint, endpointWithPort)
	}
	if st.ServerURL != endpointWithPort {
		t.Fatalf("ServerURL should inherit explicit port for same host: got %q want %q", st.ServerURL, endpointWithPort)
	}
}

func TestEnrollDistinctServerAndMTLSPortsPreserved(t *testing.T) {
	ts, ca, _ := newMockEnrollTLSServer(t, "https://mtls.example.com:8443", "https://relay.example.com")
	mtlsWithPort := strings.Replace(ts.URL, "127.0.0.1", "localhost", 1)
	customRelay := "https://relay.example.com:9443"

	st, err := Enroll(context.Background(), EnrollOptions{
		MTLSEndpoint: mtlsWithPort,
		ServerURL:    customRelay,
		CASHA256:     ca.FingerprintSHA256(),
		Token:        "vpe_test_token",
		Name:         "distinct-ports",
		StateDir:     t.TempDir(),
	})
	if err != nil {
		t.Fatalf("Enroll failed: %v", err)
	}
	if st.MTLSEndpoint != mtlsWithPort {
		t.Fatalf("MTLSEndpoint mismatch: got %q want %q", st.MTLSEndpoint, mtlsWithPort)
	}
	if st.ServerURL != customRelay {
		t.Fatalf("ServerURL mismatch: got %q want %q", st.ServerURL, customRelay)
	}

	// When only --server http://... is provided and server returns an explicit mTLS port, keep server's mTLS port.
	st2, err := Enroll(context.Background(), EnrollOptions{
		ServerURL: mtlsWithPort,
		CASHA256:  ca.FingerprintSHA256(),
		Token:     "vpe_test_token",
		Name:      "keep-explicit-server-mtls-port",
		StateDir:  t.TempDir(),
	})
	if err != nil {
		t.Fatalf("Enroll (second) failed: %v", err)
	}
	if st2.MTLSEndpoint != "https://mtls.example.com:8443" {
		t.Fatalf("expected distinct host mTLS endpoint with explicit port to be preserved, got %q", st2.MTLSEndpoint)
	}
}

func TestEnrollNormalizesSchemelessHostPort(t *testing.T) {
	ts, ca, _ := newMockEnrollTLSServer(t, "https://localhost", "https://localhost")
	endpointWithPort := strings.Replace(ts.URL, "127.0.0.1", "localhost", 1)
	hostPortOnly := strings.TrimPrefix(endpointWithPort, "https://")

	st, err := Enroll(context.Background(), EnrollOptions{
		MTLSEndpoint: hostPortOnly,
		ServerURL:    hostPortOnly,
		CASHA256:     ca.FingerprintSHA256(),
		Token:        "vpe_test_token",
		Name:         "schemeless-port",
		StateDir:     t.TempDir(),
	})
	if err != nil {
		t.Fatalf("Enroll with schemeless host:port failed: %v", err)
	}
	if st.MTLSEndpoint != endpointWithPort || st.ServerURL != endpointWithPort {
		t.Fatalf("expected normalized https:// URL with port %q, got mtls=%q server=%q", endpointWithPort, st.MTLSEndpoint, st.ServerURL)
	}
}

func TestRenewFallbackPoPWorksWithInternalCAOnCustomPort(t *testing.T) {
	stateDir, ca := setupTestEnrolledAgent(t, "", "")
	serverCert, _, _, err := ca.IssueServerCert([]string{"localhost", "127.0.0.1"}, nil, 24*time.Hour)
	if err != nil {
		t.Fatalf("IssueServerCert: %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/agent/challenge", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"challenge_id": "ch-1",
			"nonce":        "nonce-1",
		})
	})
	mux.HandleFunc("POST /api/v1/agent/pop", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"ticket": "pop-ticket-1"})
	})
	mux.HandleFunc("POST /api/v1/agent/renew", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Agent-PoP-Ticket") != "pop-ticket-1" {
			http.Error(w, "missing ticket", http.StatusUnauthorized)
			return
		}
		var req struct {
			CSRPEM string `json:"csr_pem"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		certPEM, ident, err := ca.SignAgentCSR([]byte(req.CSRPEM), "user-1", "agent-1", 48*time.Hour)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"client_cert_pem": string(certPEM),
			"ca_cert_pem":     string(ca.CertPEM),
			"serial_hex":      ident.SerialHex,
			"expires_at":      ident.NotAfter.Format(time.RFC3339),
		})
	})

	ts := httptest.NewUnstartedServer(mux)
	ts.TLS = ca.BuildMTLSServerConfig(serverCert, false, nil)
	ts.StartTLS()
	defer ts.Close()

	serverURL := strings.Replace(ts.URL, "127.0.0.1", "localhost", 1)
	st, caPEM, certPEM, keyPEM, err := LoadCredentials(stateDir)
	if err != nil {
		t.Fatalf("LoadCredentials: %v", err)
	}
	st.MTLSEndpoint = "" // Force PoP fallback over ServerURL with custom port + internal Root CA
	st.ServerURL = serverURL
	if err := SaveCredentials(stateDir, st, caPEM, certPEM, keyPEM); err != nil {
		t.Fatalf("SaveCredentials: %v", err)
	}

	renewed, err := RenewCertificate(context.Background(), stateDir)
	if err != nil {
		t.Fatalf("RenewCertificate over internal CA custom port failed: %v", err)
	}
	if renewed.CertSerial == st.CertSerial || renewed.CertSerial == "" {
		t.Fatalf("expected rotated cert serial, old=%q new=%q", st.CertSerial, renewed.CertSerial)
	}
}

// @owasp OWASP-A08-03, ASVS-V12-04
func TestEnrollAbortsBeforeSendingCSROnCAPinMismatch(t *testing.T) {
	rogueCA, err := vpcrypto.GenerateCA("rogue.example.com")
	if err != nil {
		t.Fatalf("GenerateCA rogue: %v", err)
	}
	expectedCA, err := vpcrypto.GenerateCA("legit.example.com")
	if err != nil {
		t.Fatalf("GenerateCA expected: %v", err)
	}

	csrSubmitted := false
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/pki/ca.crt", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(rogueCA.CertPEM)
	})
	mux.HandleFunc("POST /api/v1/agents/enroll", func(w http.ResponseWriter, r *http.Request) {
		csrSubmitted = true
		http.Error(w, "should never be reached", http.StatusInternalServerError)
	})

	// 1. Plain HTTP / system-trusted relay path with rogue CA cert must abort BEFORE sending CSR
	plainTS := httptest.NewServer(mux)
	defer plainTS.Close()

	_, err = Enroll(context.Background(), EnrollOptions{
		ServerURL: plainTS.URL,
		CASHA256:  expectedCA.FingerprintSHA256(),
		Token:     "vpe_secret_token_should_not_be_sent",
		Name:      "mitm-test",
		StateDir:  t.TempDir(),
	})
	if err == nil {
		t.Fatal("expected Enroll to fail on Root CA SHA-256 mismatch over HTTP/relay")
	}
	if csrSubmitted {
		t.Fatal("Enroll MUST abort before sending CSR / token when Root CA SHA-256 mismatches")
	}

	// 2. Direct TLS path with rogue internal CA must also abort BEFORE sending CSR
	serverCert, _, _, err := rogueCA.IssueServerCert([]string{"localhost", "127.0.0.1"}, nil, time.Hour)
	if err != nil {
		t.Fatalf("IssueServerCert: %v", err)
	}
	tlsTS := httptest.NewUnstartedServer(mux)
	tlsTS.TLS = rogueCA.BuildMTLSServerConfig(serverCert, false, nil)
	tlsTS.StartTLS()
	defer tlsTS.Close()

	_, err = Enroll(context.Background(), EnrollOptions{
		MTLSEndpoint: strings.Replace(tlsTS.URL, "127.0.0.1", "localhost", 1),
		CASHA256:     expectedCA.FingerprintSHA256(),
		Token:        "vpe_secret_token_should_not_be_sent",
		Name:         "mitm-tls-test",
		StateDir:     t.TempDir(),
	})
	if err == nil {
		t.Fatal("expected Enroll to fail on Root CA SHA-256 mismatch over TLS")
	}
	if csrSubmitted {
		t.Fatal("Enroll MUST abort before sending CSR over TLS when Root CA SHA-256 mismatches")
	}
}

// @owasp ASVS-V05-05, OWASP-A02-04
func TestSaveCredentialsEnforces0700DirAnd0600PrivateKey(t *testing.T) {
	base := t.TempDir()
	stateDir := filepath.Join(base, "agent-state")
	// Pre-create with overly permissive 0o755 to ensure SaveCredentials tightens to 0o700
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.Chmod(stateDir, 0o755); err != nil {
		t.Fatalf("chmod: %v", err)
	}

	if err := SaveCredentials(stateDir, State{AgentID: "ag-1", Name: "devbox"}, []byte("CA"), []byte("CERT"), []byte("PRIVATE-KEY")); err != nil {
		t.Fatalf("SaveCredentials: %v", err)
	}

	dirInfo, err := os.Stat(stateDir)
	if err != nil {
		t.Fatalf("stat stateDir: %v", err)
	}
	if got := dirInfo.Mode().Perm(); got != 0o700 {
		t.Fatalf("stateDir permissions = %04o, want 0700", got)
	}

	for _, name := range []string{"client.key", "client.crt", "ca.crt", "agent.json"} {
		fi, err := os.Stat(filepath.Join(stateDir, name))
		if err != nil {
			t.Fatalf("stat %s: %v", name, err)
		}
		if got := fi.Mode().Perm(); got != 0o600 {
			t.Fatalf("%s permissions = %04o, want 0600", name, got)
		}
	}
}
