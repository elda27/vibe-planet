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

type fakeUserSettingsStore struct {
	byUser         map[string]store.UserReviewSettings
	worktreeByUser map[string]store.UserWorktreeSettings
	modelsByUser   map[string]store.UserModelSettings
	chatByUser     map[string]store.UserChatSettings
}

func newFakeUserSettingsStore() *fakeUserSettingsStore {
	return &fakeUserSettingsStore{
		byUser:         map[string]store.UserReviewSettings{},
		worktreeByUser: map[string]store.UserWorktreeSettings{},
		modelsByUser:   map[string]store.UserModelSettings{},
		chatByUser:     map[string]store.UserChatSettings{},
	}
}

func (f *fakeUserSettingsStore) GetUserReviewSettings(_ context.Context, userID string) (store.UserReviewSettings, error) {
	v, ok := f.byUser[userID]
	if !ok {
		return store.DefaultUserReviewSettings(), nil
	}
	return v, nil
}

func (f *fakeUserSettingsStore) PutUserReviewSettings(_ context.Context, userID string, settings store.UserReviewSettings) error {
	f.byUser[userID] = settings
	return nil
}

func (f *fakeUserSettingsStore) GetUserWorktreeSettings(_ context.Context, userID string) (store.UserWorktreeSettings, error) {
	v, ok := f.worktreeByUser[userID]
	if !ok {
		return store.DefaultUserWorktreeSettings(), nil
	}
	return v, nil
}

func (f *fakeUserSettingsStore) PutUserWorktreeSettings(_ context.Context, userID string, settings store.UserWorktreeSettings) error {
	f.worktreeByUser[userID] = settings
	return nil
}

func (f *fakeUserSettingsStore) GetUserModelSettings(_ context.Context, userID string) (store.UserModelSettings, error) {
	v, ok := f.modelsByUser[userID]
	if !ok {
		return store.DefaultUserModelSettings(), nil
	}
	return v, nil
}

func (f *fakeUserSettingsStore) PutUserModelSettings(_ context.Context, userID string, settings store.UserModelSettings) error {
	f.modelsByUser[userID] = settings
	return nil
}

func (f *fakeUserSettingsStore) GetUserChatSettings(_ context.Context, userID string) (store.UserChatSettings, error) {
	v, ok := f.chatByUser[userID]
	if !ok {
		return store.DefaultUserChatSettings(), nil
	}
	return v, nil
}

func (f *fakeUserSettingsStore) PutUserChatSettings(_ context.Context, userID string, settings store.UserChatSettings) error {
	f.chatByUser[userID] = settings
	return nil
}

type fakeRPCCall struct {
	userID  string
	agentID string
	method  string
	params  any
}

type fakeAgentRPCCaller struct {
	calls               []fakeRPCCall
	changesResp         hub.GitReviewChangesResult
	applyResp           hub.GitApplyResult
	revertResp          hub.GitRevertResult
	commitMsgResp       hub.GitGenerateCommitMessageResult
	commitMsgErr        error
	worktreeListResp    hub.GitWorktreeListResult
	worktreeCreateResp  hub.GitWorktreeCreateResult
	worktreeRemoveResp  hub.GitWorktreeRemoveResult
	worktreeCompareResp hub.GitWorktreeCompareResult
	worktreeMergeResp   hub.GitWorktreeMergeResult
	worktreePushResp    hub.GitWorktreePushResult
	worktreePRResp      hub.GitWorktreePRResult
	nextErr             error
}

func (f *fakeAgentRPCCaller) Call(_ context.Context, userID, agentID, method string, params any, out any) error {
	f.calls = append(f.calls, fakeRPCCall{userID: userID, agentID: agentID, method: method, params: params})
	if f.nextErr != nil {
		return f.nextErr
	}
	var payload any
	switch method {
	case "git.review_changes":
		payload = f.changesResp
	case "git.apply":
		payload = f.applyResp
	case "git.revert":
		payload = f.revertResp
	case "git.generate_commit_message":
		if f.commitMsgErr != nil {
			return f.commitMsgErr
		}
		payload = f.commitMsgResp
	case "git.worktrees.list":
		payload = f.worktreeListResp
	case "git.worktrees.create":
		payload = f.worktreeCreateResp
	case "git.worktrees.remove":
		payload = f.worktreeRemoveResp
	case "git.worktrees.compare":
		payload = f.worktreeCompareResp
	case "git.worktrees.merge":
		payload = f.worktreeMergeResp
	case "git.worktrees.push":
		payload = f.worktreePushResp
	case "git.worktrees.pr":
		payload = f.worktreePRResp
	}
	if out != nil && payload != nil {
		b, _ := json.Marshal(payload)
		return json.Unmarshal(b, out)
	}
	return nil
}

func TestUserReviewSettingsGetAndPut(t *testing.T) {
	srv := newTestServer(t)
	us := newFakeUserSettingsStore()
	srv.userSettings = us

	alice := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "session",
	}

	// 1. GET returns defaults + rich preset catalog
	req := httptest.NewRequest(http.MethodGet, "/api/v1/settings/user", nil)
	req = req.WithContext(auth.WithPrincipal(req.Context(), alice))
	rec := httptest.NewRecorder()
	srv.handleGetUserSettings(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/settings/user: expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	var got struct {
		Review  store.UserReviewSettings `json:"review"`
		Presets []map[string]any         `json:"presets"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Review.AutoCommitOnApply {
		t.Fatal("expected AutoCommitOnApply default false")
	}
	if !got.Review.SensitiveFilterEnabled || !got.Review.FilterNewFilesOnly {
		t.Fatalf("expected filter defaults enabled=true, new_only=true, got %+v", got.Review)
	}
	if len(got.Presets) < 6 {
		t.Fatalf("expected rich presets in response, got %d", len(got.Presets))
	}

	// 2. PUT updates settings
	body := `{"review":{"auto_commit_on_apply":true,"auto_commit_message_template":"apply: {files}","sensitive_filter_enabled":true,"filter_new_files_only":false,"disabled_preset_categories":["os_ide_junk"],"custom_deny_patterns":["*.secret.txt"],"custom_allow_patterns":[".env.ci"]}}`
	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/settings/user", bytes.NewBufferString(body))
	putReq = putReq.WithContext(auth.WithPrincipal(putReq.Context(), alice))
	putRec := httptest.NewRecorder()
	srv.handleUpdateUserSettings(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/v1/settings/user: expected 200, got %d (%s)", putRec.Code, putRec.Body.String())
	}

	saved, _ := us.GetUserReviewSettings(context.Background(), "user-alice")
	if !saved.AutoCommitOnApply || saved.AutoCommitMessageTemplate != "apply: {files}" || saved.FilterNewFilesOnly {
		t.Fatalf("unexpected saved settings: %+v", saved)
	}
	if len(saved.CustomDenyPatterns) != 1 || saved.CustomDenyPatterns[0] != "*.secret.txt" {
		t.Fatalf("unexpected custom deny patterns: %+v", saved.CustomDenyPatterns)
	}
}

// @owasp OWASP-A01-02, OWASP-A06-04, ASVS-V02-07, ASVS-V08-05
func TestAgentGitReviewChangesAnnotatesBlockedFilesAndEnforcesTenantIsolation(t *testing.T) {
	srv := newTestServer(t)
	srv.resources = newFakeTenantResourceStore()
	srv.userSettings = newFakeUserSettingsStore()
	rpc := &fakeAgentRPCCaller{
		changesResp: hub.GitReviewChangesResult{
			IsGitRepo: true,
			RepoRoot:  "/home/dev/repo",
			Branch:    "main",
			Files: []hub.GitReviewFile{
				{Path: "src/app.ts", Status: "modified", IsNew: false, Additions: 3, Deletions: 1, Patch: "@@ -1 +1 @@\n-a\n+b"},
				{Path: ".env", Status: "untracked", IsNew: true, Additions: 2, Patch: "+SECRET=1"},
				{Path: ".env.example", Status: "untracked", IsNew: true, Additions: 1, Patch: "+SECRET="},
			},
		},
	}
	srv.rpc = rpc

	alice := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "session",
	}

	// Cross-tenant agent rejected with 404
	crossReq := httptest.NewRequest(http.MethodGet, "/api/v1/agents/agent-bob/git/changes?work_dir=/home/dev/repo", nil)
	crossReq.SetPathValue("id", "agent-bob")
	crossReq = crossReq.WithContext(auth.WithPrincipal(crossReq.Context(), alice))
	crossRec := httptest.NewRecorder()
	srv.handleAgentGitChanges(crossRec, crossReq)
	if crossRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-tenant agent, got %d", crossRec.Code)
	}

	// Own agent returns files with .env marked blocked and src/app.ts + .env.example allowed
	req := httptest.NewRequest(http.MethodGet, "/api/v1/agents/agent-alice/git/changes?work_dir=/home/dev/repo", nil)
	req.SetPathValue("id", "agent-alice")
	req = req.WithContext(auth.WithPrincipal(req.Context(), alice))
	rec := httptest.NewRecorder()
	srv.handleAgentGitChanges(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	var res hub.GitReviewChangesResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	byPath := map[string]hub.GitReviewFile{}
	for _, f := range res.Files {
		byPath[f.Path] = f
	}
	if byPath["src/app.ts"].Blocked {
		t.Fatal("src/app.ts should not be blocked")
	}
	if byPath[".env.example"].Blocked {
		t.Fatal(".env.example should not be blocked")
	}
	if !byPath[".env"].Blocked || byPath[".env"].BlockCategory != "env" {
		t.Fatalf("expected .env to be blocked with category env, got %+v", byPath[".env"])
	}
}

// @owasp OWASP-A06-04, ASVS-V02-07
func TestAgentGitApplyFiltersSuspiciousNewFilesAndHonorsAutoCommitSetting(t *testing.T) {
	srv := newTestServer(t)
	srv.resources = newFakeTenantResourceStore()
	us := newFakeUserSettingsStore()
	_ = us.PutUserReviewSettings(context.Background(), "user-alice", store.UserReviewSettings{
		AutoCommitOnApply:         true,
		AutoCommitMessageTemplate: "feat: review apply ({files})",
		SensitiveFilterEnabled:    true,
		FilterNewFilesOnly:        true,
	})
	srv.userSettings = us

	rpc := &fakeAgentRPCCaller{
		changesResp: hub.GitReviewChangesResult{
			IsGitRepo: true,
			RepoRoot:  "/home/dev/repo",
			Branch:    "main",
			Files: []hub.GitReviewFile{
				{Path: "src/app.ts", Status: "modified", IsNew: false},
				{Path: ".env", Status: "untracked", IsNew: true},
				{Path: "keys/id_rsa", Status: "untracked", IsNew: true},
			},
		},
		applyResp: hub.GitApplyResult{
			AppliedPaths:  []string{"src/app.ts"},
			Committed:     true,
			CommitHash:    "abc1234",
			CommitMessage: "feat: review apply (src/app.ts)",
		},
	}
	srv.rpc = rpc

	alice := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "session",
	}

	// 1. Applying mixed safe + suspicious new files filters out .env and keys/id_rsa before calling git.apply
	req := httptest.NewRequest(http.MethodPost, "/api/v1/agents/agent-alice/git/apply",
		bytes.NewBufferString(`{"work_dir":"/home/dev/repo","paths":["src/app.ts",".env","keys/id_rsa"]}`))
	req.SetPathValue("id", "agent-alice")
	req = req.WithContext(auth.WithPrincipal(req.Context(), alice))
	rec := httptest.NewRecorder()
	srv.handleAgentGitApply(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}

	var res hub.GitApplyResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if !res.Committed || res.CommitHash != "abc1234" {
		t.Fatalf("expected committed result, got %+v", res)
	}
	if len(res.BlockedFiles) != 2 {
		t.Fatalf("expected 2 blocked files (.env, keys/id_rsa), got %+v", res.BlockedFiles)
	}
	// Inspect the actual git.apply RPC call params sent to the agent
	var applyCall *fakeRPCCall
	for i := range rpc.calls {
		if rpc.calls[i].method == "git.apply" {
			applyCall = &rpc.calls[i]
		}
	}
	if applyCall == nil {
		t.Fatal("expected git.apply RPC call")
	}
	applyParams := applyCall.params.(hub.GitApplyParams)
	if !applyParams.AutoCommit {
		t.Fatal("expected AutoCommit=true from user settings")
	}
	if applyParams.CommitMessage != "feat: review apply (src/app.ts)" {
		t.Fatalf("unexpected commit message: %q", applyParams.CommitMessage)
	}
	if len(applyParams.Paths) != 1 || applyParams.Paths[0] != "src/app.ts" {
		t.Fatalf("agent should only receive safe paths, got %+v", applyParams.Paths)
	}

	// 2. Applying ONLY a blocked file must NOT call git.apply at all
	rpc.calls = nil
	reqOnlyBlocked := httptest.NewRequest(http.MethodPost, "/api/v1/agents/agent-alice/git/apply",
		bytes.NewBufferString(`{"work_dir":"/home/dev/repo","paths":[".env"]}`))
	reqOnlyBlocked.SetPathValue("id", "agent-alice")
	reqOnlyBlocked = reqOnlyBlocked.WithContext(auth.WithPrincipal(reqOnlyBlocked.Context(), alice))
	recOnlyBlocked := httptest.NewRecorder()
	srv.handleAgentGitApply(recOnlyBlocked, reqOnlyBlocked)
	if recOnlyBlocked.Code != http.StatusOK {
		t.Fatalf("expected 200 with blocked notice, got %d (%s)", recOnlyBlocked.Code, recOnlyBlocked.Body.String())
	}
	for _, c := range rpc.calls {
		if c.method == "git.apply" {
			t.Fatal("git.apply must NOT be called when all target paths are blocked by filter")
		}
	}
	var blockedRes hub.GitApplyResult
	_ = json.Unmarshal(recOnlyBlocked.Body.Bytes(), &blockedRes)
	if blockedRes.Committed || len(blockedRes.AppliedPaths) != 0 || len(blockedRes.BlockedFiles) != 1 {
		t.Fatalf("unexpected all-blocked result: %+v", blockedRes)
	}
}

func TestAgentGitRevertForwardsSafeRequest(t *testing.T) {
	srv := newTestServer(t)
	srv.resources = newFakeTenantResourceStore()
	rpc := &fakeAgentRPCCaller{
		revertResp: hub.GitRevertResult{RevertedPaths: []string{"src/app.ts"}},
	}
	srv.rpc = rpc

	alice := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "session",
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/agents/agent-alice/git/revert",
		bytes.NewBufferString(`{"work_dir":"/home/dev/repo","paths":["src/app.ts"]}`))
	req.SetPathValue("id", "agent-alice")
	req = req.WithContext(auth.WithPrincipal(req.Context(), alice))
	rec := httptest.NewRecorder()
	srv.handleAgentGitRevert(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	if len(rpc.calls) != 1 || rpc.calls[0].method != "git.revert" {
		t.Fatalf("expected 1 git.revert RPC call, got %+v", rpc.calls)
	}
}

func TestAgentGitReviewChangesForwardsTouchedPathsAndAnnotatesMultiRepoBlockedFiles(t *testing.T) {
	srv := newTestServer(t)
	srv.resources = newFakeTenantResourceStore()
	srv.userSettings = newFakeUserSettingsStore()
	rpc := &fakeAgentRPCCaller{
		changesResp: hub.GitReviewChangesResult{
			IsGitRepo: true,
			RepoRoot:  "/home/dev/workspace/repo-alpha",
			Branch:    "main",
			Files: []hub.GitReviewFile{
				{Path: "src/app.ts", Status: "modified", IsNew: false},
			},
			Repos: []hub.GitReviewChangesResult{
				{
					IsGitRepo: true,
					RepoRoot:  "/home/dev/workspace/repo-alpha",
					Branch:    "main",
					Files: []hub.GitReviewFile{
						{Path: "src/app.ts", Status: "modified", IsNew: false},
					},
				},
				{
					IsGitRepo: true,
					RepoRoot:  "/home/dev/workspace/repo-beta",
					Branch:    "feat/x",
					Files: []hub.GitReviewFile{
						{Path: ".env", Status: "untracked", IsNew: true},
						{Path: "cmd/main.go", Status: "modified", IsNew: false},
					},
				},
			},
		},
	}
	srv.rpc = rpc

	alice := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "session",
	}

	req := httptest.NewRequest(
		http.MethodGet,
		"/api/v1/agents/agent-alice/git/changes?work_dir=/home/dev/workspace&touched_path=/home/dev/workspace/repo-alpha/src&touched_path=/home/dev/workspace/repo-beta/cmd&touched_path=/home/dev/workspace/repo-alpha/src",
		nil,
	)
	req.SetPathValue("id", "agent-alice")
	req = req.WithContext(auth.WithPrincipal(req.Context(), alice))
	rec := httptest.NewRecorder()
	srv.handleAgentGitChanges(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}

	if len(rpc.calls) != 1 || rpc.calls[0].method != "git.review_changes" {
		t.Fatalf("expected 1 git.review_changes RPC call, got %+v", rpc.calls)
	}
	params := rpc.calls[0].params.(hub.GitReviewChangesParams)
	if len(params.TouchedPaths) != 2 ||
		params.TouchedPaths[0] != "/home/dev/workspace/repo-alpha/src" ||
		params.TouchedPaths[1] != "/home/dev/workspace/repo-beta/cmd" {
		t.Fatalf("expected deduplicated touched_paths forwarded, got %+v", params.TouchedPaths)
	}

	var res hub.GitReviewChangesResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Repos) != 2 {
		t.Fatalf("expected 2 repos in response, got %+v", res.Repos)
	}
	if !res.Repos[1].Files[0].Blocked || res.Repos[1].Files[0].BlockCategory != "env" {
		t.Fatalf("expected .env in repo[1] to be annotated as blocked, got %+v", res.Repos[1].Files[0])
	}
	if res.Repos[1].Files[1].Blocked {
		t.Fatalf("expected cmd/main.go in repo[1] not to be blocked, got %+v", res.Repos[1].Files[1])
	}
}

func TestAgentGitApplyDefaultsToGeneratedCommitMessage(t *testing.T) {
	srv := newTestServer(t)
	srv.resources = newFakeTenantResourceStore()
	us := newFakeUserSettingsStore()
	// Simulate an existing user who previously saved auto_commit_on_apply=true with the legacy default template.
	_ = us.PutUserReviewSettings(context.Background(), "user-alice", store.NormalizeUserReviewSettings(store.UserReviewSettings{
		AutoCommitOnApply:         true,
		AutoCommitMessageTemplate: "chore: apply reviewed changes ({count} files)",
		SensitiveFilterEnabled:    true,
		FilterNewFilesOnly:        true,
	}))
	srv.userSettings = us

	rpc := &fakeAgentRPCCaller{
		changesResp: hub.GitReviewChangesResult{
			IsGitRepo: true,
			RepoRoot:  "/home/dev/repo",
			Branch:    "main",
			Files: []hub.GitReviewFile{
				{
					Path:      "internal/api/review_handlers.go",
					Status:    "modified",
					IsNew:     false,
					Additions: 15,
					Deletions: 2,
					Patch:     "+func handleAgentGitCommitMessage() {}\n",
				},
			},
		},
		applyResp: hub.GitApplyResult{
			AppliedPaths:  []string{"internal/api/review_handlers.go"},
			Committed:     true,
			CommitHash:    "def9876",
			CommitMessage: "feat(api): add handleAgentGitCommitMessage in review_handlers.go",
		},
	}
	srv.rpc = rpc

	alice := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "session",
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/agents/agent-alice/git/apply",
		bytes.NewBufferString(`{"work_dir":"/home/dev/repo","paths":["internal/api/review_handlers.go"],"provider":"claude","context_hint":"Generate commit messages"}`))
	req.SetPathValue("id", "agent-alice")
	req = req.WithContext(auth.WithPrincipal(req.Context(), alice))
	rec := httptest.NewRecorder()
	srv.handleAgentGitApply(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}

	var applyParams *hub.GitApplyParams
	for _, c := range rpc.calls {
		if c.method == "git.apply" {
			p := c.params.(hub.GitApplyParams)
			applyParams = &p
		}
	}
	if applyParams == nil {
		t.Fatal("expected git.apply RPC call")
	}
	if !applyParams.GenerateCommitMessage {
		t.Fatalf("expected GenerateCommitMessage=true by default, got %+v", *applyParams)
	}
	if applyParams.PreferredProvider != "claude" {
		t.Fatalf("expected preferred provider claude forwarded, got %q", applyParams.PreferredProvider)
	}
	if applyParams.ContextHint != "Generate commit messages" {
		t.Fatalf("expected context_hint forwarded, got %q", applyParams.ContextHint)
	}
	if applyParams.CommitMessage == "" || bytes.Contains([]byte(applyParams.CommitMessage), []byte("apply reviewed changes")) {
		t.Fatalf("expected smart diff-based fallback commit message (not static boilerplate), got %q", applyParams.CommitMessage)
	}
}

func TestAgentGitCommitMessageEndpoint(t *testing.T) {
	srv := newTestServer(t)
	srv.resources = newFakeTenantResourceStore()
	srv.userSettings = newFakeUserSettingsStore()
	rpc := &fakeAgentRPCCaller{
		commitMsgResp: hub.GitGenerateCommitMessageResult{
			Message:  "feat(review): generate commit message from diff",
			Source:   "ai",
			Provider: "claude",
		},
	}
	srv.rpc = rpc

	alice := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "session",
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/agents/agent-alice/git/commit-message",
		bytes.NewBufferString(`{"work_dir":"/home/dev/repo","paths":["internal/api/review_handlers.go"],"provider":"claude"}`))
	req.SetPathValue("id", "agent-alice")
	req = req.WithContext(auth.WithPrincipal(req.Context(), alice))
	rec := httptest.NewRecorder()
	srv.handleAgentGitCommitMessage(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	var got hub.GitGenerateCommitMessageResult
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Message != "feat(review): generate commit message from diff" || got.Source != "ai" {
		t.Fatalf("unexpected response: %+v", got)
	}
}
