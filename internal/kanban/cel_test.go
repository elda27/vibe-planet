package kanban

import (
	"testing"
)

func TestEvalCEL(t *testing.T) {
	bugFrontend := IssueContext{
		Title:             "Fix login button alignment",
		Description:       "Button overflows on mobile viewport",
		Status:            "todo",
		Priority:          "high",
		Labels:            []string{"bug", "area:frontend", "ui"},
		Provider:          "agy",
		GitHubRepo:        "acme/web",
		GitHubIssueNumber: 101,
		GitHubIssueState:  "open",
		ParentIssueNumber: 42,
		ParentIssueTitle:  "Epic: Auth Redesign",
	}

	wontfixBackend := IssueContext{
		Title:             "Legacy RPC cleanup",
		Description:       "Remove old v1 handler",
		Status:            "backlog",
		Priority:          "low",
		Labels:            []string{"area:backend", "wontfix"},
		Provider:          "claude",
		GitHubRepo:        "acme/api",
		GitHubIssueNumber: 102,
		GitHubIssueState:  "closed",
	}

	cases := []struct {
		name    string
		expr    string
		ctx     IssueContext
		want    bool
		wantErr bool
	}{
		{"empty expression matches all", "", bugFrontend, true, false},
		{"in labels match", `"bug" in labels`, bugFrontend, true, false},
		{"in labels miss", `"bug" in labels`, wontfixBackend, false, false},
		{"single-quoted string in tags alias", `'area:backend' in tags`, wontfixBackend, true, false},
		{"negated in labels", `"bug" in labels && !("wontfix" in labels)`, bugFrontend, true, false},
		{"logical OR", `"bug" in labels || "area:backend" in labels`, wontfixBackend, true, false},
		{"labels.exists startsWith", `labels.exists(l, l.startsWith("area:"))`, bugFrontend, true, false},
		{"labels.exists endsWith", `labels.exists(l, l.endsWith("frontend"))`, bugFrontend, true, false},
		{"labels.exists miss", `labels.exists(l, l.startsWith("team:"))`, bugFrontend, false, false},
		{"labels.all exclude", `labels.all(l, l != "wontfix")`, bugFrontend, true, false},
		{"labels.all fail", `labels.all(l, l != "wontfix")`, wontfixBackend, false, false},
		{"size function", `size(labels) >= 3`, bugFrontend, true, false},
		{"size function false", `size(labels) > 3`, bugFrontend, false, false},
		{"priority and status", `priority == "high" && status != "done"`, bugFrontend, true, false},
		{"github state and repo", `state == "open" && repo == "acme/web"`, bugFrontend, true, false},
		{"parent issue number", `parent_issue == 42 && has_parent`, bugFrontend, true, false},
		{"no parent", `!has_parent && parent_issue == 0`, wontfixBackend, true, false},
		{"has(parent_issue) true", `has(parent_issue)`, bugFrontend, true, false},
		{"has(parent_issue) false", `has(parent_issue)`, wontfixBackend, false, false},
		{"title contains", `title.contains("login")`, bugFrontend, true, false},
		{"is_github true", `is_github && issue_number > 100`, bugFrontend, true, false},
		{"list literal membership", `priority in ["high", "urgent"]`, bugFrontend, true, false},
		{"list literal membership false", `priority in ["high", "urgent"]`, wontfixBackend, false, false},
		{"parentheses precedence", `("bug" in labels || "docs" in labels) && state == "open"`, bugFrontend, true, false},
		{"invalid syntax", `"bug" in`, bugFrontend, false, true},
		{"unterminated string", `"bug in labels`, bugFrontend, false, true},
		{"non-boolean result", `size(labels)`, bugFrontend, false, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := EvalCEL(tc.expr, tc.ctx)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for expr %q, got nil (val=%v)", tc.expr, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for expr %q: %v", tc.expr, err)
			}
			if got != tc.want {
				t.Fatalf("EvalCEL(%q) = %v, want %v", tc.expr, got, tc.want)
			}
		})
	}
}

func TestGenerateCEL(t *testing.T) {
	available := []string{"bug", "enhancement", "area:frontend", "area:backend", "wontfix", "security"}

	t.Run("structured include and exclude labels", func(t *testing.T) {
		res := GenerateCEL(CELGenerateRequest{
			IncludeLabels: []string{"bug", "area:frontend"},
			ExcludeLabels: []string{"wontfix"},
			MatchMode:     "all",
			OnlyOpen:      true,
		})
		if err := ValidateCEL(res.CEL); err != nil {
			t.Fatalf("generated CEL %q is invalid: %v", res.CEL, err)
		}
		matched, err := EvalCEL(res.CEL, IssueContext{
			Labels:           []string{"bug", "area:frontend"},
			GitHubIssueState: "open",
		})
		if err != nil || !matched {
			t.Fatalf("expected generated CEL %q to match open bug+frontend, matched=%v err=%v", res.CEL, matched, err)
		}
		excluded, err := EvalCEL(res.CEL, IssueContext{
			Labels:           []string{"bug", "area:frontend", "wontfix"},
			GitHubIssueState: "open",
		})
		if err != nil || excluded {
			t.Fatalf("expected generated CEL %q to exclude wontfix, excluded=%v err=%v", res.CEL, excluded, err)
		}
	})

	t.Run("natural language Japanese with include and exclude", func(t *testing.T) {
		res := GenerateCEL(CELGenerateRequest{
			Prompt:          "bug と area:frontend を含み wontfix を除外",
			AvailableLabels: available,
		})
		if err := ValidateCEL(res.CEL); err != nil {
			t.Fatalf("generated CEL %q invalid: %v", res.CEL, err)
		}
		ok, err := EvalCEL(res.CEL, IssueContext{Labels: []string{"bug", "area:frontend"}})
		if err != nil || !ok {
			t.Fatalf("expected %q to match bug+area:frontend", res.CEL)
		}
		bad, _ := EvalCEL(res.CEL, IssueContext{Labels: []string{"bug", "area:frontend", "wontfix"}})
		if bad {
			t.Fatalf("expected %q to reject wontfix", res.CEL)
		}
	})

	t.Run("natural language OR and prefix", func(t *testing.T) {
		res := GenerateCEL(CELGenerateRequest{
			Prompt:          "area: で始まるタグで open な issue",
			AvailableLabels: available,
		})
		if err := ValidateCEL(res.CEL); err != nil {
			t.Fatalf("generated CEL %q invalid: %v", res.CEL, err)
		}
		ok, err := EvalCEL(res.CEL, IssueContext{Labels: []string{"area:backend"}, GitHubIssueState: "open"})
		if err != nil || !ok {
			t.Fatalf("expected %q to match open area:backend", res.CEL)
		}
		closed, _ := EvalCEL(res.CEL, IssueContext{Labels: []string{"area:backend"}, GitHubIssueState: "closed"})
		if closed {
			t.Fatalf("expected %q to reject closed issue", res.CEL)
		}
	})

	t.Run("natural language parent issue number", func(t *testing.T) {
		res := GenerateCEL(CELGenerateRequest{
			Prompt:          "親Issue #42 の子タスク",
			AvailableLabels: available,
		})
		if err := ValidateCEL(res.CEL); err != nil {
			t.Fatalf("generated CEL %q invalid: %v", res.CEL, err)
		}
		ok, _ := EvalCEL(res.CEL, IssueContext{ParentIssueNumber: 42})
		if !ok {
			t.Fatalf("expected %q to match parent_issue == 42", res.CEL)
		}
	})
}

func TestParseParentIssueFromBodyAndTaskLists(t *testing.T) {
	issues := []GitHubIssue{
		{
			Number: 42,
			Title:  "Epic: Authentication",
			Body:   "Tasks:\n- [ ] #101\n- [x] #102",
			State:  "open",
		},
		{
			Number: 101,
			Title:  "Implement OIDC",
			Body:   "Details here",
			State:  "open",
		},
		{
			Number: 102,
			Title:  "Implement Passkeys",
			Body:   "Parent: #42\nDone",
			State:  "closed",
		},
		{
			Number: 103,
			Title:  "Sub-issue via API field",
			Body:   "No explicit parent text",
			State:  "open",
			ParentIssueURL: "https://api.github.com/repos/acme/web/issues/42",
		},
	}

	resolved := ResolveGitHubIssueParents(issues)
	for _, num := range []int{101, 102, 103} {
		p, ok := resolved[num]
		if !ok {
			t.Fatalf("expected parent resolved for issue #%d", num)
		}
		if p.Number != 42 || p.Title != "Epic: Authentication" {
			t.Fatalf("issue #%d parent = %+v, want #42 Epic: Authentication", num, p)
		}
	}
	if _, ok := resolved[42]; ok {
		t.Fatalf("parent issue #42 should not have itself as parent")
	}
}
