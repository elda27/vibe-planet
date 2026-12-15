package hub

import (
	"encoding/json"
	"sync"
)

// BrowserEvent is pushed in real time strictly to WebSocket clients belonging to OwnerUserID.
type BrowserEvent struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

// EventBroker isolates real-time pub/sub strictly per user_id.
type EventBroker struct {
	mu   sync.RWMutex
	subs map[string]map[chan BrowserEvent]struct{}
}

func NewEventBroker() *EventBroker {
	return &EventBroker{
		subs: make(map[string]map[chan BrowserEvent]struct{}),
	}
}

func (b *EventBroker) Subscribe(userID string) (chan BrowserEvent, func()) {
	ch := make(chan BrowserEvent, 256)
	b.mu.Lock()
	if b.subs[userID] == nil {
		b.subs[userID] = make(map[chan BrowserEvent]struct{})
	}
	b.subs[userID][ch] = struct{}{}
	b.mu.Unlock()

	cancel := func() {
		b.mu.Lock()
		if set, ok := b.subs[userID]; ok {
			delete(set, ch)
			if len(set) == 0 {
				delete(b.subs, userID)
			}
		}
		b.mu.Unlock()
	}
	return ch, cancel
}

func (b *EventBroker) Publish(userID, eventType string, payload any) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	ev := BrowserEvent{Type: eventType, Payload: raw}
	b.mu.RLock()
	set := b.subs[userID]
	for ch := range set {
		select {
		case ch <- ev:
		default:
			// Drop if slow consumer so one browser tab cannot stall the hub
		}
	}
	b.mu.RUnlock()
}

// TerminalStreamBroker isolates PTY output streams strictly by (userID, terminalID).
type termKey struct {
	userID     string
	terminalID string
}

type TerminalStreamMsg struct {
	DataB64  string `json:"data_b64,omitempty"`
	Closed   bool   `json:"closed,omitempty"`
	ExitCode int    `json:"exit_code,omitempty"`
	Error    string `json:"error,omitempty"`
}

type TerminalBroker struct {
	mu   sync.RWMutex
	subs map[termKey]chan TerminalStreamMsg
}

func NewTerminalBroker() *TerminalBroker {
	return &TerminalBroker{subs: make(map[termKey]chan TerminalStreamMsg)}
}

func (tb *TerminalBroker) Register(userID, terminalID string) (chan TerminalStreamMsg, func()) {
	ch := make(chan TerminalStreamMsg, 128)
	k := termKey{userID: userID, terminalID: terminalID}
	tb.mu.Lock()
	tb.subs[k] = ch
	tb.mu.Unlock()
	return ch, func() {
		tb.mu.Lock()
		if cur, ok := tb.subs[k]; ok && cur == ch {
			delete(tb.subs, k)
		}
		tb.mu.Unlock()
	}
}

func (tb *TerminalBroker) Deliver(userID, terminalID string, msg TerminalStreamMsg) {
	tb.mu.RLock()
	ch := tb.subs[termKey{userID: userID, terminalID: terminalID}]
	tb.mu.RUnlock()
	if ch != nil {
		select {
		case ch <- msg:
		default:
		}
	}
}
