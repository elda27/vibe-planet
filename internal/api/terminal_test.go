package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/elda27/vibe-planet/internal/agent"
	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/config"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/store"
)

// @owasp OWASP-A06-02, ASVS-V02-02
func TestParseTerminalSize(t *testing.T) {
	tests := []struct {
		name     string
		url      string
		wantCols uint16
		wantRows uint16
	}{
		{"defaults when omitted", "/api/v1/agents/a1/terminal/ws", 100, 28},
		{"valid mobile dimensions", "/api/v1/agents/a1/terminal/ws?cols=48&rows=18", 48, 18},
		{"rejects out of range low", "/api/v1/agents/a1/terminal/ws?cols=5&rows=2", 100, 28},
		{"rejects out of range high", "/api/v1/agents/a1/terminal/ws?cols=999&rows=500", 100, 28},
		{"rejects invalid strings", "/api/v1/agents/a1/terminal/ws?cols=abc&rows=xyz", 100, 28},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", tc.url, nil)
			cols, rows := parseTerminalSize(req, 100, 28)
			if cols != tc.wantCols || rows != tc.wantRows {
				t.Fatalf("parseTerminalSize(%q) = (%d, %d), want (%d, %d)", tc.url, cols, rows, tc.wantCols, tc.wantRows)
			}
		})
	}
}

type localPTYRPCBridge struct {
	tm      *agent.TerminalManager
	workDir string
}

func (b *localPTYRPCBridge) Call(_ context.Context, _, _, method string, params any, out any) error {
	switch method {
	case "terminal.open":
		p := params.(hub.TerminalOpenParams)
		return b.tm.OpenCommand(p, b.workDir, "sh", nil, agent.SanitizedEnv(b.workDir))
	case "terminal.input":
		p := params.(hub.TerminalInputParams)
		return b.tm.Input(p)
	case "terminal.resize":
		p := params.(hub.TerminalResizeParams)
		return b.tm.Resize(p)
	case "terminal.attach":
		p := params.(hub.TerminalAttachParams)
		res, err := b.tm.Attach(p)
		if err != nil {
			return err
		}
		if dst, ok := out.(*hub.TerminalAttachResult); ok && dst != nil {
			*dst = res
		}
		return nil
	case "terminal.close":
		p := params.(hub.TerminalCloseParams)
		b.tm.Close(p.TerminalID)
		return nil
	default:
		return fmt.Errorf("unexpected method %s", method)
	}
}

func TestPersistentTerminalDetachReattachListAndDelete(t *testing.T) {
	cfg := config.ServerConfig{
		BaseURL:     "https://vibe-planet.example.com",
		TrustDomain: "vibe-planet.example.com",
	}
	srv, st := newBackedSecurityServer(t, cfg)
	alice := st.addUser(store.User{ID: "u-alice", Username: "alice", Role: "admin"})
	bob := st.addUser(store.User{ID: "u-bob", Username: "bob", Role: "member"})
	st.agents["ag-alice"] = store.Agent{ID: "ag-alice", OwnerUserID: alice.ID, Name: "devbox", Status: "online"}

	workDir := t.TempDir()
	tm := agent.NewTerminalManagerWithSeq(
		func(termID, dataB64 string, seq uint64) {
			srv.hub.Terminals().Deliver(alice.ID, termID, hub.TerminalStreamMsg{
				DataB64: dataB64,
				Seq:     seq,
			})
		},
		func(termID string, exitCode int, errMsg string) {
			srv.hub.Terminals().HandleExit(alice.ID, termID, exitCode, errMsg)
		},
	)
	defer tm.CloseAll()
	srv.rpc = &localPTYRPCBridge{tm: tm, workDir: workDir}

	alicePrincipal := auth.Principal{
		User:              alice,
		AuthMethod:        "session",
		SessionAuthMethod: "passkey",
		SessionID:         "sess-alice",
		ReauthAt:          time.Now().UTC(),
		Scopes:            []string{"*"},
	}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host = "vibe-planet.example.com"
		r = r.WithContext(auth.WithPrincipal(r.Context(), alicePrincipal))
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/terminals":
			srv.handleListTerminals(w, r)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/terminals/"):
			r.SetPathValue("id", strings.TrimPrefix(r.URL.Path, "/api/v1/terminals/"))
			srv.handleCloseTerminal(w, r)
		default:
			r.SetPathValue("id", "ag-alice")
			srv.handleAgentTerminalWS(w, r)
		}
	}))
	defer ts.Close()

	dialOpts := &websocket.DialOptions{HTTPHeader: http.Header{"Origin": []string{"https://vibe-planet.example.com"}}}
	wsBase := "ws" + strings.TrimPrefix(ts.URL, "http")

	// 1. Open persistent terminal and run a command
	conn1, _, err := websocket.Dial(context.Background(), wsBase+"/api/v1/agents/ag-alice/terminal/ws?persist=1&cols=90&rows=26", dialOpts)
	if err != nil {
		t.Fatalf("dial initial persistent terminal: %v", err)
	}
	var ready1 hub.TerminalStreamMsg
	readCtx, readCancel := context.WithTimeout(context.Background(), 3*time.Second)
	if err := wsjson.Read(readCtx, conn1, &ready1); err != nil {
		readCancel()
		t.Fatalf("read initial ready frame: %v", err)
	}
	readCancel()
	if ready1.Type != "ready" || ready1.TerminalID == "" || ready1.Reattached {
		t.Fatalf("unexpected ready1 frame: %+v", ready1)
	}
	termID := ready1.TerminalID

	if err := wsjson.Write(context.Background(), conn1, map[string]any{
		"type": "input",
		"data": "export VP_TEST_VAR=KEEP_ALIVE_42; echo FIRST_OUT_$VP_TEST_VAR\n",
	}); err != nil {
		t.Fatalf("send first command: %v", err)
	}

	var firstBuf strings.Builder
	var lastSeq uint64
	deadline := time.Now().Add(3 * time.Second)
	for !strings.Contains(firstBuf.String(), "FIRST_OUT_KEEP_ALIVE_42") && time.Now().Before(deadline) {
		rctx, rcancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		var m hub.TerminalStreamMsg
		err := wsjson.Read(rctx, conn1, &m)
		rcancel()
		if err != nil {
			t.Fatalf("read first output: %v", err)
		}
		if m.DataB64 != "" {
			raw, _ := base64.StdEncoding.DecodeString(m.DataB64)
			firstBuf.Write(raw)
		}
		if m.Seq > lastSeq {
			lastSeq = m.Seq
		}
	}
	if !strings.Contains(firstBuf.String(), "FIRST_OUT_KEEP_ALIVE_42") {
		t.Fatalf("did not receive first marker, got %q", firstBuf.String())
	}

	// 2. Simulate unexpected WS disconnect / page reload (close WS without sending {"type":"close"})
	_ = conn1.Close(websocket.StatusGoingAway, "network drop")
	time.Sleep(100 * time.Millisecond)

	// PTY MUST still be alive on agent and listed as detached on server!
	if tm.ActiveCount() != 1 {
		t.Fatalf("expected PTY to stay alive after persistent WS disconnect, ActiveCount=%d", tm.ActiveCount())
	}
	resp, err := http.Get(ts.URL + "/api/v1/terminals")
	if err != nil {
		t.Fatalf("GET /api/v1/terminals: %v", err)
	}
	var listRes struct {
		Terminals []hub.TerminalSessionSummary `json:"terminals"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&listRes)
	_ = resp.Body.Close()
	if len(listRes.Terminals) != 1 || listRes.Terminals[0].TerminalID != termID || listRes.Terminals[0].Attached {
		t.Fatalf("expected 1 detached terminal %s, got %+v", termID, listRes.Terminals)
	}

	// 3. Reattach fresh (after_seq=0, like page reload) -> replays scrollback AND preserves shell state ($VP_TEST_VAR)!
	conn2, _, err := websocket.Dial(context.Background(), wsBase+"/api/v1/agents/ag-alice/terminal/ws?persist=1&terminal_id="+termID+"&after_seq=0&cols=100&rows=30", dialOpts)
	if err != nil {
		t.Fatalf("dial reattach terminal: %v", err)
	}
	var ready2 hub.TerminalStreamMsg
	rctx2, rcancel2 := context.WithTimeout(context.Background(), 3*time.Second)
	if err := wsjson.Read(rctx2, conn2, &ready2); err != nil {
		rcancel2()
		t.Fatalf("read reattach ready frame: %v", err)
	}
	rcancel2()
	if ready2.Type != "ready" || !ready2.Reattached || ready2.TerminalID != termID {
		t.Fatalf("unexpected reattach ready frame: %+v", ready2)
	}
	replayRaw, _ := base64.StdEncoding.DecodeString(ready2.ReplayB64)
	if !strings.Contains(string(replayRaw), "FIRST_OUT_KEEP_ALIVE_42") {
		t.Fatalf("expected full replay on reload reattach, got %q", string(replayRaw))
	}

	// Verify the SAME shell process is still running by reading $VP_TEST_VAR set before disconnect!
	if err := wsjson.Write(context.Background(), conn2, map[string]any{
		"type": "input",
		"data": "echo AFTER_REATTACH_$VP_TEST_VAR\n",
	}); err != nil {
		t.Fatalf("send post-reattach command: %v", err)
	}
	var secondBuf strings.Builder
	deadline2 := time.Now().Add(3 * time.Second)
	for !strings.Contains(secondBuf.String(), "AFTER_REATTACH_KEEP_ALIVE_42") && time.Now().Before(deadline2) {
		rctx, rcancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		var m hub.TerminalStreamMsg
		err := wsjson.Read(rctx, conn2, &m)
		rcancel()
		if err != nil {
			t.Fatalf("read post-reattach output: %v", err)
		}
		if m.DataB64 != "" {
			raw, _ := base64.StdEncoding.DecodeString(m.DataB64)
			secondBuf.Write(raw)
		}
	}
	if !strings.Contains(secondBuf.String(), "AFTER_REATTACH_KEEP_ALIVE_42") {
		t.Fatalf("shell state was not preserved across reattach, got %q", secondBuf.String())
	}

	// 4. Cross-user isolation: Bob cannot delete Alice's terminal
	bobReq := httptest.NewRequest(http.MethodDelete, "/api/v1/terminals/"+termID, nil)
	bobReq.SetPathValue("id", termID)
	bobReq = bobReq.WithContext(auth.WithPrincipal(bobReq.Context(), auth.Principal{
		User:              bob,
		AuthMethod:        "session",
		SessionAuthMethod: "passkey",
		ReauthAt:          time.Now().UTC(),
	}))
	bobRec := httptest.NewRecorder()
	srv.handleCloseTerminal(bobRec, bobReq)
	if bobRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when bob tries to close alice's terminal, got %d", bobRec.Code)
	}

	// 5. Explicit DELETE terminates PTY immediately
	delReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/terminals/"+termID, nil)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatalf("DELETE /api/v1/terminals: %v", err)
	}
	_ = delResp.Body.Close()
	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on DELETE terminal, got %d", delResp.StatusCode)
	}
	_ = conn2.Close(websocket.StatusNormalClosure, "done")

	waitClosed := time.Now().Add(2 * time.Second)
	for tm.ActiveCount() > 0 && time.Now().Before(waitClosed) {
		time.Sleep(20 * time.Millisecond)
	}
	if tm.ActiveCount() != 0 {
		t.Fatalf("expected PTY to be killed after DELETE, ActiveCount=%d", tm.ActiveCount())
	}

	// 6. Reattaching to closed terminal returns session_not_found error frame
	conn3, _, err := websocket.Dial(context.Background(), wsBase+"/api/v1/agents/ag-alice/terminal/ws?persist=1&terminal_id="+termID, dialOpts)
	if err != nil {
		t.Fatalf("dial closed terminal: %v", err)
	}
	defer conn3.Close(websocket.StatusNormalClosure, "")
	var errMsg hub.TerminalStreamMsg
	rctx3, rcancel3 := context.WithTimeout(context.Background(), 2*time.Second)
	if err := wsjson.Read(rctx3, conn3, &errMsg); err != nil {
		rcancel3()
		t.Fatalf("read session_not_found frame: %v", err)
	}
	rcancel3()
	if errMsg.Code != "session_not_found" {
		t.Fatalf("expected code=session_not_found, got %+v", errMsg)
	}
}
