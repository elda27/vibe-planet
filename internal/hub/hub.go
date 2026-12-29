package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	vpcrypto "github.com/elda27/vibe-planet/internal/crypto"
	"github.com/elda27/vibe-planet/internal/store"
	"github.com/google/uuid"
)

var (
	ErrAgentOffline = errors.New("agent is offline")
	ErrRPCTimeout   = errors.New("agent rpc timeout")
)

type agentKey struct {
	userID  string
	agentID string
}

type agentConn struct {
	ident      vpcrypto.AgentIdentity
	mode       string
	remoteIP   string
	ws         *websocket.Conn
	writeMu    sync.Mutex
	pendingMu  sync.Mutex
	pending    map[string]chan Envelope
	cancelFunc context.CancelFunc
}

func (ac *agentConn) send(ctx context.Context, env Envelope) error {
	ac.writeMu.Lock()
	defer ac.writeMu.Unlock()
	wctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return wsjson.Write(wctx, ac.ws, env)
}

// Hub manages all active mTLS/PoP remote execution agent connections strictly partitioned by user_id.
type Hub struct {
	store     *store.Store
	events    *EventBroker
	terminals *TerminalBroker

	mu    sync.RWMutex
	conns map[agentKey]*agentConn

	// Short-lived Proof-of-Possession challenges & tickets for Cloudflare Tunnel agent connects
	popMu         sync.Mutex
	popChallenges map[string]popChallenge
	popTickets    map[string]popTicket

	hookMu             sync.RWMutex
	onTaskTransition   func(userID string, before, after store.Task)
	onSessionNotify    func(ev SessionNotificationEvent)
	onSessionCompleted func(userID string, sess store.AgentSession)
	onSessionStatus    func(userID string, sess store.AgentSession, status, detail string)
}

// SessionNotificationEvent describes a user-notifiable agent session milestone
// (completion, failure, or permission approval request).
type SessionNotificationEvent struct {
	UserID    string
	Session   store.AgentSession
	Kind      string // "session.completed" | "session.failed" | "permission.requested"
	Detail    string
	ToolName  string
	RequestID string
}

type popChallenge struct {
	Nonce     string
	ExpiresAt time.Time
}

type popTicket struct {
	Identity  vpcrypto.AgentIdentity
	ExpiresAt time.Time
}

func NewHub(st *store.Store) *Hub {
	return &Hub{
		store:         st,
		events:        NewEventBroker(),
		terminals:     NewTerminalBroker(),
		conns:         make(map[agentKey]*agentConn),
		popChallenges: make(map[string]popChallenge),
		popTickets:    make(map[string]popTicket),
	}
}

func (h *Hub) Events() *EventBroker       { return h.events }
func (h *Hub) Terminals() *TerminalBroker { return h.terminals }

func (h *Hub) SetTaskTransitionCallback(fn func(userID string, before, after store.Task)) {
	h.hookMu.Lock()
	h.onTaskTransition = fn
	h.hookMu.Unlock()
}

func (h *Hub) SetSessionNotificationCallback(fn func(ev SessionNotificationEvent)) {
	h.hookMu.Lock()
	h.onSessionNotify = fn
	h.hookMu.Unlock()
}

func (h *Hub) SetSessionCompletedCallback(fn func(userID string, sess store.AgentSession)) {
	h.hookMu.Lock()
	h.onSessionCompleted = fn
	h.hookMu.Unlock()
}

func (h *Hub) SetSessionStatusCallback(fn func(userID string, sess store.AgentSession, status, detail string)) {
	h.hookMu.Lock()
	h.onSessionStatus = fn
	h.hookMu.Unlock()
}

func (h *Hub) emitSessionStatus(userID string, sess store.AgentSession, status, detail string) {
	h.hookMu.RLock()
	fn := h.onSessionStatus
	h.hookMu.RUnlock()
	if fn != nil {
		go fn(userID, sess, status, detail)
	}
}

func (h *Hub) emitSessionCompleted(userID string, sess store.AgentSession) {
	h.hookMu.RLock()
	fn := h.onSessionCompleted
	h.hookMu.RUnlock()
	if fn != nil {
		go fn(userID, sess)
	}
}

func (h *Hub) emitSessionNotification(ev SessionNotificationEvent) {
	h.hookMu.RLock()
	fn := h.onSessionNotify
	h.hookMu.RUnlock()
	if fn != nil {
		go fn(ev)
	}
}

func (h *Hub) notifyTaskTransition(userID string, before, after store.Task) {
	h.hookMu.RLock()
	fn := h.onTaskTransition
	h.hookMu.RUnlock()
	if fn != nil {
		fn(userID, before, after)
	}
}

const (
	maxPendingPoPChallenges = 4096
	maxPendingPoPTickets    = 4096
)

func (h *Hub) IssuePoPChallenge() (challengeID, nonce string, err error) {
	challengeID, err = vpcrypto.RandomToken("vpc_", 18)
	if err != nil {
		return "", "", err
	}
	nonce, err = vpcrypto.RandomToken("", 32)
	if err != nil {
		return "", "", err
	}
	h.popMu.Lock()
	now := time.Now()
	for k, v := range h.popChallenges {
		if v.ExpiresAt.Before(now) {
			delete(h.popChallenges, k)
		}
	}
	if len(h.popChallenges) >= maxPendingPoPChallenges {
		h.popMu.Unlock()
		return "", "", errors.New("too many pending challenges")
	}
	h.popChallenges[challengeID] = popChallenge{
		Nonce:     nonce,
		ExpiresAt: now.Add(2 * time.Minute),
	}
	h.popMu.Unlock()
	return challengeID, nonce, nil
}

func (h *Hub) ConsumePoPChallenge(challengeID string) (string, bool) {
	h.popMu.Lock()
	defer h.popMu.Unlock()
	ch, ok := h.popChallenges[challengeID]
	delete(h.popChallenges, challengeID)
	if !ok || ch.ExpiresAt.Before(time.Now()) {
		return "", false
	}
	return ch.Nonce, true
}

func (h *Hub) IssuePoPTicket(ident vpcrypto.AgentIdentity) (string, error) {
	ticket, err := vpcrypto.RandomToken("vppt_", 32)
	if err != nil {
		return "", err
	}
	h.popMu.Lock()
	now := time.Now()
	for k, v := range h.popTickets {
		if v.ExpiresAt.Before(now) {
			delete(h.popTickets, k)
		}
	}
	if len(h.popTickets) >= maxPendingPoPTickets {
		h.popMu.Unlock()
		return "", errors.New("too many pending tickets")
	}
	h.popTickets[ticket] = popTicket{
		Identity:  ident,
		ExpiresAt: now.Add(60 * time.Second),
	}
	h.popMu.Unlock()
	return ticket, nil
}

func (h *Hub) ConsumePoPTicket(ticket string) (vpcrypto.AgentIdentity, bool) {
	h.popMu.Lock()
	defer h.popMu.Unlock()
	t, ok := h.popTickets[ticket]
	delete(h.popTickets, ticket)
	if !ok || t.ExpiresAt.Before(time.Now()) {
		return vpcrypto.AgentIdentity{}, false
	}
	return t.Identity, true
}

// IsOnline reports whether the user's specific agent currently has a live authenticated tunnel.
func (h *Hub) IsOnline(userID, agentID string) bool {
	h.mu.RLock()
	_, ok := h.conns[agentKey{userID: userID, agentID: agentID}]
	h.mu.RUnlock()
	return ok
}

// KickAgent forcefully terminates an active agent connection (e.g. immediately upon cert revocation)
// and closes any active browser PTY streams attached to that agent.
func (h *Hub) KickAgent(userID, agentID string) {
	k := agentKey{userID: userID, agentID: agentID}
	h.mu.Lock()
	ac, ok := h.conns[k]
	if ok {
		delete(h.conns, k)
	}
	h.mu.Unlock()
	if ok {
		ac.cancelFunc()
		_ = ac.ws.CloseNow()
	}
	h.terminals.CloseForAgent(userID, agentID, "agent certificate revoked")
}

// DisconnectUserSession immediately cancels active browser WebSocket event & PTY connections
// for a revoked/logged-out/idle-expired session (or all sessions for userID when sessionID == "").
func (h *Hub) DisconnectUserSession(userID, sessionID, reason string) {
	h.events.DisconnectSession(userID, sessionID)
	h.terminals.CloseForSession(userID, sessionID, reason)
}

// DisconnectUser immediately terminates all active browser WebSocket & PTY streams for userID.
func (h *Hub) DisconnectUser(userID, reason string) {
	h.DisconnectUserSession(userID, "", reason)
}

// ServeAgent registers a verified agent WebSocket and processes incoming frames until disconnect.
func (h *Hub) ServeAgent(ctx context.Context, ws *websocket.Conn, ident vpcrypto.AgentIdentity, mode, remoteIP string) {
	ws.SetReadLimit(16 * 1024 * 1024) // 16 MiB max frame for diffs/files
	connCtx, cancel := context.WithCancel(ctx)
	ac := &agentConn{
		ident:      ident,
		mode:       mode,
		remoteIP:   remoteIP,
		ws:         ws,
		pending:    make(map[string]chan Envelope),
		cancelFunc: cancel,
	}

	key := agentKey{userID: ident.UserID, agentID: ident.AgentID}
	h.mu.Lock()
	if old, exists := h.conns[key]; exists {
		old.cancelFunc()
		_ = old.ws.Close(websocket.StatusGoingAway, "superseded by new connection")
	}
	h.conns[key] = ac
	h.mu.Unlock()

	if h.store != nil {
		_ = h.store.UpdateAgentOnlineState(context.Background(), ident.UserID, ident.AgentID, "online", mode, "", "", "", "", "", remoteIP, nil, nil)
	}
	h.events.Publish(ident.UserID, "agent.status", map[string]any{
		"agent_id": ident.AgentID,
		"status":   "online",
		"mode":     mode,
	})
	slog.Info("agent connected", "user_id", ident.UserID, "agent_id", ident.AgentID, "mode", mode, "spiffe", ident.SPIFFEID)

	defer func() {
		cancel()
		h.mu.Lock()
		if cur, ok := h.conns[key]; ok && cur == ac {
			delete(h.conns, key)
			if h.store != nil {
				_ = h.store.UpdateAgentOnlineState(context.Background(), ident.UserID, ident.AgentID, "offline", "", "", "", "", "", "", "", nil, nil)
			}
			h.events.Publish(ident.UserID, "agent.status", map[string]any{
				"agent_id": ident.AgentID,
				"status":   "offline",
			})
		}
		h.mu.Unlock()
		h.terminals.CloseForAgent(ident.UserID, ident.AgentID, "agent disconnected")
		// Fail all in-flight RPCs
		ac.pendingMu.Lock()
		for id, ch := range ac.pending {
			delete(ac.pending, id)
			close(ch)
		}
		ac.pendingMu.Unlock()
		_ = ws.Close(websocket.StatusNormalClosure, "bye")
		slog.Info("agent disconnected", "user_id", ident.UserID, "agent_id", ident.AgentID)
	}()

	for {
		var env Envelope
		if err := wsjson.Read(connCtx, ws, &env); err != nil {
			return
		}
		switch env.Type {
		case FrameAgentHello:
			var hello AgentHello
			if err := json.Unmarshal(env.Payload, &hello); err == nil {
				_ = h.store.UpdateAgentOnlineState(context.Background(), ident.UserID, ident.AgentID, "online", mode, hello.Hostname, hello.OS, hello.Arch, hello.Version, hello.BinarySHA256, remoteIP, hello.Providers, hello.AllowedRoots)
				h.events.Publish(ident.UserID, "agent.updated", map[string]any{
					"agent_id":      ident.AgentID,
					"hostname":      hello.Hostname,
					"version":       hello.Version,
					"binary_sha256": hello.BinarySHA256,
					"providers":     hello.Providers,
					"allowed_roots": hello.AllowedRoots,
					"status":        "online",
				})
				if len(hello.DiscoveredProjects) > 0 {
					go h.autoImportDiscoveredProjects(ident, remoteIP, hello.DiscoveredProjects)
				}
			}

		case FrameHeartbeat:
			_ = h.store.UpdateAgentOnlineState(context.Background(), ident.UserID, ident.AgentID, "online", mode, "", "", "", "", "", remoteIP, nil, nil)

		case FrameRPCResponse:
			ac.pendingMu.Lock()
			ch, ok := ac.pending[env.ID]
			if ok {
				delete(ac.pending, env.ID)
			}
			ac.pendingMu.Unlock()
			if ok {
				ch <- env
			}

		case FrameSessionEvent:
			h.handleSessionEvent(ident, env.Payload)

		case FrameTerminalOutput:
			var out TerminalOutputFrame
			if err := json.Unmarshal(env.Payload, &out); err == nil {
				h.terminals.Deliver(ident.UserID, out.TerminalID, TerminalStreamMsg{
					DataB64: out.DataB64,
					Seq:     out.Seq,
				})
			}

		case FrameTerminalExit:
			var ex TerminalExitFrame
			if err := json.Unmarshal(env.Payload, &ex); err == nil {
				h.terminals.HandleExit(ident.UserID, ex.TerminalID, ex.ExitCode, ex.Error)
			}
		}
	}
}

func (h *Hub) autoImportDiscoveredProjects(ident vpcrypto.AgentIdentity, remoteIP string, discovered []DiscoveredProject) {
	candidates := make([]store.Project, 0, len(discovered))
	for _, dp := range discovered {
		if !dp.InAllowedRoots || strings.TrimSpace(dp.RepoPath) == "" {
			continue
		}
		candidates = append(candidates, store.Project{
			AgentID:         ident.AgentID,
			Name:            dp.Name,
			RepoPath:        dp.RepoPath,
			RepoURL:         dp.RepoURL,
			DefaultBranch:   dp.DefaultBranch,
			DefaultProvider: dp.DefaultProvider,
			ImportSource:    strings.Join(dp.Sources, ","),
		})
	}
	if len(candidates) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	imported, _, err := h.store.SyncDiscoveredProjects(ctx, ident.UserID, ident.AgentID, candidates, false)
	if err != nil {
		slog.Warn("auto-import discovered projects failed", "user_id", ident.UserID, "agent_id", ident.AgentID, "err", err)
		return
	}
	if len(imported) == 0 {
		return
	}
	slog.Info("auto-imported local projects from agent", "user_id", ident.UserID, "agent_id", ident.AgentID, "count", len(imported))
	h.store.RecordAudit(ctx, ident.UserID, "agent", "project.auto_import", "agent", ident.AgentID, remoteIP, map[string]any{
		"count": len(imported),
	})
	h.events.Publish(ident.UserID, "projects.synced", map[string]any{
		"agent_id": ident.AgentID,
		"count":    len(imported),
		"auto":     true,
	})
}

func (h *Hub) handleSessionEvent(ident vpcrypto.AgentIdentity, raw json.RawMessage) {
	var f SessionEventFrame
	if err := json.Unmarshal(raw, &f); err != nil || f.SessionID == "" {
		return
	}
	ctx := context.Background()
	// Verify session actually belongs to this agent's owner_user_id AND this specific agent_id
	sess, err := h.store.GetAgentSession(ctx, ident.UserID, f.SessionID)
	if err != nil || sess.AgentID != ident.AgentID {
		return
	}
	if extID := strings.TrimSpace(f.ExternalSessionID); extID != "" && extID != sess.ExternalSessionID {
		if updated, uerr := h.store.UpdateAgentSessionExternalID(ctx, ident.UserID, f.SessionID, extID); uerr == nil {
			sess = updated
			h.events.Publish(ident.UserID, "session.updated", updated)
		}
	}
	prevStatus := sess.Status
	permissionNotified := false
	if f.Kind != "" && f.Kind != "session_meta" {
		var payloadAny any
		_ = json.Unmarshal(f.Payload, &payloadAny)
		if payloadAny == nil {
			payloadAny = map[string]any{}
		}
		ev, err := h.store.AppendSessionEvent(ctx, ident.UserID, f.SessionID, f.Kind, payloadAny)
		if err == nil {
			h.events.Publish(ident.UserID, "session.event", ev)
		}
		if f.Kind == "permission_request" {
			permissionNotified = true
			toolName, reqID, detail := extractPermissionDetails(f.Payload)
			h.emitSessionNotification(SessionNotificationEvent{
				UserID:    ident.UserID,
				Session:   sess,
				Kind:      "permission.requested",
				Detail:    detail,
				ToolName:  toolName,
				RequestID: reqID,
			})
		}
	}
	if f.Status != "" {
		_ = h.store.UpdateAgentSessionStatus(ctx, ident.UserID, f.SessionID, f.Status)
		h.events.Publish(ident.UserID, "session.status", map[string]any{
			"session_id": f.SessionID,
			"task_id":    sess.TaskID,
			"status":     f.Status,
		})
		// Agent automation state management: automatically track running, waiting_permission, failed, cancelled, and completed transitions on the Kanban task.
		var completedDetail string
		if f.Status == "completed" {
			var evStore sessionEventLister
			if h.store != nil {
				evStore = h.store
			}
			completedDetail = resolveCompletedSessionDetail(ctx, evStore, ident.UserID, sess, f.Payload)
		}
		if sess.TaskID != "" {
			h.applyTaskAutomationTransition(ctx, h.store, ident.UserID, sess.TaskID, f.SessionID, f.Status, f.Payload, completedDetail)
		}
		switch f.Status {
		case "waiting_permission":
			if !permissionNotified && prevStatus != "waiting_permission" {
				toolName, reqID, detail := extractPermissionDetails(f.Payload)
				h.emitSessionNotification(SessionNotificationEvent{
					UserID:    ident.UserID,
					Session:   sess,
					Kind:      "permission.requested",
					Detail:    detail,
					ToolName:  toolName,
					RequestID: reqID,
				})
			}
		case "completed":
			if prevStatus != "completed" {
				h.emitSessionNotification(SessionNotificationEvent{
					UserID:  ident.UserID,
					Session: sess,
					Kind:    "session.completed",
					Detail:  completedDetail,
				})
				h.emitSessionStatus(ident.UserID, sess, "completed", completedDetail)
				if strings.TrimSpace(sess.KanbanWorkspaceID) != "" {
					h.emitSessionCompleted(ident.UserID, sess)
				}
			}
		case "failed":
			if prevStatus != "failed" {
				detail := extractSessionPayloadNote(f.Payload, "")
				h.emitSessionNotification(SessionNotificationEvent{
					UserID:  ident.UserID,
					Session: sess,
					Kind:    "session.failed",
					Detail:  detail,
				})
				h.emitSessionStatus(ident.UserID, sess, "failed", detail)
			}
		case "cancelled":
			if prevStatus != "cancelled" {
				detail := extractSessionPayloadNote(f.Payload, "")
				h.emitSessionStatus(ident.UserID, sess, "cancelled", detail)
			}
		}
	}
}

func extractPermissionDetails(payload json.RawMessage) (toolName, reqID, detail string) {
	if len(payload) == 0 {
		return "", "", ""
	}
	var m map[string]any
	if err := json.Unmarshal(payload, &m); err != nil {
		return "", "", ""
	}
	if v, ok := m["tool"].(string); ok {
		toolName = strings.TrimSpace(v)
	} else if v, ok := m["tool_name"].(string); ok {
		toolName = strings.TrimSpace(v)
	}
	if v, ok := m["request_id"].(string); ok {
		reqID = strings.TrimSpace(v)
	}
	for _, key := range []string{"question", "command", "message", "reason", "description", "path"} {
		if v, ok := m[key].(string); ok && strings.TrimSpace(v) != "" {
			detail = store.SanitizeAutomationNote(v)
			break
		}
	}
	return toolName, reqID, detail
}

type taskAutomationStore interface {
	GetTask(ctx context.Context, userID, taskID string) (store.Task, error)
	UpdateTask(ctx context.Context, userID string, t store.Task) (store.Task, error)
	FinishTaskAttemptBySession(ctx context.Context, userID, sessionID, status, summary string) error
}

func isTerminalAutomationTaskStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "done", "completed", "resolved", "cancelled":
		return true
	default:
		return false
	}
}

func isActiveAutomationTaskStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "in_progress", "applying", "investigating", "running":
		return true
	default:
		return false
	}
}

func extractSessionPayloadNote(payload json.RawMessage, fallback string) string {
	if len(payload) > 0 {
		var m map[string]any
		if err := json.Unmarshal(payload, &m); err == nil {
			for _, key := range []string{"error", "reason", "message", "question", "summary", "stderr"} {
				if v, ok := m[key].(string); ok && strings.TrimSpace(v) != "" {
					return store.SanitizeAutomationNote(v)
				}
			}
			tool, _ := m["tool"].(string)
			cmd, _ := m["command"].(string)
			if strings.TrimSpace(tool) != "" && strings.TrimSpace(cmd) != "" {
				return store.SanitizeAutomationNote(fmt.Sprintf("%s: %s", strings.TrimSpace(tool), strings.TrimSpace(cmd)))
			}
			if strings.TrimSpace(cmd) != "" {
				return store.SanitizeAutomationNote(cmd)
			}
			if strings.TrimSpace(tool) != "" {
				return store.SanitizeAutomationNote("Approval requested for " + strings.TrimSpace(tool))
			}
		}
	}
	return store.SanitizeAutomationNote(fallback)
}

func (h *Hub) applyTaskAutomationTransition(ctx context.Context, ts taskAutomationStore, userID, taskID, sessionID, sessionStatus string, payload json.RawMessage, resolvedDetail string) {
	if ts == nil || strings.TrimSpace(taskID) == "" {
		return
	}
	t, err := ts.GetTask(ctx, userID, taskID)
	if err != nil {
		return
	}
	before := t

	switch sessionStatus {
	case "running":
		t.AgentStatus = "running"
		if t.Status == "needs_attention" || t.Status == "in_review" {
			t.Status = "in_progress"
		}
		t.AutomationNote = ""
		if updated, err := ts.UpdateTask(ctx, userID, t); err == nil {
			h.events.Publish(userID, "task.updated", updated)
			h.notifyTaskTransition(userID, before, updated)
		}
	case "waiting_permission":
		note := extractSessionPayloadNote(payload, "エージェントが承認・回答待ちです")
		t.AgentStatus = "waiting_permission"
		t.AutomationNote = note
		if !isTerminalAutomationTaskStatus(t.Status) && t.Status != "needs_attention" {
			t.Status = "in_review"
		}
		if updated, err := ts.UpdateTask(ctx, userID, t); err == nil {
			h.events.Publish(userID, "task.updated", updated)
			h.notifyTaskTransition(userID, before, updated)
		}
	case "completed":
		summary := strings.TrimSpace(resolvedDetail)
		if summary == "" {
			if cand := extractSessionPayloadNote(payload, ""); cand != "" && !IsGenericSessionCompletionNote(cand) {
				summary = cand
			}
		}
		if summary == "" {
			if existing := strings.TrimSpace(t.AutomationNote); existing != "" && !IsGenericSessionCompletionNote(existing) {
				summary = existing
			} else {
				summary = "Agent completed attempt and is ready for review"
			}
		}
		summary = store.SanitizeAutomationNote(summary)
		_ = ts.FinishTaskAttemptBySession(ctx, userID, sessionID, "review", summary)
		t.AgentStatus = "completed"
		t.AutomationNote = summary
		if isActiveAutomationTaskStatus(t.Status) || t.Status == "needs_attention" {
			t.Status = "in_review"
		}
		if updated, err := ts.UpdateTask(ctx, userID, t); err == nil {
			h.events.Publish(userID, "task.updated", updated)
			h.notifyTaskTransition(userID, before, updated)
		}
	case "failed":
		note := extractSessionPayloadNote(payload, "エージェント実行が失敗しました（未処理）")
		_ = ts.FinishTaskAttemptBySession(ctx, userID, sessionID, "failed", note)
		t.AgentStatus = "failed"
		t.AutomationNote = note
		if !isTerminalAutomationTaskStatus(t.Status) {
			t.Status = "needs_attention"
		}
		if updated, err := ts.UpdateTask(ctx, userID, t); err == nil {
			h.events.Publish(userID, "task.updated", updated)
			h.notifyTaskTransition(userID, before, updated)
		}
	case "cancelled":
		note := extractSessionPayloadNote(payload, "エージェント実行が中断されました（未処理）")
		_ = ts.FinishTaskAttemptBySession(ctx, userID, sessionID, "cancelled", note)
		t.AgentStatus = "cancelled"
		t.AutomationNote = note
		if isActiveAutomationTaskStatus(t.Status) {
			t.Status = "needs_attention"
		}
		if updated, err := ts.UpdateTask(ctx, userID, t); err == nil {
			h.events.Publish(userID, "task.updated", updated)
			h.notifyTaskTransition(userID, before, updated)
		}
	}
}

// Call invokes an RPC method on a specific user's agent. Cross-user access is impossible by construction.
func (h *Hub) Call(ctx context.Context, userID, agentID, method string, params any, out any) error {
	h.mu.RLock()
	ac, ok := h.conns[agentKey{userID: userID, agentID: agentID}]
	h.mu.RUnlock()
	if !ok {
		return ErrAgentOffline
	}

	rawParams, err := json.Marshal(params)
	if err != nil {
		return err
	}
	reqID := uuid.NewString()
	respCh := make(chan Envelope, 1)

	ac.pendingMu.Lock()
	ac.pending[reqID] = respCh
	ac.pendingMu.Unlock()

	defer func() {
		ac.pendingMu.Lock()
		delete(ac.pending, reqID)
		ac.pendingMu.Unlock()
	}()

	if err := ac.send(ctx, Envelope{
		Type:    FrameRPCRequest,
		ID:      reqID,
		Method:  method,
		Payload: rawParams,
	}); err != nil {
		return fmt.Errorf("send rpc %s: %w", method, err)
	}

	select {
	case resp, ok := <-respCh:
		if !ok {
			return ErrAgentOffline
		}
		if resp.Error != "" {
			return errors.New(resp.Error)
		}
		if out != nil && len(resp.Payload) > 0 {
			if err := json.Unmarshal(resp.Payload, out); err != nil {
				return fmt.Errorf("decode rpc %s response: %w", method, err)
			}
		}
		return nil
	case <-ctx.Done():
		return ErrRPCTimeout
	}
}
