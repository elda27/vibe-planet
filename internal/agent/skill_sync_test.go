package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elda27/vibe-planet/internal/hub"
)

func TestSyncWorkspaceSkillCommitIdempotentRenameAndRemove(t *testing.T) {
	repoDir, d := initTestGitRepo(t)
	ctx := context.Background()

	// Seed a hand-written skill committed on main
	handWrittenDir := filepath.Join(repoDir, ".agents", "skills", "tdd-playwright-e2e")
	if err := os.MkdirAll(handWrittenDir, 0o755); err != nil {
		t.Fatal(err)
	}
	handWrittenFile := filepath.Join(handWrittenDir, "SKILL.md")
	if err := os.WriteFile(handWrittenFile, []byte("---\nname: tdd-playwright-e2e\n---\n# Hand-written\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, repoDir, "add", ".agents/skills/tdd-playwright-e2e/SKILL.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, repoDir, "commit", "-m", "chore: add hand-written skill"); err != nil {
		t.Fatal(err)
	}

	// Leave an unrelated dirty file in the user's main working tree (must never be touched or staged!)
	dirtyFile := filepath.Join(repoDir, "wip-local.txt")
	if err := os.WriteFile(dirtyFile, []byte("local uncommitted work\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	contentOpsV1 := "---\nname: vp-kanban-infra-ops\ndescription: \"[Workspace: Infra Ops] ops\"\n---\n\n<!-- vibe-planet:managed workspace_id=\"kw-ops-1\" skill_name=\"vp-kanban-infra-ops\" -->\n\n# Infra Ops\n"

	// 1. Initial sync commits skill cleanly without touching dirty file or hand-written skill
	res1, err := d.SyncWorkspaceSkill(ctx, hub.GitSyncWorkspaceSkillParams{
		RepoPath:      repoDir,
		WorkspaceID:   "kw-ops-1",
		SkillName:     "vp-kanban-infra-ops",
		Content:       contentOpsV1,
		SyncMode:      "commit",
		CommitMessage: "chore(kanban): sync vp-kanban-infra-ops skill",
	})
	if err != nil {
		t.Fatalf("SyncWorkspaceSkill(initial): %v", err)
	}
	if res1.Status != "synced" || res1.CommitHash == "" || res1.Branch != "main" {
		t.Fatalf("unexpected initial sync result: %+v", res1)
	}

	gotBytes, err := os.ReadFile(filepath.Join(repoDir, ".agents", "skills", "vp-kanban-infra-ops", "SKILL.md"))
	if err != nil || string(gotBytes) != contentOpsV1 {
		t.Fatalf("expected committed skill content, err=%v got=%q", err, string(gotBytes))
	}
	// Verify dirty file still exists and was NOT committed
	if dirtyBytes, err := os.ReadFile(dirtyFile); err != nil || string(dirtyBytes) != "local uncommitted work\n" {
		t.Fatalf("dirty file must remain intact: err=%v", err)
	}
	if tracked, _ := runGit(ctx, repoDir, "ls-files", "wip-local.txt"); strings.TrimSpace(tracked) != "" {
		t.Fatalf("dirty file must not be staged/committed, ls-files=%q", tracked)
	}

	// 2. Identical content is idempotent -> status "no_change"
	res2, err := d.SyncWorkspaceSkill(ctx, hub.GitSyncWorkspaceSkillParams{
		RepoPath:    repoDir,
		WorkspaceID: "kw-ops-1",
		SkillName:   "vp-kanban-infra-ops",
		Content:     contentOpsV1,
		SyncMode:    "commit",
	})
	if err != nil {
		t.Fatalf("SyncWorkspaceSkill(idempotent): %v", err)
	}
	if res2.Status != "no_change" {
		t.Fatalf("expected no_change, got %+v", res2)
	}

	// 3. Rename workspace skill (same workspace_id, new skill name) removes old dir & writes new dir atomically
	contentOpsV2 := "---\nname: vp-kanban-prod-infra\ndescription: \"[Workspace: Prod Infra] ops\"\n---\n\n<!-- vibe-planet:managed workspace_id=\"kw-ops-1\" skill_name=\"vp-kanban-prod-infra\" -->\n\n# Prod Infra\n"
	res3, err := d.SyncWorkspaceSkill(ctx, hub.GitSyncWorkspaceSkillParams{
		RepoPath:    repoDir,
		WorkspaceID: "kw-ops-1",
		SkillName:   "vp-kanban-prod-infra",
		Content:     contentOpsV2,
		SyncMode:    "commit",
	})
	if err != nil {
		t.Fatalf("SyncWorkspaceSkill(rename): %v", err)
	}
	if res3.Status != "synced" {
		t.Fatalf("expected synced after rename, got %+v", res3)
	}
	if _, err := os.Stat(filepath.Join(repoDir, ".agents", "skills", "vp-kanban-infra-ops")); !os.IsNotExist(err) {
		t.Fatalf("expected old renamed skill dir to be removed, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(repoDir, ".agents", "skills", "vp-kanban-prod-infra", "SKILL.md")); err != nil {
		t.Fatalf("expected new renamed skill file to exist: %v", err)
	}

	// 4. Second workspace coexists in same repository without overwriting first
	contentApp := "---\nname: vp-kanban-vibe-planet\ndescription: \"[Workspace: vibe-planet] app\"\n---\n\n<!-- vibe-planet:managed workspace_id=\"kw-app-2\" skill_name=\"vp-kanban-vibe-planet\" -->\n\n# App\n"
	res4, err := d.SyncWorkspaceSkill(ctx, hub.GitSyncWorkspaceSkillParams{
		RepoPath:    repoDir,
		WorkspaceID: "kw-app-2",
		SkillName:   "vp-kanban-vibe-planet",
		Content:     contentApp,
		SyncMode:    "commit",
	})
	if err != nil || res4.Status != "synced" {
		t.Fatalf("SyncWorkspaceSkill(second workspace): res=%+v err=%v", res4, err)
	}

	// 5. Removing kw-ops-1 removes only vp-kanban-prod-infra and preserves kw-app-2 & hand-written skill
	res5, err := d.SyncWorkspaceSkill(ctx, hub.GitSyncWorkspaceSkillParams{
		RepoPath:    repoDir,
		WorkspaceID: "kw-ops-1",
		SkillName:   "vp-kanban-prod-infra",
		Remove:      true,
		SyncMode:    "commit",
	})
	if err != nil || res5.Status != "removed" {
		t.Fatalf("SyncWorkspaceSkill(remove): res=%+v err=%v", res5, err)
	}
	if _, err := os.Stat(filepath.Join(repoDir, ".agents", "skills", "vp-kanban-prod-infra")); !os.IsNotExist(err) {
		t.Fatalf("expected removed skill dir to be absent")
	}
	if _, err := os.Stat(filepath.Join(repoDir, ".agents", "skills", "vp-kanban-vibe-planet", "SKILL.md")); err != nil {
		t.Fatalf("expected other workspace skill to remain: %v", err)
	}
	if _, err := os.Stat(handWrittenFile); err != nil {
		t.Fatalf("expected hand-written skill to remain untouched: %v", err)
	}
}

func TestSyncWorkspaceSkillCommitAndPushToBareRemote(t *testing.T) {
	repoDir, d := initTestGitRepo(t)
	ctx := context.Background()

	bareDir := filepath.Join(t.TempDir(), "origin.git")
	if _, err := runGit(ctx, filepath.Dir(bareDir), "init", "--bare", bareDir); err != nil {
		t.Fatalf("git init --bare: %v", err)
	}
	if _, err := runGit(ctx, repoDir, "remote", "add", "origin", bareDir); err != nil {
		t.Fatalf("git remote add: %v", err)
	}
	if _, err := runGit(ctx, repoDir, "push", "-u", "origin", "main"); err != nil {
		t.Fatalf("initial git push: %v", err)
	}

	content := "---\nname: vp-kanban-ops\ndescription: \"[Workspace: Ops]\"\n---\n\n<!-- vibe-planet:managed workspace_id=\"kw-push-1\" skill_name=\"vp-kanban-ops\" -->\n"
	res, err := d.SyncWorkspaceSkill(ctx, hub.GitSyncWorkspaceSkillParams{
		RepoPath:    repoDir,
		WorkspaceID: "kw-push-1",
		SkillName:   "vp-kanban-ops",
		Content:     content,
		SyncMode:    "commit_and_push",
	})
	if err != nil {
		t.Fatalf("SyncWorkspaceSkill(commit_and_push): %v", err)
	}
	if res.Status != "synced" || res.CommitHash == "" {
		t.Fatalf("unexpected push result: %+v", res)
	}

	remoteHead, err := runGit(ctx, bareDir, "rev-parse", "refs/heads/main")
	if err != nil {
		t.Fatalf("bare rev-parse: %v", err)
	}
	if strings.TrimSpace(remoteHead) != res.CommitHash {
		t.Fatalf("remote main HEAD = %q, want %q", strings.TrimSpace(remoteHead), res.CommitHash)
	}
}

// @owasp OWASP-A01-09, OWASP-A01-18, OWASP-A05-02, ASVS-V01-02, ASVS-V05-02, ASVS-V05-09
func TestSyncWorkspaceSkillSecurityGuards(t *testing.T) {
	repoDir, d := initTestGitRepo(t)
	ctx := context.Background()

	// 1. Repo outside allowed_roots rejected
	outsideDir := t.TempDir()
	if _, err := d.SyncWorkspaceSkill(ctx, hub.GitSyncWorkspaceSkillParams{
		RepoPath:    outsideDir,
		WorkspaceID: "kw-1",
		SkillName:   "vp-kanban-ops",
		Content:     "test",
	}); err == nil {
		t.Fatal("expected repo outside allowed_roots to be rejected")
	}

	// 2. Non-managed skill name (hand-written or traversal) rejected
	for _, badSkill := range []string{"tdd-playwright-e2e", "../escape", "vp-kanban-../escape", "vp-kanban-a/b", ""} {
		if _, err := d.SyncWorkspaceSkill(ctx, hub.GitSyncWorkspaceSkillParams{
			RepoPath:    repoDir,
			WorkspaceID: "kw-1",
			SkillName:   badSkill,
			Content:     "test",
		}); err == nil {
			t.Errorf("expected invalid skill name %q to be rejected", badSkill)
		}
	}

	// 3. Invalid WorkspaceID rejected
	if _, err := d.SyncWorkspaceSkill(ctx, hub.GitSyncWorkspaceSkillParams{
		RepoPath:    repoDir,
		WorkspaceID: "../bad",
		SkillName:   "vp-kanban-ops",
		Content:     "test",
	}); err == nil {
		t.Fatal("expected invalid workspace_id to be rejected")
	}

	// 4. Flag-injection BaseBranch rejected
	if _, err := d.SyncWorkspaceSkill(ctx, hub.GitSyncWorkspaceSkillParams{
		RepoPath:    repoDir,
		WorkspaceID: "kw-1",
		SkillName:   "vp-kanban-ops",
		BaseBranch:  "--upload-pack=id",
		Content:     "test",
	}); err == nil {
		t.Fatal("expected flag-like base branch to be rejected")
	}

	// 5. NUL byte / oversized content rejected
	if _, err := d.SyncWorkspaceSkill(ctx, hub.GitSyncWorkspaceSkillParams{
		RepoPath:    repoDir,
		WorkspaceID: "kw-1",
		SkillName:   "vp-kanban-ops",
		Content:     "abc\x00def",
	}); err == nil {
		t.Fatal("expected NUL byte in content to be rejected")
	}
	if _, err := d.SyncWorkspaceSkill(ctx, hub.GitSyncWorkspaceSkillParams{
		RepoPath:    repoDir,
		WorkspaceID: "kw-1",
		SkillName:   "vp-kanban-ops",
		Content:     strings.Repeat("x", 130*1024),
	}); err == nil {
		t.Fatal("expected oversized skill content to be rejected")
	}

	// 6. Symlink escaping repo inside .agents/skills rejected
	outsideTarget := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repoDir, ".agents", "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	symlinkPath := filepath.Join(repoDir, ".agents", "skills", "vp-kanban-sym")
	if err := os.Symlink(outsideTarget, symlinkPath); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if _, err := runGit(ctx, repoDir, "add", ".agents/skills/vp-kanban-sym"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, repoDir, "commit", "-m", "test: add escaping symlink"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SyncWorkspaceSkill(ctx, hub.GitSyncWorkspaceSkillParams{
		RepoPath:    repoDir,
		WorkspaceID: "kw-sym",
		SkillName:   "vp-kanban-sym",
		Content:     "<!-- vibe-planet:managed workspace_id=\"kw-sym\" skill_name=\"vp-kanban-sym\" -->\n",
	}); err == nil {
		t.Fatal("expected symlink escaping repo boundary to be rejected")
	}
}
