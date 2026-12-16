package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/store"
)

// @owasp OWASP-A05-04, ASVS-V02-03
func TestKanbanWorkspaceCRUDAndCELValidation(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	srv.resources = fs
	authed := srv.authedMux()

	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req = req.WithContext(auth.WithPrincipal(req.Context(), alicePrincipal()))
		rec := httptest.NewRecorder()
		authed.ServeHTTP(rec, req)
		return rec
	}

	// 1. Invalid CEL is rejected with 400
	recBadCEL := doReq(http.MethodPost, "/api/v1/kanban/workspaces", `{
		"name": "Bad CEL Board",
		"project_id": "proj-alice",
		"filter_cel": "\"bug\" in"
	}`)
	if recBadCEL.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid CEL, got %d body=%s", recBadCEL.Code, recBadCEL.Body.String())
	}

	// 2. Cross-tenant project_id is rejected
	recCross := doReq(http.MethodPost, "/api/v1/kanban/workspaces", `{
		"name": "Cross Tenant Board",
		"project_id": "proj-bob"
	}`)
	if recCross.Code != http.StatusBadRequest && recCross.Code != http.StatusNotFound {
		t.Fatalf("expected 400/404 for cross-tenant project_id, got %d body=%s", recCross.Code, recCross.Body.String())
	}

	// 3. Valid workspace creation succeeds
	recCreate := doReq(http.MethodPost, "/api/v1/kanban/workspaces", `{
		"name": "Frontend Bugs",
		"description": "UI bugs only",
		"project_id": "proj-alice",
		"github_repo": "acme/web",
		"filter_cel": "\"bug\" in labels && \"area:frontend\" in labels",
		"group_by_parent": true,
		"columns": [
			{"id": "todo", "label": "Next Up"},
			{"id": "in_progress", "label": "Doing"},
			{"id": "done", "label": "Shipped"}
		]
	}`)
	if recCreate.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating kanban workspace, got %d body=%s", recCreate.Code, recCreate.Body.String())
	}
	var created store.KanbanWorkspace
	if err := json.Unmarshal(recCreate.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created workspace: %v", err)
	}
	if created.ID == "" || created.Name != "Frontend Bugs" || !created.GroupByParent || len(created.Columns) != 3 {
		t.Fatalf("unexpected created workspace: %+v", created)
	}

	// 4. List returns created workspace
	recList := doReq(http.MethodGet, "/api/v1/kanban/workspaces", "")
	if recList.Code != http.StatusOK {
		t.Fatalf("expected 200 listing kanban workspaces, got %d body=%s", recList.Code, recList.Body.String())
	}
	var listResp struct {
		Workspaces []store.KanbanWorkspace `json:"workspaces"`
	}
	if err := json.Unmarshal(recList.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listResp.Workspaces) != 1 || listResp.Workspaces[0].ID != created.ID {
		t.Fatalf("unexpected list response: %+v", listResp.Workspaces)
	}

	// 5. Update workspace (rename + edit CEL + toggle group_by_parent)
	recUpdate := doReq(http.MethodPut, "/api/v1/kanban/workspaces/"+created.ID, `{
		"name": "Frontend All",
		"filter_cel": "labels.exists(l, l.startsWith(\"area:\"))",
		"group_by_parent": false
	}`)
	if recUpdate.Code != http.StatusOK {
		t.Fatalf("expected 200 updating kanban workspace, got %d body=%s", recUpdate.Code, recUpdate.Body.String())
	}
	var updated store.KanbanWorkspace
	if err := json.Unmarshal(recUpdate.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode updated: %v", err)
	}
	if updated.Name != "Frontend All" || updated.GroupByParent {
		t.Fatalf("unexpected updated workspace: %+v", updated)
	}

	// 6. Delete workspace
	recDel := doReq(http.MethodDelete, "/api/v1/kanban/workspaces/"+created.ID, "")
	if recDel.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting kanban workspace, got %d body=%s", recDel.Code, recDel.Body.String())
	}
}

func TestKanbanTaskEditAndParentValidation(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	srv.resources = fs
	authed := srv.authedMux()

	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req = req.WithContext(auth.WithPrincipal(req.Context(), alicePrincipal()))
		rec := httptest.NewRecorder()
		authed.ServeHTTP(rec, req)
		return rec
	}

	// Reject self-parenting
	recSelf := doReq(http.MethodPut, "/api/v1/tasks/task-alice", `{"parent_task_id":"task-alice"}`)
	if recSelf.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for self parent_task_id, got %d body=%s", recSelf.Code, recSelf.Body.String())
	}

	// Reject cross-tenant parent_task_id
	recCross := doReq(http.MethodPut, "/api/v1/tasks/task-alice", `{"parent_task_id":"task-bob"}`)
	if recCross.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for cross-tenant parent_task_id, got %d body=%s", recCross.Code, recCross.Body.String())
	}

	// Full task edit including description, labels, priority, status, parent_issue
	recEdit := doReq(http.MethodPut, "/api/v1/tasks/task-alice", `{
		"title": "Edited Alice Task",
		"description": "Updated details",
		"priority": "urgent",
		"status": "in_progress",
		"labels": ["bug", "area:backend"],
		"parent_issue_number": 42,
		"parent_issue_title": "Epic: Auth"
	}`)
	if recEdit.Code != http.StatusOK {
		t.Fatalf("expected 200 editing task, got %d body=%s", recEdit.Code, recEdit.Body.String())
	}
	var edited store.Task
	if err := json.Unmarshal(recEdit.Body.Bytes(), &edited); err != nil {
		t.Fatalf("decode edited task: %v", err)
	}
	if edited.Title != "Edited Alice Task" || edited.Description != "Updated details" || edited.Priority != "urgent" ||
		edited.Status != "in_progress" || len(edited.Labels) != 2 || edited.ParentIssueNumber != 42 || edited.ParentIssueTitle != "Epic: Auth" {
		t.Fatalf("unexpected edited task: %+v", edited)
	}

	// Clearing labels explicitly sets empty slice
	recClear := doReq(http.MethodPut, "/api/v1/tasks/task-alice", `{
		"labels": [],
		"parent_issue_number": 0,
		"parent_issue_title": ""
	}`)
	if recClear.Code != http.StatusOK {
		t.Fatalf("expected 200 clearing task fields, got %d body=%s", recClear.Code, recClear.Body.String())
	}
	var cleared store.Task
	if err := json.Unmarshal(recClear.Body.Bytes(), &cleared); err != nil {
		t.Fatalf("decode cleared task: %v", err)
	}
	if len(cleared.Labels) != 0 || cleared.ParentIssueNumber != 0 || cleared.Title != "Edited Alice Task" {
		t.Fatalf("expected cleared labels/parent while keeping title, got %+v", cleared)
	}
}

func TestKanbanCELGenerateEndpoint(t *testing.T) {
	srv := newTestServer(t)
	authed := srv.authedMux()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/kanban/cel/generate", bytes.NewBufferString(`{
		"prompt": "bug と area:frontend を含み wontfix を除外",
		"available_labels": ["bug", "area:frontend", "wontfix"]
	}`))
	req = req.WithContext(auth.WithPrincipal(req.Context(), alicePrincipal()))
	rec := httptest.NewRecorder()
	authed.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 generating CEL, got %d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		CEL           string   `json:"cel"`
		Explanation   string   `json:"explanation"`
		MatchedLabels []string `json:"matched_labels"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.CEL == "" || len(resp.MatchedLabels) < 2 {
		t.Fatalf("unexpected CEL generate response: %+v", resp)
	}
}

func TestKanbanGitHubSyncUpsertsAndResolvesParents(t *testing.T) {
	ghServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/acme/web/issues" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{
				"number": 42,
				"title": "Epic: Kanban Overhaul",
				"body": "Subtasks:\n- [ ] #101\n- [x] #102",
				"state": "open",
				"html_url": "https://github.com/acme/web/issues/42",
				"labels": [{"name": "epic"}]
			},
			{
				"number": 101,
				"title": "Add CEL tag filter",
				"body": "Implement CEL filtering",
				"state": "open",
				"html_url": "https://github.com/acme/web/issues/101",
				"labels": [{"name": "area:frontend"}, {"name": "priority:high"}]
			},
			{
				"number": 102,
				"title": "Parent issue aggregation",
				"body": "Parent: #42",
				"state": "closed",
				"html_url": "https://github.com/acme/web/issues/102",
				"labels": [{"name": "area:frontend"}]
			},
			{
				"number": 103,
				"title": "PR should be ignored",
				"body": "",
				"state": "open",
				"html_url": "https://github.com/acme/web/pull/103",
				"pull_request": {"url": "https://api.github.com/repos/acme/web/pulls/103"}
			}
		]`))
	}))
	defer ghServer.Close()

	srv := newTestServer(t)
	srv.githubAPIBaseURL = ghServer.URL
	srv.githubHTTPClient = ghServer.Client()
	fs := newFakeTenantResourceStore()
	srv.resources = fs
	authed := srv.authedMux()

	doSync := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/kanban/github/sync", bytes.NewBufferString(body))
		req = req.WithContext(auth.WithPrincipal(req.Context(), alicePrincipal()))
		rec := httptest.NewRecorder()
		authed.ServeHTTP(rec, req)
		return rec
	}

	// First sync imports 3 issues (skips PR #103)
	rec1 := doSync(`{"project_id":"proj-alice","github_repo":"acme/web"}`)
	if rec1.Code != http.StatusOK {
		t.Fatalf("expected 200 syncing github issues, got %d body=%s", rec1.Code, rec1.Body.String())
	}
	var res1 struct {
		Imported int          `json:"imported"`
		Updated  int          `json:"updated"`
		Total    int          `json:"total"`
		Tasks    []store.Task `json:"tasks"`
	}
	if err := json.Unmarshal(rec1.Body.Bytes(), &res1); err != nil {
		t.Fatalf("decode sync response: %v", err)
	}
	if res1.Imported != 3 || res1.Updated != 0 || res1.Total != 3 {
		t.Fatalf("unexpected first sync counts: %+v", res1)
	}

	// Verify issue #101 got parent #42 & priority high, and #102 got status done
	var found101, found102 *store.Task
	for i := range res1.Tasks {
		if res1.Tasks[i].GitHubIssueNumber == 101 {
			found101 = &res1.Tasks[i]
		}
		if res1.Tasks[i].GitHubIssueNumber == 102 {
			found102 = &res1.Tasks[i]
		}
	}
	if found101 == nil || found101.ParentIssueNumber != 42 || found101.ParentIssueTitle != "Epic: Kanban Overhaul" || found101.Priority != "high" {
		t.Fatalf("unexpected synced task #101: %+v", found101)
	}
	if found102 == nil || found102.ParentIssueNumber != 42 || found102.Status != "done" {
		t.Fatalf("unexpected synced task #102: %+v", found102)
	}

	// Second sync updates existing tasks rather than duplicating them
	rec2 := doSync(`{"project_id":"proj-alice","github_repo":"acme/web"}`)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 on second sync, got %d body=%s", rec2.Code, rec2.Body.String())
	}
	var res2 struct {
		Imported int `json:"imported"`
		Updated  int `json:"updated"`
	}
	_ = json.Unmarshal(rec2.Body.Bytes(), &res2)
	if res2.Imported != 0 || res2.Updated != 3 {
		t.Fatalf("expected 0 imported and 3 updated on re-sync, got %+v", res2)
	}
}

// @owasp OWASP-A01-02, OWASP-A05-04, ASVS-V02-03, ASVS-V08-05
func TestKanbanWorkspaceProjectCELAggregationAndValidation(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	// Add multiple projects for Alice and another matching-named project for Bob (tenant isolation check)
	fs.projects["proj-alice-web"] = store.Project{
		ID:              "proj-alice-web",
		OwnerUserID:     "user-alice",
		AgentID:         "agent-alice",
		Name:            "acme-web",
		RepoPath:        "/workspace/acme/web",
		RepoURL:         "https://github.com/acme/web.git",
		DefaultBranch:   "main",
		DefaultProvider: "agy",
	}
	fs.projects["proj-alice-api"] = store.Project{
		ID:              "proj-alice-api",
		OwnerUserID:     "user-alice",
		AgentID:         "agent-alice",
		Name:            "acme-api",
		RepoPath:        "/workspace/acme/api",
		RepoURL:         "https://github.com/acme/api.git",
		DefaultBranch:   "main",
		DefaultProvider: "claude",
	}
	fs.projects["proj-bob-acme"] = store.Project{
		ID:              "proj-bob-acme",
		OwnerUserID:     "user-bob",
		AgentID:         "agent-bob",
		Name:            "acme-secret",
		RepoPath:        "/workspace/acme/secret",
		RepoURL:         "https://github.com/acme/secret.git",
		DefaultBranch:   "main",
		DefaultProvider: "agy",
	}
	fs.tasks["task-alice-web"] = store.Task{
		ID:          "task-alice-web",
		OwnerUserID: "user-alice",
		ProjectID:   "proj-alice-web",
		Title:       "Acme Web Bug",
		Status:      "todo",
		Priority:    "high",
		Labels:      []string{"bug"},
	}
	fs.tasks["task-alice-api"] = store.Task{
		ID:          "task-alice-api",
		OwnerUserID: "user-alice",
		ProjectID:   "proj-alice-api",
		Title:       "Acme API Feature",
		Status:      "in_progress",
		Priority:    "medium",
		Labels:      []string{"feature"},
	}
	fs.tasks["task-bob-acme"] = store.Task{
		ID:          "task-bob-acme",
		OwnerUserID: "user-bob",
		ProjectID:   "proj-bob-acme",
		Title:       "Bob Secret Task",
		Status:      "todo",
		Priority:    "urgent",
		Labels:      []string{"bug"},
	}
	fs.kanbanWorkspaces["kw-bob"] = store.KanbanWorkspace{
		ID:          "kw-bob",
		OwnerUserID: "user-bob",
		Name:        "Bob Workspace",
		ProjectCEL:  `name.startsWith("acme-")`,
	}

	srv.resources = fs
	authed := srv.authedMux()

	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req = req.WithContext(auth.WithPrincipal(req.Context(), alicePrincipal()))
		rec := httptest.NewRecorder()
		authed.ServeHTTP(rec, req)
		return rec
	}

	// 1. Invalid project_cel is rejected with 400
	recBad := doReq(http.MethodPost, "/api/v1/kanban/workspaces", `{
		"name": "Bad Project CEL",
		"project_cel": "name.startsWith("
	}`)
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid project_cel, got %d body=%s", recBad.Code, recBad.Body.String())
	}

	// 2. Non-boolean project_cel is rejected with 400
	recNonBool := doReq(http.MethodPost, "/api/v1/kanban/workspaces", `{
		"name": "Non-bool Project CEL",
		"project_cel": "name"
	}`)
	if recNonBool.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-bool project_cel, got %d body=%s", recNonBool.Code, recNonBool.Body.String())
	}

	// 3. Create workspace with project_cel matching Alice's two acme-* projects only
	recCreate := doReq(http.MethodPost, "/api/v1/kanban/workspaces", `{
		"name": "Acme Platform",
		"project_cel": "name.startsWith(\"acme-\")",
		"filter_cel": ""
	}`)
	if recCreate.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating project-CEL workspace, got %d body=%s", recCreate.Code, recCreate.Body.String())
	}
	var created store.KanbanWorkspace
	if err := json.Unmarshal(recCreate.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created workspace: %v", err)
	}
	if created.ProjectCEL != `name.startsWith("acme-")` {
		t.Fatalf("expected project_cel persisted, got %q", created.ProjectCEL)
	}
	if len(created.MatchedProjectIDs) != 2 {
		t.Fatalf("expected 2 matched alice projects, got %v", created.MatchedProjectIDs)
	}
	for _, pid := range created.MatchedProjectIDs {
		if pid == "proj-bob-acme" || pid == "proj-alice" {
			t.Fatalf("unexpected project ID %q in matched_project_ids=%v", pid, created.MatchedProjectIDs)
		}
	}

	// 4. List tasks aggregated by kanban_workspace_id returns ONLY tasks in matched projects
	recTasks := doReq(http.MethodGet, "/api/v1/tasks?kanban_workspace_id="+created.ID, "")
	if recTasks.Code != http.StatusOK {
		t.Fatalf("expected 200 listing workspace-aggregated tasks, got %d body=%s", recTasks.Code, recTasks.Body.String())
	}
	var tasksResp struct {
		Tasks             []store.Task `json:"tasks"`
		MatchedProjectIDs []string     `json:"matched_project_ids"`
	}
	if err := json.Unmarshal(recTasks.Body.Bytes(), &tasksResp); err != nil {
		t.Fatalf("decode tasks response: %v", err)
	}
	if len(tasksResp.Tasks) != 2 {
		t.Fatalf("expected 2 tasks aggregated across acme-web and acme-api, got %d: %+v", len(tasksResp.Tasks), tasksResp.Tasks)
	}
	for _, tk := range tasksResp.Tasks {
		if tk.ID != "task-alice-web" && tk.ID != "task-alice-api" {
			t.Fatalf("unexpected task %q returned for Acme Platform workspace", tk.ID)
		}
	}

	// 5. Cross-tenant kanban_workspace_id is rejected with 404
	recCross := doReq(http.MethodGet, "/api/v1/tasks?kanban_workspace_id=kw-bob", "")
	if recCross.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-tenant kanban_workspace_id, got %d body=%s", recCross.Code, recCross.Body.String())
	}

	// 6. Update project_cel narrows matched projects & invalid project_cel is rejected
	recBadUpd := doReq(http.MethodPut, "/api/v1/kanban/workspaces/"+created.ID, `{"project_cel":"unknown_ident == 1"}`)
	if recBadUpd.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 updating invalid project_cel, got %d body=%s", recBadUpd.Code, recBadUpd.Body.String())
	}
	recUpd := doReq(http.MethodPut, "/api/v1/kanban/workspaces/"+created.ID, `{"project_cel":"repo == \"acme/web\""}`)
	if recUpd.Code != http.StatusOK {
		t.Fatalf("expected 200 updating project_cel, got %d body=%s", recUpd.Code, recUpd.Body.String())
	}
	var updated store.KanbanWorkspace
	if err := json.Unmarshal(recUpd.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode updated workspace: %v", err)
	}
	if len(updated.MatchedProjectIDs) != 1 || updated.MatchedProjectIDs[0] != "proj-alice-web" {
		t.Fatalf("expected only proj-alice-web matched after update, got %v", updated.MatchedProjectIDs)
	}

	// 7. Project CEL auto-generation endpoint (target: "project")
	recGen := doReq(http.MethodPost, "/api/v1/kanban/cel/generate", `{
		"target": "project",
		"prompt": "acme- で始まるプロジェクト",
		"available_projects": ["acme-web", "acme-api", "Alice Repo"]
	}`)
	if recGen.Code != http.StatusOK {
		t.Fatalf("expected 200 generating project CEL, got %d body=%s", recGen.Code, recGen.Body.String())
	}
	var genResp struct {
		CEL string `json:"cel"`
	}
	if err := json.Unmarshal(recGen.Body.Bytes(), &genResp); err != nil {
		t.Fatalf("decode project CEL generate response: %v", err)
	}
	if genResp.CEL == "" {
		t.Fatalf("expected non-empty generated project CEL, got %+v", genResp)
	}
}

type fakeGitRemoteRPC struct {
	remotes map[string]hub.GitRemoteResult
}

func (f *fakeGitRemoteRPC) Call(_ context.Context, _, _, method string, params any, out any) error {
	if method != "git.remote" {
		return nil
	}
	p, ok := params.(hub.GitRemoteParams)
	if !ok {
		return nil
	}
	if res, found := f.remotes[p.RepoPath]; found {
		if ptr, ok := out.(*hub.GitRemoteResult); ok {
			*ptr = res
		}
	}
	return nil
}

// @owasp OWASP-A01-02, OWASP-A05-04, ASVS-V02-03, ASVS-V08-05
func TestKanbanWorkspaceMultiProjectPerColumnCELAndAutoRemotes(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	fs.projects["proj-alice-1"] = store.Project{
		ID:            "proj-alice-1",
		OwnerUserID:   "user-alice",
		AgentID:       "agent-alice",
		Name:          "vibe-planet",
		RepoPath:      "/workspace/vibe-planet",
		RepoURL:       "https://github.com/elda27/vibe-planet.git",
		DefaultBranch: "main",
	}
	fs.projects["proj-alice-2"] = store.Project{
		ID:            "proj-alice-2",
		OwnerUserID:   "user-alice",
		AgentID:       "agent-alice",
		Name:          "vibe-agent",
		RepoPath:      "/workspace/vibe-agent",
		RepoURL:       "", // Missing repo_url -> should auto-read via git.remote RPC
		DefaultBranch: "",
	}
	fs.tasks["task-a1"] = store.Task{
		ID:          "task-a1",
		OwnerUserID: "user-alice",
		ProjectID:   "proj-alice-1",
		Title:       "Planet task",
		Status:      "todo",
		Priority:    "urgent",
		Labels:      []string{"bug"},
	}
	fs.tasks["task-a2"] = store.Task{
		ID:          "task-a2",
		OwnerUserID: "user-alice",
		ProjectID:   "proj-alice-2",
		Title:       "Agent task",
		Status:      "in_progress",
		Priority:    "medium",
		Labels:      []string{"feature"},
	}
	fs.tasks["task-other"] = store.Task{
		ID:          "task-other",
		OwnerUserID: "user-alice",
		ProjectID:   "proj-alice",
		Title:       "Other unselected project task",
		Status:      "todo",
		Priority:    "low",
	}

	srv.resources = fs
	srv.rpc = &fakeGitRemoteRPC{
		remotes: map[string]hub.GitRemoteResult{
			"/workspace/vibe-agent": {
				IsGitRepo:     true,
				RemoteName:    "origin",
				RepoURL:       "git@github.com:elda27/vibe-agent.git",
				DefaultBranch: "main",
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

	// 1. Invalid per-column CEL is rejected with 400
	recBadColCEL := doReq(http.MethodPost, "/api/v1/kanban/workspaces", `{
		"name": "Bad Column CEL",
		"project_ids": ["proj-alice-1"],
		"columns": [
			{"id": "todo", "label": "Todo", "cel": "status =="}
		]
	}`)
	if recBadColCEL.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid column CEL, got %d body=%s", recBadColCEL.Code, recBadColCEL.Body.String())
	}

	// 2. Cross-tenant project ID in project_ids is rejected with 400
	recCrossProj := doReq(http.MethodPost, "/api/v1/kanban/workspaces", `{
		"name": "Cross Tenant Multi",
		"project_ids": ["proj-alice-1", "proj-bob"]
	}`)
	if recCrossProj.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for cross-tenant project_ids, got %d body=%s", recCrossProj.Code, recCrossProj.Body.String())
	}

	// 3. Create multi-project workspace with custom & subset columns (deleted default columns + per-column CEL)
	recCreate := doReq(http.MethodPost, "/api/v1/kanban/workspaces", `{
		"name": "Vibe Suite",
		"project_ids": ["proj-alice-1", "proj-alice-2"],
		"columns": [
			{"id": "urgent_bugs", "label": "Urgent Bugs", "cel": "priority == \"urgent\" && \"bug\" in labels"},
			{"id": "in_progress", "label": "Active", "cel": "status == \"in_progress\""}
		]
	}`)
	if recCreate.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating multi-project workspace, got %d body=%s", recCreate.Code, recCreate.Body.String())
	}
	var created store.KanbanWorkspace
	if err := json.Unmarshal(recCreate.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created workspace: %v", err)
	}
	if len(created.ProjectIDs) != 2 || len(created.MatchedProjectIDs) != 2 {
		t.Fatalf("expected 2 project_ids and 2 matched_project_ids, got %+v", created)
	}
	if len(created.Columns) != 2 || created.Columns[0].ID != "urgent_bugs" || created.Columns[0].CEL != `priority == "urgent" && "bug" in labels` {
		t.Fatalf("expected 2 custom/per-column CEL columns preserved, got %+v", created.Columns)
	}

	// 4. Listing tasks for this workspace aggregates only the 2 selected projects
	recTasks := doReq(http.MethodGet, "/api/v1/tasks?kanban_workspace_id="+created.ID, "")
	if recTasks.Code != http.StatusOK {
		t.Fatalf("expected 200 listing tasks, got %d body=%s", recTasks.Code, recTasks.Body.String())
	}
	var tasksResp struct {
		Tasks []store.Task `json:"tasks"`
	}
	_ = json.Unmarshal(recTasks.Body.Bytes(), &tasksResp)
	if len(tasksResp.Tasks) != 2 {
		t.Fatalf("expected 2 tasks from selected projects, got %d: %+v", len(tasksResp.Tasks), tasksResp.Tasks)
	}

	// 5. Auto-resolve project default remotes via POST /api/v1/projects/remotes
	recRemotes := doReq(http.MethodPost, "/api/v1/projects/remotes", `{
		"project_ids": ["proj-alice-1", "proj-alice-2", "proj-bob"]
	}`)
	if recRemotes.Code != http.StatusOK {
		t.Fatalf("expected 200 resolving project remotes, got %d body=%s", recRemotes.Code, recRemotes.Body.String())
	}
	var remResp struct {
		Remotes map[string]resolvedProjectRemote `json:"remotes"`
	}
	if err := json.Unmarshal(recRemotes.Body.Bytes(), &remResp); err != nil {
		t.Fatalf("decode remotes: %v", err)
	}
	if _, leaked := remResp.Remotes["proj-bob"]; leaked {
		t.Fatalf("cross-tenant project remote leaked: %+v", remResp.Remotes)
	}
	if remResp.Remotes["proj-alice-1"].GitHubRepo != "elda27/vibe-planet" {
		t.Fatalf("unexpected remote for proj-alice-1: %+v", remResp.Remotes["proj-alice-1"])
	}
	if remResp.Remotes["proj-alice-2"].GitHubRepo != "elda27/vibe-agent" || remResp.Remotes["proj-alice-2"].Source != "git_remote" {
		t.Fatalf("expected agent git.remote resolution for proj-alice-2, got %+v", remResp.Remotes["proj-alice-2"])
	}
	// Verify resolved repo_url was persisted back to project store
	if fs.projects["proj-alice-2"].RepoURL != "git@github.com:elda27/vibe-agent.git" {
		t.Fatalf("expected resolved repo_url persisted on project, got %q", fs.projects["proj-alice-2"].RepoURL)
	}
}

// @owasp OWASP-A05-04, ASVS-V02-03, ASVS-V02-05
func TestKanbanAutomationStatesAndCustomWorkflowColumns(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	srv.resources = fs
	authed := srv.authedMux()

	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req = req.WithContext(auth.WithPrincipal(req.Context(), alicePrincipal()))
		rec := httptest.NewRecorder()
		authed.ServeHTTP(rec, req)
		return rec
	}

	// 1. Create a task directly in a domain-specific infra workflow state (not limited to backlog/todo/in_progress/done)
	recCreate := doReq(http.MethodPost, "/api/v1/tasks", `{
		"project_id": "proj-alice",
		"title": "Upgrade EKS node group",
		"status": "plan_review",
		"priority": "high",
		"agent_status": "waiting_permission",
		"automation_note": "Terraform plan ready: 2 to add, 1 to destroy"
	}`)
	if recCreate.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating task in plan_review state, got %d body=%s", recCreate.Code, recCreate.Body.String())
	}
	var createdTask store.Task
	if err := json.Unmarshal(recCreate.Body.Bytes(), &createdTask); err != nil {
		t.Fatalf("decode task: %v", err)
	}
	if createdTask.Status != "plan_review" || createdTask.AgentStatus != "waiting_permission" || createdTask.AutomationNote == "" {
		t.Fatalf("unexpected task automation fields: %+v", createdTask)
	}

	// 2. Move task into another first-class state (applying -> needs_attention)
	recMove := doReq(http.MethodPost, "/api/v1/tasks/"+createdTask.ID+"/move", `{"status":"applying","position":0}`)
	if recMove.Code != http.StatusOK {
		t.Fatalf("expected 200 moving task to applying, got %d body=%s", recMove.Code, recMove.Body.String())
	}
	var moved store.Task
	_ = json.Unmarshal(recMove.Body.Bytes(), &moved)
	if moved.Status != "applying" {
		t.Fatalf("expected moved status applying, got %q", moved.Status)
	}

	// 3. Reject invalid/malicious status keys and invalid agent_status
	for _, badStatus := range []string{"../etc/passwd", "in progress", "DONE;DROP TABLE", ""} {
		recBad := doReq(http.MethodPost, "/api/v1/tasks/"+createdTask.ID+"/move", `{"status":`+jsonString(badStatus)+`,"position":0}`)
		if recBad.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid status %q, got %d body=%s", badStatus, recBad.Code, recBad.Body.String())
		}
	}
	recBadAgentStatus := doReq(http.MethodPut, "/api/v1/tasks/"+createdTask.ID, `{"agent_status":"arbitrary_injection"}`)
	if recBadAgentStatus.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid agent_status, got %d body=%s", recBadAgentStatus.Code, recBadAgentStatus.Body.String())
	}

	// 4. Create an Infra Ops Workspace with semantic state columns (no custom_1) + color + automation CEL filter
	recWS := doReq(http.MethodPost, "/api/v1/kanban/workspaces", `{
		"name": "Infra Operations",
		"project_ids": ["proj-alice"],
		"filter_cel": "needs_attention || status == \"applying\"",
		"columns": [
			{"id": "plan_review", "label": "Plan / 承認待ち", "cel": "status == \"plan_review\" || agent_status == \"waiting_permission\"", "color": "amber"},
			{"id": "applying", "label": "適用中", "cel": "status == \"applying\" && !needs_attention", "color": "indigo"},
			{"id": "needs_attention", "label": "未処理・障害対応", "cel": "status == \"needs_attention\" || needs_attention", "color": "rose"}
		]
	}`)
	if recWS.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating infra workspace, got %d body=%s", recWS.Code, recWS.Body.String())
	}
	var ws store.KanbanWorkspace
	_ = json.Unmarshal(recWS.Body.Bytes(), &ws)
	if len(ws.Columns) != 3 || ws.Columns[0].Color != "amber" || ws.Columns[2].ID != "needs_attention" {
		t.Fatalf("expected semantic infra columns with colors preserved, got %+v", ws.Columns)
	}

	// 5. Filtering tasks by workspace CEL evaluates automation fields (needs_attention)
	recList := doReq(http.MethodGet, "/api/v1/tasks?kanban_workspace_id="+ws.ID, "")
	if recList.Code != http.StatusOK {
		t.Fatalf("expected 200 listing tasks for infra workspace, got %d body=%s", recList.Code, recList.Body.String())
	}
	var listResp struct {
		Tasks []store.Task `json:"tasks"`
	}
	_ = json.Unmarshal(recList.Body.Bytes(), &listResp)
	if len(listResp.Tasks) != 1 || listResp.Tasks[0].ID != createdTask.ID {
		t.Fatalf("expected only the applying/waiting_permission task, got %+v", listResp.Tasks)
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
