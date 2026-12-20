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

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/store"
)

type recordingSkillSyncRPC struct {
	mu    sync.Mutex
	calls []struct {
		userID  string
		agentID string
		method  string
		params  hub.GitSyncWorkspaceSkillParams
	}
	errByAgent map[string]error
}

func (r *recordingSkillSyncRPC) Call(_ context.Context, userID, agentID, method string, params any, out any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if method != "git.sync_workspace_skill" {
		return nil
	}
	p, _ := params.(hub.GitSyncWorkspaceSkillParams)
	r.calls = append(r.calls, struct {
		userID  string
		agentID string
		method  string
		params  hub.GitSyncWorkspaceSkillParams
	}{userID: userID, agentID: agentID, method: method, params: p})
	if r.errByAgent != nil {
		if err, ok := r.errByAgent[agentID]; ok {
			return err
		}
	}
	if res, ok := out.(*hub.GitSyncWorkspaceSkillResult); ok {
		status := "synced"
		if p.Remove {
			status = "removed"
		}
		*res = hub.GitSyncWorkspaceSkillResult{
			Status:     status,
			SkillName:  p.SkillName,
			SkillPath:  ".agents/skills/" + p.SkillName + "/SKILL.md",
			SyncMode:   p.SyncMode,
			Branch:     "main",
			CommitHash: "1234567890abcdef",
		}
	}
	return nil
}

func TestKanbanWorkspaceCreateAutoCommitsSkillAndCleansRemovedProjects(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	fs.projects["proj-alice"] = store.Project{
		ID:            "proj-alice",
		OwnerUserID:   "user-alice",
		AgentID:       "agent-alice",
		Name:          "infra-k8s",
		RepoPath:      "/work/infra-k8s",
		RepoURL:       "https://github.com/acme/infra-k8s.git",
		DefaultBranch: "main",
	}
	fs.projects["proj-alice-2"] = store.Project{
		ID:            "proj-alice-2",
		OwnerUserID:   "user-alice",
		AgentID:       "agent-alice",
		Name:          "vibe-planet",
		RepoPath:      "/work/vibe-planet",
		RepoURL:       "https://github.com/acme/vibe-planet.git",
		DefaultBranch: "main",
	}
	rpc := &recordingSkillSyncRPC{}
	srv.resources = fs
	srv.rpc = rpc

	authed := srv.authedMux()
	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req = req.WithContext(auth.WithPrincipal(req.Context(), alicePrincipal()))
		rec := httptest.NewRecorder()
		authed.ServeHTTP(rec, req)
		return rec
	}

	// 1. Create workspace with auto_commit enabled across 2 projects
	recCreate := doReq(http.MethodPost, "/api/v1/kanban/workspaces", `{
		"name": "Production Infra Ops",
		"description": "統合インフラ運用ボード",
		"project_ids": ["proj-alice", "proj-alice-2"],
		"default_sort": "priority",
		"columns": [
			{"id": "needs_attention", "label": "異常・ロールバック", "cel": "status == \"needs_attention\" || agent_status in [\"failed\", \"cancelled\"]", "color": "rose"},
			{"id": "in_review", "label": "確認・レビュー待ち", "cel": "status == \"in_review\" || agent_status == \"waiting_permission\"", "color": "amber"},
			{"id": "done", "label": "完了", "cel": "status == \"done\"", "color": "emerald"}
		],
		"label_catalog": [
			{"name": "kind:vuln", "group": "kind", "color": "rose", "description": "脆弱性対応", "exclusive": true, "enabled": true},
			{"name": "review:pre-update", "group": "review", "color": "amber", "description": "更新前レビュー", "exclusive": true, "enabled": true}
		],
		"skill_config": {
			"enabled": true,
			"auto_commit": true,
			"sync_mode": "commit",
			"rules": [
				{"id": "infra-vuln", "name": "脆弱性対応", "match_cel": "\"kind:vuln\" in labels", "guidance": "更新前に必ず review:pre-update で承認を得ること", "enabled": true}
			]
		}
	}`)
	if recCreate.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d body=%s", recCreate.Code, recCreate.Body.String())
	}
	var created store.KanbanWorkspace
	if err := json.Unmarshal(recCreate.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created workspace: %v", err)
	}
	if created.DefaultSort != "priority" {
		t.Fatalf("DefaultSort = %q, want priority", created.DefaultSort)
	}
	if created.SyncState.SkillName != "vp-kanban-production-infra-ops" {
		t.Fatalf("SyncState.SkillName = %q, want vp-kanban-production-infra-ops", created.SyncState.SkillName)
	}
	if len(created.SyncState.Repos) != 2 {
		t.Fatalf("expected 2 synced repos, got %+v", created.SyncState.Repos)
	}
	if len(rpc.calls) != 2 {
		t.Fatalf("expected 2 RPC calls, got %d", len(rpc.calls))
	}
	for _, c := range rpc.calls {
		if c.params.SkillName != "vp-kanban-production-infra-ops" || c.params.Remove {
			t.Fatalf("unexpected create RPC call: %+v", c.params)
		}
		if !strings.Contains(c.params.Content, "[Workspace: Production Infra Ops]") || !strings.Contains(c.params.Content, "`review:pre-update`") {
			t.Fatalf("rendered skill missing expected content: %s", c.params.Content)
		}
	}

	// 2. Update workspace: remove proj-alice-2 & rename skill slug -> proj-alice-2 gets Remove=true
	rpc.calls = nil
	recUpdate := doReq(http.MethodPut, "/api/v1/kanban/workspaces/"+created.ID, `{
		"project_ids": ["proj-alice"],
		"skill_config": {
			"enabled": true,
			"skill_slug": "ops-core",
			"auto_commit": true,
			"sync_mode": "commit",
			"rules": [
				{"id": "infra-vuln", "name": "脆弱性対応", "match_cel": "\"kind:vuln\" in labels", "guidance": "updated", "enabled": true}
			]
		}
	}`)
	if recUpdate.Code != http.StatusOK {
		t.Fatalf("expected 200 on update, got %d body=%s", recUpdate.Code, recUpdate.Body.String())
	}
	var sawSync, sawRemove bool
	for _, c := range rpc.calls {
		if c.params.RepoPath == "/work/infra-k8s" && !c.params.Remove && c.params.SkillName == "vp-kanban-ops-core" {
			sawSync = true
		}
		if c.params.RepoPath == "/work/vibe-planet" && c.params.Remove {
			sawRemove = true
		}
	}
	if !sawSync || !sawRemove {
		t.Fatalf("expected sync for proj-alice and remove for proj-alice-2, got calls=%+v", rpc.calls)
	}

	// 3. Invalid skill rule CEL or invalid sync_mode rejected with 400
	recBadMode := doReq(http.MethodPut, "/api/v1/kanban/workspaces/"+created.ID, `{"skill_config":{"enabled":true,"sync_mode":"evil_mode"}}`)
	if recBadMode.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid sync_mode, got %d", recBadMode.Code)
	}
	recBadCEL := doReq(http.MethodPut, "/api/v1/kanban/workspaces/"+created.ID, `{"skill_config":{"enabled":true,"rules":[{"id":"r1","name":"bad","match_cel":"invalid ===","enabled":true}]}}`)
	if recBadCEL.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid rule match_cel, got %d", recBadCEL.Code)
	}
}

// @owasp OWASP-A01-02, OWASP-A01-07, OWASP-A01-19, ASVS-V04-02, ASVS-V08-05, ASVS-V08-06, ASVS-V08-12
func TestSyncKanbanWorkspaceSkillsScopeAndTenantIsolation(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	fs.projects["proj-alice"] = store.Project{
		ID:          "proj-alice",
		OwnerUserID: "user-alice",
		AgentID:     "agent-alice",
		Name:        "infra-alice",
		RepoPath:    "/work/infra-alice",
	}
	fs.kanbanWorkspaces["kw-alice"] = store.KanbanWorkspace{
		ID:          "kw-alice",
		OwnerUserID: "user-alice",
		Name:        "Alice Infra",
		ProjectIDs:  []string{"proj-alice"},
		SkillConfig: store.KanbanSkillConfig{Enabled: true, SyncMode: "commit"},
	}
	fs.kanbanWorkspaces["kw-bob"] = store.KanbanWorkspace{
		ID:          "kw-bob",
		OwnerUserID: "user-bob",
		Name:        "Bob Infra",
		ProjectIDs:  []string{"proj-bob"},
		SkillConfig: store.KanbanSkillConfig{Enabled: true, SyncMode: "commit"},
	}
	rpc := &recordingSkillSyncRPC{}
	srv.resources = fs
	srv.rpc = rpc

	authed := srv.authedMux()

	// 1. PAT with only tasks:write (no workspace:write) is rejected with 403 on sync-skills
	tasksOnlyPAT := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "pat",
		Scopes:     []string{"tasks:write"},
	}
	req403 := httptest.NewRequest(http.MethodPost, "/api/v1/kanban/workspaces/kw-alice/sync-skills", bytes.NewBufferString(`{}`))
	req403 = req403.WithContext(auth.WithPrincipal(req403.Context(), tasksOnlyPAT))
	rec403 := httptest.NewRecorder()
	authed.ServeHTTP(rec403, req403)
	if rec403.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for tasks:write-only PAT on sync-skills, got %d body=%s", rec403.Code, rec403.Body.String())
	}

	// 2. PAT with only tasks:write creating workspace with auto_commit=true must NOT invoke agent RPC
	reqNoEsc := httptest.NewRequest(http.MethodPost, "/api/v1/kanban/workspaces", bytes.NewBufferString(`{
		"name": "No Escalation",
		"project_ids": ["proj-alice"],
		"skill_config": {"enabled": true, "auto_commit": true, "sync_mode": "commit"}
	}`))
	reqNoEsc = reqNoEsc.WithContext(auth.WithPrincipal(reqNoEsc.Context(), tasksOnlyPAT))
	recNoEsc := httptest.NewRecorder()
	authed.ServeHTTP(recNoEsc, reqNoEsc)
	if recNoEsc.Code != http.StatusCreated {
		t.Fatalf("expected 201 saving workspace config, got %d body=%s", recNoEsc.Code, recNoEsc.Body.String())
	}
	if len(rpc.calls) != 0 {
		t.Fatalf("expected zero agent RPC calls without workspace:write scope, got %d", len(rpc.calls))
	}

	// 3. Cross-tenant sync-skills (Alice -> Bob's workspace) returns 404 and performs no RPC
	reqCross := httptest.NewRequest(http.MethodPost, "/api/v1/kanban/workspaces/kw-bob/sync-skills", bytes.NewBufferString(`{}`))
	reqCross = reqCross.WithContext(auth.WithPrincipal(reqCross.Context(), alicePrincipal()))
	recCross := httptest.NewRecorder()
	authed.ServeHTTP(recCross, reqCross)
	if recCross.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-tenant sync-skills, got %d body=%s", recCross.Code, recCross.Body.String())
	}
	if len(rpc.calls) != 0 {
		t.Fatalf("expected zero RPC calls for cross-tenant sync, got %d", len(rpc.calls))
	}

	// 4. PAT with BOTH tasks:write and workspace:write succeeds on own workspace
	bothScopesPAT := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "pat",
		Scopes:     []string{"tasks:write", "workspace:write"},
	}
	reqOK := httptest.NewRequest(http.MethodPost, "/api/v1/kanban/workspaces/kw-alice/sync-skills", bytes.NewBufferString(`{}`))
	reqOK = reqOK.WithContext(auth.WithPrincipal(reqOK.Context(), bothScopesPAT))
	recOK := httptest.NewRecorder()
	authed.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200 with tasks:write+workspace:write, got %d body=%s", recOK.Code, recOK.Body.String())
	}
	if len(rpc.calls) != 1 || rpc.calls[0].params.SkillName != "vp-kanban-alice-infra" {
		t.Fatalf("unexpected RPC calls: %+v", rpc.calls)
	}
}

// @owasp OWASP-A01-02, OWASP-A01-07, OWASP-A01-19, ASVS-V04-02, ASVS-V08-05, ASVS-V08-06, ASVS-V08-12
func TestMCPCreateAndUpdateTaskLabelsParentAndTenantIsolation(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	srv.resources = fs

	callMCP := func(principal auth.Principal, tool string, args map[string]any) struct {
		Result map[string]any `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	} {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "tools/call",
			"params":  map[string]any{"name": tool, "arguments": args},
		})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/mcp", bytes.NewReader(payload))
		req = req.WithContext(auth.WithPrincipal(req.Context(), principal))
		rec := httptest.NewRecorder()
		srv.handleMCP(rec, req)
		var resp struct {
			Result map[string]any `json:"result"`
			Error  *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode MCP response: %v", err)
		}
		return resp
	}

	// 1. create_task rejects cross-tenant parent_task_id
	badParent := callMCP(alicePrincipal(), "create_task", map[string]any{
		"project_id":     "proj-alice",
		"title":          "Rollback follow-up",
		"parent_task_id": "task-bob",
		"labels":         []string{"route:rollback"},
	})
	if badParent.Error == nil {
		t.Fatalf("expected cross-tenant parent_task_id error, got %+v", badParent.Result)
	}

	// 2. create_task accepts labels & own parent_task_id
	okCreate := callMCP(alicePrincipal(), "create_task", map[string]any{
		"project_id":     "proj-alice",
		"title":          "Rollback follow-up",
		"status":         "needs_attention",
		"priority":       "urgent",
		"parent_task_id": "task-alice",
		"labels":         []string{"kind:vuln", "route:rollback"},
	})
	if okCreate.Error != nil {
		t.Fatalf("create_task with labels & parent failed: %+v", okCreate.Error)
	}

	// 3. update_task rejects cross-tenant task_id and missing tasks:write scope
	readOnlyMCP := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "pat",
		Scopes:     []string{"mcp:access"},
	}
	noScope := callMCP(readOnlyMCP, "update_task", map[string]any{"task_id": "task-alice", "status": "in_review"})
	if noScope.Error == nil || noScope.Error.Code != -32001 {
		t.Fatalf("expected -32001 without tasks:write, got %+v", noScope.Error)
	}
	crossUpdate := callMCP(alicePrincipal(), "update_task", map[string]any{"task_id": "task-bob", "status": "in_review"})
	if crossUpdate.Error == nil {
		t.Fatalf("expected cross-tenant update_task error, got %+v", crossUpdate.Result)
	}

	// 4. update_task swaps labels (add_labels / remove_labels) and updates status
	fs.tasks["task-alice"] = store.Task{
		ID:          "task-alice",
		OwnerUserID: "user-alice",
		ProjectID:   "proj-alice",
		Title:       "Patch CVE-2026-9999",
		Status:      "in_progress",
		Priority:    "high",
		Labels:      []string{"kind:vuln", "phase:investigating"},
	}
	okUpdate := callMCP(alicePrincipal(), "update_task", map[string]any{
		"task_id":         "task-alice",
		"status":          "in_review",
		"remove_labels":   []string{"phase:investigating"},
		"add_labels":      []string{"review:pre-update"},
		"automation_note": "影響調査完了。更新前レビュー待ち",
	})
	if okUpdate.Error != nil {
		t.Fatalf("update_task failed: %+v", okUpdate.Error)
	}
	updated := fs.tasks["task-alice"]
	if updated.Status != "in_review" || updated.AutomationNote != "影響調査完了。更新前レビュー待ち" {
		t.Fatalf("unexpected updated task: %+v", updated)
	}
	joined := strings.Join(updated.Labels, ",")
	if strings.Contains(joined, "phase:investigating") || !strings.Contains(joined, "review:pre-update") || !strings.Contains(joined, "kind:vuln") {
		t.Fatalf("unexpected updated labels: %v", updated.Labels)
	}
}
