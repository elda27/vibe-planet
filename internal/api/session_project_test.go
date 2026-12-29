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
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveSessionProjectBinding(
				tc.proj,
				tc.reqAgentID,
				tc.reqWorkDir,
				tc.reqProvider,
				tc.reqProvisionWorkspace,
				tc.reqBranch,
				tc.reqCreateWorktree,
			)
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
