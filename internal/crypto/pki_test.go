package crypto

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// @owasp OWASP-A04-02, OWASP-A10-03, ASVS-V11-02
func TestEncryptDecryptRoundtripAndTamper(t *testing.T) {
	key := DeriveKey("super-secret-master-key")
	plain := []byte("-----BEGIN EC PRIVATE KEY-----\ntop-secret\n-----END EC PRIVATE KEY-----")

	ct, err := Encrypt(key, plain)
	if err != nil {
		t.Fatalf("Encrypt failed: %v", err)
	}
	got, err := Decrypt(key, ct)
	if err != nil {
		t.Fatalf("Decrypt failed: %v", err)
	}
	if string(got) != string(plain) {
		t.Fatalf("mismatch: got %q want %q", got, plain)
	}

	// Tamper with ciphertext
	ct[len(ct)-1] ^= 0xff
	if _, err := Decrypt(key, ct); err == nil {
		t.Fatal("expected tampered ciphertext to fail decryption")
	}

	// Wrong key
	wrongKey := DeriveKey("wrong-key")
	if _, err := Decrypt(wrongKey, ct); err == nil {
		t.Fatal("expected wrong key to fail decryption")
	}
}

// @owasp OWASP-A04-03, OWASP-A07-03, OWASP-A08-01, ASVS-V06-10, ASVS-V06-11, ASVS-V11-06, ASVS-V12-01, ASVS-V12-03
func TestPKI_MTLSHandshakeAndRevocation(t *testing.T) {
	ca, err := GenerateCA("vibe-planet.example.com")
	if err != nil {
		t.Fatalf("GenerateCA: %v", err)
	}
	if !ca.IsPostQuantum() || ca.Cert.SignatureAlgorithm != x509.MLDSA87 {
		t.Fatalf("expected ML-DSA-87 Post-Quantum Root CA, got %s", ca.Cert.SignatureAlgorithm)
	}
	reloaded, err := LoadCA(ca.CertPEM, ca.KeyPEM, "vibe-planet.example.com")
	if err != nil {
		t.Fatalf("LoadCA: %v", err)
	}
	if !reloaded.IsPostQuantum() || reloaded.FingerprintSHA256() != ca.FingerprintSHA256() {
		t.Fatalf("reloaded CA mismatch")
	}

	csrPEM, keyPEM, privKey, err := CreateAgentCSR("devbox-1")
	if err != nil {
		t.Fatalf("CreateAgentCSR: %v", err)
	}
	certPEM, ident, err := reloaded.SignAgentCSR(csrPEM, "user-alice", "agent-001", 14*24*time.Hour)
	if err != nil {
		t.Fatalf("SignAgentCSR: %v", err)
	}
	if ident.Algorithm != "ML-DSA-65" {
		t.Fatalf("expected ML-DSA-65 agent certificate, got %s", ident.Algorithm)
	}
	if ident.UserID != "user-alice" || ident.AgentID != "agent-001" {
		t.Fatalf("unexpected identity: %+v", ident)
	}
	if ident.SPIFFEID != "spiffe://vibe-planet.example.com/users/user-alice/agents/agent-001" {
		t.Fatalf("unexpected SPIFFE ID: %s", ident.SPIFFEID)
	}

	// Test Proof-of-Possession signature verification
	certObj, parsedIdent, err := reloaded.VerifyClientCertPEM(certPEM)
	if err != nil {
		t.Fatalf("VerifyClientCertPEM: %v", err)
	}
	if parsedIdent.SerialHex != ident.SerialHex {
		t.Fatalf("serial mismatch")
	}
	sig, err := SignChallenge(privKey, "random-nonce-123")
	if err != nil {
		t.Fatalf("SignChallenge: %v", err)
	}
	if err := VerifyChallengeSignature(certObj, "random-nonce-123", sig); err != nil {
		t.Fatalf("VerifyChallengeSignature valid failed: %v", err)
	}
	if err := VerifyChallengeSignature(certObj, "tampered-nonce", sig); err == nil {
		t.Fatal("expected tampered nonce to fail verification")
	}

	// Test real TLS 1.3 mTLS server handshake + live revocation
	serverCert, _, _, err := reloaded.IssueServerCert([]string{"localhost"}, nil, 24*time.Hour)
	if err != nil {
		t.Fatalf("IssueServerCert: %v", err)
	}
	revoked := false
	tlsCfg := reloaded.BuildMTLSServerConfig(serverCert, true, func(id AgentIdentity) error {
		if revoked {
			return errors.New("certificate revoked")
		}
		return nil
	})

	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
			http.Error(w, "missing cert", http.StatusUnauthorized)
			return
		}
		id, err := reloaded.VerifyClientCert(r.TLS.PeerCertificates[0])
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		if r.TLS.Version != tls.VersionTLS13 {
			http.Error(w, "expected TLS 1.3", http.StatusUpgradeRequired)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(id.SPIFFEID))
	}))
	ts.TLS = tlsCfg
	ts.StartTLS()
	defer ts.Close()

	// 1. Enrolled agent connects over TLS 1.3 mTLS -> succeeds
	clientTLS, err := BuildAgentMTLSClientConfig(reloaded.CertPEM, certPEM, keyPEM, "localhost")
	if err != nil {
		t.Fatalf("BuildAgentMTLSClientConfig: %v", err)
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: clientTLS}}
	resp, err := client.Get(ts.URL)
	if err != nil {
		t.Fatalf("mTLS GET failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}

	// 2. Client with NO certificate -> TLS handshake rejected
	noCertClient := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: reloaded.CertPool(), ServerName: "localhost"}}}
	if _, err := noCertClient.Get(ts.URL); err == nil {
		t.Fatal("expected unauthenticated client without cert to be rejected")
	}

	// 3. Revoked certificate -> TLS handshake immediately rejected
	revoked = true
	freshClient := &http.Client{Transport: &http.Transport{TLSClientConfig: clientTLS.Clone()}}
	if _, err := freshClient.Get(ts.URL); err == nil {
		t.Fatal("expected revoked client certificate to be rejected during TLS handshake")
	}

	// 4. Certificate from a rogue CA -> rejected
	rogueCA, _ := GenerateCA("vibe-planet.example.com")
	rogueCertPEM, _, err := rogueCA.SignAgentCSR(csrPEM, "user-alice", "agent-001", time.Hour)
	if err != nil {
		t.Fatalf("rogue sign: %v", err)
	}
	if _, _, err := reloaded.VerifyClientCertPEM(rogueCertPEM); err == nil {
		t.Fatal("expected rogue CA certificate to be rejected")
	}

	// 5. Post-Quantum ML-DSA-87 agent release signing & verification
	relSig, err := reloaded.SignAgentRelease("linux", "amd64", "1.2.0-pq", "deadbeef", 1024)
	if err != nil {
		t.Fatalf("SignAgentRelease: %v", err)
	}
	if err := VerifyAgentReleaseSignature(reloaded.Cert, "linux", "amd64", "1.2.0-pq", "deadbeef", 1024, relSig); err != nil {
		t.Fatalf("VerifyAgentReleaseSignature valid failed: %v", err)
	}
	if err := VerifyAgentReleaseSignature(reloaded.Cert, "linux", "amd64", "1.2.0-pq", "tampered", 1024, relSig); err == nil {
		t.Fatal("expected tampered sha256 release signature to fail")
	}
	if err := VerifyAgentReleaseSignature(rogueCA.Cert, "linux", "amd64", "1.2.0-pq", "deadbeef", 1024, relSig); err == nil {
		t.Fatal("expected rogue CA verification of release signature to fail")
	}
}
