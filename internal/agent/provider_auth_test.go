package agent

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// @owasp ASVS-V15-04
func TestBuildProviderLoginCommand(t *testing.T) {
	hasCopilot := func(bin string) (string, error) {
		if bin == "copilot" {
			return "/usr/local/bin/copilot", nil
		}
		return "", errors.New("not found")
	}
	noCopilot := func(bin string) (string, error) {
		return "", errors.New("not found")
	}

	tests := []struct {
		name     string
		provider string
		resolve  func(string) (string, error)
		wantBin  string
		wantArgs []string
		wantDesc string
		wantErr  bool
	}{
		{"agy", "agy", hasCopilot, "agy", []string{"login", "--no-browser"}, "agy login --no-browser", false},
		{"antigravity", "antigravity", hasCopilot, "agy", []string{"login", "--no-browser"}, "agy login --no-browser", false},
		{"claude", "claude", hasCopilot, "claude", []string{"auth", "login"}, "claude auth login", false},
		{"codex", "codex", hasCopilot, "codex", []string{"login", "--device-auth"}, "codex login --device-auth", false},
		{"copilot standalone device code", "copilot", hasCopilot, "copilot", []string{"login", "--device-code"}, "copilot login --device-code", false},
		{"github-copilot alias standalone device code", "github-copilot", hasCopilot, "copilot", []string{"login", "--device-code"}, "copilot login --device-code", false},
		{"copilot gh fallback", "copilot", noCopilot, "gh", []string{"auth", "login", "--web"}, "gh auth login --web", false},
		{"opencode", "opencode", hasCopilot, "opencode", []string{"auth", "login"}, "opencode auth login", false},
		{"gemini", "gemini", hasCopilot, "gemini", nil, "gemini", false},
		{"shell rejected", "shell", hasCopilot, "", nil, "", true},
		{"command injection rejected", "rm -rf /", hasCopilot, "", nil, "", true},
		{"empty rejected", "", hasCopilot, "", nil, "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			bin, args, desc, err := buildProviderLoginCommandWithResolver(tc.provider, tc.resolve)
			if tc.wantErr {
				if err == nil {
					t.Errorf("provider %q: expected error, got %s %v", tc.provider, bin, args)
				}
				return
			}
			if err != nil {
				t.Errorf("provider %q: unexpected error: %v", tc.provider, err)
				return
			}
			if bin != tc.wantBin {
				t.Errorf("provider %q: got bin %q, want %q", tc.provider, bin, tc.wantBin)
			}
			if !reflect.DeepEqual(args, tc.wantArgs) {
				t.Errorf("provider %q: got args %v, want %v", tc.provider, args, tc.wantArgs)
			}
			if desc != tc.wantDesc {
				t.Errorf("provider %q: got desc %q, want %q", tc.provider, desc, tc.wantDesc)
			}
		})
	}
}

func TestResolveProviderLoginArgs(t *testing.T) {
	t.Run("keeps --device-code when copilot login --help documents it", func(t *testing.T) {
		var probed []string
		runner := func(_ context.Context, resolvedBin string, args ...string) (string, error) {
			probed = append([]string{resolvedBin}, args...)
			return `Usage:
  copilot login [flags]

Flags:
  --device-code   Force the OAuth device code flow
  --web-flow      Force the browser-based (web) authentication flow
`, nil
		}
		got := resolveProviderLoginArgsWithRunner(context.Background(), "copilot", "/usr/local/bin/copilot", []string{"login", "--device-code"}, runner)
		if !reflect.DeepEqual(got, []string{"login", "--device-code"}) {
			t.Fatalf("got args %v, want [login --device-code]", got)
		}
		if !reflect.DeepEqual(probed, []string{"/usr/local/bin/copilot", "login", "--help"}) {
			t.Fatalf("unexpected probe command: %v", probed)
		}
	})

	t.Run("omits --device-code for legacy copilot CLI whose login --help predates web-flow and device-code", func(t *testing.T) {
		runner := func(_ context.Context, _ string, _ ...string) (string, error) {
			return `Usage: copilot login [options]

Options:
  --host <url>   Authenticate with a GitHub Enterprise Cloud instance
  -h, --help     Display help for command
`, nil
		}
		got := resolveProviderLoginArgsWithRunner(context.Background(), "copilot", "/usr/local/bin/copilot", []string{"login", "--device-code"}, runner)
		if !reflect.DeepEqual(got, []string{"login"}) {
			t.Fatalf("got args %v, want [login]", got)
		}
	})

	t.Run("keeps --device-code on probe error so localhost web-flow is never silently selected", func(t *testing.T) {
		runner := func(_ context.Context, _ string, _ ...string) (string, error) {
			return "", errors.New("timeout")
		}
		got := resolveProviderLoginArgsWithRunner(context.Background(), "copilot", "/usr/local/bin/copilot", []string{"login", "--device-code"}, runner)
		if !reflect.DeepEqual(got, []string{"login", "--device-code"}) {
			t.Fatalf("got args %v, want [login --device-code]", got)
		}
	})

	t.Run("does not probe non-copilot or gh fallback commands", func(t *testing.T) {
		called := false
		runner := func(_ context.Context, _ string, _ ...string) (string, error) {
			called = true
			return "", nil
		}
		gotCodex := resolveProviderLoginArgsWithRunner(context.Background(), "codex", "/usr/local/bin/codex", []string{"login", "--device-auth"}, runner)
		if called || !reflect.DeepEqual(gotCodex, []string{"login", "--device-auth"}) {
			t.Fatalf("unexpected codex result: called=%v args=%v", called, gotCodex)
		}
		gotGH := resolveProviderLoginArgsWithRunner(context.Background(), "copilot", "/usr/bin/gh", []string{"auth", "login", "--web"}, runner)
		if called || !reflect.DeepEqual(gotGH, []string{"auth", "login", "--web"}) {
			t.Fatalf("unexpected gh fallback result: called=%v args=%v", called, gotGH)
		}
	})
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
		{"codex", `codex account/rateLimits/read: rpc error (-32603): failed to fetch codex rate limits: GET https://chatgpt.com/backend-api/wham/usage failed: 401 Unauthorized; content-type=text/plain; body={ "error": { "message": "Provided authentication token is expired. Please try signing...`},
		{"codex", `{"error":{"message":"Provided authentication token is expired. Please try signing in again.","code":"token_expired"}}`},
		{"agy", "Error: authentication token is expired. Please try signing in again."},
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
	t.Setenv("GH_BROWSER", "/usr/bin/chromium")
	t.Setenv("VP_MASTER_KEY", "supersecret")

	env := HeadlessLoginEnv("/tmp")
	var hasNoBrowser bool
	for _, kv := range env {
		if strings.HasPrefix(kv, "DISPLAY=") ||
			strings.HasPrefix(kv, "WAYLAND_DISPLAY=") ||
			strings.HasPrefix(kv, "BROWSER=") ||
			strings.HasPrefix(kv, "GH_BROWSER=") ||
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
