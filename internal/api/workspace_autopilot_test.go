package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/store"
)

// @owasp OWASP-A01-02, OWASP-A01-20, OWASP-A01-22, OWASP-A05-04, ASVS-V02-03, ASVS-V08-05, ASVS-V08-13, ASVS-V08-14
func TestWorkspaceAllowedModelsAndChatScopeEnforcement(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	srv.resources = fs

	var launchedPrompt string
	var launchedProvider string
	var launchedModel string
	srv.workspaceChatLauncher = func(ctx context.Context, userID string, kw store.KanbanWorkspace, req workspaceChatLaunchInput) (store.AgentSession, error) {
		launchedPrompt = req.EffectivePrompt
		launchedProvider = req.Provider
		launchedModel = req.Model
		return store.AgentSession{
			ID:                "sess-ws-chat-1",
			OwnerUserID:       userID,
			KanbanWorkspaceID: kw.ID,
			SessionRole:       "workspace_chat",
			AgentID:           req.AgentID,
			Provider:          req.Provider,
			Model:             req.Model,
			Title:             "Workspace: " + kw.Name,
			Status:            "running",
			Prompt:            req.DisplayPrompt,
		}, nil
	}

	authed := srv.authedMux()
	doReq := func(p auth.Principal, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req = req.WithContext(auth.WithPrincipal(req.Context(), p))
		rec := httptest.NewRecorder()
		authed.ServeHTTP(rec, req)
		return rec
	}

	// 1. Reject unsupported provider in allowed_models
	recBad := doReq(alicePrincipal(), http.MethodPost, "/api/v1/kanban/workspaces", `{
		"name": "Bad Models",
		"project_ids": ["proj-alice"],
		"allowed_models": [{"provider": "evil-harness", "model": "x"}],
		"schedules": []
	}`)
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unsupported provider in allowed_models, got %d body=%s", recBad.Code, recBad.Body.String())
	}

	// 2. Create simple workspace with approved harnesses & models (deduped)
	recCreate := doReq(alicePrincipal(), http.MethodPost, "/api/v1/kanban/workspaces", `{
		"name": "自律運用",
		"project_ids": ["proj-alice"],
		"allowed_models": [
			{"provider": "claude", "model": "sonnet", "label": "Claude Sonnet"},
			{"provider": "codex", "model": "gpt-5.4", "reasoning_effort": "high", "label": "Codex GPT-5.4"},
			{"provider": "claude", "model": "sonnet"}
		],
		"schedules": []
	}`)
	if recCreate.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating workspace, got %d body=%s", recCreate.Code, recCreate.Body.String())
	}
	var created store.KanbanWorkspace
	if err := json.Unmarshal(recCreate.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created workspace: %v", err)
	}
	if len(created.AllowedModels) != 2 {
		t.Fatalf("expected 2 deduplicated allowed_models, got %+v", created.AllowedModels)
	}
	if len(created.Schedules) != 0 {
		t.Fatalf("expected 0 schedules when explicit empty array passed, got %d", len(created.Schedules))
	}

	// 3. PAT with only tasks:write (missing workspace:write) cannot launch workspace chat
	tasksOnlyPAT := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "pat",
		Scopes:     []string{"tasks:write"},
	}
	recForbidden := doReq(tasksOnlyPAT, http.MethodPost, "/api/v1/kanban/workspaces/"+created.ID+"/chat", `{"prompt":"毎朝9時に脆弱性チェックして"}`)
	if recForbidden.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for tasks:write-only PAT calling workspace chat, got %d body=%s", recForbidden.Code, recForbidden.Body.String())
	}

	// 4. Cross-tenant user (Bob) cannot chat in Alice's workspace
	bob := auth.Principal{
		User:       store.User{ID: "user-bob", Username: "bob", Role: "member"},
		AuthMethod: "session",
		Scopes:     []string{"workspace:read", "workspace:write", "tasks:write", "mcp:access"},
	}
	recCross := doReq(bob, http.MethodPost, "/api/v1/kanban/workspaces/"+created.ID+"/chat", `{"prompt":"hi"}`)
	if recCross.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-tenant workspace chat, got %d body=%s", recCross.Code, recCross.Body.String())
	}

	// 5. Reject unapproved provider/model in workspace chat
	recUnapproved := doReq(alicePrincipal(), http.MethodPost, "/api/v1/kanban/workspaces/"+created.ID+"/chat", `{
		"prompt": "run shell",
		"provider": "shell"
	}`)
	if recUnapproved.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unapproved provider in workspace chat, got %d body=%s", recUnapproved.Code, recUnapproved.Body.String())
	}

	// 6. Valid workspace chat defaults to first approved model and injects context with approved model pool
	recChat := doReq(alicePrincipal(), http.MethodPost, "/api/v1/kanban/workspaces/"+created.ID+"/chat", `{
		"prompt": "毎朝9時に依存関係の脆弱性を調べて、問題があればカンバンに起票して"
	}`)
	if recChat.Code != http.StatusOK && recChat.Code != http.StatusCreated {
		t.Fatalf("expected 200/201 for workspace chat, got %d body=%s", recChat.Code, recChat.Body.String())
	}
	if launchedProvider != "claude" || launchedModel != "sonnet" {
		t.Fatalf("expected default approved provider/model claude/sonnet, got %s/%s", launchedProvider, launchedModel)
	}
	if !strings.Contains(launchedPrompt, "vp-workspace-actions") || !strings.Contains(launchedPrompt, "codex") || !strings.Contains(launchedPrompt, "gpt-5.4") {
		t.Fatalf("expected orchestrator prompt to include action protocol and approved model pool, got:\n%s", launchedPrompt)
	}
	var chatResp struct {
		Session   store.AgentSession    `json:"session"`
		Workspace store.KanbanWorkspace `json:"workspace"`
	}
	if err := json.Unmarshal(recChat.Body.Bytes(), &chatResp); err != nil {
		t.Fatalf("decode chat response: %v", err)
	}
	if chatResp.Session.ID != "sess-ws-chat-1" || chatResp.Workspace.ChatSessionID != "sess-ws-chat-1" {
		t.Fatalf("expected chat_session_id persisted on workspace, got resp=%+v", chatResp)
	}
}

// @owasp OWASP-A01-02, OWASP-A01-20, OWASP-A01-22, OWASP-A05-04, ASVS-V02-03, ASVS-V08-05, ASVS-V08-13, ASVS-V08-14
func TestWorkspaceAutopilotActionExtractionAndGuardrails(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	srv.resources = fs

	kw := store.KanbanWorkspace{
		ID:              "kw-auto",
		OwnerUserID:     "user-alice",
		Name:            "アプリ自動運用",
		ProjectIDs:      []string{"proj-alice"},
		SchedulesSeeded: true,
		AllowedModels: []store.KanbanWorkspaceModelChoice{
			{Provider: "claude", Model: "sonnet", Label: "Claude Sonnet"},
			{Provider: "codex", Model: "gpt-5.4", ReasoningEffort: "high", Label: "Codex GPT-5.4"},
		},
		Columns: []store.KanbanColumnConfig{
			{ID: "todo", Label: "待機"},
			{ID: "in_progress", Label: "作業中"},
			{ID: "in_review", Label: "確認・レビュー待ち"},
			{ID: "done", Label: "完了"},
		},
	}
	fs.kanbanWorkspaces[kw.ID] = kw

	assistantReply := "了解しました！毎日の脆弱性チェックを Claude Sonnet、レビュー待ち時の自動レビューを Codex GPT-5.4 で設定しました。\n\n" +
		"```vp-workspace-actions\n" +
		`{
			"actions": [
				{
					"type": "upsert_schedule",
					"schedule": {
						"id": "vuln-daily",
						"name": "毎日の脆弱性チェック",
						"cron_expr": "0 9 * * *",
						"timezone": "Asia/Tokyo",
						"execution_mode": "per_project",
						"provider": "claude",
						"model": "sonnet",
						"enabled": true,
						"prompt": "依存関係のCVEを確認し検出時のみ起票してください"
					}
				},
				{
					"type": "upsert_trigger",
					"column_id": "in_review",
					"hook": {
						"id": "codex-review",
						"name": "Codex 自動レビュー",
						"action": "launch_review",
						"provider": "codex",
						"model": "gpt-5.4",
						"enabled": true,
						"prompt": "差分をレビューしてください"
					}
				},
				{
					"type": "upsert_schedule",
					"schedule": {
						"id": "evil-shell",
						"name": "未許可シェル実行",
						"cron_expr": "* * * * *",
						"provider": "shell",
						"enabled": true,
						"prompt": "rm -rf /"
					}
				},
				{
					"type": "create_task",
					"task": {
						"project_id": "proj-bob",
						"title": "Cross tenant task"
					}
				},
				{
					"type": "create_task",
					"task": {
						"project_id": "proj-alice",
						"title": "初期チェック結果の確認",
						"status": "in_review",
						"priority": "high"
					}
				}
			]
		}` + "\n```\n"

	actions, err := ExtractWorkspaceActions(assistantReply)
	if err != nil {
		t.Fatalf("ExtractWorkspaceActions failed: %v", err)
	}
	if len(actions) != 5 {
		t.Fatalf("expected 5 parsed actions, got %d", len(actions))
	}

	// Execute as interactive workspace_chat
	results := srv.executeWorkspaceActions(context.Background(), "user-alice", kw.ID, "workspace_chat", actions)
	if len(results) != 5 {
		t.Fatalf("expected 5 results, got %d", len(results))
	}
	if results[0].Status != "applied" || results[1].Status != "applied" || results[4].Status != "applied" {
		t.Fatalf("expected valid actions to be applied, got: %+v", results)
	}
	if results[2].Status != "rejected" {
		t.Fatalf("expected unapproved shell provider to be rejected, got: %+v", results[2])
	}
	if results[3].Status != "rejected" {
		t.Fatalf("expected cross-tenant project_id task creation to be rejected, got: %+v", results[3])
	}

	updated := fs.kanbanWorkspaces[kw.ID]
	if len(updated.Schedules) != 1 || updated.Schedules[0].ID != "vuln-daily" || updated.Schedules[0].Provider != "claude" || updated.Schedules[0].Model != "sonnet" {
		t.Fatalf("unexpected persisted schedules: %+v", updated.Schedules)
	}
	var inReviewHooks []store.KanbanColumnHook
	for _, c := range updated.Columns {
		if c.ID == "in_review" {
			inReviewHooks = c.Hooks
		}
	}
	if len(inReviewHooks) != 1 || inReviewHooks[0].ID != "codex-review" || inReviewHooks[0].Provider != "codex" || inReviewHooks[0].Model != "gpt-5.4" {
		t.Fatalf("unexpected persisted hooks: %+v", inReviewHooks)
	}

	// Background scheduled runs MUST NOT mutate schedules/triggers, only create/update Kanban tasks!
	bgActions := []WorkspaceAction{
		{
			Type: "upsert_schedule",
			Schedule: &store.KanbanScheduleTask{
				ID: "injected-cron", Name: "Injected", CronExpr: "* * * * *", Provider: "claude", Model: "sonnet", Enabled: true, Prompt: "pwn",
			},
		},
		{
			Type: "create_task",
			Task: &WorkspaceActionTask{
				ProjectID: "proj-alice", Title: "CVE-2026-9999 検出", Status: "in_review", Priority: "urgent",
			},
		},
	}
	bgResults := srv.executeWorkspaceActions(context.Background(), "user-alice", kw.ID, "workspace_schedule", bgActions)
	if len(bgResults) != 2 {
		t.Fatalf("expected 2 background results, got %d", len(bgResults))
	}
	if bgResults[0].Status != "rejected" {
		t.Fatalf("background schedule run must reject upsert_schedule (prompt injection defense), got: %+v", bgResults[0])
	}
	if bgResults[1].Status != "applied" {
		t.Fatalf("background schedule run should allow create_task for Kanban handoff, got: %+v", bgResults[1])
	}
	if len(fs.kanbanWorkspaces[kw.ID].Schedules) != 1 {
		t.Fatalf("injected schedule must not be persisted")
	}
}

// @owasp OWASP-A01-02, OWASP-A01-20, OWASP-A01-22, ASVS-V08-05, ASVS-V08-13, ASVS-V08-14
func TestWorkspaceSimpleAutomationManagementEndpointsAndMCP(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	srv.resources = fs

	fs.kanbanWorkspaces["kw-ops"] = store.KanbanWorkspace{
		ID:              "kw-ops",
		OwnerUserID:     "user-alice",
		Name:            "Ops",
		ProjectIDs:      []string{"proj-alice"},
		SchedulesSeeded: true,
		AllowedModels: []store.KanbanWorkspaceModelChoice{
			{Provider: "claude", Model: "sonnet"},
		},
		Schedules: []store.KanbanScheduleTask{
			{ID: "sched-1", Name: "Daily Check", Enabled: true, CronExpr: "0 9 * * *", Timezone: "Asia/Tokyo", Provider: "claude", Model: "sonnet", Prompt: "check"},
		},
		Columns: []store.KanbanColumnConfig{
			{
				ID:    "in_review",
				Label: "確認待ち",
				Hooks: []store.KanbanColumnHook{
					{ID: "hook-1", Name: "Auto Review", Enabled: false, Action: "launch_review", Provider: "claude", Model: "sonnet", Prompt: "review"},
				},
			},
		},
	}

	authed := srv.authedMux()
	doReq := func(p auth.Principal, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req = req.WithContext(auth.WithPrincipal(req.Context(), p))
		rec := httptest.NewRecorder()
		authed.ServeHTTP(rec, req)
		return rec
	}

	// Toggle trigger ON requires workspace:write
	tasksOnlyPAT := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "pat",
		Scopes:     []string{"tasks:write"},
	}
	recDenyToggle := doReq(tasksOnlyPAT, http.MethodPost, "/api/v1/kanban/workspaces/kw-ops/triggers/in_review/hook-1/toggle", `{"enabled":true}`)
	if recDenyToggle.Code != http.StatusForbidden {
		t.Fatalf("expected 403 enabling trigger without workspace:write, got %d", recDenyToggle.Code)
	}

	recToggle := doReq(alicePrincipal(), http.MethodPost, "/api/v1/kanban/workspaces/kw-ops/triggers/in_review/hook-1/toggle", `{"enabled":true}`)
	if recToggle.Code != http.StatusOK {
		t.Fatalf("expected 200 toggling trigger, got %d body=%s", recToggle.Code, recToggle.Body.String())
	}
	if !fs.kanbanWorkspaces["kw-ops"].Columns[0].Hooks[0].Enabled {
		t.Fatalf("expected hook-1 enabled after toggle")
	}

	// Delete trigger
	recDelTrigger := doReq(alicePrincipal(), http.MethodDelete, "/api/v1/kanban/workspaces/kw-ops/triggers/in_review/hook-1", "")
	if recDelTrigger.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting trigger, got %d body=%s", recDelTrigger.Code, recDelTrigger.Body.String())
	}
	if len(fs.kanbanWorkspaces["kw-ops"].Columns[0].Hooks) != 0 {
		t.Fatalf("expected hook-1 removed")
	}

	// Delete schedule
	recDelSched := doReq(alicePrincipal(), http.MethodDelete, "/api/v1/kanban/workspaces/kw-ops/schedules/sched-1", "")
	if recDelSched.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting schedule, got %d body=%s", recDelSched.Code, recDelSched.Body.String())
	}
	if len(fs.kanbanWorkspaces["kw-ops"].Schedules) != 0 {
		t.Fatalf("expected sched-1 removed")
	}

	// MCP upsert_workspace_schedule enforces allowed_models
	mcpBodyBad := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"upsert_workspace_schedule","arguments":{"kanban_workspace_id":"kw-ops","id":"mcp-bad","name":"Bad","cron_expr":"0 9 * * *","provider":"shell","enabled":true,"prompt":"run"}}}`
	recMCPBad := doReq(alicePrincipal(), http.MethodPost, "/api/v1/mcp", mcpBodyBad)
	if !strings.Contains(recMCPBad.Body.String(), `"error"`) {
		t.Fatalf("expected MCP error for unapproved provider, got %s", recMCPBad.Body.String())
	}

	mcpBodyOK := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"upsert_workspace_schedule","arguments":{"kanban_workspace_id":"kw-ops","id":"mcp-ok","name":"MCP Check","cron_expr":"0 9 * * *","provider":"claude","model":"sonnet","enabled":true,"prompt":"check deps"}}}`
	recMCPOK := doReq(alicePrincipal(), http.MethodPost, "/api/v1/mcp", mcpBodyOK)
	if strings.Contains(recMCPOK.Body.String(), `"error"`) || len(fs.kanbanWorkspaces["kw-ops"].Schedules) != 1 {
		t.Fatalf("expected MCP upsert_workspace_schedule to succeed, got %s", recMCPOK.Body.String())
	}
}
