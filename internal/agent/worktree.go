package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/elda27/vibe-planet/internal/hub"
)

var (
	safeBranchRe      = regexp.MustCompile(`^[a-zA-Z0-9._/-]{1,120}$`)
	safeWorkspaceIDRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
)

func isSafeBranchRef(ref string) bool {
	return safeBranchRe.MatchString(ref) && !strings.HasPrefix(ref, "-") && !strings.Contains(ref, "..") && !strings.HasPrefix(ref, "/")
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(SanitizedEnv(dir), "GIT_TERMINAL_PROMPT=0")
	hideSubprocessWindow(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		return stdout.String(), fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, msg)
	}
	return stdout.String(), nil
}

// CreateWorktree prepares an isolated Git worktree and branch for a workspace/task attempt.
func (d *Daemon) CreateWorktree(ctx context.Context, p hub.CreateWorktreeParams) (hub.CreateWorktreeResult, error) {
	wsID := strings.TrimSpace(p.WorkspaceID)
	if !safeWorkspaceIDRe.MatchString(wsID) || strings.Contains(wsID, "..") {
		return hub.CreateWorktreeResult{}, errors.New("invalid workspace_id")
	}
	shortID := wsID
	if len(shortID) > 8 {
		shortID = shortID[:8]
	}
	branch := strings.TrimSpace(p.Branch)
	if branch == "" {
		branch = "vp/" + shortID
	}
	if !isSafeBranchRef(branch) {
		return hub.CreateWorktreeResult{}, fmt.Errorf("invalid branch name: %q", branch)
	}
	baseBranch := strings.TrimSpace(p.BaseBranch)
	if baseBranch != "" && !isSafeBranchRef(baseBranch) {
		return hub.CreateWorktreeResult{}, fmt.Errorf("invalid base branch name: %q", baseBranch)
	}

	worktreesDir := filepath.Join(d.stateDir, "worktrees")
	reposDir := filepath.Join(d.stateDir, "repos")
	if err := os.MkdirAll(worktreesDir, 0o700); err != nil {
		return hub.CreateWorktreeResult{}, err
	}
	if err := os.MkdirAll(reposDir, 0o700); err != nil {
		return hub.CreateWorktreeResult{}, err
	}

	repoDir := strings.TrimSpace(p.RepoPath)
	managedScratchRepo := false
	if repoDir != "" {
		validated, err := d.validateWorktreePath(repoDir)
		if err != nil {
			return hub.CreateWorktreeResult{}, err
		}
		info, err := os.Stat(validated)
		if err != nil {
			if os.IsNotExist(err) {
				return hub.CreateWorktreeResult{}, fmt.Errorf("repository directory does not exist on this agent: %s", validated)
			}
			return hub.CreateWorktreeResult{}, err
		}
		if !info.IsDir() {
			return hub.CreateWorktreeResult{}, fmt.Errorf("repository path is not a directory: %s", validated)
		}
		repoRoot, isRepo, err := d.resolveGitRepoRoot(ctx, validated)
		if err != nil {
			return hub.CreateWorktreeResult{}, err
		}
		if !isRepo {
			return hub.CreateWorktreeResult{}, fmt.Errorf("repository directory is not a git repository: %s", validated)
		}
		repoDir = repoRoot
		if rawList, lerr := runGit(ctx, repoRoot, "worktree", "list", "--porcelain"); lerr == nil {
			if parsed := parseGitWorktreePorcelain(rawList); len(parsed) > 0 && parsed[0].Path != "" {
				if validMain, verr := d.validateWorktreePath(parsed[0].Path); verr == nil {
					repoDir = validMain
				}
			}
		}
	} else if p.RepoURL != "" {
		if !strings.HasPrefix(p.RepoURL, "https://") && !strings.HasPrefix(p.RepoURL, "http://127.0.0.1") && !strings.HasPrefix(p.RepoURL, "http://localhost") {
			return hub.CreateWorktreeResult{}, errors.New("repo_url must use https://")
		}
		safeName := regexp.MustCompile(`[^a-zA-Z0-9._-]+`).ReplaceAllString(p.RepoURL, "_")
		if len(safeName) > 64 {
			safeName = safeName[len(safeName)-64:]
		}
		repoDir = filepath.Join(reposDir, safeName)
		if _, err := os.Stat(filepath.Join(repoDir, ".git")); os.IsNotExist(err) {
			if _, err := runGit(ctx, reposDir, "-c", "protocol.file.allow=never", "clone", "--", p.RepoURL, repoDir); err != nil {
				return hub.CreateWorktreeResult{}, err
			}
		} else {
			_, _ = runGit(ctx, repoDir, "fetch", "--all", "--prune")
		}
	} else {
		// Create a clean managed scratch repo inside stateDir/repos/<workspaceID>
		managedScratchRepo = true
		repoDir = filepath.Join(reposDir, "project-"+shortID)
		if err := os.MkdirAll(repoDir, 0o755); err != nil {
			return hub.CreateWorktreeResult{}, err
		}
	}

	if baseBranch == "" {
		if !managedScratchRepo {
			baseBranch = detectDefaultBranch(ctx, repoDir)
		} else {
			baseBranch = "main"
		}
	}

	// Only initialize managed scratch repos when they have no .git directory yet.
	// Never auto-initialize user-specified RepoPath directories.
	if managedScratchRepo {
		if _, err := os.Stat(filepath.Join(repoDir, ".git")); os.IsNotExist(err) {
			if _, err := runGit(ctx, repoDir, "init", "-b", baseBranch); err != nil {
				return hub.CreateWorktreeResult{}, err
			}
			_, _ = runGit(ctx, repoDir, "config", "user.name", "Vibe Planet Agent")
			_, _ = runGit(ctx, repoDir, "config", "user.email", "agent@vibe-planet.local")
			readme := filepath.Join(repoDir, "README.md")
			if _, err := os.Stat(readme); os.IsNotExist(err) {
				_ = os.WriteFile(readme, []byte("# Workspace\n\nInitialized by Vibe Planet Agent.\n"), 0o644)
			}
			_, _ = runGit(ctx, repoDir, "add", "-A")
			_, _ = runGit(ctx, repoDir, "commit", "-m", "Initial workspace commit", "--allow-empty")
		}
	}

	wtPath, _, err := d.resolveWorktreeTargetPath(ctx, repoDir, wsID, p.LocationMode, p.CustomBaseDir)
	if err != nil {
		return hub.CreateWorktreeResult{}, err
	}
	if _, err := os.Stat(wtPath); err == nil {
		// Already exists
		return hub.CreateWorktreeResult{WorktreePath: wtPath, Branch: branch}, nil
	}

	// Determine a valid start-point ref
	startRef := baseBranch
	if _, err := runGit(ctx, repoDir, "rev-parse", "--verify", startRef); err != nil {
		if _, err2 := runGit(ctx, repoDir, "rev-parse", "--verify", "origin/"+baseBranch); err2 == nil {
			startRef = "origin/" + baseBranch
		} else {
			startRef = "HEAD"
		}
	}

	// Create isolated git worktree on a new branch (or checkout existing branch if already exists)
	if _, err := runGit(ctx, repoDir, "worktree", "add", "-b", branch, "--", wtPath, startRef); err != nil {
		if _, err2 := runGit(ctx, repoDir, "worktree", "add", "--", wtPath, branch); err2 != nil {
			return hub.CreateWorktreeResult{}, fmt.Errorf("create worktree failed: %w (fallback: %v)", err, err2)
		}
	}

	// Configure git identity locally in the worktree if unset
	_, _ = runGit(ctx, wtPath, "config", "user.name", "Vibe Planet Agent")
	_, _ = runGit(ctx, wtPath, "config", "user.email", "agent@vibe-planet.local")

	var setupOut string
	if strings.TrimSpace(p.SetupScript) != "" {
		shBin, shArgs, _ := buildShellExecCommand(p.SetupScript)
		cmd := exec.CommandContext(ctx, shBin, shArgs...)
		cmd.Dir = wtPath
		cmd.Env = SanitizedEnv(wtPath)
		hideSubprocessWindow(cmd)
		out, err := cmd.CombinedOutput()
		setupOut = string(out)
		if err != nil {
			return hub.CreateWorktreeResult{
				WorktreePath: wtPath,
				Branch:       branch,
				SetupOutput:  setupOut,
			}, fmt.Errorf("setup_script failed: %w", err)
		}
	}

	return hub.CreateWorktreeResult{
		WorktreePath: wtPath,
		Branch:       branch,
		SetupOutput:  setupOut,
	}, nil
}

func (d *Daemon) RemoveWorktree(ctx context.Context, p hub.RemoveWorktreeParams) error {
	worktreesDir := filepath.Join(d.stateDir, "worktrees")
	if p.WorktreePath == "" {
		return nil
	}
	// First try safe git worktree removal (supports managed, repo_dotdir, sibling, custom inside allowed_roots while blocking main worktree)
	if _, err := d.RemoveGitWorktree(ctx, hub.GitWorktreeRemoveParams{
		RepoPath:     p.RepoPath,
		WorktreePath: p.WorktreePath,
		Force:        true,
		Prune:        true,
	}); err == nil {
		return nil
	}
	// Fallback cleanup strictly restricted to agent-managed worktreesDir
	validated, err := ValidateAllowedRoot(p.WorktreePath, nil, worktreesDir)
	if err != nil {
		return err
	}
	if p.RepoPath != "" {
		if validatedRepo, rerr := ValidateAllowedRoot(p.RepoPath, d.getAllowedRoots(), worktreesDir); rerr == nil {
			_, _ = runGit(ctx, validatedRepo, "worktree", "remove", "--force", validated)
			_, _ = runGit(ctx, validatedRepo, "worktree", "prune")
		}
	}
	return os.RemoveAll(validated)
}

func (d *Daemon) GitStatus(ctx context.Context, p hub.GitStatusParams) (hub.GitStatusResult, error) {
	wt, err := d.validateWorktreePath(p.WorktreePath)
	if err != nil {
		return hub.GitStatusResult{}, err
	}
	branch, _ := runGit(ctx, wt, "rev-parse", "--abbrev-ref", "HEAD")
	branch = strings.TrimSpace(branch)

	porcelain, err := runGit(ctx, wt, "status", "--porcelain=v1")
	if err != nil {
		return hub.GitStatusResult{}, err
	}
	files := []hub.GitStatusFile{}
	for _, line := range strings.Split(porcelain, "\n") {
		if len(line) < 4 {
			continue
		}
		files = append(files, hub.GitStatusFile{
			Status: strings.TrimSpace(line[:2]),
			Path:   strings.TrimSpace(line[3:]),
		})
	}

	logOut, _ := runGit(ctx, wt, "log", "-n", "12", "--pretty=format:%h\x1f%s\x1f%an\x1f%ar")
	commits := []hub.GitCommitSummary{}
	for _, line := range strings.Split(strings.TrimSpace(logOut), "\n") {
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\x1f")
		if len(parts) == 4 {
			commits = append(commits, hub.GitCommitSummary{
				Hash:    parts[0],
				Message: parts[1],
				Author:  parts[2],
				Date:    parts[3],
			})
		}
	}

	return hub.GitStatusResult{
		Branch:  branch,
		Clean:   len(files) == 0,
		Files:   files,
		Commits: commits,
	}, nil
}

func (d *Daemon) GitDiff(ctx context.Context, p hub.GitDiffParams) (hub.GitDiffResult, error) {
	wt, err := d.validateWorktreePath(p.WorktreePath)
	if err != nil {
		return hub.GitDiffResult{}, err
	}
	branch, _ := runGit(ctx, wt, "rev-parse", "--abbrev-ref", "HEAD")
	branch = strings.TrimSpace(branch)

	// Collect both working-tree changes and commits ahead of baseBranch
	var diffBuf strings.Builder
	baseRef := strings.TrimSpace(p.BaseBranch)
	if baseRef != "" && baseRef != branch && isSafeBranchRef(baseRef) {
		if d1, err := runGit(ctx, wt, "diff", baseRef+"...HEAD"); err == nil && d1 != "" {
			diffBuf.WriteString(d1)
		}
	}
	if d2, err := runGit(ctx, wt, "diff", "HEAD"); err == nil && d2 != "" {
		if diffBuf.Len() > 0 {
			diffBuf.WriteString("\n")
		}
		diffBuf.WriteString(d2)
	}
	// Also include untracked files cleanly as synthetic unified diffs (up to 64KB per file)
	untracked, _ := runGit(ctx, wt, "ls-files", "--others", "--exclude-standard")
	for _, rel := range strings.Split(strings.TrimSpace(untracked), "\n") {
		rel = strings.TrimSpace(rel)
		if rel == "" {
			continue
		}
		fp, err := ResolveSafePath(wt, rel)
		if err != nil {
			continue
		}
		info, err := os.Stat(fp)
		if err != nil || info.IsDir() || info.Size() > 64*1024 {
			continue
		}
		data, err := os.ReadFile(fp)
		if err != nil || bytes.IndexByte(data, 0) >= 0 {
			continue
		}
		lines := strings.Split(string(data), "\n")
		fmt.Fprintf(&diffBuf, "diff --git a/%s b/%s\nnew file mode 100644\n--- /dev/null\n+++ b/%s\n@@ -0,0 +1,%d @@\n", rel, rel, rel, len(lines))
		for _, l := range lines {
			diffBuf.WriteString("+" + l + "\n")
		}
	}

	raw := diffBuf.String()
	files := parseUnifiedDiff(raw)
	return hub.GitDiffResult{
		Branch:  branch,
		RawDiff: raw,
		Files:   files,
	}, nil
}

func (d *Daemon) GitCommit(ctx context.Context, p hub.GitCommitParams) (hub.GitCommitResult, error) {
	wt, err := d.validateWorktreePath(p.WorktreePath)
	if err != nil {
		return hub.GitCommitResult{}, err
	}
	msg := strings.TrimSpace(p.Message)
	if msg == "" {
		return hub.GitCommitResult{}, errors.New("commit message is required")
	}
	if _, err := runGit(ctx, wt, "add", "-A"); err != nil {
		return hub.GitCommitResult{}, err
	}
	out, err := runGit(ctx, wt, "commit", "-m", msg)
	if err != nil {
		return hub.GitCommitResult{}, err
	}
	hash, _ := runGit(ctx, wt, "rev-parse", "--short", "HEAD")
	if p.Push {
		branch, _ := runGit(ctx, wt, "rev-parse", "--abbrev-ref", "HEAD")
		pushOut, pushErr := runGit(ctx, wt, "push", "-u", "origin", strings.TrimSpace(branch))
		out += "\n" + pushOut
		if pushErr != nil {
			return hub.GitCommitResult{Hash: strings.TrimSpace(hash), Output: out}, pushErr
		}
	}
	return hub.GitCommitResult{Hash: strings.TrimSpace(hash), Output: out}, nil
}

func (d *Daemon) validateWorktreePath(path string) (string, error) {
	worktreesDir := filepath.Join(d.stateDir, "worktrees")
	validated, err := ValidateAllowedRoot(path, d.getAllowedRoots(), worktreesDir)
	if err != nil {
		return "", err
	}
	if d.isProtectedAgentStatePath(validated) {
		return "", errors.New("access to agent credential state directory is forbidden")
	}
	return validated, nil
}

// isProtectedAgentStatePath blocks access to the agent's own stateDir (which holds client.key,
// client.crt, ca.crt, agent.json) even when allowed_roots contains the user's home directory.
// Managed worktrees and repos subdirectories remain accessible.
func (d *Daemon) isProtectedAgentStatePath(evalTarget string) bool {
	if d.stateDir == "" {
		return false
	}
	absState, err := filepath.Abs(d.stateDir)
	if err != nil {
		return false
	}
	evalState, err := filepath.EvalSymlinks(absState)
	if err != nil {
		evalState = absState
	}
	rel, err := filepath.Rel(evalState, evalTarget)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	// Inside stateDir: allow ONLY worktrees/... and repos/...
	if relHasSubdirForOS(rel, "worktrees") {
		return false
	}
	if relHasSubdirForOS(rel, "repos") {
		return false
	}
	return true
}

func parseUnifiedDiff(raw string) []hub.GitDiffFile {
	if strings.TrimSpace(raw) == "" {
		return []hub.GitDiffFile{}
	}
	chunks := strings.Split("\n"+raw, "\ndiff --git ")
	files := make([]hub.GitDiffFile, 0, len(chunks))
	for _, chunk := range chunks[1:] {
		full := "diff --git " + chunk
		lines := strings.Split(full, "\n")
		path := ""
		if len(lines) > 0 {
			fields := strings.Fields(lines[0])
			if len(fields) >= 4 {
				path = strings.TrimPrefix(fields[3], "b/")
			}
		}
		adds, dels := 0, 0
		for _, l := range lines[1:] {
			if strings.HasPrefix(l, "+") && !strings.HasPrefix(l, "+++") {
				adds++
			} else if strings.HasPrefix(l, "-") && !strings.HasPrefix(l, "---") {
				dels++
			}
		}
		files = append(files, hub.GitDiffFile{
			Path:      path,
			Additions: adds,
			Deletions: dels,
			Patch:     full,
		})
	}
	return files
}
