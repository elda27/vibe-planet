package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/reviewfilter"
)

const (
	commitMessagePromptHeader = "Generate a single-line git commit message for the changes below."
	maxCommitDiffPromptBytes  = 12 * 1024
	maxCommitPerFileDiffBytes = 4 * 1024
	perProviderCommitTimeout  = 22 * time.Second
)

// GitGenerateCommitMessage analyzes the target (or all dirty) changes in a repository
// and returns a meaningful commit message using an installed AI provider CLI with a
// deterministic diff-based fallback.
func (d *Daemon) GitGenerateCommitMessage(ctx context.Context, p hub.GitGenerateCommitMessageParams) (hub.GitGenerateCommitMessageResult, error) {
	repoRoot, isRepo, err := d.resolveGitRepoRoot(ctx, p.WorktreePath)
	if err != nil {
		return hub.GitGenerateCommitMessageResult{}, err
	}
	if !isRepo {
		return hub.GitGenerateCommitMessageResult{}, errors.New("target directory is not a git repository")
	}

	var cleanPaths []string
	if len(p.Paths) > 0 {
		seen := make(map[string]bool, len(p.Paths))
		cleanPaths = make([]string, 0, len(p.Paths))
		for _, raw := range p.Paths {
			rel, err := sanitizeGitRelPath(repoRoot, raw)
			if err != nil {
				return hub.GitGenerateCommitMessageResult{}, err
			}
			if !seen[rel] {
				seen[rel] = true
				cleanPaths = append(cleanPaths, rel)
			}
		}
	}

	return d.generateCommitMessageForRepo(ctx, repoRoot, cleanPaths, p.PreferredProvider, p.Language, p.ContextHint, true), nil
}

func (d *Daemon) collectCommitDiffFiles(ctx context.Context, repoRoot string, paths []string) []reviewfilter.CommitDiffFile {
	changes, err := d.gitReviewChangesForRepoRoot(ctx, repoRoot)
	if err != nil {
		out := make([]reviewfilter.CommitDiffFile, 0, len(paths))
		for _, p := range paths {
			out = append(out, reviewfilter.CommitDiffFile{Path: p, Status: "modified"})
		}
		return out
	}

	if len(paths) == 0 {
		out := make([]reviewfilter.CommitDiffFile, 0, len(changes.Files))
		for _, f := range changes.Files {
			out = append(out, reviewFileToCommitDiff(f))
		}
		return out
	}

	byPath := make(map[string]hub.GitReviewFile, len(changes.Files))
	for _, f := range changes.Files {
		byPath[f.Path] = f
	}
	out := make([]reviewfilter.CommitDiffFile, 0, len(paths))
	for _, p := range paths {
		if f, ok := byPath[p]; ok {
			out = append(out, reviewFileToCommitDiff(f))
		} else {
			out = append(out, reviewfilter.CommitDiffFile{Path: p, Status: "modified"})
		}
	}
	return out
}

func reviewFileToCommitDiff(f hub.GitReviewFile) reviewfilter.CommitDiffFile {
	return reviewfilter.CommitDiffFile{
		Path:      f.Path,
		OldPath:   f.OldPath,
		Status:    f.Status,
		IsNew:     f.IsNew,
		Additions: f.Additions,
		Deletions: f.Deletions,
		Patch:     f.Patch,
	}
}

func recentNonBoilerplateCommits(ctx context.Context, repoRoot string) []string {
	out, err := runGit(ctx, repoRoot, "log", "-n", "8", "--pretty=%s")
	if err != nil {
		return nil
	}
	var commits []string
	for _, line := range strings.Split(out, "\n") {
		s := strings.TrimSpace(line)
		if s == "" {
			continue
		}
		low := strings.ToLower(s)
		if strings.Contains(low, "apply reviewed changes") {
			continue
		}
		commits = append(commits, s)
		if len(commits) >= 5 {
			break
		}
	}
	return commits
}

func inferLanguageFromRecentCommits(recent []string) string {
	jaCount := 0
	for _, c := range recent {
		for _, r := range c {
			if (r >= 0x3040 && r <= 0x30ff) || (r >= 0x4e00 && r <= 0x9fff) {
				jaCount++
				break
			}
		}
	}
	if len(recent) > 0 && jaCount*2 >= len(recent) {
		return "ja"
	}
	return "en"
}

func (d *Daemon) generateCommitMessageForRepo(
	ctx context.Context,
	repoRoot string,
	paths []string,
	preferredProvider string,
	language string,
	contextHint string,
	useAI bool,
) hub.GitGenerateCommitMessageResult {
	diffFiles := d.collectCommitDiffFiles(ctx, repoRoot, paths)
	recent := recentNonBoilerplateCommits(ctx, repoRoot)

	effectiveLang := strings.ToLower(strings.TrimSpace(language))
	if effectiveLang != "ja" && effectiveLang != "en" {
		effectiveLang = inferLanguageFromRecentCommits(recent)
	}

	if useAI {
		candidates := d.commitMessageProviderCandidates(preferredProvider)
		if len(candidates) > 0 && len(diffFiles) > 0 {
			prompt := buildCommitMessagePrompt(diffFiles, recent, language, contextHint)
			aiFn := d.commitMessageAIFn
			if aiFn == nil {
				aiFn = invokeProviderForCommitMessage
			}
			maxAttempts := 2
			if len(candidates) < maxAttempts {
				maxAttempts = len(candidates)
			}
			for _, prov := range candidates[:maxAttempts] {
				if ctx.Err() != nil {
					break
				}
				callCtx, cancel := context.WithTimeout(ctx, perProviderCommitTimeout)
				raw, err := aiFn(callCtx, prov, repoRoot, prompt)
				cancel()
				if err != nil {
					slog.Debug("commit message AI generation failed; trying fallback", "provider", prov, "err", err)
					continue
				}
				cleaned := reviewfilter.CleanGeneratedCommitMessage(raw)
				if cleaned != "" {
					return hub.GitGenerateCommitMessageResult{
						Message:  cleaned,
						Source:   "ai",
						Provider: prov,
					}
				}
			}
		}
	}

	fallback := reviewfilter.GenerateCommitMessageFromDiff(diffFiles, effectiveLang)
	return hub.GitGenerateCommitMessageResult{
		Message: fallback,
		Source:  "diff",
	}
}

func normalizeCommitProvider(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "claude", "claude-code":
		return "claude"
	case "codex":
		return "codex"
	case "agy", "antigravity":
		return "agy"
	case "gemini":
		return "gemini"
	case "copilot":
		return "copilot"
	case "opencode":
		return "opencode"
	default:
		return ""
	}
}

func (d *Daemon) commitMessageProviderCandidates(preferred string) []string {
	if d.commitMessageAIFn != nil {
		// In unit tests with an injected AI generator, honor preferred or default to "claude".
		if p := normalizeCommitProvider(preferred); p != "" {
			return []string{p}
		}
		return []string{"claude"}
	}

	// Prefer ephemeral/no-persistence CLIs first when no preference is given.
	defaultOrder := []string{"claude", "codex", "agy", "gemini", "copilot", "opencode"}
	ordered := make([]string, 0, len(defaultOrder)+1)
	seen := make(map[string]bool)
	if pref := normalizeCommitProvider(preferred); pref != "" {
		ordered = append(ordered, pref)
		seen[pref] = true
	}
	for _, p := range defaultOrder {
		if !seen[p] {
			ordered = append(ordered, p)
			seen[p] = true
		}
	}

	available := make([]string, 0, len(ordered))
	for _, p := range ordered {
		if _, err := resolveProviderBin(p); err == nil {
			available = append(available, p)
		}
	}
	return available
}

func buildCommitMessagePrompt(files []reviewfilter.CommitDiffFile, recentCommits []string, language, contextHint string) string {
	var b strings.Builder
	b.WriteString(commitMessagePromptHeader)
	b.WriteString("\n\nRules:\n")
	b.WriteString("- Output ONLY a single-line Conventional Commit subject (e.g., feat(scope): concise summary).\n")
	b.WriteString("- Maximum 72 characters.\n")
	b.WriteString("- No quotes, no backticks, no markdown fences, no bullet points, no extra commentary.\n")
	b.WriteString("- Do NOT run any tools, shell commands, or read files; all diff context is provided inline.\n")

	switch strings.ToLower(strings.TrimSpace(language)) {
	case "ja":
		b.WriteString("- Keep the Conventional Commit prefix in English (feat/fix/refactor/docs/test/chore), and write the description after ': ' in concise natural Japanese.\n")
	case "en":
		b.WriteString("- Write the description in concise imperative English.\n")
	default:
		b.WriteString("- Match the language and style of the recent commits below (default to concise imperative English if none).\n")
	}

	if hint := strings.TrimSpace(contextHint); hint != "" {
		runes := []rune(strings.ReplaceAll(hint, "\n", " "))
		if len(runes) > 200 {
			runes = runes[:200]
		}
		b.WriteString("\nTask context: ")
		b.WriteString(string(runes))
		b.WriteString("\n")
	}

	if len(recentCommits) > 0 {
		b.WriteString("\nRecent commits in this repo:\n")
		for _, c := range recentCommits {
			b.WriteString("- ")
			b.WriteString(c)
			b.WriteString("\n")
		}
	}

	b.WriteString("\nChanged files:\n")
	for _, f := range files {
		if f.OldPath != "" && f.OldPath != f.Path {
			fmt.Fprintf(&b, "- [%s] %s -> %s (+%d/-%d)\n", f.Status, f.OldPath, f.Path, f.Additions, f.Deletions)
		} else {
			fmt.Fprintf(&b, "- [%s] %s (+%d/-%d)\n", f.Status, f.Path, f.Additions, f.Deletions)
		}
	}

	b.WriteString("\nDiff:\n")
	remaining := maxCommitDiffPromptBytes
	perFileBudget := maxCommitPerFileDiffBytes
	if len(files) > 0 && remaining/len(files) < perFileBudget {
		perFileBudget = max(512, remaining/len(files))
	}
	for _, f := range files {
		if remaining <= 0 {
			b.WriteString("\n... (remaining diffs omitted)\n")
			break
		}
		patch := strings.TrimSpace(f.Patch)
		if patch == "" {
			continue
		}
		limit := min(remaining, perFileBudget)
		if len(patch) > limit {
			patch = patch[:limit] + "\n... (truncated)"
		}
		b.WriteString(patch)
		b.WriteString("\n")
		remaining -= len(patch)
	}
	return b.String()
}

func invokeProviderForCommitMessage(ctx context.Context, provider, repoRoot, prompt string) (string, error) {
	bin, err := resolveProviderBin(provider)
	if err != nil {
		return "", err
	}

	switch provider {
	case "claude":
		// Non-interactive, tool-free, zero session persistence.
		cmd := exec.CommandContext(ctx, bin,
			"-p",
			"--output-format", "text",
			"--no-session-persistence",
			"--tools", "",
			"--effort", "low",
		)
		cmd.Dir = repoRoot
		cmd.Env = SanitizedEnv(repoRoot)
		hideSubprocessWindow(cmd)
		cmd.Stdin = strings.NewReader(prompt)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return "", fmt.Errorf("claude commit-message: %w (%s)", err, strings.TrimSpace(stderr.String()))
		}
		return stdout.String(), nil

	case "codex":
		// Ephemeral read-only exec writing only the final message cleanly to a temp file.
		tmpFile, err := os.CreateTemp("", "vp-commit-msg-*.txt")
		if err != nil {
			return "", err
		}
		outPath := tmpFile.Name()
		_ = tmpFile.Close()
		defer os.Remove(outPath)

		cmd := exec.CommandContext(ctx, bin,
			"exec",
			"--ephemeral",
			"--skip-git-repo-check",
			"-s", "read-only",
			"-c", `model_reasoning_effort="low"`,
			"--color", "never",
			"-o", outPath,
			"-",
		)
		cmd.Dir = repoRoot
		cmd.Env = SanitizedEnv(repoRoot)
		hideSubprocessWindow(cmd)
		cmd.Stdin = strings.NewReader(prompt)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return "", fmt.Errorf("codex commit-message: %w (%s)", err, strings.TrimSpace(stderr.String()))
		}
		if data, rerr := os.ReadFile(outPath); rerr == nil && strings.TrimSpace(string(data)) != "" {
			return string(data), nil
		}
		return stdout.String(), nil

	case "agy":
		cmd := exec.CommandContext(ctx, bin,
			"--output-format", "text",
			"--disable-slash-commands",
			"--effort", "low",
			"--print-timeout", "20s",
			"-p", prompt,
		)
		cmd.Dir = repoRoot
		cmd.Env = SanitizedEnv(repoRoot)
		hideSubprocessWindow(cmd)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return "", fmt.Errorf("agy commit-message: %w (%s)", err, strings.TrimSpace(stderr.String()))
		}
		return stdout.String(), nil

	case "gemini":
		cmd := exec.CommandContext(ctx, bin, "-p", prompt)
		cmd.Dir = repoRoot
		cmd.Env = SanitizedEnv(repoRoot)
		hideSubprocessWindow(cmd)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return "", fmt.Errorf("gemini commit-message: %w (%s)", err, strings.TrimSpace(stderr.String()))
		}
		return stdout.String(), nil

	case "copilot":
		cmd := exec.CommandContext(ctx, bin, "-p", prompt)
		cmd.Dir = repoRoot
		cmd.Env = SanitizedEnv(repoRoot)
		hideSubprocessWindow(cmd)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return "", fmt.Errorf("copilot commit-message: %w (%s)", err, strings.TrimSpace(stderr.String()))
		}
		return stdout.String(), nil

	case "opencode":
		cmd := exec.CommandContext(ctx, bin, "run", "--", prompt)
		cmd.Dir = repoRoot
		cmd.Env = SanitizedEnv(repoRoot)
		hideSubprocessWindow(cmd)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return "", fmt.Errorf("opencode commit-message: %w (%s)", err, strings.TrimSpace(stderr.String()))
		}
		return stdout.String(), nil

	default:
		return "", fmt.Errorf("unsupported commit message provider %q", provider)
	}
}
