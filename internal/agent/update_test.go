package agent

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	vpcrypto "github.com/elda27/vibe-planet/internal/crypto"
	"github.com/elda27/vibe-planet/internal/hub"
)

func setupTestEnrolledAgent(t *testing.T, mtlsURL, relayURL string) (stateDir string, ca *vpcrypto.CA) {
	t.Helper()
	var err error
	ca, err = vpcrypto.GenerateCA("vibe-planet.test")
	if err != nil {
		t.Fatalf("GenerateCA: %v", err)
	}
	csrPEM, keyPEM, _, err := vpcrypto.CreateAgentCSR("test-agent")
	if err != nil {
		t.Fatalf("CreateAgentCSR: %v", err)
	}
	certPEM, ident, err := ca.SignAgentCSR(csrPEM, "user-1", "agent-1", 24*time.Hour)
	if err != nil {
		t.Fatalf("SignAgentCSR: %v", err)
	}
	stateDir = t.TempDir()
	st := State{
		AgentID:       "agent-1",
		UserID:        "user-1",
		Name:          "test-agent",
		ServerURL:     relayURL,
		MTLSEndpoint:  mtlsURL,
		SPIFFEID:      ident.SPIFFEID,
		CertSerial:    ident.SerialHex,
		CertExpiresAt: ident.NotAfter.Format(time.RFC3339),
	}
	if err := SaveCredentials(stateDir, st, ca.CertPEM, certPEM, keyPEM); err != nil {
		t.Fatalf("SaveCredentials: %v", err)
	}
	return stateDir, ca
}

// @owasp OWASP-A08-01, OWASP-A08-02, ASVS-V15-02
func TestApplyUpdate_MTLS_VerifyAndAtomicReplace(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script smoke test requires unix")
	}

	newPayload := []byte("#!/bin/sh\necho \"vibe-planet-agent 1.3.0-pq\"\n")
	sumArr := sha256.Sum256(newPayload)
	newSHA := hex.EncodeToString(sumArr[:])

	var ca *vpcrypto.CA
	var stateDir string

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/agent/releases/download", func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
			http.Error(w, "mTLS required", http.StatusUnauthorized)
			return
		}
		if _, err := ca.VerifyClientCert(r.TLS.PeerCertificates[0]); err != nil {
			http.Error(w, "invalid cert", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(newPayload)
	})

	stateDir, ca = setupTestEnrolledAgent(t, "", "")
	serverCert, _, _, err := ca.IssueServerCert([]string{"127.0.0.1", "localhost"}, nil, 24*time.Hour)
	if err != nil {
		t.Fatalf("IssueServerCert: %v", err)
	}
	ts := httptest.NewUnstartedServer(mux)
	ts.TLS = ca.BuildMTLSServerConfig(serverCert, true, nil)
	ts.StartTLS()
	defer ts.Close()

	// Update state with the live mTLS test server URL (use localhost to match cert SAN)
	mtlsURL := strings.Replace(ts.URL, "127.0.0.1", "localhost", 1)
	st, caPEM, certPEM, keyPEM, err := LoadCredentials(stateDir)
	if err != nil {
		t.Fatalf("LoadCredentials: %v", err)
	}
	st.MTLSEndpoint = mtlsURL
	if err := SaveCredentials(stateDir, st, caPEM, certPEM, keyPEM); err != nil {
		t.Fatalf("SaveCredentials: %v", err)
	}

	targetBin := filepath.Join(t.TempDir(), "vibe-planet-agent")
	oldPayload := []byte("#!/bin/sh\necho old\n")
	if err := os.WriteFile(targetBin, oldPayload, 0o755); err != nil {
		t.Fatalf("write old bin: %v", err)
	}

	sig, err := ca.SignAgentRelease(runtime.GOOS, runtime.GOARCH, "1.3.0-pq", newSHA, int64(len(newPayload)))
	if err != nil {
		t.Fatalf("SignAgentRelease: %v", err)
	}

	params := hub.AgentUpdateParams{
		OS:           runtime.GOOS,
		Arch:         runtime.GOARCH,
		Version:      "1.3.0-pq",
		SHA256:       newSHA,
		Size:         int64(len(newPayload)),
		SignatureB64: base64.StdEncoding.EncodeToString(sig),
		DownloadPath: "/api/v1/agent/releases/download?os=" + runtime.GOOS + "&arch=" + runtime.GOARCH,
	}

	// 1. Successful signed update + smoke test + atomic replace
	res, replacedPath, err := ApplyUpdate(context.Background(), stateDir, params, SelfUpdateOptions{TargetPath: targetBin})
	if err != nil {
		t.Fatalf("ApplyUpdate failed: %v", err)
	}
	if !res.Updated || !res.Restarting || res.NewSHA256 != newSHA || res.NewVersion != "1.3.0-pq" {
		t.Fatalf("unexpected update result: %+v", res)
	}
	if replacedPath != targetBin {
		t.Fatalf("unexpected replaced path: got %s want %s", replacedPath, targetBin)
	}
	gotBytes, err := os.ReadFile(targetBin)
	if err != nil {
		t.Fatalf("read replaced bin: %v", err)
	}
	if string(gotBytes) != string(newPayload) {
		t.Fatalf("binary contents not replaced")
	}

	// 2. Running again without Force -> AlreadyUpToDate (no download/restart)
	res2, _, err := ApplyUpdate(context.Background(), stateDir, params, SelfUpdateOptions{TargetPath: targetBin})
	if err != nil {
		t.Fatalf("second ApplyUpdate failed: %v", err)
	}
	if res2.Updated || !res2.AlreadyUpToDate {
		t.Fatalf("expected already up to date, got %+v", res2)
	}

	// 3. Forged signature from rogue CA -> rejected BEFORE touching binary
	rogueCA, _ := vpcrypto.GenerateCA("evil.test")
	badSig, _ := rogueCA.SignAgentRelease(runtime.GOOS, runtime.GOARCH, "9.9.9", newSHA, int64(len(newPayload)))
	badParams := params
	badParams.Force = true
	badParams.Version = "9.9.9"
	badParams.SignatureB64 = base64.StdEncoding.EncodeToString(badSig)
	if _, _, err := ApplyUpdate(context.Background(), stateDir, badParams, SelfUpdateOptions{TargetPath: targetBin}); err == nil {
		t.Fatal("expected rogue CA signature to be rejected")
	}
}

// @owasp OWASP-A08-01, OWASP-A08-02, ASVS-V15-02
func TestApplyUpdate_RejectsTamperedDownloadAndBrokenBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script smoke test requires unix")
	}

	expectedPayload := []byte("#!/bin/sh\necho ok\n")
	tamperedPayload := []byte("#!/bin/sh\necho EVIL\n")
	brokenPayload := []byte("#!/bin/sh\nexit 1\n")

	var serveBytes []byte
	var ca *vpcrypto.CA

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/agent/challenge", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"challenge_id": "c1", "nonce": "nonce-123"})
	})
	mux.HandleFunc("POST /api/v1/agent/pop", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"ticket": "ticket-ok"})
	})
	mux.HandleFunc("GET /api/v1/agent/releases/download", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Agent-PoP-Ticket") != "ticket-ok" {
			http.Error(w, "missing ticket", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write(serveBytes)
	})

	relay := httptest.NewServer(mux)
	defer relay.Close()

	stateDir, ca := setupTestEnrolledAgent(t, "", relay.URL)
	targetBin := filepath.Join(t.TempDir(), "vibe-planet-agent")
	orig := []byte("#!/bin/sh\necho original\n")
	if err := os.WriteFile(targetBin, orig, 0o755); err != nil {
		t.Fatalf("write orig: %v", err)
	}

	// Case A: Server streams tampered bytes whose SHA-256 doesn't match the signed descriptor
	serveBytes = tamperedPayload
	expSum := sha256.Sum256(expectedPayload)
	expSHA := hex.EncodeToString(expSum[:])
	sig, _ := ca.SignAgentRelease(runtime.GOOS, runtime.GOARCH, "1.3.0-pq", expSHA, int64(len(expectedPayload)))
	_, _, err := ApplyUpdate(context.Background(), stateDir, hub.AgentUpdateParams{
		OS:           runtime.GOOS,
		Arch:         runtime.GOARCH,
		Version:      "1.3.0-pq",
		SHA256:       expSHA,
		Size:         int64(len(expectedPayload)),
		SignatureB64: base64.StdEncoding.EncodeToString(sig),
		DownloadPath: "/api/v1/agent/releases/download",
	}, SelfUpdateOptions{TargetPath: targetBin})
	if err == nil {
		t.Fatal("expected tampered download to fail verification")
	}
	if after, _ := os.ReadFile(targetBin); string(after) != string(orig) {
		t.Fatal("original binary should remain untouched after failed hash check")
	}

	// Case B: Signed broken binary fails smoke test -> original binary remains untouched!
	serveBytes = brokenPayload
	brSum := sha256.Sum256(brokenPayload)
	brSHA := hex.EncodeToString(brSum[:])
	brSig, _ := ca.SignAgentRelease(runtime.GOOS, runtime.GOARCH, "1.3.1-broken", brSHA, int64(len(brokenPayload)))
	_, _, err = ApplyUpdate(context.Background(), stateDir, hub.AgentUpdateParams{
		OS:           runtime.GOOS,
		Arch:         runtime.GOARCH,
		Version:      "1.3.1-broken",
		SHA256:       brSHA,
		Size:         int64(len(brokenPayload)),
		SignatureB64: base64.StdEncoding.EncodeToString(brSig),
		DownloadPath: "/api/v1/agent/releases/download",
	}, SelfUpdateOptions{TargetPath: targetBin})
	if err == nil || !strings.Contains(err.Error(), "self-check") {
		t.Fatalf("expected smoke test failure, got %v", err)
	}
	if after, _ := os.ReadFile(targetBin); string(after) != string(orig) {
		t.Fatal("original binary should remain untouched after failed smoke test")
	}
}
