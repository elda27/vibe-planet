package hub

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	vpcrypto "github.com/elda27/vibe-planet/internal/crypto"
	"github.com/elda27/vibe-planet/internal/store"
)

type fakeSessionReconcileStore struct {
	mu       sync.Mutex
	sessions map[string]store.AgentSession
	tasks    map[string]store.Task
	events   []store.SessionEvent
	finished []struct {
		sessionID string
		status    string
		summary   string
	}
}

func (f *fakeSessionReconcileStore) ListActiveAgentSessionsByAgent(_ context.Context, userID, agentID string) ([]store.AgentSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []store.AgentSession
	for _, s := range f.sessions {
		if s.OwnerUserID == userID && s.AgentID == agentID && (s.Status == "running" || s.Status == "waiting_permission") {
			out = append(out, s)
		}
	}
	return out, nil
}

func (f *fakeSessionReconcileStore) UpdateAgentSessionStatus(_ context.Context, userID, sessionID, status string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.sessions[sessionID]
	if !ok || s.OwnerUserID != userID {
		return store.ErrNotFound
	}
	s.Status = status
	s.UpdatedAt = time.Now().UTC()
	f.sessions[sessionID] = s
	return nil
}

func (f *fakeSessionReconcileStore) AppendSessionEvent(_ context.Context, userID, sessionID, kind string, payload any) (store.SessionEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	raw, _ := json.Marshal(payload)
	ev := store.SessionEvent{
		ID:          int64(len(f.events) + 1),
		OwnerUserID: userID,
		SessionID:   sessionID,
		Kind:        kind,
		Payload:     raw,
		CreatedAt:   time.Now().UTC(),
	}
	f.events = append(f.events, ev)
	return ev, nil
}

func (f *fakeSessionReconcileStore) GetTask(_ context.Context, userID, taskID string) (store.Task, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.tasks[taskID]
	if !ok || t.OwnerUserID != userID {
		return store.Task{}, store.ErrNotFound
	}
	return t, nil
}

func (f *fakeSessionReconcileStore) UpdateTask(_ context.Context, userID string, t store.Task) (store.Task, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cur, ok := f.tasks[t.ID]
	if !ok || cur.OwnerUserID != userID {
		return store.Task{}, store.ErrNotFound
	}
	t.OwnerUserID = userID
	f.tasks[t.ID] = t
	return t, nil
}

func (f *fakeSessionReconcileStore) FinishTaskAttemptBySession(_ context.Context, _, sessionID, status, summary string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.finished = append(f.finished, struct {
		sessionID string
		status    string
		summary   string
	}{sessionID: sessionID, status: status, summary: summary})
	return nil
}

func TestHubReconcilesOrphanedActiveSessionsOnSync(t *testing.T) {
	h := NewHub(nil)
	ch, unsub := h.Events().Subscribe("user-alice")
	defer unsub()

	var (
		cbMu        sync.Mutex
		statusCalls []string
	)
	h.SetSessionStatusCallback(func(userID string, sess store.AgentSession, status, detail string) {
		cbMu.Lock()
		statusCalls = append(statusCalls, sess.ID+":"+status)
		cbMu.Unlock()
	})

	connectedAt := time.Now().UTC()
	staleAt := connectedAt.Add(-30 * time.Second)
	freshAt := connectedAt.Add(5 * time.Second)

	fs := &fakeSessionReconcileStore{
		sessions: map[string]store.AgentSession{
			"sess-orphaned-running": {
				ID:          "sess-orphaned-running",
				OwnerUserID: "user-alice",
				AgentID:     "agent-1",
				TaskID:      "task-1",
				Provider:    "agy",
				Status:      "running",
				UpdatedAt:   staleAt,
			},
			"sess-orphaned-perm": {
				ID:          "sess-orphaned-perm",
				OwnerUserID: "user-alice",
				AgentID:     "agent-1",
				Provider:    "agy",
				Status:      "waiting_permission",
				UpdatedAt:   staleAt,
			},
			"sess-still-active": {
				ID:          "sess-still-active",
				OwnerUserID: "user-alice",
				AgentID:     "agent-1",
				Provider:    "agy",
				Status:      "running",
				UpdatedAt:   staleAt,
			},
			"sess-started-after-connect": {
				ID:          "sess-started-after-connect",
				OwnerUserID: "user-alice",
				AgentID:     "agent-1",
				Provider:    "agy",
				Status:      "running",
				UpdatedAt:   freshAt,
			},
			"sess-recent-rpc": {
				ID:          "sess-recent-rpc",
				OwnerUserID: "user-alice",
				AgentID:     "agent-1",
				Provider:    "agy",
				Status:      "running",
				UpdatedAt:   staleAt,
			},
			"sess-other-agent": {
				ID:          "sess-other-agent",
				OwnerUserID: "user-alice",
				AgentID:     "agent-2",
				Provider:    "agy",
				Status:      "running",
				UpdatedAt:   staleAt,
			},
		},
		tasks: map[string]store.Task{
			"task-1": {
				ID:          "task-1",
				OwnerUserID: "user-alice",
				Title:       "Investigate agy hang",
				Status:      "in_progress",
				AgentStatus: "running",
			},
		},
	}

	h.recordRecentSessionStart("sess-recent-rpc")

	ident := vpcrypto.AgentIdentity{UserID: "user-alice", AgentID: "agent-1"}
	h.reconcileActiveSessions(context.Background(), fs, ident, connectedAt, []string{"sess-still-active"})

	if got := fs.sessions["sess-orphaned-running"].Status; got != "failed" {
		t.Fatalf("expected sess-orphaned-running to be failed, got %q", got)
	}
	if got := fs.sessions["sess-orphaned-perm"].Status; got != "failed" {
		t.Fatalf("expected sess-orphaned-perm to be failed, got %q", got)
	}
	if got := fs.sessions["sess-still-active"].Status; got != "running" {
		t.Fatalf("expected sess-still-active to remain running, got %q", got)
	}
	if got := fs.sessions["sess-started-after-connect"].Status; got != "running" {
		t.Fatalf("expected sess-started-after-connect to remain running, got %q", got)
	}
	if got := fs.sessions["sess-recent-rpc"].Status; got != "running" {
		t.Fatalf("expected sess-recent-rpc to remain running, got %q", got)
	}
	if got := fs.sessions["sess-other-agent"].Status; got != "running" {
		t.Fatalf("expected sess-other-agent to remain untouched, got %q", got)
	}

	// Verify linked Kanban task moved to needs_attention / failed.
	if tk := fs.tasks["task-1"]; tk.Status != "needs_attention" || tk.AgentStatus != "failed" {
		t.Fatalf("expected task-1 to transition to needs_attention/failed, got %+v", tk)
	}

	// Verify session.status events were published for the 2 recovered sessions.
	seenStatus := map[string]string{}
	deadline := time.After(2 * time.Second)
	for len(seenStatus) < 2 {
		select {
		case ev := <-ch:
			if ev.Type == "session.status" {
				var m map[string]any
				if json.Unmarshal(ev.Payload, &m) == nil {
					sid, _ := m["session_id"].(string)
					st, _ := m["status"].(string)
					seenStatus[sid] = st
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for session.status events; got %+v", seenStatus)
		}
	}
	if seenStatus["sess-orphaned-running"] != "failed" || seenStatus["sess-orphaned-perm"] != "failed" {
		t.Fatalf("unexpected session.status broadcasts: %+v", seenStatus)
	}

	// Wait briefly for async onSessionStatus callbacks.
	waitUntil := time.Now().Add(2 * time.Second)
	for time.Now().Before(waitUntil) {
		cbMu.Lock()
		n := len(statusCalls)
		cbMu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cbMu.Lock()
	defer cbMu.Unlock()
	if len(statusCalls) != 2 {
		t.Fatalf("expected 2 onSessionStatus callbacks, got %v", statusCalls)
	}
}
