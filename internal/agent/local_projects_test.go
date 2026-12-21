package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/elda27/vibe-planet/internal/hub"
)

func TestDiscoverLocalProjects(t *testing.T) {
	home := t.TempDir()
	workspaceRoot := filepath.Join(home, "workspace")
	outsideDir := filepath.Join(home, "outside-repo")
	stateDir := filepath.Join(home, ".vibe-planet-agent")

	repoAgyOnly := filepath.Join(workspaceRoot, "vibe-planet")
	repoShared := filepath.Join(workspaceRoot, "sample-app")
	repoCodexOnly := filepath.Join(workspaceRoot, "infra-ops")
	repoCodexSession := filepath.Join(workspaceRoot, "session-repo")
	scratchCodex := filepath.Join(home, "Documents", "Codex", "2026-11-01-scratch")
	untrustedRepo := filepath.Join(workspaceRoot, "untrusted-repo")
	nonGitSessionDir := filepath.Join(workspaceRoot, "just-a-folder")

	for _, dir := range []string{
		repoAgyOnly,
		repoShared,
		repoCodexOnly,
		repoCodexSession,
		outsideDir,
		stateDir,
		scratchCodex,
		untrustedRepo,
		nonGitSessionDir,
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}

	// Setup fake .git metadata on repos (including credentialed URL that must be sanitized)
	initFakeGit := func(dir, originURL, headRef, originHeadRef string) {
		t.Helper()
		gitDir := filepath.Join(dir, ".git")
		if err := os.MkdirAll(filepath.Join(gitDir, "refs", "remotes", "origin"), 0o755); err != nil {
			t.Fatalf("mkdir .git: %v", err)
		}
		cfg := fmt.Sprintf("[core]\n\trepositoryformatversion = 0\n[remote \"origin\"]\n\turl = %s\n", originURL)
		if err := os.WriteFile(filepath.Join(gitDir, "config"), []byte(cfg), 0o644); err != nil {
			t.Fatalf("write git config: %v", err)
		}
		if headRef != "" {
			if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/"+headRef+"\n"), 0o644); err != nil {
				t.Fatalf("write HEAD: %v", err)
			}
		}
		if originHeadRef != "" {
			if err := os.WriteFile(filepath.Join(gitDir, "refs", "remotes", "origin", "HEAD"), []byte("ref: refs/remotes/origin/"+originHeadRef+"\n"), 0o644); err != nil {
				t.Fatalf("write origin HEAD: %v", err)
			}
		}
	}

	initFakeGit(repoAgyOnly, "https://user:supersecret@github.com/example-org/vibe-planet.git", "feature/import", "main")
	initFakeGit(repoShared, "https://github.com/example-org/sample-app.git", "develop", "develop")
	initFakeGit(repoCodexOnly, "git@github.com:example-org/infra-ops.git", "master", "")
	initFakeGit(repoCodexSession, "https://github.com/example-org/session-repo.git", "main", "main")
	initFakeGit(outsideDir, "https://github.com/example-org/outside.git", "main", "main")
	initFakeGit(scratchCodex, "https://github.com/example-org/scratch.git", "main", "main")

	// 1. Antigravity projects (~/.gemini/config/projects/*.json + settings.json)
	agyProjDir := filepath.Join(home, ".gemini", "config", "projects")
	if err := os.MkdirAll(agyProjDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agyProjDir, "p1.json"), []byte(fmt.Sprintf(`{
  "id": "281805ef-624d-4fbc-b630-b31d57579fd9",
  "name": "Vibe Planet Custom",
  "projectResources": {
    "resources": [
      { "folderUri": "file://%s" }
    ]
  }
}`, filepath.ToSlash(repoAgyOnly))), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agyProjDir, "p2.json"), []byte(fmt.Sprintf(`{
  "id": "9815a6e9-465e-4b90-8227-204800d3bf03",
  "name": "Sample App",
  "projectResources": {
    "resources": [
      { "gitFolder": { "folderUri": "file://%s", "defaultBranch": "develop" } }
    ]
  }
}`, filepath.ToSlash(repoShared))), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agyProjDir, "default-cli-project.json"), []byte(`{
  "id": "default-cli-project",
  "name": "CLI Project",
  "projectResources": {}
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	agyCliDir := filepath.Join(home, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(agyCliDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agyCliDir, "settings.json"), []byte(fmt.Sprintf(`{
  "trustedWorkspaces": [%q, %q]
}`, home, stateDir)), 0o644); err != nil {
		t.Fatal(err)
	}

	// 2. Codex config.toml + .codex-global-state.json + sessions/*.jsonl
	codexDir := filepath.Join(home, ".codex")
	codexSessionsDir := filepath.Join(codexDir, "sessions", "2026", "12", "11")
	if err := os.MkdirAll(codexSessionsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	codexTOML := fmt.Sprintf(`model = "gpt-5"

[projects.%q]
trust_level = "trusted"

[projects.%q]
trust_level = "trusted"

[projects.%q]
trust_level = "trusted"

[projects.%q]
trust_level = "untrusted"

[projects.%q]
trust_level = "trusted"
`, home, repoShared, repoCodexOnly, untrustedRepo, outsideDir)
	if err := os.WriteFile(filepath.Join(codexDir, "config.toml"), []byte(codexTOML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codexSessionsDir, "rollout-1.jsonl"), []byte(fmt.Sprintf(
		`{"type":"session_meta","payload":{"id":"s1","cwd":%q,"git":{"branch":"main","repository_url":"https://github.com/example-org/session-repo.git"}}}`,
		repoCodexSession,
	)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codexSessionsDir, "rollout-2.jsonl"), []byte(fmt.Sprintf(
		`{"type":"session_meta","payload":{"id":"s2","cwd":%q}}`,
		scratchCodex,
	)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codexSessionsDir, "rollout-3.jsonl"), []byte(fmt.Sprintf(
		`{"type":"session_meta","payload":{"id":"s3","cwd":%q}}`,
		nonGitSessionDir,
	)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 3. Claude Code (~/.claude.json)
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(fmt.Sprintf(`{
  "projects": {
    %q: {"hasTrustDialogAccepted": true},
    %q: {"hasTrustDialogAccepted": true}
  }
}`, repoShared, home)), 0o644); err != nil {
		t.Fatal(err)
	}

	d := NewDaemon(stateDir, []string{workspaceRoot})
	got := d.discoverLocalProjectsFromHome(home, hub.DiscoverLocalProjectsParams{})

	byPath := make(map[string]hub.DiscoveredProject, len(got))
	for _, p := range got {
		byPath[p.RepoPath] = p
	}

	// Bare $HOME, protected stateDir, untrusted repo, scratch dir, and non-git session dir must NOT be included
	for _, forbidden := range []string{home, stateDir, untrustedRepo, scratchCodex, nonGitSessionDir} {
		if _, ok := byPath[canonicalDirPath(forbidden)]; ok {
			t.Errorf("unexpectedly discovered forbidden/skipped path: %s", forbidden)
		}
	}

	// Verify Antigravity-only project (with sanitized origin URL & origin/HEAD default branch)
	pAgy, ok := byPath[canonicalDirPath(repoAgyOnly)]
	if !ok {
		t.Fatalf("expected %s to be discovered; got %+v", repoAgyOnly, got)
	}
	if pAgy.Name != "Vibe Planet Custom" {
		t.Errorf("expected custom agy name, got %q", pAgy.Name)
	}
	if pAgy.RepoURL != "https://github.com/example-org/vibe-planet.git" {
		t.Errorf("expected sanitized repo URL without credentials, got %q", pAgy.RepoURL)
	}
	if pAgy.DefaultBranch != "main" {
		t.Errorf("expected origin/HEAD branch 'main', got %q", pAgy.DefaultBranch)
	}
	if !pAgy.InAllowedRoots || !pAgy.IsGitRepo {
		t.Errorf("expected in_allowed_roots=true and is_git_repo=true, got %+v", pAgy)
	}
	if !reflect.DeepEqual(pAgy.Sources, []string{"agy"}) || pAgy.DefaultProvider != "agy" {
		t.Errorf("unexpected sources/provider: %+v", pAgy)
	}

	// Verify merged project across AGY + Codex + Claude
	pShared, ok := byPath[canonicalDirPath(repoShared)]
	if !ok {
		t.Fatalf("expected %s to be discovered", repoShared)
	}
	if pShared.Name != "Sample App" {
		t.Errorf("expected explicit agy name 'Sample App', got %q", pShared.Name)
	}
	if !reflect.DeepEqual(pShared.Sources, []string{"agy", "codex", "claude"}) {
		t.Errorf("expected merged sources [agy codex claude], got %v", pShared.Sources)
	}
	if pShared.DefaultBranch != "develop" || pShared.DefaultProvider != "agy" {
		t.Errorf("unexpected shared project metadata: %+v", pShared)
	}

	// Verify Codex-only config.toml project (SCP SSH URL + HEAD branch 'master')
	pCodex, ok := byPath[canonicalDirPath(repoCodexOnly)]
	if !ok {
		t.Fatalf("expected %s to be discovered", repoCodexOnly)
	}
	if pCodex.RepoURL != "git@github.com:example-org/infra-ops.git" || pCodex.DefaultBranch != "master" {
		t.Errorf("unexpected codex project git info: %+v", pCodex)
	}
	if !reflect.DeepEqual(pCodex.Sources, []string{"codex"}) || pCodex.DefaultProvider != "codex" {
		t.Errorf("unexpected codex sources/provider: %+v", pCodex)
	}

	// Verify Codex session_meta Git repo
	if _, ok := byPath[canonicalDirPath(repoCodexSession)]; !ok {
		t.Errorf("expected codex session git repo %s to be discovered", repoCodexSession)
	}

	// Verify outside allowed_roots project is flagged InAllowedRoots=false
	pOutside, ok := byPath[canonicalDirPath(outsideDir)]
	if !ok {
		t.Fatalf("expected outside repo %s to be discovered for preview", outsideDir)
	}
	if pOutside.InAllowedRoots {
		t.Errorf("expected outside repo to have InAllowedRoots=false")
	}

	// Verify provider filter works
	codexOnly := d.discoverLocalProjectsFromHome(home, hub.DiscoverLocalProjectsParams{Provider: "codex"})
	for _, p := range codexOnly {
		if !reflect.DeepEqual(p.Sources, []string{"codex"}) {
			t.Errorf("provider=codex returned non-codex source: %+v", p)
		}
	}
}

func TestParseGitDefaultRemoteAndInspectGitRemote(t *testing.T) {
	// 1. Branch-configured remote takes precedence over origin
	cfgBranchRemote := []byte(`
[remote "origin"]
	url = https://github.com/fork/repo.git
[remote "upstream"]
	url = https://github.com/org/repo.git
[branch "main"]
	remote = upstream
	merge = refs/heads/main
`)
	remName, remURL := parseGitDefaultRemote(cfgBranchRemote, "main")
	if remName != "upstream" || remURL != "https://github.com/org/repo.git" {
		t.Fatalf("expected upstream remote for main branch, got name=%q url=%q", remName, remURL)
	}

	// 2. Falls back to origin when branch has no explicit remote
	remName, remURL = parseGitDefaultRemote(cfgBranchRemote, "develop")
	if remName != "origin" || remURL != "https://github.com/fork/repo.git" {
		t.Fatalf("expected origin fallback, got name=%q url=%q", remName, remURL)
	}

	// 3. Falls back to first remote when origin does not exist
	cfgCustomOnly := []byte(`
[remote "gitlab"]
	url = git@gitlab.com:team/app.git
`)
	remName, remURL = parseGitDefaultRemote(cfgCustomOnly, "main")
	if remName != "gitlab" || remURL != "git@gitlab.com:team/app.git" {
		t.Fatalf("expected gitlab fallback, got name=%q url=%q", remName, remURL)
	}

	// 4. InspectGitRemote validates allowed roots and strips credentials
	tmp := t.TempDir()
	repoDir := filepath.Join(tmp, "allowed", "my-repo")
	gitDir := filepath.Join(repoDir, ".git")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "config"), []byte("[remote \"origin\"]\n\turl = https://secret_token@github.com/acme/my-repo.git\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	d := &Daemon{allowedRoots: []string{filepath.Join(tmp, "allowed")}}
	res, err := d.InspectGitRemote(hub.GitRemoteParams{RepoPath: repoDir})
	if err != nil {
		t.Fatalf("InspectGitRemote failed: %v", err)
	}
	if !res.IsGitRepo || res.RemoteName != "origin" || res.RepoURL != "https://github.com/acme/my-repo.git" || res.DefaultBranch != "main" {
		t.Fatalf("unexpected InspectGitRemote result: %+v", res)
	}

	// Disallowed path outside allowed_roots must fail
	outsideDir := filepath.Join(tmp, "outside")
	_ = os.MkdirAll(outsideDir, 0o755)
	if _, err := d.InspectGitRemote(hub.GitRemoteParams{RepoPath: outsideDir}); err == nil {
		t.Fatalf("expected error for repo_path outside allowed_roots")
	}
}
