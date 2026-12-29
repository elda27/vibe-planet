package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/store"
)

func TestUserChatSettingsGetPutNormalizationAndTenantIsolation(t *testing.T) {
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

	// 1. GET returns default chat scroll settings (latest_ai_top, auto_scroll_on_stream=false)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/settings/user", nil)
	req = req.WithContext(auth.WithPrincipal(req.Context(), alice))
	rec := httptest.NewRecorder()
	srv.handleGetUserSettings(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/settings/user: expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	var got struct {
		Chat store.UserChatSettings `json:"chat"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode GET response: %v", err)
	}
	if got.Chat.InitialScrollPosition != store.ChatInitialScrollLatestAITop {
		t.Fatalf("expected default initial_scroll_position=%q, got %q", store.ChatInitialScrollLatestAITop, got.Chat.InitialScrollPosition)
	}
	if got.Chat.AutoScrollOnStream {
		t.Fatalf("expected default auto_scroll_on_stream=false, got true")
	}

	// 2. Seed review setting to ensure updating chat preserves other settings
	_ = us.PutUserReviewSettings(context.Background(), "user-alice", store.UserReviewSettings{
		AutoCommitOnApply:         true,
		AutoCommitMessageMode:     store.AutoCommitModeDiff,
		AutoCommitMessageLanguage: "ja",
		AutoCommitMessageTemplate: "apply: {count}",
		SensitiveFilterEnabled:    true,
		FilterNewFilesOnly:        false,
	})

	// 3. PUT updates only chat settings without clobbering review settings
	putBody := `{"chat":{"initial_scroll_position":"bottom","auto_scroll_on_stream":true}}`
	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/settings/user", bytes.NewBufferString(putBody))
	putReq = putReq.WithContext(auth.WithPrincipal(putReq.Context(), alice))
	putRec := httptest.NewRecorder()
	srv.handleUpdateUserSettings(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/v1/settings/user: expected 200, got %d (%s)", putRec.Code, putRec.Body.String())
	}
	var putResp struct {
		Review store.UserReviewSettings `json:"review"`
		Chat   store.UserChatSettings   `json:"chat"`
	}
	if err := json.Unmarshal(putRec.Body.Bytes(), &putResp); err != nil {
		t.Fatalf("decode PUT response: %v", err)
	}
	if !putResp.Review.AutoCommitOnApply {
		t.Fatal("expected existing review settings to be preserved on chat-only PUT")
	}
	if putResp.Chat.InitialScrollPosition != store.ChatInitialScrollBottom || !putResp.Chat.AutoScrollOnStream {
		t.Fatalf("unexpected updated chat settings: %+v", putResp.Chat)
	}

	// 4. Invalid initial_scroll_position is normalized back to latest_ai_top
	normReq := httptest.NewRequest(http.MethodPut, "/api/v1/settings/user", bytes.NewBufferString(`{"chat":{"initial_scroll_position":"invalid_mode","auto_scroll_on_stream":false}}`))
	normReq = normReq.WithContext(auth.WithPrincipal(normReq.Context(), alice))
	normRec := httptest.NewRecorder()
	srv.handleUpdateUserSettings(normRec, normReq)
	if normRec.Code != http.StatusOK {
		t.Fatalf("PUT invalid initial_scroll_position: expected 200, got %d (%s)", normRec.Code, normRec.Body.String())
	}
	var normResp struct {
		Chat store.UserChatSettings `json:"chat"`
	}
	if err := json.Unmarshal(normRec.Body.Bytes(), &normResp); err != nil {
		t.Fatalf("decode normalized PUT response: %v", err)
	}
	if normResp.Chat.InitialScrollPosition != store.ChatInitialScrollLatestAITop || normResp.Chat.AutoScrollOnStream {
		t.Fatalf("expected normalized chat settings {latest_ai_top, false}, got %+v", normResp.Chat)
	}

	// 5. Bob's settings remain completely isolated from Alice's settings
	putAliceBottom := httptest.NewRequest(http.MethodPut, "/api/v1/settings/user", bytes.NewBufferString(`{"chat":{"initial_scroll_position":"bottom","auto_scroll_on_stream":true}}`))
	putAliceBottom = putAliceBottom.WithContext(auth.WithPrincipal(putAliceBottom.Context(), alice))
	srv.handleUpdateUserSettings(httptest.NewRecorder(), putAliceBottom)

	bobReq := httptest.NewRequest(http.MethodGet, "/api/v1/settings/user", nil)
	bobReq = bobReq.WithContext(auth.WithPrincipal(bobReq.Context(), bob))
	bobRec := httptest.NewRecorder()
	srv.handleGetUserSettings(bobRec, bobReq)
	if bobRec.Code != http.StatusOK {
		t.Fatalf("Bob GET /api/v1/settings/user: expected 200, got %d", bobRec.Code)
	}
	var bobGot struct {
		Chat store.UserChatSettings `json:"chat"`
	}
	if err := json.Unmarshal(bobRec.Body.Bytes(), &bobGot); err != nil {
		t.Fatalf("decode Bob GET response: %v", err)
	}
	if bobGot.Chat.InitialScrollPosition != store.ChatInitialScrollLatestAITop || bobGot.Chat.AutoScrollOnStream {
		t.Fatalf("expected Bob to keep default chat settings, got %+v", bobGot.Chat)
	}
}
