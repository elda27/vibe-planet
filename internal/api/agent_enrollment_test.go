package api

import (
	"strings"
	"testing"
)

// @owasp OWASP-A05-02, ASVS-V01-02
func TestBuildEnrollmentCommands(t *testing.T) {
	fg, daemon := buildEnrollmentCommands(
		"https://vibe-planet-agent.example.com",
		"https://agent.vibe-planet.example.com",
		"deadbeef0123456789",
		"devbox-01",
		"vpe_secret123",
	)

	wantBase := "vibe-planet-agent enroll --server 'https://vibe-planet-agent.example.com' --mtls-server 'https://agent.vibe-planet.example.com' --ca-sha256 deadbeef0123456789 --name 'devbox-01' --token vpe_secret123"
	if fg != wantBase+" && vibe-planet-agent run" {
		t.Fatalf("unexpected foreground command:\ngot:  %s\nwant: %s", fg, wantBase+" && vibe-planet-agent run")
	}
	if daemon != wantBase+" && vibe-planet-agent service install" {
		t.Fatalf("unexpected daemon command:\ngot:  %s\nwant: %s", daemon, wantBase+" && vibe-planet-agent service install")
	}

	// Shell metacharacters must be safely quoted in both commands
	fgUnsafe, daemonUnsafe := buildEnrollmentCommands(
		"https://relay.example.com",
		"https://mtls.example.com",
		"cafebabe",
		"$(id)`whoami`'evil'",
		"vpe_tok",
	)
	for label, cmd := range map[string]string{"foreground": fgUnsafe, "daemon": daemonUnsafe} {
		if !strings.Contains(cmd, `--name '$(id)`+"`whoami`"+`'\''evil'\'''`) {
			t.Fatalf("%s command did not safely single-quote agent name: %s", label, cmd)
		}
	}
}
