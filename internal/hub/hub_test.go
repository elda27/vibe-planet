package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	vpcrypto "github.com/elda27/vibe-planet/internal/crypto"
	"github.com/elda27/vibe-planet/internal/store"
)

// @owasp OWASP-A01-03, ASVS-V08-07
func TestStrictUserIsolationBrokers(t *testing.T) {
	eb := NewEventBroker()
	aliceCh, cancelAlice := eb.Subscribe("user-alice")
	defer cancelAlice()
	bobCh, cancelBob := eb.Subscribe("user-bob")
	defer cancelBob()

	// Publish to Bob only
	eb.Publish("user-bob", "task.updated", map[string]string{"secret": "bob-only"})

	select {
	case ev := <-bobCh:
		if ev.Type != "task.updated" {
			t.Fatalf("unexpected bob event: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("bob did not receive his event")
	}

	select {
	case leaked := <-aliceCh:
		t.Fatalf("USER ISOLATION BREACH: alice received bob's event: %+v", leaked)
	case <-time.After(80 * time.Millisecond):
		// Good: zero leakage
	}

	// Terminal stream broker isolation even with identical terminal ID!
	tb := NewTerminalBroker()
	aliceTerm, unregA := tb.Register("user-alice", "shared-term-id")
	defer unregA()
	bobTerm, unregB := tb.Register("user-bob", "shared-term-id")
	defer unregB()

	tb.Deliver("user-bob", "shared-term-id", TerminalStreamMsg{DataB64: "Ym9iLXB0eQ=="})

	select {
	case msg := <-bobTerm:
		if msg.DataB64 != "Ym9iLXB0eQ==" {
			t.Fatalf("unexpected bob pty msg")
		}
	case <-time.After(time.Second):
		t.Fatal("bob did not receive terminal output")
	}

	select {
	case leaked := <-aliceTerm:
		t.Fatalf("USER ISOLATION BREACH: alice received bob's PTY stream: %+v", leaked)
	case <-time.After(80 * time.Millisecond):
		// Good
	}
}

// @owasp OWASP-A07-03, ASVS-V06-10
func TestPoPChallengeAndTicketSingleUse(t *testing.T) {
	h := NewHub(nil)
	cid, nonce, err := h.IssuePoPChallenge()
	if err != nil || cid == "" || nonce == "" {
		t.Fatalf("IssuePoPChallenge failed: %v", err)
	}
	got, ok := h.ConsumePoPChallenge(cid)
	if !ok || got != nonce {
		t.Fatalf("first consume failed")
	}
	if _, ok := h.ConsumePoPChallenge(cid); ok {
		t.Fatal("challenge must be single-use")
	}

	ident := vpcrypto.AgentIdentity{UserID: "user-alice", AgentID: "agent-1", SerialHex: "abc"}
	ticket, err := h.IssuePoPTicket(ident)
	if err != nil {
		t.Fatalf("IssuePoPTicket: %v", err)
	}
	gotID, ok := h.ConsumePoPTicket(ticket)
	if !ok || gotID.UserID != "user-alice" {
		t.Fatalf("first ticket consume failed")
	}
	if _, ok := h.ConsumePoPTicket(ticket); ok {
		t.Fatal("PoP ticket must be single-use")
	}
}

// @owasp OWASP-A06-06, ASVS-V15-05
func TestPoPChallengeAndTicketConcurrentConsumptionSingleWinner(t *testing.T) {
	h := NewHub(nil)

	cid, nonce, err := h.IssuePoPChallenge()
	if err != nil {
		t.Fatalf("IssuePoPChallenge: %v", err)
	}
	const workers = 32
	var challengeWins atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if got, ok := h.ConsumePoPChallenge(cid); ok && got == nonce {
				challengeWins.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if challengeWins.Load() != 1 {
		t.Fatalf("expected exactly 1 concurrent winner for PoP challenge, got %d", challengeWins.Load())
	}

	ident := vpcrypto.AgentIdentity{UserID: "user-alice", AgentID: "agent-1", SerialHex: "abc"}
	ticket, err := h.IssuePoPTicket(ident)
	if err != nil {
		t.Fatalf("IssuePoPTicket: %v", err)
	}
	var ticketWins atomic.Int32
	start2 := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start2
			if got, ok := h.ConsumePoPTicket(ticket); ok && got.AgentID == "agent-1" {
				ticketWins.Add(1)
			}
		}()
	}
	close(start2)
	wg.Wait()
	if ticketWins.Load() != 1 {
		t.Fatalf("expected exactly 1 concurrent winner for PoP ticket, got %d", ticketWins.Load())
	}
}

// @owasp OWASP-A07-08, ASVS-V07-08, ASVS-V12-05, ASVS-V12-06, OWASP-A06-07, ASVS-V15-06
func TestHubImmediateRevocationDisconnectsAgentAndBrowserWSAndEnforcesPTYLimit(t *testing.T) {
	h := NewHub(nil)

	// 1. Live agent WebSocket registered via ServeAgent is immediately closed by KickAgent,
	//    and active browser PTY streams on that agent are closed simultaneously.
	agentReady := make(chan struct{})
	agentDone := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		close(agentReady)
		h.ServeAgent(r.Context(), ws, vpcrypto.AgentIdentity{
			UserID:  "user-alice",
			AgentID: "agent-1",
		}, "mtls", "127.0.0.1")
		close(agentDone)
	}))
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http")
	clientWS, _, err := websocket.Dial(context.Background(), wsURL, nil)
	if err != nil {
		t.Fatalf("dial agent ws: %v", err)
	}
	defer clientWS.Close(websocket.StatusNormalClosure, "")
	<-agentReady

	// Wait briefly for ServeAgent to register in h.conns
	deadline := time.Now().Add(2 * time.Second)
	for !h.IsOnline("user-alice", "agent-1") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !h.IsOnline("user-alice", "agent-1") {
		t.Fatal("expected agent-1 to be online")
	}

	// Register active browser PTY stream bound to agent-1
	ptyCtx, ptyCancel := context.WithCancel(context.Background())
	termCh, unregTerm, err := h.Terminals().RegisterWithMeta("user-alice", "agent-1", "sess-1", "term-1", 2, ptyCancel)
	if err != nil {
		t.Fatalf("RegisterWithMeta term-1: %v", err)
	}
	defer unregTerm()

	// Enforce per-user concurrent PTY limit (max=2)
	_, unregTerm2, err := h.Terminals().RegisterWithMeta("user-alice", "agent-2", "sess-2", "term-2", 2, func() {})
	if err != nil {
		t.Fatalf("RegisterWithMeta term-2: %v", err)
	}
	defer unregTerm2()
	if _, _, err := h.Terminals().RegisterWithMeta("user-alice", "agent-2", "sess-2", "term-3", 2, func() {}); err == nil {
		t.Fatal("expected 3rd concurrent PTY for user-alice to be rejected by per-user limit")
	}

	// KickAgent must immediately disconnect agent WS AND cancel/close browser PTY stream for agent-1
	h.KickAgent("user-alice", "agent-1")

	select {
	case <-agentDone:
	case <-time.After(2 * time.Second):
		t.Fatal("expected ServeAgent to terminate immediately upon KickAgent")
	}
	if h.IsOnline("user-alice", "agent-1") {
		t.Fatal("expected agent-1 to be offline immediately after KickAgent")
	}
	select {
	case <-ptyCtx.Done():
	case <-time.After(time.Second):
		t.Fatal("expected browser PTY context to be cancelled immediately on KickAgent")
	}
	select {
	case msg := <-termCh:
		if !msg.Closed {
			t.Fatalf("expected closed terminal message, got %+v", msg)
		}
	case <-time.After(time.Second):
		t.Fatal("expected closed terminal stream notification on KickAgent")
	}

	// 2. Session revocation / logout / user disable immediately disconnects active EventBroker & TerminalBroker WSs
	evCtx, evCancel := context.WithCancel(context.Background())
	_, unsubEv := h.Events().SubscribeSession("user-alice", "sess-2", evCancel)
	defer unsubEv()

	pty2Ctx, pty2Cancel := context.WithCancel(context.Background())
	_, unregTerm2b, err := h.Terminals().RegisterWithMeta("user-alice", "agent-2", "sess-2", "term-2b", 4, pty2Cancel)
	if err != nil {
		t.Fatalf("RegisterWithMeta term-2b: %v", err)
	}
	defer unregTerm2b()

	h.DisconnectUserSession("user-alice", "sess-2", "session revoked")

	select {
	case <-evCtx.Done():
	case <-time.After(time.Second):
		t.Fatal("expected EventBroker WS context to be cancelled immediately on DisconnectUserSession")
	}
	select {
	case <-pty2Ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("expected TerminalBroker WS context to be cancelled immediately on DisconnectUserSession")
	}
}

func TestTerminalBrokerPersistentDetachReattachIsolationAndRevocation(t *testing.T) {
	tb := NewTerminalBroker()

	var termReasons []string
	var mu sync.Mutex
	recordTerm := func(r string) {
		mu.Lock()
		termReasons = append(termReasons, r)
		mu.Unlock()
	}

	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	ch1, sub1, err := tb.OpenSession(TerminalSessionOptions{
		UserID:        "user-alice",
		AgentID:       "agent-1",
		WorkDir:       "/work",
		Label:         "box1",
		AuthSessionID: "sess-a1",
		TerminalID:    "term-persist-1",
		Cols:          100,
		Rows:          30,
		Persistent:    true,
		MaxPerUser:    1,
		IdleTimeout:   5 * time.Second,
		Cancel:        cancel1,
		OnTerminate:   recordTerm,
	})
	if err != nil {
		t.Fatalf("OpenSession: %v", err)
	}

	// Detaching sub1 keeps session alive (still counts toward MaxPerUser=1)
	if !tb.DetachSub("user-alice", "term-persist-1", sub1) {
		t.Fatal("expected DetachSub to return true")
	}
	listAlice := tb.ListSessions("user-alice")
	if len(listAlice) != 1 || listAlice[0].Attached || listAlice[0].DetachedAt == nil {
		t.Fatalf("expected 1 detached session for alice, got %+v", listAlice)
	}
	if len(tb.ListSessions("user-bob")) != 0 {
		t.Fatal("bob must never see alice's terminal sessions")
	}

	// Concurrent limit still counts detached sessions
	if _, _, err := tb.OpenSession(TerminalSessionOptions{
		UserID:     "user-alice",
		AgentID:    "agent-1",
		TerminalID: "term-extra",
		Persistent: true,
		MaxPerUser: 1,
	}); err == nil {
		t.Fatal("expected MaxPerUser to count detached sessions")
	}

	// Bob cannot attach to or terminate Alice's session
	if _, _, _, err := tb.AttachSession("user-bob", "agent-1", "", "sess-b1", "term-persist-1", 80, 24, nil); err != ErrTerminalSessionNotFound {
		t.Fatalf("expected ErrTerminalSessionNotFound for cross-user attach, got %v", err)
	}
	if tb.TerminateSession("user-bob", "term-persist-1", "steal") {
		t.Fatal("bob must not be able to terminate alice's terminal")
	}

	// Alice reattaches with new sub2 (does not consume an extra slot)
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	ch2, sub2, summary, err := tb.AttachSession("user-alice", "agent-1", "", "sess-a2", "term-persist-1", 120, 40, cancel2)
	if err != nil {
		t.Fatalf("AttachSession sub2: %v", err)
	}
	if !summary.Attached || summary.Cols != 120 || summary.Rows != 40 {
		t.Fatalf("unexpected attached summary: %+v", summary)
	}

	// Alice attaches sub3 while sub2 is active -> sub2 receives detached(attached_elsewhere) and is cancelled
	ctx3, cancel3 := context.WithCancel(context.Background())
	defer cancel3()
	_, sub3, _, err := tb.AttachSession("user-alice", "agent-1", "", "sess-a3", "term-persist-1", 120, 40, cancel3)
	if err != nil {
		t.Fatalf("AttachSession sub3: %v", err)
	}
	select {
	case msg := <-ch2:
		if msg.Type != "detached" || msg.Reason != "attached_elsewhere" {
			t.Fatalf("expected detached(attached_elsewhere), got %+v", msg)
		}
	case <-time.After(time.Second):
		t.Fatal("expected sub2 to receive detached notice")
	}
	select {
	case <-ctx2.Done():
	case <-time.After(time.Second):
		t.Fatal("expected sub2 context to be cancelled")
	}
	// Stale DetachSub from superseded sub2 must NOT detach sub3
	if tb.DetachSub("user-alice", "term-persist-1", sub2) {
		t.Fatal("superseded sub2 must not detach active sub3")
	}
	_ = ctx1
	_ = ch1
	_ = ctx3

	// Detach sub3, then revoke auth session sess-a3 -> detached PTY MUST terminate immediately!
	if !tb.DetachSub("user-alice", "term-persist-1", sub3) {
		t.Fatal("expected DetachSub sub3 to succeed")
	}
	tb.CloseForSession("user-alice", "sess-a3", "session revoked")
	if len(tb.ListSessions("user-alice")) != 0 {
		t.Fatal("expected detached session bound to revoked auth session to be removed")
	}
	mu.Lock()
	gotReasons := append([]string(nil), termReasons...)
	mu.Unlock()
	if len(gotReasons) != 1 || gotReasons[0] != "session revoked" {
		t.Fatalf("expected onTerminate('session revoked') once, got %v", gotReasons)
	}

	// Detached session also terminates automatically on idle timeout
	idleFired := make(chan string, 1)
	_, idleSub, err := tb.OpenSession(TerminalSessionOptions{
		UserID:      "user-alice",
		AgentID:     "agent-1",
		TerminalID:  "term-idle-detached",
		Persistent:  true,
		IdleTimeout: 120 * time.Millisecond,
		OnTerminate: func(reason string) {
			idleFired <- reason
		},
	})
	if err != nil {
		t.Fatalf("OpenSession idle: %v", err)
	}
	tb.DetachSub("user-alice", "term-idle-detached", idleSub)
	select {
	case reason := <-idleFired:
		if reason != "idle_timeout" {
			t.Fatalf("expected idle_timeout, got %q", reason)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected detached persistent terminal to terminate on idle timeout")
	}
}

type fakeTaskAutomationStore struct {
	mu       sync.Mutex
	tasks    map[string]store.Task
	finished []struct {
		sessionID string
		status    string
		summary   string
	}
}

func (f *fakeTaskAutomationStore) GetTask(_ context.Context, userID, taskID string) (store.Task, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.tasks[taskID]
	if !ok || t.OwnerUserID != userID {
		return store.Task{}, store.ErrNotFound
	}
	return t, nil
}

func (f *fakeTaskAutomationStore) UpdateTask(_ context.Context, userID string, t store.Task) (store.Task, error) {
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

func (f *fakeTaskAutomationStore) FinishTaskAttemptBySession(_ context.Context, _, sessionID, status, summary string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.finished = append(f.finished, struct {
		sessionID string
		status    string
		summary   string
	}{sessionID: sessionID, status: status, summary: summary})
	return nil
}

func TestHubTaskAutomationStateTransitions(t *testing.T) {
	h := NewHub(nil)
	ch, unsub := h.Events().Subscribe("user-alice")
	defer unsub()

	fs := &fakeTaskAutomationStore{
		tasks: map[string]store.Task{
			"task-1": {
				ID:          "task-1",
				OwnerUserID: "user-alice",
				ProjectID:   "proj-1",
				Title:       "Apply Terraform changes",
				Status:      "in_progress",
				AgentStatus: "running",
			},
		},
	}

	// 1. waiting_permission -> moves to in_review (unified human review queue) with extracted reason
	h.applyTaskAutomationTransition(context.Background(), fs, "user-alice", "task-1", "sess-1", "waiting_permission", json.RawMessage(`{"tool":"bash","command":"terraform apply"}`), "")
	got := fs.tasks["task-1"]
	if got.Status != "in_review" || got.AgentStatus != "waiting_permission" || !strings.Contains(got.AutomationNote, "terraform apply") {
		t.Fatalf("after waiting_permission: got %+v", got)
	}
	ev1 := <-ch
	if ev1.Type != "task.updated" {
		t.Fatalf("expected task.updated event, got %+v", ev1)
	}

	// 2. running (resumed after approval) -> moves back to in_progress & clears blocking note
	h.applyTaskAutomationTransition(context.Background(), fs, "user-alice", "task-1", "sess-1", "running", nil, "")
	got = fs.tasks["task-1"]
	if got.Status != "in_progress" || got.AgentStatus != "running" || got.AutomationNote != "" {
		t.Fatalf("after resume running: got %+v", got)
	}
	<-ch

	// 3. failed -> moves to needs_attention with error note & finishes attempt as failed
	h.applyTaskAutomationTransition(context.Background(), fs, "user-alice", "task-1", "sess-1", "failed", json.RawMessage(`{"error":"exit status 1: VPC limit exceeded"}`), "")
	got = fs.tasks["task-1"]
	if got.Status != "needs_attention" || got.AgentStatus != "failed" || !strings.Contains(got.AutomationNote, "VPC limit exceeded") {
		t.Fatalf("after failed: got %+v", got)
	}
	if len(fs.finished) != 1 || fs.finished[0].status != "failed" {
		t.Fatalf("expected attempt finished as failed, got %+v", fs.finished)
	}
	<-ch

	// 4. completed (retry succeeded) -> moves to in_review & finishes attempt as review
	fs.tasks["task-1"] = store.Task{
		ID:          "task-1",
		OwnerUserID: "user-alice",
		ProjectID:   "proj-1",
		Title:       "Apply Terraform changes",
		Status:      "in_progress",
		AgentStatus: "running",
	}
	h.applyTaskAutomationTransition(context.Background(), fs, "user-alice", "task-1", "sess-2", "completed", nil, "")
	got = fs.tasks["task-1"]
	if got.Status != "in_review" || got.AgentStatus != "completed" {
		t.Fatalf("after completed: got %+v", got)
	}
	if len(fs.finished) != 2 || fs.finished[1].status != "review" {
		t.Fatalf("expected attempt finished as review, got %+v", fs.finished)
	}
	<-ch

	// 5. completed when task was already marked done (e.g. via MCP update_task or vp-workspace-actions)
	// -> keeps done (does NOT revert to in_review), preserves structured automation_note, and finishes attempt as completed.
	fs.tasks["task-1"] = store.Task{
		ID:             "task-1",
		OwnerUserID:    "user-alice",
		ProjectID:      "proj-1",
		Title:          "Apply Terraform changes",
		Status:         "done",
		AgentStatus:    "running",
		AutomationNote: "完了条件を満たしたためクローズ（残件は別タスク起票済）",
	}
	h.applyTaskAutomationTransition(context.Background(), fs, "user-alice", "task-1", "sess-3", "completed", nil, "raw trailing assistant message")
	got = fs.tasks["task-1"]
	if got.Status != "done" || got.AgentStatus != "completed" {
		t.Fatalf("expected already-done task to stay done after completed, got %+v", got)
	}
	if got.AutomationNote != "完了条件を満たしたためクローズ（残件は別タスク起票済）" {
		t.Fatalf("expected structured automation_note preserved on done task, got %q", got.AutomationNote)
	}
	if len(fs.finished) != 3 || fs.finished[2].status != "completed" {
		t.Fatalf("expected attempt finished as completed for done task, got %+v", fs.finished)
	}
	<-ch
}

func TestHubCompletedFlowRunsWorkspaceActionsBeforeTaskTransition(t *testing.T) {
	h := NewHub(nil)
	fs := &fakeTaskAutomationStore{
		tasks: map[string]store.Task{
			"task-1": {
				ID:          "task-1",
				OwnerUserID: "user-alice",
				ProjectID:   "proj-1",
				Title:       "Bounded task",
				Status:      "in_progress",
				AgentStatus: "running",
			},
		},
	}

	var transitionedStatuses []string
	h.SetTaskTransitionCallback(func(_ string, _, after store.Task) {
		transitionedStatuses = append(transitionedStatuses, after.Status)
	})
	h.SetSessionCompletedCallback(func(userID string, sess store.AgentSession) {
		// Simulate vp-workspace-actions marking the task done before applyTaskAutomationTransition runs.
		tk, err := fs.GetTask(context.Background(), userID, sess.TaskID)
		if err != nil {
			t.Errorf("GetTask failed: %v", err)
			return
		}
		tk.Status = "done"
		tk.AutomationNote = "完了条件を達成しクローズ"
		_, _ = fs.UpdateTask(context.Background(), userID, tk)
	})

	sess := store.AgentSession{
		ID:          "sess-done-order",
		OwnerUserID: "user-alice",
		TaskID:      "task-1",
	}
	h.runSessionCompletedFlow(context.Background(), fs, "user-alice", sess, nil, "trailing output")

	got := fs.tasks["task-1"]
	if got.Status != "done" || got.AgentStatus != "completed" {
		t.Fatalf("expected task to end in status=done agent_status=completed, got %+v", got)
	}
	if got.AutomationNote != "完了条件を達成しクローズ" {
		t.Fatalf("expected automation note from workspace actions preserved, got %q", got.AutomationNote)
	}
	for _, st := range transitionedStatuses {
		if st == "in_review" {
			t.Fatalf("task closed by workspace actions must never spuriously transition to in_review: %v", transitionedStatuses)
		}
	}
	if len(fs.finished) != 1 || fs.finished[0].status != "completed" {
		t.Fatalf("expected attempt finished as completed, got %+v", fs.finished)
	}
}

func TestShouldEmitSessionCompletedForTaskOrWorkspace(t *testing.T) {
	if !shouldEmitSessionCompleted(store.AgentSession{KanbanWorkspaceID: "kw-1"}) {
		t.Fatalf("expected true for kanban workspace session")
	}
	if !shouldEmitSessionCompleted(store.AgentSession{TaskID: "task-1"}) {
		t.Fatalf("expected true for task-linked session")
	}
	if shouldEmitSessionCompleted(store.AgentSession{ID: "sess-plain"}) {
		t.Fatalf("expected false for plain session with neither workspace nor task")
	}
}

func TestHubEmitSessionNotificationSkipsAutomatedSessionsButKeepsTerminalStatus(t *testing.T) {
	h := NewHub(nil)

	notifyCh := make(chan SessionNotificationEvent, 8)
	statusCh := make(chan string, 8)
	h.SetSessionNotificationCallback(func(ev SessionNotificationEvent) {
		notifyCh <- ev
	})
	h.SetSessionStatusCallback(func(_ string, sess store.AgentSession, status, _ string) {
		statusCh <- sess.ID + ":" + status
	})

	// Automated sessions must NOT emit session notifications, yet runSessionCompletedFlow
	// must still emit terminal status so schedule/hook runs transition cleanly.
	for _, role := range []string{"workspace_schedule", "workspace_auto", "kanban_hook"} {
		sess := store.AgentSession{
			ID:                "sess-" + role,
			OwnerUserID:       "user-alice",
			KanbanWorkspaceID: "kw-1",
			SessionRole:       role,
		}
		h.runSessionCompletedFlow(context.Background(), nil, "user-alice", sess, nil, "done")
		select {
		case gotStatus := <-statusCh:
			if gotStatus != sess.ID+":completed" {
				t.Fatalf("expected status callback for %s, got %q", sess.ID, gotStatus)
			}
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for terminal status callback for %s", sess.ID)
		}
	}

	// User-initiated session MUST emit session notification.
	userSess := store.AgentSession{
		ID:          "sess-user-chat",
		OwnerUserID: "user-alice",
		SessionRole: "workspace_chat",
	}
	h.runSessionCompletedFlow(context.Background(), nil, "user-alice", userSess, nil, "reply ready")

	select {
	case ev := <-notifyCh:
		if ev.Session.ID != "sess-user-chat" || ev.Kind != "session.completed" {
			t.Fatalf("expected only user session notification, got %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for user session notification")
	}
	select {
	case extra := <-notifyCh:
		t.Fatalf("unexpected extra notification emitted: %+v", extra)
	case <-time.After(100 * time.Millisecond):
	}
}
