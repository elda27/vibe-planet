package crypto

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"strings"
	"time"
)

// PostQuantumCurvePreferences prioritizes NIST FIPS 203 ML-KEM hybrid key exchanges on TLS 1.3.
var PostQuantumCurvePreferences = []tls.CurveID{
	tls.X25519MLKEM768,
	tls.SecP384r1MLKEM1024,
	tls.SecP256r1MLKEM768,
	tls.X25519,
	tls.CurveP384,
	tls.CurveP256,
}

// CA represents Vibe Planet's Post-Quantum (NIST FIPS 204 ML-DSA-87) internal Certificate Authority.
type CA struct {
	Cert        *x509.Certificate
	Key         crypto.Signer
	CertPEM     []byte
	KeyPEM      []byte
	TrustDomain string
}

// AgentIdentity is the cryptographically verified identity extracted from an agent's X.509 client cert.
type AgentIdentity struct {
	UserID      string
	AgentID     string
	SPIFFEID    string
	SerialHex   string
	Fingerprint string
	Algorithm   string
	NotBefore   time.Time
	NotAfter    time.Time
	CertPEM     string
}

// GenerateCA creates a fresh NIST FIPS 204 ML-DSA-87 (Post-Quantum Level 5 / CNSA 2.0) Root CA valid for 10 years.
func GenerateCA(trustDomain string) (*CA, error) {
	key, err := mldsa.GenerateKey(mldsa.MLDSA87())
	if err != nil {
		return nil, fmt.Errorf("generate ML-DSA-87 root ca key: %w", err)
	}
	serial, err := randomSerial()
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:         "Vibe Planet Post-Quantum Root CA (ML-DSA-87)",
			Organization:       []string{"Vibe Planet"},
			OrganizationalUnit: []string{trustDomain},
		},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
		SignatureAlgorithm:    x509.MLDSA87,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.PublicKey(), key)
	if err != nil {
		return nil, fmt.Errorf("create ML-DSA-87 ca cert: %w", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("marshal PKCS8 ML-DSA-87 ca key: %w", err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	return &CA{
		Cert:        cert,
		Key:         key,
		CertPEM:     certPEM,
		KeyPEM:      keyPEM,
		TrustDomain: trustDomain,
	}, nil
}

// LoadCA parses a persisted PEM-encoded CA certificate and private key (ML-DSA PKCS#8 or legacy ECDSA).
func LoadCA(certPEM, keyPEM []byte, trustDomain string) (*CA, error) {
	cb, _ := pem.Decode(certPEM)
	if cb == nil {
		return nil, errors.New("invalid ca cert pem")
	}
	cert, err := x509.ParseCertificate(cb.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse ca cert: %w", err)
	}
	signer, err := ParsePrivateKeyPEM(keyPEM)
	if err != nil {
		return nil, fmt.Errorf("parse ca key: %w", err)
	}
	return &CA{
		Cert:        cert,
		Key:         signer,
		CertPEM:     certPEM,
		KeyPEM:      keyPEM,
		TrustDomain: trustDomain,
	}, nil
}

// IsPostQuantum reports whether this Root CA uses a quantum-resistant ML-DSA key.
func (ca *CA) IsPostQuantum() bool {
	return ca != nil && ca.Cert != nil && ca.Cert.PublicKeyAlgorithm == x509.MLDSA
}

// AlgorithmName returns a human-readable description of the Root CA key/signature algorithm.
func (ca *CA) AlgorithmName() string {
	if ca == nil || ca.Cert == nil {
		return "unknown"
	}
	return ca.Cert.SignatureAlgorithm.String()
}

// FingerprintSHA256 returns the lowercase hex SHA-256 digest of the Root CA DER certificate.
func (ca *CA) FingerprintSHA256() string {
	sum := sha256.Sum256(ca.Cert.Raw)
	return hex.EncodeToString(sum[:])
}

// CertPool returns an x509.CertPool containing only this internal CA.
func (ca *CA) CertPool() *x509.CertPool {
	pool := x509.NewCertPool()
	pool.AddCert(ca.Cert)
	return pool
}

// IssueServerCert issues a Post-Quantum ML-DSA-65 server TLS certificate signed by the ML-DSA-87 Root CA.
func (ca *CA) IssueServerCert(dnsNames []string, ips []net.IP, ttl time.Duration) (tls.Certificate, []byte, []byte, error) {
	key, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		return tls.Certificate{}, nil, nil, fmt.Errorf("generate ML-DSA-65 server key: %w", err)
	}
	serial, err := randomSerial()
	if err != nil {
		return tls.Certificate{}, nil, nil, err
	}
	now := time.Now().UTC()
	allIPs := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}
	allIPs = append(allIPs, ips...)
	cleanDNS := make([]string, 0, len(dnsNames))
	for _, raw := range dnsNames {
		h := strings.TrimSpace(raw)
		if h == "" {
			continue
		}
		if ip := net.ParseIP(strings.TrimPrefix(strings.TrimSuffix(h, "]"), "[")); ip != nil {
			allIPs = append(allIPs, ip)
			continue
		}
		cleanDNS = append(cleanDNS, h)
	}
	cn := ca.TrustDomain
	if len(cleanDNS) > 0 {
		cn = cleanDNS[0]
	}

	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   cn,
			Organization: []string{"Vibe Planet Control Plane"},
		},
		DNSNames:              cleanDNS,
		IPAddresses:           allIPs,
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.Add(ttl),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.Cert, key.PublicKey(), ca.Key)
	if err != nil {
		return tls.Certificate{}, nil, nil, fmt.Errorf("sign server cert: %w", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return tls.Certificate{}, nil, nil, err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	tlsCert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return tls.Certificate{}, nil, nil, err
	}
	return tlsCert, certPEM, keyPEM, nil
}

// CreateAgentCSR generates a fresh Post-Quantum NIST FIPS 204 ML-DSA-65 keypair and PKCS#10 CSR locally.
// The private key never leaves the agent host.
func CreateAgentCSR(agentName string) (csrPEM []byte, keyPEM []byte, key *mldsa.PrivateKey, err error) {
	key, err = mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		return nil, nil, nil, fmt.Errorf("generate ML-DSA-65 agent key: %w", err)
	}
	tmpl := &x509.CertificateRequest{
		Subject: pkix.Name{
			CommonName: agentName,
		},
		SignatureAlgorithm: x509.MLDSA65,
	}
	csrDER, err := x509.CreateCertificateRequest(rand.Reader, tmpl, key)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("create ML-DSA-65 csr: %w", err)
	}
	csrPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER})
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, nil, err
	}
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	return csrPEM, keyPEM, key, nil
}

// SignAgentCSR validates the PKCS#10 CSR signature (ML-DSA-44/65/87 or ECDSA P-256+)
// and issues an X.509 client certificate cryptographically bound to (userID, agentID) via SPIFFE SAN URI.
func (ca *CA) SignAgentCSR(csrPEM []byte, userID, agentID string, ttl time.Duration) (certPEM []byte, ident AgentIdentity, err error) {
	block, _ := pem.Decode(csrPEM)
	if block == nil {
		return nil, AgentIdentity{}, errors.New("invalid CSR PEM")
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		return nil, AgentIdentity{}, fmt.Errorf("parse CSR: %w", err)
	}
	if err := csr.CheckSignature(); err != nil {
		return nil, AgentIdentity{}, fmt.Errorf("invalid CSR signature: %w", err)
	}

	var algoLabel string
	switch pub := csr.PublicKey.(type) {
	case *mldsa.PublicKey:
		algoLabel = pub.Parameters().String()
	case *ecdsa.PublicKey:
		if pub.Curve.Params().BitSize < 256 {
			return nil, AgentIdentity{}, errors.New("ECDSA key must be at least 256 bits")
		}
		algoLabel = fmt.Sprintf("ECDSA-P%d", pub.Curve.Params().BitSize)
	default:
		return nil, AgentIdentity{}, errors.New("unsupported CSR public key type (use ML-DSA-65/87 or ECDSA P-256+)")
	}

	serial, err := randomSerial()
	if err != nil {
		return nil, AgentIdentity{}, err
	}
	spiffeURI := &url.URL{
		Scheme: "spiffe",
		Host:   ca.TrustDomain,
		Path:   fmt.Sprintf("/users/%s/agents/%s", userID, agentID),
	}
	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:         agentID,
			Organization:       []string{"Vibe Planet Agent"},
			OrganizationalUnit: []string{"user:" + userID},
		},
		URIs:                  []*url.URL{spiffeURI},
		NotBefore:             now.Add(-2 * time.Minute),
		NotAfter:              now.Add(ttl),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.Cert, csr.PublicKey, ca.Key)
	if err != nil {
		return nil, AgentIdentity{}, fmt.Errorf("sign agent cert: %w", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, AgentIdentity{}, err
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	fp := sha256.Sum256(der)
	ident = AgentIdentity{
		UserID:      userID,
		AgentID:     agentID,
		SPIFFEID:    spiffeURI.String(),
		SerialHex:   formatSerial(serial),
		Fingerprint: hex.EncodeToString(fp[:]),
		Algorithm:   algoLabel,
		NotBefore:   cert.NotBefore,
		NotAfter:    cert.NotAfter,
		CertPEM:     string(certPEM),
	}
	return certPEM, ident, nil
}

// VerifyClientCert verifies a presented X.509 client certificate against the internal Post-Quantum CA
// and extracts the strictly bound (userID, agentID) from its SPIFFE SAN URI.
func (ca *CA) VerifyClientCert(cert *x509.Certificate) (AgentIdentity, error) {
	if cert == nil {
		return AgentIdentity{}, errors.New("missing client certificate")
	}
	opts := x509.VerifyOptions{
		Roots:       ca.CertPool(),
		CurrentTime: time.Now().UTC(),
		KeyUsages:   []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	if _, err := cert.Verify(opts); err != nil {
		return AgentIdentity{}, fmt.Errorf("client cert chain verification failed: %w", err)
	}
	userID, agentID, spiffeID, err := parseSPIFFE(cert.URIs, ca.TrustDomain)
	if err != nil {
		return AgentIdentity{}, err
	}
	fp := sha256.Sum256(cert.Raw)
	return AgentIdentity{
		UserID:      userID,
		AgentID:     agentID,
		SPIFFEID:    spiffeID,
		SerialHex:   formatSerial(cert.SerialNumber),
		Fingerprint: hex.EncodeToString(fp[:]),
		Algorithm:   cert.SignatureAlgorithm.String(),
		NotBefore:   cert.NotBefore,
		NotAfter:    cert.NotAfter,
	}, nil
}

// VerifyClientCertPEM parses and verifies a PEM-encoded client certificate.
func (ca *CA) VerifyClientCertPEM(certPEM []byte) (*x509.Certificate, AgentIdentity, error) {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return nil, AgentIdentity{}, errors.New("invalid client cert PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, AgentIdentity{}, fmt.Errorf("parse client cert: %w", err)
	}
	ident, err := ca.VerifyClientCert(cert)
	if err != nil {
		return nil, AgentIdentity{}, err
	}
	return cert, ident, nil
}

// SignChallenge signs a server-issued challenge nonce with the agent's private key (ML-DSA or ECDSA)
// for proof-of-possession when traversing TLS-terminating proxies such as Cloudflare Tunnel.
func SignChallenge(signer crypto.Signer, nonce string) ([]byte, error) {
	msg := []byte("vibe-planet:pop:v1:" + nonce)
	switch k := signer.(type) {
	case *mldsa.PrivateKey:
		return k.Sign(rand.Reader, msg, crypto.Hash(0))
	case *ecdsa.PrivateKey:
		digest := sha256.Sum256(msg)
		return ecdsa.SignASN1(rand.Reader, k, digest[:])
	default:
		return nil, fmt.Errorf("unsupported signing key type %T", signer)
	}
}

// VerifyChallengeSignature verifies a Proof-of-Possession signature against the verified client cert's public key.
func VerifyChallengeSignature(cert *x509.Certificate, nonce string, sig []byte) error {
	return verifyDomainSignature(cert, []byte("vibe-planet:pop:v1:"+nonce), sig, "proof-of-possession")
}

func agentReleaseMessage(goos, goarch, ver, sha256Hex string, size int64) []byte {
	return []byte(fmt.Sprintf("vibe-planet:agent-release:v1:%s|%s|%s|%s|%d",
		strings.ToLower(strings.TrimSpace(goos)),
		strings.ToLower(strings.TrimSpace(goarch)),
		strings.TrimSpace(ver),
		strings.ToLower(strings.TrimSpace(sha256Hex)),
		size,
	))
}

// SignAgentRelease signs an agent binary release descriptor using the internal Root CA key (ML-DSA-87).
// Agents verify this signature against their pinned ca.crt before installing an update.
func (ca *CA) SignAgentRelease(goos, goarch, ver, sha256Hex string, size int64) ([]byte, error) {
	if ca == nil || ca.Key == nil {
		return nil, errors.New("ca signing key unavailable")
	}
	msg := agentReleaseMessage(goos, goarch, ver, sha256Hex, size)
	return signDomainMessage(ca.Key, msg)
}

// VerifyAgentReleaseSignature verifies a release descriptor signature against a pinned Root CA certificate.
func VerifyAgentReleaseSignature(caCert *x509.Certificate, goos, goarch, ver, sha256Hex string, size int64, sig []byte) error {
	if caCert == nil {
		return errors.New("ca certificate is required")
	}
	msg := agentReleaseMessage(goos, goarch, ver, sha256Hex, size)
	return verifyDomainSignature(caCert, msg, sig, "agent release")
}

func signDomainMessage(signer crypto.Signer, msg []byte) ([]byte, error) {
	switch k := signer.(type) {
	case *mldsa.PrivateKey:
		return k.Sign(rand.Reader, msg, crypto.Hash(0))
	case *ecdsa.PrivateKey:
		digest := sha256.Sum256(msg)
		return ecdsa.SignASN1(rand.Reader, k, digest[:])
	default:
		return nil, fmt.Errorf("unsupported signing key type %T", signer)
	}
}

func verifyDomainSignature(cert *x509.Certificate, msg, sig []byte, label string) error {
	switch pub := cert.PublicKey.(type) {
	case *mldsa.PublicKey:
		if err := mldsa.Verify(pub, msg, sig, nil); err != nil {
			return fmt.Errorf("invalid ML-DSA %s signature", label)
		}
		return nil
	case *ecdsa.PublicKey:
		digest := sha256.Sum256(msg)
		if !ecdsa.VerifyASN1(pub, digest[:], sig) {
			return fmt.Errorf("invalid ECDSA %s signature", label)
		}
		return nil
	default:
		return fmt.Errorf("unsupported certificate public key type %T", cert.PublicKey)
	}
}

// RevocationChecker checks whether a client certificate serial is currently active (not revoked).
type RevocationChecker func(ident AgentIdentity) error

// BuildMTLSServerConfig constructs a Post-Quantum TLS 1.3 mutual-TLS server config
// using ML-KEM hybrid key exchange and ML-DSA certificates.
func (ca *CA) BuildMTLSServerConfig(serverCert tls.Certificate, requireClientCert bool, checkRevocation RevocationChecker) *tls.Config {
	clientAuth := tls.VerifyClientCertIfGiven
	if requireClientCert {
		clientAuth = tls.RequireAndVerifyClientCert
	}
	return &tls.Config{
		MinVersion:       tls.VersionTLS13,
		CurvePreferences: PostQuantumCurvePreferences,
		Certificates:     []tls.Certificate{serverCert},
		ClientCAs:        ca.CertPool(),
		ClientAuth:       clientAuth,
		VerifyPeerCertificate: func(rawCerts [][]byte, verifiedChains [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				if requireClientCert {
					return errors.New("client certificate required")
				}
				return nil
			}
			cert, err := x509.ParseCertificate(rawCerts[0])
			if err != nil {
				return fmt.Errorf("parse peer cert: %w", err)
			}
			ident, err := ca.VerifyClientCert(cert)
			if err != nil {
				return err
			}
			if checkRevocation != nil {
				if err := checkRevocation(ident); err != nil {
					return err
				}
			}
			return nil
		},
	}
}

// BuildAgentMTLSClientConfig constructs a Post-Quantum TLS 1.3 client config for vibe-planet-agent.
func BuildAgentMTLSClientConfig(caCertPEM, clientCertPEM, clientKeyPEM []byte, serverName string) (*tls.Config, error) {
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caCertPEM) {
		return nil, errors.New("invalid CA certificate PEM")
	}
	clientCert, err := tls.X509KeyPair(clientCertPEM, clientKeyPEM)
	if err != nil {
		return nil, fmt.Errorf("load client keypair: %w", err)
	}
	return &tls.Config{
		MinVersion:       tls.VersionTLS13,
		CurvePreferences: PostQuantumCurvePreferences,
		RootCAs:          pool,
		Certificates:     []tls.Certificate{clientCert},
		ServerName:       serverName,
	}, nil
}

// ParsePrivateKeyPEM parses a PEM-encoded ML-DSA (PKCS#8) or ECDSA private key.
func ParsePrivateKeyPEM(keyPEM []byte) (crypto.Signer, error) {
	block, _ := pem.Decode(keyPEM)
	if block == nil {
		return nil, errors.New("invalid private key PEM")
	}
	if parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		if s, ok := parsed.(crypto.Signer); ok {
			return s, nil
		}
		return nil, fmt.Errorf("parsed PKCS8 key %T does not implement crypto.Signer", parsed)
	}
	if ec, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
		return ec, nil
	}
	return nil, errors.New("unsupported private key format")
}

// ParseCertPEM parses a single X.509 certificate from PEM.
func ParseCertPEM(certPEM []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return nil, errors.New("invalid cert PEM")
	}
	return x509.ParseCertificate(block.Bytes)
}

// CertFingerprintSHA256 returns the lowercase hex SHA-256 fingerprint of a parsed certificate.
func CertFingerprintSHA256(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.Raw)
	return hex.EncodeToString(sum[:])
}

func parseSPIFFE(uris []*url.URL, expectedTrustDomain string) (userID, agentID, raw string, err error) {
	for _, u := range uris {
		if u.Scheme != "spiffe" {
			continue
		}
		if !strings.EqualFold(u.Host, expectedTrustDomain) {
			return "", "", "", fmt.Errorf("spiffe trust domain mismatch: got %q want %q", u.Host, expectedTrustDomain)
		}
		parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
		if len(parts) == 4 && parts[0] == "users" && parts[2] == "agents" && parts[1] != "" && parts[3] != "" {
			return parts[1], parts[3], u.String(), nil
		}
	}
	return "", "", "", errors.New("missing valid SPIFFE URI SAN in client certificate")
}

func randomSerial() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 128)
	n, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return nil, fmt.Errorf("random serial: %w", err)
	}
	if n.Sign() == 0 {
		n.SetInt64(1)
	}
	return n, nil
}

func formatSerial(n *big.Int) string {
	b := n.Bytes()
	return hex.EncodeToString(b)
}
