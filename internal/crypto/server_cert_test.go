package crypto

import (
	"crypto/x509"
	"testing"
	"time"
)

func TestIssueServerCertHandlesIPAddressInDNSNames(t *testing.T) {
	ca, err := GenerateCA("vibe-planet.test")
	if err != nil {
		t.Fatalf("GenerateCA: %v", err)
	}
	tlsCert, _, _, err := ca.IssueServerCert([]string{"localhost", "192.0.2.10", "2001:db8::1"}, nil, time.Hour)
	if err != nil {
		t.Fatalf("IssueServerCert: %v", err)
	}
	leaf, err := x509.ParseCertificate(tlsCert.Certificate[0])
	if err != nil {
		t.Fatalf("ParseCertificate: %v", err)
	}
	for _, host := range []string{"localhost", "192.0.2.10", "2001:db8::1"} {
		if err := leaf.VerifyHostname(host); err != nil {
			t.Fatalf("expected server cert to verify %q, got error: %v", host, err)
		}
	}
}
