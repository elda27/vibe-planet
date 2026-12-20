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

	t.Run("natural language agent automation states", func(t *testing.T) {
		resAttn := GenerateCEL(CELGenerateRequest{
			Prompt: "未処理で要対応のタスク",
		})
		if err := ValidateCEL(resAttn.CEL); err != nil {
			t.Fatalf("generated CEL %q invalid: %v", resAttn.CEL, err)
		}
		ok, _ := EvalCEL(resAttn.CEL, IssueContext{Status: "needs_attention", AgentStatus: "failed"})
		if !ok {
			t.Fatalf("expected %q to match needs_attention failed task", resAttn.CEL)
		}
		no, _ := EvalCEL(resAttn.CEL, IssueContext{Status: "done", AgentStatus: "completed"})
		if no {
			t.Fatalf("expected %q not to match done task", resAttn.CEL)
		}

		resPerm := GenerateCEL(CELGenerateRequest{
			Prompt: "承認待ちのエージェントタスク",
		})
		if err := ValidateCEL(resPerm.CEL); err != nil {
			t.Fatalf("generated CEL %q invalid: %v", resPerm.CEL, err)
		}
		okPerm, _ := EvalCEL(resPerm.CEL, IssueContext{Status: "needs_attention", AgentStatus: "waiting_permission"})
		if !okPerm {
			t.Fatalf("expected %q to match waiting_permission task", resPerm.CEL)
		}
	})
}

func TestEvalCELAgentAutomationFields(t *testing.T) {
	runningTask := IssueContext{
		Title:           "Deploy staging cluster",
		Status:          "in_progress",
		AgentStatus:     "running",
		AgentID:         "agent-ops-1",
		ActiveSessionID: "sess-1",
		AutomationNote:  "Running terraform plan",
	}
	failedTask := IssueContext{
		Title:           "Rotate ingress TLS cert",
		Status:          "needs_attention",
		AgentStatus:     "failed",
		AgentID:         "agent-ops-1",
		ActiveSessionID: "sess-2",
		AutomationNote:  "terraform apply failed: quota exceeded",
	}
	waitingApproval := IssueContext{
		Title:           "Apply DB migration",
		Status:          "plan_review",
		AgentStatus:     "waiting_permission",
		ActiveSessionID: "sess-3",
		AutomationNote:  "Approval needed for kubectl apply",
	}
	resolvedFailed := IssueContext{
		Title:           "Old failed task fixed manually",
		Status:          "done",
		AgentStatus:     "failed",
		ActiveSessionID: "sess-4",
	}
	inProgressFailed := IssueContext{
		Title:           "Failed before status sync",
		Status:          "in_progress",
		AgentStatus:     "failed",
		ActiveSessionID: "sess-5",
	}

	cases := []struct {
		name string
		expr string
		ctx  IssueContext
		want bool
	}{
		{"agent_status running", `agent_status == "running" && has_session`, runningTask, true},
		{"session_status alias", `session_status == "waiting_permission"`, waitingApproval, true},
		{"running task does not need attention", `status == "in_progress" && !needs_attention`, runningTask, true},
		{"failed needs_attention task", `needs_attention && agent_status == "failed"`, failedTask, true},
		{"is_unhandled alias", `is_unhandled && automation_note.contains("quota")`, failedTask, true},
		{"waiting_permission is routed to human review rather than abnormal needs_attention", `!needs_attention && waiting_human && needs_review`, waitingApproval, true},
		{"failed task is abnormal needs_attention not waiting_human", `needs_attention && !waiting_human`, failedTask, true},
		{"terminal done task does not need attention even with failed history", `needs_attention`, resolvedFailed, false},
		{"in_progress task with failed agent_status needs attention", `needs_attention`, inProgressFailed, true},
		{"in_progress healthy column excludes failed task", `status == "in_progress" && !needs_attention`, inProgressFailed, false},
		{"agent_id match", `agent_id == "agent-ops-1" && has_active_session`, runningTask, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := EvalCEL(tc.expr, tc.ctx)
			if err != nil {
				t.Fatalf("EvalCEL(%q) unexpected error: %v", tc.expr, err)
			}
			if got != tc.want {
				t.Fatalf("EvalCEL(%q) = %v, want %v", tc.expr, got, tc.want)
			}
		})
	}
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

func TestEvalProjectCEL(t *testing.T) {
	acmeWeb := ProjectContext{
		ID:              "proj-acme-web",
		Name:            "acme-web",
		Description:     "Acme storefront web app",
		RepoPath:        "/workspace/acme/web",
		RepoURL:         "https://github.com/acme/web.git",
		DefaultBranch:   "main",
		DefaultProvider: "agy",
		AgentID:         "agent-1",
		AgentName:       "devbox-1",
		ImportSource:    "antigravity",
	}

	acmeAPI := ProjectContext{
		ID:              "proj-acme-api",
		Name:            "acme-api",
		Description:     "Acme backend API",
		RepoPath:        "/workspace/acme/api",
		RepoURL:         "git@github.com:acme/api.git",
		DefaultBranch:   "develop",
		DefaultProvider: "claude",
		AgentID:         "agent-1",
		AgentName:       "devbox-1",
		ImportSource:    "manual",
	}

	legacyOps := ProjectContext{
		ID:              "proj-legacy-ops",
		Name:            "legacy-ops",
		Description:     "Internal ops scripts",
		RepoPath:        "/workspace/internal/ops",
		RepoURL:         "",
		DefaultBranch:   "master",
		DefaultProvider: "shell",
		AgentID:         "agent-2",
		AgentName:       "ops-box",
	}

	oversized := `name == "` + string(make([]byte, MaxCELExprLength+10)) + `"`

	cases := []struct {
		name    string
		expr    string
		ctx     ProjectContext
		want    bool
		wantErr bool
	}{
		{"empty matches all", "", acmeWeb, true, false},
		{"name startsWith match", `name.startsWith("acme-")`, acmeWeb, true, false},
		{"name startsWith miss", `name.startsWith("acme-")`, legacyOps, false, false},
		{"project.name field access", `project.name.startsWith("acme-")`, acmeAPI, true, false},
		{"name in list", `name in ["acme-web", "acme-api"]`, acmeAPI, true, false},
		{"name in list miss", `name in ["acme-web", "acme-api"]`, legacyOps, false, false},
		{"repo_path startsWith", `repo_path.startsWith("/workspace/acme")`, acmeWeb, true, false},
		{"project.repo_path startsWith", `project.repo_path.startsWith("/workspace/acme")`, legacyOps, false, false},
		{"normalized github repo prefix", `repo.startsWith("acme/")`, acmeAPI, true, false},
		{"project.repo equality", `project.repo == "acme/web"`, acmeWeb, true, false},
		{"repo_url contains", `repo_url.contains("github.com/acme/")`, acmeWeb, true, false},
		{"default_provider match", `default_provider == "claude" || provider == "agy"`, acmeWeb, true, false},
		{"default_branch match", `default_branch == "develop"`, acmeAPI, true, false},
		{"agent_name match", `agent_name == "devbox-1" && agent_id == "agent-1"`, acmeWeb, true, false},
		{"has_repo_url true", `has_repo_url && has(project.repo_url)`, acmeWeb, true, false},
		{"has_repo_url false", `has_repo_url`, legacyOps, false, false},
		{"exclude legacy", `!name.contains("legacy") && repo.startsWith("acme/")`, acmeWeb, true, false},
		{"import_source match", `import_source == "antigravity"`, acmeWeb, true, false},
		{"invalid syntax", `name ==`, acmeWeb, false, true},
		{"unknown identifier", `unknown_field == "x"`, acmeWeb, false, true},
		{"unknown nested field", `project.nonexistent == "x"`, acmeWeb, false, true},
		{"non-boolean result", `name`, acmeWeb, false, true},
		{"oversized expression rejected", oversized, acmeWeb, false, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := EvalProjectCEL(tc.expr, tc.ctx)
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
				t.Fatalf("EvalProjectCEL(%q) = %v, want %v", tc.expr, got, tc.want)
			}
		})
	}
}

func TestGenerateProjectCEL(t *testing.T) {
	available := []string{"acme-web", "acme-api", "legacy-ops"}

	t.Run("structured include and exclude projects", func(t *testing.T) {
		res := GenerateProjectCEL(ProjectCELGenerateRequest{
			IncludeProjects: []string{"acme-web", "acme-api"},
			ExcludeProjects: []string{"legacy-ops"},
		})
		if err := ValidateProjectCEL(res.CEL); err != nil {
			t.Fatalf("generated Project CEL %q is invalid: %v", res.CEL, err)
		}
		okWeb, err := EvalProjectCEL(res.CEL, ProjectContext{Name: "acme-web"})
		if err != nil || !okWeb {
			t.Fatalf("expected %q to match acme-web, got %v err=%v", res.CEL, okWeb, err)
		}
		okOps, err := EvalProjectCEL(res.CEL, ProjectContext{Name: "legacy-ops"})
		if err != nil || okOps {
			t.Fatalf("expected %q to reject legacy-ops, got %v err=%v", res.CEL, okOps, err)
		}
	})

	t.Run("natural language name prefix", func(t *testing.T) {
		res := GenerateProjectCEL(ProjectCELGenerateRequest{
			Prompt:            "acme- で始まるプロジェクト",
			AvailableProjects: available,
		})
		if err := ValidateProjectCEL(res.CEL); err != nil {
			t.Fatalf("generated Project CEL %q is invalid: %v", res.CEL, err)
		}
		okWeb, _ := EvalProjectCEL(res.CEL, ProjectContext{Name: "acme-web"})
		okOps, _ := EvalProjectCEL(res.CEL, ProjectContext{Name: "legacy-ops"})
		if !okWeb || okOps {
			t.Fatalf("expected %q to match acme-web and reject legacy-ops", res.CEL)
		}
	})

	t.Run("natural language repo org and exclusion", func(t *testing.T) {
		res := GenerateProjectCEL(ProjectCELGenerateRequest{
			Prompt:            "acme/ のリポジトリで legacy-ops を除外",
			AvailableProjects: available,
		})
		if err := ValidateProjectCEL(res.CEL); err != nil {
			t.Fatalf("generated Project CEL %q is invalid: %v", res.CEL, err)
		}
		okWeb, _ := EvalProjectCEL(res.CEL, ProjectContext{Name: "acme-web", RepoURL: "https://github.com/acme/web"})
		okLegacy, _ := EvalProjectCEL(res.CEL, ProjectContext{Name: "legacy-ops", RepoURL: "https://github.com/acme/legacy"})
		if !okWeb || okLegacy {
			t.Fatalf("expected %q to match acme-web and exclude legacy-ops", res.CEL)
		}
	})
}
