package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/elda27/vibe-planet/internal/hub"
)

const maxReviewPatchBytes = 128 * 1024 // 128 KiB per file

func sanitizeGitRelPath(repoRoot, raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", errors.New("empty file path")
	}
	if strings.ContainsRune(p, 0) {
		return "", errors.New("invalid NUL byte in path")
	}
	p = strings.ReplaceAll(p, "\\", "/")
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, "-") {
		return "", fmt.Errorf("unsafe relative path: %q", raw)
	}
	cleaned := filepath.ToSlash(filepath.Clean(p))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "/../") {
		return "", fmt.Errorf("path traversal rejected: %q", raw)
	}
	if _, err := ResolveSafePath(repoRoot, cleaned); err != nil {
		return "", err
	}
	return cleaned, nil
}

func (d *Daemon) resolveGitRepoRoot(ctx context.Context, workDir string) (string, bool, error) {
	wt, err := d.validateWorktreePath(workDir)
	if err != nil {
		return "", false, err
	}
	top, err := runGit(ctx, wt, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", false, nil
	}
	repoRoot := strings.TrimSpace(top)
	if repoRoot == "" {
		return "", false, nil
	}
	validatedRoot, err := d.validateWorktreePath(repoRoot)
	if err != nil {
		// Parent git repo lies outside allowed_roots; treat as non-git for safety
		return "", false, nil
	}
	return validatedRoot, true, nil
}

func gitHasHead(ctx context.Context, repoRoot string) bool {
	_, err := runGit(ctx, repoRoot, "rev-parse", "--verify", "HEAD")
	return err == nil
}

type porcelainEntry struct {
	X       byte
	Y       byte
	Path    string
	OldPath string
}

func parsePorcelainZ(raw string) []porcelainEntry {
	if raw == "" {
		return nil
	}
	tokens := strings.Split(raw, "\x00")
	out := make([]porcelainEntry, 0, len(tokens))
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if len(tok) < 4 {
			continue
		}
		x, y := tok[0], tok[1]
		p := tok[3:]
		entry := porcelainEntry{X: x, Y: y, Path: filepath.ToSlash(p)}
		if (x == 'R' || x == 'C' || y == 'R' || y == 'C') && i+1 < len(tokens) {
			i++
			entry.OldPath = filepath.ToSlash(tokens[i])
		}
		out = append(out, entry)
	}
	return out
}

func countPatchStats(patch string) (adds, dels int) {
	for _, line := range strings.Split(patch, "\n") {
		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			adds++
		} else if strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---") {
			dels++
		}
	}
	return adds, dels
}

func buildSyntheticNewFilePatch(repoRoot, rel string) (patch string, adds int, isBinary bool, truncated bool) {
	fp, err := ResolveSafePath(repoRoot, rel)
	if err != nil {
		return "", 0, false, false
	}
	info, err := os.Stat(fp)
	if err != nil || info.IsDir() {
		return "", 0, false, false
	}
	if info.Size() > maxReviewPatchBytes {
		return "", 0, false, true
	}
	data, err := os.ReadFile(fp)
	if err != nil {
		return "", 0, false, false
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return "", 0, true, false
	}
	text := string(data)
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if len(data) == 0 {
		lines = nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "diff --git a/%s b/%s\nnew file mode 100644\n--- /dev/null\n+++ b/%s\n", rel, rel, rel)
	if len(lines) > 0 {
		fmt.Fprintf(&b, "@@ -0,0 +1,%d @@\n", len(lines))
		for _, l := range lines {
			b.WriteString("+" + l + "\n")
		}
	}
	return b.String(), len(lines), false, false
}

// resolveGitRepoRootForCandidate resolves the containing Git repository root for a
// candidate path (which may be a file, a deleted file inside an existing parent dir,
// or a relative path resolved against baseWorkDir). Every inspected directory is
// validated against allowed_roots.
func (d *Daemon) resolveGitRepoRootForCandidate(ctx context.Context, baseWorkDir, candidate string) (string, bool) {
	c := strings.TrimSpace(candidate)
	if c == "" {
		return "", false
	}
	if !filepath.IsAbs(c) {
		base := strings.TrimSpace(baseWorkDir)
		if base == "" {
			if roots := d.getAllowedRoots(); len(roots) > 0 {
				base = strings.TrimSpace(roots[0])
			}
		}
		if base == "" {
			return "", false
		}
		c = filepath.Join(base, c)
	}
	c = filepath.Clean(c)

	// Walk up to find the nearest existing directory (e.g. file path or deleted file).
	dir := c
	for depth := 0; depth < 8; depth++ {
		if fi, err := os.Stat(dir); err == nil {
			if fi.IsDir() {
				break
			}
			dir = filepath.Dir(dir)
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}

	root, isRepo, err := d.resolveGitRepoRoot(ctx, dir)
	if err != nil || !isRepo || root == "" {
		return "", false
	}
	return root, true
}

func (d *Daemon) gitReviewChangesForRepoRoot(ctx context.Context, repoRoot string) (hub.GitReviewChangesResult, error) {
	branch, _ := runGit(ctx, repoRoot, "rev-parse", "--abbrev-ref", "HEAD")
	branch = strings.TrimSpace(branch)
	if branch == "HEAD" || branch == "" {
		if sym, serr := runGit(ctx, repoRoot, "symbolic-ref", "--short", "HEAD"); serr == nil {
			branch = strings.TrimSpace(sym)
		}
	}

	porcelain, err := runGit(ctx, repoRoot, "status", "--porcelain=v1", "-z", "-uall")
	if err != nil {
		return hub.GitReviewChangesResult{}, err
	}
	entries := parsePorcelainZ(porcelain)
	hasHead := gitHasHead(ctx, repoRoot)

	files := make([]hub.GitReviewFile, 0, len(entries))
	for _, e := range entries {
		if e.Path == "" {
			continue
		}
		rf := hub.GitReviewFile{
			Path:    e.Path,
			OldPath: e.OldPath,
		}

		switch {
		case e.X == '?' && e.Y == '?':
			rf.Status = "untracked"
			rf.IsNew = true
			rf.Unstaged = true
			patch, adds, isBin, trunc := buildSyntheticNewFilePatch(repoRoot, e.Path)
			rf.Patch = patch
			rf.Additions = adds
			rf.IsBinary = isBin
			rf.Truncated = trunc
		default:
			rf.Staged = e.X != ' ' && e.X != '?'
			rf.Unstaged = e.Y != ' ' && e.Y != '?'
			switch {
			case e.X == 'R' || e.Y == 'R':
				rf.Status = "renamed"
			case e.X == 'A':
				rf.Status = "added"
				rf.IsNew = true
			case e.X == 'D' || e.Y == 'D':
				rf.Status = "deleted"
			default:
				rf.Status = "modified"
			}

			var patch string
			if hasHead {
				diffArgs := []string{"diff", "--no-color", "HEAD", "--", e.Path}
				if e.OldPath != "" {
					diffArgs = append(diffArgs, e.OldPath)
				}
				patch, _ = runGit(ctx, repoRoot, diffArgs...)
			} else {
				patch, _ = runGit(ctx, repoRoot, "diff", "--no-color", "--cached", "--", e.Path)
				if strings.TrimSpace(patch) == "" && rf.IsNew {
					p2, adds, isBin, trunc := buildSyntheticNewFilePatch(repoRoot, e.Path)
					rf.Patch = p2
					rf.Additions = adds
					rf.IsBinary = isBin
					rf.Truncated = trunc
					files = append(files, rf)
					continue
				}
			}

			if strings.Contains(patch, "Binary files ") {
				rf.IsBinary = true
			}
			if len(patch) > maxReviewPatchBytes {
				patch = patch[:maxReviewPatchBytes] + "\n... (diff truncated)"
				rf.Truncated = true
			}
			rf.Patch = patch
			rf.Additions, rf.Deletions = countPatchStats(patch)
		}

		files = append(files, rf)
	}

	sort.Slice(files, func(i, j int) bool {
		return files[i].Path < files[j].Path
	})

	return hub.GitReviewChangesResult{
		IsGitRepo: true,
		RepoRoot:  repoRoot,
		Branch:    branch,
		Files:     files,
	}, nil
}

// GitReviewChanges lists all modified, staged, deleted, renamed, and untracked files
// along with unified diffs suitable for code-highlighted review in the chat UI.
// When TouchedPaths are supplied (inferred from conversation write tool calls), it resolves
// all unique containing Git repositories within allowed_roots and returns their changes in Repos.
func (d *Daemon) GitReviewChanges(ctx context.Context, p hub.GitReviewChangesParams) (hub.GitReviewChangesResult, error) {
	if len(p.TouchedPaths) == 0 {
		repoRoot, isRepo, err := d.resolveGitRepoRoot(ctx, p.WorktreePath)
		if err != nil {
			return hub.GitReviewChangesResult{}, err
		}
		if !isRepo {
			return hub.GitReviewChangesResult{
				IsGitRepo: false,
				Files:     []hub.GitReviewFile{},
			}, nil
		}
		return d.gitReviewChangesForRepoRoot(ctx, repoRoot)
	}

	seenRoots := map[string]bool{}
	repoRoots := make([]string, 0, len(p.TouchedPaths)+1)
	addRoot := func(root string) {
		if root == "" || seenRoots[root] {
			return
		}
		seenRoots[root] = true
		repoRoots = append(repoRoots, root)
	}

	// Prioritize repositories explicitly touched by write tool calls.
	for _, cand := range p.TouchedPaths {
		if len(repoRoots) >= 16 {
			break
		}
		if root, ok := d.resolveGitRepoRootForCandidate(ctx, p.WorktreePath, cand); ok {
			addRoot(root)
		}
	}

	// Also include the session work_dir itself if it is a valid Git repository.
	if strings.TrimSpace(p.WorktreePath) != "" {
		if root, isRepo, err := d.resolveGitRepoRoot(ctx, p.WorktreePath); err == nil && isRepo {
			addRoot(root)
		}
	}

	if len(repoRoots) == 0 {
		return hub.GitReviewChangesResult{
			IsGitRepo: false,
			Files:     []hub.GitReviewFile{},
			Repos:     []hub.GitReviewChangesResult{},
		}, nil
	}

	repos := make([]hub.GitReviewChangesResult, 0, len(repoRoots))
	for _, root := range repoRoots {
		r, err := d.gitReviewChangesForRepoRoot(ctx, root)
		if err != nil {
			continue
		}
		repos = append(repos, r)
	}
	if len(repos) == 0 {
		return hub.GitReviewChangesResult{
			IsGitRepo: false,
			Files:     []hub.GitReviewFile{},
			Repos:     []hub.GitReviewChangesResult{},
		}, nil
	}

	// Populate top-level fields from the first dirty repo (or first repo) for backward compatibility.
	primary := repos[0]
	for _, r := range repos {
		if len(r.Files) > 0 {
			primary = r
			break
		}
	}
	primary.Repos = repos
	return primary, nil
}

// GitApply stages the specified paths, and optionally commits ONLY those paths when AutoCommit is true.
func (d *Daemon) GitApply(ctx context.Context, p hub.GitApplyParams) (hub.GitApplyResult, error) {
	repoRoot, isRepo, err := d.resolveGitRepoRoot(ctx, p.WorktreePath)
	if err != nil {
		return hub.GitApplyResult{}, err
	}
	if !isRepo {
		return hub.GitApplyResult{}, errors.New("target directory is not a git repository")
	}
	if len(p.Paths) == 0 {
		return hub.GitApplyResult{}, errors.New("at least one file path is required")
	}

	seen := make(map[string]bool, len(p.Paths))
	cleanPaths := make([]string, 0, len(p.Paths))
	for _, raw := range p.Paths {
		rel, err := sanitizeGitRelPath(repoRoot, raw)
		if err != nil {
			return hub.GitApplyResult{}, err
		}
		if !seen[rel] {
			seen[rel] = true
			cleanPaths = append(cleanPaths, rel)
		}
	}

	addArgs := append([]string{"add", "-A", "--"}, cleanPaths...)
	if _, err := runGit(ctx, repoRoot, addArgs...); err != nil {
		return hub.GitApplyResult{}, err
	}

	res := hub.GitApplyResult{
		AppliedPaths: cleanPaths,
	}

	if !p.AutoCommit {
		return res, nil
	}

	msg := strings.TrimSpace(p.CommitMessage)
	if p.GenerateCommitMessage {
		gen := d.generateCommitMessageForRepo(
			ctx,
			repoRoot,
			cleanPaths,
			p.PreferredProvider,
			p.CommitMessageLanguage,
			p.ContextHint,
			true,
		)
		if strings.TrimSpace(gen.Message) != "" {
			msg = strings.TrimSpace(gen.Message)
		}
	}
	if msg == "" {
		gen := d.generateCommitMessageForRepo(
			ctx,
			repoRoot,
			cleanPaths,
			p.PreferredProvider,
			p.CommitMessageLanguage,
			p.ContextHint,
			false,
		)
		msg = strings.TrimSpace(gen.Message)
	}
	if msg == "" {
		msg = "chore: update repository files"
	}

	commitArgs := []string{}
	if name, err := runGit(ctx, repoRoot, "config", "user.name"); err != nil || strings.TrimSpace(name) == "" {
		commitArgs = append(commitArgs, "-c", "user.name=Vibe Planet Agent")
	}
	if email, err := runGit(ctx, repoRoot, "config", "user.email"); err != nil || strings.TrimSpace(email) == "" {
		commitArgs = append(commitArgs, "-c", "user.email=agent@vibe-planet.local")
	}
	// Use --only so previously staged unrelated/sensitive files are NEVER swept into this commit.
	commitArgs = append(commitArgs, "commit", "--only", "-m", msg, "--")
	commitArgs = append(commitArgs, cleanPaths...)

	out, err := runGit(ctx, repoRoot, commitArgs...)
	if err != nil {
		return res, err
	}
	hash, _ := runGit(ctx, repoRoot, "rev-parse", "--short", "HEAD")
	res.Committed = true
	res.CommitHash = strings.TrimSpace(hash)
	res.CommitMessage = msg
	res.Output = strings.TrimSpace(out)
	return res, nil
}

// GitRevert restores tracked files to HEAD and safely deletes newly created untracked/added files.
func (d *Daemon) GitRevert(ctx context.Context, p hub.GitRevertParams) (hub.GitRevertResult, error) {
	repoRoot, isRepo, err := d.resolveGitRepoRoot(ctx, p.WorktreePath)
	if err != nil {
		return hub.GitRevertResult{}, err
	}
	if !isRepo {
		return hub.GitRevertResult{}, errors.New("target directory is not a git repository")
	}
	if len(p.Paths) == 0 {
		return hub.GitRevertResult{}, errors.New("at least one file path is required")
	}

	seen := make(map[string]bool, len(p.Paths))
	cleanPaths := make([]string, 0, len(p.Paths))
	for _, raw := range p.Paths {
		rel, err := sanitizeGitRelPath(repoRoot, raw)
		if err != nil {
			return hub.GitRevertResult{}, err
		}
		if !seen[rel] {
			seen[rel] = true
			cleanPaths = append(cleanPaths, rel)
		}
	}

	porcelain, err := runGit(ctx, repoRoot, "status", "--porcelain=v1", "-z", "-uall")
	if err != nil {
		return hub.GitRevertResult{}, err
	}
	statusByPath := make(map[string]porcelainEntry)
	for _, e := range parsePorcelainZ(porcelain) {
		statusByPath[e.Path] = e
	}
	hasHead := gitHasHead(ctx, repoRoot)

	root, err := os.OpenRoot(repoRoot)
	if err != nil {
		return hub.GitRevertResult{}, err
	}
	defer root.Close()

	reverted := make([]string, 0, len(cleanPaths))
	for _, rel := range cleanPaths {
		entry, known := statusByPath[rel]
		if !known {
			continue
		}

		switch {
		case entry.X == '?' && entry.Y == '?':
			if err := root.Remove(filepath.FromSlash(rel)); err != nil && !os.IsNotExist(err) {
				return hub.GitRevertResult{RevertedPaths: reverted}, fmt.Errorf("remove untracked %s: %w", rel, err)
			}
		case entry.X == 'A':
			if hasHead {
				_, _ = runGit(ctx, repoRoot, "reset", "HEAD", "--", rel)
			} else {
				_, _ = runGit(ctx, repoRoot, "rm", "--cached", "-f", "--", rel)
			}
			if err := root.Remove(filepath.FromSlash(rel)); err != nil && !os.IsNotExist(err) {
				return hub.GitRevertResult{RevertedPaths: reverted}, fmt.Errorf("remove added %s: %w", rel, err)
			}
		case entry.X == 'R' && entry.OldPath != "":
			if hasHead {
				_, _ = runGit(ctx, repoRoot, "reset", "HEAD", "--", rel, entry.OldPath)
			}
			_ = root.Remove(filepath.FromSlash(rel))
			if hasHead {
				if _, err := runGit(ctx, repoRoot, "checkout", "HEAD", "--", entry.OldPath); err != nil {
					return hub.GitRevertResult{RevertedPaths: reverted}, err
				}
			}
		default:
			if hasHead {
				if entry.X != ' ' {
					if _, err := runGit(ctx, repoRoot, "reset", "HEAD", "--", rel); err != nil {
						return hub.GitRevertResult{RevertedPaths: reverted}, err
					}
				}
				if _, err := runGit(ctx, repoRoot, "checkout", "HEAD", "--", rel); err != nil {
					return hub.GitRevertResult{RevertedPaths: reverted}, err
				}
			}
		}
		reverted = append(reverted, rel)
	}

	return hub.GitRevertResult{RevertedPaths: reverted}, nil
}
