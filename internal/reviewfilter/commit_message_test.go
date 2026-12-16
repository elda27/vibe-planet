package reviewfilter

import (
	"strings"
	"testing"
)

func TestGenerateCommitMessageFromDiff(t *testing.T) {
	cases := []struct {
		name         string
		files        []CommitDiffFile
		lang         string
		wantPrefix   string
		wantContains string
	}{
		{
			name: "new go file with added func",
			files: []CommitDiffFile{
				{
					Path:      "internal/agent/commit_message.go",
					Status:    "untracked",
					IsNew:     true,
					Additions: 40,
					Patch:     "+package agent\n+func GenerateCommitMessage(ctx context.Context) string {\n+return \"\"\n+}\n",
				},
			},
			lang:         "en",
			wantPrefix:   "feat(agent):",
			wantContains: "commit_message.go",
		},
		{
			name: "modified go file with fix signal",
			files: []CommitDiffFile{
				{
					Path:      "internal/api/review_handlers.go",
					Status:    "modified",
					Additions: 4,
					Deletions: 2,
					Patch:     "@@ -100,4 +100,6 @@ func handleAgentGitApply(w http.ResponseWriter, r *http.Request) {\n+// guard against nil pointer fallback\n+if req == nil { return }\n",
				},
			},
			lang:         "en",
			wantPrefix:   "fix(api):",
			wantContains: "handleAgentGitApply",
		},
		{
			name: "docs only change",
			files: []CommitDiffFile{
				{
					Path:      "docs/security/README.md",
					Status:    "modified",
					Additions: 3,
					Deletions: 1,
				},
			},
			lang:         "en",
			wantPrefix:   "docs(docs):",
			wantContains: "README.md",
		},
		{
			name: "tests only change",
			files: []CommitDiffFile{
				{
					Path:      "internal/api/review_handlers_test.go",
					Status:    "modified",
					Additions: 25,
					Deletions: 0,
				},
			},
			lang:         "en",
			wantPrefix:   "test(api):",
			wantContains: "review_handlers_test.go",
		},
		{
			name: "japanese mode multi file",
			files: []CommitDiffFile{
				{Path: "internal/api/review_handlers.go", Status: "modified", Additions: 12, Deletions: 2},
				{Path: "internal/agent/review_git.go", Status: "modified", Additions: 10, Deletions: 2},
			},
			lang:         "ja",
			wantPrefix:   "feat:",
			wantContains: "review_git",
		},
		{
			name: "deleted file",
			files: []CommitDiffFile{
				{Path: "web/src/components/LegacyModal.tsx", Status: "deleted", Deletions: 50},
			},
			lang:         "en",
			wantPrefix:   "chore(web):",
			wantContains: "remove LegacyModal.tsx",
		},
		{
			name: "renamed file",
			files: []CommitDiffFile{
				{Path: "internal/agent/git_ops.go", OldPath: "internal/agent/old_git.go", Status: "renamed"},
			},
			lang:         "en",
			wantPrefix:   "refactor(agent):",
			wantContains: "rename old_git.go to git_ops.go",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := GenerateCommitMessageFromDiff(tc.files, tc.lang)
			if strings.Contains(strings.ToLower(got), "apply reviewed changes") {
				t.Fatalf("generated message must not use static boilerplate, got %q", got)
			}
			if !strings.HasPrefix(got, tc.wantPrefix) {
				t.Errorf("got %q, want prefix %q", got, tc.wantPrefix)
			}
			if !strings.Contains(got, tc.wantContains) {
				t.Errorf("got %q, want substring %q", got, tc.wantContains)
			}
			if len([]rune(got)) > 72 {
				t.Errorf("expected <= 72 runes, got %d (%q)", len([]rune(got)), got)
			}
		})
	}
}

func TestCleanGeneratedCommitMessage(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "clean conventional commit",
			raw:  "feat(review): generate commit messages from staged diff",
			want: "feat(review): generate commit messages from staged diff",
		},
		{
			name: "markdown fence and preamble",
			raw:  "Here is the commit message:\n```\nfix(agent): avoid empty commit subjects.\n```\n",
			want: "fix(agent): avoid empty commit subjects",
		},
		{
			name: "quoted and prefixed",
			raw:  `Commit message: "refactor(api): extract commit message generator"`,
			want: "refactor(api): extract commit message generator",
		},
		{
			name: "ansi escape stripped",
			raw:  "\x1b[32mfeat(web): add generate button to workspace commit form\x1b[0m\n",
			want: "feat(web): add generate button to workspace commit form",
		},
		{
			name: "rejects error output",
			raw:  "Error: authentication required. Please login first.",
			want: "",
		},
		{
			name: "rejects refusal",
			raw:  "I cannot generate a commit message because no diff was provided.",
			want: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := CleanGeneratedCommitMessage(tc.raw)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
