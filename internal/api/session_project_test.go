package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/store"
)

// @owasp OWASP-A01-01, ASVS-V08-03
func TestHandleCreateSessionRejectsUnknownOrOtherUsersProjectID(t *testing.T) {
	srv := newTestServer(t)
	fake := newFakeTenantResourceStore()
	srv.resources = fake

	alice := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "session",
	}

	cases := []struct {
		name      string
		projectID string
	}{
		{name: "other user's project", projectID: "proj-bob"},
		{name: "nonexistent project", projectID: "proj-missing"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"project_id":"` + tc.projectID + `","agent_id":"agent-alice","provider":"agy","prompt":"質問があります"}`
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

func TestResolveSessionProjectBinding(t *testing.T) {
	projWithPath := store.Project{
		ID:              "proj-1",
		AgentID:         "agent-1",
		Name:            "vibe-planet",
		RepoPath:        "/home/alice/workspace/vibe-planet",
		DefaultProvider: "agy",
	}
	projWithoutPath := store.Project{
		ID:              "proj-empty",
		AgentID:         "agent-2",
		Name:            "remote-only",
		RepoPath:        "",
		DefaultProvider: "claude",
	}

	cases := []struct {
		name                  string
		proj                  *store.Project
		reqAgentID            string
		reqWorkDir            string
		reqProvider           string
		reqProvisionWorkspace bool
		reqBranch             string
		reqCreateWorktree     bool
		wantProvision         bool
		wantProjectID         string
		wantAgentID           string
		wantWorkDir           string
		wantProvider          string
		wantErr               bool
	}{
		{
			name:          "direct chat with project uses project defaults and skips workspace provisioning",
			proj:          &projWithPath,
			wantProvision: false,
			wantProjectID: "proj-1",
			wantAgentID:   "agent-1",
			wantWorkDir:   "/home/alice/workspace/vibe-planet",
			wantProvider:  "agy",
		},
		{
			name:          "direct chat with repo-less project preserves project_id without provisioning",
			proj:          &projWithoutPath,
			reqProvider:   "codex",
			wantProvision: false,
			wantProjectID: "proj-empty",
			wantAgentID:   "agent-2",
			wantWorkDir:   "",
			wantProvider:  "codex",
		},
		{
			name:              "worktree creation mode preserves project_id and explicit work_dir",
			proj:              &projWithPath,
			reqAgentID:        "agent-1",
			reqWorkDir:        "/home/alice/workspace/vibe-planet",
			reqProvider:       "agy",
			reqCreateWorktree: true,
			reqBranch:         "feat/project-fix",
			wantProvision:     false,
			wantProjectID:     "proj-1",
			wantAgentID:       "agent-1",
			wantWorkDir:       "/home/alice/workspace/vibe-planet",
			wantProvider:      "agy",
		},
		{
			name:                  "explicit provision_workspace flag enables workspace provisioning",
			proj:                  &projWithPath,
			reqProvisionWorkspace: true,
			wantProvision:         true,
			wantProjectID:         "proj-1",
			wantAgentID:           "agent-1",
			wantWorkDir:           "/home/alice/workspace/vibe-planet",
			wantProvider:          "agy",
		},
		{
			name:          "legacy branch-only project request keeps workspace provisioning compatibility",
			proj:          &projWithPath,
			reqBranch:     "vp/legacy",
			wantProvision: true,
			wantProjectID: "proj-1",
			wantAgentID:   "agent-1",
			wantWorkDir:   "/home/alice/workspace/vibe-planet",
			wantProvider:  "agy",
		},
		{
			name:       "rejects mismatched agent_id when project is assigned to another machine",
			proj:       &projWithPath,
			reqAgentID: "agent-other",
			wantErr:    true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveSessionProjectBinding(
				tc.proj,
				tc.reqAgentID,
				tc.reqWorkDir,
				tc.reqProvider,
				tc.reqProvisionWorkspace,
				tc.reqBranch,
				tc.reqCreateWorktree,
			)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %s, got binding %+v", tc.name, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.ProvisionWorkspace != tc.wantProvision {
				t.Fatalf("ProvisionWorkspace=%v want %v", got.ProvisionWorkspace, tc.wantProvision)
			}
			if got.ProjectID != tc.wantProjectID {
				t.Fatalf("ProjectID=%q want %q", got.ProjectID, tc.wantProjectID)
			}
			if got.AgentID != tc.wantAgentID {
				t.Fatalf("AgentID=%q want %q", got.AgentID, tc.wantAgentID)
			}
			if got.WorkDir != tc.wantWorkDir {
				t.Fatalf("WorkDir=%q want %q", got.WorkDir, tc.wantWorkDir)
			}
			if got.Provider != tc.wantProvider {
				t.Fatalf("Provider=%q want %q", got.Provider, tc.wantProvider)
			}
		})
	}
}

func TestHandleCreateSessionRejectsMismatchedProjectAgent(t *testing.T) {
	srv := newTestServer(t)
	fake := newFakeTenantResourceStore()
	fake.projects["proj-beta"] = store.Project{
		ID:          "proj-beta",
		OwnerUserID: "user-alice",
		AgentID:     "agent-beta",
		Name:        "beta-only",
		RepoPath:    "/Users/beta/code/beta-only",
	}
	fake.agents["agent-beta"] = store.Agent{
		ID:          "agent-beta",
		OwnerUserID: "user-alice",
		Name:        "machine-beta",
		Status:      "online",
	}
	srv.resources = fake

	alice := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "session",
	}

	body := `{"project_id":"proj-beta","agent_id":"agent-alice","provider":"agy","prompt":"hello"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sessions", bytes.NewBufferString(body))
	req = req.WithContext(auth.WithPrincipal(req.Context(), alice))
	rec := httptest.NewRecorder()

	srv.handleCreateSessionAPI(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request when project_id and agent_id belong to different machines, got %d (body=%s)", rec.Code, rec.Body.String())
	}
}

func TestResolveDirectSessionTargetAgent(t *testing.T) {
	agents := []store.Agent{
		{ID: "agent-a", Name: "machine-a", Status: "online", AllowedRoots: []string{"/home/elda/workspace"}},
		{ID: "agent-b", Name: "machine-b", Status: "online", AllowedRoots: []string{"/home/elda/workspace"}},
	}
	isOnline := func(id string) bool { return id == "agent-a" || id == "agent-b" }
	dirExists := func(agentID, dir string) bool {
		return agentID == "agent-b" && dir == "/home/elda/workspace/only-on-b"
	}

	t.Run("auto agent picks the online machine where requested project work_dir exists", func(t *testing.T) {
		got, err := resolveDirectSessionTargetAgent("", "/home/elda/workspace/only-on-b", false, agents, isOnline, dirExists)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.ID != "agent-b" {
			t.Fatalf("expected agent-b where directory exists, got %q", got.ID)
		}
	})

	t.Run("auto agent fails when requested project work_dir exists on no online machine", func(t *testing.T) {
		if got, err := resolveDirectSessionTargetAgent("", "/home/elda/workspace/nonexistent", false, agents, isOnline, dirExists); err == nil {
			t.Fatalf("expected error when directory exists on no machine, got %q", got.ID)
		}
	})

	t.Run("explicit agent fails when requested work_dir does not exist on that machine", func(t *testing.T) {
		if got, err := resolveDirectSessionTargetAgent("agent-a", "/home/elda/workspace/only-on-b", false, agents, isOnline, dirExists); err == nil {
			t.Fatalf("expected error when directory does not exist on explicit agent-a, got %q", got.ID)
		}
	})

	t.Run("explicit agent succeeds when requested work_dir exists on that machine", func(t *testing.T) {
		got, err := resolveDirectSessionTargetAgent("agent-b", "/home/elda/workspace/only-on-b", false, agents, isOnline, dirExists)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.ID != "agent-b" {
			t.Fatalf("expected agent-b, got %q", got.ID)
		}
	})

	t.Run("resuming external session skips strict directory check", func(t *testing.T) {
		got, err := resolveDirectSessionTargetAgent("agent-a", "/home/elda/workspace/deleted-local-cwd", true, agents, isOnline, dirExists)
		if err != nil {
			t.Fatalf("unexpected error on external session resume: %v", err)
		}
		if got.ID != "agent-a" {
			t.Fatalf("expected agent-a, got %q", got.ID)
		}
	})
}

func TestHandleCreateAndUpdateTaskRejectsMismatchedProjectAgent(t *testing.T) {
	srv := newTestServer(t)
	fake := newFakeTenantResourceStore()
	fake.projects["proj-beta"] = store.Project{
		ID:          "proj-beta",
		OwnerUserID: "user-alice",
		AgentID:     "agent-beta",
		Name:        "beta-only",
		RepoPath:    "/Users/beta/code/beta-only",
	}
	fake.agents["agent-beta"] = store.Agent{
		ID:          "agent-beta",
		OwnerUserID: "user-alice",
		Name:        "machine-beta",
		Status:      "online",
	}
	fake.tasks["task-beta"] = store.Task{
		ID:          "task-beta",
		OwnerUserID: "user-alice",
		ProjectID:   "proj-beta",
		Title:       "Beta task",
		Status:      "todo",
	}
	srv.resources = fake

	alice := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "session",
	}

	// CreateTask with mismatched target_agent_id -> 400
	reqCreate := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewBufferString(`{"project_id":"proj-beta","title":"Wrong machine","target_agent_id":"agent-alice"}`))
	reqCreate = reqCreate.WithContext(auth.WithPrincipal(reqCreate.Context(), alice))
	recCreate := httptest.NewRecorder()
	srv.handleCreateTask(recCreate, reqCreate)
	if recCreate.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on CreateTask with mismatched project agent, got %d (body=%s)", recCreate.Code, recCreate.Body.String())
	}

	// UpdateTask with mismatched target_agent_id -> 400
	reqUpdate := httptest.NewRequest(http.MethodPut, "/api/v1/tasks/task-beta", bytes.NewBufferString(`{"target_agent_id":"agent-alice"}`))
	reqUpdate.SetPathValue("id", "task-beta")
	reqUpdate = reqUpdate.WithContext(auth.WithPrincipal(reqUpdate.Context(), alice))
	recUpdate := httptest.NewRecorder()
	srv.handleUpdateTask(recUpdate, reqUpdate)
	if recUpdate.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on UpdateTask with mismatched project agent, got %d (body=%s)", recUpdate.Code, recUpdate.Body.String())
	}
}

func TestValidateSessionPromptWorkDir(t *testing.T) {
	dirExists := func(agentID, dir string) bool {
		return agentID == "agent-b" && dir == "/home/elda/workspace/beta-only"
	}

	t.Run("rejects existing session when work_dir does not exist on machine", func(t *testing.T) {
		err := validateSessionPromptWorkDir(
			"agent-a",
			"machine-a",
			"/home/elda/workspace/beta-only",
			"",
			dirExists,
		)
		if err == nil {
			t.Fatalf("expected error when session work_dir does not exist on agent-a")
		}
	})

	t.Run("allows existing session when work_dir exists on machine", func(t *testing.T) {
		err := validateSessionPromptWorkDir(
			"agent-b",
			"machine-b",
			"/home/elda/workspace/beta-only",
			"",
			dirExists,
		)
		if err != nil {
			t.Fatalf("unexpected error when work_dir exists: %v", err)
		}
	})

	t.Run("skips strict check when resuming external CLI session", func(t *testing.T) {
		err := validateSessionPromptWorkDir(
			"agent-a",
			"machine-a",
			"/home/elda/workspace/deleted-local-cwd",
			"ext-sess-123",
			dirExists,
		)
		if err != nil {
			t.Fatalf("unexpected error for external CLI session resume: %v", err)
		}
	})
}

func TestHandlePromptSessionRejectsMissingDirectoryBeforeMutatingStore(t *testing.T) {
	srv := newTestServer(t)
	fake := newFakeTenantResourceStore()
	fake.projects["proj-missing-dir"] = store.Project{
		ID:          "proj-missing-dir",
		OwnerUserID: "user-alice",
		AgentID:     "agent-alice",
		Name:        "missing-dir-proj",
		RepoPath:    "/home/alice/workspace/does-not-exist",
	}
	fake.sessions["sess-missing-dir"] = store.AgentSession{
		ID:          "sess-missing-dir",
		OwnerUserID: "user-alice",
		ProjectID:   "proj-missing-dir",
		AgentID:     "agent-alice",
		WorkDir:     "",
		Provider:    "agy",
		Status:      "completed",
	}
	srv.resources = fake
	srv.isAgentOnlineFn = func(userID, agentID string) bool {
		return userID == "user-alice" && agentID == "agent-alice"
	}
	srv.dirExistsFn = func(userID, agentID, dir string) bool {
		return false
	}

	alice := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "session",
	}

	// srv.store is nil: if handlePromptSession attempts to append user_prompt or update status
	// before checking directory existence, it will panic instead of returning 400.
	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/sessions/sess-missing-dir/prompt",
		bytes.NewBufferString(`{"prompt":"続きをお願い"}`),
	)
	req.SetPathValue("id", "sess-missing-dir")
	req = req.WithContext(auth.WithPrincipal(req.Context(), alice))
	rec := httptest.NewRecorder()

	srv.handlePromptSession(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request when session directory does not exist on machine, got %d (body=%s)", rec.Code, rec.Body.String())
	}
}

func TestResolveWorkspaceReuseWorkDirRejectsWhenNoMatchedProjectDirExists(t *testing.T) {
	ag := store.Agent{
		ID:           "agent-a",
		Name:         "machine-a",
		AllowedRoots: []string{"/home/elda/workspace"},
	}
	proj := store.Project{
		ID:       "proj-b",
		Name:     "beta-only",
		RepoPath: "/home/elda/workspace/beta-only",
	}
	missingProbe := func(dir string) bool { return false }

	if dir, ok := resolveWorkspaceReuseWorkDir(ag, &proj, []store.Project{proj}, "/home/elda/workspace/beta-only", missingProbe); ok {
		t.Fatalf("expected reuse to be rejected when no matched project directory exists on agent-a, got ok=true dir=%q", dir)
	}

	existsProbe := func(dir string) bool { return dir == "/home/elda/workspace/beta-only" }
	if dir, ok := resolveWorkspaceReuseWorkDir(ag, &proj, []store.Project{proj}, "/home/elda/workspace/stale-dir", existsProbe); !ok || dir != "/home/elda/workspace/beta-only" {
		t.Fatalf("expected reuse to repair workdir to %q, got ok=%v dir=%q", proj.RepoPath, ok, dir)
	}
}
