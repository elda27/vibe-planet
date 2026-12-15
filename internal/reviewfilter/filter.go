package reviewfilter

import (
	"fmt"
	"path"
	"strings"
)

const DefaultCommitMessageTemplate = "chore: apply reviewed changes ({count} files)"

// Config controls how suspicious/sensitive files are filtered during Apply.
type Config struct {
	Enabled             bool     `json:"enabled"`
	FilterNewFilesOnly  bool     `json:"filter_new_files_only"`
	DisabledCategories  []string `json:"disabled_categories"`
	CustomDenyPatterns  []string `json:"custom_deny_patterns"`
	CustomAllowPatterns []string `json:"custom_allow_patterns"`
}

// Decision describes whether a file path is blocked by the filter.
type Decision struct {
	Blocked  bool   `json:"blocked"`
	Category string `json:"category,omitempty"`
	Reason   string `json:"reason,omitempty"`
	Rule     string `json:"rule,omitempty"`
}

// DefaultConfig returns safe defaults (enabled, filtering newly created suspicious files).
func DefaultConfig() Config {
	return Config{
		Enabled:             true,
		FilterNewFilesOnly:  true,
		DisabledCategories:  []string{},
		CustomDenyPatterns:  []string{},
		CustomAllowPatterns: []string{},
	}
}

func normalizeRelPath(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.ReplaceAll(s, "\\", "/")
	for strings.HasPrefix(s, "./") {
		s = strings.TrimPrefix(s, "./")
	}
	s = strings.TrimPrefix(s, "/")
	return s
}

// MatchPattern checks whether relPath matches a glob pattern (case-insensitive).
// Patterns without '/' match the file basename or full path; patterns with '/' match
// the full path or any trailing subpath segment. Supports '**' recursive wildcard.
func MatchPattern(pattern, relPath string) bool {
	pat := strings.ToLower(normalizeRelPath(pattern))
	p := strings.ToLower(normalizeRelPath(relPath))
	if pat == "" || p == "" {
		return false
	}
	base := path.Base(p)

	if !strings.Contains(pat, "/") {
		if ok, _ := path.Match(pat, base); ok {
			return true
		}
		if ok, _ := path.Match(pat, p); ok {
			return true
		}
		return false
	}

	if matchSegments(strings.Split(pat, "/"), strings.Split(p, "/")) {
		return true
	}
	// Also allow subpath suffix match for relative directory patterns like ".aws/credentials"
	// inside nested directories (e.g. "home/.aws/credentials") when pattern doesn't start with "**".
	if !strings.HasPrefix(pat, "**/") {
		if matchSegments(append([]string{"**"}, strings.Split(pat, "/")...), strings.Split(p, "/")) {
			return true
		}
	}
	return false
}

func matchSegments(patSegs, pathSegs []string) bool {
	if len(patSegs) == 0 {
		return len(pathSegs) == 0
	}
	if patSegs[0] == "**" {
		// '**' matches zero or more path segments
		for i := 0; i <= len(pathSegs); i++ {
			if matchSegments(patSegs[1:], pathSegs[i:]) {
				return true
			}
		}
		return false
	}
	if len(pathSegs) == 0 {
		return false
	}
	ok, err := path.Match(patSegs[0], pathSegs[0])
	if err != nil || !ok {
		return false
	}
	return matchSegments(patSegs[1:], pathSegs[1:])
}

// Evaluate determines if relPath should be blocked under cfg.
func Evaluate(cfg Config, relPath string, isNew bool) Decision {
	if !cfg.Enabled {
		return Decision{}
	}
	if cfg.FilterNewFilesOnly && !isNew {
		return Decision{}
	}
	norm := normalizeRelPath(relPath)
	if norm == "" {
		return Decision{}
	}

	// 1. User custom allowlist always wins.
	for _, pat := range cfg.CustomAllowPatterns {
		if pat = strings.TrimSpace(pat); pat != "" && MatchPattern(pat, norm) {
			return Decision{}
		}
	}

	// 2. User custom denylist.
	for _, pat := range cfg.CustomDenyPatterns {
		if pat = strings.TrimSpace(pat); pat != "" && MatchPattern(pat, norm) {
			return Decision{
				Blocked:  true,
				Category: "custom",
				Reason:   "カスタムフィルタに一致しました",
				Rule:     pat,
			}
		}
	}

	// 3. Built-in safe exceptions (e.g. .env.example, *.pub) prevent false positives.
	for _, ex := range defaultSafeExceptions {
		if MatchPattern(ex, norm) {
			return Decision{}
		}
	}

	// 4. Built-in preset categories.
	disabled := make(map[string]bool, len(cfg.DisabledCategories))
	for _, id := range cfg.DisabledCategories {
		disabled[strings.TrimSpace(id)] = true
	}

	for _, cat := range DefaultPresets() {
		if disabled[cat.ID] {
			continue
		}
		for _, pat := range cat.Patterns {
			if MatchPattern(pat, norm) {
				return Decision{
					Blocked:  true,
					Category: cat.ID,
					Reason:   cat.Name,
					Rule:     pat,
				}
			}
		}
	}

	return Decision{}
}

// FormatCommitMessage renders a commit message from template and applied file paths.
func FormatCommitMessage(tmpl string, paths []string) string {
	t := strings.TrimSpace(tmpl)
	if t == "" {
		t = DefaultCommitMessageTemplate
	}
	fileList := strings.Join(paths, ", ")
	if len(paths) > 4 {
		fileList = strings.Join(paths[:4], ", ") + fmt.Sprintf(" (+%d more)", len(paths)-4)
	}
	msg := strings.ReplaceAll(t, "{count}", fmt.Sprintf("%d", len(paths)))
	msg = strings.ReplaceAll(msg, "{files}", fileList)
	return strings.TrimSpace(msg)
}
