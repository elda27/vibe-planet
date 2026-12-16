package api

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/store"
)

func TestHandlePromptSessionOfflineAgentReturnsBadGatewayBeforeMutatingStore(t *testing.T) {
	srv := newTestServer(t)
	fake := newFakeTenantResourceStore()
	srv.resources = fake
	// srv.store is nil: if handlePromptSession attempts to append a user_prompt event
	// or update session status before checking agent online state, it would panic.

	alice := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "session",
	}

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/sessions/sess-alice/prompt",
		bytes.NewBufferString(`{"prompt":"Fix the flaky test"}`),
	)
	req.SetPathValue("id", "sess-alice")
	req = req.WithContext(auth.WithPrincipal(req.Context(), alice))
	rec := httptest.NewRecorder()

	srv.handlePromptSession(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 Bad Gateway when target agent is offline, got %d (body=%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "target agent is offline") {
		t.Fatalf("expected offline error message, got %s", rec.Body.String())
	}
}

func TestStartAgentSessionOfflineAgentReturnsErrBeforeCreatingSession(t *testing.T) {
	srv := newTestServer(t)
	// srv.store is nil: must return hub.ErrAgentOffline before creating any DB row.
	_, err := srv.startAgentSession(
		context.Background(),
		"user-alice",
		"ws-alice",
		"agent-alice",
		"/tmp/work",
		"",
		"",
		"",
		"agy",
		"",
		"",
		"Offline test",
		"Run checks",
		nil,
		false,
	)
	if !errors.Is(err, hub.ErrAgentOffline) {
		t.Fatalf("expected hub.ErrAgentOffline, got %v", err)
	}
}
