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

func TestWorkspaceChatWorkDirFallbackAndSessionReuse(t *testing.T) {
	// 1. Failed session without ExternalSessionID must NOT be reused (prevents sticky broken work_dir)
	failedNoExt := store.AgentSession{
		ID:       "sess-fail",
		AgentID:  "ag-1",
		Provider: "agy",
		Status:   "failed",
		WorkDir:  "/home/dev/workspace/legacy-ops",
	}
	if shouldReuseWorkspaceChatSession(failedNoExt, "agy", "ag-1") {
		t.Fatalf("expected failed session without external_session_id NOT to be reused")
	}

	// Completed session with matching provider/agent can be reused
	okSess := store.AgentSession{
		ID:                "sess-ok",
		AgentID:           "ag-1",
		Provider:          "agy",
		Status:            "completed",
		ExternalSessionID: "ext-123",
		WorkDir:           "/home/dev/workspace",
	}
	if !shouldReuseWorkspaceChatSession(okSess, "agy", "ag-1") {
		t.Fatalf("expected healthy completed session to be reused")
	}

	// 2. WorkDir selection skips projects on different agents and missing dirs, falling back cleanly
	agA := store.Agent{
		ID:           "ag-a",
		Providers:    []string{"agy", "claude"},
		AllowedRoots: []string{"/home/dev/workspace"},
	}
	projects := []store.Project{
		{ID: "p-other-agent", AgentID: "ag-b", RepoPath: "/other/host/repo"},
		{ID: "p-missing", AgentID: "ag-a", RepoPath: "/home/dev/workspace/legacy-ops"},
		{ID: "p-exists", AgentID: "ag-a", RepoPath: "/home/dev/workspace/app-main"},
	}
	existsFn := func(dir string) bool {
		return dir == "/home/dev/workspace/app-main" || dir == "/home/dev/workspace"
	}
	// When primary project is missing on ag-a, falls back to another existing matched project on ag-a
	got := selectVerifiedWorkspaceWorkDir(agA, &projects[1], projects, existsFn)
	if got != "/home/dev/workspace/app-main" {
		t.Fatalf("expected fallback to existing project dir, got %q", got)
	}
	// When NO project dir exists on ag-a, falls back to existing allowed root (or "")
	gotRoot := selectVerifiedWorkspaceWorkDir(agA, &projects[1], projects[:2], existsFn)
	if gotRoot != "/home/dev/workspace" {
		t.Fatalf("expected fallback to allowed root, got %q", gotRoot)
	}
	// When project belongs to a different agent, never returns other agent's repo path
	gotOther := selectVerifiedWorkspaceWorkDir(agA, &projects[0], projects[:1], func(string) bool { return true })
	if gotOther == "/other/host/repo" {
		t.Fatalf("must not use repo_path from another agent, got %q", gotOther)
	}

	// 3. Provider matching prefers agent that has requested provider installed
	agNoAgy := store.Agent{ID: "ag-no-agy", Providers: []string{"claude"}}
	agWithAgy := store.Agent{ID: "ag-with-agy", Providers: []string{"agy", "claude"}}
	if !agentSupportsProvider(agWithAgy, "agy") {
		t.Fatalf("expected agWithAgy to support agy")
	}
	if agentSupportsProvider(agNoAgy, "agy") {
		t.Fatalf("expected agNoAgy not to support agy")
	}
}

func TestCollectLatestTurnAssistantTextPreservesStreamingDeltas(t *testing.T) {
	// Simulate ACP/agy streaming assistant_message chunks where JSON keys and strings are split mid-token.
	events := []store.SessionEvent{
		{ID: 1, Kind: "user_prompt", Payload: json.RawMessage(`{"text":"毎朝9時に依存関係の脆弱性を調べて"}`)},
		{ID: 2, Kind: "assistant_message", Payload: json.RawMessage(`{"text":"スケジュールを有効化しました。\n\n` + "```vp-workspace-actions\\n{\\n  \\\"actions\\\": [\\n    {\\n      \\\"type\\\": \\\"upsert_schedule\\\",\\n      \\\"schedule\\\": {\\n        \\\"id\\\": \\\"default-vuln-scan\\\",\\n        \\\"model" + `","delta":true}`)},
		{ID: 3, Kind: "assistant_message", Payload: json.RawMessage(`{"text":"\": \"gemini-4-neon\",\n        \"provider\": \"agy\",\n        \"name\": \"脆弱性調査\",\n        \"cron_expr\": \"0 9 * * *\",\n        \"enabled\": true,\n        \"prompt\": \"依存関係を調査して","delta":true}`)},
		{ID: 4, Kind: "assistant_message", Payload: json.RawMessage(`{"text":"問題があれば起票してください\"\n      }\n    }\n  ]\n}\n` + "```" + `","delta":true}`)},
	}

	merged := collectLatestTurnAssistantText(events)
	actions, err := ExtractWorkspaceActions(merged)
	if err != nil {
		t.Fatalf("ExtractWorkspaceActions failed: %v\nmerged:\n%s", err, merged)
	}
	if len(actions) != 1 || actions[0].Type != "upsert_schedule" || actions[0].Schedule == nil {
		t.Fatalf("expected 1 upsert_schedule action from streamed deltas, got %+v\nmerged:\n%s", actions, merged)
	}
	if actions[0].Schedule.ID != "default-vuln-scan" || !actions[0].Schedule.Enabled || actions[0].Schedule.Model != "gemini-4-neon" {
		t.Fatalf("unexpected parsed schedule: %+v", actions[0].Schedule)
	}

	// Non-delta assistant messages separated across events should still be newline-separated.
	nonDelta := []store.SessionEvent{
		{ID: 10, Kind: "user_prompt", Payload: json.RawMessage(`{"text":"hello"}`)},
		{ID: 11, Kind: "assistant_message", Payload: json.RawMessage(`{"text":"line1"}`)},
		{ID: 12, Kind: "assistant_message", Payload: json.RawMessage(`{"text":"line2"}`)},
	}
	if got := collectLatestTurnAssistantText(nonDelta); got != "line1\nline2" {
		t.Fatalf("expected non-delta messages joined with newline, got %q", got)
	}
}

func TestWorkspaceAutopilotProjectAgentAlignment(t *testing.T) {
	// 1. Orchestrator prompt must expose each project's assigned machine (agent name & id)
	kw := store.KanbanWorkspace{ID: "kw-1", Name: "Ops"}
	projects := []store.Project{
		{ID: "proj-a", Name: "Repo A", RepoPath: "/work/a", AgentID: "agent-a"},
		{ID: "proj-b", Name: "Repo B", RepoPath: "/work/b", AgentID: "agent-b"},
	}
	agents := []store.Agent{
		{ID: "agent-a", Name: "mac-studio"},
		{ID: "agent-b", Name: "linux-box"},
	}
	prompt := buildWorkspaceChatPrompt(kw, projects, agents, nil, "脆弱性を確認して")
	if !strings.Contains(prompt, "mac-studio") || !strings.Contains(prompt, "agent-a") {
		t.Fatalf("expected workspace chat prompt to include project A's machine info, got:\n%s", prompt)
	}
	if !strings.Contains(prompt, "linux-box") || !strings.Contains(prompt, "agent-b") {
		t.Fatalf("expected workspace chat prompt to include project B's machine info, got:\n%s", prompt)
	}

	// 2. Autonomous run pinned to a project with assigned agent must NOT silently fall back to another machine
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	srv.resources = fs
	fs.agents["agent-a"] = store.Agent{ID: "agent-a", OwnerUserID: "user-alice", Name: "mac-studio", Status: "revoked", Providers: []string{"claude"}}
	fs.agents["agent-b"] = store.Agent{ID: "agent-b", OwnerUserID: "user-alice", Name: "linux-box", Status: "online", Providers: []string{"claude"}}
	srv.hub = nil

	projA := projects[0]
	if _, err := srv.resolveAutonomousRunAgent(context.Background(), "user-alice", "claude", &projA); err == nil {
		t.Fatalf("expected error instead of falling back to agent-b when proj-a's assigned agent-a is unavailable")
	}
}

func TestWorkspaceAutopilotLinksSourceSessionToTasks(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	srv.resources = fs

	kw := store.KanbanWorkspace{
		ID:              "kw-sec",
		OwnerUserID:     "user-alice",
		Name:            "セキュリティ監視",
		ProjectIDs:      []string{"proj-alice"},
		SchedulesSeeded: true,
		AllowedModels: []store.KanbanWorkspaceModelChoice{
			{Provider: "claude", Model: "sonnet"},
		},
	}
	fs.kanbanWorkspaces[kw.ID] = kw

	// Existing task with no session and no automation_note
	fs.tasks["task-existing"] = store.Task{
		ID:          "task-existing",
		OwnerUserID: "user-alice",
		ProjectID:   "proj-alice",
		Title:       "[Security] existing task",
		Status:      "todo",
		Priority:    "high",
	}

	// 1. create_task with status=needs_attention and omitted automation_note links sourceSessionID & populates fallback note
	createRes := srv.executeWorkspaceActionsWithSession(
		context.Background(),
		"user-alice",
		kw.ID,
		"workspace_schedule",
		"sess-sched-123",
		[]WorkspaceAction{
			{
				Type: "create_task",
				Task: &WorkspaceActionTask{
					ProjectID: "proj-alice",
					Title:     "[Security] gh-action 脆弱性対応",
					Status:    "needs_attention",
					Priority:  "high",
				},
			},
		},
	)
	if len(createRes) != 1 || createRes[0].Status != "applied" {
		t.Fatalf("expected create_task applied, got %+v", createRes)
	}
	var createdTask store.Task
	for _, tk := range fs.tasks {
		if tk.Title == "[Security] gh-action 脆弱性対応" {
			createdTask = tk
			break
		}
	}
	if createdTask.ID == "" {
		t.Fatalf("created task not found in store")
	}
	if createdTask.ActiveSessionID != "sess-sched-123" {
		t.Fatalf("expected ActiveSessionID=sess-sched-123, got %q", createdTask.ActiveSessionID)
	}
	if strings.TrimSpace(createdTask.AutomationNote) == "" {
		t.Fatalf("expected non-empty fallback AutomationNote for needs_attention task")
	}

	// 2. update_task moving existing task to needs_attention links sourceSessionID & populates fallback note
	updateRes := srv.executeWorkspaceActionsWithSession(
		context.Background(),
		"user-alice",
		kw.ID,
		"workspace_auto",
		"sess-auto-456",
		[]WorkspaceAction{
			{
				Type:   "update_task",
				TaskID: "task-existing",
				Task: &WorkspaceActionTask{
					Status: "needs_attention",
				},
			},
		},
	)
	if len(updateRes) != 1 || updateRes[0].Status != "applied" {
		t.Fatalf("expected update_task applied, got %+v", updateRes)
	}
	updated := fs.tasks["task-existing"]
	if updated.ActiveSessionID != "sess-auto-456" {
		t.Fatalf("expected updated ActiveSessionID=sess-auto-456, got %q", updated.ActiveSessionID)
	}
	if strings.TrimSpace(updated.AutomationNote) == "" {
		t.Fatalf("expected non-empty fallback AutomationNote on needs_attention update")
	}
}

func TestWorkspaceAutopilotKanbanContextAndDeduplication(t *testing.T) {
	// 1. Autonomous hint (used by schedules & autonomous runs) must include existing open Kanban tasks
	//    (with id, project_id, status, labels, description/note snippets) and deduplication / update_task guidance.
	kw := store.KanbanWorkspace{
		ID:          "kw-dedupe",
		OwnerUserID: "user-alice",
		Name:        "セキュリティ運用",
		ProjectIDs:  []string{"proj-alice"},
	}
	proj := store.Project{ID: "proj-alice", Name: "Web App", RepoPath: "/work/app"}
	openTasks := []store.Task{
		{
			ID:             "task-cve-1",
			ProjectID:      "proj-alice",
			Title:          "[Security] CVE-2026-1234 in golang.org/x/net",
			Description:    "golang.org/x/net の既知脆弱性。v0.38.0 以降への更新が必要。",
			Status:         "in_review",
			Priority:       "high",
			Labels:         []string{"kind:vuln", "review:triage"},
			AutomationNote: "初回検知: govulncheck で検出",
		},
	}

	hint := appendAutonomousKanbanHint("依存関係の脆弱性を確認してください", kw, &proj, []store.Project{proj}, openTasks)
	for _, want := range []string{
		"task-cve-1",
		"CVE-2026-1234",
		"kind:vuln",
		"v0.38.0",
		"初回検知",
		"update_task",
		"重複",
	} {
		if !strings.Contains(hint, want) {
			t.Fatalf("expected autonomous kanban hint to contain %q, got:\n%s", want, hint)
		}
	}

	// 2. Workspace chat prompt must include task contents (labels, description, automation_note) and dedupe instructions.
	chatPrompt := buildWorkspaceChatPrompt(kw, []store.Project{proj}, nil, openTasks, "脆弱性チェックして")
	for _, want := range []string{
		"task-cve-1",
		"proj-alice",
		"kind:vuln",
		"v0.38.0",
		"重複",
	} {
		if !strings.Contains(chatPrompt, want) {
			t.Fatalf("expected workspace chat prompt to contain %q, got:\n%s", want, chatPrompt)
		}
	}

	// 3. Server-side create_task guard must deduplicate against existing open tasks in the same project
	//    (case/whitespace-normalized title) and within the same action batch, while allowing re-creation if closed.
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	srv.resources = fs
	fs.kanbanWorkspaces[kw.ID] = kw
	fs.tasks["task-cve-1"] = store.Task{
		ID:             "task-cve-1",
		OwnerUserID:    "user-alice",
		ProjectID:      "proj-alice",
		Title:          "[Security] CVE-2026-1234 in golang.org/x/net",
		Description:    "初回説明",
		Status:         "in_review",
		Priority:       "high",
		Labels:         []string{"kind:vuln"},
		AutomationNote: "初回検知",
	}
	fs.tasks["task-closed"] = store.Task{
		ID:          "task-closed",
		OwnerUserID: "user-alice",
		ProjectID:   "proj-alice",
		Title:       "完了済みの監視アラート",
		Status:      "done",
		Priority:    "medium",
	}

	results := srv.executeWorkspaceActionsWithSession(
		context.Background(),
		"user-alice",
		kw.ID,
		"workspace_schedule",
		"sess-sched-dedupe",
		[]WorkspaceAction{
			// Duplicate of existing open task (different spacing/casing) -> must update existing, NOT create new
			{
				Type: "create_task",
				Task: &WorkspaceActionTask{
					ProjectID:      "proj-alice",
					Title:          "  [security]   CVE-2026-1234 in golang.org/x/net ",
					Status:         "in_review",
					Priority:       "urgent",
					Labels:         []string{"severity:critical"},
					AutomationNote: "再検知: 未対応のまま残存",
				},
			},
			// Same title as a DONE task -> should be allowed to create a new task
			{
				Type: "create_task",
				Task: &WorkspaceActionTask{
					ProjectID: "proj-alice",
					Title:     "完了済みの監視アラート",
					Status:    "in_review",
					Priority:  "high",
				},
			},
			// Duplicate within the same batch -> must NOT create a second card
			{
				Type: "create_task",
				Task: &WorkspaceActionTask{
					ProjectID:      "proj-alice",
					Title:          "完了済みの監視アラート",
					Status:         "in_review",
					Priority:       "high",
					AutomationNote: "同一バッチでの追記",
				},
			},
		},
	)
	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %d: %+v", len(results), results)
	}
	for i, r := range results {
		if r.Status != "applied" {
			t.Fatalf("result[%d] expected applied, got %+v", i, r)
		}
	}
	if !strings.Contains(results[0].Summary, "重複") {
		t.Fatalf("expected result[0] summary to note deduplication, got %q", results[0].Summary)
	}

	// Total tasks for proj-alice should be 4: seeded task-alice, task-cve-1 (updated), task-closed (done), and 1 newly created task.
	aliceTaskCount := 0
	var reopenedTask store.Task
	for _, tk := range fs.tasks {
		if tk.ProjectID == "proj-alice" {
			aliceTaskCount++
			if tk.Title == "完了済みの監視アラート" && tk.Status != "done" {
				reopenedTask = tk
			}
		}
	}
	if aliceTaskCount != 4 {
		t.Fatalf("expected 4 total tasks (no duplicates), got %d: %+v", aliceTaskCount, fs.tasks)
	}
	if !strings.Contains(reopenedTask.AutomationNote, "同一バッチでの追記") {
		t.Fatalf("expected same-batch duplicate create_task to update the newly created task, got %+v", reopenedTask)
	}
	updatedCVE := fs.tasks["task-cve-1"]
	if !strings.Contains(updatedCVE.AutomationNote, "再検知") {
		t.Fatalf("expected existing task automation_note updated, got %q", updatedCVE.AutomationNote)
	}
	if updatedCVE.ActiveSessionID != "sess-sched-dedupe" {
		t.Fatalf("expected existing task ActiveSessionID linked to latest session, got %q", updatedCVE.ActiveSessionID)
	}
	hasSeverityLabel := false
	hasVulnLabel := false
	for _, l := range updatedCVE.Labels {
		if l == "severity:critical" {
			hasSeverityLabel = true
		}
		if l == "kind:vuln" {
			hasVulnLabel = true
		}
	}
	if !hasVulnLabel || !hasSeverityLabel {
		t.Fatalf("expected labels merged without losing existing ones, got %+v", updatedCVE.Labels)
	}

	// 4. listWorkspaceOpenKanbanTasks excludes closed tasks and prioritizes focus project tasks.
	fs.projects["proj-alice-2"] = store.Project{ID: "proj-alice-2", OwnerUserID: "user-alice", Name: "API"}
	kwMulti := store.KanbanWorkspace{
		ID:          "kw-multi",
		OwnerUserID: "user-alice",
		Name:        "Multi",
		ProjectIDs:  []string{"proj-alice", "proj-alice-2"},
	}
	fs.tasks["task-p2"] = store.Task{
		ID:          "task-p2",
		OwnerUserID: "user-alice",
		ProjectID:   "proj-alice-2",
		Title:       "API task",
		Status:      "todo",
	}
	listed := srv.listWorkspaceOpenKanbanTasks(context.Background(), "user-alice", kwMulti, nil, "proj-alice-2")
	for _, tk := range listed {
		if tk.ID == "task-closed" {
			t.Fatalf("closed task must not be included in open kanban tasks")
		}
	}
	if len(listed) == 0 || listed[0].ID != "task-p2" {
		t.Fatalf("expected focus project task first, got %+v", listed)
	}
}

// @owasp OWASP-A01-22, ASVS-V08-14
func TestWorkspaceScopeEnforcementBlocksOutOfScopeWorkDirAndPrompts(t *testing.T) {
	// 1. Strict project/workspace workdir selection must NEVER fall back to parent ag.AllowedRoots
	// when workspace projects exist, preventing agents from scanning sibling repos outside the workspace.
	ag := store.Agent{
		ID:           "ag-a",
		Name:         "dev-box",
		Providers:    []string{"claude", "agy"},
		AllowedRoots: []string{"/home/dev/workspace"},
	}
	missingProj := store.Project{
		ID:       "proj-missing",
		Name:     "Target App",
		AgentID:  "ag-a",
		RepoPath: "/home/dev/workspace/target-app",
	}
	otherExistingProj := store.Project{
		ID:       "proj-other-in-ws",
		Name:     "Sibling In WS",
		AgentID:  "ag-a",
		RepoPath: "/home/dev/workspace/sibling-in-ws",
	}
	parentOnlyExists := func(dir string) bool {
		return dir == "/home/dev/workspace"
	}
	if got := selectStrictWorkspaceWorkDir(ag, &missingProj, []store.Project{missingProj}, parentOnlyExists); got != "" {
		t.Fatalf("selectStrictWorkspaceWorkDir must NOT fall back to parent allowed root when target project dir is missing, got %q", got)
	}
	// When a specific primary project is targeted (e.g. per_project schedule), it must NOT fall back to a different project either.
	siblingExists := func(dir string) bool {
		return dir == "/home/dev/workspace/sibling-in-ws" || dir == "/home/dev/workspace"
	}
	if got := selectStrictWorkspaceWorkDir(ag, &missingProj, nil, siblingExists); got != "" {
		t.Fatalf("selectStrictWorkspaceWorkDir for single project must return empty when project dir is missing, got %q", got)
	}
	// When workspace-wide run has no single primary project (proj == nil), it may select an existing matched project,
	// but still never falls back to parent allowed root.
	if got := selectStrictWorkspaceWorkDir(ag, nil, []store.Project{missingProj, otherExistingProj}, siblingExists); got != "/home/dev/workspace/sibling-in-ws" {
		t.Fatalf("expected existing matched project dir, got %q", got)
	}

	// 2. buildWorkspaceChatPrompt must explicitly forbid reading/scanning/reporting projects outside the workspace.
	kw := store.KanbanWorkspace{
		ID:          "kw-sec",
		OwnerUserID: "user-alice",
		Name:        "Security Ops",
		ProjectIDs:  []string{missingProj.ID},
	}
	chatPrompt := buildWorkspaceChatPrompt(kw, []store.Project{missingProj}, []store.Agent{ag}, nil, "脆弱性検査して")
	for _, want := range []string{
		"スコープ厳守",
		"Workspace 外",
		"/home/dev/workspace/target-app",
		"kanban_workspace_id",
	} {
		if !strings.Contains(chatPrompt, want) {
			t.Fatalf("expected buildWorkspaceChatPrompt to contain %q, got:\n%s", want, chatPrompt)
		}
	}

	// 3. appendAutonomousKanbanHint must include target project path(s) and strict out-of-scope prohibition.
	hintSingle := appendAutonomousKanbanHint("脆弱性調査", kw, &missingProj, []store.Project{missingProj}, nil)
	for _, want := range []string{
		"スコープ厳守",
		"Target App",
		"/home/dev/workspace/target-app",
		"Workspace 外",
	} {
		if !strings.Contains(hintSingle, want) {
			t.Fatalf("expected appendAutonomousKanbanHint(single) to contain %q, got:\n%s", want, hintSingle)
		}
	}
	hintMulti := appendAutonomousKanbanHint("全体監視", kw, nil, []store.Project{missingProj, otherExistingProj}, nil)
	for _, want := range []string{
		"/home/dev/workspace/target-app",
		"/home/dev/workspace/sibling-in-ws",
		"スコープ厳守",
	} {
		if !strings.Contains(hintMulti, want) {
			t.Fatalf("expected appendAutonomousKanbanHint(multi) to contain %q, got:\n%s", want, hintMulti)
		}
	}

	// 4. MCP list_projects with kanban_workspace_id returns ONLY projects inside that workspace.
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	srv.resources = fs
	fs.projects["proj-in-ws"] = store.Project{ID: "proj-in-ws", OwnerUserID: "user-alice", Name: "In Workspace", RepoPath: "/home/dev/workspace/in-ws"}
	fs.projects["proj-outside-ws"] = store.Project{ID: "proj-outside-ws", OwnerUserID: "user-alice", Name: "Outside Workspace", RepoPath: "/home/dev/workspace/outside-ws"}
	fs.kanbanWorkspaces["kw-sec"] = store.KanbanWorkspace{
		ID:          "kw-sec",
		OwnerUserID: "user-alice",
		Name:        "Security Ops",
		ProjectIDs:  []string{"proj-in-ws"},
	}
	fs.kanbanWorkspaces["kw-bob"] = store.KanbanWorkspace{
		ID:          "kw-bob",
		OwnerUserID: "user-bob",
		Name:        "Bob WS",
		ProjectIDs:  []string{"proj-bob"},
	}

	authed := srv.authedMux()
	callMCP := func(body string) string {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/mcp", bytes.NewBufferString(body))
		req = req.WithContext(auth.WithPrincipal(req.Context(), alicePrincipal()))
		rec := httptest.NewRecorder()
		authed.ServeHTTP(rec, req)
		return rec.Body.String()
	}

	scopedBody := callMCP(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_projects","arguments":{"kanban_workspace_id":"kw-sec"}}}`)
	if !strings.Contains(scopedBody, "proj-in-ws") || strings.Contains(scopedBody, "proj-outside-ws") {
		t.Fatalf("expected MCP list_projects(kanban_workspace_id=kw-sec) to return only proj-in-ws, got: %s", scopedBody)
	}

	crossTenantBody := callMCP(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_projects","arguments":{"kanban_workspace_id":"kw-bob"}}}`)
	if !strings.Contains(crossTenantBody, `"error"`) {
		t.Fatalf("expected MCP list_projects with another user's kanban_workspace_id to fail, got: %s", crossTenantBody)
	}
}

func TestWorkspaceAutopilotPromptsIncludeDoneCompletionGuidance(t *testing.T) {
	kw := store.KanbanWorkspace{
		ID:          "kw-done-guide",
		OwnerUserID: "user-alice",
		Name:        "Ops",
		ProjectIDs:  []string{"proj-alice"},
	}
	proj := store.Project{ID: "proj-alice", Name: "Web App", RepoPath: "/work/app"}
	openTasks := []store.Task{
		{
			ID:        "task-open-1",
			ProjectID: "proj-alice",
			Title:     "依存更新タスク",
			Status:    "in_progress",
			Priority:  "medium",
			DecisionBrief: store.TaskDecisionBrief{
				CompletionCriteria: []string{"go.mod のパッチ更新とテスト合格"},
			},
		},
	}

	chatPrompt := buildWorkspaceChatPrompt(kw, []store.Project{proj}, nil, openTasks, "状況確認して")
	for _, want := range []string{
		`"status": "done"`,
		"update_task",
		"完了条件",
		"completion_criteria",
		"go.mod のパッチ更新とテスト合格",
		"route:followup",
		"parent_task_id",
	} {
		if !strings.Contains(chatPrompt, want) {
			t.Fatalf("expected buildWorkspaceChatPrompt to contain %q, got:\n%s", want, chatPrompt)
		}
	}

	autoHint := appendAutonomousKanbanHint("定期チェックを実行してください", kw, &proj, []store.Project{proj}, openTasks)
	for _, want := range []string{
		`"status":"done"`,
		"update_task",
		"完了条件",
		"completion_criteria",
		"go.mod のパッチ更新とテスト合格",
		"route:followup",
		"parent_task_id",
	} {
		if !strings.Contains(autoHint, want) {
			t.Fatalf("expected appendAutonomousKanbanHint to contain %q, got:\n%s", want, autoHint)
		}
	}
}

func TestWorkspaceActionsPersistCompletionCriteriaAndFollowUpTasks(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	srv.resources = fs

	fs.projects["proj-alice"] = store.Project{
		ID:          "proj-alice",
		OwnerUserID: "user-alice",
		Name:        "App",
		RepoPath:    "/work/app",
	}
	fs.kanbanWorkspaces["kw-1"] = store.KanbanWorkspace{
		ID:          "kw-1",
		OwnerUserID: "user-alice",
		Name:        "Ops",
		ProjectIDs:  []string{"proj-alice"},
	}
	fs.tasks["task-main"] = store.Task{
		ID:          "task-main",
		OwnerUserID: "user-alice",
		ProjectID:   "proj-alice",
		Title:       "脆弱性パッチ適用",
		Status:      "in_progress",
		Priority:    "high",
	}

	actions := []WorkspaceAction{
		// 1. Update main task (omitting task_id -> falls back to boundTaskID) with completion criteria & status=done
		{
			Type: "update_task",
			Task: &WorkspaceActionTask{
				Status:             "done",
				AutomationNote:     "パッチ適用とユニットテスト完了。残件は別タスクへ切り出し。",
				CompletionCriteria: []string{"パッチバージョンへ更新", "ユニットテスト合格"},
				DecisionBrief: &store.TaskDecisionBrief{
					ChecksCompleted: []string{"パッチバージョンへ更新", "ユニットテスト合格"},
				},
			},
		},
		// 2. Create separate follow-up task with its own completion_criteria
		{
			Type: "create_task",
			Task: &WorkspaceActionTask{
				ProjectID:          "proj-alice",
				Title:              "残件: ステージング環境での負荷試験",
				Status:             "todo",
				Priority:           "medium",
				ParentTaskID:       "task-main",
				Labels:             []string{"route:followup"},
				CompletionCriteria: []string{"ステージング負荷試験でエラー率 0% を確認"},
			},
		},
	}

	results := srv.executeWorkspaceActionsForSession(context.Background(), "user-alice", "kw-1", "workspace_auto", "sess-auto-1", "task-main", actions)
	if len(results) != 2 || results[0].Status != "applied" || results[1].Status != "applied" {
		t.Fatalf("expected both actions applied, got %+v", results)
	}

	mainTask := fs.tasks["task-main"]
	if mainTask.Status != "done" {
		t.Fatalf("expected task-main status=done, got %q", mainTask.Status)
	}
	if len(mainTask.DecisionBrief.CompletionCriteria) != 2 || len(mainTask.DecisionBrief.ChecksCompleted) != 2 {
		t.Fatalf("expected completion_criteria & checks_completed persisted on task-main, got %+v", mainTask.DecisionBrief)
	}

	var followUp *store.Task
	for id, tk := range fs.tasks {
		if id != "task-main" && tk.ParentTaskID == "task-main" {
			cp := tk
			followUp = &cp
			break
		}
	}
	if followUp == nil {
		t.Fatalf("expected follow-up task linked to task-main, tasks=%+v", fs.tasks)
	}
	if len(followUp.DecisionBrief.CompletionCriteria) != 1 || followUp.DecisionBrief.CompletionCriteria[0] != "ステージング負荷試験でエラー率 0% を確認" {
		t.Fatalf("expected follow-up completion_criteria persisted, got %+v", followUp.DecisionBrief.CompletionCriteria)
	}
}

func TestMCPCreateAndUpdateTaskCompletionCriteria(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	srv.resources = fs
	fs.projects["proj-alice"] = store.Project{
		ID:          "proj-alice",
		OwnerUserID: "user-alice",
		Name:        "App",
		RepoPath:    "/work/app",
	}

	authed := srv.authedMux()
	callMCP := func(body string) string {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/mcp", bytes.NewBufferString(body))
		req = req.WithContext(auth.WithPrincipal(req.Context(), alicePrincipal()))
		rec := httptest.NewRecorder()
		authed.ServeHTTP(rec, req)
		return rec.Body.String()
	}

	toolsList := callMCP(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if !strings.Contains(toolsList, "completion_criteria") {
		t.Fatalf("expected MCP tools/list to expose completion_criteria, got: %s", toolsList)
	}

	createBody := callMCP(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"create_task","arguments":{"project_id":"proj-alice","title":"API修正","status":"in_progress","completion_criteria":["エンドポイント修正","テスト合格"]}}}`)
	if strings.Contains(createBody, `"error"`) {
		t.Fatalf("MCP create_task failed: %s", createBody)
	}
	var createdTask store.Task
	for _, tk := range fs.tasks {
		if tk.Title == "API修正" {
			createdTask = tk
			break
		}
	}
	if len(createdTask.DecisionBrief.CompletionCriteria) != 2 {
		t.Fatalf("expected MCP create_task to persist 2 completion_criteria, got %+v", createdTask.DecisionBrief)
	}

	updateBody := callMCP(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"update_task","arguments":{"task_id":"` + createdTask.ID + `","status":"done","completion_criteria":["エンドポイント修正","テスト合格","ドキュメント更新"],"automation_note":"完了条件を達成"}}}`)
	if strings.Contains(updateBody, `"error"`) {
		t.Fatalf("MCP update_task failed: %s", updateBody)
	}
	updated := fs.tasks[createdTask.ID]
	if updated.Status != "done" || len(updated.DecisionBrief.CompletionCriteria) != 3 {
		t.Fatalf("expected MCP update_task to set status=done and 3 completion_criteria, got %+v", updated)
	}
}
