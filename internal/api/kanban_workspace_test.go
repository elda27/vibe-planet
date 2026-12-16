package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/elda27/vibe-planet/internal/auth"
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
