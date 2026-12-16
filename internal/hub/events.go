package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

// BrowserEvent is pushed in real time strictly to WebSocket clients belonging to OwnerUserID.
type BrowserEvent struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

type eventSub struct {
	ch        chan BrowserEvent
	sessionID string
	cancel    context.CancelFunc
}

// EventBroker isolates real-time pub/sub strictly per user_id and tracks active browser sessions
// so logout, idle timeout, or user disable immediately terminates active WebSockets.
type EventBroker struct {
	mu   sync.RWMutex
	subs map[string]map[*eventSub]struct{}
}

func NewEventBroker() *EventBroker {
	return &EventBroker{
		subs: make(map[string]map[*eventSub]struct{}),
	}
}

func (b *EventBroker) Subscribe(userID string) (chan BrowserEvent, func()) {
	return b.SubscribeSession(userID, "", nil)
}

func (b *EventBroker) SubscribeSession(userID, sessionID string, cancelFn context.CancelFunc) (chan BrowserEvent, func()) {
	sub := &eventSub{
		ch:        make(chan BrowserEvent, 256),
		sessionID: sessionID,
		cancel:    cancelFn,
	}
	b.mu.Lock()
	if b.subs[userID] == nil {
		b.subs[userID] = make(map[*eventSub]struct{})
	}
	b.subs[userID][sub] = struct{}{}
	b.mu.Unlock()

	unsub := func() {
		b.mu.Lock()
		if set, ok := b.subs[userID]; ok {
			delete(set, sub)
			if len(set) == 0 {
				delete(b.subs, userID)
			}
		}
		b.mu.Unlock()
	}
	return sub.ch, unsub
}

func (b *EventBroker) DisconnectSession(userID, sessionID string) {
	if userID == "" {
		return
	}
	var cancels []context.CancelFunc
	b.mu.RLock()
	for sub := range b.subs[userID] {
		if sessionID == "" || sub.sessionID == sessionID {
			if sub.cancel != nil {
				cancels = append(cancels, sub.cancel)
			}
		}
	}
	b.mu.RUnlock()
	for _, fn := range cancels {
		fn()
	}
}

func (b *EventBroker) DisconnectUser(userID string) {
	b.DisconnectSession(userID, "")
}

func (b *EventBroker) Publish(userID, eventType string, payload any) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	ev := BrowserEvent{Type: eventType, Payload: raw}
	b.mu.RLock()
	set := b.subs[userID]
	for sub := range set {
		select {
		case sub.ch <- ev:
		default:
			// Drop if slow consumer so one browser tab cannot stall the hub
		}
	}
	b.mu.RUnlock()
}

// TerminalStreamBroker isolates PTY output streams strictly by (userID, terminalID)
// and tracks persistent reconnectable PTY sessions per user.
var (
	ErrTerminalSessionNotFound = errors.New("terminal session not found")
	ErrTerminalTargetMismatch  = errors.New("terminal session does not belong to target agent or workspace")
)

type termKey struct {
	userID     string
	terminalID string
}

type TerminalStreamMsg struct {
	Type       string `json:"type,omitempty"`
	TerminalID string `json:"terminal_id,omitempty"`
	WorkDir    string `json:"work_dir,omitempty"`
	Cols       uint16 `json:"cols,omitempty"`
	Rows       uint16 `json:"rows,omitempty"`
	Reattached bool   `json:"reattached,omitempty"`
	ReplayB64  string `json:"replay_b64,omitempty"`
	DataB64    string `json:"data_b64,omitempty"`
	Seq        uint64 `json:"seq,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
	Closed     bool   `json:"closed,omitempty"`
	ExitCode   int    `json:"exit_code,omitempty"`
	Error      string `json:"error,omitempty"`
	Code       string `json:"code,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

type TerminalSub struct {
	ch     chan TerminalStreamMsg
	cancel context.CancelFunc
}

type TerminalSessionOptions struct {
	UserID        string
	AgentID       string
	WorkspaceID   string
	WorkDir       string
	Label         string
	AuthSessionID string
	TerminalID    string
	Cols          uint16
	Rows          uint16
	Persistent    bool
	MaxPerUser    int
	IdleTimeout   time.Duration
	Cancel        context.CancelFunc
	OnTerminate   func(reason string)
}

type termSession struct {
	userID        string
	terminalID    string
	agentID       string
	workspaceID   string
	workDir       string
	label         string
	authSessionID string
	cols          uint16
	rows          uint16
	persistent    bool
	createdAt     time.Time
	lastActivity  time.Time
	detachedAt    *time.Time
	idleTimeout   time.Duration
	idleTimer     *time.Timer
	attachedSub   *TerminalSub
	onTerminate   func(reason string)
	terminateOnce sync.Once
}

func (ts *termSession) summaryLocked() TerminalSessionSummary {
	var detachedCopy *time.Time
	if ts.detachedAt != nil {
		t := *ts.detachedAt
		detachedCopy = &t
	}
	return TerminalSessionSummary{
		TerminalID:     ts.terminalID,
		AgentID:        ts.agentID,
		WorkspaceID:    ts.workspaceID,
		WorkDir:        ts.workDir,
		Label:          ts.label,
		Cols:           ts.cols,
		Rows:           ts.rows,
		Attached:       ts.attachedSub != nil,
		CreatedAt:      ts.createdAt,
		LastActivityAt: ts.lastActivity,
		DetachedAt:     detachedCopy,
	}
}

func (ts *termSession) fireTerminate(reason string) {
	if ts.onTerminate == nil {
		return
	}
	ts.terminateOnce.Do(func() {
		ts.onTerminate(reason)
	})
}

type TerminalBroker struct {
	mu       sync.RWMutex
	sessions map[termKey]*termSession
}

func NewTerminalBroker() *TerminalBroker {
	return &TerminalBroker{sessions: make(map[termKey]*termSession)}
}

func (tb *TerminalBroker) Register(userID, terminalID string) (chan TerminalStreamMsg, func()) {
	ch, unreg, _ := tb.RegisterWithMeta(userID, "", "", terminalID, 0, nil)
	return ch, unreg
}

func (tb *TerminalBroker) RegisterWithMeta(userID, agentID, sessionID, terminalID string, maxPerUser int, cancelFn context.CancelFunc) (chan TerminalStreamMsg, func(), error) {
	ch, sub, err := tb.OpenSession(TerminalSessionOptions{
		UserID:        userID,
		AgentID:       agentID,
		AuthSessionID: sessionID,
		TerminalID:    terminalID,
		Persistent:    false,
		MaxPerUser:    maxPerUser,
		Cancel:        cancelFn,
	})
	if err != nil {
		return nil, func() {}, err
	}
	return ch, func() {
		k := termKey{userID: userID, terminalID: terminalID}
		tb.mu.Lock()
		if cur, ok := tb.sessions[k]; ok && cur.attachedSub == sub {
			if cur.idleTimer != nil {
				cur.idleTimer.Stop()
				cur.idleTimer = nil
			}
			delete(tb.sessions, k)
		}
		tb.mu.Unlock()
	}, nil
}

func (tb *TerminalBroker) OpenSession(opts TerminalSessionOptions) (chan TerminalStreamMsg, *TerminalSub, error) {
	k := termKey{userID: opts.UserID, terminalID: opts.TerminalID}
	now := time.Now().UTC()
	sub := &TerminalSub{
		ch:     make(chan TerminalStreamMsg, 128),
		cancel: opts.Cancel,
	}

	tb.mu.Lock()
	if opts.MaxPerUser > 0 {
		if _, replacing := tb.sessions[k]; !replacing {
			active := 0
			for key := range tb.sessions {
				if key.userID == opts.UserID {
					active++
				}
			}
			if active >= opts.MaxPerUser {
				tb.mu.Unlock()
				return nil, nil, fmt.Errorf("concurrent terminal limit reached (max %d)", opts.MaxPerUser)
			}
		}
	}
	sess := &termSession{
		userID:        opts.UserID,
		terminalID:    opts.TerminalID,
		agentID:       opts.AgentID,
		workspaceID:   opts.WorkspaceID,
		workDir:       opts.WorkDir,
		label:         opts.Label,
		authSessionID: opts.AuthSessionID,
		cols:          opts.Cols,
		rows:          opts.Rows,
		persistent:    opts.Persistent,
		createdAt:     now,
		lastActivity:  now,
		idleTimeout:   opts.IdleTimeout,
		attachedSub:   sub,
		onTerminate:   opts.OnTerminate,
	}
	if opts.IdleTimeout > 0 {
		tb.scheduleIdleLocked(k, sess, opts.IdleTimeout)
	}
	tb.sessions[k] = sess
	tb.mu.Unlock()

	return sub.ch, sub, nil
}

func (tb *TerminalBroker) scheduleIdleLocked(k termKey, sess *termSession, after time.Duration) {
	if sess.idleTimer != nil {
		sess.idleTimer.Stop()
	}
	sess.idleTimer = time.AfterFunc(after, func() {
		tb.checkIdle(k, sess)
	})
}

func (tb *TerminalBroker) checkIdle(k termKey, sess *termSession) {
	var sub *TerminalSub
	tb.mu.Lock()
	cur, ok := tb.sessions[k]
	if !ok || cur != sess {
		tb.mu.Unlock()
		return
	}
	remaining := sess.idleTimeout - time.Since(sess.lastActivity)
	if remaining > 0 {
		tb.scheduleIdleLocked(k, sess, remaining)
		tb.mu.Unlock()
		return
	}
	delete(tb.sessions, k)
	if sess.idleTimer != nil {
		sess.idleTimer.Stop()
		sess.idleTimer = nil
	}
	sub = sess.attachedSub
	sess.attachedSub = nil
	tb.mu.Unlock()

	if sub != nil {
		select {
		case sub.ch <- TerminalStreamMsg{Closed: true, Reason: "idle_timeout", Error: "terminal closed due to idle timeout"}:
		default:
		}
		if sub.cancel != nil {
			sub.cancel()
		}
	}
	sess.fireTerminate("idle_timeout")
}

func (tb *TerminalBroker) AbortOpen(userID, terminalID string) {
	k := termKey{userID: userID, terminalID: terminalID}
	tb.mu.Lock()
	if sess, ok := tb.sessions[k]; ok {
		if sess.idleTimer != nil {
			sess.idleTimer.Stop()
			sess.idleTimer = nil
		}
		delete(tb.sessions, k)
	}
	tb.mu.Unlock()
}

func (tb *TerminalBroker) AttachSession(userID, agentID, workspaceID, authSessionID, terminalID string, cols, rows uint16, cancelFn context.CancelFunc) (chan TerminalStreamMsg, *TerminalSub, TerminalSessionSummary, error) {
	k := termKey{userID: userID, terminalID: terminalID}
	sub := &TerminalSub{
		ch:     make(chan TerminalStreamMsg, 128),
		cancel: cancelFn,
	}

	var oldSub *TerminalSub
	var summary TerminalSessionSummary

	tb.mu.Lock()
	sess, ok := tb.sessions[k]
	if !ok || !sess.persistent {
		tb.mu.Unlock()
		return nil, nil, TerminalSessionSummary{}, ErrTerminalSessionNotFound
	}
	if (agentID != "" && sess.agentID != agentID) || (workspaceID != "" && sess.workspaceID != workspaceID) {
		tb.mu.Unlock()
		return nil, nil, TerminalSessionSummary{}, ErrTerminalTargetMismatch
	}
	oldSub = sess.attachedSub
	sess.attachedSub = sub
	sess.authSessionID = authSessionID
	sess.detachedAt = nil
	sess.lastActivity = time.Now().UTC()
	if cols > 0 && rows > 0 {
		sess.cols = cols
		sess.rows = rows
	}
	summary = sess.summaryLocked()
	tb.mu.Unlock()

	if oldSub != nil {
		select {
		case oldSub.ch <- TerminalStreamMsg{
			Type:       "detached",
			TerminalID: terminalID,
			Reason:     "attached_elsewhere",
		}:
		default:
		}
		if oldSub.cancel != nil {
			oldSub.cancel()
		}
	}

	return sub.ch, sub, summary, nil
}

func (tb *TerminalBroker) DetachSub(userID, terminalID string, sub *TerminalSub) bool {
	k := termKey{userID: userID, terminalID: terminalID}
	tb.mu.Lock()
	defer tb.mu.Unlock()
	sess, ok := tb.sessions[k]
	if !ok || sess.attachedSub != sub {
		return false
	}
	now := time.Now().UTC()
	sess.attachedSub = nil
	sess.detachedAt = &now
	return true
}

func (tb *TerminalBroker) Touch(userID, terminalID string) {
	k := termKey{userID: userID, terminalID: terminalID}
	tb.mu.Lock()
	if sess, ok := tb.sessions[k]; ok {
		sess.lastActivity = time.Now().UTC()
	}
	tb.mu.Unlock()
}

func (tb *TerminalBroker) UpdateSize(userID, terminalID string, cols, rows uint16) {
	k := termKey{userID: userID, terminalID: terminalID}
	tb.mu.Lock()
	if sess, ok := tb.sessions[k]; ok {
		sess.lastActivity = time.Now().UTC()
		if cols > 0 && rows > 0 {
			sess.cols = cols
			sess.rows = rows
		}
	}
	tb.mu.Unlock()
}

func (tb *TerminalBroker) TerminateSession(userID, terminalID, reason string) bool {
	k := termKey{userID: userID, terminalID: terminalID}
	tb.mu.Lock()
	sess, ok := tb.sessions[k]
	if !ok {
		tb.mu.Unlock()
		return false
	}
	delete(tb.sessions, k)
	if sess.idleTimer != nil {
		sess.idleTimer.Stop()
		sess.idleTimer = nil
	}
	sub := sess.attachedSub
	sess.attachedSub = nil
	tb.mu.Unlock()

	if sub != nil {
		select {
		case sub.ch <- TerminalStreamMsg{Closed: true, Reason: reason}:
		default:
		}
		if sub.cancel != nil {
			sub.cancel()
		}
	}
	sess.fireTerminate(reason)
	return true
}

func (tb *TerminalBroker) HandleExit(userID, terminalID string, exitCode int, errMsg string) {
	k := termKey{userID: userID, terminalID: terminalID}
	tb.mu.Lock()
	sess, ok := tb.sessions[k]
	if !ok {
		tb.mu.Unlock()
		return
	}
	delete(tb.sessions, k)
	if sess.idleTimer != nil {
		sess.idleTimer.Stop()
		sess.idleTimer = nil
	}
	sub := sess.attachedSub
	sess.attachedSub = nil
	tb.mu.Unlock()

	if sub != nil {
		select {
		case sub.ch <- TerminalStreamMsg{Closed: true, ExitCode: exitCode, Error: errMsg}:
		default:
		}
	}
	sess.fireTerminate("process_exited")
}

func (tb *TerminalBroker) ListSessions(userID string) []TerminalSessionSummary {
	tb.mu.RLock()
	out := make([]TerminalSessionSummary, 0)
	for k, sess := range tb.sessions {
		if k.userID == userID && sess.persistent {
			out = append(out, sess.summaryLocked())
		}
	}
	tb.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out
}

func (tb *TerminalBroker) GetSession(userID, terminalID string) (TerminalSessionSummary, bool) {
	tb.mu.RLock()
	defer tb.mu.RUnlock()
	sess, ok := tb.sessions[termKey{userID: userID, terminalID: terminalID}]
	if !ok || !sess.persistent {
		return TerminalSessionSummary{}, false
	}
	return sess.summaryLocked(), true
}

func (tb *TerminalBroker) Deliver(userID, terminalID string, msg TerminalStreamMsg) {
	k := termKey{userID: userID, terminalID: terminalID}
	tb.mu.Lock()
	sess := tb.sessions[k]
	var sub *TerminalSub
	if sess != nil {
		sess.lastActivity = time.Now().UTC()
		sub = sess.attachedSub
	}
	tb.mu.Unlock()
	if sub != nil {
		select {
		case sub.ch <- msg:
		default:
		}
	}
}

func (tb *TerminalBroker) CloseForAgent(userID, agentID, reason string) {
	if userID == "" || agentID == "" {
		return
	}
	type closeItem struct {
		sess *termSession
		sub  *TerminalSub
	}
	var matched []closeItem
	tb.mu.Lock()
	for k, sess := range tb.sessions {
		if k.userID == userID && sess.agentID == agentID {
			sub := sess.attachedSub
			if sess.persistent {
				delete(tb.sessions, k)
				if sess.idleTimer != nil {
					sess.idleTimer.Stop()
					sess.idleTimer = nil
				}
				sess.attachedSub = nil
			}
			matched = append(matched, closeItem{sess: sess, sub: sub})
		}
	}
	tb.mu.Unlock()
	for _, item := range matched {
		if item.sub != nil {
			select {
			case item.sub.ch <- TerminalStreamMsg{Closed: true, Error: reason, Reason: reason}:
			default:
			}
			if item.sub.cancel != nil {
				item.sub.cancel()
			}
		}
		if item.sess.persistent {
			item.sess.fireTerminate(reason)
		}
	}
}

func (tb *TerminalBroker) CloseForSession(userID, sessionID, reason string) {
	if userID == "" {
		return
	}
	type closeItem struct {
		sess *termSession
		sub  *TerminalSub
	}
	var matched []closeItem
	tb.mu.Lock()
	for k, sess := range tb.sessions {
		if k.userID == userID && (sessionID == "" || sess.authSessionID == sessionID) {
			sub := sess.attachedSub
			if sess.persistent {
				delete(tb.sessions, k)
				if sess.idleTimer != nil {
					sess.idleTimer.Stop()
					sess.idleTimer = nil
				}
				sess.attachedSub = nil
			}
			matched = append(matched, closeItem{sess: sess, sub: sub})
		}
	}
	tb.mu.Unlock()
	for _, item := range matched {
		if item.sub != nil {
			select {
			case item.sub.ch <- TerminalStreamMsg{Closed: true, Error: reason, Reason: reason}:
			default:
			}
			if item.sub.cancel != nil {
				item.sub.cancel()
			}
		}
		if item.sess.persistent {
			item.sess.fireTerminate(reason)
		}
	}
}

func (tb *TerminalBroker) CloseForUser(userID, reason string) {
	tb.CloseForSession(userID, "", reason)
}
