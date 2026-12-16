package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elda27/vibe-planet/internal/hub"
)

func TestGitApplyGeneratesCommitMessageViaAIAndCommits(t *testing.T) {
	repoDir, d := initTestGitRepo(t)
	ctx := context.Background()

	var capturedProvider, capturedPrompt string
	d.commitMessageAIFn = func(_ context.Context, provider, _ string, prompt string) (string, error) {
		capturedProvider = provider
		capturedPrompt = prompt
		return "```text\nfeat(main): print greeting with version info\n```", nil
	}

	if err := os.WriteFile(filepath.Join(repoDir, "main.go"), []byte("package main\n\nfunc main() {\n\tprintln(\"hello v2\")\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := d.GitApply(ctx, hub.GitApplyParams{
		WorktreePath:          repoDir,
		Paths:                 []string{"main.go"},
		AutoCommit:            true,
		GenerateCommitMessage: true,
		PreferredProvider:     "codex",
		CommitMessageLanguage: "en",
		ContextHint:           "Add version info to greeting",
	})
	if err != nil {
		t.Fatalf("GitApply: %v", err)
	}
	if !res.Committed || res.CommitHash == "" {
		t.Fatalf("expected committed result, got %+v", res)
	}
	if res.CommitMessage != "feat(main): print greeting with version info" {
		t.Fatalf("unexpected commit message: %q", res.CommitMessage)
	}
	if capturedProvider != "codex" {
		t.Fatalf("expected preferred provider codex, got %q", capturedProvider)
	}
	if !strings.Contains(capturedPrompt, "main.go") || !strings.Contains(capturedPrompt, "Add version info to greeting") {
		t.Fatalf("expected diff and context hint in AI prompt, got:\n%s", capturedPrompt)
	}

	logSubject, err := runGit(ctx, repoDir, "log", "-1", "--pretty=%s")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(logSubject) != "feat(main): print greeting with version info" {
		t.Fatalf("git HEAD commit message mismatch: %q", logSubject)
	}
}

func TestGitApplyFallsBackToDiffHeuristicWhenAIFails(t *testing.T) {
	repoDir, d := initTestGitRepo(t)
	ctx := context.Background()

	d.commitMessageAIFn = func(_ context.Context, _, _, _ string) (string, error) {
		return "", errors.New("provider unavailable")
	}

	if err := os.WriteFile(filepath.Join(repoDir, "helper.go"), []byte("package main\n\nfunc FormatGreeting(name string) string {\n\treturn \"hi \" + name\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := d.GitApply(ctx, hub.GitApplyParams{
		WorktreePath:          repoDir,
		Paths:                 []string{"helper.go"},
		AutoCommit:            true,
		GenerateCommitMessage: true,
		CommitMessageLanguage: "en",
	})
	if err != nil {
		t.Fatalf("GitApply: %v", err)
	}
	if !res.Committed {
		t.Fatalf("expected committed result, got %+v", res)
	}
	if strings.Contains(strings.ToLower(res.CommitMessage), "apply reviewed changes") {
		t.Fatalf("fallback commit message must not be static boilerplate, got %q", res.CommitMessage)
	}
	if !strings.Contains(res.CommitMessage, "helper.go") {
		t.Fatalf("expected diff-based fallback referencing helper.go, got %q", res.CommitMessage)
	}
}

func TestGitApplyWithEmptyCommitMessageUsesDiffHeuristic(t *testing.T) {
	repoDir, d := initTestGitRepo(t)
	ctx := context.Background()

	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("# Demo\n\nUpdated docs.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := d.GitApply(ctx, hub.GitApplyParams{
		WorktreePath: repoDir,
		Paths:        []string{"README.md"},
		AutoCommit:   true,
	})
	if err != nil {
		t.Fatalf("GitApply: %v", err)
	}
	if !strings.HasPrefix(res.CommitMessage, "docs:") || !strings.Contains(res.CommitMessage, "README.md") {
		t.Fatalf("expected diff-based docs commit message, got %q", res.CommitMessage)
	}
}

func TestGitGenerateCommitMessageRPC(t *testing.T) {
	repoDir, d := initTestGitRepo(t)
	ctx := context.Background()

	d.commitMessageAIFn = func(_ context.Context, provider, _ string, _ string) (string, error) {
		return "docs: document demo setup in README", nil
	}

	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("# Demo\n\n## Setup\nRun go test.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := d.GitGenerateCommitMessage(ctx, hub.GitGenerateCommitMessageParams{
		WorktreePath:      repoDir,
		PreferredProvider: "claude",
	})
	if err != nil {
		t.Fatalf("GitGenerateCommitMessage: %v", err)
	}
	if res.Source != "ai" || res.Provider != "claude" || res.Message != "docs: document demo setup in README" {
		t.Fatalf("unexpected generate result: %+v", res)
	}
}
