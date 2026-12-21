package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/store"
)

func TestUserModelSettingsGetPutAndTenantIsolation(t *testing.T) {
	srv := newTestServer(t)
	us := newFakeUserSettingsStore()
	srv.userSettings = us

	alice := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "session",
	}
	bob := auth.Principal{
		User:       store.User{ID: "user-bob", Username: "bob", Role: "member"},
		AuthMethod: "session",
	}

	// 1. GET returns default empty models settings alongside review and worktree settings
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
		Models   store.UserModelSettings    `json:"models"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode GET response: %v", err)
	}
	if got.Models.Providers == nil || len(got.Models.Providers) != 0 {
		t.Fatalf("expected empty default models providers map, got %+v", got.Models)
	}

	// 2. Seed review setting first to ensure updating only models preserves other user settings
	_ = us.PutUserReviewSettings(context.Background(), "user-alice", store.UserReviewSettings{
		AutoCommitOnApply:         true,
		AutoCommitMessageMode:     store.AutoCommitModeDiff,
		AutoCommitMessageLanguage: "ja",
		AutoCommitMessageTemplate: "apply: {count}",
		SensitiveFilterEnabled:    true,
		FilterNewFilesOnly:        false,
	})

	// 3. PUT updates only models settings (with normalization) without clobbering review settings
	putBody := `{"models":{"providers":{"github-copilot":{"mode":"allowlist","allowed_models":["claude-sonnet-4.6","gpt-5.4","claude-sonnet-4.6"],"include_patterns":["claude-opus-*"]},"agy":{"mode":"denylist","hidden_models":["gemini-pro-orchestrator-neon"]}}}}`
	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/settings/user", bytes.NewBufferString(putBody))
	putReq = putReq.WithContext(auth.WithPrincipal(putReq.Context(), alice))
	putRec := httptest.NewRecorder()
	srv.handleUpdateUserSettings(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/v1/settings/user: expected 200, got %d (%s)", putRec.Code, putRec.Body.String())
	}

	var putResp struct {
		Review store.UserReviewSettings `json:"review"`
		Models store.UserModelSettings  `json:"models"`
	}
	if err := json.Unmarshal(putRec.Body.Bytes(), &putResp); err != nil {
		t.Fatalf("decode PUT response: %v", err)
	}
	if !putResp.Review.AutoCommitOnApply {
		t.Fatal("expected existing review settings to be preserved on models-only PUT")
	}
	cop := putResp.Models.Providers["copilot"]
	if cop.Mode != store.ModelFilterModeAllowlist || !reflect.DeepEqual(cop.AllowedModels, []string{"claude-sonnet-4.6", "gpt-5.4"}) {
		t.Fatalf("unexpected normalized copilot filter: %+v", cop)
	}
	if !reflect.DeepEqual(cop.IncludePatterns, []string{"claude-opus-*"}) {
		t.Fatalf("unexpected copilot include_patterns: %+v", cop.IncludePatterns)
	}
	agy := putResp.Models.Providers["agy"]
	if agy.Mode != store.ModelFilterModeDenylist || !reflect.DeepEqual(agy.HiddenModels, []string{"gemini-pro-orchestrator-neon"}) {
		t.Fatalf("unexpected agy filter: %+v", agy)
	}

	// 4. Bob's settings remain completely isolated from Alice's settings
	bobReq := httptest.NewRequest(http.MethodGet, "/api/v1/settings/user", nil)
	bobReq = bobReq.WithContext(auth.WithPrincipal(bobReq.Context(), bob))
	bobRec := httptest.NewRecorder()
	srv.handleGetUserSettings(bobRec, bobReq)
	if bobRec.Code != http.StatusOK {
		t.Fatalf("Bob GET /api/v1/settings/user: expected 200, got %d", bobRec.Code)
	}
	var bobGot struct {
		Models store.UserModelSettings `json:"models"`
	}
	if err := json.Unmarshal(bobRec.Body.Bytes(), &bobGot); err != nil {
		t.Fatalf("decode Bob GET response: %v", err)
	}
	if len(bobGot.Models.Providers) != 0 {
		t.Fatalf("expected Bob to have empty model filter settings, got %+v", bobGot.Models)
	}

	// 5. Empty PUT payload is rejected with 400
	emptyReq := httptest.NewRequest(http.MethodPut, "/api/v1/settings/user", bytes.NewBufferString(`{}`))
	emptyReq = emptyReq.WithContext(auth.WithPrincipal(emptyReq.Context(), alice))
	emptyRec := httptest.NewRecorder()
	srv.handleUpdateUserSettings(emptyRec, emptyReq)
	if emptyRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty user settings payload, got %d", emptyRec.Code)
	}
}
