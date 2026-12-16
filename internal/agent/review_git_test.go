package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elda27/vibe-planet/internal/hub"
)

func initTestGitRepo(t *testing.T) (string, *Daemon) {
	t.Helper()
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	repoDir := filepath.Join(root, "repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatalf("mkdir repo: %v", err)
	}
	ctx := context.Background()
	if _, err := runGit(ctx, repoDir, "init", "-b", "main"); err != nil {
		t.Fatalf("git init: %v", err)
	}
	if _, err := runGit(ctx, repoDir, "config", "user.name", "Test User"); err != nil {
		t.Fatalf("git config user.name: %v", err)
	}
	if _, err := runGit(ctx, repoDir, "config", "user.email", "test@example.com"); err != nil {
		t.Fatalf("git config user.email: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "main.go"), []byte("package main\n\nfunc main() {\n\tprintln(\"hello\")\n}\n"), 0o644); err != nil {
		t.Fatalf("write main.go: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("# Demo\n"), 0o644); err != nil {
		t.Fatalf("write README.md: %v", err)
	}
	if _, err := runGit(ctx, repoDir, "add", "-A"); err != nil {
		t.Fatalf("git add: %v", err)
	}
	if _, err := runGit(ctx, repoDir, "commit", "-m", "initial commit"); err != nil {
		t.Fatalf("git commit: %v", err)
	}
	d := NewDaemon(stateDir, []string{root})
	return repoDir, d
}

func TestGitReviewChangesListsModifiedUntrackedAndDeleted(t *testing.T) {
	repoDir, d := initTestGitRepo(t)
	ctx := context.Background()

	// Modify main.go
	if err := os.WriteFile(filepath.Join(repoDir, "main.go"), []byte("package main\n\nfunc main() {\n\tprintln(\"updated\")\n\tprintln(\"world\")\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Create untracked nested file (including .env)
	if err := os.MkdirAll(filepath.Join(repoDir, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "config", ".env"), []byte("API_KEY=secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Delete README.md
	if err := os.Remove(filepath.Join(repoDir, "README.md")); err != nil {
		t.Fatal(err)
	}

	res, err := d.GitReviewChanges(ctx, hub.GitReviewChangesParams{WorktreePath: repoDir})
	if err != nil {
		t.Fatalf("GitReviewChanges: %v", err)
	}
	if !res.IsGitRepo {
		t.Fatal("expected IsGitRepo=true")
	}
	if res.Branch != "main" {
		t.Fatalf("expected branch main, got %q", res.Branch)
	}
	byPath := map[string]hub.GitReviewFile{}
	for _, f := range res.Files {
		byPath[f.Path] = f
	}
	mod, ok := byPath["main.go"]
	if !ok || mod.Status != "modified" || mod.IsNew {
		t.Fatalf("unexpected main.go entry: %+v", mod)
	}
	if mod.Additions < 2 || mod.Deletions < 1 || !strings.Contains(mod.Patch, "+	println(\"updated\")") {
		t.Fatalf("unexpected main.go diff: %+v", mod)
	}
	envFile, ok := byPath["config/.env"]
	if !ok || envFile.Status != "untracked" || !envFile.IsNew {
		t.Fatalf("expected untracked nested config/.env with IsNew=true, got %+v", envFile)
	}
	if !strings.Contains(envFile.Patch, "+API_KEY=secret") {
		t.Fatalf("expected synthetic diff patch for untracked file, got %q", envFile.Patch)
	}
	del, ok := byPath["README.md"]
	if !ok || del.Status != "deleted" || del.IsNew {
		t.Fatalf("unexpected README.md entry: %+v", del)
	}
}

func TestGitReviewChangesNonGitDirReturnsFalse(t *testing.T) {
	root := t.TempDir()
	nonGit := filepath.Join(root, "plain")
	if err := os.MkdirAll(nonGit, 0o755); err != nil {
		t.Fatal(err)
	}
	d := NewDaemon(filepath.Join(root, "state"), []string{root})
	res, err := d.GitReviewChanges(context.Background(), hub.GitReviewChangesParams{WorktreePath: nonGit})
	if err != nil {
		t.Fatalf("expected nil error for non-git dir, got %v", err)
	}
	if res.IsGitRepo {
		t.Fatal("expected IsGitRepo=false")
	}
}

func TestGitApplyStageOnlyAndAutoCommitScopedPaths(t *testing.T) {
	repoDir, d := initTestGitRepo(t)
	ctx := context.Background()

	// Edit main.go and create .env
	if err := os.WriteFile(filepath.Join(repoDir, "main.go"), []byte("package main\n\nfunc main() {\n\tprintln(\"v2\")\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, ".env"), []byte("SECRET=123\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Stage-only apply (AutoCommit=false) for main.go only
	res1, err := d.GitApply(ctx, hub.GitApplyParams{
		WorktreePath: repoDir,
		Paths:        []string{"main.go"},
		AutoCommit:   false,
	})
	if err != nil {
		t.Fatalf("GitApply stage-only: %v", err)
	}
	if res1.Committed {
		t.Fatal("expected Committed=false when AutoCommit=false")
	}
	if len(res1.AppliedPaths) != 1 || res1.AppliedPaths[0] != "main.go" {
		t.Fatalf("unexpected AppliedPaths: %+v", res1.AppliedPaths)
	}

	// Verify main.go is staged and .env is NOT staged
	changes, err := d.GitReviewChanges(ctx, hub.GitReviewChangesParams{WorktreePath: repoDir})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range changes.Files {
		if f.Path == "main.go" && !f.Staged {
			t.Fatalf("expected main.go to be staged, got %+v", f)
		}
		if f.Path == ".env" && f.Staged {
			t.Fatalf("expected .env to remain unstaged, got %+v", f)
		}
	}

	// 2. AutoCommit=true for main.go only must commit main.go and leave .env untouched/uncommitted
	res2, err := d.GitApply(ctx, hub.GitApplyParams{
		WorktreePath:  repoDir,
		Paths:         []string{"main.go"},
		AutoCommit:    true,
		CommitMessage: "feat: update main.go",
	})
	if err != nil {
		t.Fatalf("GitApply auto-commit: %v", err)
	}
	if !res2.Committed || res2.CommitHash == "" {
		t.Fatalf("expected committed with hash, got %+v", res2)
	}

	// Check committed files in HEAD only contain main.go, NOT .env
	showOut, err := runGit(ctx, repoDir, "show", "--stat", "--name-only", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(showOut, "main.go") || strings.Contains(showOut, ".env") {
		t.Fatalf("unexpected HEAD commit contents: %s", showOut)
	}
}

func TestGitRevertRestoresTrackedAndDeletesUntracked(t *testing.T) {
	repoDir, d := initTestGitRepo(t)
	ctx := context.Background()

	// Modify and stage main.go
	if err := os.WriteFile(filepath.Join(repoDir, "main.go"), []byte("package main\n// dirty\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, repoDir, "add", "main.go"); err != nil {
		t.Fatal(err)
	}
	// Create untracked file
	if err := os.WriteFile(filepath.Join(repoDir, "temp_file.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Delete README.md
	if err := os.Remove(filepath.Join(repoDir, "README.md")); err != nil {
		t.Fatal(err)
	}

	res, err := d.GitRevert(ctx, hub.GitRevertParams{
		WorktreePath: repoDir,
		Paths:        []string{"main.go", "temp_file.txt", "README.md"},
	})
	if err != nil {
		t.Fatalf("GitRevert: %v", err)
	}
	if len(res.RevertedPaths) != 3 {
		t.Fatalf("expected 3 reverted paths, got %+v", res.RevertedPaths)
	}

	// Verify main.go restored
	data, err := os.ReadFile(filepath.Join(repoDir, "main.go"))
	if err != nil || !strings.Contains(string(data), "println(\"hello\")") {
		t.Fatalf("main.go not restored: err=%v content=%q", err, string(data))
	}
	// Verify temp_file.txt removed
	if _, err := os.Stat(filepath.Join(repoDir, "temp_file.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected temp_file.txt to be removed, stat err=%v", err)
	}
	// Verify README.md restored
	if _, err := os.Stat(filepath.Join(repoDir, "README.md")); err != nil {
		t.Fatalf("expected README.md to be restored: %v", err)
	}
}

// @owasp OWASP-A05-03, ASVS-V01-04
func TestGitApplyAndRevertRejectUnsafePaths(t *testing.T) {
	repoDir, d := initTestGitRepo(t)
	ctx := context.Background()

	for _, bad := range []string{"../escape.txt", "/etc/passwd", "--option", ""} {
		if _, err := d.GitApply(ctx, hub.GitApplyParams{WorktreePath: repoDir, Paths: []string{bad}}); err == nil {
			t.Fatalf("GitApply should reject unsafe path %q", bad)
		}
		if _, err := d.GitRevert(ctx, hub.GitRevertParams{WorktreePath: repoDir, Paths: []string{bad}}); err == nil {
			t.Fatalf("GitRevert should reject unsafe path %q", bad)
		}
	}
}

func initGitRepoAt(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := runGit(ctx, dir, "init", "-b", "main"); err != nil {
		t.Fatalf("git init %s: %v", dir, err)
	}
	_, _ = runGit(ctx, dir, "config", "user.name", "Test")
	_, _ = runGit(ctx, dir, "config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# repo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, dir, "add", "-A"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, dir, "commit", "-m", "init"); err != nil {
		t.Fatal(err)
	}
}

func TestGitReviewChangesResolvesMultipleReposFromTouchedPaths(t *testing.T) {
	parentDir := t.TempDir()
	outsideDir := t.TempDir()

	repoA := filepath.Join(parentDir, "repo-alpha")
	repoB := filepath.Join(parentDir, "repo-beta")
	outsideRepo := filepath.Join(outsideDir, "secret-repo")
	initGitRepoAt(t, repoA)
	initGitRepoAt(t, repoB)
	initGitRepoAt(t, outsideRepo)

	// Make changes inside repoA (nested subdir), repoB, and outsideRepo
	subA := filepath.Join(repoA, "src", "pkg")
	if err := os.MkdirAll(subA, 0o755); err != nil {
		t.Fatal(err)
	}
	fileA := filepath.Join(subA, "app.ts")
	if err := os.WriteFile(fileA, []byte("export const a = 1;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fileB := filepath.Join(repoB, "README.md")
	if err := os.WriteFile(fileB, []byte("# repo beta updated\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fileOut := filepath.Join(outsideRepo, "README.md")
	if err := os.WriteFile(fileOut, []byte("# outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	d := &Daemon{
		stateDir:     t.TempDir(),
		allowedRoots: []string{parentDir},
	}

	// Non-git parentDir with touched paths across two allowed repos + one disallowed outside repo
	res, err := d.GitReviewChanges(context.Background(), hub.GitReviewChangesParams{
		WorktreePath: parentDir,
		TouchedPaths: []string{
			fileA,
			filepath.Join("repo-alpha", "src", "pkg", "nonexistent-deleted.ts"),
			fileB,
			fileOut,
		},
	})
	if err != nil {
		t.Fatalf("GitReviewChanges: %v", err)
	}
	if !res.IsGitRepo {
		t.Fatalf("expected IsGitRepo=true when touched repos exist, got %+v", res)
	}
	if len(res.Repos) != 2 {
		t.Fatalf("expected 2 unique allowed repos (excluding outsideRepo), got %d: %+v", len(res.Repos), res.Repos)
	}

	evalA, _ := filepath.EvalSymlinks(repoA)
	evalB, _ := filepath.EvalSymlinks(repoB)
	if res.Repos[0].RepoRoot != evalA || len(res.Repos[0].Files) != 1 || res.Repos[0].Files[0].Path != "src/pkg/app.ts" {
		t.Fatalf("unexpected repo[0]: %+v", res.Repos[0])
	}
	if res.Repos[1].RepoRoot != evalB || len(res.Repos[1].Files) != 1 || res.Repos[1].Files[0].Path != "README.md" {
		t.Fatalf("unexpected repo[1]: %+v", res.Repos[1])
	}
}

func TestExtractToolInputPathsPreservesPathsBeforeTruncation(t *testing.T) {
	hugeContent := strings.Repeat("x", 3000)
	args := map[string]any{
		"Content": hugeContent,
		"Path":    "/home/dev/workspace/repo-alpha/src/app.ts",
	}
	paths := extractToolInputPathsFromMap(args)
	if len(paths) != 1 || paths[0] != "/home/dev/workspace/repo-alpha/src/app.ts" {
		t.Fatalf("expected path preserved from map with large content, got %+v", paths)
	}

	patch := "*** Begin Patch\n*** Update File: /repo/a.go\n@@\n-old\n+new\n*** Add File: /repo/b.go\n+hello\n*** End Patch"
	patchPaths := extractPatchHeaderPaths(patch)
	if len(patchPaths) != 2 || patchPaths[0] != "/repo/a.go" || patchPaths[1] != "/repo/b.go" {
		t.Fatalf("unexpected apply_patch paths: %+v", patchPaths)
	}
}
