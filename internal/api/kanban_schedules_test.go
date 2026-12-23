package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/store"
)

type fakeScheduleRunStore struct {
	mu   sync.Mutex
	runs []store.KanbanScheduleRun
	seq  int
	// Optional list of workspaces across tenants for scheduler tick tests
	workspacesProvider func() []store.KanbanWorkspace
}

func (f *fakeScheduleRunStore) CreateKanbanScheduleRun(_ context.Context, userID string, run store.KanbanScheduleRun) (store.KanbanScheduleRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seq++
	if run.ID == "" {
		run.ID = "srun-" + itoa(f.seq)
	}
	run.OwnerUserID = userID
	if run.CreatedAt.IsZero() {
		run.CreatedAt = time.Now().UTC()
	}
	f.runs = append(f.runs, run)
	return run, nil
}

func (f *fakeScheduleRunStore) UpdateKanbanScheduleRun(_ context.Context, userID string, run store.KanbanScheduleRun) (store.KanbanScheduleRun, error) {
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
	return store.KanbanScheduleRun{}, store.ErrNotFound
}

func (f *fakeScheduleRunStore) FinishKanbanScheduleRunsBySession(_ context.Context, userID, sessionID, status, summary, errMsg string) ([]store.KanbanScheduleRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now().UTC()
	var updated []store.KanbanScheduleRun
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

func (f *fakeScheduleRunStore) ListWorkspaceScheduleRuns(_ context.Context, userID, workspaceID, scheduleID string, limit int) ([]store.KanbanScheduleRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]store.KanbanScheduleRun, 0)
	for i := len(f.runs) - 1; i >= 0; i-- {
		r := f.runs[i]
		if r.OwnerUserID != userID || r.WorkspaceID != workspaceID {
			continue
		}
		if scheduleID != "" && r.ScheduleID != scheduleID {
			continue
		}
		out = append(out, r)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (f *fakeScheduleRunStore) HasScheduleRunForSlot(_ context.Context, userID, workspaceID, scheduleID string, slot time.Time) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.runs {
		if r.OwnerUserID == userID && r.WorkspaceID == workspaceID && r.ScheduleID == scheduleID &&
			r.ScheduledFor != nil && r.ScheduledFor.UTC().Equal(slot.UTC()) {
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeScheduleRunStore) HasRecentScheduleRun(_ context.Context, userID, workspaceID, scheduleID string, within time.Duration) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cutoff := time.Now().UTC().Add(-within)
	for _, r := range f.runs {
		if r.OwnerUserID == userID && r.WorkspaceID == workspaceID && r.ScheduleID == scheduleID &&
			r.Status != "skipped" && r.CreatedAt.After(cutoff) {
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeScheduleRunStore) ListEnabledScheduledWorkspaces(_ context.Context) ([]store.KanbanWorkspace, error) {
	if f.workspacesProvider == nil {
		return nil, nil
	}
	all := f.workspacesProvider()
	out := make([]store.KanbanWorkspace, 0)
	for _, kw := range all {
		for _, s := range kw.Schedules {
			if s.Enabled {
				out = append(out, kw)
				break
			}
		}
	}
	return out, nil
}

type recordedScheduleLaunch struct {
	UserID      string
	WorkspaceID string
	ScheduleID  string
	ProjectID   string
	Provider    string
	Prompt      string
}

// @owasp OWASP-A01-02, OWASP-A01-20, OWASP-A05-04, ASVS-V02-03, ASVS-V02-05, ASVS-V08-05, ASVS-V08-13
func TestKanbanWorkspaceScheduleValidationScopeAndTenantIsolation(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	srs := &fakeScheduleRunStore{}
	srv.resources = fs
	srv.scheduleRuns = srs

	fs.kanbanWorkspaces["kw-alice"] = store.KanbanWorkspace{
		ID:              "kw-alice",
		OwnerUserID:     "user-alice",
		Name:            "Alice Infra",
		ProjectIDs:      []string{"proj-alice"},
		SchedulesSeeded: true,
		Schedules: []store.KanbanScheduleTask{
			{
				ID:        "default-vuln-scan",
				Name:      "脆弱性調査",
				Category:  "vulnerability",
				Enabled:   false,
				IsDefault: true,
				CronExpr:  "0 9 * * *",
				Timezone:  "Asia/Tokyo",
				Prompt:    "Scan repo",
			},
		},
	}
	fs.kanbanWorkspaces["kw-bob"] = store.KanbanWorkspace{
		ID:              "kw-bob",
		OwnerUserID:     "user-bob",
		Name:            "Bob Infra",
		ProjectIDs:      []string{"proj-bob"},
		SchedulesSeeded: true,
		Schedules: []store.KanbanScheduleTask{
			{
				ID:       "default-vuln-scan",
				Name:     "脆弱性調査",
				Enabled:  false,
				CronExpr: "0 9 * * *",
				Timezone: "Asia/Tokyo",
				Prompt:   "Scan repo",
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

	// 1. Reject invalid cron expression
	recBadCron := doReq(alicePrincipal(), http.MethodPost, "/api/v1/kanban/workspaces", `{
		"name": "Bad Cron",
		"project_ids": ["proj-alice"],
		"schedules": [{
			"id": "s1",
			"name": "Bad",
			"enabled": false,
			"cron_expr": "99 99 * * *",
			"prompt": "test"
		}]
	}`)
	if recBadCron.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid cron_expr, got %d body=%s", recBadCron.Code, recBadCron.Body.String())
	}

	// 2. Reject invalid timezone
	recBadTZ := doReq(alicePrincipal(), http.MethodPost, "/api/v1/kanban/workspaces", `{
		"name": "Bad TZ",
		"project_ids": ["proj-alice"],
		"schedules": [{
			"id": "s1",
			"name": "Bad TZ",
			"enabled": false,
			"cron_expr": "0 9 * * *",
			"timezone": "Invalid/Nowhere",
			"prompt": "test"
		}]
	}`)
	if recBadTZ.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid timezone, got %d body=%s", recBadTZ.Code, recBadTZ.Body.String())
	}

	// 3. Reject cross-tenant agent_id and cross-tenant project_id
	recCrossAgent := doReq(alicePrincipal(), http.MethodPost, "/api/v1/kanban/workspaces", `{
		"name": "Cross Agent",
		"project_ids": ["proj-alice"],
		"schedules": [{
			"id": "s1",
			"name": "Steal Agent",
			"enabled": false,
			"cron_expr": "0 9 * * *",
			"agent_id": "agent-bob",
			"prompt": "test"
		}]
	}`)
	if recCrossAgent.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for cross-tenant agent_id, got %d body=%s", recCrossAgent.Code, recCrossAgent.Body.String())
	}

	recCrossProj := doReq(alicePrincipal(), http.MethodPost, "/api/v1/kanban/workspaces", `{
		"name": "Cross Proj",
		"project_ids": ["proj-alice"],
		"schedules": [{
			"id": "s1",
			"name": "Steal Project",
			"enabled": false,
			"cron_expr": "0 9 * * *",
			"project_id": "proj-bob",
			"prompt": "test"
		}]
	}`)
	if recCrossProj.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for cross-tenant project_id, got %d body=%s", recCrossProj.Code, recCrossProj.Body.String())
	}

	// 4. Reject empty prompt or overly long prompt (>4000 chars)
	recEmptyPrompt := doReq(alicePrincipal(), http.MethodPost, "/api/v1/kanban/workspaces", `{
		"name": "Empty Prompt",
		"project_ids": ["proj-alice"],
		"schedules": [{
			"id": "s1",
			"name": "No Prompt",
			"enabled": false,
			"cron_expr": "0 9 * * *",
			"prompt": "   "
		}]
	}`)
	if recEmptyPrompt.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty schedule prompt, got %d body=%s", recEmptyPrompt.Code, recEmptyPrompt.Body.String())
	}

	recLongPrompt := doReq(alicePrincipal(), http.MethodPost, "/api/v1/kanban/workspaces", `{
		"name": "Long Prompt",
		"project_ids": ["proj-alice"],
		"schedules": [{
			"id": "s1",
			"name": "Long",
			"enabled": false,
			"cron_expr": "0 9 * * *",
			"prompt": `+jsonString(strings.Repeat("x", 4001))+`
		}]
	}`)
	if recLongPrompt.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for overly long schedule prompt, got %d body=%s", recLongPrompt.Code, recLongPrompt.Body.String())
	}

	// 5. Privilege escalation guard: PAT with tasks:write ONLY (no workspace:write) cannot enable a schedule or trigger manual run
	tasksOnlyPAT := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "pat",
		Scopes:     []string{"tasks:write"},
	}

	recPATEnableCreate := doReq(tasksOnlyPAT, http.MethodPost, "/api/v1/kanban/workspaces", `{
		"name": "PAT Escalate Create",
		"project_ids": ["proj-alice"],
		"schedules": [{
			"id": "s1",
			"name": "Escalate",
			"enabled": true,
			"cron_expr": "0 9 * * *",
			"prompt": "run something"
		}]
	}`)
	if recPATEnableCreate.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when tasks:write-only PAT creates enabled schedule, got %d body=%s", recPATEnableCreate.Code, recPATEnableCreate.Body.String())
	}

	recPATEnableToggle := doReq(tasksOnlyPAT, http.MethodPost, "/api/v1/kanban/workspaces/kw-alice/schedules/default-vuln-scan/toggle", `{"enabled":true}`)
	if recPATEnableToggle.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when tasks:write-only PAT enables schedule via toggle, got %d body=%s", recPATEnableToggle.Code, recPATEnableToggle.Body.String())
	}

	recPATManualRun := doReq(tasksOnlyPAT, http.MethodPost, "/api/v1/kanban/workspaces/kw-alice/schedules/default-vuln-scan/run", `{}`)
	if recPATManualRun.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when tasks:write-only PAT triggers manual schedule run, got %d body=%s", recPATManualRun.Code, recPATManualRun.Body.String())
	}

	// 6. Cross-tenant toggle / manual run / schedule-runs / defaults are denied with 404
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/v1/kanban/workspaces/kw-bob/schedules/default-vuln-scan/toggle", `{"enabled":true}`},
		{http.MethodPost, "/api/v1/kanban/workspaces/kw-bob/schedules/default-vuln-scan/run", `{}`},
		{http.MethodGet, "/api/v1/kanban/workspaces/kw-bob/schedule-runs", ""},
		{http.MethodPost, "/api/v1/kanban/workspaces/kw-bob/schedules/defaults", `{}`},
	} {
		rec := doReq(alicePrincipal(), tc.method, tc.path, tc.body)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("cross-tenant %s %s: expected 404, got %d body=%s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

// @owasp OWASP-A01-20, ASVS-V08-13
func TestExistingWorkspacesBackfillDefaultSchedulesDisabledAndNewWorkspacesEnabled(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	srv.resources = fs

	// Pre-existing workspace created before scheduling feature existed (schedules_seeded=false)
	fs.kanbanWorkspaces["kw-legacy-vuln"] = store.KanbanWorkspace{
		ID:          "kw-legacy-vuln",
		OwnerUserID: "user-alice",
		Name:        "既存インフラ脆弱性ボード",
		ProjectIDs:  []string{"proj-alice"},
		LabelCatalog: []store.KanbanLabelDef{
			{Name: "kind:vuln", Group: "kind", Enabled: true},
		},
		SchedulesSeeded: false,
	}

	authed := srv.authedMux()
	doReq := func(p auth.Principal, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req = req.WithContext(auth.WithPrincipal(req.Context(), p))
		rec := httptest.NewRecorder()
		authed.ServeHTTP(rec, req)
		return rec
	}

	// 1. Listing existing workspaces automatically adds default tasks with enabled=false (default OFF!)
	recList := doReq(alicePrincipal(), http.MethodGet, "/api/v1/kanban/workspaces", "")
	if recList.Code != http.StatusOK {
		t.Fatalf("expected 200 listing workspaces, got %d body=%s", recList.Code, recList.Body.String())
	}
	var listResp struct {
		Workspaces []store.KanbanWorkspace `json:"workspaces"`
	}
	if err := json.Unmarshal(recList.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listResp.Workspaces) != 1 {
		t.Fatalf("expected 1 workspace, got %d", len(listResp.Workspaces))
	}
	legacy := listResp.Workspaces[0]
	if !legacy.SchedulesSeeded {
		t.Fatalf("expected SchedulesSeeded=true after backfill")
	}
	if len(legacy.Schedules) < 2 {
		t.Fatalf("expected default tasks added to existing workspace, got %+v", legacy.Schedules)
	}
	var sawVuln, sawStatus bool
	for _, sc := range legacy.Schedules {
		if sc.Enabled {
			t.Fatalf("existing workspace default task %q MUST be OFF (enabled=false)", sc.ID)
		}
		if sc.ID == "default-vuln-scan" {
			sawVuln = true
		}
		if sc.ID == "default-status-monitor" {
			sawStatus = true
		}
	}
	if !sawVuln || !sawStatus {
		t.Fatalf("expected vuln scan & status monitor defaults, got %+v", legacy.Schedules)
	}

	// 2. Toggle one default schedule ON via UI toggle endpoint
	recToggle := doReq(alicePrincipal(), http.MethodPost, "/api/v1/kanban/workspaces/kw-legacy-vuln/schedules/default-vuln-scan/toggle", `{"enabled":true}`)
	if recToggle.Code != http.StatusOK {
		t.Fatalf("expected 200 toggling schedule ON, got %d body=%s", recToggle.Code, recToggle.Body.String())
	}
	var toggleResp struct {
		Workspace store.KanbanWorkspace    `json:"workspace"`
		Schedule  store.KanbanScheduleTask `json:"schedule"`
	}
	if err := json.Unmarshal(recToggle.Body.Bytes(), &toggleResp); err != nil {
		t.Fatalf("decode toggle response: %v", err)
	}
	if !toggleResp.Schedule.Enabled {
		t.Fatalf("expected toggled schedule enabled=true")
	}
	for _, sc := range toggleResp.Workspace.Schedules {
		if sc.ID == "default-status-monitor" && sc.Enabled {
			t.Fatalf("other default schedule must remain OFF")
		}
	}

	// 3. Clearing all schedules on an already-seeded workspace persists [] and does NOT re-seed on next GET
	recClear := doReq(alicePrincipal(), http.MethodPut, "/api/v1/kanban/workspaces/kw-legacy-vuln", `{"schedules":[]}`)
	if recClear.Code != http.StatusOK {
		t.Fatalf("expected 200 clearing schedules, got %d body=%s", recClear.Code, recClear.Body.String())
	}
	recListAfterClear := doReq(alicePrincipal(), http.MethodGet, "/api/v1/kanban/workspaces", "")
	var listAfterClear struct {
		Workspaces []store.KanbanWorkspace `json:"workspaces"`
	}
	_ = json.Unmarshal(recListAfterClear.Body.Bytes(), &listAfterClear)
	if len(listAfterClear.Workspaces[0].Schedules) != 0 {
		t.Fatalf("user-deleted schedules must NOT be re-seeded automatically, got %+v", listAfterClear.Workspaces[0].Schedules)
	}

	// 4. Creating a brand new infra workspace (with schedules omitted) auto-adds core defaults ON for full-scope user
	recNew := doReq(alicePrincipal(), http.MethodPost, "/api/v1/kanban/workspaces", `{
		"name": "New Infra Ops",
		"project_ids": ["proj-alice"],
		"label_catalog": [{"name":"kind:vuln","group":"kind","enabled":true}]
	}`)
	if recNew.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating new workspace, got %d body=%s", recNew.Code, recNew.Body.String())
	}
	var created store.KanbanWorkspace
	_ = json.Unmarshal(recNew.Body.Bytes(), &created)
	if !created.SchedulesSeeded || len(created.Schedules) < 2 {
		t.Fatalf("expected new workspace to have seeded default schedules, got %+v", created)
	}
	var newVulnOn, newStatusOn bool
	for _, sc := range created.Schedules {
		if sc.ID == "default-vuln-scan" && sc.Enabled {
			newVulnOn = true
		}
		if sc.ID == "default-status-monitor" && sc.Enabled {
			newStatusOn = true
		}
	}
	if !newVulnOn || !newStatusOn {
		t.Fatalf("expected core default schedules enabled=true on newly created workspace, got %+v", created.Schedules)
	}
}

func TestWorkspaceSchedulerTickDeduplicationModesAndManualRun(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	fs.projects["proj-alice-2"] = store.Project{
		ID:              "proj-alice-2",
		OwnerUserID:     "user-alice",
		AgentID:         "agent-alice",
		Name:            "Alice Repo 2",
		RepoPath:        "/workspace/repo-2",
		DefaultProvider: "codex",
	}
	fs.projects["proj-alice"] = store.Project{
		ID:              "proj-alice",
		OwnerUserID:     "user-alice",
		AgentID:         "agent-alice",
		Name:            "Alice Repo 1",
		RepoPath:        "/workspace/repo-1",
		DefaultProvider: "claude",
	}

	fs.kanbanWorkspaces["kw-ops"] = store.KanbanWorkspace{
		ID:              "kw-ops",
		OwnerUserID:     "user-alice",
		Name:            "Prod Vuln Ops",
		ProjectIDs:      []string{"proj-alice", "proj-alice-2"},
		SchedulesSeeded: true,
		Schedules: []store.KanbanScheduleTask{
			{
				ID:            "default-vuln-scan",
				Name:          "脆弱性調査",
				Category:      "vulnerability",
				Enabled:       true,
				IsDefault:     true,
				CronExpr:      "0 9 * * *",
				Timezone:      "Asia/Tokyo",
				ExecutionMode: "per_project",
				Prompt:        "Scan {{project.name}} in {{workspace.name}} ({{workspace.id}})",
				CooldownSec:   300,
			},
			{
				ID:            "default-status-monitor",
				Name:          "ステータス監視",
				Category:      "status_monitor",
				Enabled:       true,
				IsDefault:     true,
				CronExpr:      "0 * * * *",
				Timezone:      "Asia/Tokyo",
				ExecutionMode: "workspace",
				Prompt:        "Monitor {{workspace.name}}",
				CooldownSec:   300,
			},
			{
				ID:            "disabled-task",
				Name:          "無効タスク",
				Enabled:       false,
				CronExpr:      "* * * * *",
				Timezone:      "Asia/Tokyo",
				ExecutionMode: "workspace",
				Prompt:        "Should never fire",
			},
		},
	}

	srs := &fakeScheduleRunStore{
		workspacesProvider: func() []store.KanbanWorkspace {
			fs.mu.RLock()
			defer fs.mu.RUnlock()
			out := make([]store.KanbanWorkspace, 0, len(fs.kanbanWorkspaces))
			for _, kw := range fs.kanbanWorkspaces {
				out = append(out, kw)
			}
			return out
		},
	}

	var mu sync.Mutex
	var launches []recordedScheduleLaunch
	var failNext bool
	srv.resources = fs
	srv.scheduleRuns = srs
	srv.scheduleLauncher = func(_ context.Context, userID string, kw store.KanbanWorkspace, sched store.KanbanScheduleTask, proj *store.Project, prompt string) (string, string, string, string, error) {
		mu.Lock()
		defer mu.Unlock()
		if failNext {
			failNext = false
			return "", "", "", "", errors.New("target agent is offline")
		}
		pid := ""
		prov := sched.Provider
		if proj != nil {
			pid = proj.ID
			if prov == "" {
				prov = proj.DefaultProvider
			}
		}
		launches = append(launches, recordedScheduleLaunch{
			UserID:      userID,
			WorkspaceID: kw.ID,
			ScheduleID:  sched.ID,
			ProjectID:   pid,
			Provider:    prov,
			Prompt:      prompt,
		})
		return "sess-" + itoa(len(launches)), "agent-alice", prov, "Launched OK", nil
	}

	jst, _ := time.LoadLocation("Asia/Tokyo")
	// 1. At 09:00 JST: vuln-scan (per_project -> 2 projects) AND status-monitor (workspace -> 1 run) should both fire; disabled-task must NOT fire
	nineAM := time.Date(2026, 12, 21, 9, 0, 10, 0, jst)
	srv.RunDueWorkspaceSchedules(context.Background(), nineAM)

	mu.Lock()
	if len(launches) != 3 {
		t.Fatalf("expected 3 launches at 09:00 JST (2 per_project + 1 workspace), got %d: %+v", len(launches), launches)
	}
	var vulnPrompts []string
	var statusCount int
	for _, l := range launches {
		if l.ScheduleID == "disabled-task" {
			t.Fatalf("disabled schedule must not run")
		}
		if l.ScheduleID == "default-vuln-scan" {
			vulnPrompts = append(vulnPrompts, l.Prompt)
		}
		if l.ScheduleID == "default-status-monitor" {
			statusCount++
		}
	}
	mu.Unlock()
	if len(vulnPrompts) != 2 || statusCount != 1 {
		t.Fatalf("unexpected launch split: vuln=%d status=%d", len(vulnPrompts), statusCount)
	}
	if !strings.Contains(vulnPrompts[0], "Prod Vuln Ops") || !strings.Contains(vulnPrompts[0], "kw-ops") {
		t.Fatalf("expected rendered workspace variables in prompt, got %q", vulnPrompts[0])
	}

	// 2. Second tick in the SAME minute (09:00:40 JST) must NOT double-fire!
	srv.RunDueWorkspaceSchedules(context.Background(), time.Date(2026, 12, 21, 9, 0, 40, 0, jst))
	mu.Lock()
	if len(launches) != 3 {
		t.Fatalf("expected no duplicate launches in same minute slot, got %d", len(launches))
	}
	mu.Unlock()

	// 3. Manual run endpoint works even for a disabled schedule and records failure cleanly
	mu.Lock()
	failNext = true
	mu.Unlock()
	authed := srv.authedMux()
	reqRun := httptest.NewRequest(http.MethodPost, "/api/v1/kanban/workspaces/kw-ops/schedules/disabled-task/run", bytes.NewBufferString(`{}`))
	reqRun = reqRun.WithContext(auth.WithPrincipal(reqRun.Context(), alicePrincipal()))
	recRun := httptest.NewRecorder()
	authed.ServeHTTP(recRun, reqRun)
	if recRun.Code != http.StatusOK {
		t.Fatalf("expected 200 on manual run (reporting failed run record), got %d body=%s", recRun.Code, recRun.Body.String())
	}
	var runResp struct {
		Runs []store.KanbanScheduleRun `json:"runs"`
	}
	if err := json.Unmarshal(recRun.Body.Bytes(), &runResp); err != nil {
		t.Fatalf("decode runResp: %v", err)
	}
	if len(runResp.Runs) != 1 || runResp.Runs[0].Status != "failed" || !strings.Contains(runResp.Runs[0].ErrorMessage, "offline") {
		t.Fatalf("expected failed run recorded cleanly, got %+v", runResp.Runs)
	}

	// 4. List schedule runs endpoint returns history
	reqHistory := httptest.NewRequest(http.MethodGet, "/api/v1/kanban/workspaces/kw-ops/schedule-runs", nil)
	reqHistory = reqHistory.WithContext(auth.WithPrincipal(reqHistory.Context(), alicePrincipal()))
	recHistory := httptest.NewRecorder()
	authed.ServeHTTP(recHistory, reqHistory)
	if recHistory.Code != http.StatusOK {
		t.Fatalf("expected 200 listing schedule runs, got %d body=%s", recHistory.Code, recHistory.Body.String())
	}
	var histResp struct {
		Runs []store.KanbanScheduleRun `json:"runs"`
	}
	_ = json.Unmarshal(recHistory.Body.Bytes(), &histResp)
	if len(histResp.Runs) != 4 {
		t.Fatalf("expected 4 schedule run records, got %d", len(histResp.Runs))
	}
}

func TestKanbanScheduleProjectAndAgentAlignment(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	srs := &fakeScheduleRunStore{}
	srv.resources = fs
	srv.scheduleRuns = srs

	fs.agents["agent-a"] = store.Agent{
		ID:          "agent-a",
		OwnerUserID: "user-alice",
		Name:        "machine-a",
		Status:      "online",
		Providers:   []string{"claude", "codex"},
	}
	fs.agents["agent-b"] = store.Agent{
		ID:          "agent-b",
		OwnerUserID: "user-alice",
		Name:        "machine-b",
		Status:      "online",
		Providers:   []string{"claude", "codex"},
	}
	fs.agents["agent-c"] = store.Agent{
		ID:          "agent-c",
		OwnerUserID: "user-alice",
		Name:        "machine-c",
		Status:      "online",
		Providers:   []string{"claude"},
	}
	fs.projects["proj-a"] = store.Project{
		ID:              "proj-a",
		OwnerUserID:     "user-alice",
		AgentID:         "agent-a",
		Name:            "Repo A",
		RepoPath:        "/workspace/repo-a",
		DefaultProvider: "claude",
	}
	fs.projects["proj-b"] = store.Project{
		ID:              "proj-b",
		OwnerUserID:     "user-alice",
		AgentID:         "agent-b",
		Name:            "Repo B",
		RepoPath:        "/workspace/repo-b",
		DefaultProvider: "claude",
	}

	authed := srv.authedMux()
	doReq := func(p auth.Principal, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req = req.WithContext(auth.WithPrincipal(req.Context(), p))
		rec := httptest.NewRecorder()
		authed.ServeHTTP(rec, req)
		return rec
	}

	// 1. Validation rejects a schedule whose project_id belongs to agent-a while agent_id is agent-b
	recMismatch := doReq(alicePrincipal(), http.MethodPost, "/api/v1/kanban/workspaces", `{
		"name": "Mismatch Workspace",
		"project_ids": ["proj-a", "proj-b"],
		"schedules": [{
			"id": "sched-mismatch",
			"name": "Mismatched Schedule",
			"enabled": false,
			"cron_expr": "0 9 * * *",
			"project_id": "proj-a",
			"agent_id": "agent-b",
			"prompt": "check repo"
		}]
	}`)
	if recMismatch.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when schedule project_id and agent_id belong to different machines, got %d body=%s", recMismatch.Code, recMismatch.Body.String())
	}

	// 2. Execution target selection aligns project with configured schedule agent_id
	kw := store.KanbanWorkspace{
		ID:              "kw-multi-host",
		OwnerUserID:     "user-alice",
		Name:            "Multi Host Workspace",
		ProjectIDs:      []string{"proj-a", "proj-b"},
		SchedulesSeeded: true,
	}
	fs.kanbanWorkspaces[kw.ID] = kw

	var launchedProjects []string
	srv.scheduleLauncher = func(_ context.Context, _ string, _ store.KanbanWorkspace, _ store.KanbanScheduleTask, proj *store.Project, _ string) (string, string, string, string, error) {
		pid := ""
		if proj != nil {
			pid = proj.ID
		}
		launchedProjects = append(launchedProjects, pid)
		return "sess-1", "agent-b", "claude", "ok", nil
	}

	// 2a. workspace mode with agent_id=agent-b must pick proj-b (not proj-a)
	launchedProjects = nil
	wsSched := store.KanbanScheduleTask{
		ID:            "ws-on-b",
		Name:          "Workspace Run on B",
		Enabled:       true,
		CronExpr:      "0 9 * * *",
		ExecutionMode: "workspace",
		AgentID:       "agent-b",
		Prompt:        "check {{project.name}}",
	}
	runs := srv.executeWorkspaceSchedule(context.Background(), "user-alice", kw, wsSched, "manual", nil, time.Now())
	if len(runs) != 1 || runs[0].Status != "running" || runs[0].FinishedAt != nil {
		t.Fatalf("expected 1 running run with nil FinishedAt, got %+v", runs)
	}
	if len(launchedProjects) != 1 || launchedProjects[0] != "proj-b" {
		t.Fatalf("expected workspace schedule pinned to agent-b to select proj-b, got %+v", launchedProjects)
	}

	// 2b. per_project mode with agent_id=agent-b must only run projects on agent-b
	launchedProjects = nil
	perProjSched := store.KanbanScheduleTask{
		ID:            "per-proj-on-b",
		Name:          "Per Project on B",
		Enabled:       true,
		CronExpr:      "0 9 * * *",
		ExecutionMode: "per_project",
		AgentID:       "agent-b",
		Prompt:        "check {{project.name}}",
	}
	runsPerProj := srv.executeWorkspaceSchedule(context.Background(), "user-alice", kw, perProjSched, "manual", nil, time.Now())
	if len(runsPerProj) != 1 || runsPerProj[0].Status != "running" || runsPerProj[0].FinishedAt != nil {
		t.Fatalf("expected 1 running run with nil FinishedAt for agent-b project, got %+v", runsPerProj)
	}
	if len(launchedProjects) != 1 || launchedProjects[0] != "proj-b" {
		t.Fatalf("expected per_project schedule pinned to agent-b to run only proj-b, got %+v", launchedProjects)
	}

	// 2c. per_project mode with agent_id=agent-c (no matching projects) fails cleanly without launching mismatched projects
	launchedProjects = nil
	noMatchSched := store.KanbanScheduleTask{
		ID:            "per-proj-on-c",
		Name:          "Per Project on C",
		Enabled:       true,
		CronExpr:      "0 9 * * *",
		ExecutionMode: "per_project",
		AgentID:       "agent-c",
		Prompt:        "check {{project.name}}",
	}
	runsNoMatch := srv.executeWorkspaceSchedule(context.Background(), "user-alice", kw, noMatchSched, "manual", nil, time.Now())
	if len(runsNoMatch) != 1 || runsNoMatch[0].Status != "failed" {
		t.Fatalf("expected failed run when no workspace project matches configured agent, got %+v", runsNoMatch)
	}
	if len(launchedProjects) != 0 {
		t.Fatalf("expected zero launches when no project matches agent-c, got %+v", launchedProjects)
	}

	// 3. Direct target agent resolution rejects project/schedule agent mismatch
	projA := fs.projects["proj-a"]
	_, err := srv.resolveScheduleTargetAgent(context.Background(), "user-alice", store.KanbanScheduleTask{AgentID: "agent-b"}, &projA, "claude")
	if err == nil {
		t.Fatalf("expected error when schedule agent_id (agent-b) conflicts with project agent_id (agent-a)")
	}
	// When schedule agent_id is empty, resolves to project's assigned agent (agent-a)
	srv.hub = nil // treat non-revoked agents as online in unit test
	ag, err := srv.resolveScheduleTargetAgent(context.Background(), "user-alice", store.KanbanScheduleTask{}, &projA, "claude")
	if err != nil {
		t.Fatalf("expected project agent-a to be resolved, got err=%v", err)
	}
	if ag.ID != "agent-a" {
		t.Fatalf("expected agent-a, got %q", ag.ID)
	}
}

func TestScheduleRunLifecycleFollowsSessionStatus(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	srs := &fakeScheduleRunStore{}
	srv.resources = fs
	srv.scheduleRuns = srs

	kw := store.KanbanWorkspace{
		ID:          "kw-lifecycle",
		OwnerUserID: "user-alice",
		Name:        "Lifecycle WS",
	}
	sched := store.KanbanScheduleTask{
		ID:            "sched-life",
		Name:          "Lifecycle Schedule",
		Enabled:       true,
		CronExpr:      "0 9 * * *",
		ExecutionMode: "workspace",
		Prompt:        "run check",
	}

	var nextSessID string
	var launchErr error
	srv.scheduleLauncher = func(_ context.Context, _ string, _ store.KanbanWorkspace, _ store.KanbanScheduleTask, _ *store.Project, _ string) (string, string, string, string, error) {
		return nextSessID, "agent-1", "claude", "launched", launchErr
	}

	// 1. Successful launch stays "running" with nil FinishedAt
	nextSessID = "sess-ok"
	runs := srv.executeWorkspaceSchedule(context.Background(), "user-alice", kw, sched, "manual", nil, time.Now())
	if len(runs) != 1 {
		t.Fatalf("expected 1 run, got %+v", runs)
	}
	if runs[0].Status != "running" || runs[0].FinishedAt != nil || runs[0].SessionID != "sess-ok" {
		t.Fatalf("expected running run with session_id=sess-ok and nil FinishedAt, got %+v", runs[0])
	}

	// Cross-user completion must not affect user-alice's run
	srv.handleSessionTerminalStatus("user-bob", store.AgentSession{ID: "sess-ok"}, "completed", "bob done")
	got, _ := srs.ListWorkspaceScheduleRuns(context.Background(), "user-alice", kw.ID, sched.ID, 10)
	if got[0].Status != "running" {
		t.Fatalf("expected cross-user completion to be ignored, got %+v", got[0])
	}

	// Session completed -> run becomes "succeeded" with FinishedAt set
	srv.handleSessionTerminalStatus("user-alice", store.AgentSession{ID: "sess-ok"}, "completed", "all checks passed")
	got, _ = srs.ListWorkspaceScheduleRuns(context.Background(), "user-alice", kw.ID, sched.ID, 10)
	if got[0].Status != "succeeded" || got[0].FinishedAt == nil || got[0].Summary != "all checks passed" {
		t.Fatalf("expected succeeded run with summary and FinishedAt, got %+v", got[0])
	}

	// 2. Session failed -> run becomes "failed" with ErrorMessage and FinishedAt
	nextSessID = "sess-fail"
	runsFail := srv.executeWorkspaceSchedule(context.Background(), "user-alice", kw, sched, "manual", nil, time.Now())
	if runsFail[0].Status != "running" {
		t.Fatalf("expected running run before session fails, got %+v", runsFail[0])
	}
	srv.handleSessionTerminalStatus("user-alice", store.AgentSession{ID: "sess-fail"}, "failed", "provider crashed")
	got, _ = srs.ListWorkspaceScheduleRuns(context.Background(), "user-alice", kw.ID, sched.ID, 10)
	if got[0].Status != "failed" || got[0].FinishedAt == nil || got[0].ErrorMessage != "provider crashed" {
		t.Fatalf("expected failed run with error_message and FinishedAt, got %+v", got[0])
	}

	// 3. Session cancelled -> run becomes "failed" with non-empty ErrorMessage
	nextSessID = "sess-cancel"
	srv.executeWorkspaceSchedule(context.Background(), "user-alice", kw, sched, "manual", nil, time.Now())
	srv.handleSessionTerminalStatus("user-alice", store.AgentSession{ID: "sess-cancel"}, "cancelled", "")
	got, _ = srs.ListWorkspaceScheduleRuns(context.Background(), "user-alice", kw.ID, sched.ID, 10)
	if got[0].Status != "failed" || got[0].FinishedAt == nil || got[0].ErrorMessage == "" {
		t.Fatalf("expected failed run on session cancel, got %+v", got[0])
	}

	// 4. Launch error immediately marks run as "failed"
	nextSessID = ""
	launchErr = errors.New("agent unreachable")
	runsErr := srv.executeWorkspaceSchedule(context.Background(), "user-alice", kw, sched, "manual", nil, time.Now())
	if len(runsErr) != 1 || runsErr[0].Status != "failed" || runsErr[0].FinishedAt == nil || !strings.Contains(runsErr[0].ErrorMessage, "agent unreachable") {
		t.Fatalf("expected immediate failed run on launch error, got %+v", runsErr)
	}
}

// @owasp OWASP-A01-22, ASVS-V08-14
func TestExecuteWorkspaceScheduleEnforcesProjectScopeAndNoParentRootFallback(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	srs := &fakeScheduleRunStore{}
	srv.resources = fs
	srv.scheduleRuns = srs

	fs.projects["proj-in"] = store.Project{
		ID:          "proj-in",
		OwnerUserID: "user-alice",
		Name:        "In Scope Repo",
		AgentID:     "agent-alice",
		RepoPath:    "/home/dev/workspace/in-scope",
	}
	fs.projects["proj-out"] = store.Project{
		ID:          "proj-out",
		OwnerUserID: "user-alice",
		Name:        "Out Of Scope Repo",
		AgentID:     "agent-alice",
		RepoPath:    "/home/dev/workspace/out-of-scope",
	}

	kw := store.KanbanWorkspace{
		ID:          "kw-strict",
		OwnerUserID: "user-alice",
		Name:        "Strict Security WS",
		ProjectIDs:  []string{"proj-in"},
	}

	launchCount := 0
	srv.scheduleLauncher = func(_ context.Context, _ string, _ store.KanbanWorkspace, _ store.KanbanScheduleTask, _ *store.Project, _ string) (string, string, string, string, error) {
		launchCount++
		return "sess-should-not-run", "agent-alice", "claude", "ok", nil
	}

	// 1. Schedule explicitly targeting a project OUTSIDE workspace scope must fail without launching.
	outOfScopeSched := store.KanbanScheduleTask{
		ID:            "sched-out",
		Name:          "Out of scope vuln scan",
		Enabled:       true,
		CronExpr:      "0 9 * * *",
		ExecutionMode: "per_project",
		ProjectID:     "proj-out",
		Prompt:        "vuln scan",
	}
	runsOut := srv.executeWorkspaceSchedule(context.Background(), "user-alice", kw, outOfScopeSched, "manual", nil, time.Now())
	if launchCount != 0 {
		t.Fatalf("expected 0 launches for out-of-scope project_id, got %d", launchCount)
	}
	if len(runsOut) != 1 || runsOut[0].Status != "failed" || !strings.Contains(runsOut[0].ErrorMessage, "outside workspace scope") {
		t.Fatalf("expected failed run mentioning outside workspace scope, got %+v", runsOut)
	}

	// 2. per_project schedule on a workspace with NO matched projects must fail cleanly instead of launching with proj=nil.
	kwEmpty := store.KanbanWorkspace{
		ID:          "kw-empty",
		OwnerUserID: "user-alice",
		Name:        "Empty WS",
		ProjectCEL:  `project.name == "nonexistent-project"`,
	}
	perProjSched := store.KanbanScheduleTask{
		ID:            "sched-per-proj",
		Name:          "Per project vuln scan",
		Enabled:       true,
		CronExpr:      "0 9 * * *",
		ExecutionMode: "per_project",
		Prompt:        "vuln scan",
	}
	runsEmpty := srv.executeWorkspaceSchedule(context.Background(), "user-alice", kwEmpty, perProjSched, "manual", nil, time.Now())
	if launchCount != 0 {
		t.Fatalf("expected 0 launches when per_project workspace has 0 matched projects, got %d", launchCount)
	}
	if len(runsEmpty) != 1 || runsEmpty[0].Status != "failed" {
		t.Fatalf("expected failed run when per_project workspace has no matched projects, got %+v", runsEmpty)
	}
}
