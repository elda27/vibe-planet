package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/store"
)

type fakeHookRunStore struct {
	mu   sync.Mutex
	runs []store.KanbanHookRun
	seq  int
}

func (f *fakeHookRunStore) CreateKanbanHookRun(_ context.Context, userID string, run store.KanbanHookRun) (store.KanbanHookRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seq++
	if run.ID == "" {
		run.ID = "run-" + itoa(f.seq)
	}
	run.OwnerUserID = userID
	if run.CreatedAt.IsZero() {
		run.CreatedAt = time.Now().UTC()
	}
	f.runs = append(f.runs, run)
	return run, nil
}

func (f *fakeHookRunStore) UpdateKanbanHookRun(_ context.Context, userID string, run store.KanbanHookRun) (store.KanbanHookRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.runs {
		if f.runs[i].ID == run.ID && f.runs[i].OwnerUserID == userID {
			run.OwnerUserID = userID
			if run.CreatedAt.IsZero() {
				run.CreatedAt = f.runs[i].CreatedAt
			}
			f.runs[i] = run
			return run, nil
		}
	}
	return store.KanbanHookRun{}, store.ErrNotFound
}

func (f *fakeHookRunStore) FinishKanbanHookRunsBySession(_ context.Context, userID, sessionID, status, summary, errMsg string) ([]store.KanbanHookRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now().UTC()
	var updated []store.KanbanHookRun
	for i := range f.runs {
		if f.runs[i].OwnerUserID == userID && f.runs[i].SessionID == sessionID && f.runs[i].Status == "running" {
			f.runs[i].Status = status
			if summary != "" {
				f.runs[i].Summary = summary
			}
			f.runs[i].ErrorMessage = errMsg
			f.runs[i].FinishedAt = &now
			updated = append(updated, f.runs[i])
		}
	}
	return updated, nil
}

func (f *fakeHookRunStore) ListTaskHookRuns(_ context.Context, userID, taskID string, limit int) ([]store.KanbanHookRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]store.KanbanHookRun, 0)
	for i := len(f.runs) - 1; i >= 0; i-- {
		r := f.runs[i]
		if r.OwnerUserID == userID && r.TaskID == taskID {
			out = append(out, r)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (f *fakeHookRunStore) HasRecentHookRun(_ context.Context, userID, taskID, workspaceID, columnID, hookID string, within time.Duration) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cutoff := time.Now().UTC().Add(-within)
	for _, r := range f.runs {
		if r.OwnerUserID == userID && r.TaskID == taskID && r.WorkspaceID == workspaceID &&
			r.ColumnID == columnID && r.HookID == hookID && r.Status != "skipped" && r.CreatedAt.After(cutoff) {
			return true, nil
		}
	}
	return false, nil
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

type recordedHookLaunch struct {
	UserID string
	TaskID string
	Hook   store.KanbanColumnHook
	Prompt string
}

// @owasp OWASP-A01-02, OWASP-A05-04, ASVS-V02-03, ASVS-V02-05, ASVS-V08-05
func TestKanbanColumnHookValidationAndTenantIsolation(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	hrs := &fakeHookRunStore{}
	srv.resources = fs
	srv.hookRuns = hrs
	authed := srv.authedMux()

	doReq := func(p auth.Principal, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req = req.WithContext(auth.WithPrincipal(req.Context(), p))
		rec := httptest.NewRecorder()
		authed.ServeHTTP(rec, req)
		return rec
	}

	// 1. Reject cross-tenant agent_id in column hook
	recCrossAgent := doReq(alicePrincipal(), http.MethodPost, "/api/v1/kanban/workspaces", `{
		"name": "Cross Tenant Hook Agent",
		"project_ids": ["proj-alice"],
		"columns": [{
			"id": "in_review",
			"label": "Review",
			"cel": "status == \"in_review\"",
			"hooks": [{
				"id": "h1",
				"name": "Steal Bob Agent",
				"enabled": true,
				"action": "launch_review",
				"agent_id": "agent-bob",
				"provider": "codex"
			}]
		}]
	}`)
	if recCrossAgent.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for cross-tenant hook agent_id, got %d body=%s", recCrossAgent.Code, recCrossAgent.Body.String())
	}

	// 2. Reject invalid hook action
	recBadAction := doReq(alicePrincipal(), http.MethodPost, "/api/v1/kanban/workspaces", `{
		"name": "Bad Hook Action",
		"project_ids": ["proj-alice"],
		"columns": [{
			"id": "in_review",
			"label": "Review",
			"cel": "status == \"in_review\"",
			"hooks": [{
				"id": "h1",
				"name": "Arbitrary Exec",
				"enabled": true,
				"action": "rm_rf_host"
			}]
		}]
	}`)
	if recBadAction.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid hook action, got %d body=%s", recBadAction.Code, recBadAction.Body.String())
	}

	// 3. Reject invalid set_status in update_task hook
	recBadStatus := doReq(alicePrincipal(), http.MethodPost, "/api/v1/kanban/workspaces", `{
		"name": "Bad Hook Status",
		"project_ids": ["proj-alice"],
		"columns": [{
			"id": "todo",
			"label": "Todo",
			"cel": "status == \"todo\"",
			"hooks": [{
				"id": "h1",
				"name": "Bad Status",
				"enabled": true,
				"action": "update_task",
				"set_status": "../bad status"
			}]
		}]
	}`)
	if recBadStatus.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid hook set_status, got %d body=%s", recBadStatus.Code, recBadStatus.Body.String())
	}

	// 4. Reject overly long prompt (>4000 chars)
	longPrompt := strings.Repeat("a", 4001)
	recLongPrompt := doReq(alicePrincipal(), http.MethodPost, "/api/v1/kanban/workspaces", `{
		"name": "Long Prompt",
		"project_ids": ["proj-alice"],
		"columns": [{
			"id": "in_review",
			"label": "Review",
			"cel": "status == \"in_review\"",
			"hooks": [{
				"id": "h1",
				"name": "Too Long",
				"enabled": true,
				"action": "launch_review",
				"prompt": `+jsonString(longPrompt)+`
			}]
		}]
	}`)
	if recLongPrompt.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for overly long hook prompt, got %d body=%s", recLongPrompt.Code, recLongPrompt.Body.String())
	}

	// 5. Valid column hooks persist cleanly
	recValid := doReq(alicePrincipal(), http.MethodPost, "/api/v1/kanban/workspaces", `{
		"name": "Automated Review Board",
		"project_ids": ["proj-alice"],
		"columns": [{
			"id": "in_review",
			"label": "レビュー待ち",
			"cel": "status == \"in_review\" || \"needs-review\" in labels",
			"color": "amber",
			"hooks": [{
				"id": "hook-review-1",
				"name": "自動コードレビュー",
				"enabled": true,
				"action": "launch_review",
				"agent_id": "agent-alice",
				"provider": "codex",
				"reuse_workspace": true,
				"prompt": "Review {{task.title}}",
				"cooldown_sec": 60
			}]
		}]
	}`)
	if recValid.Code != http.StatusCreated {
		t.Fatalf("expected 201 for valid column hooks, got %d body=%s", recValid.Code, recValid.Body.String())
	}
	var ws store.KanbanWorkspace
	_ = json.Unmarshal(recValid.Body.Bytes(), &ws)
	if len(ws.Columns) != 1 || len(ws.Columns[0].Hooks) != 1 || ws.Columns[0].Hooks[0].Action != "launch_review" {
		t.Fatalf("expected column hook persisted, got %+v", ws.Columns)
	}

	// 6. Cross-tenant task hook runs access is denied with 404
	recBobRuns := doReq(alicePrincipal(), http.MethodGet, "/api/v1/tasks/task-bob/hook-runs", "")
	if recBobRuns.Code != http.StatusNotFound {
		t.Fatalf("expected 404 reading bob's task hook runs, got %d body=%s", recBobRuns.Code, recBobRuns.Body.String())
	}
}

func TestKanbanColumnHookEdgeTriggerAndActions(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	hrs := &fakeHookRunStore{}
	srv.resources = fs
	srv.hookRuns = hrs
	srv.syncHooks = true

	var launchMu sync.Mutex
	var launches []recordedHookLaunch
	srv.hookLauncher = func(_ context.Context, userID string, task store.Task, _ store.Project, hook store.KanbanColumnHook, prompt string) (string, string, error) {
		launchMu.Lock()
		launches = append(launches, recordedHookLaunch{
			UserID: userID,
			TaskID: task.ID,
			Hook:   hook,
			Prompt: prompt,
		})
		n := len(launches)
		launchMu.Unlock()
		return "sess-hook-" + itoa(n), "Review session started", nil
	}

	// Seed a workspace with per-column hooks for both review and tag triage
	fs.kanbanWorkspaces["kw-hooks"] = store.KanbanWorkspace{
		ID:          "kw-hooks",
		OwnerUserID: "user-alice",
		ProjectIDs:  []string{"proj-alice"},
		Name:        "Automation Board",
		Columns: []store.KanbanColumnConfig{
			{
				ID:    "in_review",
				Label: "レビュー待ち",
				CEL:   `status == "in_review" || "needs-review" in labels`,
				Color: "amber",
				Hooks: []store.KanbanColumnHook{
					{
						ID:             "hook-auto-review",
						Name:           "自動レビュー",
						Enabled:        true,
						Action:         "launch_review",
						Provider:       "codex",
						ReuseWorkspace: true,
						Prompt:         "Review task: {{task.title}} (column: {{column.label}})",
						CooldownSec:    60,
					},
				},
			},
			{
				ID:    "triage_ops",
				Label: "トリアージ",
				CEL:   `"ops-triage" in labels`,
				Color: "sky",
				Hooks: []store.KanbanColumnHook{
					{
						ID:                "hook-triage",
						Name:              "自動ラベル付与",
						Enabled:           true,
						Action:            "update_task",
						AddLabels:         []string{"triaged"},
						SetAutomationNote: "Auto-triaged by column hook",
					},
				},
			},
		},
	}

	authed := srv.authedMux()
	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req = req.WithContext(auth.WithPrincipal(req.Context(), alicePrincipal()))
		rec := httptest.NewRecorder()
		authed.ServeHTTP(rec, req)
		return rec
	}

	// 1. Adding label "needs-review" makes task-alice enter column in_review -> fires launch_review hook!
	rec1 := doReq(http.MethodPut, "/api/v1/tasks/task-alice", `{"labels":["needs-review"]}`)
	if rec1.Code != http.StatusOK {
		t.Fatalf("expected 200 updating task labels, got %d body=%s", rec1.Code, rec1.Body.String())
	}
	launchMu.Lock()
	if len(launches) != 1 {
		t.Fatalf("expected 1 review hook launch on column enter, got %d", len(launches))
	}
	if launches[0].TaskID != "task-alice" || launches[0].Hook.Action != "launch_review" || !strings.Contains(launches[0].Prompt, "Review task: Alice Task") {
		t.Fatalf("unexpected hook launch: %+v", launches[0])
	}
	launchMu.Unlock()

	// 2. Editing description while STILL matching in_review does NOT re-fire!
	rec2 := doReq(http.MethodPut, "/api/v1/tasks/task-alice", `{"description":"small wording edit"}`)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 editing description, got %d", rec2.Code)
	}
	launchMu.Lock()
	if len(launches) != 1 {
		t.Fatalf("expected NO re-fire when task remained in column, got %d launches", len(launches))
	}
	launchMu.Unlock()

	// 3. Adding "ops-triage" label enters triage_ops -> fires update_task hook -> adds "triaged" label & note
	rec3 := doReq(http.MethodPut, "/api/v1/tasks/task-alice", `{"labels":["needs-review","ops-triage"]}`)
	if rec3.Code != http.StatusOK {
		t.Fatalf("expected 200 adding ops-triage label, got %d", rec3.Code)
	}
	updatedTask := fs.tasks["task-alice"]
	hasTriaged := false
	for _, l := range updatedTask.Labels {
		if l == "triaged" {
			hasTriaged = true
		}
	}
	if !hasTriaged || updatedTask.AutomationNote != "Auto-triaged by column hook" {
		t.Fatalf("expected update_task hook to add triaged label and note, got %+v", updatedTask)
	}

	// 4. GET /api/v1/tasks/task-alice/hook-runs returns recorded runs
	recRuns := doReq(http.MethodGet, "/api/v1/tasks/task-alice/hook-runs", "")
	if recRuns.Code != http.StatusOK {
		t.Fatalf("expected 200 listing hook runs, got %d body=%s", recRuns.Code, recRuns.Body.String())
	}
	var runsResp struct {
		Runs []store.KanbanHookRun `json:"runs"`
	}
	_ = json.Unmarshal(recRuns.Body.Bytes(), &runsResp)
	if len(runsResp.Runs) != 2 {
		t.Fatalf("expected 2 hook runs recorded, got %d: %+v", len(runsResp.Runs), runsResp.Runs)
	}
}

func TestKanbanColumnHookCooldownLoopProtectionAndSyncGate(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	hrs := &fakeHookRunStore{}
	srv.resources = fs
	srv.hookRuns = hrs
	srv.syncHooks = true

	var launchCount int
	srv.hookLauncher = func(_ context.Context, _ string, _ store.Task, _ store.Project, _ store.KanbanColumnHook, _ string) (string, string, error) {
		launchCount++
		return "sess-c-" + itoa(launchCount), "ok", nil
	}

	// Workspace with cooldown review hook + ping-pong loop columns (col_a <-> col_b)
	fs.kanbanWorkspaces["kw-guard"] = store.KanbanWorkspace{
		ID:          "kw-guard",
		OwnerUserID: "user-alice",
		ProjectIDs:  []string{"proj-alice"},
		Name:        "Guardrail Board",
		Columns: []store.KanbanColumnConfig{
			{
				ID:    "in_review",
				Label: "Review",
				CEL:   `status == "in_review"`,
				Hooks: []store.KanbanColumnHook{
					{
						ID:            "hook-review",
						Name:          "Review",
						Enabled:       true,
						Action:        "launch_review",
						Provider:      "codex",
						CooldownSec:   120,
						TriggerOnSync: false,
					},
				},
			},
			{
				ID:    "col_a",
				Label: "A",
				CEL:   `status == "col_a"`,
				Hooks: []store.KanbanColumnHook{
					{
						ID:        "hook-a-to-b",
						Name:      "A to B",
						Enabled:   true,
						Action:    "update_task",
						SetStatus: "col_b",
					},
				},
			},
			{
				ID:    "col_b",
				Label: "B",
				CEL:   `status == "col_b"`,
				Hooks: []store.KanbanColumnHook{
					{
						ID:        "hook-b-to-a",
						Name:      "B to A",
						Enabled:   true,
						Action:    "update_task",
						SetStatus: "col_a",
					},
				},
			},
		},
	}

	authed := srv.authedMux()
	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req = req.WithContext(auth.WithPrincipal(req.Context(), alicePrincipal()))
		rec := httptest.NewRecorder()
		authed.ServeHTTP(rec, req)
		return rec
	}

	// 1. First move to in_review fires hook
	doReq(http.MethodPost, "/api/v1/tasks/task-alice/move", `{"status":"in_review","position":0}`)
	if launchCount != 1 {
		t.Fatalf("expected 1 launch on first enter, got %d", launchCount)
	}

	// 2. Move out to todo, then immediately back to in_review -> skipped by cooldown!
	doReq(http.MethodPost, "/api/v1/tasks/task-alice/move", `{"status":"todo","position":0}`)
	doReq(http.MethodPost, "/api/v1/tasks/task-alice/move", `{"status":"in_review","position":0}`)
	if launchCount != 1 {
		t.Fatalf("expected cooldown to skip second launch, got %d launches", launchCount)
	}

	// 3. Ping-pong loop (col_a <-> col_b) terminates cleanly without infinite recursion
	recLoop := doReq(http.MethodPost, "/api/v1/tasks/task-alice/move", `{"status":"col_a","position":0}`)
	if recLoop.Code != http.StatusOK {
		t.Fatalf("expected 200 for loop-protected move, got %d", recLoop.Code)
	}
	runs, _ := hrs.ListTaskHookRuns(context.Background(), "user-alice", "task-alice", 50)
	if len(runs) > 10 {
		t.Fatalf("loop protection failed: too many runs (%d)", len(runs))
	}

	// 4. GitHub sync event does NOT fire hook when trigger_on_sync == false
	taskSync := store.Task{
		ID:          "task-sync-1",
		OwnerUserID: "user-alice",
		ProjectID:   "proj-alice",
		Title:       "Synced Issue",
		Status:      "in_review",
	}
	fs.tasks[taskSync.ID] = taskSync
	srv.dispatchKanbanColumnHooks(context.Background(), "user-alice", nil, taskSync, hookDispatchOptions{Source: "github_sync"})
	if launchCount != 1 {
		t.Fatalf("expected trigger_on_sync=false hook NOT to fire on github_sync, got %d launches", launchCount)
	}
}

func TestResolveHookTargetAgentAlignment(t *testing.T) {
	projOnA := store.Project{ID: "proj-a", Name: "Repo A", AgentID: "agent-a"}
	projNoAgent := store.Project{ID: "proj-any", Name: "Repo Any"}

	// 1. Conflicting hook agent_id vs project's assigned agent must error
	if _, err := resolveHookTargetAgentID(projOnA, store.Task{}, store.KanbanColumnHook{AgentID: "agent-b"}); err == nil {
		t.Fatalf("expected error when hook agent_id conflicts with project's assigned agent")
	}

	// 2. When hook has no agent_id, project's assigned agent wins over stale task target_agent_id
	got, err := resolveHookTargetAgentID(projOnA, store.Task{TargetAgentID: "agent-b"}, store.KanbanColumnHook{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "agent-a" {
		t.Fatalf("expected project's assigned agent-a, got %q", got)
	}

	// 3. Matching hook agent_id succeeds
	gotMatch, err := resolveHookTargetAgentID(projOnA, store.Task{}, store.KanbanColumnHook{AgentID: "agent-a"})
	if err != nil || gotMatch != "agent-a" {
		t.Fatalf("expected agent-a, got %q err=%v", gotMatch, err)
	}

	// 4. Project without assigned agent falls back to hook -> task
	gotFallback, err := resolveHookTargetAgentID(projNoAgent, store.Task{TargetAgentID: "agent-b"}, store.KanbanColumnHook{AgentID: "agent-c"})
	if err != nil || gotFallback != "agent-c" {
		t.Fatalf("expected agent-c, got %q err=%v", gotFallback, err)
	}
}

func TestHookRunLifecycleFollowsSessionStatus(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	hrs := &fakeHookRunStore{}
	srv.resources = fs
	srv.hookRuns = hrs

	kw := store.KanbanWorkspace{ID: "kw-life", OwnerUserID: "user-alice", Name: "Hook Life WS"}
	col := store.KanbanColumnConfig{ID: "in_review", Label: "In Review"}
	proj := fs.projects["proj-alice"]
	task := store.Task{ID: "task-life", OwnerUserID: "user-alice", ProjectID: proj.ID, Title: "Review me", Status: "in_review"}
	fs.tasks[task.ID] = task

	var nextSessID string
	srv.hookLauncher = func(_ context.Context, _ string, _ store.Task, _ store.Project, _ store.KanbanColumnHook, _ string) (string, string, error) {
		return nextSessID, "started review", nil
	}

	// 1. launch_review stays "running" with nil FinishedAt
	nextSessID = "hsess-ok"
	hook := store.KanbanColumnHook{ID: "h-rev", Name: "Auto Review", Enabled: true, Action: "launch_review"}
	srv.executeKanbanColumnHook(context.Background(), "user-alice", kw, col, hook, task, proj, 0, map[string]bool{})

	runs, _ := hrs.ListTaskHookRuns(context.Background(), "user-alice", task.ID, 10)
	if len(runs) != 1 || runs[0].Status != "running" || runs[0].FinishedAt != nil || runs[0].SessionID != "hsess-ok" {
		t.Fatalf("expected running hook run with session_id=hsess-ok and nil FinishedAt, got %+v", runs)
	}

	// Cross-user completion must not affect user-alice's hook run
	srv.handleSessionTerminalStatus("user-bob", store.AgentSession{ID: "hsess-ok"}, "completed", "bob done")
	runs, _ = hrs.ListTaskHookRuns(context.Background(), "user-alice", task.ID, 10)
	if runs[0].Status != "running" {
		t.Fatalf("expected cross-user completion to be ignored, got %+v", runs[0])
	}

	// Session completed -> hook run becomes "succeeded"
	srv.handleSessionTerminalStatus("user-alice", store.AgentSession{ID: "hsess-ok"}, "completed", "review approved")
	runs, _ = hrs.ListTaskHookRuns(context.Background(), "user-alice", task.ID, 10)
	if runs[0].Status != "succeeded" || runs[0].FinishedAt == nil || runs[0].Summary != "review approved" {
		t.Fatalf("expected succeeded hook run with FinishedAt, got %+v", runs[0])
	}

	// 2. launch_agent session failed -> hook run becomes "failed"
	nextSessID = "hsess-fail"
	hookFail := store.KanbanColumnHook{ID: "h-agent", Name: "Run Agent", Enabled: true, Action: "launch_agent"}
	srv.executeKanbanColumnHook(context.Background(), "user-alice", kw, col, hookFail, task, proj, 0, map[string]bool{})
	runs, _ = hrs.ListTaskHookRuns(context.Background(), "user-alice", task.ID, 10)
	if runs[0].Status != "running" {
		t.Fatalf("expected running hook run before session fails, got %+v", runs[0])
	}
	srv.handleSessionTerminalStatus("user-alice", store.AgentSession{ID: "hsess-fail"}, "failed", "oom")
	runs, _ = hrs.ListTaskHookRuns(context.Background(), "user-alice", task.ID, 10)
	if runs[0].Status != "failed" || runs[0].FinishedAt == nil || runs[0].ErrorMessage != "oom" {
		t.Fatalf("expected failed hook run with error_message=oom, got %+v", runs[0])
	}

	// 3. update_task stays synchronous and finishes immediately
	hookUpdate := store.KanbanColumnHook{ID: "h-upd", Name: "Add Label", Enabled: true, Action: "update_task", AddLabels: []string{"reviewed"}}
	srv.executeKanbanColumnHook(context.Background(), "user-alice", kw, col, hookUpdate, task, proj, 0, map[string]bool{})
	runs, _ = hrs.ListTaskHookRuns(context.Background(), "user-alice", task.ID, 10)
	if runs[0].Status != "succeeded" || runs[0].FinishedAt == nil {
		t.Fatalf("expected synchronous update_task hook run to succeed immediately, got %+v", runs[0])
	}
}

func TestBuildHookSessionStartOptsSetsKanbanHookRole(t *testing.T) {
	ws := store.Workspace{
		ID:           "ws-hook-1",
		ProjectID:    "proj-1",
		AgentID:      "agent-1",
		WorktreePath: "/repo/worktrees/review-1",
	}
	task := store.Task{
		ID:    "task-42",
		Title: "Fix auth redirect",
	}
	hook := store.KanbanColumnHook{
		ID:                "hook-rev",
		Name:              "Auto Review",
		Action:            "launch_review",
		Model:             "claude-sonnet-4",
		ReasoningEffort:   "HIGH",
		RequirePermission: true,
	}

	opts := buildHookSessionStartOpts(ws, task, hook, "claude", "[Auto Review] Fix auth redirect", "Please review")
	if opts.SessionRole != "kanban_hook" {
		t.Fatalf("expected SessionRole=kanban_hook, got %q", opts.SessionRole)
	}
	if opts.WorkspaceID != ws.ID || opts.ProjectID != ws.ProjectID || opts.AgentID != ws.AgentID || opts.WorkDir != ws.WorktreePath {
		t.Fatalf("unexpected workspace binding in opts: %+v", opts)
	}
	if opts.TaskID != task.ID || opts.Provider != "claude" || opts.Model != "claude-sonnet-4" || opts.ReasoningEffort != "high" || !opts.RequirePermission {
		t.Fatalf("unexpected task/provider fields in opts: %+v", opts)
	}
	if opts.Title != "[Auto Review] Fix auth redirect" || opts.DisplayPrompt != "Please review" || opts.EffectivePrompt != "Please review" {
		t.Fatalf("unexpected title/prompt in opts: %+v", opts)
	}
}

func TestRenderHookPromptIncludesCompletionStatusGuidance(t *testing.T) {
	task := store.Task{ID: "task-hook-1", Title: "Fix flaky test", Description: "Stabilize CI test"}
	proj := store.Project{ID: "proj-1", Name: "vibe-planet", RepoPath: "/repo/vibe-planet"}
	ws := store.KanbanWorkspace{ID: "kw-1", Name: "Dev"}
	col := store.KanbanColumnConfig{ID: "in_progress", Label: "作業中"}

	agentPrompt := renderHookPrompt("", task, proj, ws, col, "launch_agent")
	for _, want := range []string{"task-hook-1", `"done"`, "in_review", "完了条件", "別タスク"} {
		if !strings.Contains(agentPrompt, want) {
			t.Fatalf("expected default launch_agent hook prompt to contain %q, got:\n%s", want, agentPrompt)
		}
	}

	reviewPrompt := renderHookPrompt("", task, proj, ws, col, "launch_review")
	for _, want := range []string{"task-hook-1", `"done"`, "in_review", "完了条件", "別タスク"} {
		if !strings.Contains(reviewPrompt, want) {
			t.Fatalf("expected default launch_review hook prompt to contain %q, got:\n%s", want, reviewPrompt)
		}
	}
}
