package agent

import (
	"strings"
	"testing"
)

// @owasp ASVS-V15-04
func TestBuildProviderLoginCommand(t *testing.T) {
	tests := []struct {
		provider string
		wantBin  string
		wantArg0 string
		wantErr  bool
	}{
		{"agy", "agy", "login", false},
		{"antigravity", "agy", "login", false},
		{"claude", "claude", "auth", false},
		{"codex", "codex", "login", false},
		{"opencode", "opencode", "auth", false},
		{"gemini", "gemini", "", false},
		{"shell", "", "", true},
		{"rm -rf /", "", "", true},
		{"", "", "", true},
	}
	for _, tc := range tests {
		bin, args, _, err := buildProviderLoginCommand(tc.provider)
		if tc.wantErr {
			if err == nil {
				t.Errorf("provider %q: expected error, got %s %v", tc.provider, bin, args)
			}
			continue
		}
		if err != nil {
			t.Errorf("provider %q: unexpected error: %v", tc.provider, err)
			continue
		}
		if bin != tc.wantBin {
			t.Errorf("provider %q: got bin %q, want %q", tc.provider, bin, tc.wantBin)
		}
		if tc.wantArg0 != "" && (len(args) == 0 || args[0] != tc.wantArg0) {
			t.Errorf("provider %q: got args %v, want first arg %q", tc.provider, args, tc.wantArg0)
		}
	}
}

func TestIsProviderAuthError(t *testing.T) {
	positives := []struct {
		provider string
		output   string
	}{
		{"agy", "Failed to load stored token from keyring, falling back to file\nError: failed to load saved credentials: failed to unmarshal token: unexpected end of JSON input"},
		{"agy", "Error: not logged in. Please run `agy login` to sign in."},
		{"claude", "Invalid API key · Please run /login"},
		{"claude", "Error: OAuth token has expired. Please run claude auth login."},
		{"codex", "401 Unauthorized: token expired, please run codex login"},
		{"copilot", "You are not logged into any GitHub hosts. To use GitHub CLI in a GitHub Actions workflow, set the GH_TOKEN environment variable."},
		{"gemini", "Please set an Auth method in your ~/.gemini/settings.json"},
		{"opencode", "Error: not authenticated. Run opencode auth login."},
	}
	for _, tc := range positives {
		if !IsProviderAuthError(tc.provider, tc.output) {
			t.Errorf("expected IsProviderAuthError(%q, %q) = true", tc.provider, tc.output)
		}
	}

	negatives := []struct {
		provider string
		output   string
	}{
		{"shell", "Error: 401 Unauthorized"},
		{"agy", "syntax error: unexpected token near line 12"},
		{"claude", "Build succeeded with 0 warnings."},
		{"codex", "Tests passed: 42/42"},
	}
	for _, tc := range negatives {
		if IsProviderAuthError(tc.provider, tc.output) {
			t.Errorf("expected IsProviderAuthError(%q, %q) = false", tc.provider, tc.output)
		}
	}
}

func TestHeadlessLoginEnv(t *testing.T) {
	t.Setenv("DISPLAY", ":0")
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	t.Setenv("BROWSER", "/usr/bin/firefox")
	t.Setenv("VP_MASTER_KEY", "supersecret")

	env := HeadlessLoginEnv("/tmp")
	var hasNoBrowser bool
	for _, kv := range env {
		if strings.HasPrefix(kv, "DISPLAY=") ||
			strings.HasPrefix(kv, "WAYLAND_DISPLAY=") ||
			strings.HasPrefix(kv, "BROWSER=") ||
			strings.HasPrefix(kv, "VP_MASTER_KEY=") {
			t.Errorf("unexpected env var leaked into headless login env: %s", kv)
		}
		if kv == "NO_BROWSER=1" {
			hasNoBrowser = true
		}
	}
	if !hasNoBrowser {
		t.Error("expected NO_BROWSER=1 in headless login env")
	}
}

// @owasp ASVS-V15-04
func TestBuildProviderCommandAllowlistRejectsArbitraryProvider(t *testing.T) {
	// Explicit allowed providers return fixed binary + argument arrays
	for _, prov := range []string{"claude", "codex", "agy", "gemini", "opencode", "copilot", "shell"} {
		bin, args, _ := buildProviderCommand(prov, "", "", "hello; rm -rf /", "", "")
		if bin == "" || len(args) == 0 {
			t.Fatalf("expected allowed provider %q to build a command, got bin=%q args=%v", prov, bin, args)
		}
	}

	// Unlisted/arbitrary providers must NEVER fall through to shell execution
	for _, bad := range []string{"python3", "bash", "/bin/sh", "evil;id", "", "unknown-cli"} {
		bin, args, _ := buildProviderCommand(bad, "", "", "whoami", "", "")
		if bin != "" || len(args) != 0 {
			t.Fatalf("expected unlisted provider %q to be rejected, got bin=%q args=%v", bad, bin, args)
		}
	}
}
