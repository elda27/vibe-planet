package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/elda27/vibe-planet/internal/hub"
)

func TestDaemonBuffersAndFlushesSessionEventsAcrossDisconnect(t *testing.T) {
	d := NewDaemon(t.TempDir(), nil)

	// Emit events while disconnected (d.ws == nil): must be buffered, never silently dropped.
	d.enqueueSessionEvent(hub.SessionEventFrame{
		SessionID: "sess-1",
		Kind:      "assistant_message",
		Payload:   json.RawMessage(`{"text":"final chunk","delta":true}`),
	})
	d.enqueueSessionEvent(hub.SessionEventFrame{
		SessionID: "sess-1",
		Kind:      "system",
		Status:    "completed",
		Payload:   json.RawMessage(`{"message":"agy session completed cleanly."}`),
	})

	if got := d.pendingSessionEventCount(); got != 2 {
		t.Fatalf("expected 2 buffered session events while offline, got %d", got)
	}

	// Stand up a local WebSocket server to verify ordered delivery upon reconnect.
	var (
		mu       sync.Mutex
		received []hub.SessionEventFrame
		doneCh   = make(chan struct{})
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "done")
		for {
			var env hub.Envelope
			if err := wsjson.Read(r.Context(), conn, &env); err != nil {
				return
			}
			if env.Type == hub.FrameSessionEvent {
				var f hub.SessionEventFrame
				if err := json.Unmarshal(env.Payload, &f); err == nil {
					mu.Lock()
					received = append(received, f)
					n := len(received)
					mu.Unlock()
					if n == 2 {
						close(doneCh)
						return
					}
				}
			}
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	ws, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial test ws: %v", err)
	}
	defer ws.Close(websocket.StatusNormalClosure, "bye")

	d.writeMu.Lock()
	d.ws = ws
	d.writeMu.Unlock()

	if ok := d.flushPendingSessionEvents(); !ok {
		t.Fatalf("expected flushPendingSessionEvents to succeed when connected")
	}
	if got := d.pendingSessionEventCount(); got != 0 {
		t.Fatalf("expected pending buffer to drain to 0, got %d", got)
	}

	select {
	case <-doneCh:
	case <-ctx.Done():
		t.Fatalf("timed out waiting for flushed events")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(received) != 2 {
		t.Fatalf("expected 2 received frames, got %d", len(received))
	}
	if received[0].Kind != "assistant_message" || received[1].Status != "completed" {
		t.Fatalf("expected ordered delivery [assistant_message, completed], got %+v", received)
	}
}

func TestDaemonPendingEventQueuePrioritizesTerminalStatusEvents(t *testing.T) {
	d := NewDaemon(t.TempDir(), nil)

	// Fill beyond queue capacity with low-priority delta frames, then enqueue a critical completed status.
	for i := 0; i < maxPendingSessionEvents+50; i++ {
		d.enqueueSessionEvent(hub.SessionEventFrame{
			SessionID: "sess-noisy",
			Kind:      "assistant_message",
			Payload:   json.RawMessage(`{"text":"chunk","delta":true}`),
		})
	}
	d.enqueueSessionEvent(hub.SessionEventFrame{
		SessionID: "sess-noisy",
		Kind:      "system",
		Status:    "completed",
		Payload:   json.RawMessage(`{"message":"done"}`),
	})
	// Add even more deltas after the critical status to ensure critical status isn't evicted.
	for i := 0; i < 100; i++ {
		d.enqueueSessionEvent(hub.SessionEventFrame{
			SessionID: "sess-other",
			Kind:      "assistant_message",
			Payload:   json.RawMessage(`{"text":"more","delta":true}`),
		})
	}

	d.sessionEventsMu.Lock()
	defer d.sessionEventsMu.Unlock()
	if len(d.pendingEvents) > maxPendingSessionEvents {
		t.Fatalf("queue exceeded max capacity %d: got %d", maxPendingSessionEvents, len(d.pendingEvents))
	}
	foundCompleted := false
	for _, ev := range d.pendingEvents {
		if ev.SessionID == "sess-noisy" && ev.Status == "completed" {
			foundCompleted = true
			break
		}
	}
	if !foundCompleted {
		t.Fatalf("expected critical completed status frame to be retained when evicting noisy deltas")
	}
}

func TestSessionRunnerActiveSessionIDs(t *testing.T) {
	runner := NewSessionRunner(func(hub.SessionEventFrame) {})
	if ids := runner.ActiveSessionIDs(); len(ids) != 0 {
		t.Fatalf("expected empty active session IDs initially, got %v", ids)
	}

	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	runner.mu.Lock()
	runner.runs["s-1"] = &activeRun{cancel: cancel, permWaits: make(map[string]chan permissionDecision)}
	runner.runs["s-2"] = &activeRun{cancel: cancel, permWaits: make(map[string]chan permissionDecision)}
	runner.mu.Unlock()

	ids := runner.ActiveSessionIDs()
	if len(ids) != 2 {
		t.Fatalf("expected 2 active session IDs, got %v", ids)
	}
	seen := map[string]bool{}
	for _, id := range ids {
		seen[id] = true
	}
	if !seen["s-1"] || !seen["s-2"] {
		t.Fatalf("unexpected active session IDs: %v", ids)
	}
}

func TestAgyACPHandshakeTimeoutPreventsInfiniteHang(t *testing.T) {
	oldInit := agyACPInitTimeout
	oldOpen := agyACPOpenTimeout
	oldCfg := agyACPConfigTimeout
	agyACPInitTimeout = 150 * time.Millisecond
	agyACPOpenTimeout = 150 * time.Millisecond
	agyACPConfigTimeout = 150 * time.Millisecond
	defer func() {
		agyACPInitTimeout = oldInit
		agyACPOpenTimeout = oldOpen
		agyACPConfigTimeout = oldCfg
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	runner := NewSessionRunner(func(hub.SessionEventFrame) {})
	ar := &activeRun{cancel: cancel, permWaits: make(map[string]chan permissionDecision)}
	ds := newDriverSession(runner, ar, hub.StartSessionParams{
		SessionID: "vp-timeout-1",
		Provider:  "agy",
		Prompt:    "hello",
	}, "agy", "/tmp", nil, "")
	defer ds.close()

	// Unresponsive ACP server pipe (never writes any response to initialize).
	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()
	defer serverW.Close()
	defer clientW.Close()
	go func() {
		_, _ = io.Copy(io.Discard, serverR)
	}()

	start := time.Now()
	err := runAgyACPOnIO(ctx, ds, clientR, clientW, nil)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatalf("expected initialize timeout error, got nil")
	}
	if elapsed > 1500*time.Millisecond {
		t.Fatalf("runAgyACPOnIO took too long (%v); initialize timeout did not fire", elapsed)
	}
}

func TestAgyACPDoesNotHangWhenDescendantHoldsStderr(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix shell script test")
	}

	tmpDir := t.TempDir()
	fakeBin := filepath.Join(tmpDir, "fake-agy.sh")
	// Fake agy spawns a background sleep process that inherits stderr, then exits immediately on initialize.
	script := `#!/bin/sh
sleep 30 >/dev/null &
read line
exit 1
`
	if err := os.WriteFile(fakeBin, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake script: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	runner := NewSessionRunner(func(hub.SessionEventFrame) {})
	ar := &activeRun{cancel: cancel, permWaits: make(map[string]chan permissionDecision)}
	ds := newDriverSession(runner, ar, hub.StartSessionParams{
		SessionID: "vp-descendant-1",
		Provider:  "agy",
		Prompt:    "hello",
	}, "agy", tmpDir, nil, "")
	defer ds.close()

	start := time.Now()
	err := runAgyACP(ctx, ds, fakeBin)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatalf("expected error from failing fake agy, got nil")
	}
	if elapsed > 5*time.Second {
		t.Fatalf("runAgyACP hung waiting for descendant holding stderr (elapsed=%v)", elapsed)
	}
}

func TestJSONRPCConnReadsLargeLineOver8MB(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()
	defer clientW.Close()

	largeText := strings.Repeat("x", 9*1024*1024) // > 8 MiB legacy bufio.Scanner cap
	gotNotifLen := make(chan int, 1)

	conn := newJSONRPCConn(clientR, clientW, func(method string, params json.RawMessage) {
		if method == "session/update" {
			gotNotifLen <- len(params)
		}
	}, nil)

	go func() {
		defer serverW.Close()
		br := bufio.NewReader(serverR)
		line, err := br.ReadBytes('\n')
		if err != nil {
			return
		}
		var req map[string]any
		_ = json.Unmarshal(line, &req)
		// Send a >8MB notification first, then the RPC response.
		notif, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"method":  "session/update",
			"params":  map[string]any{"blob": largeText},
		})
		_, _ = serverW.Write(append(notif, '\n'))
		resp, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      req["id"],
			"result":  map[string]any{"stopReason": "end_turn"},
		})
		_, _ = serverW.Write(append(resp, '\n'))
	}()

	var res struct {
		StopReason string `json:"stopReason"`
	}
	if err := conn.Call(ctx, "session/prompt", map[string]any{"sessionId": "s1"}, &res); err != nil {
		t.Fatalf("conn.Call failed on >8MB line: %v", err)
	}
	if res.StopReason != "end_turn" {
		t.Fatalf("unexpected stopReason: %q", res.StopReason)
	}
	select {
	case n := <-gotNotifLen:
		if n < 9*1024*1024 {
			t.Fatalf("expected >9MB notification payload, got %d", n)
		}
	case <-ctx.Done():
		t.Fatalf("did not receive large notification")
	}
}
