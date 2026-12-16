package reviewfilter

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// CommitDiffFile describes a changed file and its unified diff for commit message generation.
type CommitDiffFile struct {
	Path      string
	OldPath   string
	Status    string // "added", "modified", "deleted", "renamed", "untracked"
	IsNew     bool
	Additions int
	Deletions int
	Patch     string
}

var (
	ansiEscapeRe       = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]`)
	conventionalLineRe = regexp.MustCompile(`^(feat|fix|docs|style|refactor|perf|test|build|ci|chore|revert)(\([a-zA-Z0-9._/-]+\))?!?: \S`)
	labelPrefixRe      = regexp.MustCompile(`(?i)^(commit\s+message|suggested\s+commit(\s+message)?|message|subject|output|title)\s*[:：]\s*`)
	goFuncDeclRe       = regexp.MustCompile(`^func\s+(?:\([^)]*\)\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*\(`)
	goTypeDeclRe       = regexp.MustCompile(`^type\s+([A-Za-z_][A-Za-z0-9_]*)\s+(?:struct|interface)\b`)
	tsDeclRe           = regexp.MustCompile(`^(?:export\s+)?(?:default\s+)?(?:async\s+)?(?:function|class|interface|type)\s+([A-Za-z_][A-Za-z0-9_]*)`)
	tsConstFuncRe      = regexp.MustCompile(`^(?:export\s+)?const\s+([A-Za-z_][A-Za-z0-9_]*)\s*=`)
	pyDeclRe           = regexp.MustCompile(`^(?:async\s+)?(?:def|class)\s+([A-Za-z_][A-Za-z0-9_]*)`)
	rustDeclRe         = regexp.MustCompile(`^(?:pub\s+)?(?:async\s+)?(?:fn|struct|enum|trait)\s+([A-Za-z_][A-Za-z0-9_]*)`)
	hunkContextRe      = regexp.MustCompile(`^@@\s+[^@]+\s+@@\s+(.+)$`)
	fixSignalRe        = regexp.MustCompile(`(?i)\b(fix(ed|es|ing)?|bug|nil\s*check|null\s*check|guard|fallback|prevent|avoid|crash|panic|race|timeout|retry|sanitize|validate|escape)\b`)
)

// GenerateCommitMessageFromDiff deterministically generates a meaningful Conventional Commit
// subject line by analyzing the target files, statuses, directories, and diff hunks.
func GenerateCommitMessageFromDiff(files []CommitDiffFile, language string) string {
	lang := strings.ToLower(strings.TrimSpace(language))
	if len(files) == 0 {
		if lang == "ja" {
			return "chore: 変更内容を反映"
		}
		return "chore: update repository files"
	}

	normFiles := make([]CommitDiffFile, 0, len(files))
	seen := make(map[string]bool, len(files))
	for _, f := range files {
		p := normalizeRelPath(f.Path)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		cp := f
		cp.Path = p
		cp.OldPath = normalizeRelPath(f.OldPath)
		if cp.Status == "" {
			if cp.IsNew {
				cp.Status = "added"
			} else {
				cp.Status = "modified"
			}
		}
		normFiles = append(normFiles, cp)
	}
	if len(normFiles) == 0 {
		if lang == "ja" {
			return "chore: 変更内容を反映"
		}
		return "chore: update repository files"
	}

	commitType := inferCommitType(normFiles)
	scope := inferCommitScope(normFiles)
	prefix := commitType
	if scope != "" {
		prefix = fmt.Sprintf("%s(%s)", commitType, scope)
	}

	desc := buildCommitDescription(normFiles, commitType, lang)
	full := prefix + ": " + desc
	return clampCommitSubject(full, 72)
}

func isDocPath(p string) bool {
	low := strings.ToLower(p)
	base := path.Base(low)
	if strings.HasSuffix(low, ".md") || strings.HasSuffix(low, ".mdx") || strings.HasSuffix(low, ".rst") || strings.HasSuffix(low, ".txt") {
		return true
	}
	return strings.HasPrefix(low, "docs/") || strings.HasPrefix(base, "readme") || strings.HasPrefix(base, "changelog") || strings.HasPrefix(base, "license")
}

func isTestPath(p string) bool {
	low := strings.ToLower(p)
	base := path.Base(low)
	return strings.HasSuffix(base, "_test.go") ||
		strings.Contains(base, ".test.") ||
		strings.Contains(base, ".spec.") ||
		strings.HasPrefix(low, "test/") ||
		strings.HasPrefix(low, "tests/") ||
		strings.Contains(low, "/e2e/") ||
		strings.HasPrefix(low, "e2e/") ||
		strings.Contains(low, "/__tests__/")
}

func isCIPath(p string) bool {
	low := strings.ToLower(p)
	base := path.Base(low)
	return strings.HasPrefix(low, ".github/") ||
		strings.HasPrefix(low, ".gitlab-ci") ||
		strings.HasPrefix(low, ".circleci/") ||
		base == "jenkinsfile"
}

func isBuildOrConfigPath(p string) bool {
	low := strings.ToLower(p)
	base := path.Base(low)
	switch base {
	case "go.mod", "go.sum", "package.json", "package-lock.json", "pnpm-lock.yaml", "yarn.lock",
		"dockerfile", "makefile", "cargo.toml", "cargo.lock", "pyproject.toml", "requirements.txt",
		"tsconfig.json", "vite.config.ts", "vite.config.js", "playwright.config.ts":
		return true
	}
	return strings.HasPrefix(base, "dockerfile.") ||
		strings.HasPrefix(base, "docker-compose") ||
		strings.HasPrefix(low, "deploy/") ||
		strings.HasSuffix(low, ".yaml") ||
		strings.HasSuffix(low, ".yml") ||
		strings.HasSuffix(low, ".toml")
}

func isStylePath(p string) bool {
	low := strings.ToLower(p)
	return strings.HasSuffix(low, ".css") || strings.HasSuffix(low, ".scss") || strings.HasSuffix(low, ".less") || strings.HasSuffix(low, ".sass")
}

func inferCommitType(files []CommitDiffFile) string {
	allDocs := true
	allTests := true
	allCI := true
	allBuild := true
	allStyle := true
	allNew := true
	allDeleted := true
	allRenamed := true

	totalAdds := 0
	totalDels := 0
	hasFixSignal := false
	hasAddedSymbol := false

	for _, f := range files {
		if !isDocPath(f.Path) {
			allDocs = false
		}
		if !isTestPath(f.Path) {
			allTests = false
		}
		if !isCIPath(f.Path) {
			allCI = false
		}
		if !isBuildOrConfigPath(f.Path) {
			allBuild = false
		}
		if !isStylePath(f.Path) {
			allStyle = false
		}
		if f.Status != "added" && f.Status != "untracked" && !f.IsNew {
			allNew = false
		}
		if f.Status != "deleted" {
			allDeleted = false
		}
		if f.Status != "renamed" {
			allRenamed = false
		}
		totalAdds += f.Additions
		totalDels += f.Deletions

		addedSyms, _, patchFix := analyzePatch(f.Patch)
		if len(addedSyms) > 0 {
			hasAddedSymbol = true
		}
		if patchFix {
			hasFixSignal = true
		}
	}

	switch {
	case allDocs:
		return "docs"
	case allTests:
		return "test"
	case allCI:
		return "ci"
	case allStyle:
		return "style"
	case allBuild:
		return "build"
	case allDeleted:
		return "chore"
	case allRenamed:
		return "refactor"
	case allNew:
		return "feat"
	case hasFixSignal && !hasAddedSymbol && totalAdds <= totalDels+25:
		return "fix"
	case hasAddedSymbol || (totalAdds > 0 && totalAdds >= totalDels*2 && totalAdds >= 8):
		return "feat"
	case totalDels > totalAdds*2 && totalDels >= 10:
		return "refactor"
	case hasFixSignal:
		return "fix"
	default:
		return "refactor"
	}
}

func inferCommitScope(files []CommitDiffFile) string {
	scopes := make([]string, 0, len(files))
	seen := make(map[string]bool)
	for _, f := range files {
		sc := scopeForPath(f.Path)
		if sc != "" && !seen[sc] {
			seen[sc] = true
			scopes = append(scopes, sc)
		}
	}
	if len(scopes) == 1 {
		return scopes[0]
	}
	if len(scopes) == 0 {
		return ""
	}
	// If all files live under the same top-level area (e.g. web/... or internal/...)
	topDirs := make(map[string]bool)
	for _, f := range files {
		segs := strings.Split(f.Path, "/")
		if len(segs) > 1 {
			topDirs[segs[0]] = true
		} else {
			topDirs[""] = true
		}
	}
	if len(topDirs) == 1 {
		for k := range topDirs {
			if k != "" && k != "internal" && k != "src" && k != "pkg" {
				return sanitizeScope(k)
			}
		}
	}
	return ""
}

func scopeForPath(p string) string {
	segs := strings.Split(p, "/")
	if len(segs) <= 1 {
		return ""
	}
	// Skip generic wrapper directories to pick a meaningful domain/module scope.
	skip := map[string]bool{
		"internal": true,
		"pkg":      true,
		"src":      true,
		"lib":      true,
		"app":      true,
		"apps":     true,
		"packages": true,
	}
	dirs := segs[:len(segs)-1]
	// Special case: web/src/pages or web/src/components -> prefer "web" or subdir
	if len(dirs) >= 2 && dirs[0] == "web" {
		if len(dirs) >= 3 && (dirs[1] == "src" || dirs[1] == "e2e") {
			if dirs[2] == "components" || dirs[2] == "pages" || dirs[2] == "utils" || dirs[2] == "api" {
				return "web"
			}
			return sanitizeScope(dirs[2])
		}
		return "web"
	}
	if len(dirs) >= 2 && dirs[0] == ".github" {
		return "ci"
	}
	for _, d := range dirs {
		if !skip[strings.ToLower(d)] {
			return sanitizeScope(d)
		}
	}
	return sanitizeScope(dirs[len(dirs)-1])
}

func sanitizeScope(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, ".")
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	out := b.String()
	if len(out) > 20 {
		out = out[:20]
	}
	return out
}

func extractDeclSymbol(line string) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "*") {
		return ""
	}
	for _, re := range []*regexp.Regexp{goFuncDeclRe, goTypeDeclRe, tsDeclRe, tsConstFuncRe, pyDeclRe, rustDeclRe} {
		if m := re.FindStringSubmatch(trimmed); len(m) >= 2 {
			sym := m[1]
			if len(sym) >= 2 && len(sym) <= 48 && sym != "init" && sym != "main" {
				return sym
			}
		}
	}
	return ""
}

func analyzePatch(patch string) (addedSymbols []string, touchedSymbols []string, hasFixSignal bool) {
	if strings.TrimSpace(patch) == "" {
		return nil, nil, false
	}
	seenAdd := make(map[string]bool)
	seenTouched := make(map[string]bool)

	for _, line := range strings.Split(patch, "\n") {
		if strings.HasPrefix(line, "@@") {
			if m := hunkContextRe.FindStringSubmatch(line); len(m) >= 2 {
				if sym := extractDeclSymbol(m[1]); sym != "" && !seenTouched[sym] {
					seenTouched[sym] = true
					touchedSymbols = append(touchedSymbols, sym)
				}
			}
			continue
		}
		if strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---") {
			continue
		}
		if strings.HasPrefix(line, "+") {
			content := line[1:]
			if sym := extractDeclSymbol(content); sym != "" && !seenAdd[sym] {
				seenAdd[sym] = true
				addedSymbols = append(addedSymbols, sym)
			}
			if fixSignalRe.MatchString(content) {
				hasFixSignal = true
			}
		}
	}
	return addedSymbols, touchedSymbols, hasFixSignal
}

func shortFileLabel(p string) string {
	return path.Base(p)
}

func fileStem(p string) string {
	base := path.Base(p)
	ext := path.Ext(base)
	if ext != "" && len(ext) < len(base) {
		return strings.TrimSuffix(base, ext)
	}
	return base
}

func buildCommitDescription(files []CommitDiffFile, commitType, lang string) string {
	if len(files) == 1 {
		f := files[0]
		name := shortFileLabel(f.Path)
		addedSyms, touchedSyms, _ := analyzePatch(f.Patch)

		if lang == "ja" {
			switch f.Status {
			case "added", "untracked":
				if len(addedSyms) > 0 {
					return fmt.Sprintf("%s を追加 (%s)", name, addedSyms[0])
				}
				return fmt.Sprintf("%s を追加", name)
			case "deleted":
				return fmt.Sprintf("%s を削除", name)
			case "renamed":
				if f.OldPath != "" {
					return fmt.Sprintf("%s を %s にリネーム", shortFileLabel(f.OldPath), name)
				}
				return fmt.Sprintf("%s をリネーム", name)
			default:
				if len(addedSyms) > 0 {
					return fmt.Sprintf("%s に %s を追加", name, addedSyms[0])
				}
				if len(touchedSyms) > 0 {
					if commitType == "fix" {
						return fmt.Sprintf("%s の %s を修正", name, touchedSyms[0])
					}
					return fmt.Sprintf("%s の %s を更新", name, touchedSyms[0])
				}
				if commitType == "fix" {
					return fmt.Sprintf("%s を修正", name)
				}
				return fmt.Sprintf("%s を更新", name)
			}
		}

		switch f.Status {
		case "added", "untracked":
			if len(addedSyms) > 0 {
				return fmt.Sprintf("add %s with %s", name, addedSyms[0])
			}
			return fmt.Sprintf("add %s", name)
		case "deleted":
			return fmt.Sprintf("remove %s", name)
		case "renamed":
			if f.OldPath != "" {
				return fmt.Sprintf("rename %s to %s", shortFileLabel(f.OldPath), name)
			}
			return fmt.Sprintf("rename %s", name)
		default:
			if len(addedSyms) > 0 {
				return fmt.Sprintf("add %s in %s", addedSyms[0], name)
			}
			if len(touchedSyms) > 0 {
				verb := "update"
				if commitType == "fix" {
					verb = "fix"
				}
				return fmt.Sprintf("%s %s in %s", verb, touchedSyms[0], name)
			}
			verb := "update"
			if commitType == "fix" {
				verb = "fix"
			}
			return fmt.Sprintf("%s %s", verb, name)
		}
	}

	// Multiple files: summarize action and key filenames/stems
	var addedCount, deletedCount, modifiedCount int
	names := make([]string, 0, len(files))
	seenName := make(map[string]bool)
	for _, f := range files {
		switch f.Status {
		case "added", "untracked":
			addedCount++
		case "deleted":
			deletedCount++
		default:
			modifiedCount++
		}
		label := fileStem(f.Path)
		if label == "" || label == "index" || label == "main" {
			label = shortFileLabel(f.Path)
		}
		if !seenName[label] {
			seenName[label] = true
			names = append(names, label)
		}
	}
	sort.Strings(names)

	verbEn := "update"
	verbJa := "更新"
	switch {
	case addedCount == len(files):
		verbEn = "add"
		verbJa = "追加"
	case deletedCount == len(files):
		verbEn = "remove"
		verbJa = "削除"
	case commitType == "fix":
		verbEn = "fix"
		verbJa = "修正"
	}

	if len(names) <= 3 {
		if lang == "ja" {
			return fmt.Sprintf("%s を%s", strings.Join(names, "・"), verbJa)
		}
		if len(names) == 2 {
			return fmt.Sprintf("%s %s and %s", verbEn, names[0], names[1])
		}
		return fmt.Sprintf("%s %s, %s, and %s", verbEn, names[0], names[1], names[2])
	}

	if lang == "ja" {
		return fmt.Sprintf("%s・%s 他%d件を%s", names[0], names[1], len(files)-2, verbJa)
	}
	return fmt.Sprintf("%s %s, %s, and %d more files", verbEn, names[0], names[1], len(files)-2)
}

// CleanGeneratedCommitMessage sanitizes raw LLM/CLI output into a clean single-line git commit
// subject. Returns "" if the output is empty or looks like an error/refusal/chatter message.
func CleanGeneratedCommitMessage(raw string) string {
	s := ansiEscapeRe.ReplaceAllString(raw, "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}

	// Collect candidate lines outside markdown fence delimiters
	rawLines := strings.Split(s, "\n")
	candidates := make([]string, 0, len(rawLines))
	for _, rl := range rawLines {
		line := strings.TrimSpace(rl)
		if line == "" || strings.HasPrefix(line, "```") {
			continue
		}
		line = cleanCandidateLine(line)
		if line == "" || isRejectedCommitLine(line) {
			continue
		}
		candidates = append(candidates, line)
	}
	if len(candidates) == 0 {
		return ""
	}

	// Prefer the first line that matches Conventional Commits syntax.
	for _, c := range candidates {
		if conventionalLineRe.MatchString(c) {
			return clampCommitSubject(c, 100)
		}
	}

	// Otherwise take the first clean line if it looks like a plausible subject line.
	best := candidates[0]
	if len([]rune(best)) < 6 {
		return ""
	}
	return clampCommitSubject(best, 100)
}

func cleanCandidateLine(line string) string {
	s := strings.TrimSpace(line)
	// Strip markdown bullet/quote prefixes
	for {
		trimmed := s
		trimmed = strings.TrimPrefix(trimmed, "- ")
		trimmed = strings.TrimPrefix(trimmed, "* ")
		trimmed = strings.TrimPrefix(trimmed, "> ")
		trimmed = strings.TrimSpace(trimmed)
		if trimmed == s {
			break
		}
		s = trimmed
	}
	s = labelPrefixRe.ReplaceAllString(s, "")
	s = strings.TrimSpace(s)

	// Unwrap matching outer quotes or backticks
	for len(s) >= 2 {
		first, last := s[0], s[len(s)-1]
		if (first == '"' && last == '"') || (first == '\'' && last == '\'') || (first == '`' && last == '`') {
			s = strings.TrimSpace(s[1 : len(s)-1])
			continue
		}
		break
	}

	// Strip non-printable control chars and collapse whitespace
	var b strings.Builder
	prevSpace := false
	for _, r := range s {
		if unicode.IsControl(r) {
			continue
		}
		if unicode.IsSpace(r) {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		prevSpace = false
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	out = strings.TrimRight(out, ".。")
	return strings.TrimSpace(out)
}

func isRejectedCommitLine(line string) bool {
	low := strings.ToLower(strings.TrimSpace(line))
	if low == "" {
		return true
	}
	// Reject conversational preamble, error output, or refusal text
	rejectSubstrings := []string{
		"here is the commit message",
		"here's the commit message",
		"suggested commit message",
		"i cannot ",
		"i can't ",
		"i'm sorry",
		"as an ai",
		"please provide",
		"not authenticated",
		"authentication required",
		"login required",
		"unauthorized",
		"rate limit",
		"quota exceeded",
		"api key",
		"command not found",
		"usage:",
		"fatal:",
		"panic:",
		"error:",
	}
	for _, sub := range rejectSubstrings {
		if strings.Contains(low, sub) {
			return true
		}
	}
	// Reject lines ending with a colon (usually a heading like "Commit message:")
	if strings.HasSuffix(low, ":") || strings.HasSuffix(low, "：") {
		return true
	}
	return false
}

func clampCommitSubject(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	cut := string(runes[:maxRunes])
	// Prefer breaking cleanly on a space if not too short
	if idx := strings.LastIndexByte(cut, ' '); idx >= maxRunes/2 {
		cut = cut[:idx]
	}
	cut = strings.TrimRight(cut, " ,;:-/・")
	return strings.TrimSpace(cut)
}
