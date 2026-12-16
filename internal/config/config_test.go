package config

import (
	"testing"
)

// @owasp OWASP-A02-02, ASVS-V13-06
func TestDefaultServerConfigHasNoPersonalDomain(t *testing.T) {
	cfg := DefaultServerConfig()
	if cfg.TrustDomain != "" {
		t.Fatalf("expected DefaultServerConfig().TrustDomain to be empty so it derives from base_url, got %q", cfg.TrustDomain)
	}
}

func TestLoadServerConfigDerivesTrustDomainFromBaseURL(t *testing.T) {
	t.Setenv("VP_DATABASE_URL", "postgres://user:pass@localhost:5432/vibe_planet")
	t.Setenv("VP_BASE_URL", "https://vibe.example.com")
	t.Setenv("VP_TRUST_DOMAIN", "")

	cfg, err := LoadServerConfig("")
	if err != nil {
		t.Fatalf("LoadServerConfig failed: %v", err)
	}
	if cfg.TrustDomain != "vibe.example.com" {
		t.Fatalf("expected TrustDomain to be derived as %q, got %q", "vibe.example.com", cfg.TrustDomain)
	}
}

func TestLoadServerConfigRespectsExplicitTrustDomain(t *testing.T) {
	t.Setenv("VP_DATABASE_URL", "postgres://user:pass@localhost:5432/vibe_planet")
	t.Setenv("VP_BASE_URL", "https://vibe.example.com")
	t.Setenv("VP_TRUST_DOMAIN", "custom.trust.example.com")

	cfg, err := LoadServerConfig("")
	if err != nil {
		t.Fatalf("LoadServerConfig failed: %v", err)
	}
	if cfg.TrustDomain != "custom.trust.example.com" {
		t.Fatalf("expected explicit TrustDomain %q, got %q", "custom.trust.example.com", cfg.TrustDomain)
	}
}
