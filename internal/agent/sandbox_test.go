package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elda27/vibe-planet/internal/hub"
)

// @owasp OWASP-A01-10, OWASP-A02-05, ASVS-V05-02, ASVS-V05-03, ASVS-V13-03
func TestSandboxPathContainment(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	secretFile := filepath.Join(outside, "secret.txt")
	_ = os.WriteFile(secretFile, []byte("top-secret"), 0o600)

	// Normal relative path succeeds
	p, err := ResolveSafePath(root, "src/main.go")
	if err != nil {
		t.Fatalf("valid path rejected: %v", err)
	}
	if !strings.HasPrefix(p, root) {
		t.Fatalf("unexpected resolved path: %s", p)
	}

	// Path traversal blocked
	if _, err := ResolveSafePath(root, "../../etc/passwd"); err == nil {
		t.Fatal("expected ../ traversal to be blocked")
	}

	// Symlink escape blocked
	escapeLink := filepath.Join(root, "escape")
	if err := os.Symlink(outside, escapeLink); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if _, err := ResolveSafePath(root, "escape/secret.txt"); err == nil {
		t.Fatal("expected symlink escape outside workspace to be blocked")
	}

	// Allowed roots enforcement
	if _, err := ValidateAllowedRoot(outside, []string{root}, ""); err == nil {
		t.Fatal("expected path outside allowed_roots to be blocked")
	}
	if _, err := ValidateAllowedRoot(filepath.Join(root, "repo"), []string{root}, ""); err != nil {
		t.Fatalf("expected path inside allowed_roots to pass: %v", err)
	}

	// Env sanitization
	t.Setenv("VP_MASTER_KEY", "super-secret")
	t.Setenv("TUNNEL_TOKEN", "cf-secret")
	env := SanitizedEnv(root)
	for _, kv := range env {
		if strings.HasPrefix(kv, "VP_MASTER_KEY=") || strings.HasPrefix(kv, "TUNNEL_TOKEN=") {
			t.Fatalf("secret leaked into child env: %s", kv)
		}
	}
}

func TestWorktreeFilesAndGitLifecycle(t *testing.T) {
	stateDir := t.TempDir()
	repoDir := filepath.Join(t.TempDir(), "demo-repo")
	d := NewDaemon(stateDir, []string{filepath.Dir(repoDir)})

	ctx := context.Background()
	res, err := d.CreateWorktree(ctx, hub.CreateWorktreeParams{
		WorkspaceID: "ws-12345678",
		RepoPath:    repoDir,
		Branch:      "feat/test-branch",
		BaseBranch:  "main",
	})
	if err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}

	// Write a file inside the isolated worktree
	if err := d.WriteFile(hub.WriteFileParams{
		WorktreePath: res.WorktreePath,
		FilePath:     "hello.txt",
		Content:      "Hello Vibe Planet!\n",
	}); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	// Read it back
	readRes, err := d.ReadFile(hub.ReadFileParams{
		WorktreePath: res.WorktreePath,
		FilePath:     "hello.txt",
	})
	if err != nil || readRes.Content != "Hello Vibe Planet!\n" {
		t.Fatalf("ReadFile unexpected: %+v err=%v", readRes, err)
	}

	// Check git status & diff
	st, err := d.GitStatus(ctx, hub.GitStatusParams{WorktreePath: res.WorktreePath})
	if err != nil || st.Clean || st.Branch != "feat/test-branch" {
		t.Fatalf("GitStatus unexpected: %+v err=%v", st, err)
	}
	diff, err := d.GitDiff(ctx, hub.GitDiffParams{WorktreePath: res.WorktreePath, BaseBranch: "main"})
	if err != nil || len(diff.Files) == 0 || !strings.Contains(diff.RawDiff, "Hello Vibe Planet!") {
		t.Fatalf("GitDiff unexpected: %+v err=%v", diff, err)
	}

	// Commit changes
	commitRes, err := d.GitCommit(ctx, hub.GitCommitParams{
		WorktreePath: res.WorktreePath,
		Message:      "Add hello.txt",
	})
	if err != nil || commitRes.Hash == "" {
		t.Fatalf("GitCommit failed: %+v err=%v", commitRes, err)
	}

	// Remove worktree cleanly
	if err := d.RemoveWorktree(ctx, hub.RemoveWorktreeParams{
		WorkspaceID:  "ws-12345678",
		RepoPath:     repoDir,
		WorktreePath: res.WorktreePath,
	}); err != nil {
		t.Fatalf("RemoveWorktree: %v", err)
	}
}

// @owasp OWASP-A01-10, ASVS-V05-03
func TestBrowseDir(t *testing.T) {
	stateDir := t.TempDir()
	root := t.TempDir()
	outside := t.TempDir()

	repoA := filepath.Join(root, "alpha-repo")
	if err := os.MkdirAll(filepath.Join(repoA, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoA, "README.md"), []byte("# Alpha"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	d := NewDaemon(stateDir, []string{root})

	// 1. Empty path defaults to first allowed root
	res, err := d.BrowseDir(hub.BrowseDirParams{})
	if err != nil {
		t.Fatalf("BrowseDir default: %v", err)
	}
	if !res.Exists || res.ParentPath != "" || len(res.Entries) != 2 {
		t.Fatalf("unexpected default browse result: %+v", res)
	}
	if !res.Entries[0].IsDir || res.Entries[0].Name != "alpha-repo" || !res.Entries[0].IsGitRepo {
		t.Fatalf("expected alpha-repo dir first with IsGitRepo=true, got %+v", res.Entries[0])
	}
	if res.Entries[1].IsDir || res.Entries[1].Name != "notes.txt" {
		t.Fatalf("expected notes.txt second, got %+v", res.Entries[1])
	}

	// 2. Exact directory lists files inside it and reports IsGitRepo + ParentPath
	subRes, err := d.BrowseDir(hub.BrowseDirParams{Path: repoA})
	if err != nil {
		t.Fatalf("BrowseDir subdir: %v", err)
	}
	if !subRes.Exists || !subRes.IsGitRepo || subRes.ParentPath == "" {
		t.Fatalf("expected subdir to exist as git repo with parent, got %+v", subRes)
	}
	foundReadme := false
	for _, e := range subRes.Entries {
		if e.Name == "README.md" && !e.IsDir {
			foundReadme = true
		}
	}
	if !foundReadme {
		t.Fatalf("expected README.md in alpha-repo entries: %+v", subRes.Entries)
	}

	// 3. Partial path falls back to parent with prefix/substring filtering
	partialRes, err := d.BrowseDir(hub.BrowseDirParams{Path: filepath.Join(root, "alp")})
	if err != nil {
		t.Fatalf("BrowseDir partial: %v", err)
	}
	if partialRes.Exists || partialRes.FilterPrefix != "alp" || len(partialRes.Entries) != 1 || partialRes.Entries[0].Name != "alpha-repo" {
		t.Fatalf("unexpected partial browse result: %+v", partialRes)
	}

	// 3b. Substring match works inside parent directory
	subMatchRes, err := d.BrowseDir(hub.BrowseDirParams{Path: filepath.Join(root, "repo")})
	if err != nil {
		t.Fatalf("BrowseDir substring: %v", err)
	}
	if subMatchRes.Exists || subMatchRes.FilterPrefix != "repo" || len(subMatchRes.Entries) != 1 || subMatchRes.Entries[0].Name != "alpha-repo" {
		t.Fatalf("unexpected substring browse result: %+v", subMatchRes)
	}

	// 3c. Relative folder name resolves against first allowed root
	relRes, err := d.BrowseDir(hub.BrowseDirParams{Path: "alp"})
	if err != nil {
		t.Fatalf("BrowseDir relative: %v", err)
	}
	if len(relRes.Entries) != 1 || relRes.Entries[0].Name != "alpha-repo" {
		t.Fatalf("unexpected relative browse result: %+v", relRes)
	}

	// 3d. Prefix of an allowed_root suggests that allowed_root without reading outside dirs
	rootPrefix := root[:len(root)-2]
	prefixRes, err := d.BrowseDir(hub.BrowseDirParams{Path: rootPrefix})
	if err != nil {
		t.Fatalf("BrowseDir allowed_root prefix: %v", err)
	}
	if len(prefixRes.Entries) != 1 || prefixRes.Entries[0].Path != filepath.Clean(root) {
		t.Fatalf("unexpected allowed_root prefix result: %+v", prefixRes)
	}

	// 4. Outside allowed_roots and relative traversal are rejected
	if _, err := d.BrowseDir(hub.BrowseDirParams{Path: outside}); err == nil {
		t.Fatal("expected path outside allowed_roots to be rejected")
	}
	if _, err := d.BrowseDir(hub.BrowseDirParams{Path: "../../etc"}); err == nil {
		t.Fatal("expected relative traversal outside allowed_roots to be rejected")
	}
}

// @owasp OWASP-A01-11, OWASP-A02-05, OWASP-A05-02, OWASP-A05-03, ASVS-V01-03, ASVS-V01-04, ASVS-V05-04, ASVS-V05-06, ASVS-V13-03
func TestAgentSecurityHardening(t *testing.T) {
	// 1. Agent stateDir credentials must NEVER be readable even when allowed_roots includes its parent (e.g. $HOME)
	fakeHome := t.TempDir()
	stateDir := filepath.Join(fakeHome, ".config", "vibe-planet", "agent")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(stateDir, "client.key")
	if err := os.WriteFile(keyPath, []byte("PRIVATE KEY MATERIAL"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := NewDaemon(stateDir, []string{fakeHome})

	if _, err := d.ReadFile(hub.ReadFileParams{
		WorktreePath: fakeHome,
		FilePath:     ".config/vibe-planet/agent/client.key",
	}); err == nil {
		t.Fatal("expected reading agent client.key from $HOME allowed_root to be blocked")
	}
	if err := d.WriteFile(hub.WriteFileParams{
		WorktreePath: fakeHome,
		FilePath:     ".config/vibe-planet/agent/agent.json",
		Content:      "{}",
	}); err == nil {
		t.Fatal("expected writing agent stateDir from $HOME allowed_root to be blocked")
	}
	if _, err := d.BrowseDir(hub.BrowseDirParams{Path: stateDir}); err == nil {
		t.Fatal("expected browsing agent stateDir to be blocked")
	}

	// 2. CreateWorktree rejects malicious BaseBranch and WorkspaceID
	ctx := context.Background()
	if _, err := d.CreateWorktree(ctx, hub.CreateWorktreeParams{
		WorkspaceID: "../../escape",
		Branch:      "feat/ok",
		BaseBranch:  "main",
	}); err == nil {
		t.Fatal("expected traversal WorkspaceID to be rejected")
	}
	if _, err := d.CreateWorktree(ctx, hub.CreateWorktreeParams{
		WorkspaceID: "ws-12345678",
		Branch:      "feat/ok",
		BaseBranch:  "--output=/tmp/pwned",
	}); err == nil {
		t.Fatal("expected flag-like BaseBranch to be rejected")
	}

	// 3. buildProviderCommand rejects flag-like model and places "--" before positional prompts
	_, codexArgs, _ := buildProviderCommand("codex", "--dangerously-bypass-approvals-and-sandbox", "--evil-effort", "--evil-flag", "", "read-only")
	for _, a := range codexArgs {
		if a == "--model" || a == "--dangerously-bypass-approvals-and-sandbox" {
			t.Fatalf("unsafe model should not be passed to codex: %v", codexArgs)
		}
	}
	foundSep := false
	for i, a := range codexArgs {
		if a == "--" && i+1 < len(codexArgs) && codexArgs[i+1] == "--evil-flag" {
			foundSep = true
		}
	}
	if !foundSep {
		t.Fatalf("expected '--' separator before codex prompt, got %v", codexArgs)
	}

	// 4. SanitizedEnv strips expanded secret variables
	t.Setenv("VP_TOKEN", "vpt_secret")
	t.Setenv("VP_OIDC_CLIENT_SECRET", "oidc-secret")
	t.Setenv("VP_BOOTSTRAP_PASSWORD", "admin-pass")
	t.Setenv("DATABASE_URI", "postgres://user:pass@db/vp")
	for _, kv := range SanitizedEnv(fakeHome) {
		for _, blocked := range []string{"VP_TOKEN=", "VP_OIDC_CLIENT_SECRET=", "VP_BOOTSTRAP_PASSWORD=", "DATABASE_URI="} {
			if strings.HasPrefix(kv, blocked) {
				t.Fatalf("secret leaked into child env: %s", kv)
			}
		}
	}
}
