package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elda27/vibe-planet/internal/hub"
)

func TestAgyACPDriverFullFlow(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var (
		mu             sync.Mutex
		frames         []hub.SessionEventFrame
		permDecisionCh = make(chan string, 1)
	)

	var runner *SessionRunner
	runner = NewSessionRunner(func(f hub.SessionEventFrame) {
		mu.Lock()
		frames = append(frames, f)
		mu.Unlock()
		if f.Kind == "permission_request" {
			var p struct {
				RequestID string `json:"request_id"`
			}
			if json.Unmarshal(f.Payload, &p) == nil && p.RequestID != "" {
				go func() {
					_ = runner.RespondPermission(hub.PermissionRespondParams{
						SessionID: f.SessionID,
						RequestID: p.RequestID,
						Approved:  true,
						Decision:  "allow_always",
					})
				}()
			}
		}
	})

	ar := &activeRun{cancel: cancel, permWaits: make(map[string]chan permissionDecision)}
	runner.mu.Lock()
	runner.runs["vp-sess-1"] = ar
	runner.mu.Unlock()

	ds := newDriverSession(runner, ar, hub.StartSessionParams{
		SessionID:      "vp-sess-1",
		Provider:       "agy",
		PermissionMode: "auto",
		Prompt:         "Check status",
	}, "agy", "/tmp", nil, "")
	defer ds.close()

	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()

	// Mock ACP server goroutine
	go func() {
		defer serverW.Close()
		sc := bufio.NewScanner(serverR)
		writeMsg := func(v any) {
			b, _ := json.Marshal(v)
			_, _ = serverW.Write(append(b, '\n'))
		}
		for sc.Scan() {
			var msg map[string]any
			if json.Unmarshal(sc.Bytes(), &msg) != nil {
				continue
			}
			method, _ := msg["method"].(string)
			id := msg["id"]
			switch method {
			case "initialize":
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"id":      id,
					"result": map[string]any{
						"protocolVersion": 1,
						"authMethods":     []any{},
					},
				})
			case "session/new":
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"id":      id,
					"result": map[string]any{
						"sessionId": "agy-conv-123",
						"modes": map[string]any{
							"currentModeId": "default",
							"availableModes": []map[string]any{
								{"id": "default", "name": "Default"},
								{"id": "auto", "name": "Auto"},
							},
						},
					},
				})
			case "session/set_mode":
				writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
			case "session/prompt":
				// Stream thought + tool_call
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": "agy-conv-123",
						"update": map[string]any{
							"sessionUpdate": "agent_thought_chunk",
							"content":       map[string]any{"type": "text", "text": "thinking..."},
						},
					},
				})
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": "agy-conv-123",
						"update": map[string]any{
							"sessionUpdate": "tool_call",
							"toolCallId":    "tc-1",
							"title":         "Run command",
							"kind":          "execute",
							"rawInput":      map[string]any{"command": "git status"},
						},
					},
				})
				// Request permission from client
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"id":      "srv-perm-1",
					"method":  "session/request_permission",
					"params": map[string]any{
						"sessionId": "agy-conv-123",
						"toolCall": map[string]any{
							"toolCallId": "tc-1",
							"title":      "Run command",
							"kind":       "execute",
							"rawInput":   map[string]any{"command": "git status"},
						},
						"options": []map[string]any{
							{"optionId": "opt-once", "name": "Allow once", "kind": "allow_once"},
							{"optionId": "opt-always", "name": "Allow always", "kind": "allow_always"},
							{"optionId": "opt-reject", "name": "Reject", "kind": "reject_once"},
						},
					},
				})
				// Read permission response from client
				if sc.Scan() {
					var permResp struct {
						Result struct {
							Outcome struct {
								Outcome  string `json:"outcome"`
								OptionID string `json:"optionId"`
							} `json:"outcome"`
						} `json:"result"`
					}
					_ = json.Unmarshal(sc.Bytes(), &permResp)
					permDecisionCh <- permResp.Result.Outcome.OptionID
				}
				// Stream assistant reply and complete turn
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": "agy-conv-123",
						"update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"content":       map[string]any{"type": "text", "text": "Clean "},
						},
					},
				})
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": "agy-conv-123",
						"update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"content":       map[string]any{"type": "text", "text": "tree!"},
						},
					},
				})
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"id":      id,
					"result":  map[string]any{"stopReason": "end_turn"},
				})
				return
			}
		}
	}()

	if err := runAgyACPOnIO(ctx, ds, clientR, clientW, nil); err != nil {
		t.Fatalf("runAgyACPOnIO failed: %v", err)
	}
	ds.close()
	_ = clientW.Close()

	select {
	case optID := <-permDecisionCh:
		if optID != "opt-always" {
			t.Fatalf("expected ACP optionId opt-always, got %q", optID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for permission response")
	}

	mu.Lock()
	defer mu.Unlock()
	var sawExtID, sawPermReq, sawCompleted bool
	var assistantText strings.Builder
	for _, f := range frames {
		if f.ExternalSessionID == "agy-conv-123" {
			sawExtID = true
		}
		if f.Kind == "permission_request" {
			sawPermReq = true
		}
		if f.Kind == "assistant_message" {
			var p struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(f.Payload, &p)
			assistantText.WriteString(p.Text)
		}
		if f.Status == "completed" {
			sawCompleted = true
		}
	}
	if !sawExtID {
		t.Fatal("expected external_session_id agy-conv-123 to be emitted")
	}
	if !sawPermReq {
		t.Fatal("expected permission_request event")
	}
	if !sawCompleted {
		t.Fatal("expected completed status")
	}
	if assistantText.String() != "Clean tree!" {
		t.Fatalf("expected coalesced assistant text 'Clean tree!', got %q", assistantText.String())
	}
}

func TestAgyACPDriverAuthFallbackSentinel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	runner := NewSessionRunner(func(hub.SessionEventFrame) {})
	ar := &activeRun{cancel: cancel, permWaits: make(map[string]chan permissionDecision)}
	ds := newDriverSession(runner, ar, hub.StartSessionParams{SessionID: "vp-auth", Provider: "agy", Prompt: "hi"}, "agy", "/tmp", nil, "")
	defer ds.close()

	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()

	go func() {
		defer serverW.Close()
		sc := bufio.NewScanner(serverR)
		writeMsg := func(v any) {
			b, _ := json.Marshal(v)
			_, _ = serverW.Write(append(b, '\n'))
		}
		for sc.Scan() {
			var msg map[string]any
			if json.Unmarshal(sc.Bytes(), &msg) != nil {
				continue
			}
			id := msg["id"]
			switch msg["method"] {
			case "initialize":
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"id":      id,
					"result": map[string]any{
						"protocolVersion": 1,
						"authMethods":     []map[string]any{{"id": "oauth-personal"}},
					},
				})
			case "session/new":
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"id":      id,
					"error":   map[string]any{"code": -32000, "message": "Authentication required"},
				})
			case "authenticate":
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"id":      id,
					"error":   map[string]any{"code": -32603, "message": "No browser is available here"},
				})
				return
			}
		}
	}()

	err := runAgyACPOnIO(ctx, ds, clientR, clientW, nil)
	_ = clientW.Close()
	if !errors.Is(err, errACPAuthRequired) {
		t.Fatalf("expected errACPAuthRequired, got %v", err)
	}
}

func TestAgyStreamJSONParser(t *testing.T) {
	var frames []hub.SessionEventFrame
	runner := NewSessionRunner(func(f hub.SessionEventFrame) {
		frames = append(frames, f)
	})
	ar := &activeRun{permWaits: make(map[string]chan permissionDecision)}
	ds := newDriverSession(runner, ar, hub.StartSessionParams{SessionID: "vp-stream", Provider: "agy"}, "agy", "/tmp", nil, "")

	ndjson := strings.Join([]string{
		`{"type":"init","session_id":"agy-stream-55"}`,
		`{"type":"thinking","text":"planning"}`,
		`{"type":"tool_use","tool_name":"read_file","parameters":{"path":"README.md"}}`,
		`{"type":"tool_result","tool_name":"read_file","text":"ok"}`,
		`{"type":"message","role":"assistant","delta":true,"content":"Hello "}`,
		`{"type":"message","role":"assistant","delta":true,"content":"world"}`,
		`{"type":"result","session_id":"agy-stream-55"}`,
	}, "\n")

	parseAgyStreamJSONReader(ds, strings.NewReader(ndjson))
	ds.close()

	var extID string
	var text strings.Builder
	for _, f := range frames {
		if f.ExternalSessionID != "" {
			extID = f.ExternalSessionID
		}
		if f.Kind == "assistant_message" {
			var p struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(f.Payload, &p)
			text.WriteString(p.Text)
		}
	}
	if extID != "agy-stream-55" {
		t.Fatalf("expected extID agy-stream-55, got %q", extID)
	}
	if text.String() != "Hello world" {
		t.Fatalf("expected 'Hello world', got %q", text.String())
	}
}

func TestCodexAppServerDriverFullFlow(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var (
		mu          sync.Mutex
		frames      []hub.SessionEventFrame
		permCount   int
		decisionsCh = make(chan string, 2)
	)

	var runner *SessionRunner
	runner = NewSessionRunner(func(f hub.SessionEventFrame) {
		mu.Lock()
		frames = append(frames, f)
		mu.Unlock()
		if f.Kind == "permission_request" {
			var p struct {
				RequestID string `json:"request_id"`
			}
			if json.Unmarshal(f.Payload, &p) == nil && p.RequestID != "" {
				mu.Lock()
				permCount++
				n := permCount
				mu.Unlock()
				go func() {
					// Approve first (command), deny second (fileChange)
					if n == 1 {
						_ = runner.RespondPermission(hub.PermissionRespondParams{
							SessionID: f.SessionID,
							RequestID: p.RequestID,
							Approved:  true,
							Decision:  "allow_once",
						})
					} else {
						_ = runner.RespondPermission(hub.PermissionRespondParams{
							SessionID: f.SessionID,
							RequestID: p.RequestID,
							Approved:  false,
							Decision:  "deny",
						})
					}
				}()
			}
		}
	})

	ar := &activeRun{cancel: cancel, permWaits: make(map[string]chan permissionDecision)}
	runner.mu.Lock()
	runner.runs["vp-codex-1"] = ar
	runner.mu.Unlock()

	ds := newDriverSession(runner, ar, hub.StartSessionParams{
		SessionID: "vp-codex-1",
		Provider:  "codex",
		Prompt:    "Run tests",
	}, "codex", "/tmp", nil, "")
	defer ds.close()

	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()

	go func() {
		defer serverW.Close()
		sc := bufio.NewScanner(serverR)
		writeMsg := func(v any) {
			b, _ := json.Marshal(v)
			_, _ = serverW.Write(append(b, '\n'))
		}
		for sc.Scan() {
			var msg map[string]any
			if json.Unmarshal(sc.Bytes(), &msg) != nil {
				continue
			}
			method, _ := msg["method"].(string)
			id := msg["id"]
			switch method {
			case "initialize":
				writeMsg(map[string]any{"id": id, "result": map[string]any{"userAgent": "codex-mock"}})
			case "initialized":
				// no response for notification
			case "thread/start":
				writeMsg(map[string]any{
					"id": id,
					"result": map[string]any{
						"thread": map[string]any{"id": "codex-thread-99"},
					},
				})
			case "turn/start":
				writeMsg(map[string]any{
					"id": id,
					"result": map[string]any{
						"turn": map[string]any{"id": "turn-1"},
					},
				})
				writeMsg(map[string]any{
					"method": "item/reasoning/summaryTextDelta",
					"params": map[string]any{"delta": "Checking files"},
				})
				writeMsg(map[string]any{
					"method": "item/started",
					"params": map[string]any{
						"item": map[string]any{"id": "it-cmd", "type": "commandExecution", "command": "go test ./..."},
					},
				})
				// 1. Command approval request
				writeMsg(map[string]any{
					"id":     "appr-1",
					"method": "item/commandExecution/requestApproval",
					"params": map[string]any{
						"itemId":      "it-cmd",
						"threadId":    "codex-thread-99",
						"turnId":      "turn-1",
						"startedAtMs": 1,
						"command":     "go test ./...",
					},
				})
				if sc.Scan() {
					var resp struct {
						Result struct {
							Decision string `json:"decision"`
						} `json:"result"`
					}
					_ = json.Unmarshal(sc.Bytes(), &resp)
					decisionsCh <- resp.Result.Decision
				}
				// 2. File change approval request
				writeMsg(map[string]any{
					"id":     "appr-2",
					"method": "item/fileChange/requestApproval",
					"params": map[string]any{
						"itemId":      "it-fc",
						"threadId":    "codex-thread-99",
						"turnId":      "turn-1",
						"startedAtMs": 2,
						"reason":      "Apply patch",
					},
				})
				if sc.Scan() {
					var resp struct {
						Result struct {
							Decision string `json:"decision"`
						} `json:"result"`
					}
					_ = json.Unmarshal(sc.Bytes(), &resp)
					decisionsCh <- resp.Result.Decision
				}
				writeMsg(map[string]any{
					"method": "item/agentMessage/delta",
					"params": map[string]any{"itemId": "msg-1", "delta": "All "},
				})
				writeMsg(map[string]any{
					"method": "item/agentMessage/delta",
					"params": map[string]any{"itemId": "msg-1", "delta": "green!"},
				})
				// Completed item should not duplicate already-streamed msg-1
				writeMsg(map[string]any{
					"method": "item/completed",
					"params": map[string]any{
						"item": map[string]any{"id": "msg-1", "type": "agentMessage", "text": "All green!"},
					},
				})
				writeMsg(map[string]any{
					"method": "turn/completed",
					"params": map[string]any{
						"threadId": "codex-thread-99",
						"turn":     map[string]any{"id": "turn-1", "status": "completed"},
					},
				})
				return
			}
		}
	}()

	if err := runCodexAppServerOnIO(ctx, ds, clientR, clientW); err != nil {
		t.Fatalf("runCodexAppServerOnIO failed: %v", err)
	}
	ds.close()
	_ = clientW.Close()

	d1 := <-decisionsCh
	d2 := <-decisionsCh
	if d1 != "accept" || d2 != "decline" {
		t.Fatalf("expected decisions [accept, decline], got [%s, %s]", d1, d2)
	}

	mu.Lock()
	defer mu.Unlock()
	var sawExtID, sawCompleted bool
	var text strings.Builder
	for _, f := range frames {
		if f.ExternalSessionID == "codex-thread-99" {
			sawExtID = true
		}
		if f.Kind == "assistant_message" {
			var p struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(f.Payload, &p)
			text.WriteString(p.Text)
		}
		if f.Status == "completed" {
			sawCompleted = true
		}
	}
	if !sawExtID {
		t.Fatal("expected external_session_id codex-thread-99")
	}
	if !sawCompleted {
		t.Fatal("expected completed status")
	}
	if text.String() != "All green!" {
		t.Fatalf("expected deduplicated 'All green!', got %q", text.String())
	}
}

func TestClaudeStreamDriverFullFlow(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var (
		mu             sync.Mutex
		frames         []hub.SessionEventFrame
		ctrlRespCh     = make(chan string, 1)
	)

	var runner *SessionRunner
	runner = NewSessionRunner(func(f hub.SessionEventFrame) {
		mu.Lock()
		frames = append(frames, f)
		mu.Unlock()
		if f.Kind == "permission_request" {
			var p struct {
				RequestID string `json:"request_id"`
			}
			if json.Unmarshal(f.Payload, &p) == nil && p.RequestID != "" {
				go func() {
					_ = runner.RespondPermission(hub.PermissionRespondParams{
						SessionID: f.SessionID,
						RequestID: p.RequestID,
						Approved:  true,
						Decision:  "allow_once",
					})
				}()
			}
		}
	})

	ar := &activeRun{cancel: cancel, permWaits: make(map[string]chan permissionDecision)}
	runner.mu.Lock()
	runner.runs["vp-claude-1"] = ar
	runner.mu.Unlock()

	ds := newDriverSession(runner, ar, hub.StartSessionParams{
		SessionID: "vp-claude-1",
		Provider:  "claude",
		Prompt:    "List directory",
	}, "claude", "/tmp", nil, "")
	defer ds.close()

	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()

	go func() {
		defer serverW.Close()
		sc := bufio.NewScanner(serverR)
		writeMsg := func(v any) {
			b, _ := json.Marshal(v)
			_, _ = serverW.Write(append(b, '\n'))
		}
		// Read initial user message
		if !sc.Scan() {
			return
		}
		writeMsg(map[string]any{"type": "system", "subtype": "init", "session_id": "claude-sess-77"})
		writeMsg(map[string]any{
			"type": "stream_event",
			"event": map[string]any{
				"type":  "content_block_delta",
				"delta": map[string]any{"type": "thinking_delta", "thinking": "Inspecting"},
			},
		})
		writeMsg(map[string]any{
			"type": "assistant",
			"message": map[string]any{
				"content": []map[string]any{
					{"type": "tool_use", "id": "tu-1", "name": "Bash", "input": map[string]any{"command": "ls -la"}},
				},
			},
		})
		// Emit control_request for tool permission
		writeMsg(map[string]any{
			"type":       "control_request",
			"request_id": "creq-1",
			"request": map[string]any{
				"subtype":   "can_use_tool",
				"tool_name": "Bash",
				"input":     map[string]any{"command": "ls -la"},
			},
		})
		// Read control_response from client
		if sc.Scan() {
			var resp struct {
				Type     string `json:"type"`
				Response struct {
					RequestID string `json:"request_id"`
					Response  struct {
						Behavior string `json:"behavior"`
					} `json:"response"`
				} `json:"response"`
			}
			_ = json.Unmarshal(sc.Bytes(), &resp)
			ctrlRespCh <- resp.Response.Response.Behavior
		}
		writeMsg(map[string]any{
			"type": "user",
			"message": map[string]any{
				"content": []map[string]any{
					{"type": "tool_result", "tool_use_id": "tu-1", "content": "file1.go"},
				},
			},
		})
		writeMsg(map[string]any{
			"type": "stream_event",
			"event": map[string]any{
				"type":  "content_block_delta",
				"delta": map[string]any{"type": "text_delta", "text": "Found file1.go"},
			},
		})
		writeMsg(map[string]any{
			"type":       "result",
			"session_id": "claude-sess-77",
			"is_error":   false,
			"result":     "Found file1.go",
		})
	}()

	if err := runClaudeStreamOnIO(ctx, ds, clientR, clientW, func() { _ = clientW.Close() }); err != nil {
		t.Fatalf("runClaudeStreamOnIO failed: %v", err)
	}
	ds.close()

	behavior := <-ctrlRespCh
	if behavior != "allow" {
		t.Fatalf("expected claude control_response behavior 'allow', got %q", behavior)
	}

	mu.Lock()
	defer mu.Unlock()
	var sawExtID, sawToolCall, sawToolResult bool
	var text strings.Builder
	for _, f := range frames {
		if f.ExternalSessionID == "claude-sess-77" {
			sawExtID = true
		}
		if f.Kind == "tool_call" {
			sawToolCall = true
		}
		if f.Kind == "tool_result" {
			sawToolResult = true
		}
		if f.Kind == "assistant_message" {
			var p struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(f.Payload, &p)
			text.WriteString(p.Text)
		}
	}
	if !sawExtID {
		t.Fatal("expected external_session_id claude-sess-77")
	}
	if !sawToolCall || !sawToolResult {
		t.Fatalf("expected tool_call (%v) and tool_result (%v)", sawToolCall, sawToolResult)
	}
	if text.String() != "Found file1.go" {
		t.Fatalf("expected 'Found file1.go', got %q", text.String())
	}
}

func TestConcurrentPermissionRequestsKeepWaitingStatus(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var (
		mu             sync.Mutex
		permReqIDs     []string
		permRespStatus []string
		bothRequested  = make(chan struct{})
		firstResponded = make(chan struct{})
		closedBoth     bool
	)

	runner := NewSessionRunner(func(f hub.SessionEventFrame) {
		mu.Lock()
		defer mu.Unlock()
		switch f.Kind {
		case "permission_request":
			var p struct {
				RequestID string `json:"request_id"`
			}
			if json.Unmarshal(f.Payload, &p) == nil && p.RequestID != "" {
				permReqIDs = append(permReqIDs, p.RequestID)
				if len(permReqIDs) == 2 && !closedBoth {
					closedBoth = true
					close(bothRequested)
				}
			}
		case "permission_response":
			permRespStatus = append(permRespStatus, f.Status)
			if len(permRespStatus) == 1 {
				close(firstResponded)
			}
		}
	})

	ar := &activeRun{cancel: cancel, permWaits: make(map[string]chan permissionDecision)}
	runner.mu.Lock()
	runner.runs["vp-concurrent-perm"] = ar
	runner.mu.Unlock()

	ds := newDriverSession(runner, ar, hub.StartSessionParams{
		SessionID: "vp-concurrent-perm",
		Provider:  "claude",
		Prompt:    "run two tools",
	}, "claude", "/tmp", nil, "")
	defer ds.close()

	var wg sync.WaitGroup
	wg.Add(2)
	for i := 0; i < 2; i++ {
		go func(idx int) {
			defer wg.Done()
			dec, err := ds.requestPermission(ctx, permissionPrompt{
				Tool:  "Bash",
				Title: "Approve command",
			})
			if err != nil || !dec.Approved {
				t.Errorf("request %d failed: dec=%+v err=%v", idx, dec, err)
			}
		}(i)
	}

	<-bothRequested

	mu.Lock()
	req1, req2 := permReqIDs[0], permReqIDs[1]
	mu.Unlock()

	// Answer first request while second is still pending: status MUST stay waiting_permission.
	if err := runner.RespondPermission(hub.PermissionRespondParams{
		SessionID: "vp-concurrent-perm",
		RequestID: req1,
		Approved:  true,
		Decision:  "allow_once",
	}); err != nil {
		t.Fatalf("respond req1: %v", err)
	}

	<-firstResponded

	// Answer second request: now no pending requests remain, so status transitions to running.
	if err := runner.RespondPermission(hub.PermissionRespondParams{
		SessionID: "vp-concurrent-perm",
		RequestID: req2,
		Approved:  true,
		Decision:  "allow_once",
	}); err != nil {
		t.Fatalf("respond req2: %v", err)
	}

	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	if len(permRespStatus) != 2 {
		t.Fatalf("expected 2 permission_response statuses, got %v", permRespStatus)
	}
	if permRespStatus[0] != "waiting_permission" {
		t.Fatalf("expected first permission_response status to stay waiting_permission, got %q", permRespStatus[0])
	}
	if permRespStatus[1] != "running" {
		t.Fatalf("expected second permission_response status to transition to running, got %q", permRespStatus[1])
	}
}

func TestAgyACPDriverElicitationQuestionFlow(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var (
		mu             sync.Mutex
		frames         []hub.SessionEventFrame
		initHasFormCap bool
		elicitRespCh   = make(chan map[string]any, 1)
	)

	var runner *SessionRunner
	runner = NewSessionRunner(func(f hub.SessionEventFrame) {
		mu.Lock()
		frames = append(frames, f)
		mu.Unlock()
		if f.Kind == "permission_request" {
			var p struct {
				RequestID   string `json:"request_id"`
				RequestKind string `json:"request_kind"`
				Questions   []struct {
					Key         string `json:"key"`
					Question    string `json:"question"`
					MultiSelect bool   `json:"multi_select"`
					AllowOther  bool   `json:"allow_other"`
					OtherKey    string `json:"other_key"`
					Options     []struct {
						Value string `json:"value"`
						Label string `json:"label"`
					} `json:"options"`
				} `json:"questions"`
			}
			if json.Unmarshal(f.Payload, &p) == nil && p.RequestID != "" && p.RequestKind == "question" {
				if len(p.Questions) != 2 {
					t.Errorf("expected 2 parsed elicitation questions, got %d", len(p.Questions))
				} else {
					if p.Questions[0].Key != "q1" || p.Questions[0].MultiSelect || len(p.Questions[0].Options) != 2 || !p.Questions[0].AllowOther || p.Questions[0].OtherKey != "q1_other" {
						t.Errorf("unexpected q1: %+v", p.Questions[0])
					}
					if p.Questions[1].Key != "q2" || !p.Questions[1].MultiSelect || len(p.Questions[1].Options) != 3 || !p.Questions[1].AllowOther || p.Questions[1].OtherKey != "q2_other" {
						t.Errorf("unexpected q2: %+v", p.Questions[1])
					}
				}
				go func() {
					_ = runner.RespondPermission(hub.PermissionRespondParams{
						SessionID: f.SessionID,
						RequestID: p.RequestID,
						Approved:  true,
						Decision:  "allow_once",
						Answers: map[string]any{
							"q1":       "2",
							"q2":       []string{"1", "3"},
							"q2_other": "mango",
						},
					})
				}()
			}
		}
	})

	ar := &activeRun{cancel: cancel, permWaits: make(map[string]chan permissionDecision)}
	runner.mu.Lock()
	runner.runs["vp-elicit-1"] = ar
	runner.mu.Unlock()

	ds := newDriverSession(runner, ar, hub.StartSessionParams{
		SessionID: "vp-elicit-1",
		Provider:  "agy",
		Prompt:    "Ask me two questions",
	}, "agy", "/tmp", nil, "")
	defer ds.close()

	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()

	go func() {
		defer serverW.Close()
		sc := bufio.NewScanner(serverR)
		writeMsg := func(v any) {
			b, _ := json.Marshal(v)
			_, _ = serverW.Write(append(b, '\n'))
		}
		for sc.Scan() {
			var msg map[string]any
			if json.Unmarshal(sc.Bytes(), &msg) != nil {
				continue
			}
			method, _ := msg["method"].(string)
			id := msg["id"]
			switch method {
			case "initialize":
				if params, ok := msg["params"].(map[string]any); ok {
					if caps, ok := params["clientCapabilities"].(map[string]any); ok {
						if elicit, ok := caps["elicitation"].(map[string]any); ok {
							if _, ok := elicit["form"].(map[string]any); ok {
								mu.Lock()
								initHasFormCap = true
								mu.Unlock()
							}
						}
					}
				}
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"id":      id,
					"result": map[string]any{
						"protocolVersion": 1,
						"authMethods":     []any{},
					},
				})
			case "session/new":
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"id":      id,
					"result": map[string]any{
						"sessionId": "agy-elicit-conv-1",
					},
				})
			case "session/prompt":
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"id":      "elicit-1",
					"method":  "elicitation/create",
					"params": map[string]any{
						"sessionId":  "agy-elicit-conv-1",
						"toolCallId": "call_1",
						"mode":       "form",
						"message":    "The agent has 2 questions.",
						"requestedSchema": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"q1": map[string]any{
									"type":  "string",
									"title": "Favorite color?",
									"oneOf": []map[string]any{
										{"const": "1", "title": "Red"},
										{"const": "2", "title": "Blue"},
									},
								},
								"q1_other": map[string]any{
									"type":        "string",
									"title":       "Other",
									"description": "Optional free-form answer to: Favorite color?",
								},
								"q2": map[string]any{
									"type":  "array",
									"title": "Favorite fruits?",
									"items": map[string]any{
										"anyOf": []map[string]any{
											{"const": "1", "title": "Apple"},
											{"const": "2", "title": "Banana"},
											{"const": "3", "title": "Cherry"},
										},
									},
								},
								"q2_other": map[string]any{
									"type":        "string",
									"title":       "Other",
									"description": "Optional free-form answer to: Favorite fruits?",
								},
							},
						},
					},
				})
				if sc.Scan() {
					var resp map[string]any
					_ = json.Unmarshal(sc.Bytes(), &resp)
					elicitRespCh <- resp
				}
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": "agy-elicit-conv-1",
						"update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"content":       map[string]any{"type": "text", "text": "Confirmed Blue and Apple/Cherry!"},
						},
					},
				})
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"id":      id,
					"result":  map[string]any{"stopReason": "end_turn"},
				})
				return
			}
		}
	}()

	if err := runAgyACPOnIO(ctx, ds, clientR, clientW, nil); err != nil {
		t.Fatalf("runAgyACPOnIO failed: %v", err)
	}
	ds.close()
	_ = clientW.Close()

	mu.Lock()
	hasCap := initHasFormCap
	mu.Unlock()
	if !hasCap {
		t.Fatal("expected initialize clientCapabilities.elicitation.form to be advertised")
	}

	select {
	case resp := <-elicitRespCh:
		result, _ := resp["result"].(map[string]any)
		if result == nil || result["action"] != "accept" {
			t.Fatalf("expected elicitation result action=accept, got %#v", resp)
		}
		content, _ := result["content"].(map[string]any)
		if content == nil || content["q1"] != "2" || content["q2_other"] != "mango" {
			t.Fatalf("unexpected elicitation content: %#v", content)
		}
		q2, _ := content["q2"].([]any)
		if len(q2) != 2 || q2[0] != "1" || q2[1] != "3" {
			t.Fatalf("expected q2=[1,3], got %#v", content["q2"])
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for elicitation/create response")
	}

	mu.Lock()
	defer mu.Unlock()
	var text strings.Builder
	for _, f := range frames {
		if f.Kind == "assistant_message" {
			var p struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(f.Payload, &p)
			text.WriteString(p.Text)
		}
	}
	if text.String() != "Confirmed Blue and Apple/Cherry!" {
		t.Fatalf("expected final assistant text, got %q", text.String())
	}
}

// @owasp OWASP-A06-05, ASVS-V02-06
func TestPermissionGateRejectsInvalidIDAndEnforcesDenial(t *testing.T) {
	// 1. mapCodexDecision must ALWAYS decline when Approved=false, even if OptionID="accept"
	if got := mapCodexDecision(permissionDecision{Approved: false, Decision: "deny", OptionID: "accept"}); got != "decline" {
		t.Fatalf("mapCodexDecision(Approved=false, OptionID=accept) = %q, want decline", got)
	}
	if got := mapCodexDecision(permissionDecision{Approved: false, OptionID: "acceptForSession"}); got != "decline" {
		t.Fatalf("mapCodexDecision(Approved=false, OptionID=acceptForSession) = %q, want decline", got)
	}

	// 2. RespondPermission rejects non-existent session and invalid/forged RequestID
	runner := NewSessionRunner(func(hub.SessionEventFrame) {})
	if err := runner.RespondPermission(hub.PermissionRespondParams{SessionID: "no-such-session", RequestID: "req-1", Approved: true}); err == nil {
		t.Fatal("expected RespondPermission for unknown session to fail")
	}

	// Register an active waiting permission and verify wrong request ID fails while denial unblocks with Approved=false
	waitCh := make(chan permissionDecision, 1)
	ar := &activeRun{
		permWaits: map[string]chan permissionDecision{"req-valid": waitCh},
	}
	runner.mu.Lock()
	runner.runs["sess-gate"] = ar
	runner.mu.Unlock()

	if err := runner.RespondPermission(hub.PermissionRespondParams{SessionID: "sess-gate", RequestID: "req-forged", Approved: true}); err == nil {
		t.Fatal("expected RespondPermission with forged RequestID to fail")
	}
	if err := runner.RespondPermission(hub.PermissionRespondParams{SessionID: "sess-gate", RequestID: "req-valid", Approved: false, Decision: "deny"}); err != nil {
		t.Fatalf("expected valid denial response to succeed, got %v", err)
	}
	dec := <-waitCh
	if dec.Approved {
		t.Fatal("expected denial decision to have Approved=false")
	}
	// Replay of already-consumed RequestID must fail
	if err := runner.RespondPermission(hub.PermissionRespondParams{SessionID: "sess-gate", RequestID: "req-valid", Approved: true}); err == nil {
		t.Fatal("expected duplicate/replayed RequestID to fail")
	}
}

// @owasp OWASP-A06-05, ASVS-V02-06
func TestAgyACPDriverElicitationDecline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	elicitRespCh := make(chan map[string]any, 1)
	var runner *SessionRunner
	runner = NewSessionRunner(func(f hub.SessionEventFrame) {
		if f.Kind == "permission_request" {
			var p struct {
				RequestID string `json:"request_id"`
			}
			if json.Unmarshal(f.Payload, &p) == nil && p.RequestID != "" {
				go func() {
					_ = runner.RespondPermission(hub.PermissionRespondParams{
						SessionID: f.SessionID,
						RequestID: p.RequestID,
						Approved:  false,
						Decision:  "deny",
					})
				}()
			}
		}
	})

	ar := &activeRun{cancel: cancel, permWaits: make(map[string]chan permissionDecision)}
	runner.mu.Lock()
	runner.runs["vp-elicit-deny"] = ar
	runner.mu.Unlock()

	ds := newDriverSession(runner, ar, hub.StartSessionParams{
		SessionID: "vp-elicit-deny",
		Provider:  "agy",
		Prompt:    "Ask me",
	}, "agy", "/tmp", nil, "")
	defer ds.close()

	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()

	go func() {
		defer serverW.Close()
		sc := bufio.NewScanner(serverR)
		writeMsg := func(v any) {
			b, _ := json.Marshal(v)
			_, _ = serverW.Write(append(b, '\n'))
		}
		for sc.Scan() {
			var msg map[string]any
			if json.Unmarshal(sc.Bytes(), &msg) != nil {
				continue
			}
			id := msg["id"]
			switch msg["method"] {
			case "initialize":
				writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"protocolVersion": 1}})
			case "session/new":
				writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"sessionId": "agy-elicit-conv-2"}})
			case "session/prompt":
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"id":      "elicit-deny-1",
					"method":  "elicitation/create",
					"params": map[string]any{
						"sessionId": "agy-elicit-conv-2",
						"mode":      "form",
						"message":   "The agent has a question.",
						"requestedSchema": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"q1": map[string]any{
									"type":  "string",
									"title": "Proceed?",
									"oneOf": []map[string]any{{"const": "1", "title": "Yes"}},
								},
							},
						},
					},
				})
				if sc.Scan() {
					var resp map[string]any
					_ = json.Unmarshal(sc.Bytes(), &resp)
					elicitRespCh <- resp
				}
				writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"stopReason": "end_turn"}})
				return
			}
		}
	}()

	if err := runAgyACPOnIO(ctx, ds, clientR, clientW, nil); err != nil {
		t.Fatalf("runAgyACPOnIO failed: %v", err)
	}
	_ = clientW.Close()

	resp := <-elicitRespCh
	result, _ := resp["result"].(map[string]any)
	if result == nil || result["action"] != "decline" {
		t.Fatalf("expected elicitation decline result, got %#v", resp)
	}
}

func TestAgyStreamJSONParserV2EventFormat(t *testing.T) {
	var frames []hub.SessionEventFrame
	runner := NewSessionRunner(func(f hub.SessionEventFrame) {
		frames = append(frames, f)
	})
	ar := &activeRun{permWaits: make(map[string]chan permissionDecision)}
	ds := newDriverSession(runner, ar, hub.StartSessionParams{SessionID: "vp-stream-v2", Provider: "agy"}, "agy", "/tmp", nil, "")

	ndjson := strings.Join([]string{
		`{"event":"init","conversation_id":"b7433481-c042-40bf-be52-6df698b72989","init":{"cwd":"/tmp"}}`,
		`{"event":"step_update","step_update":{"conversation_id":"b7433481-c042-40bf-be52-6df698b72989","step_index":0,"state":"DONE","step_type":"user_input"}}`,
		`{"event":"step_update","step_update":{"conversation_id":"b7433481-c042-40bf-be52-6df698b72989","step_index":2,"state":"ACTIVE","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"echo hi"}}}}`,
		`{"event":"step_update","step_update":{"conversation_id":"b7433481-c042-40bf-be52-6df698b72989","step_index":2,"state":"DONE","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"echo hi"},"output":"hi\n"}}}`,
		`{"event":"step_update","step_update":{"conversation_id":"b7433481-c042-40bf-be52-6df698b72989","step_index":3,"state":"ACTIVE","step_type":"agent_response","text_delta":"DONE"}}`,
		`{"event":"step_update","step_update":{"conversation_id":"b7433481-c042-40bf-be52-6df698b72989","step_index":3,"state":"DONE","step_type":"agent_response","text_delta":"!\n"}}`,
		`{"event":"result","result":{"conversation_id":"b7433481-c042-40bf-be52-6df698b72989","status":"SUCCESS","response":"DONE!\n"}}`,
	}, "\n")

	parseAgyStreamJSONReader(ds, strings.NewReader(ndjson))
	ds.close()

	var (
		extID         string
		sawToolCall   bool
		sawToolResult bool
		text          strings.Builder
	)
	for _, f := range frames {
		if f.ExternalSessionID != "" {
			extID = f.ExternalSessionID
		}
		if f.Kind == "tool_call" {
			sawToolCall = true
		}
		if f.Kind == "tool_result" {
			sawToolResult = true
		}
		if f.Kind == "assistant_message" {
			var p struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(f.Payload, &p)
			text.WriteString(p.Text)
		}
	}
	if extID != "b7433481-c042-40bf-be52-6df698b72989" {
		t.Fatalf("expected external_session_id from v2 init event, got %q", extID)
	}
	if !sawToolCall || !sawToolResult {
		t.Fatalf("expected tool_call (%v) and tool_result (%v)", sawToolCall, sawToolResult)
	}
	if text.String() != "DONE!\n" {
		t.Fatalf("expected streamed response 'DONE!\\n', got %q", text.String())
	}
}

func TestDriverSessionEmitDeltaKindSwitchLargeChunk(t *testing.T) {
	var (
		mu     sync.Mutex
		frames []hub.SessionEventFrame
	)
	runner := NewSessionRunner(func(f hub.SessionEventFrame) {
		mu.Lock()
		frames = append(frames, f)
		mu.Unlock()
	})
	ar := &activeRun{permWaits: make(map[string]chan permissionDecision)}
	ds := newDriverSession(runner, ar, hub.StartSessionParams{SessionID: "vp-delta-switch", Provider: "agy"}, "agy", "/tmp", nil, "")

	ds.emitThinkingDelta("thinking step")
	largeReply := strings.Repeat("x", 600)
	ds.emitTextDelta(largeReply)

	// Without calling ds.close(), both the switched thinking buffer AND the >=512 byte reply must already be emitted.
	mu.Lock()
	defer mu.Unlock()
	var sawThinking, sawAssistant bool
	for _, f := range frames {
		if f.Kind == "thinking" {
			sawThinking = true
		}
		if f.Kind == "assistant_message" {
			var p struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(f.Payload, &p)
			if p.Text == largeReply {
				sawAssistant = true
			}
		}
	}
	if !sawThinking || !sawAssistant {
		t.Fatalf("expected immediate flush of both thinking (%v) and large assistant chunk (%v), got %d frames", sawThinking, sawAssistant, len(frames))
	}
}

func TestCodexDriverSlashCommandsAndSkillInput(t *testing.T) {
	t.Run("slash_compact_calls_thread_compact_start", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		var (
			mu            sync.Mutex
			calledMethods []string
			frames        []hub.SessionEventFrame
		)
		runner := NewSessionRunner(func(f hub.SessionEventFrame) {
			mu.Lock()
			frames = append(frames, f)
			mu.Unlock()
		})
		ar := &activeRun{cancel: cancel, permWaits: make(map[string]chan permissionDecision)}
		ds := newDriverSession(runner, ar, hub.StartSessionParams{
			SessionID:         "vp-codex-compact",
			Provider:          "codex",
			ExternalSessionID: "thread-existing-1",
			Prompt:            "/compact",
		}, "codex", "/tmp", nil, "")
		defer ds.close()

		clientR, serverW := io.Pipe()
		serverR, clientW := io.Pipe()

		go func() {
			defer serverW.Close()
			sc := bufio.NewScanner(serverR)
			writeMsg := func(v any) {
				b, _ := json.Marshal(v)
				_, _ = serverW.Write(append(b, '\n'))
			}
			for sc.Scan() {
				var msg map[string]any
				if json.Unmarshal(sc.Bytes(), &msg) != nil {
					continue
				}
				method, _ := msg["method"].(string)
				id := msg["id"]
				mu.Lock()
				calledMethods = append(calledMethods, method)
				mu.Unlock()
				switch method {
				case "initialize":
					writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
				case "thread/resume":
					writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"thread": map[string]any{"id": "thread-existing-1"}}})
				case "thread/compact/start":
					writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
					writeMsg(map[string]any{
						"jsonrpc": "2.0",
						"method":  "turn/completed",
						"params":  map[string]any{"turn": map[string]any{"status": "completed"}},
					})
					return
				case "turn/start":
					writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -1, "message": "should not call turn/start for /compact"}})
					return
				}
			}
		}()

		if err := runCodexAppServerOnIO(ctx, ds, clientR, clientW); err != nil {
			t.Fatalf("runCodexAppServerOnIO(/compact) failed: %v", err)
		}
		_ = clientW.Close()

		mu.Lock()
		defer mu.Unlock()
		foundCompact := false
		for _, m := range calledMethods {
			if m == "thread/compact/start" {
				foundCompact = true
			}
			if m == "turn/start" {
				t.Fatalf("expected /compact to call thread/compact/start, not turn/start: %v", calledMethods)
			}
		}
		if !foundCompact {
			t.Fatalf("expected thread/compact/start to be called, got %v", calledMethods)
		}
	})

	t.Run("slash_review_calls_review_start", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		var (
			mu           sync.Mutex
			reviewParams map[string]any
		)
		runner := NewSessionRunner(func(f hub.SessionEventFrame) {})
		ar := &activeRun{cancel: cancel, permWaits: make(map[string]chan permissionDecision)}
		ds := newDriverSession(runner, ar, hub.StartSessionParams{
			SessionID: "vp-codex-review",
			Provider:  "codex",
			Prompt:    "/review base main",
		}, "codex", "/tmp", nil, "")
		defer ds.close()

		clientR, serverW := io.Pipe()
		serverR, clientW := io.Pipe()

		go func() {
			defer serverW.Close()
			sc := bufio.NewScanner(serverR)
			writeMsg := func(v any) {
				b, _ := json.Marshal(v)
				_, _ = serverW.Write(append(b, '\n'))
			}
			for sc.Scan() {
				var msg map[string]any
				if json.Unmarshal(sc.Bytes(), &msg) != nil {
					continue
				}
				method, _ := msg["method"].(string)
				id := msg["id"]
				switch method {
				case "initialize":
					writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
				case "thread/start":
					writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"thread": map[string]any{"id": "thread-rev-1"}}})
				case "review/start":
					mu.Lock()
					reviewParams, _ = msg["params"].(map[string]any)
					mu.Unlock()
					writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"reviewThreadId": "thread-rev-1", "turn": map[string]any{"id": "turn-rev-1"}}})
					writeMsg(map[string]any{
						"jsonrpc": "2.0",
						"method":  "item/agentMessage/delta",
						"params":  map[string]any{"itemId": "m1", "delta": "No issues found."},
					})
					writeMsg(map[string]any{
						"jsonrpc": "2.0",
						"method":  "turn/completed",
						"params":  map[string]any{"turn": map[string]any{"status": "completed"}},
					})
					return
				case "turn/start":
					writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -1, "message": "should not call turn/start for /review"}})
					return
				}
			}
		}()

		if err := runCodexAppServerOnIO(ctx, ds, clientR, clientW); err != nil {
			t.Fatalf("runCodexAppServerOnIO(/review base main) failed: %v", err)
		}
		_ = clientW.Close()

		mu.Lock()
		defer mu.Unlock()
		if reviewParams == nil {
			t.Fatal("expected review/start to be called")
		}
		target, _ := reviewParams["target"].(map[string]any)
		if target["type"] != "baseBranch" || target["branch"] != "main" {
			t.Fatalf("unexpected review target: %+v", target)
		}
	})

	t.Run("dollar_skill_resolves_into_skill_user_input", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		var (
			mu         sync.Mutex
			turnInputs []any
		)
		runner := NewSessionRunner(func(f hub.SessionEventFrame) {})
		ar := &activeRun{cancel: cancel, permWaits: make(map[string]chan permissionDecision)}
		ds := newDriverSession(runner, ar, hub.StartSessionParams{
			SessionID: "vp-codex-skill",
			Provider:  "codex",
			Prompt:    "$owasp-security-coverage audit internal/api/router.go",
		}, "codex", "/tmp", nil, "")
		defer ds.close()

		clientR, serverW := io.Pipe()
		serverR, clientW := io.Pipe()

		go func() {
			defer serverW.Close()
			sc := bufio.NewScanner(serverR)
			writeMsg := func(v any) {
				b, _ := json.Marshal(v)
				_, _ = serverW.Write(append(b, '\n'))
			}
			for sc.Scan() {
				var msg map[string]any
				if json.Unmarshal(sc.Bytes(), &msg) != nil {
					continue
				}
				method, _ := msg["method"].(string)
				id := msg["id"]
				switch method {
				case "initialize":
					writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
				case "thread/start":
					writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"thread": map[string]any{"id": "thread-sk-1"}}})
				case "skills/list":
					writeMsg(map[string]any{
						"jsonrpc": "2.0",
						"id":      id,
						"result": map[string]any{
							"data": []map[string]any{
								{
									"cwd": "/tmp",
									"skills": []map[string]any{
										{
											"name":    "owasp-security-coverage",
											"path":    "/tmp/.agents/skills/owasp-security-coverage/SKILL.md",
											"enabled": true,
										},
									},
								},
							},
						},
					})
				case "turn/start":
					params, _ := msg["params"].(map[string]any)
					mu.Lock()
					turnInputs, _ = params["input"].([]any)
					mu.Unlock()
					writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"turn": map[string]any{"id": "turn-sk-1"}}})
					writeMsg(map[string]any{
						"jsonrpc": "2.0",
						"method":  "turn/completed",
						"params":  map[string]any{"turn": map[string]any{"status": "completed"}},
					})
					return
				}
			}
		}()

		if err := runCodexAppServerOnIO(ctx, ds, clientR, clientW); err != nil {
			t.Fatalf("runCodexAppServerOnIO($skill) failed: %v", err)
		}
		_ = clientW.Close()

		mu.Lock()
		defer mu.Unlock()
		foundSkill := false
		for _, raw := range turnInputs {
			m, _ := raw.(map[string]any)
			if m["type"] == "skill" && m["name"] == "owasp-security-coverage" && m["path"] == "/tmp/.agents/skills/owasp-security-coverage/SKILL.md" {
				foundSkill = true
			}
		}
		if !foundSkill {
			t.Fatalf("expected structured skill input in turn/start, got %+v", turnInputs)
		}
	})
}

func TestClaudeDriverSlashCommandResultFallback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var (
		mu     sync.Mutex
		frames []hub.SessionEventFrame
	)
	runner := NewSessionRunner(func(f hub.SessionEventFrame) {
		mu.Lock()
		frames = append(frames, f)
		mu.Unlock()
	})
	ar := &activeRun{cancel: cancel, permWaits: make(map[string]chan permissionDecision)}
	ds := newDriverSession(runner, ar, hub.StartSessionParams{
		SessionID: "vp-claude-slash",
		Provider:  "claude",
		Prompt:    "/compact",
	}, "claude", "/tmp", nil, "")
	defer ds.close()

	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()

	go func() {
		defer serverW.Close()
		sc := bufio.NewScanner(serverR)
		if sc.Scan() {
			lines := []string{
				`{"type":"system","subtype":"init","session_id":"claude-s1"}`,
				`{"type":"result","subtype":"success","is_error":false,"result":"Compacted conversation history.","session_id":"claude-s1"}`,
			}
			for _, ln := range lines {
				_, _ = serverW.Write([]byte(ln + "\n"))
			}
		}
	}()

	if err := runClaudeStreamOnIO(ctx, ds, clientR, clientW, func() { _ = clientW.Close() }); err != nil {
		t.Fatalf("runClaudeStreamOnIO(/compact) failed: %v", err)
	}
	ds.flushDeltas()

	mu.Lock()
	defer mu.Unlock()
	found := false
	for _, f := range frames {
		if f.Kind == "assistant_message" {
			var p struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(f.Payload, &p)
			if strings.Contains(p.Text, "Compacted conversation history.") {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("expected assistant_message from result fallback when no assistant block was emitted, got %d frames", len(frames))
	}
}

func TestCopilotACPDriverSessionResumeAndPermissionApproval(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Turn 1: session/new -> emits external_session_id, sets model & effort, handles interactive permission approval!
	var (
		mu1         sync.Mutex
		frames1     []hub.SessionEventFrame
		permRespCh  = make(chan map[string]any, 1)
		configCalls []string
	)
	var runner1 *SessionRunner
	runner1 = NewSessionRunner(func(f hub.SessionEventFrame) {
		mu1.Lock()
		frames1 = append(frames1, f)
		mu1.Unlock()
		if f.Kind == "permission_request" {
			var p struct {
				RequestID string `json:"request_id"`
			}
			if json.Unmarshal(f.Payload, &p) == nil && p.RequestID != "" {
				go func() {
					_ = runner1.RespondPermission(hub.PermissionRespondParams{
						SessionID: "vp-copilot-1",
						RequestID: p.RequestID,
						Approved:  true,
						Decision:  "allow_once",
					})
				}()
			}
		}
	})
	ar1 := &activeRun{cancel: cancel, permWaits: make(map[string]chan permissionDecision)}
	runner1.runs["vp-copilot-1"] = ar1
	ds1 := newDriverSession(runner1, ar1, hub.StartSessionParams{
		SessionID:       "vp-copilot-1",
		Provider:        "copilot",
		Model:           "gpt-5.4",
		ReasoningEffort: "high",
		PermissionMode:  "default",
		Prompt:          "Run go test",
	}, "copilot", "/tmp/repo", nil, "")
	defer ds1.close()

	cR1, sW1 := io.Pipe()
	sR1, cW1 := io.Pipe()
	go func() {
		defer sW1.Close()
		sc := bufio.NewScanner(sR1)
		writeMsg := func(v any) {
			b, _ := json.Marshal(v)
			_, _ = sW1.Write(append(b, '\n'))
		}
		for sc.Scan() {
			var msg map[string]any
			if json.Unmarshal(sc.Bytes(), &msg) != nil {
				continue
			}
			id := msg["id"]
			switch msg["method"] {
			case "initialize":
				writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"protocolVersion": 1}})
			case "session/new":
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"id":      id,
					"result": map[string]any{
						"sessionId": "cop-uuid-1234",
						"configOptions": []map[string]any{
							{"id": "model", "category": "model", "type": "select", "currentValue": "claude-sonnet-4.5"},
							{"id": "reasoning_effort", "category": "thought_level", "type": "select", "currentValue": "medium"},
						},
					},
				})
			case "session/set_config_option":
				if p, ok := msg["params"].(map[string]any); ok {
					configCalls = append(configCalls, fmt.Sprintf("%v=%v", p["configId"], p["value"]))
				}
				writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
			case "session/prompt":
				// Ask permission interactively for shell command
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"id":      "perm-cop-1",
					"method":  "session/request_permission",
					"params": map[string]any{
						"sessionId": "cop-uuid-1234",
						"toolCall": map[string]any{
							"toolCallId": "tc-1",
							"title":      "bash",
							"kind":       "execute",
							"rawInput":   map[string]any{"command": "go test ./..."},
						},
						"options": []map[string]any{
							{"optionId": "allow-once", "name": "Allow once", "kind": "allow_once"},
							{"optionId": "reject-once", "name": "Deny", "kind": "reject_once"},
						},
					},
				})
				if sc.Scan() {
					var resp map[string]any
					_ = json.Unmarshal(sc.Bytes(), &resp)
					permRespCh <- resp
				}
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": "cop-uuid-1234",
						"update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"content":       map[string]any{"type": "text", "text": "All tests passed!"},
						},
					},
				})
				writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"stopReason": "end_turn"}})
				return
			}
		}
	}()

	if err := runCopilotACPOnIO(ctx, ds1, cR1, cW1); err != nil {
		t.Fatalf("runCopilotACPOnIO turn 1 failed: %v", err)
	}
	_ = cW1.Close()
	ds1.flushDeltas()

	permResp := <-permRespCh
	resMap, _ := permResp["result"].(map[string]any)
	outcome, _ := resMap["outcome"].(map[string]any)
	if outcome == nil || outcome["optionId"] != "allow-once" {
		t.Fatalf("expected interactive permission approval optionId=allow-once, got %#v", permResp)
	}
	mu1.Lock()
	var gotExtID, gotText string
	for _, f := range frames1 {
		if f.ExternalSessionID != "" {
			gotExtID = f.ExternalSessionID
		}
		if f.Kind == "assistant_message" {
			var p struct{ Text string }
			_ = json.Unmarshal(f.Payload, &p)
			gotText += p.Text
		}
	}
	mu1.Unlock()
	if gotExtID != "cop-uuid-1234" {
		t.Fatalf("expected external_session_id cop-uuid-1234, got %q", gotExtID)
	}
	if gotText != "All tests passed!" {
		t.Fatalf("expected assistant reply, got %q", gotText)
	}
	if !strings.Contains(strings.Join(configCalls, ","), "model=gpt-5.4") || !strings.Contains(strings.Join(configCalls, ","), "reasoning_effort=high") {
		t.Fatalf("expected model & reasoning_effort config calls, got %v", configCalls)
	}

	// Turn 2: must resume existing session via session/load (NOT session/new!) and suppress replayed messages!
	var (
		mu2        sync.Mutex
		frames2    []hub.SessionEventFrame
		calledNew  bool
		calledLoad bool
	)
	runner2 := NewSessionRunner(func(f hub.SessionEventFrame) {
		mu2.Lock()
		frames2 = append(frames2, f)
		mu2.Unlock()
	})
	ar2 := &activeRun{cancel: cancel, permWaits: make(map[string]chan permissionDecision)}
	ds2 := newDriverSession(runner2, ar2, hub.StartSessionParams{
		SessionID:         "vp-copilot-1",
		Provider:          "copilot",
		ExternalSessionID: "cop-uuid-1234",
		Prompt:            "Now summarize what passed",
	}, "copilot", "/tmp/repo", nil, "")
	defer ds2.close()

	cR2, sW2 := io.Pipe()
	sR2, cW2 := io.Pipe()
	go func() {
		defer sW2.Close()
		sc := bufio.NewScanner(sR2)
		writeMsg := func(v any) {
			b, _ := json.Marshal(v)
			_, _ = sW2.Write(append(b, '\n'))
		}
		for sc.Scan() {
			var msg map[string]any
			if json.Unmarshal(sc.Bytes(), &msg) != nil {
				continue
			}
			id := msg["id"]
			switch msg["method"] {
			case "initialize":
				writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"protocolVersion": 1}})
			case "session/resume":
				// Simulate Copilot CLI only supporting session/load
				writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32601, "message": "method not found"}})
			case "session/load":
				calledLoad = true
				// Replay old message before responding to session/load — must be suppressed!
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": "cop-uuid-1234",
						"update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"content":       map[string]any{"type": "text", "text": "REPLAYED OLD MESSAGE"},
						},
					},
				})
				writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"sessionId": "cop-uuid-1234"}})
			case "session/new":
				calledNew = true
				writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"sessionId": "should-not-create-new"}})
			case "session/prompt":
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": "cop-uuid-1234",
						"update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"content":       map[string]any{"type": "text", "text": "Turn 2 summary."},
						},
					},
				})
				writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"stopReason": "end_turn"}})
				return
			}
		}
	}()

	if err := runCopilotACPOnIO(ctx, ds2, cR2, cW2); err != nil {
		t.Fatalf("runCopilotACPOnIO turn 2 failed: %v", err)
	}
	_ = cW2.Close()
	ds2.flushDeltas()

	if !calledLoad || calledNew {
		t.Fatalf("expected turn 2 to use session/load without session/new, got load=%v new=%v", calledLoad, calledNew)
	}
	mu2.Lock()
	var turn2Text string
	for _, f := range frames2 {
		if f.Kind == "assistant_message" {
			var p struct{ Text string }
			_ = json.Unmarshal(f.Payload, &p)
			turn2Text += p.Text
		}
	}
	mu2.Unlock()
	if strings.Contains(turn2Text, "REPLAYED OLD MESSAGE") {
		t.Fatalf("expected replayed history during session/load to be suppressed, got %q", turn2Text)
	}
	if turn2Text != "Turn 2 summary." {
		t.Fatalf("expected only turn 2 summary, got %q", turn2Text)
	}

	// Warm multi-turn reuse on the same copilotACPHandle: 2 prompts share 1 session/new!
	var (
		warmMu        sync.Mutex
		warmNewCount  int
		warmPromptIDs []string
		warmReplies   []string
	)
	runnerWarm := NewSessionRunner(func(f hub.SessionEventFrame) {
		if f.Kind == "assistant_message" {
			var p struct{ Text string }
			if json.Unmarshal(f.Payload, &p) == nil && p.Text != "" {
				warmMu.Lock()
				warmReplies = append(warmReplies, p.Text)
				warmMu.Unlock()
			}
		}
	})
	wCR, wSW := io.Pipe()
	wSR, wCW := io.Pipe()
	go func() {
		defer wSW.Close()
		sc := bufio.NewScanner(wSR)
		writeMsg := func(v any) {
			b, _ := json.Marshal(v)
			_, _ = wSW.Write(append(b, '\n'))
		}
		turn := 0
		for sc.Scan() {
			var msg map[string]any
			if json.Unmarshal(sc.Bytes(), &msg) != nil {
				continue
			}
			id := msg["id"]
			switch msg["method"] {
			case "initialize":
				writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"protocolVersion": 1}})
			case "session/new":
				warmMu.Lock()
				warmNewCount++
				warmMu.Unlock()
				writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"sessionId": "cop-warm-1"}})
			case "session/prompt":
				turn++
				if p, ok := msg["params"].(map[string]any); ok {
					sid, _ := p["sessionId"].(string)
					warmMu.Lock()
					warmPromptIDs = append(warmPromptIDs, sid)
					warmMu.Unlock()
				}
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": "cop-warm-1",
						"update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"content":       map[string]any{"type": "text", "text": fmt.Sprintf("reply-%d", turn)},
						},
					},
				})
				writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"stopReason": "end_turn"}})
				if turn >= 2 {
					return
				}
			}
		}
	}()

	handle := newCopilotACPHandle(nil, nopWriteCloser{wCW}, wCR, "/tmp/repo", "default", "")
	arW := &activeRun{cancel: cancel, permWaits: make(map[string]chan permissionDecision)}
	dsW1 := newDriverSession(runnerWarm, arW, hub.StartSessionParams{SessionID: "vp-warm", Provider: "copilot", Prompt: "turn 1"}, "copilot", "/tmp/repo", nil, "")
	if err := runCopilotACPTurnOnHandle(ctx, dsW1, handle, true); err != nil {
		t.Fatalf("warm turn 1 failed: %v", err)
	}
	dsW1.close()

	dsW2 := newDriverSession(runnerWarm, arW, hub.StartSessionParams{SessionID: "vp-warm", Provider: "copilot", ExternalSessionID: "cop-warm-1", Prompt: "turn 2"}, "copilot", "/tmp/repo", nil, "")
	if err := runCopilotACPTurnOnHandle(ctx, dsW2, handle, false); err != nil {
		t.Fatalf("warm turn 2 failed: %v", err)
	}
	dsW2.close()
	handle.close()
	_ = wCW.Close()

	warmMu.Lock()
	defer warmMu.Unlock()
	if warmNewCount != 1 {
		t.Fatalf("expected exactly 1 session/new across 2 turns, got %d", warmNewCount)
	}
	if len(warmPromptIDs) != 2 || warmPromptIDs[0] != "cop-warm-1" || warmPromptIDs[1] != "cop-warm-1" {
		t.Fatalf("expected both turns to reuse cop-warm-1, got %v", warmPromptIDs)
	}
	if strings.Join(warmReplies, ",") != "reply-1,reply-2" {
		t.Fatalf("unexpected warm replies: %v", warmReplies)
	}
}

func TestCopilotHeadlessJSONLParserAndResumeFlag(t *testing.T) {
	bin, args, _ := buildProviderCommand("copilot", "gpt-5.4", "", "follow up", "cop-uuid-9999", "bypass")
	if bin != "copilot" {
		t.Fatalf("expected copilot bin, got %q", bin)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--resume cop-uuid-9999") {
		t.Fatalf("expected --resume cop-uuid-9999 in copilot command args, got %v", args)
	}

	var frames []hub.SessionEventFrame
	runner := NewSessionRunner(func(f hub.SessionEventFrame) {
		frames = append(frames, f)
	})
	ar := &activeRun{permWaits: make(map[string]chan permissionDecision)}
	ds := newDriverSession(runner, ar, hub.StartSessionParams{SessionID: "vp-cop-jsonl", Provider: "copilot"}, "copilot", "/tmp", nil, "")

	ndjson := strings.Join([]string{
		`{"type":"session.start","data":{"sessionId":"cop-jsonl-777"}}`,
		`{"type":"assistant.message_delta","data":{"deltaContent":"Hello "}}`,
		`{"type":"assistant.message_delta","data":{"deltaContent":"world!"}}`,
		`{"type":"result","sessionId":"cop-jsonl-777","exitCode":0}`,
	}, "\n")
	parseCopilotJSONLReader(ds, strings.NewReader(ndjson))
	ds.close()

	var extID, text string
	for _, f := range frames {
		if f.ExternalSessionID != "" {
			extID = f.ExternalSessionID
		}
		if f.Kind == "assistant_message" {
			var p struct{ Text string }
			_ = json.Unmarshal(f.Payload, &p)
			text += p.Text
		}
	}
	if extID != "cop-jsonl-777" {
		t.Fatalf("expected external_session_id cop-jsonl-777, got %q", extID)
	}
	if text != "Hello world!" {
		t.Fatalf("expected streamed copilot jsonl text, got %q", text)
	}
}

func TestClaudeDriverAskUserQuestionInteractive(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var (
		runner     *SessionRunner
		gotReqKind string
		gotQCount  int
		respCh     = make(chan map[string]any, 1)
	)
	runner = NewSessionRunner(func(f hub.SessionEventFrame) {
		if f.Kind == "permission_request" {
			var p struct {
				RequestID   string                `json:"request_id"`
				RequestKind string                `json:"request_kind"`
				Questions   []elicitationQuestion `json:"questions"`
			}
			if json.Unmarshal(f.Payload, &p) == nil && p.RequestID != "" {
				gotReqKind = p.RequestKind
				gotQCount = len(p.Questions)
				go func() {
					_ = runner.RespondPermission(hub.PermissionRespondParams{
						SessionID: "vp-claude-q",
						RequestID: p.RequestID,
						Approved:  true,
						Decision:  "allow_once",
						Answers: map[string]any{
							"q0": "PostgreSQL",
						},
					})
				}()
			}
		}
	})
	ar := &activeRun{cancel: cancel, permWaits: make(map[string]chan permissionDecision)}
	runner.runs["vp-claude-q"] = ar
	ds := newDriverSession(runner, ar, hub.StartSessionParams{
		SessionID: "vp-claude-q",
		Provider:  "claude",
		Prompt:    "/plan build db layer",
	}, "claude", "/tmp", nil, "")
	defer ds.close()

	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()
	go func() {
		defer serverW.Close()
		sc := bufio.NewScanner(serverR)
		if sc.Scan() {
			ctrl := map[string]any{
				"type":       "control_request",
				"request_id": "req-ask-1",
				"request": map[string]any{
					"subtype":   "can_use_tool",
					"tool_name": "AskUserQuestion",
					"input": map[string]any{
						"questions": []map[string]any{
							{
								"question":    "Which database should we target?",
								"header":      "Database",
								"multiSelect": false,
								"options": []map[string]any{
									{"label": "PostgreSQL", "description": "Primary SQL DB"},
									{"label": "SQLite", "description": "Embedded DB"},
								},
							},
						},
					},
				},
			}
			b, _ := json.Marshal(ctrl)
			_, _ = serverW.Write(append(b, '\n'))
			if sc.Scan() {
				var resp map[string]any
				_ = json.Unmarshal(sc.Bytes(), &resp)
				respCh <- resp
			}
			_, _ = serverW.Write([]byte(`{"type":"result","subtype":"success","is_error":false,"result":"Plan ready.","session_id":"cl-q-1"}` + "\n"))
		}
	}()

	if err := runClaudeStreamOnIO(ctx, ds, clientR, clientW, func() { _ = clientW.Close() }); err != nil {
		t.Fatalf("runClaudeStreamOnIO(AskUserQuestion) failed: %v", err)
	}
	if gotReqKind != "question" || gotQCount != 1 {
		t.Fatalf("expected RequestKind=question with 1 question, got kind=%q count=%d", gotReqKind, gotQCount)
	}
	resp := <-respCh
	outer, _ := resp["response"].(map[string]any)
	inner, _ := outer["response"].(map[string]any)
	updated, _ := inner["updatedInput"].(map[string]any)
	answers, _ := updated["answers"].(map[string]any)
	if answers == nil || answers["Which database should we target?"] != "PostgreSQL" {
		t.Fatalf("expected updatedInput.answers mapped by question text, got %#v", resp)
	}
}

func TestCodexDriverRequestUserInputInteractive(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var (
		runner     *SessionRunner
		gotReqKind string
		respCh     = make(chan map[string]any, 1)
	)
	runner = NewSessionRunner(func(f hub.SessionEventFrame) {
		if f.Kind == "permission_request" {
			var p struct {
				RequestID   string                `json:"request_id"`
				RequestKind string                `json:"request_kind"`
				Questions   []elicitationQuestion `json:"questions"`
			}
			if json.Unmarshal(f.Payload, &p) == nil && p.RequestID != "" {
				gotReqKind = p.RequestKind
				go func() {
					_ = runner.RespondPermission(hub.PermissionRespondParams{
						SessionID: "vp-codex-q",
						RequestID: p.RequestID,
						Approved:  true,
						Decision:  "allow_once",
						Answers: map[string]any{
							"db_choice": "PostgreSQL",
						},
					})
				}()
			}
		}
	})
	ar := &activeRun{cancel: cancel, permWaits: make(map[string]chan permissionDecision)}
	runner.runs["vp-codex-q"] = ar
	ds := newDriverSession(runner, ar, hub.StartSessionParams{
		SessionID: "vp-codex-q",
		Provider:  "codex",
		Prompt:    "/plan add migrations",
	}, "codex", "/tmp", nil, "")
	defer ds.close()

	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()
	go func() {
		defer serverW.Close()
		sc := bufio.NewScanner(serverR)
		writeMsg := func(v any) {
			b, _ := json.Marshal(v)
			_, _ = serverW.Write(append(b, '\n'))
		}
		for sc.Scan() {
			var msg map[string]any
			if json.Unmarshal(sc.Bytes(), &msg) != nil {
				continue
			}
			id := msg["id"]
			switch msg["method"] {
			case "initialize":
				writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
			case "thread/start":
				writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"thread": map[string]any{"id": "th-q-1"}}})
			case "turn/start":
				writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"turn": map[string]any{"id": "tu-q-1"}}})
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"id":      "req-ui-1",
					"method":  "item/tool/requestUserInput",
					"params": map[string]any{
						"threadId":   "th-q-1",
						"turnId":     "tu-q-1",
						"itemId":     "it-1",
						"isBlocking": true,
						"questions": []map[string]any{
							{
								"id":       "db_choice",
								"header":   "Database",
								"question": "Pick target DB",
								"isOther":  true,
								"isSecret": false,
								"options": []map[string]any{
									{"label": "PostgreSQL", "description": "Default"},
									{"label": "SQLite", "description": "Local"},
								},
							},
						},
					},
				})
				if sc.Scan() {
					var resp map[string]any
					_ = json.Unmarshal(sc.Bytes(), &resp)
					respCh <- resp
				}
				writeMsg(map[string]any{"jsonrpc": "2.0", "method": "turn/completed", "params": map[string]any{"turn": map[string]any{"status": "completed"}}})
				return
			}
		}
	}()

	if err := runCodexAppServerOnIO(ctx, ds, clientR, clientW); err != nil {
		t.Fatalf("runCodexAppServerOnIO(requestUserInput) failed: %v", err)
	}
	_ = clientW.Close()

	if gotReqKind != "question" {
		t.Fatalf("expected RequestKind=question for codex requestUserInput, got %q", gotReqKind)
	}
	resp := <-respCh
	result, _ := resp["result"].(map[string]any)
	answers, _ := result["answers"].(map[string]any)
	entry, _ := answers["db_choice"].(map[string]any)
	vals, _ := entry["answers"].([]any)
	if len(vals) != 1 || vals[0] != "PostgreSQL" {
		t.Fatalf("expected codex ToolRequestUserInputResponse answers, got %#v", resp)
	}
}
