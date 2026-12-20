package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/store"
)

type fakeTenantResourceStore struct {
	mu               sync.RWMutex
	agents           map[string]store.Agent
	projects         map[string]store.Project
	workspaces       map[string]store.Workspace
	sessions         map[string]store.AgentSession
	tasks            map[string]store.Task
	kanbanWorkspaces map[string]store.KanbanWorkspace

	updateProjectCalls int
	createTaskCalls    int
	updateTaskCalls    int
	createCommentCalls int
	nextTaskSeq        int
	nextKWSeq          int
}

func newFakeTenantResourceStore() *fakeTenantResourceStore {
	return &fakeTenantResourceStore{
		kanbanWorkspaces: map[string]store.KanbanWorkspace{},
		agents: map[string]store.Agent{
			"agent-alice": {ID: "agent-alice", OwnerUserID: "user-alice", Name: "Alice Devbox"},
			"agent-bob":   {ID: "agent-bob", OwnerUserID: "user-bob", Name: "Bob Devbox"},
		},
		projects: map[string]store.Project{
			"proj-alice": {ID: "proj-alice", OwnerUserID: "user-alice", AgentID: "agent-alice", Name: "Alice Repo"},
			"proj-bob":   {ID: "proj-bob", OwnerUserID: "user-bob", AgentID: "agent-bob", Name: "Bob Repo"},
		},
		workspaces: map[string]store.Workspace{
			"ws-alice": {ID: "ws-alice", OwnerUserID: "user-alice", ProjectID: "proj-alice", AgentID: "agent-alice", Name: "Alice WS"},
			"ws-bob":   {ID: "ws-bob", OwnerUserID: "user-bob", ProjectID: "proj-bob", AgentID: "agent-bob", Name: "Bob WS"},
		},
		sessions: map[string]store.AgentSession{
			"sess-alice": {ID: "sess-alice", OwnerUserID: "user-alice", WorkspaceID: "ws-alice", AgentID: "agent-alice"},
			"sess-bob":   {ID: "sess-bob", OwnerUserID: "user-bob", WorkspaceID: "ws-bob", AgentID: "agent-bob"},
		},
		tasks: map[string]store.Task{
			"task-alice": {
				ID:            "task-alice",
				OwnerUserID:   "user-alice",
				ProjectID:     "proj-alice",
				Title:         "Alice Task",
				Status:        "todo",
				Priority:      "medium",
				TargetAgentID: "agent-alice",
			},
			"task-bob": {
				ID:            "task-bob",
				OwnerUserID:   "user-bob",
				ProjectID:     "proj-bob",
				Title:         "Bob Task",
				Status:        "todo",
				Priority:      "medium",
				TargetAgentID: "agent-bob",
			},
		},
	}
}

func (f *fakeTenantResourceStore) GetAgent(_ context.Context, userID, agentID string) (store.Agent, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	a, ok := f.agents[agentID]
	if !ok || a.OwnerUserID != userID {
		return store.Agent{}, store.ErrNotFound
	}
	return a, nil
}

func (f *fakeTenantResourceStore) ListAgents(_ context.Context, userID string) ([]store.Agent, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	var out []store.Agent
	for _, a := range f.agents {
		if a.OwnerUserID == userID {
			out = append(out, a)
		}
	}
	return out, nil
}

func (f *fakeTenantResourceStore) GetProject(_ context.Context, userID, projectID string) (store.Project, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	p, ok := f.projects[projectID]
	if !ok || p.OwnerUserID != userID {
		return store.Project{}, store.ErrNotFound
	}
	return p, nil
}

func (f *fakeTenantResourceStore) ListProjects(_ context.Context, userID string) ([]store.Project, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	var out []store.Project
	for _, p := range f.projects {
		if p.OwnerUserID == userID {
			out = append(out, p)
		}
	}
	return out, nil
}

func (f *fakeTenantResourceStore) CreateProject(_ context.Context, userID string, p store.Project) (store.Project, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p.ID = "proj-new"
	p.OwnerUserID = userID
	f.projects[p.ID] = p
	return p, nil
}

func (f *fakeTenantResourceStore) UpdateProject(_ context.Context, userID string, p store.Project) (store.Project, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updateProjectCalls++
	cur, ok := f.projects[p.ID]
	if !ok || cur.OwnerUserID != userID {
		return store.Project{}, store.ErrNotFound
	}
	// Simulate PostgreSQL FK check bypassing RLS: any existing agent ID would succeed at the FK layer.
	if p.AgentID != "" {
		if _, exists := f.agents[p.AgentID]; !exists {
			return store.Project{}, store.ErrNotFound
		}
	}
	p.OwnerUserID = userID
	f.projects[p.ID] = p
	return p, nil
}

func (f *fakeTenantResourceStore) DeleteProject(_ context.Context, userID, projectID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	cur, ok := f.projects[projectID]
	if !ok || cur.OwnerUserID != userID {
		return store.ErrNotFound
	}
	delete(f.projects, projectID)
	return nil
}

func (f *fakeTenantResourceStore) GetWorkspace(_ context.Context, userID, workspaceID string) (store.Workspace, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	ws, ok := f.workspaces[workspaceID]
	if !ok || ws.OwnerUserID != userID {
		return store.Workspace{}, store.ErrNotFound
	}
	return ws, nil
}

func (f *fakeTenantResourceStore) GetAgentSession(_ context.Context, userID, sessionID string) (store.AgentSession, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	s, ok := f.sessions[sessionID]
	if !ok || s.OwnerUserID != userID {
		return store.AgentSession{}, store.ErrNotFound
	}
	return s, nil
}

func (f *fakeTenantResourceStore) ListTasks(_ context.Context, userID, projectID, status string) ([]store.Task, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	var out []store.Task
	for _, t := range f.tasks {
		if t.OwnerUserID != userID {
			continue
		}
		if projectID != "" && t.ProjectID != projectID {
			continue
		}
		if status != "" && t.Status != status {
			continue
		}
		out = append(out, t)
	}
	return out, nil
}

func (f *fakeTenantResourceStore) GetTask(_ context.Context, userID, taskID string) (store.Task, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	t, ok := f.tasks[taskID]
	if !ok || t.OwnerUserID != userID {
		return store.Task{}, store.ErrNotFound
	}
	return t, nil
}

func (f *fakeTenantResourceStore) CreateTask(_ context.Context, userID string, t store.Task) (store.Task, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.createTaskCalls++
	// Simulate PostgreSQL FK check bypassing RLS: any existing project ID would succeed at the FK layer.
	if _, exists := f.projects[t.ProjectID]; !exists {
		return store.Task{}, store.ErrNotFound
	}
	f.nextTaskSeq++
	t.ID = fmt.Sprintf("task-new-%d", f.nextTaskSeq)
	t.OwnerUserID = userID
	f.tasks[t.ID] = t
	return t, nil
}

func (f *fakeTenantResourceStore) UpdateTask(_ context.Context, userID string, t store.Task) (store.Task, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updateTaskCalls++
	cur, ok := f.tasks[t.ID]
	if !ok || cur.OwnerUserID != userID {
		return store.Task{}, store.ErrNotFound
	}
	t.OwnerUserID = userID
	f.tasks[t.ID] = t
	return t, nil
}

func (f *fakeTenantResourceStore) MoveTask(_ context.Context, userID, taskID, status string, position int) (store.Task, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.tasks[taskID]
	if !ok || t.OwnerUserID != userID {
		return store.Task{}, store.ErrNotFound
	}
	t.Status = status
	t.Position = position
	f.tasks[taskID] = t
	return t, nil
}

func (f *fakeTenantResourceStore) CreateReviewComment(_ context.Context, userID string, c store.ReviewComment) (store.ReviewComment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.createCommentCalls++
	c.ID = "comment-new"
	c.OwnerUserID = userID
	return c, nil
}

func (f *fakeTenantResourceStore) ListKanbanWorkspaces(_ context.Context, userID string) ([]store.KanbanWorkspace, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	out := []store.KanbanWorkspace{}
	for _, kw := range f.kanbanWorkspaces {
		if kw.OwnerUserID == userID {
			out = append(out, kw)
		}
	}
	return out, nil
}

func (f *fakeTenantResourceStore) GetKanbanWorkspace(_ context.Context, userID, workspaceID string) (store.KanbanWorkspace, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	kw, ok := f.kanbanWorkspaces[workspaceID]
	if !ok || kw.OwnerUserID != userID {
		return store.KanbanWorkspace{}, store.ErrNotFound
	}
	return kw, nil
}

func (f *fakeTenantResourceStore) CreateKanbanWorkspace(_ context.Context, userID string, kw store.KanbanWorkspace) (store.KanbanWorkspace, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextKWSeq++
	kw.ID = fmt.Sprintf("kw-%d", f.nextKWSeq)
	kw.OwnerUserID = userID
	f.kanbanWorkspaces[kw.ID] = kw
	return kw, nil
}

func (f *fakeTenantResourceStore) UpdateKanbanWorkspace(_ context.Context, userID string, kw store.KanbanWorkspace) (store.KanbanWorkspace, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cur, ok := f.kanbanWorkspaces[kw.ID]
	if !ok || cur.OwnerUserID != userID {
		return store.KanbanWorkspace{}, store.ErrNotFound
	}
	kw.OwnerUserID = userID
	f.kanbanWorkspaces[kw.ID] = kw
	return kw, nil
}

func (f *fakeTenantResourceStore) UpdateKanbanWorkspaceSyncState(_ context.Context, userID, workspaceID string, syncState store.KanbanWorkspaceSyncState) (store.KanbanWorkspace, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cur, ok := f.kanbanWorkspaces[workspaceID]
	if !ok || cur.OwnerUserID != userID {
		return store.KanbanWorkspace{}, store.ErrNotFound
	}
	cur.SyncState = syncState
	f.kanbanWorkspaces[workspaceID] = cur
	return cur, nil
}

func (f *fakeTenantResourceStore) DeleteKanbanWorkspace(_ context.Context, userID, workspaceID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	cur, ok := f.kanbanWorkspaces[workspaceID]
	if !ok || cur.OwnerUserID != userID {
		return store.ErrNotFound
	}
	delete(f.kanbanWorkspaces, workspaceID)
	return nil
}

func alicePrincipal() auth.Principal {
	return auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "session",
		Scopes:     []string{"workspace:read", "workspace:write", "tasks:write", "mcp:access"},
	}
}

// @owasp OWASP-A01-02, ASVS-V08-05
func TestUpdateProjectRejectsCrossTenantAgentID(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	srv.resources = fs

	// 1. Alice attempting to attach Bob's agent_id to her own project must be rejected before UpdateProject
	req := httptest.NewRequest(http.MethodPut, "/api/v1/projects/proj-alice", bytes.NewBufferString(`{"name":"Alice Repo","agent_id":"agent-bob"}`))
	req.SetPathValue("id", "proj-alice")
	req = req.WithContext(auth.WithPrincipal(req.Context(), alicePrincipal()))
	rec := httptest.NewRecorder()
	srv.handleUpdateProject(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when updating project with another user's agent_id, got %d body=%s", rec.Code, rec.Body.String())
	}
	if fs.updateProjectCalls != 0 {
		t.Fatalf("expected UpdateProject not to be called for cross-tenant agent_id, got %d calls", fs.updateProjectCalls)
	}

	// 2. Alice updating with her own agent_id succeeds
	reqOwn := httptest.NewRequest(http.MethodPut, "/api/v1/projects/proj-alice", bytes.NewBufferString(`{"name":"Alice Repo Renamed","agent_id":"agent-alice"}`))
	reqOwn.SetPathValue("id", "proj-alice")
	reqOwn = reqOwn.WithContext(auth.WithPrincipal(reqOwn.Context(), alicePrincipal()))
	recOwn := httptest.NewRecorder()
	srv.handleUpdateProject(recOwn, reqOwn)
	if recOwn.Code != http.StatusOK {
		t.Fatalf("expected 200 when updating project with own agent_id, got %d body=%s", recOwn.Code, recOwn.Body.String())
	}

	// 3. Alice clearing agent_id (unassigned) succeeds
	reqClear := httptest.NewRequest(http.MethodPut, "/api/v1/projects/proj-alice", bytes.NewBufferString(`{"name":"Alice Repo Unassigned","agent_id":""}`))
	reqClear.SetPathValue("id", "proj-alice")
	reqClear = reqClear.WithContext(auth.WithPrincipal(reqClear.Context(), alicePrincipal()))
	recClear := httptest.NewRecorder()
	srv.handleUpdateProject(recClear, reqClear)
	if recClear.Code != http.StatusOK {
		t.Fatalf("expected 200 when clearing project agent_id, got %d body=%s", recClear.Code, recClear.Body.String())
	}
}

// @owasp OWASP-A01-02, OWASP-A01-07, ASVS-V04-02, ASVS-V08-05, ASVS-V08-06
func TestMCPCreateTaskEnforcesProjectOwnershipAndValidation(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	srv.resources = fs

	callCreateTask := func(args map[string]any) (int, struct {
		Result map[string]any `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}) {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "tools/call",
			"params": map[string]any{
				"name":      "create_task",
				"arguments": args,
			},
		})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/mcp", bytes.NewReader(payload))
		req = req.WithContext(auth.WithPrincipal(req.Context(), alicePrincipal()))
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
			t.Fatalf("decode MCP response: %v (body=%s)", err, rec.Body.String())
		}
		return rec.Code, resp
	}

	// 1. Alice attempting to create a task in Bob's project via MCP must fail before CreateTask
	code, resp := callCreateTask(map[string]any{"project_id": "proj-bob", "title": "Cross-tenant task"})
	if code != http.StatusOK {
		t.Fatalf("expected JSON-RPC 200 envelope, got %d", code)
	}
	if resp.Error == nil {
		t.Fatalf("expected JSON-RPC error when creating task in another user's project, got result=%+v", resp.Result)
	}
	if fs.createTaskCalls != 0 {
		t.Fatalf("expected CreateTask not to be called for cross-tenant project_id, got %d calls", fs.createTaskCalls)
	}

	// 2. Missing project_id or title returns -32602 invalid params
	_, emptyResp := callCreateTask(map[string]any{"project_id": "proj-alice", "title": "   "})
	if emptyResp.Error == nil || emptyResp.Error.Code != -32602 {
		t.Fatalf("expected JSON-RPC -32602 for empty title, got %+v", emptyResp.Error)
	}
	if fs.createTaskCalls != 0 {
		t.Fatalf("expected CreateTask not to be called for empty title, got %d calls", fs.createTaskCalls)
	}

	// 3. Alice creating a task in her own project succeeds
	_, okResp := callCreateTask(map[string]any{"project_id": "proj-alice", "title": "Valid task"})
	if okResp.Error != nil {
		t.Fatalf("expected own project MCP create_task to succeed, got error=%+v", okResp.Error)
	}
	if fs.createTaskCalls != 1 {
		t.Fatalf("expected CreateTask to be called once, got %d", fs.createTaskCalls)
	}
}

// @owasp OWASP-A01-02, ASVS-V02-05, ASVS-V08-05
func TestKanbanHandlersRejectCrossTenantReferences(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	srv.resources = fs

	// 1. CreateTask rejects another user's target_agent_id / active_workspace_id / active_session_id
	for _, tc := range []struct {
		name string
		body string
	}{
		{"cross-tenant target_agent_id", `{"project_id":"proj-alice","title":"t1","target_agent_id":"agent-bob"}`},
		{"cross-tenant active_workspace_id", `{"project_id":"proj-alice","title":"t2","active_workspace_id":"ws-bob"}`},
		{"cross-tenant active_session_id", `{"project_id":"proj-alice","title":"t3","active_session_id":"sess-bob"}`},
	} {
		t.Run("CreateTask/"+tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewBufferString(tc.body))
			req = req.WithContext(auth.WithPrincipal(req.Context(), alicePrincipal()))
			rec := httptest.NewRecorder()
			srv.handleCreateTask(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected 400 for %s, got %d body=%s", tc.name, rec.Code, rec.Body.String())
			}
		})
	}
	if fs.createTaskCalls != 0 {
		t.Fatalf("expected CreateTask not to be called on cross-tenant references, got %d", fs.createTaskCalls)
	}

	// Valid CreateTask with Alice's own references succeeds
	reqCreateOK := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewBufferString(`{"project_id":"proj-alice","title":"own task","target_agent_id":"agent-alice"}`))
	reqCreateOK = reqCreateOK.WithContext(auth.WithPrincipal(reqCreateOK.Context(), alicePrincipal()))
	recCreateOK := httptest.NewRecorder()
	srv.handleCreateTask(recCreateOK, reqCreateOK)
	if recCreateOK.Code != http.StatusCreated {
		t.Fatalf("expected 201 for valid task creation, got %d body=%s", recCreateOK.Code, recCreateOK.Body.String())
	}

	// 2. UpdateTask rejects another user's target_agent_id / active_workspace_id / active_session_id
	for _, tc := range []struct {
		name string
		body string
	}{
		{"cross-tenant target_agent_id", `{"title":"upd","target_agent_id":"agent-bob"}`},
		{"cross-tenant active_workspace_id", `{"title":"upd","active_workspace_id":"ws-bob"}`},
		{"cross-tenant active_session_id", `{"title":"upd","active_session_id":"sess-bob"}`},
	} {
		t.Run("UpdateTask/"+tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPut, "/api/v1/tasks/task-alice", bytes.NewBufferString(tc.body))
			req.SetPathValue("id", "task-alice")
			req = req.WithContext(auth.WithPrincipal(req.Context(), alicePrincipal()))
			rec := httptest.NewRecorder()
			srv.handleUpdateTask(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected 400 for %s, got %d body=%s", tc.name, rec.Code, rec.Body.String())
			}
		})
	}
	if fs.updateTaskCalls != 0 {
		t.Fatalf("expected UpdateTask not to be called on cross-tenant references, got %d", fs.updateTaskCalls)
	}

	// Valid UpdateTask with Alice's own references succeeds
	reqUpdateOK := httptest.NewRequest(http.MethodPut, "/api/v1/tasks/task-alice", bytes.NewBufferString(`{"title":"renamed","target_agent_id":"agent-alice"}`))
	reqUpdateOK.SetPathValue("id", "task-alice")
	reqUpdateOK = reqUpdateOK.WithContext(auth.WithPrincipal(reqUpdateOK.Context(), alicePrincipal()))
	recUpdateOK := httptest.NewRecorder()
	srv.handleUpdateTask(recUpdateOK, reqUpdateOK)
	if recUpdateOK.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid task update, got %d body=%s", recUpdateOK.Code, recUpdateOK.Body.String())
	}

	// 3. CreateReviewComment rejects another user's task_id
	reqCommentBad := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/ws-alice/comments", bytes.NewBufferString(`{"task_id":"task-bob","file_path":"main.go","line_number":10,"body":"fix"}`))
	reqCommentBad.SetPathValue("id", "ws-alice")
	reqCommentBad = reqCommentBad.WithContext(auth.WithPrincipal(reqCommentBad.Context(), alicePrincipal()))
	recCommentBad := httptest.NewRecorder()
	srv.handleCreateReviewComment(recCommentBad, reqCommentBad)
	if recCommentBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for cross-tenant task_id in review comment, got %d body=%s", recCommentBad.Code, recCommentBad.Body.String())
	}
	if fs.createCommentCalls != 0 {
		t.Fatalf("expected CreateReviewComment not to be called for cross-tenant task_id, got %d", fs.createCommentCalls)
	}

	// Valid CreateReviewComment with own task_id succeeds
	reqCommentOK := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/ws-alice/comments", bytes.NewBufferString(`{"task_id":"task-alice","file_path":"main.go","line_number":10,"body":"fix"}`))
	reqCommentOK.SetPathValue("id", "ws-alice")
	reqCommentOK = reqCommentOK.WithContext(auth.WithPrincipal(reqCommentOK.Context(), alicePrincipal()))
	recCommentOK := httptest.NewRecorder()
	srv.handleCreateReviewComment(recCommentOK, reqCommentOK)
	if recCommentOK.Code != http.StatusCreated {
		t.Fatalf("expected 201 for valid review comment, got %d body=%s", recCommentOK.Code, recCommentOK.Body.String())
	}
}
