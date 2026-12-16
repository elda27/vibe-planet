package config

import (
	"slices"
	"testing"
)

func TestLoadServerConfigAddsAgentRelayHostnameToMTLSDNSNames(t *testing.T) {
	t.Setenv("VP_DATABASE_URL", "postgres://user:pass@localhost:5432/vibe_planet")
	t.Setenv("VP_BASE_URL", "https://vibe.example.com")
	t.Setenv("VP_MTLS_PUBLIC_URL", "https://agent.example.com:8443")
	t.Setenv("VP_AGENT_RELAY_URL", "https://relay.example.com:9443")

	cfg, err := LoadServerConfig("")
	if err != nil {
		t.Fatalf("LoadServerConfig failed: %v", err)
	}
	if cfg.MTLSPublicURL != "https://agent.example.com:8443" {
		t.Fatalf("MTLSPublicURL port not preserved: %q", cfg.MTLSPublicURL)
	}
	if cfg.AgentRelayURL != "https://relay.example.com:9443" {
		t.Fatalf("AgentRelayURL port not preserved: %q", cfg.AgentRelayURL)
	}
	for _, host := range []string{"agent.example.com", "relay.example.com", "vibe.example.com"} {
		if !slices.Contains(cfg.MTLSDNSNames, host) {
			t.Fatalf("expected %q in MTLSDNSNames, got %v", host, cfg.MTLSDNSNames)
		}
	}
}
