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

func TestUserWorktreeSettingsGetAndPut(t *testing.T) {
	srv := newTestServer(t)
	us := newFakeUserSettingsStore()
	srv.userSettings = us

	alice := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "session",
	}

	// GET returns default worktree settings alongside review settings
	req := httptest.NewRequest(http.MethodGet, "/api/v1/settings/user", nil)
	req = req.WithContext(auth.WithPrincipal(req.Context(), alice))
	rec := httptest.NewRecorder()
	srv.handleGetUserSettings(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/settings/user: expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	var got struct {
		Review   store.UserReviewSettings   `json:"review"`
		Worktree store.UserWorktreeSettings `json:"worktree"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Worktree.LocationMode != hub.WorktreeLocationAgentDefault || got.Worktree.DefaultBranchPrefix != "vp/" {
		t.Fatalf("unexpected default worktree settings: %+v", got.Worktree)
	}

	// PUT updates only worktree settings without requiring review payload
	putBody := `{"worktree":{"location_mode":"repo_dotdir","custom_base_dir":"/tmp/wt","default_branch_prefix":"feat/","default_merge_strategy":"squash","auto_delete_branch_on_remove":true}}`
	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/settings/user", bytes.NewBufferString(putBody))
	putReq = putReq.WithContext(auth.WithPrincipal(putReq.Context(), alice))
	putRec := httptest.NewRecorder()
	srv.handleUpdateUserSettings(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/v1/settings/user: expected 200, got %d (%s)", putRec.Code, putRec.Body.String())
	}
	saved, _ := us.GetUserWorktreeSettings(context.Background(), "user-alice")
	if saved.LocationMode != hub.WorktreeLocationRepoDotDir || saved.DefaultBranchPrefix != "feat/" || saved.DefaultMergeStrategy != "squash" || !saved.AutoDeleteBranchOnRemove {
		t.Fatalf("unexpected saved worktree settings: %+v", saved)
	}
}

func TestAgentWorktreeHandlersLifecycleAndPR(t *testing.T) {
	srv := newTestServer(t)
	us := newFakeUserSettingsStore()
	_ = us.PutUserWorktreeSettings(context.Background(), "user-alice", store.UserWorktreeSettings{
		LocationMode:             hub.WorktreeLocationSibling,
		DefaultBranchPrefix:      "ai/",
		DefaultMergeStrategy:     "squash",
		AutoDeleteBranchOnRemove: true,
	})
	srv.userSettings = us

	resStore := newFakeTenantResourceStore()
	resStore.agents["ag-1"] = store.Agent{
		ID:           "ag-1",
		OwnerUserID:  "user-alice",
		Name:         "devbox",
		AllowedRoots: []string{"/home/alice/repo"},
		Status:       "online",
	}
	srv.resources = resStore

	rpc := &fakeAgentRPCCaller{
		worktreeListResp: hub.GitWorktreeListResult{
			IsGitRepo:     true,
			RepoRoot:      "/home/alice/repo",
			DefaultBranch: "main",
			RemoteURL:     "https://github.com/octocat/demo.git",
			Branches:      []string{"main", "ai/test"},
			Worktrees: []hub.GitWorktreeInfo{
				{Path: "/home/alice/repo", Branch: "main", IsMain: true},
				{Path: "/home/alice/repo-worktrees/demo-ai-test", Branch: "ai/test", Ahead: 2},
			},
			HasGHCLI: true,
		},
		worktreeCreateResp: hub.GitWorktreeCreateResult{
			RepoRoot:     "/home/alice/repo",
			LocationMode: hub.WorktreeLocationSibling,
			Worktree:     hub.GitWorktreeInfo{Path: "/home/alice/repo-worktrees/demo-ai-1234", Branch: "ai/1234", BaseBranch: "main"},
		},
		worktreeRemoveResp: hub.GitWorktreeRemoveResult{
			RemovedPath:   "/home/alice/repo-worktrees/demo-ai-1234",
			DeletedBranch: "ai/1234",
			Pruned:        true,
		},
		worktreeCompareResp: hub.GitWorktreeCompareResult{
			RepoRoot:     "/home/alice/repo",
			WorktreePath: "/home/alice/repo-worktrees/demo-ai-1234",
			Branch:       "ai/1234",
			BaseBranch:   "main",
			Ahead:        1,
		},
		worktreeMergeResp: hub.GitWorktreeMergeResult{
			Merged:       true,
			TargetBranch: "main",
			SourceBranch: "ai/1234",
			Strategy:     "squash",
			CommitHash:   "abc1234",
		},
		worktreePushResp: hub.GitWorktreePushResult{
			Remote:    "origin",
			Branch:    "ai/1234",
			RemoteURL: "https://github.com/octocat/demo.git",
		},
		worktreePRResp: hub.GitWorktreePRResult{
			URL:        "https://github.com/octocat/demo/pull/99",
			Number:     99,
			Title:      "PR via gh",
			BaseBranch: "main",
			HeadBranch: "ai/1234",
			Via:        "gh_cli",
			Pushed:     true,
		},
	}
	srv.rpc = rpc

	alice := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "session",
	}

	// 1. List worktrees
	listReq := httptest.NewRequest(http.MethodGet, "/api/v1/agents/ag-1/git/worktrees?work_dir=/home/alice/repo", nil)
	listReq.SetPathValue("id", "ag-1")
	listReq = listReq.WithContext(auth.WithPrincipal(listReq.Context(), alice))
	listRec := httptest.NewRecorder()
	srv.handleAgentListWorktrees(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("list worktrees failed: %d (%s)", listRec.Code, listRec.Body.String())
	}

	// 2. Create worktree inherits user's default location_mode & branch_prefix
	createReq := httptest.NewRequest(http.MethodPost, "/api/v1/agents/ag-1/git/worktrees", bytes.NewBufferString(`{"repo_path":"/home/alice/repo","base_branch":"main"}`))
	createReq.SetPathValue("id", "ag-1")
	createReq = createReq.WithContext(auth.WithPrincipal(createReq.Context(), alice))
	createRec := httptest.NewRecorder()
	srv.handleAgentCreateWorktree(createRec, createReq)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create worktree failed: %d (%s)", createRec.Code, createRec.Body.String())
	}
	lastCreate := rpc.calls[len(rpc.calls)-1].params.(hub.GitWorktreeCreateParams)
	if lastCreate.LocationMode != hub.WorktreeLocationSibling || lastCreate.BranchPrefix != "ai/" {
		t.Fatalf("expected user settings defaults to propagate, got %+v", lastCreate)
	}

	// 3. Merge worktree inherits user's default merge strategy
	mergeReq := httptest.NewRequest(http.MethodPost, "/api/v1/agents/ag-1/git/worktrees/merge", bytes.NewBufferString(`{"work_dir":"/home/alice/repo-worktrees/demo-ai-1234","target_branch":"main"}`))
	mergeReq.SetPathValue("id", "ag-1")
	mergeReq = mergeReq.WithContext(auth.WithPrincipal(mergeReq.Context(), alice))
	mergeRec := httptest.NewRecorder()
	srv.handleAgentMergeWorktree(mergeRec, mergeReq)
	if mergeRec.Code != http.StatusOK {
		t.Fatalf("merge worktree failed: %d (%s)", mergeRec.Code, mergeRec.Body.String())
	}
	lastMerge := rpc.calls[len(rpc.calls)-1].params.(hub.GitWorktreeMergeParams)
	if lastMerge.Strategy != "squash" {
		t.Fatalf("expected default strategy squash, got %q", lastMerge.Strategy)
	}

	// 4. Create PR via gh CLI fallback (no github_token)
	prReq := httptest.NewRequest(http.MethodPost, "/api/v1/agents/ag-1/git/worktrees/pr", bytes.NewBufferString(`{"work_dir":"/home/alice/repo-worktrees/demo-ai-1234","title":"PR via gh","base_branch":"main","push_first":true}`))
	prReq.SetPathValue("id", "ag-1")
	prReq = prReq.WithContext(auth.WithPrincipal(prReq.Context(), alice))
	prRec := httptest.NewRecorder()
	srv.handleAgentCreateWorktreePR(prRec, prReq)
	if prRec.Code != http.StatusCreated {
		t.Fatalf("create PR (gh) failed: %d (%s)", prRec.Code, prRec.Body.String())
	}

	// 5. Create PR via GitHub REST API (when github_token is supplied, token never goes to agent!)
	ghMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"number":105,"title":"PR via API","html_url":"https://github.com/octocat/demo/pull/105","draft":false}`))
	}))
	defer ghMock.Close()
	srv.githubAPIBaseURL = ghMock.URL
	srv.githubHTTPClient = ghMock.Client()

	prAPIReq := httptest.NewRequest(http.MethodPost, "/api/v1/agents/ag-1/git/worktrees/pr", bytes.NewBufferString(`{"work_dir":"/home/alice/repo-worktrees/demo-ai-1234","title":"PR via API","body":"Details","base_branch":"main","push_first":true,"github_token":"ghp_secret"}`))
	prAPIReq.SetPathValue("id", "ag-1")
	prAPIReq = prAPIReq.WithContext(auth.WithPrincipal(prAPIReq.Context(), alice))
	prAPIRec := httptest.NewRecorder()
	srv.handleAgentCreateWorktreePR(prAPIRec, prAPIReq)
	if prAPIRec.Code != http.StatusCreated {
		t.Fatalf("create PR (GitHub API) failed: %d (%s)", prAPIRec.Code, prAPIRec.Body.String())
	}
	var prRes hub.GitWorktreePRResult
	if err := json.Unmarshal(prAPIRec.Body.Bytes(), &prRes); err != nil {
		t.Fatal(err)
	}
	if prRes.Via != "github_api" || prRes.Number != 105 || prRes.URL != "https://github.com/octocat/demo/pull/105" {
		t.Fatalf("unexpected PR API result: %+v", prRes)
	}
	// Verify token was never sent over agent RPC
	for _, call := range rpc.calls {
		raw, _ := json.Marshal(call.params)
		if bytes.Contains(raw, []byte("ghp_secret")) {
			t.Fatalf("github_token leaked to agent RPC %s: %s", call.method, string(raw))
		}
	}

	// 6. Cross-tenant isolation: Bob cannot list/create/merge/pr on Alice's agent
	bob := auth.Principal{
		User:       store.User{ID: "user-bob", Username: "bob", Role: "member"},
		AuthMethod: "session",
	}
	crossReq := httptest.NewRequest(http.MethodGet, "/api/v1/agents/ag-1/git/worktrees?work_dir=/home/alice/repo", nil)
	crossReq.SetPathValue("id", "ag-1")
	crossReq = crossReq.WithContext(auth.WithPrincipal(crossReq.Context(), bob))
	crossRec := httptest.NewRecorder()
	srv.handleAgentListWorktrees(crossRec, crossReq)
	if crossRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-tenant worktree list, got %d (%s)", crossRec.Code, crossRec.Body.String())
	}
}

func TestResolveProvisionAgentID(t *testing.T) {
	agents := []store.Agent{
		{ID: "ag-revoked", Name: "revoked", Status: "revoked"},
		{ID: "ag-other", Name: "other-box", Status: "online"},
		{ID: "ag-k8s", Name: "k8s-box", Status: "online"},
	}
	isOnline := func(id string) bool {
		return id == "ag-revoked" || id == "ag-other" || id == "ag-k8s"
	}
	dirExists := func(agentID, dir string) bool {
		return agentID == "ag-k8s" && dir == "/home/dev/workspace/k8s-admin"
	}

	// 1. Auto-selects the online agent that actually has proj.RepoPath (skips ag-other)
	got, err := resolveProvisionAgentID(
		store.Project{Name: "k8s-admin", RepoPath: "/home/dev/workspace/k8s-admin"},
		"",
		agents,
		isOnline,
		dirExists,
	)
	if err != nil {
		t.Fatalf("expected ag-k8s, got error: %v", err)
	}
	if got != "ag-k8s" {
		t.Fatalf("expected ag-k8s, got %q", got)
	}

	// 2. Fails when proj.RepoPath does not exist on ANY online agent (refuses blind fallback)
	if got, err := resolveProvisionAgentID(
		store.Project{Name: "missing-proj", RepoPath: "/home/dev/workspace/does-not-exist"},
		"",
		agents,
		isOnline,
		dirExists,
	); err == nil {
		t.Fatalf("expected error when RepoPath does not exist on any online agent, got agent %q", got)
	}

	// 3. Rejects conflicting requestedAgentID when project is pinned to a different AgentID
	if got, err := resolveProvisionAgentID(
		store.Project{Name: "k8s-admin", AgentID: "ag-k8s", RepoPath: "/home/dev/workspace/k8s-admin"},
		"ag-other",
		agents,
		isOnline,
		dirExists,
	); err == nil {
		t.Fatalf("expected conflict error when requested agent differs from project agent, got %q", got)
	}

	// 4. Scratch/URL project without RepoPath picks first online non-revoked agent
	gotScratch, err := resolveProvisionAgentID(
		store.Project{Name: "scratch"},
		"",
		agents,
		isOnline,
		dirExists,
	)
	if err != nil {
		t.Fatalf("expected scratch project to pick online agent, got err: %v", err)
	}
	if gotScratch != "ag-other" {
		t.Fatalf("expected ag-other (skipping revoked), got %q", gotScratch)
	}

	// 5. Explicit agent fails when local-only RepoPath (no RepoURL) does not exist on that machine
	if got, err := resolveProvisionAgentID(
		store.Project{Name: "k8s-admin", RepoPath: "/home/dev/workspace/k8s-admin"},
		"ag-other",
		agents,
		isOnline,
		dirExists,
	); err == nil {
		t.Fatalf("expected error when explicit agent lacks local RepoPath without RepoURL, got %q", got)
	}

	// 6. Explicit agent with RepoURL fallback still succeeds even if RepoPath is not yet cloned
	gotClone, err := resolveProvisionAgentID(
		store.Project{Name: "k8s-admin", RepoPath: "/home/dev/workspace/k8s-admin", RepoURL: "https://github.com/org/k8s-admin.git"},
		"ag-other",
		agents,
		isOnline,
		dirExists,
	)
	if err != nil || gotClone != "ag-other" {
		t.Fatalf("expected explicit agent with RepoURL fallback to succeed, got agent=%q err=%v", gotClone, err)
	}
}
