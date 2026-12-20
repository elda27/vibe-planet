package agent

import (
	"fmt"
	"regexp"
	"strings"
)

// NormalizeLoginProvider canonicalizes a provider name for interactive CLI login.
func NormalizeLoginProvider(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "agy", "antigravity":
		return "agy"
	case "agy-acp", "antigravity-acp":
		return "agy-acp"
	case "claude", "claude-code":
		return "claude"
	case "codex":
		return "codex"
	case "copilot", "github-copilot":
		return "copilot"
	case "opencode":
		return "opencode"
	case "gemini":
		return "gemini"
	default:
		return ""
	}
}

// buildProviderLoginCommand maps an allowlisted coding agent provider to its headless-friendly
// interactive CLI login command. Arbitrary commands are never accepted.
func buildProviderLoginCommand(provider string) (bin string, args []string, desc string, err error) {
	switch NormalizeLoginProvider(provider) {
	case "agy":
		return "agy", []string{"login", "--no-browser"}, "agy login --no-browser", nil
	case "agy-acp":
		return "agy", []string{"acp", "--login"}, "agy acp --login", nil
	case "claude":
		return "claude", []string{"auth", "login"}, "claude auth login", nil
	case "codex":
		return "codex", []string{"login", "--device-auth"}, "codex login --device-auth", nil
	case "copilot":
		if _, rerr := resolveProviderBin("copilot"); rerr == nil {
			return "copilot", []string{"login"}, "copilot login", nil
		}
		return "gh", []string{"auth", "login", "--web"}, "gh auth login --web", nil
	case "opencode":
		return "opencode", []string{"auth", "login"}, "opencode auth login", nil
	case "gemini":
		return "gemini", nil, "gemini", nil
	default:
		return "", nil, "", fmt.Errorf("provider %q does not support interactive CLI login", provider)
	}
}

// HeadlessLoginEnv constructs a sanitized process environment for remote CLI OAuth / device-code login.
// Stripping DISPLAY/WAYLAND_DISPLAY prevents CLIs on desktop hosts from opening a browser window
// on the remote host instead of printing the sign-in URL to the PTY.
func HeadlessLoginEnv(workDir string) []string {
	base := SanitizedEnv(workDir)
	out := make([]string, 0, len(base)+2)
	for _, kv := range base {
		upper := strings.ToUpper(kv)
		if strings.HasPrefix(upper, "DISPLAY=") ||
			strings.HasPrefix(upper, "WAYLAND_DISPLAY=") ||
			strings.HasPrefix(upper, "BROWSER=") ||
			strings.HasPrefix(upper, "NO_BROWSER=") {
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "NO_BROWSER=1")
	return out
}

var providerAuthErrorPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bnot\s+logged\s+in\b`),
	regexp.MustCompile(`(?i)\bnot\s+authenticated\b`),
	regexp.MustCompile(`(?i)\bunauthenticated\b`),
	regexp.MustCompile(`(?i)\bauthentication\s+(required|failed|error|expired)\b`),
	regexp.MustCompile(`(?i)\bauthentication_error\b`),
	regexp.MustCompile(`(?i)\blogin\s+required\b`),
	regexp.MustCompile(`(?i)\bplease\s+(log\s*in|sign\s*in|authenticate|re-?authenticate)\b`),
	regexp.MustCompile(`(?i)\bplease\s+run\s+[^\n]*\b(login|/login|auth\s+login)\b`),
	regexp.MustCompile(`(?i)\brun\s+['"` + "`" + `]?(agy|claude|codex|copilot|gh|opencode|gemini)\s+(auth\s+)?login`),
	regexp.MustCompile(`(?i)\bfailed\s+to\s+load\s+(saved\s+)?credentials\b`),
	regexp.MustCompile(`(?i)\bfailed\s+to\s+load\s+stored\s+token\b`),
	regexp.MustCompile(`(?i)\bfailed\s+to\s+unmarshal\s+token\b`),
	regexp.MustCompile(`(?i)\b(no|missing|invalid|expired)\s+(saved\s+)?(credentials|auth\s*token|oauth\s*token|access\s*token|refresh\s*token|api\s*key)\b`),
	regexp.MustCompile(`(?i)\b(oauth\s*token|access\s*token|refresh\s*token|credentials|session)\s+(has\s+)?expired\b`),
	regexp.MustCompile(`(?i)\binvalid\s+api\s+key\b`),
	regexp.MustCompile(`(?i)\bapi\s+key\s+not\s+valid\b`),
	regexp.MustCompile(`(?i)\binvalid_grant\b`),
	regexp.MustCompile(`(?i)\b401\s+unauthorized\b`),
	regexp.MustCompile(`(?i)\bhttp\s*401\b`),
	regexp.MustCompile(`(?i)\bnot\s+logged\s+into\s+any\s+github\s+hosts\b`),
	regexp.MustCompile(`(?i)\bplease\s+set\s+an\s+auth\s+method\b`),
}

// IsProviderAuthError reports whether a failed provider CLI output indicates an authentication or login error.
func IsProviderAuthError(provider, output string) bool {
	if NormalizeLoginProvider(provider) == "" {
		return false
	}
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return false
	}
	for _, re := range providerAuthErrorPatterns {
		if re.MatchString(trimmed) {
			return true
		}
	}
	return false
}
