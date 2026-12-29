package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/kanban"
	"github.com/elda27/vibe-planet/internal/store"
)

func TestKanbanPlaybooksDefaultsAndLearnAndBatchApprove(t *testing.T) {
	rs := newFakeTenantResourceStore()
	rs.projects["proj-1"] = store.Project{
		ID:          "proj-1",
		OwnerUserID: "user-1",
		Name:        "api-service",
		RepoPath:    "/repos/api-service",
	}
	rs.kanbanWorkspaces["ws-1"] = store.KanbanWorkspace{
		ID:          "ws-1",
		OwnerUserID: "user-1",
		Name:        "Infra Ops",
		ProjectIDs:  []string{"proj-1"},
		Columns:     defaultColumnsForAutopilot(),
	}
	rs.tasks["task-1"] = store.Task{
		ID:             "task-1",
		OwnerUserID:    "user-1",
		ProjectID:      "proj-1",
		Title:          "CVE-2026-0001 lodash",
		Status:         "in_review",
		Priority:       "high",
		Labels:         []string{"kind:vuln", "env:dev", "severity:medium"},
		PlaybookID:     "pb-vuln-remediation",
		PlaybookStepID: "backup-rollback",
		DecisionBrief: store.TaskDecisionBrief{
			Summary:        "Patch lodash to 4.17.22",
			SideEffects:    "None (patch release)",
			BackupPlan:     "Lockfile revert",
			ProposedAction: "Upgrade dependency and run unit tests",
			StopReason:     "人承認ゲート",
		},
	}
	rs.tasks["task-2"] = store.Task{
		ID:             "task-2",
		OwnerUserID:    "user-1",
		ProjectID:      "proj-1",
		Title:          "CVE-2026-0002 express",
		Status:         "in_review",
		Priority:       "high",
		Labels:         []string{"kind:vuln", "env:dev", "severity:medium"},
		PlaybookID:     "pb-vuln-remediation",
		PlaybookStepID: "backup-rollback",
	}

	srv := &Server{resources: rs, hub: hub.NewHub(nil)}
	handler := srv.authedMux()

	withUser := func(req *http.Request, userID string, scopes []string) *http.Request {
		ctx := auth.WithPrincipal(req.Context(), auth.Principal{
			User:       store.User{ID: userID, Email: userID + "@example.com", Role: "admin"},
			Scopes:     scopes,
			AuthMethod: "pat",
		})
		return req.WithContext(ctx)
	}

	// 1. Seed default playbooks
	req := httptest.NewRequest(http.MethodPost, "/api/v1/kanban/workspaces/ws-1/playbooks/defaults", bytes.NewBufferString(`{}`))
	req = withUser(req, "user-1", []string{"tasks:write"})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("seed defaults failed: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var seedResp struct {
		Workspace store.KanbanWorkspace `json:"workspace"`
		Added     int                   `json:"added"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &seedResp); err != nil {
		t.Fatalf("decode seed response: %v", err)
	}
	if seedResp.Added < 2 || len(seedResp.Workspace.Playbooks) < 2 {
		t.Fatalf("expected default playbooks added, got added=%d len=%d", seedResp.Added, len(seedResp.Workspace.Playbooks))
	}

	// 2. Batch approve task-1 and task-2 with promote_auto_rule=true and add_check
	batchBody := `{
		"task_ids": ["task-1", "task-2"],
		"promote_auto_rule": true,
		"add_check": "ロールバックコマンドを事前確認する",
		"note": "dev環境のため一括承認"
	}`
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/kanban/workspaces/ws-1/playbooks/batch-approve", bytes.NewBufferString(batchBody))
	req2 = withUser(req2, "user-1", []string{"tasks:write"})
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("batch-approve failed: status=%d body=%s", rec2.Code, rec2.Body.String())
	}
	var batchResp struct {
		ApprovedCount int                   `json:"approved_count"`
		UpdatedTasks  []store.Task          `json:"updated_tasks"`
		Workspace     store.KanbanWorkspace `json:"workspace"`
		LearnedRules  []string              `json:"learned_rules"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &batchResp); err != nil {
		t.Fatalf("decode batch response: %v", err)
	}
	if batchResp.ApprovedCount != 2 {
		t.Fatalf("expected approved_count=2, got %d", batchResp.ApprovedCount)
	}
	if len(batchResp.LearnedRules) == 0 {
		t.Fatalf("expected learned auto-approve rule to be added")
	}
	for _, tk := range batchResp.UpdatedTasks {
		if tk.PlaybookStepID == "backup-rollback" {
			t.Fatalf("expected task %s to advance to next step, still at %s", tk.ID, tk.PlaybookStepID)
		}
		if tk.Status == "in_review" {
			t.Fatalf("expected task %s to leave in_review after approval, got %s", tk.ID, tk.Status)
		}
	}

	// Verify required check and auto-approve pattern persisted on playbook
	var foundPB *store.KanbanPlaybook
	for i := range batchResp.Workspace.Playbooks {
		if batchResp.Workspace.Playbooks[i].ID == "pb-vuln-remediation" {
			foundPB = &batchResp.Workspace.Playbooks[i]
			break
		}
	}
	if foundPB == nil {
		t.Fatalf("pb-vuln-remediation not found")
	}
	var foundStep *store.KanbanPlaybookStep
	for i := range foundPB.Steps {
		if foundPB.Steps[i].ID == "backup-rollback" {
			foundStep = &foundPB.Steps[i]
			break
		}
	}
	if foundStep == nil {
		t.Fatalf("backup-rollback step not found")
	}
	if len(foundStep.AutoApprovePatterns) == 0 {
		t.Fatalf("expected AutoApprovePatterns to contain promoted rule")
	}
	hasCheck := false
	for _, ch := range foundStep.RequiredChecks {
		if strings.Contains(ch, "ロールバックコマンドを事前確認する") {
			hasCheck = true
		}
	}
	if !hasCheck {
		t.Fatalf("expected added check to be persisted in RequiredChecks: %+v", foundStep.RequiredChecks)
	}

	// 3. Direct step learn endpoint: set_gate_mode & invalid CEL rejection
	learnBad := `{"add_auto_pattern": "invalid === cel (("}`
	reqBad := httptest.NewRequest(http.MethodPost, "/api/v1/kanban/workspaces/ws-1/playbooks/pb-vuln-remediation/steps/apply-update/learn", bytes.NewBufferString(learnBad))
	reqBad = withUser(reqBad, "user-1", []string{"tasks:write"})
	recBad := httptest.NewRecorder()
	handler.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid CEL in learn endpoint, got %d", recBad.Code)
	}

	// 4. Scope / tenant isolation check
	reqScope := httptest.NewRequest(http.MethodPost, "/api/v1/kanban/workspaces/ws-1/playbooks/defaults", bytes.NewBufferString(`{}`))
	reqScope = withUser(reqScope, "user-1", []string{"workspace:read"})
	recScope := httptest.NewRecorder()
	handler.ServeHTTP(recScope, reqScope)
	if recScope.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without tasks:write scope, got %d", recScope.Code)
	}

	reqOther := httptest.NewRequest(http.MethodGet, "/api/v1/kanban/workspaces/ws-1/playbooks/suggestions", nil)
	reqOther = withUser(reqOther, "user-2", []string{"tasks:write"})
	recOther := httptest.NewRecorder()
	handler.ServeHTTP(recOther, reqOther)
	if recOther.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-tenant workspace access, got %d", recOther.Code)
	}

	// Verify suggestion endpoint for owner
	reqSug := httptest.NewRequest(http.MethodGet, "/api/v1/kanban/workspaces/ws-1/playbooks/suggestions", nil)
	reqSug = withUser(reqSug, "user-1", []string{"workspace:read"})
	recSug := httptest.NewRecorder()
	handler.ServeHTTP(recSug, reqSug)
	if recSug.Code != http.StatusOK {
		t.Fatalf("expected 200 for suggestions, got %d body=%s", recSug.Code, recSug.Body.String())
	}
	var sugResp struct {
		Suggestions []kanban.PlaybookPromotionSuggestion `json:"suggestions"`
	}
	if err := json.Unmarshal(recSug.Body.Bytes(), &sugResp); err != nil {
		t.Fatalf("decode suggestions: %v", err)
	}

	// 5. Persist AI-generated decision_brief.questions via PUT /api/v1/tasks/{id}
	updateTaskBody := `{
		"decision_brief": {
			"summary": "Upgrade PostgreSQL minor version",
			"side_effects": "30s connection reset",
			"backup_plan": "pg_dumpall to /backups/pre-upgrade.sql",
			"detected_env": "prod",
			"env_evidence": "deploy/prod/postgres.yaml",
			"questions": [
				{
					"id": "q-backup",
					"title": "バックアップ方式の選択",
					"context": "本番 DB の事前退避方法を選んでください",
					"options": [
						{
							"id": "pg-dump",
							"label": "pg_dumpall で論理バックアップ取得",
							"description": "約2分で完了・単体リストア可能",
							"command": "pg_dumpall -U postgres > /backups/pre-upgrade.sql",
							"recommended": true
						}
					]
				}
			]
		}
	}`
	reqUpd := httptest.NewRequest(http.MethodPut, "/api/v1/tasks/task-1", bytes.NewBufferString(updateTaskBody))
	reqUpd = withUser(reqUpd, "user-1", []string{"tasks:write"})
	recUpd := httptest.NewRecorder()
	handler.ServeHTTP(recUpd, reqUpd)
	if recUpd.Code != http.StatusOK {
		t.Fatalf("update task with decision_brief.questions failed: %d %s", recUpd.Code, recUpd.Body.String())
	}
	var updatedTask store.Task
	if err := json.Unmarshal(recUpd.Body.Bytes(), &updatedTask); err != nil {
		t.Fatalf("decode updated task: %v", err)
	}
	if len(updatedTask.DecisionBrief.Questions) != 1 || updatedTask.DecisionBrief.Questions[0].Options[0].Command == "" {
		t.Fatalf("expected decision_brief.questions with command persisted, got %+v", updatedTask.DecisionBrief)
	}
}
