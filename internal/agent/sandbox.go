package agent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func hasWindowsDrivePrefix(p string) bool {
	return len(p) >= 2 && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) && p[1] == ':'
}

func pathEqualForOS(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

func relHasSubdirForOS(rel, subdir string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(rel, subdir) ||
			(len(rel) > len(subdir) && strings.EqualFold(rel[:len(subdir)], subdir) && (rel[len(subdir)] == filepath.Separator || rel[len(subdir)] == '/'))
	}
	return rel == subdir || strings.HasPrefix(rel, subdir+string(filepath.Separator))
}

// ResolveSafePath resolves relPath strictly inside rootDir, blocking symlink escapes,
// Windows drive/UNC escapes, and ".." traversal.
func ResolveSafePath(rootDir, relPath string) (string, error) {
	if rootDir == "" {
		return "", errors.New("workspace root is empty")
	}
	if strings.ContainsRune(relPath, 0) {
		return "", errors.New("invalid NUL byte in path")
	}
	// Reject Windows drive-letter paths (e.g. C:\..., C:foo) and UNC paths (\\host\share, //host/share).
	if hasWindowsDrivePrefix(relPath) || strings.HasPrefix(relPath, `\\`) || strings.HasPrefix(relPath, "//") {
		return "", errors.New("path escapes workspace boundary")
	}
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return "", fmt.Errorf("abs root: %w", err)
	}
	evalRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		evalRoot = absRoot
	}

	normalized := strings.ReplaceAll(relPath, `\`, "/")
	normalized = strings.TrimLeft(normalized, "/")
	cleaned := filepath.Clean(filepath.FromSlash(normalized))
	if cleaned == "." || cleaned == "" {
		return evalRoot, nil
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", errors.New("path escapes workspace boundary")
	}
	candidate := filepath.Join(evalRoot, cleaned)

	// Walk up to deepest existing parent to resolve symlinks cleanly even for new files
	existing := candidate
	var suffix []string
	for {
		if _, err := os.Lstat(existing); err == nil {
			break
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			break
		}
		suffix = append([]string{filepath.Base(existing)}, suffix...)
		existing = parent
	}
	resolved, err := filepath.EvalSymlinks(existing)
	if err != nil {
		resolved = existing
	}
	for _, part := range suffix {
		resolved = filepath.Join(resolved, part)
	}

	rel, err := filepath.Rel(evalRoot, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("path escapes workspace boundary")
	}
	return resolved, nil
}

// ValidateAllowedRoot ensures targetPath is inside one of the agent's configured allowed_roots
// (or inside the agent's managed worktrees directory).
func ValidateAllowedRoot(targetPath string, allowedRoots []string, worktreesDir string) (string, error) {
	absTarget, err := filepath.Abs(targetPath)
	if err != nil {
		return "", err
	}
	evalTarget, err := filepath.EvalSymlinks(absTarget)
	if err != nil {
		evalTarget = absTarget
	}

	roots := make([]string, 0, len(allowedRoots)+1)
	if worktreesDir != "" {
		roots = append(roots, worktreesDir)
	}
	roots = append(roots, allowedRoots...)

	if len(roots) == 0 {
		return "", errors.New("no allowed_roots configured on agent")
	}

	for _, r := range roots {
		absR, err := filepath.Abs(r)
		if err != nil {
			continue
		}
		evalR, err := filepath.EvalSymlinks(absR)
		if err != nil {
			evalR = absR
		}
		rel, err := filepath.Rel(evalR, evalTarget)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return evalTarget, nil
		}
	}
	return "", fmt.Errorf("path %q is outside agent allowed_roots", targetPath)
}

// SanitizedEnv returns the process environment stripped of Vibe Planet agent/server secrets
// and control-plane proxy credentials so spawned coding agents and PTY shells cannot read them,
// while preserving or applying separated child-process external proxy variables.
// Matching is case-insensitive so Windows mixed-case environment variables cannot bypass filtering.
func SanitizedEnv(workDir string) []string {
	blockedPrefixes := []string{
		"VP_MASTER_KEY=",
		"VP_DATABASE_URL=",
		"VP_ENROLL_TOKEN=",
		"VP_TOKEN=",
		"VP_OIDC_CLIENT_SECRET=",
		"VP_BOOTSTRAP_PASSWORD=",
		"VP_AGENT_KEY",
		"VP_PROXY_",
		"VP_AGENT_PROXY_",
		"VP_CLI_PROXY_",
		"VP_CHILD_HTTP_PROXY=",
		"VP_CHILD_HTTPS_PROXY=",
		"VP_CHILD_NO_PROXY=",
		"DATABASE_URI=",
		"TUNNEL_TOKEN=",
		"CLOUDFLARE_API_TOKEN=",
	}
	childHTTP, childHTTPS, childNoProxy := getChildProxyEnv()

	in := os.Environ()
	out := make([]string, 0, len(in)+9)
	for _, kv := range in {
		upper := strings.ToUpper(kv)
		blocked := false
		for _, p := range blockedPrefixes {
			if strings.HasPrefix(upper, p) {
				blocked = true
				break
			}
		}
		if blocked {
			continue
		}
		// Deduplicate keys we explicitly set below (important on Windows where env keys are case-insensitive).
		if strings.HasPrefix(upper, "TERM=") || strings.HasPrefix(upper, "COLORTERM=") || (workDir != "" && strings.HasPrefix(upper, "PWD=")) {
			continue
		}
		if childHTTP != "" && strings.HasPrefix(upper, "HTTP_PROXY=") {
			continue
		}
		if childHTTPS != "" && strings.HasPrefix(upper, "HTTPS_PROXY=") {
			continue
		}
		if childNoProxy != "" && strings.HasPrefix(upper, "NO_PROXY=") {
			continue
		}
		out = append(out, kv)
	}
	if childHTTP != "" {
		out = append(out, "HTTP_PROXY="+childHTTP, "http_proxy="+childHTTP)
	}
	if childHTTPS != "" {
		out = append(out, "HTTPS_PROXY="+childHTTPS, "https_proxy="+childHTTPS)
	}
	if childNoProxy != "" {
		out = append(out, "NO_PROXY="+childNoProxy, "no_proxy="+childNoProxy)
	}
	out = append(out, "TERM=xterm-256color", "COLORTERM=truecolor")
	if workDir != "" {
		out = append(out, "PWD="+workDir)
	}
	return out
}
