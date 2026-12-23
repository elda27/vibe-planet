package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elda27/vibe-planet/internal/hub"
)

func TestGitWorktreeListCreateCompareAndRemove(t *testing.T) {
	repoDir, d := initTestGitRepo(t)
	ctx := context.Background()

	// Manually create an external local worktree to verify discovery of pre-existing worktrees
	manualPath := filepath.Join(filepath.Dir(repoDir), "manual-wt")
	if _, err := runGit(ctx, repoDir, "worktree", "add", "-b", "feat/manual", manualPath, "main"); err != nil {
		t.Fatalf("manual git worktree add: %v", err)
	}

	// Create managed worktree via RPC
	created, err := d.CreateGitWorktree(ctx, hub.GitWorktreeCreateParams{
		RepoPath:     repoDir,
		Branch:       "feat/managed-chat",
		BaseBranch:   "main",
		LocationMode: hub.WorktreeLocationManaged,
	})
	if err != nil {
		t.Fatalf("CreateGitWorktree(managed): %v", err)
	}
	if created.LocationMode != hub.WorktreeLocationManaged {
		t.Fatalf("expected managed mode, got %q", created.LocationMode)
	}
	if !strings.HasPrefix(created.Worktree.Path, filepath.Join(d.stateDir, "worktrees")) {
		t.Fatalf("expected managed path under stateDir/worktrees, got %q", created.Worktree.Path)
	}

	// Make a commit and an uncommitted change inside the created worktree
	if err := os.WriteFile(filepath.Join(created.Worktree.Path, "feature.txt"), []byte("hello worktree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, created.Worktree.Path, "add", "feature.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, created.Worktree.Path, "commit", "-m", "feat: add feature.txt"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(created.Worktree.Path, "draft.txt"), []byte("wip\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// List worktrees from inside the newly created worktree (must still resolve repo root and all worktrees)
	listed, err := d.ListWorktrees(ctx, hub.GitWorktreeListParams{RepoPath: created.Worktree.Path})
	if err != nil {
		t.Fatalf("ListWorktrees: %v", err)
	}
	if !listed.IsGitRepo {
		t.Fatal("expected IsGitRepo=true")
	}
	if listed.DefaultBranch != "main" {
		t.Fatalf("expected default branch main, got %q", listed.DefaultBranch)
	}
	if len(listed.Worktrees) != 3 {
		t.Fatalf("expected 3 worktrees (main + manual + managed), got %d: %+v", len(listed.Worktrees), listed.Worktrees)
	}

	var foundMain, foundManual, foundManaged *hub.GitWorktreeInfo
	for i := range listed.Worktrees {
		wt := &listed.Worktrees[i]
		switch wt.Branch {
		case "main":
			foundMain = wt
		case "feat/manual":
			foundManual = wt
		case "feat/managed-chat":
			foundManaged = wt
		}
	}
	if foundMain == nil || !foundMain.IsMain {
		t.Fatalf("main worktree missing or not marked IsMain: %+v", foundMain)
	}
	if foundManual == nil || foundManual.IsManaged {
		t.Fatalf("manual worktree unexpected: %+v", foundManual)
	}
	if foundManaged == nil || !foundManaged.IsManaged || !foundManaged.IsCurrent || !foundManaged.Dirty || foundManaged.Ahead != 1 {
		t.Fatalf("managed worktree metadata unexpected: %+v", foundManaged)
	}

	// Compare worktree against base branch
	cmp, err := d.CompareWorktree(ctx, hub.GitWorktreeCompareParams{
		WorktreePath: created.Worktree.Path,
		BaseBranch:   "main",
	})
	if err != nil {
		t.Fatalf("CompareWorktree: %v", err)
	}
	if cmp.Ahead != 1 || cmp.Behind != 0 || !cmp.Dirty {
		t.Fatalf("unexpected compare stats: ahead=%d behind=%d dirty=%v", cmp.Ahead, cmp.Behind, cmp.Dirty)
	}
	if len(cmp.Commits) != 1 || cmp.Commits[0].Message != "feat: add feature.txt" {
		t.Fatalf("unexpected compare commits: %+v", cmp.Commits)
	}
	if !strings.Contains(cmp.RawDiff, "hello worktree") {
		t.Fatalf("expected diff to include committed worktree change, got %q", cmp.RawDiff)
	}

	// Refuse removing main worktree
	if _, err := d.RemoveGitWorktree(ctx, hub.GitWorktreeRemoveParams{
		RepoPath:     repoDir,
		WorktreePath: repoDir,
		Force:        true,
	}); err == nil {
		t.Fatal("expected removing main worktree to fail")
	}

	// Remove managed worktree with force & branch deletion
	remRes, err := d.RemoveGitWorktree(ctx, hub.GitWorktreeRemoveParams{
		RepoPath:     repoDir,
		WorktreePath: created.Worktree.Path,
		Force:        true,
		DeleteBranch: true,
		Prune:        true,
	})
	if err != nil {
		t.Fatalf("RemoveGitWorktree: %v", err)
	}
	if remRes.DeletedBranch != "feat/managed-chat" || !remRes.Pruned {
		t.Fatalf("unexpected remove result: %+v", remRes)
	}
	if _, err := os.Stat(created.Worktree.Path); !os.IsNotExist(err) {
		t.Fatalf("expected removed worktree dir to be gone, stat err=%v", err)
	}
}

func TestGitWorktreeLocationModesAndAgentDefaults(t *testing.T) {
	repoDir, d := initTestGitRepo(t)
	ctx := context.Background()

	// 1. repo_dotdir (<repo>/.worktrees/<slug>) and auto .git/info/exclude
	resDot, err := d.CreateGitWorktree(ctx, hub.GitWorktreeCreateParams{
		RepoPath:     repoDir,
		Branch:       "feat/dotdir",
		BaseBranch:   "main",
		LocationMode: hub.WorktreeLocationRepoDotDir,
	})
	if err != nil {
		t.Fatalf("CreateGitWorktree(repo_dotdir): %v", err)
	}
	if !strings.HasPrefix(resDot.Worktree.Path, filepath.Join(repoDir, ".worktrees")) {
		t.Fatalf("expected worktree under <repo>/.worktrees, got %q", resDot.Worktree.Path)
	}
	// Main repo git status must remain clean because /.worktrees/ is added to .git/info/exclude
	st, err := d.GitStatus(ctx, hub.GitStatusParams{WorktreePath: repoDir})
	if err != nil {
		t.Fatalf("GitStatus(main): %v", err)
	}
	if !st.Clean {
		t.Fatalf("expected main repo to remain clean after repo_dotdir worktree creation, got files: %+v", st.Files)
	}

	// 2. sibling (<parent>/<repo>-worktrees/<slug>)
	resSib, err := d.CreateGitWorktree(ctx, hub.GitWorktreeCreateParams{
		RepoPath:     repoDir,
		Branch:       "feat/sibling",
		BaseBranch:   "main",
		LocationMode: hub.WorktreeLocationSibling,
	})
	if err != nil {
		t.Fatalf("CreateGitWorktree(sibling): %v", err)
	}
	expectedSibBase := filepath.Join(filepath.Dir(repoDir), filepath.Base(repoDir)+"-worktrees")
	if !strings.HasPrefix(resSib.Worktree.Path, expectedSibBase) {
		t.Fatalf("expected worktree under %q, got %q", expectedSibBase, resSib.Worktree.Path)
	}

	// 3. agent_default using agent-configured custom base dir
	customDir := filepath.Join(filepath.Dir(repoDir), "custom-wt-root")
	d.SetWorktreeDefaults(hub.WorktreeLocationCustom, customDir)
	resDef, err := d.CreateGitWorktree(ctx, hub.GitWorktreeCreateParams{
		RepoPath:     repoDir,
		Branch:       "feat/agent-default",
		BaseBranch:   "main",
		LocationMode: hub.WorktreeLocationAgentDefault,
	})
	if err != nil {
		t.Fatalf("CreateGitWorktree(agent_default->custom): %v", err)
	}
	if !strings.HasPrefix(resDef.Worktree.Path, customDir) {
		t.Fatalf("expected worktree under custom dir %q, got %q", customDir, resDef.Worktree.Path)
	}
}

func TestGitWorktreeMergeSquashConflictAndPush(t *testing.T) {
	repoDir, d := initTestGitRepo(t)
	ctx := context.Background()

	// Set up a local bare remote for push tests
	bareRemote := filepath.Join(filepath.Dir(repoDir), "origin.git")
	if err := os.MkdirAll(bareRemote, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, bareRemote, "init", "--bare"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, repoDir, "remote", "add", "origin", bareRemote); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, repoDir, "push", "-u", "origin", "main"); err != nil {
		t.Fatal(err)
	}

	// 1. Create worktree, commit, push, then merge & cleanup
	wt1, err := d.CreateGitWorktree(ctx, hub.GitWorktreeCreateParams{
		RepoPath:   repoDir,
		Branch:     "feat/merge-me",
		BaseBranch: "main",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt1.Worktree.Path, "merged.txt"), []byte("merged content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, wt1.Worktree.Path, "add", "merged.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, wt1.Worktree.Path, "commit", "-m", "feat: add merged.txt"); err != nil {
		t.Fatal(err)
	}

	pushRes, err := d.PushWorktree(ctx, hub.GitWorktreePushParams{
		WorktreePath: wt1.Worktree.Path,
		Remote:       "origin",
		SetUpstream:  true,
	})
	if err != nil {
		t.Fatalf("PushWorktree: %v", err)
	}
	if pushRes.Branch != "feat/merge-me" || pushRes.Remote != "origin" {
		t.Fatalf("unexpected push result: %+v", pushRes)
	}

	mergeRes, err := d.MergeWorktree(ctx, hub.GitWorktreeMergeParams{
		WorktreePath:      wt1.Worktree.Path,
		TargetBranch:      "main",
		Strategy:          "squash",
		CommitMessage:     "feat: squash merge-me",
		RemoveAfter:       true,
		DeleteBranchAfter: true,
	})
	if err != nil {
		t.Fatalf("MergeWorktree(squash): %v", err)
	}
	if !mergeRes.Merged || !mergeRes.RemovedWorktree || mergeRes.DeletedBranch != "feat/merge-me" {
		t.Fatalf("unexpected merge result: %+v", mergeRes)
	}
	data, err := os.ReadFile(filepath.Join(repoDir, "merged.txt"))
	if err != nil || string(data) != "merged content\n" {
		t.Fatalf("expected merged.txt in main repo, err=%v data=%q", err, string(data))
	}

	// 2. Conflict handling: abort cleanly and report conflict files
	wt2, err := d.CreateGitWorktree(ctx, hub.GitWorktreeCreateParams{
		RepoPath:   repoDir,
		Branch:     "feat/conflict",
		BaseBranch: "main",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Modify README.md on main
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("# Main Version\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, repoDir, "add", "README.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, repoDir, "commit", "-m", "main change"); err != nil {
		t.Fatal(err)
	}
	// Modify README.md differently on worktree branch
	if err := os.WriteFile(filepath.Join(wt2.Worktree.Path, "README.md"), []byte("# Branch Version\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, wt2.Worktree.Path, "add", "README.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, wt2.Worktree.Path, "commit", "-m", "branch change"); err != nil {
		t.Fatal(err)
	}

	conflictRes, err := d.MergeWorktree(ctx, hub.GitWorktreeMergeParams{
		WorktreePath: wt2.Worktree.Path,
		TargetBranch: "main",
		Strategy:     "merge",
	})
	if err == nil {
		t.Fatalf("expected conflict error, got nil (res=%+v)", conflictRes)
	}
	if len(conflictRes.ConflictFiles) == 0 || conflictRes.ConflictFiles[0] != "README.md" {
		t.Fatalf("expected ConflictFiles=[README.md], got %+v", conflictRes.ConflictFiles)
	}
	// Main repo must be left clean after aborted merge
	st, err := d.GitStatus(ctx, hub.GitStatusParams{WorktreePath: repoDir})
	if err != nil || !st.Clean {
		t.Fatalf("expected main repo clean after aborted merge, st=%+v err=%v", st, err)
	}
}

// @owasp OWASP-A01-10, OWASP-A05-03, ASVS-V01-04, ASVS-V05-03, ASVS-V05-06
func TestGitWorktreeSecurityHardening(t *testing.T) {
	repoDir, d := initTestGitRepo(t)
	outside := t.TempDir()
	ctx := context.Background()

	// 1. Custom base dir outside allowed_roots must be rejected
	if _, err := d.CreateGitWorktree(ctx, hub.GitWorktreeCreateParams{
		RepoPath:      repoDir,
		Branch:        "feat/outside",
		LocationMode:  hub.WorktreeLocationCustom,
		CustomBaseDir: outside,
	}); err == nil {
		t.Fatal("expected custom_base_dir outside allowed_roots to be rejected")
	}

	// 2. Custom base dir pointing at agent stateDir credentials must be rejected
	if _, err := d.CreateGitWorktree(ctx, hub.GitWorktreeCreateParams{
		RepoPath:      repoDir,
		Branch:        "feat/state",
		LocationMode:  hub.WorktreeLocationCustom,
		CustomBaseDir: d.stateDir,
	}); err == nil {
		t.Fatal("expected custom_base_dir inside protected agent stateDir to be rejected")
	}

	// 3. Flag injection / traversal in branch, base_branch, dir_name, remote must be rejected
	badBranches := []string{"--orphan", "-b", "../../escape", "feat..bad", "/leading"}
	for _, bad := range badBranches {
		if _, err := d.CreateGitWorktree(ctx, hub.GitWorktreeCreateParams{
			RepoPath: repoDir,
			Branch:   bad,
		}); err == nil {
			t.Fatalf("expected invalid branch %q to be rejected", bad)
		}
		if _, err := d.CreateGitWorktree(ctx, hub.GitWorktreeCreateParams{
			RepoPath:   repoDir,
			Branch:     "feat/ok",
			BaseBranch: bad,
		}); err == nil {
			t.Fatalf("expected invalid base_branch %q to be rejected", bad)
		}
	}
	if _, err := d.CreateGitWorktree(ctx, hub.GitWorktreeCreateParams{
		RepoPath: repoDir,
		Branch:   "feat/ok-dir",
		DirName:  "../../escape",
	}); err == nil {
		t.Fatal("expected traversal dir_name to be rejected")
	}
	if _, err := d.PushWorktree(ctx, hub.GitWorktreePushParams{
		WorktreePath: repoDir,
		Remote:       "--upload-pack=evil",
	}); err == nil {
		t.Fatal("expected malicious remote flag injection to be rejected")
	}

	// 4. Removing non-worktree directory or path outside allowed_roots must be rejected
	plainDir := filepath.Join(filepath.Dir(repoDir), "not-a-worktree")
	if err := os.MkdirAll(plainDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := d.RemoveGitWorktree(ctx, hub.GitWorktreeRemoveParams{
		RepoPath:     repoDir,
		WorktreePath: plainDir,
		Force:        true,
	}); err == nil {
		t.Fatal("expected removing non-worktree directory to be rejected")
	}
	if _, err := d.RemoveGitWorktree(ctx, hub.GitWorktreeRemoveParams{
		RepoPath:     repoDir,
		WorktreePath: outside,
		Force:        true,
	}); err == nil {
		t.Fatal("expected removing directory outside allowed_roots to be rejected")
	}
}

func TestCreateWorktreeRefusesMissingOrNonGitRepoPath(t *testing.T) {
	repoDir, d := initTestGitRepo(t)
	allowedRoot := filepath.Dir(repoDir)
	ctx := context.Background()

	// 1. Non-existent RepoPath inside allowed_roots must fail WITHOUT creating the dir or fake README.md
	missingRepo := filepath.Join(allowedRoot, "k8s-admin-missing")
	if _, err := d.CreateWorktree(ctx, hub.CreateWorktreeParams{
		WorkspaceID: "ws-missing1",
		RepoPath:    missingRepo,
		Branch:      "task/missing1",
		BaseBranch:  "main",
	}); err == nil {
		t.Fatal("expected CreateWorktree to fail when RepoPath does not exist")
	}
	if _, statErr := os.Stat(missingRepo); !os.IsNotExist(statErr) {
		t.Fatalf("CreateWorktree must NOT create missing RepoPath directory %s (statErr=%v)", missingRepo, statErr)
	}

	// 2. Existing non-git directory must fail WITHOUT initializing .git or writing README.md
	plainDir := filepath.Join(allowedRoot, "plain-folder")
	if err := os.MkdirAll(plainDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plainDir, "notes.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := d.CreateWorktree(ctx, hub.CreateWorktreeParams{
		WorkspaceID: "ws-nongit01",
		RepoPath:    plainDir,
		Branch:      "task/nongit01",
		BaseBranch:  "main",
	}); err == nil {
		t.Fatal("expected CreateWorktree to fail when RepoPath is not a git repository")
	}
	if _, statErr := os.Stat(filepath.Join(plainDir, ".git")); !os.IsNotExist(statErr) {
		t.Fatalf("CreateWorktree must NOT run git init inside non-git directory %s", plainDir)
	}
	if _, statErr := os.Stat(filepath.Join(plainDir, "README.md")); !os.IsNotExist(statErr) {
		t.Fatalf("CreateWorktree must NOT create README.md inside non-git directory %s", plainDir)
	}

	// 3. Subdirectory of an existing git repo should anchor to the parent git repo, NOT git-init the subdir
	subDir := filepath.Join(repoDir, "subpkg")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	resSub, err := d.CreateWorktree(ctx, hub.CreateWorktreeParams{
		WorkspaceID: "ws-subdir01",
		RepoPath:    subDir,
		Branch:      "task/subdir01",
		BaseBranch:  "main",
	})
	if err != nil {
		t.Fatalf("CreateWorktree on repo subdirectory failed: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(subDir, ".git")); !os.IsNotExist(statErr) {
		t.Fatalf("CreateWorktree must NOT create nested .git inside subdirectory %s", subDir)
	}
	if _, statErr := os.Stat(filepath.Join(resSub.WorktreePath, "README.md")); statErr != nil {
		t.Fatalf("expected worktree to contain original repo files: %v", statErr)
	}
	_ = d.RemoveWorktree(ctx, hub.RemoveWorktreeParams{
		WorkspaceID:  "ws-subdir01",
		RepoPath:     repoDir,
		WorktreePath: resSub.WorktreePath,
	})

	// 4. Empty RepoPath and empty RepoURL still creates a managed scratch repo inside stateDir
	resScratch, err := d.CreateWorktree(ctx, hub.CreateWorktreeParams{
		WorkspaceID: "ws-scratch1",
		Branch:      "task/scratch1",
		BaseBranch:  "main",
	})
	if err != nil {
		t.Fatalf("CreateWorktree for managed scratch repo failed: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(resScratch.WorktreePath, "README.md")); statErr != nil {
		t.Fatalf("expected managed scratch worktree README.md to exist: %v", statErr)
	}
	_ = d.RemoveWorktree(ctx, hub.RemoveWorktreeParams{
		WorkspaceID:  "ws-scratch1",
		WorktreePath: resScratch.WorktreePath,
	})
}
