package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/kanban"
)

func normalizeSkillSyncMode(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "commit":
		return "commit", nil
	case "commit_and_push":
		return "commit_and_push", nil
	case "branch_pr":
		return "branch_pr", nil
	default:
		return "", fmt.Errorf("unsupported sync_mode %q", raw)
	}
}

func isSymlinkPath(path string) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeSymlink != 0
}

// ensureNoSymlinkChain checks that none of the intermediate path components between
// rootDir and targetRel are symlinks, preventing symlink-based repository escapes.
func ensureNoSymlinkChain(rootDir string, parts ...string) error {
	cur := rootDir
	for _, part := range parts {
		cur = filepath.Join(cur, part)
		if isSymlinkPath(cur) {
			return fmt.Errorf("symlink not permitted at managed skill path %q", part)
		}
	}
	return nil
}

// SyncWorkspaceSkill writes (or removes) a Vibe Planet managed skill under
// `.agents/skills/vp-kanban-<slug>/SKILL.md` using an ephemeral isolated git worktree,
// leaving the user's working tree and hand-written skills untouched.
func (d *Daemon) SyncWorkspaceSkill(ctx context.Context, p hub.GitSyncWorkspaceSkillParams) (hub.GitSyncWorkspaceSkillResult, error) {
	wt, err := d.validateWorktreePath(p.RepoPath)
	if err != nil {
		return hub.GitSyncWorkspaceSkillResult{}, err
	}
	repoRoot, isRepo, err := d.resolveGitRepoRoot(ctx, wt)
	if err != nil {
		return hub.GitSyncWorkspaceSkillResult{}, err
	}
	if !isRepo {
		return hub.GitSyncWorkspaceSkillResult{}, errors.New("directory is not a git repository")
	}
	if !gitHasHead(ctx, repoRoot) {
		return hub.GitSyncWorkspaceSkillResult{}, errors.New("repository has no commits yet")
	}

	wsID := strings.TrimSpace(p.WorkspaceID)
	if !kanban.IsValidManagedWorkspaceID(wsID) {
		return hub.GitSyncWorkspaceSkillResult{}, fmt.Errorf("invalid workspace_id %q", p.WorkspaceID)
	}
	skillName := strings.TrimSpace(p.SkillName)
	if !kanban.IsValidManagedSkillName(skillName) {
		return hub.GitSyncWorkspaceSkillResult{}, fmt.Errorf("invalid managed skill_name %q", p.SkillName)
	}
	syncMode, err := normalizeSkillSyncMode(p.SyncMode)
	if err != nil {
		return hub.GitSyncWorkspaceSkillResult{}, err
	}
	if !p.Remove {
		if len(p.Content) > kanban.MaxSkillContentBytes {
			return hub.GitSyncWorkspaceSkillResult{}, fmt.Errorf("skill content exceeds maximum size (%d bytes)", kanban.MaxSkillContentBytes)
		}
		if strings.ContainsRune(p.Content, 0) {
			return hub.GitSyncWorkspaceSkillResult{}, errors.New("skill content contains invalid NUL byte")
		}
	}

	baseBranch := strings.TrimSpace(p.BaseBranch)
	if baseBranch == "" {
		baseBranch = detectDefaultBranch(ctx, repoRoot)
	}
	if !isSafeBranchRef(baseBranch) {
		return hub.GitSyncWorkspaceSkillResult{}, fmt.Errorf("invalid base branch name %q", baseBranch)
	}
	if _, err := runGit(ctx, repoRoot, "rev-parse", "--verify", "--quiet", "refs/heads/"+baseBranch); err != nil {
		return hub.GitSyncWorkspaceSkillResult{}, fmt.Errorf("base branch %q does not exist locally", baseBranch)
	}

	// Create ephemeral isolated worktree inside agent stateDir (or OS temp) so user's working tree is never dirtied.
	tmpParent := filepath.Join(d.stateDir, "worktrees", "_skill_sync")
	if strings.TrimSpace(d.stateDir) == "" {
		tmpParent = filepath.Join(os.TempDir(), "vibe-planet-skill-sync")
	}
	if err := os.MkdirAll(tmpParent, 0o700); err != nil {
		return hub.GitSyncWorkspaceSkillResult{}, fmt.Errorf("prepare skill sync dir: %w", err)
	}
	tmpWorktree, err := os.MkdirTemp(tmpParent, "sync-*")
	if err != nil {
		return hub.GitSyncWorkspaceSkillResult{}, fmt.Errorf("create temp skill worktree dir: %w", err)
	}
	// git worktree add requires a non-existent path; remove empty temp dir first.
	_ = os.Remove(tmpWorktree)

	randHex := randomShortHex(6)
	workBranch := fmt.Sprintf("vp-skill-sync/%s", randHex)
	if syncMode == "branch_pr" {
		workBranch = "chore/" + skillName
	}

	addArgs := []string{"worktree", "add"}
	if syncMode == "branch_pr" {
		addArgs = append(addArgs, "-B", workBranch, tmpWorktree, baseBranch)
	} else {
		addArgs = append(addArgs, "-b", workBranch, tmpWorktree, baseBranch)
	}
	if out, err := runGit(ctx, repoRoot, addArgs...); err != nil {
		return hub.GitSyncWorkspaceSkillResult{}, fmt.Errorf("create isolated skill sync worktree: %v (%s)", err, strings.TrimSpace(out))
	}

	cleanupTempBranch := syncMode != "branch_pr"
	defer func() {
		_, _ = runGit(ctx, repoRoot, "worktree", "remove", "--force", tmpWorktree)
		_ = os.RemoveAll(tmpWorktree)
		if cleanupTempBranch {
			_, _ = runGit(ctx, repoRoot, "branch", "-D", "--", workBranch)
		}
	}()

	// Verify no symlink escapes along .agents/skills and target managed directory
	if err := ensureNoSymlinkChain(tmpWorktree, ".agents", "skills", skillName); err != nil {
		return hub.GitSyncWorkspaceSkillResult{}, err
	}
	skillsBaseDir, err := ResolveSafePath(tmpWorktree, kanban.ManagedSkillDirRelBase)
	if err != nil {
		return hub.GitSyncWorkspaceSkillResult{}, err
	}

	// Scan existing vp-kanban-* directories to clean up renamed or removed skills owned by THIS workspace_id only.
	if entries, rerr := os.ReadDir(skillsBaseDir); rerr == nil {
		for _, de := range entries {
			entryName := de.Name()
			if !kanban.IsValidManagedSkillName(entryName) {
				continue
			}
			entryDir := filepath.Join(skillsBaseDir, entryName)
			if isSymlinkPath(entryDir) {
				if entryName == skillName {
					return hub.GitSyncWorkspaceSkillResult{}, fmt.Errorf("symlink not permitted at %s", entryName)
				}
				continue
			}
			if !de.IsDir() {
				continue
			}
			existingFile := filepath.Join(entryDir, "SKILL.md")
			if isSymlinkPath(existingFile) {
				if entryName == skillName {
					return hub.GitSyncWorkspaceSkillResult{}, fmt.Errorf("symlink not permitted at %s/SKILL.md", entryName)
				}
				continue
			}
			raw, err := os.ReadFile(existingFile)
			if err != nil {
				continue
			}
			ownerWSID := kanban.ExtractManagedWorkspaceID(string(raw))
			if ownerWSID != wsID {
				continue
			}
			if p.Remove || entryName != skillName {
				safeDelDir, serr := ResolveSafePath(skillsBaseDir, entryName)
				if serr != nil {
					return hub.GitSyncWorkspaceSkillResult{}, serr
				}
				if err := os.RemoveAll(safeDelDir); err != nil {
					return hub.GitSyncWorkspaceSkillResult{}, fmt.Errorf("remove managed skill %q: %w", entryName, err)
				}
			}
		}
	}

	relSkillPath := kanban.ManagedSkillDirRelBase + "/" + skillName + "/SKILL.md"
	if !p.Remove {
		targetFile, err := ResolveSafePath(tmpWorktree, relSkillPath)
		if err != nil {
			return hub.GitSyncWorkspaceSkillResult{}, err
		}
		if err := ensureNoSymlinkChain(tmpWorktree, ".agents", "skills", skillName, "SKILL.md"); err != nil {
			return hub.GitSyncWorkspaceSkillResult{}, err
		}
		if err := os.MkdirAll(filepath.Dir(targetFile), 0o755); err != nil {
			return hub.GitSyncWorkspaceSkillResult{}, fmt.Errorf("create skill directory: %w", err)
		}
		if err := os.WriteFile(targetFile, []byte(p.Content), 0o644); err != nil {
			return hub.GitSyncWorkspaceSkillResult{}, fmt.Errorf("write skill file: %w", err)
		}
	}

	statusOut, err := runGit(ctx, tmpWorktree, "status", "--porcelain", "--", kanban.ManagedSkillDirRelBase)
	if err != nil {
		return hub.GitSyncWorkspaceSkillResult{}, fmt.Errorf("check skill diff status: %w", err)
	}
	if strings.TrimSpace(statusOut) == "" {
		return hub.GitSyncWorkspaceSkillResult{
			Status:    "no_change",
			SkillName: skillName,
			SkillPath: relSkillPath,
			SyncMode:  syncMode,
			Branch:    baseBranch,
		}, nil
	}

	if out, err := runGit(ctx, tmpWorktree, "add", "-A", "--", kanban.ManagedSkillDirRelBase); err != nil {
		return hub.GitSyncWorkspaceSkillResult{}, fmt.Errorf("stage skill changes: %v (%s)", err, strings.TrimSpace(out))
	}

	commitMsg := strings.TrimSpace(p.CommitMessage)
	if commitMsg == "" {
		if p.Remove {
			commitMsg = fmt.Sprintf("chore(kanban): remove %s workspace skill", skillName)
		} else {
			commitMsg = fmt.Sprintf("chore(kanban): sync %s workspace skill", skillName)
		}
	}
	if out, err := runGit(ctx, tmpWorktree, "commit", "-m", commitMsg); err != nil {
		return hub.GitSyncWorkspaceSkillResult{}, fmt.Errorf("commit skill changes: %v (%s)", err, strings.TrimSpace(out))
	}
	hashOut, err := runGit(ctx, tmpWorktree, "rev-parse", "HEAD")
	if err != nil {
		return hub.GitSyncWorkspaceSkillResult{}, err
	}
	commitHash := strings.TrimSpace(hashOut)

	finalStatus := "synced"
	if p.Remove {
		finalStatus = "removed"
	}

	if syncMode == "branch_pr" {
		if out, err := runGit(ctx, tmpWorktree, "push", "-u", "--force-with-lease", "origin", "--", workBranch); err != nil {
			return hub.GitSyncWorkspaceSkillResult{
				Status:     finalStatus,
				SkillName:  skillName,
				SkillPath:  relSkillPath,
				SyncMode:   syncMode,
				Branch:     workBranch,
				CommitHash: commitHash,
				Output:     strings.TrimSpace(out),
			}, fmt.Errorf("push skill sync branch: %v (%s)", err, strings.TrimSpace(out))
		}
		prTitle := strings.TrimSpace(p.PRTitle)
		if prTitle == "" {
			prTitle = commitMsg
		}
		prBody := strings.TrimSpace(p.PRBody)
		if prBody == "" {
			prBody = fmt.Sprintf("Automated Kanban Workspace skill sync (`%s`).", skillName)
		}
		prRes, prErr := d.CreateWorktreePRViaGH(ctx, hub.GitWorktreePRParams{
			WorktreePath: tmpWorktree,
			BaseBranch:   baseBranch,
			Title:        prTitle,
			Body:         prBody,
			PushFirst:    false,
		})
		prURL := ""
		prOutput := ""
		if prErr == nil {
			prURL = prRes.URL
			prOutput = prRes.Output
		} else if m := ghPRURLRe.FindString(prErr.Error()); m != "" {
			prURL = m
		} else {
			prOutput = prErr.Error()
		}
		return hub.GitSyncWorkspaceSkillResult{
			Status:     finalStatus,
			SkillName:  skillName,
			SkillPath:  relSkillPath,
			SyncMode:   syncMode,
			Branch:     workBranch,
			CommitHash: commitHash,
			PRURL:      prURL,
			Output:     strings.TrimSpace(prOutput),
		}, nil
	}

	// Apply commit to baseBranch via strict fast-forward only.
	if err := applyFastForwardToBaseBranch(ctx, repoRoot, baseBranch, workBranch, commitHash); err != nil {
		return hub.GitSyncWorkspaceSkillResult{}, err
	}

	pushOutput := ""
	if syncMode == "commit_and_push" {
		out, perr := runGit(ctx, repoRoot, "push", "origin", "--", baseBranch)
		if perr != nil {
			return hub.GitSyncWorkspaceSkillResult{
				Status:     finalStatus,
				SkillName:  skillName,
				SkillPath:  relSkillPath,
				SyncMode:   syncMode,
				Branch:     baseBranch,
				CommitHash: commitHash,
				Output:     strings.TrimSpace(out),
			}, fmt.Errorf("committed locally (%s) but git push origin %s failed: %v (%s)", commitHash[:min(8, len(commitHash))], baseBranch, perr, strings.TrimSpace(out))
		}
		pushOutput = strings.TrimSpace(out)
	}

	return hub.GitSyncWorkspaceSkillResult{
		Status:     finalStatus,
		SkillName:  skillName,
		SkillPath:  relSkillPath,
		SyncMode:   syncMode,
		Branch:     baseBranch,
		CommitHash: commitHash,
		Output:     pushOutput,
	}, nil
}

func applyFastForwardToBaseBranch(ctx context.Context, repoRoot, baseBranch, sourceBranch, commitHash string) error {
	// Find whether any worktree currently has baseBranch checked out.
	wtOut, err := runGit(ctx, repoRoot, "worktree", "list", "--porcelain")
	if err != nil {
		return fmt.Errorf("inspect git worktrees: %w", err)
	}
	checkedOutDir := ""
	for _, info := range parseGitWorktreePorcelain(wtOut) {
		if !info.Detached && info.Branch == baseBranch {
			checkedOutDir = info.Path
			break
		}
	}
	if checkedOutDir != "" {
		// Safe fast-forward merge in the worktree holding baseBranch: preserves unrelated dirty files
		// and refuses cleanly if managed skill files have local uncommitted conflicts.
		if out, merr := runGit(ctx, checkedOutDir, "merge", "--ff-only", commitHash); merr != nil {
			return fmt.Errorf("fast-forward %s failed (possible uncommitted conflict in %s): %v (%s)", baseBranch, kanban.ManagedSkillDirRelBase, merr, strings.TrimSpace(out))
		}
		return nil
	}
	// baseBranch is not checked out anywhere: strict fast-forward ref update without touching any working tree.
	if out, ferr := runGit(ctx, repoRoot, "fetch", ".", sourceBranch+":"+baseBranch); ferr != nil {
		return fmt.Errorf("fast-forward ref %s failed: %v (%s)", baseBranch, ferr, strings.TrimSpace(out))
	}
	return nil
}
