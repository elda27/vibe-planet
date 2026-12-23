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
func TestHandleCreateSessionRejectsUnknownOrOtherUsersTaskID(t *testing.T) {
	srv := newTestServer(t)
	fake := newFakeTenantResourceStore()
	fake.tasks["task-bob"] = store.Task{
		ID:          "task-bob",
		OwnerUserID: "user-bob",
		Title:       "Bob private task",
	}
	srv.resources = fake

	alice := auth.Principal{
		User:       store.User{ID: "user-alice", Username: "alice", Role: "member"},
		AuthMethod: "session",
	}

	cases := []struct {
		name   string
		taskID string
	}{
		{name: "other user's task", taskID: "task-bob"},
		{name: "nonexistent task", taskID: "task-missing"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"task_id":"` + tc.taskID + `","agent_id":"agent-alice","provider":"claude","prompt":"質問があります"}`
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
