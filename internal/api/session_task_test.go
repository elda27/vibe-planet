package api

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/store"
)

func TestBuildTaskChatEffectivePrompt(t *testing.T) {
	t.Run("injects task context, completion criteria, task id, and done/follow-up guidance while preserving user prompt", func(t *testing.T) {
		task := store.Task{
			ID:             "task-1",
			Title:          "uv 脆弱性 CVE-2026-9999 対応",
			Status:         "in_review",
			Priority:       "high",
			Labels:         []string{"kind:vuln", "env:prod"},
			Description:    "Dockerfile の uv 0.5.0 を最新パッチへ更新する",
			AutomationNote: "定期スキャンで検出。本番影響あり。",
			DecisionBrief: store.TaskDecisionBrief{
				CompletionCriteria: []string{
					"Dockerfile の uv バージョンを最新パッチへ更新する",
					"docker build が成功することを確認する",
				},
			},
		}
		got := buildTaskChatEffectivePrompt(task, "修正案と影響範囲を整理してください")

		for _, want := range []string{
			"task-1",
			"uv 脆弱性 CVE-2026-9999 対応",
			"in_review",
			"high",
			"kind:vuln",
			"env:prod",
			"Dockerfile の uv 0.5.0 を最新パッチへ更新する",
			"定期スキャンで検出。本番影響あり。",
			"Dockerfile の uv バージョンを最新パッチへ更新する",
			"docker build が成功することを確認する",
			"完了条件",
			"completion_criteria",
			`"status": "done"`,
			"update_task",
			"create_task",
			"route:followup",
			"vp-workspace-actions",
			"修正案と影響範囲を整理してください",
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("expected effective prompt to contain %q, got:\n%s", want, got)
			}
		}
	})

	t.Run("returns raw prompt when task metadata is empty", func(t *testing.T) {
		got := buildTaskChatEffectivePrompt(store.Task{}, "こんにちは")
		if got != "こんにちは" {
			t.Fatalf("expected raw prompt %q, got %q", "こんにちは", got)
		}
	})
}

func TestBuildTaskAttemptEffectivePrompt(t *testing.T) {
	task := store.Task{
		ID:          "task-attempt-1",
		Title:       "依存パッケージを更新する",
		Description: "go.mod の脆弱な依存を最新パッチへ上げる",
		Status:      "in_progress",
		DecisionBrief: store.TaskDecisionBrief{
			CompletionCriteria: []string{"go.mod を更新して go test ./... が通る"},
		},
	}

	t.Run("appends task id, completion criteria, and done/follow-up guidance for AI providers", func(t *testing.T) {
		got := buildTaskAttemptEffectivePrompt(task, "claude", "Task: 依存パッケージを更新する\n\ngo.mod の脆弱な依存を最新パッチへ上げる")
		for _, want := range []string{
			"task-attempt-1",
			"go.mod を更新して go test ./... が通る",
			"完了条件",
			"completion_criteria",
			`"status": "done"`,
			"update_task",
			"create_task",
			"route:followup",
			"vp-workspace-actions",
			"go.mod の脆弱な依存を最新パッチへ上げる",
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("expected AI attempt prompt to contain %q, got:\n%s", want, got)
			}
		}
	})

	t.Run("keeps shell command unmodified for shell provider", func(t *testing.T) {
		rawCmd := "go test ./..."
		got := buildTaskAttemptEffectivePrompt(task, "shell", rawCmd)
		if got != rawCmd {
			t.Fatalf("expected shell command %q unchanged, got %q", rawCmd, got)
		}
	})
}

// @owasp OWASP-A01-01, OWASP-A01-20, ASVS-V08-03, ASVS-V08-13
func TestTaskSessionActionsUpdateOnlyBoundTaskAndAllowDone(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	srv.resources = fs

	fs.tasks["task-alice"] = store.Task{
		ID:          "task-alice",
		OwnerUserID: "user-alice",
		ProjectID:   "proj-alice",
		Title:       "Fix bug",
		Status:      "in_progress",
		Priority:    "high",
		Labels:      []string{"phase:applying"},
	}
	fs.tasks["task-other"] = store.Task{
		ID:          "task-other",
		OwnerUserID: "user-alice",
		ProjectID:   "proj-alice",
		Title:       "Unrelated task",
		Status:      "todo",
	}
	fs.tasks["task-bob"] = store.Task{
		ID:          "task-bob",
		OwnerUserID: "user-bob",
		ProjectID:   "proj-bob",
		Title:       "Bob private task",
		Status:      "todo",
	}

	sess := store.AgentSession{
		ID:          "sess-task-1",
		OwnerUserID: "user-alice",
		TaskID:      "task-alice",
	}

	actions := []WorkspaceAction{
		// 1. Disallowed action type must be rejected
		{
			Type: "upsert_schedule",
			Schedule: &store.KanbanScheduleTask{
				ID: "evil", Name: "evil", CronExpr: "* * * * *", Prompt: "pwn",
			},
		},
		// 2. create_task targeting a different project must be rejected
		{
			Type: "create_task",
			Task: &WorkspaceActionTask{ProjectID: "proj-other", Title: "Should not cross project"},
		},
		// 3. create_task targeting another user's project must be rejected
		{
			Type: "create_task",
			Task: &WorkspaceActionTask{ProjectID: "proj-bob", Title: "Should not cross tenant"},
		},
		// 4. create_task targeting a different parent_task_id must be rejected
		{
			Type: "create_task",
			Task: &WorkspaceActionTask{ProjectID: "proj-alice", ParentTaskID: "task-other", Title: "Wrong parent"},
		},
		// 5. Attempting to update a different task owned by same user must be rejected
		{
			Type:   "update_task",
			TaskID: "task-other",
			Task:   &WorkspaceActionTask{Status: "done"},
		},
		// 6. Attempting to update another user's task must be rejected
		{
			Type:   "update_task",
			TaskID: "task-bob",
			Task:   &WorkspaceActionTask{Status: "done"},
		},
		// 7. Updating bound task (task_id omitted -> defaults to sess.TaskID) with completion criteria & done succeeds
		{
			Type: "update_task",
			Task: &WorkspaceActionTask{
				Status:             "done",
				AddLabels:          []string{"outcome:fixed"},
				RemoveLabels:       []string{"phase:applying"},
				AutomationNote:     "修正とテストを完了しました",
				CompletionCriteria: []string{"バグ修正を適用する", "ユニットテストが全件パスする"},
				DecisionBrief: &store.TaskDecisionBrief{
					ChecksCompleted: []string{"バグ修正を適用する", "ユニットテストが全件パスする"},
				},
			},
		},
		// 8. Creating a follow-up task for remaining work in the same project succeeds (auto parent + route:followup)
		{
			Type: "create_task",
			Task: &WorkspaceActionTask{
				Title:              "残件: E2E リグレッション監視を追加する",
				Description:        "本タスクの完了条件外だった E2E 監視を別タスクで対応",
				Priority:           "medium",
				CompletionCriteria: []string{"Playwright E2E テストを追加して CI が通る"},
			},
		},
		// 9. Duplicate follow-up title in same project is deduplicated instead of creating a second card
		{
			Type: "create_task",
			Task: &WorkspaceActionTask{
				Title: "残件: E2E リグレッション監視を追加する",
			},
		},
	}

	results := srv.executeTaskSessionActions(context.Background(), "user-alice", sess, actions)
	if len(results) != 9 {
		t.Fatalf("expected 9 results, got %d: %+v", len(results), results)
	}
	for i := 0; i < 6; i++ {
		if results[i].Status != "rejected" {
			t.Fatalf("expected results[%d] rejected, got %+v", i, results[i])
		}
	}
	for i := 6; i < 9; i++ {
		if results[i].Status != "applied" {
			t.Fatalf("expected results[%d] applied, got %+v", i, results[i])
		}
	}

	updated := fs.tasks["task-alice"]
	if updated.Status != "done" {
		t.Fatalf("expected bound task status=done, got %q", updated.Status)
	}
	if updated.AutomationNote != "修正とテストを完了しました" {
		t.Fatalf("expected automation_note updated, got %q", updated.AutomationNote)
	}
	if len(updated.Labels) != 1 || updated.Labels[0] != "outcome:fixed" {
		t.Fatalf("expected labels=[outcome:fixed], got %+v", updated.Labels)
	}
	if len(updated.DecisionBrief.CompletionCriteria) != 2 {
		t.Fatalf("expected 2 completion_criteria persisted, got %+v", updated.DecisionBrief.CompletionCriteria)
	}
	if len(updated.DecisionBrief.ChecksCompleted) != 2 {
		t.Fatalf("expected 2 checks_completed persisted, got %+v", updated.DecisionBrief.ChecksCompleted)
	}

	var followups []store.Task
	for _, tk := range fs.tasks {
		if tk.OwnerUserID == "user-alice" && tk.ParentTaskID == "task-alice" {
			followups = append(followups, tk)
		}
	}
	if len(followups) != 1 {
		t.Fatalf("expected exactly 1 deduplicated follow-up task linked to task-alice, got %d: %+v", len(followups), followups)
	}
	fu := followups[0]
	if fu.ProjectID != "proj-alice" || fu.Status != "todo" {
		t.Fatalf("unexpected follow-up task project/status: %+v", fu)
	}
	hasRouteFollowup := false
	for _, l := range fu.Labels {
		if l == "route:followup" {
			hasRouteFollowup = true
			break
		}
	}
	if !hasRouteFollowup {
		t.Fatalf("expected follow-up task to include route:followup label, got %+v", fu.Labels)
	}
	if len(fu.DecisionBrief.CompletionCriteria) != 1 {
		t.Fatalf("expected follow-up task completion_criteria persisted, got %+v", fu.DecisionBrief.CompletionCriteria)
	}

	if fs.tasks["task-other"].Status != "todo" {
		t.Fatalf("unrelated task must remain untouched, got %q", fs.tasks["task-other"].Status)
	}
	if fs.tasks["task-bob"].Status != "todo" {
		t.Fatalf("cross-tenant task must remain untouched, got %q", fs.tasks["task-bob"].Status)
	}
}

// @owasp OWASP-A01-01, ASVS-V08-03
func TestHandleCreateSessionRejectsUnknownOrOtherUsersTaskID(t *testing.T) {
	srv := newTestServer(t)
	fake := newFakeTenantResourceStore()
	fake.tasks["task-bob"] = store.Task{
		ID:          "task-bob",
		OwnerUserID: "user-bob",
		Title:       "Bob private task",
	}
	srv.resources = fake

	alice := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "session",
	}

	cases := []struct {
		name   string
		taskID string
	}{
		{name: "other user's task", taskID: "task-bob"},
		{name: "nonexistent task", taskID: "task-missing"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"task_id":"` + tc.taskID + `","agent_id":"agent-alice","provider":"claude","prompt":"質問があります"}`
			req := httptest.NewRequest(http.MethodPost, "/api/v1/sessions", bytes.NewBufferString(body))
			req = req.WithContext(auth.WithPrincipal(req.Context(), alice))
			rec := httptest.NewRecorder()

			srv.handleCreateSessionAPI(rec, req)

			if rec.Code != http.StatusNotFound {
				t.Fatalf("expected 404 Not Found for %s, got %d (body=%s)", tc.name, rec.Code, rec.Body.String())
			}
		})
	}
}
