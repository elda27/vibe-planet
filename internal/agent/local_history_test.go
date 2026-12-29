package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elda27/vibe-planet/internal/hub"
)

func TestLocalHistoryDiscoveryAndParsing(t *testing.T) {
	home := t.TempDir()

	// 1. Claude Code fixture
	claudeDir := filepath.Join(home, ".claude", "projects", "-home-dev-myapp")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	claudeFile := filepath.Join(claudeDir, "11111111-2222-3333-4444-555555555555.jsonl")
	claudeData := "" +
		`{"type":"user","sessionId":"11111111","timestamp":"2026-12-10T10:00:00Z","cwd":"/home/dev/myapp","gitBranch":"feat/chat","message":{"role":"user","content":"Add unit tests for auth middleware"}}` + "\n" +
		`{"type":"assistant","sessionId":"11111111","timestamp":"2026-12-10T10:00:05Z","message":{"role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"thinking","thinking":"Inspecting auth package..."},{"type":"tool_use","name":"Read","input":{"file_path":"auth.go"}},{"type":"text","text":"I will add unit tests for auth middleware."}]}}` + "\n" +
		`{"type":"user","sessionId":"11111111","timestamp":"2026-12-10T10:00:06Z","message":{"role":"user","content":[{"type":"tool_result","content":"package auth\n..."}]}}` + "\n" +
		`{"type":"user","sessionId":"11111111","timestamp":"2026-12-10T10:01:00Z","message":{"role":"user","content":"looks good thanks"}}` + "\n" +
		`{"type":"last-prompt","lastPrompt":"looks good thanks"}` + "\n"
	if err := os.WriteFile(claudeFile, []byte(claudeData), 0o600); err != nil {
		t.Fatal(err)
	}
	// Subagent transcript should be skipped
	if err := os.WriteFile(filepath.Join(claudeDir, "agent-sub1.jsonl"), []byte(claudeData), 0o600); err != nil {
		t.Fatal(err)
	}

	// 2. Codex CLI fixture (root conversation + spawned subagent child thread + session_index.jsonl)
	codexDir := filepath.Join(home, ".codex", "sessions", "2026", "12", "10")
	if err := os.MkdirAll(codexDir, 0o755); err != nil {
		t.Fatal(err)
	}
	indexData := `{"id":"thread-root-1","thread_name":"JWT Clock Skew Refactor","updated_at":"2026-12-10T11:05:00Z"}` + "\n"
	if err := os.WriteFile(filepath.Join(home, ".codex", "session_index.jsonl"), []byte(indexData), 0o600); err != nil {
		t.Fatal(err)
	}

	codexFile := filepath.Join(codexDir, "rollout-2026-12-10T11-00-00-thread-root-1.jsonl")
	codexData := "" +
		`{"timestamp":"2026-12-10T11:00:00Z","type":"session_meta","payload":{"id":"thread-root-1","source":"vscode","cwd":"/home/dev/backend","model":"o3-mini","git_info":{"branch":"main"}}}` + "\n" +
		`{"timestamp":"2026-12-10T11:00:01Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Allow 60s clock skew"}]}}` + "\n" +
		`{"timestamp":"2026-12-10T11:00:03Z","type":"response_item","payload":{"type":"function_call","name":"bash","arguments":"{\"command\":\"go test ./...\"}"}}` + "\n" +
		`{"timestamp":"2026-12-10T11:00:04Z","type":"response_item","payload":{"type":"function_call_output","output":"ok all tests"}}` + "\n" +
		`{"timestamp":"2026-12-10T11:00:05Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Updated JWT leeway to 60s."}]}}` + "\n" +
		`{"timestamp":"2026-12-10T11:04:00Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"how did it go?"}]}}` + "\n"
	if err := os.WriteFile(codexFile, []byte(codexData), 0o600); err != nil {
		t.Fatal(err)
	}

	// Codex subagent child rollout file MUST be skipped so it doesn't fragment the conversation list
	codexSubFile := filepath.Join(codexDir, "rollout-2026-12-10T11-04-30-sub-1.jsonl")
	codexSubData := "" +
		`{"timestamp":"2026-12-10T11:04:30Z","type":"session_meta","payload":{"id":"sub-1","parent_thread_id":"thread-root-1","source":{"subagent":{"thread_spawn":{"parent_thread_id":"thread-root-1","depth":1}}},"cwd":"/home/dev/backend"}}` + "\n" +
		`{"timestamp":"2026-12-10T11:04:31Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"how did it go?"}]}}` + "\n"
	if err := os.WriteFile(codexSubFile, []byte(codexSubData), 0o600); err != nil {
		t.Fatal(err)
	}

	// 3. Gemini CLI fixture
	geminiDir := filepath.Join(home, ".gemini", "tmp", "projhash123", "chats")
	if err := os.MkdirAll(geminiDir, 0o755); err != nil {
		t.Fatal(err)
	}
	geminiFile := filepath.Join(geminiDir, "session-2026-12-10-001.json")
	geminiData := `{
		"sessionId": "gem-1",
		"startTime": "2026-12-10T12:00:00Z",
		"lastUpdated": "2026-12-10T12:01:00Z",
		"messages": [
			{"type":"user","timestamp":"2026-12-10T12:00:00Z","content":"Explain Paseo architecture"},
			{"type":"gemini","timestamp":"2026-12-10T12:01:00Z","model":"gemini-2.5-pro","content":"Paseo uses a remote agent daemon.","thoughts":[{"subject":"Summary","description":"Describe agent + control plane"}]}
		]
	}`
	if err := os.WriteFile(geminiFile, []byte(geminiData), 0o600); err != nil {
		t.Fatal(err)
	}

	// 4. Antigravity (agy) fixture
	agyLogsDir := filepath.Join(home, ".gemini", "antigravity-cli", "brain", "conv-agy-01", ".system_generated", "logs")
	agyAnnDir := filepath.Join(home, ".gemini", "antigravity-cli", "annotations")
	if err := os.MkdirAll(agyLogsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(agyAnnDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(agyAnnDir, "conv-agy-01.pbtxt"),
		[]byte(`title:"チャット画面トップ設計" last_user_view_time:{seconds:1796977243 nanos:0}`),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	agyFile := filepath.Join(agyLogsDir, "transcript.jsonl")
	agyData := "" +
		`{"step_index":0,"type":"USER_INPUT","created_at":"2026-12-10T13:00:00Z","content":"<USER_REQUEST>\nトップページをチャット画面にしたい\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nnow\n</ADDITIONAL_METADATA>"}` + "\n" +
		`{"step_index":1,"type":"PLANNER_RESPONSE","created_at":"2026-12-10T13:00:05Z","model":"gemini-4-neon-high","thinking":"Evaluating layout...","tool_calls":[{"name":"run_command","args":{"CommandLine":"ls -la"}}],"content":"はい、実装します。"}` + "\n" +
		`{"step_index":2,"type":"GENERIC","created_at":"2026-12-10T13:00:06Z","content":"file1.go\nfile2.go"}` + "\n"
	if err := os.WriteFile(agyFile, []byte(agyData), 0o600); err != nil {
		t.Fatal(err)
	}

	// Set deterministic mtimes matching timestamps so newerTimestamp preserves test ordering
	tClaude, _ := time.Parse(time.RFC3339, "2026-12-10T10:01:00Z")
	tCodex, _ := time.Parse(time.RFC3339, "2026-12-10T11:05:00Z")
	tGemini, _ := time.Parse(time.RFC3339, "2026-12-10T12:01:00Z")
	tAgy, _ := time.Parse(time.RFC3339, "2026-12-10T13:00:06Z")
	_ = os.Chtimes(claudeFile, tClaude, tClaude)
	_ = os.Chtimes(codexFile, tCodex, tCodex)
	_ = os.Chtimes(geminiFile, tGemini, tGemini)
	_ = os.Chtimes(agyFile, tAgy, tAgy)

	sessions, err := listLocalHistoryFromHome(home, hub.ListLocalHistoryParams{Limit: 20})
	if err != nil {
		t.Fatalf("listLocalHistoryFromHome failed: %v", err)
	}
	if len(sessions) != 4 {
		t.Fatalf("expected 4 root conversations (excluding claude & codex subagents), got %d: %+v", len(sessions), sessions)
	}

	// Sorted newest first: agy (13:00) -> gemini (12:01) -> codex (11:05) -> claude (10:01)
	if sessions[0].Provider != "agy" || sessions[1].Provider != "gemini" || sessions[2].Provider != "codex" || sessions[3].Provider != "claude" {
		t.Fatalf("unexpected ordering: %s, %s, %s, %s", sessions[0].Provider, sessions[1].Provider, sessions[2].Provider, sessions[3].Provider)
	}

	// Antigravity (agy) title must come from annotations .pbtxt
	if sessions[0].Title != "チャット画面トップ設計" || sessions[0].ExternalSessionID != "conv-agy-01" {
		t.Fatalf("expected agy annotation title and external_session_id, got title=%q ext=%q", sessions[0].Title, sessions[0].ExternalSessionID)
	}
	agyDetail, err := getLocalHistoryFromHome(home, hub.GetLocalHistoryParams{SessionID: sessions[0].ID})
	if err != nil {
		t.Fatalf("get agy detail: %v", err)
	}
	if agyDetail.Session.Model != "gemini-4-neon" || agyDetail.Session.ReasoningEffort != "high" || len(agyDetail.Events) != 5 {
		t.Fatalf("unexpected agy detail: model=%q effort=%q events=%d", agyDetail.Session.Model, agyDetail.Session.ReasoningEffort, len(agyDetail.Events))
	}
	if agyDetail.Events[0].Payload["text"] != "トップページをチャット画面にしたい" {
		t.Fatalf("expected cleaned USER_REQUEST text, got %q", agyDetail.Events[0].Payload["text"])
	}

	// Claude title must be FIRST user prompt, NOT last prompt
	if sessions[3].Title != "Add unit tests for auth middleware" {
		t.Fatalf("expected claude first user prompt as title, got %q", sessions[3].Title)
	}

	// Codex title must use session_index.jsonl thread_name (and never the tail/last prompt)
	if sessions[2].Title != "JWT Clock Skew Refactor" {
		t.Fatalf("expected codex thread_name from index, got %q", sessions[2].Title)
	}

	// Verify Claude detail
	claudeDetail, err := getLocalHistoryFromHome(home, hub.GetLocalHistoryParams{SessionID: sessions[3].ID})
	if err != nil {
		t.Fatalf("get claude detail: %v", err)
	}
	if claudeDetail.Session.CWD != "/home/dev/myapp" || claudeDetail.Session.Branch != "feat/chat" {
		t.Fatalf("unexpected claude metadata: %+v", claudeDetail.Session)
	}
	if len(claudeDetail.Events) != 6 {
		t.Fatalf("expected 6 claude events, got %d", len(claudeDetail.Events))
	}

	// Verify Codex detail
	codexDetail, err := getLocalHistoryFromHome(home, hub.GetLocalHistoryParams{SessionID: sessions[2].ID})
	if err != nil {
		t.Fatalf("get codex detail: %v", err)
	}
	if codexDetail.Session.Title != "JWT Clock Skew Refactor" || codexDetail.Session.Branch != "main" {
		t.Fatalf("unexpected codex metadata: %+v", codexDetail.Session)
	}
	if len(codexDetail.Events) != 5 {
		t.Fatalf("expected 5 codex events, got %d", len(codexDetail.Events))
	}

	// Verify Gemini detail
	geminiDetail, err := getLocalHistoryFromHome(home, hub.GetLocalHistoryParams{SessionID: sessions[1].ID})
	if err != nil {
		t.Fatalf("get gemini detail: %v", err)
	}
	if len(geminiDetail.Events) != 3 {
		t.Fatalf("expected 3 gemini events, got %d", len(geminiDetail.Events))
	}

	// Verify path traversal protection
	if _, err := getLocalHistoryFromHome(home, hub.GetLocalHistoryParams{SessionID: "claude:../../etc/passwd"}); err == nil {
		t.Fatal("expected path traversal to be rejected")
	}
	if _, err := getLocalHistoryFromHome(home, hub.GetLocalHistoryParams{SessionID: "agy:antigravity-cli/settings.json"}); err == nil {
		t.Fatal("expected non-transcript agy file to be rejected")
	}
}

func TestLocalHistoryDoesNotFabricateRelativeCWD(t *testing.T) {
	home := t.TempDir()

	// 1. Antigravity (agy) without agyhub_summaries_proto.pb (no real CWD metadata)
	agyLogsDir := filepath.Join(home, ".gemini", "antigravity-cli", "brain", "conv-no-cwd", ".system_generated", "logs")
	if err := os.MkdirAll(agyLogsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	agyData := `{"step_index":0,"type":"USER_INPUT","created_at":"2026-12-10T13:00:00Z","content":"<USER_REQUEST>\nHello agy\n</USER_REQUEST>"}` + "\n"
	if err := os.WriteFile(filepath.Join(agyLogsDir, "transcript.jsonl"), []byte(agyData), 0o600); err != nil {
		t.Fatal(err)
	}

	// 2. Claude Code without cwd field in JSONL
	claudeDir := filepath.Join(home, ".claude", "projects", "-home-dev-nocwd")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	claudeData := `{"type":"user","sessionId":"claude-no-cwd","timestamp":"2026-12-10T12:00:00Z","message":{"role":"user","content":"Hello claude"}}` + "\n"
	if err := os.WriteFile(filepath.Join(claudeDir, "claude-no-cwd.jsonl"), []byte(claudeData), 0o600); err != nil {
		t.Fatal(err)
	}

	// 3. Gemini CLI (hash directory only, no real filesystem path)
	geminiDir := filepath.Join(home, ".gemini", "tmp", "hashonly999", "chats")
	if err := os.MkdirAll(geminiDir, 0o755); err != nil {
		t.Fatal(err)
	}
	geminiData := `{"sessionId":"gem-no-cwd","startTime":"2026-12-10T11:00:00Z","lastUpdated":"2026-12-10T11:01:00Z","messages":[{"type":"user","timestamp":"2026-12-10T11:00:00Z","content":"Hello gemini"}]}`
	if err := os.WriteFile(filepath.Join(geminiDir, "session-2026-12-10-001.json"), []byte(geminiData), 0o600); err != nil {
		t.Fatal(err)
	}

	sessions, err := listLocalHistoryFromHome(home, hub.ListLocalHistoryParams{Limit: 20})
	if err != nil {
		t.Fatalf("listLocalHistoryFromHome failed: %v", err)
	}
	byProvider := map[string]hub.LocalHistorySession{}
	for _, s := range sessions {
		byProvider[s.Provider] = s
	}

	for _, prov := range []string{"agy", "claude", "gemini"} {
		sess, ok := byProvider[prov]
		if !ok {
			t.Fatalf("missing %s session in local history: %+v", prov, sessions)
		}
		if sess.CWD != "" {
			t.Fatalf("%s session without real CWD metadata must return empty CWD, got %q", prov, sess.CWD)
		}
		detail, err := getLocalHistoryFromHome(home, hub.GetLocalHistoryParams{SessionID: sess.ID})
		if err != nil {
			t.Fatalf("get detail for %s: %v", prov, err)
		}
		if detail.Session.CWD != "" {
			t.Fatalf("%s detail without real CWD metadata must return empty CWD, got %q", prov, detail.Session.CWD)
		}
	}
}

func TestBuildProviderCommandResume(t *testing.T) {
	bin, args, _ := buildProviderCommand("agy", "", "", "follow up", "conv-agy-01", "auto")
	if bin != "agy" || len(args) != 6 || args[0] != "--resume" || args[1] != "conv-agy-01" || args[2] != "--mode" || args[3] != "auto" || args[4] != "-p" || args[5] != "follow up" {
		t.Fatalf("unexpected agy resume cmd: %s %v", bin, args)
	}
	bin, args, _ = buildProviderCommand("agy", "", "", "do it", "", "bypass")
	if bin != "agy" || len(args) != 3 || args[0] != "--dangerously-skip-permissions" || args[1] != "-p" {
		t.Fatalf("unexpected agy bypass cmd: %s %v", bin, args)
	}
	bin, args, _ = buildProviderCommand("codex", "", "", "continue", "01a1e497-6512-72e2-baaf-04020efc4ec1", "bypass")
	if bin != "codex" || len(args) != 8 || args[0] != "exec" || args[1] != "resume" || args[4] != "--dangerously-bypass-approvals-and-sandbox" || args[5] != "--" || args[6] != "01a1e497-6512-72e2-baaf-04020efc4ec1" {
		t.Fatalf("unexpected codex resume cmd: %s %v", bin, args)
	}
	bin, args, _ = buildProviderCommand("codex", "", "", "plan", "", "read-only")
	if bin != "codex" || len(args) != 6 || args[2] != "-s" || args[3] != "read-only" || args[4] != "--" {
		t.Fatalf("unexpected codex read-only cmd: %s %v", bin, args)
	}
	bin, args, _ = buildProviderCommand("claude", "", "", "next", "11111111-2222-3333-4444-555555555555", "acceptEdits")
	if bin != "claude" || len(args) != 6 || args[0] != "--resume" || args[1] != "11111111-2222-3333-4444-555555555555" || args[2] != "--permission-mode" || args[3] != "acceptEdits" {
		t.Fatalf("unexpected claude resume cmd: %s %v", bin, args)
	}
	bin, args, _ = buildProviderCommand("copilot", "", "", "ship it", "", "autopilot")
	if bin != "copilot" || len(args) != 4 || args[0] != "--autopilot" || args[1] != "--allow-all" || args[2] != "-p" {
		t.Fatalf("unexpected copilot autopilot cmd: %s %v", bin, args)
	}
	bin, args, _ = buildProviderCommand("copilot", "", "", "ship it", "", "bypass")
	if bin != "copilot" || len(args) != 3 || args[0] != "--allow-all" || args[1] != "-p" {
		t.Fatalf("unexpected copilot bypass cmd: %s %v", bin, args)
	}
	bin, args, _ = buildProviderCommand("copilot", "", "", "continue", "cop-sess-42", "bypass")
	if bin != "copilot" || len(args) != 5 || args[0] != "--resume" || args[1] != "cop-sess-42" || args[2] != "--allow-all" || args[3] != "-p" {
		t.Fatalf("unexpected copilot resume cmd: %s %v", bin, args)
	}
	// Reject leading dash flag injection
	bin, args, _ = buildProviderCommand("agy", "", "", "hi", "--dangerously-skip-permissions", "unknown-evil-flag")
	if bin != "agy" || len(args) != 2 || args[0] != "-p" {
		t.Fatalf("expected unsafe resume ID and unknown mode to be ignored, got %s %v", bin, args)
	}
}

func TestTrimHistoryEventsPreservesConversation(t *testing.T) {
	var events []hub.LocalHistoryEvent
	events = append(events, hub.LocalHistoryEvent{Kind: "user_prompt", Payload: map[string]any{"text": "first prompt"}})
	for i := 0; i < 80; i++ {
		events = append(events, hub.LocalHistoryEvent{Kind: "tool_call", Payload: map[string]any{"tool": "run_command"}})
	}
	events = append(events, hub.LocalHistoryEvent{Kind: "assistant_message", Payload: map[string]any{"text": "first reply"}})
	events = append(events, hub.LocalHistoryEvent{Kind: "user_prompt", Payload: map[string]any{"text": "second prompt"}})
	for i := 0; i < 80; i++ {
		events = append(events, hub.LocalHistoryEvent{Kind: "tool_result", Payload: map[string]any{"text": "ok"}})
	}
	events = append(events, hub.LocalHistoryEvent{Kind: "assistant_message", Payload: map[string]any{"text": "second reply"}})

	trimmed := trimHistoryEvents(events, 20)
	var users, assts int
	for _, ev := range trimmed {
		if ev.Kind == "user_prompt" {
			users++
		}
		if ev.Kind == "assistant_message" {
			assts++
		}
	}
	if users != 2 || assts != 2 {
		t.Fatalf("expected all 2 user_prompt and 2 assistant_message preserved, got users=%d assts=%d (total=%d)", users, assts, len(trimmed))
	}
}

// @owasp OWASP-A06-02, OWASP-A10-04, ASVS-V02-09
func TestForEachLimitedLineSkipsOversizedLine(t *testing.T) {
	huge := strings.Repeat("x", maxScannerTokenBytes+1024)
	input := "line1\n" + huge + "\nline3\n"
	var got []string
	forEachLimitedLine(strings.NewReader(input), int64(len(input)+1024), func(line []byte) bool {
		got = append(got, string(line))
		return true
	})
	if len(got) != 2 || got[0] != "line1" || got[1] != "line3" {
		t.Fatalf("expected oversized line to be skipped while keeping surrounding lines, got %v", got)
	}
}

func TestGetLocalHistoryIfNoneMatch(t *testing.T) {
	home := t.TempDir()
	claudeDir := filepath.Join(home, ".claude", "projects", "-home-dev-app")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sessFile := filepath.Join(claudeDir, "sess-1.jsonl")
	line1 := `{"type":"user","sessionId":"sess-1","timestamp":"2026-06-01T10:00:00Z","message":{"role":"user","content":"hello"}}` + "\n"
	if err := os.WriteFile(sessFile, []byte(line1), 0o600); err != nil {
		t.Fatal(err)
	}

	sid := "claude:-home-dev-app/sess-1.jsonl"
	d1, err := getLocalHistoryFromHome(home, hub.GetLocalHistoryParams{SessionID: sid})
	if err != nil {
		t.Fatalf("first fetch failed: %v", err)
	}
	if d1.NotModified || d1.Version == "" || len(d1.Events) != 1 {
		t.Fatalf("unexpected first detail: %+v", d1)
	}

	// Same file version -> lightweight NotModified response without events
	d2, err := getLocalHistoryFromHome(home, hub.GetLocalHistoryParams{
		SessionID:   sid,
		IfNoneMatch: d1.Version,
	})
	if err != nil {
		t.Fatalf("second fetch failed: %v", err)
	}
	if !d2.NotModified || d2.Version != d1.Version || len(d2.Events) != 0 {
		t.Fatalf("expected not_modified=true with matching version, got %+v", d2)
	}

	// Append a new assistant reply -> version changes and full updated events returned
	line2 := `{"type":"assistant","sessionId":"sess-1","timestamp":"2026-06-01T10:00:05Z","message":{"role":"assistant","content":"hi there"}}` + "\n"
	if err := os.WriteFile(sessFile, []byte(line1+line2), 0o600); err != nil {
		t.Fatal(err)
	}
	d3, err := getLocalHistoryFromHome(home, hub.GetLocalHistoryParams{
		SessionID:   sid,
		IfNoneMatch: d1.Version,
	})
	if err != nil {
		t.Fatalf("third fetch failed: %v", err)
	}
	if d3.NotModified || d3.Version == d1.Version || len(d3.Events) != 2 {
		t.Fatalf("expected updated detail with 2 events, got %+v", d3)
	}
}

func appendProtoVarint(dst []byte, v uint64) []byte {
	for v >= 0x80 {
		dst = append(dst, byte(v)|0x80)
		v >>= 7
	}
	return append(dst, byte(v))
}

func appendProtoBytes(dst []byte, fieldNum uint64, val []byte) []byte {
	dst = appendProtoVarint(dst, (fieldNum<<3)|2)
	dst = appendProtoVarint(dst, uint64(len(val)))
	return append(dst, val...)
}

func TestAntigravitySummaryProtoWorkspaceResolution(t *testing.T) {
	home := t.TempDir()
	convID := "conv-agy-ws-01"
	agyLogsDir := filepath.Join(home, ".gemini", "antigravity-cli", "brain", convID, ".system_generated", "logs")
	if err := os.MkdirAll(agyLogsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	transcript := `{"step_index":0,"type":"USER_INPUT","created_at":"2026-12-12T10:00:00Z","content":"<USER_REQUEST>\nGroup history by project\n</USER_REQUEST>"}` + "\n"
	if err := os.WriteFile(filepath.Join(agyLogsDir, "transcript.jsonl"), []byte(transcript), 0o600); err != nil {
		t.Fatal(err)
	}

	// Build a minimal agyhub_summaries_proto.pb entry:
	// top(field 1) -> mapEntry{field 1: convID, field 2: summary{field 1: title, field 9: ws{field 1: file:///..., field 3: git{field 4: branch}}}}
	var gitInfo []byte
	gitInfo = appendProtoBytes(gitInfo, 4, []byte("feat/history-mode"))
	var wsInfo []byte
	wsInfo = appendProtoBytes(wsInfo, 1, []byte("file:///home/dev/vibe-planet"))
	wsInfo = appendProtoBytes(wsInfo, 3, gitInfo)
	var summary []byte
	summary = appendProtoBytes(summary, 1, []byte("History Grouping"))
	summary = appendProtoBytes(summary, 9, wsInfo)
	var mapEntry []byte
	mapEntry = appendProtoBytes(mapEntry, 1, []byte(convID))
	mapEntry = appendProtoBytes(mapEntry, 2, summary)
	var root []byte
	root = appendProtoBytes(root, 1, mapEntry)

	pbPath := filepath.Join(home, ".gemini", "antigravity-cli", "agyhub_summaries_proto.pb")
	if err := os.WriteFile(pbPath, root, 0o600); err != nil {
		t.Fatal(err)
	}

	sessions, err := listLocalHistoryFromHome(home, hub.ListLocalHistoryParams{Limit: 10})
	if err != nil {
		t.Fatalf("listLocalHistoryFromHome failed: %v", err)
	}
	if len(sessions) != 1 {
		t.Fatalf("expected 1 session, got %d", len(sessions))
	}
	got := sessions[0]
	wantCWD := filepath.FromSlash("/home/dev/vibe-planet")
	if got.CWD != wantCWD {
		t.Fatalf("expected CWD=%q, got %q", wantCWD, got.CWD)
	}
	if got.Branch != "feat/history-mode" {
		t.Fatalf("expected Branch=%q, got %q", "feat/history-mode", got.Branch)
	}
	if got.Title != "History Grouping" {
		t.Fatalf("expected fallback Title=%q, got %q", "History Grouping", got.Title)
	}

	// Also verify detail endpoint populates CWD & Branch
	detail, err := getLocalHistoryFromHome(home, hub.GetLocalHistoryParams{SessionID: got.ID})
	if err != nil {
		t.Fatalf("getLocalHistoryFromHome failed: %v", err)
	}
	if detail.Session.CWD != wantCWD || detail.Session.Branch != "feat/history-mode" {
		t.Fatalf("unexpected detail metadata: %+v", detail.Session)
	}
}

func TestCopilotLocalHistoryDiscoveryAndParsing(t *testing.T) {
	home := t.TempDir()
	sessID := "12345678-aaaa-bbbb-cccc-000000000001"
	sessDir := filepath.Join(home, ".copilot", "session-state", sessID)
	if err := os.MkdirAll(sessDir, 0o755); err != nil {
		t.Fatal(err)
	}
	wsYAML := "cwd: /home/dev/vibe-planet\nbranch: feat/copilot\nsummary: Fix Copilot session resume\n"
	if err := os.WriteFile(filepath.Join(sessDir, "workspace.yaml"), []byte(wsYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	events := strings.Join([]string{
		`{"type":"session.start","timestamp":"2026-12-15T10:00:00Z","data":{"sessionId":"12345678-aaaa-bbbb-cccc-000000000001","selectedModel":"gpt-5.4"}}`,
		`{"type":"user.message","timestamp":"2026-12-15T10:00:01Z","data":{"content":"Fix copilot resume"}}`,
		`{"type":"assistant.message","timestamp":"2026-12-15T10:00:05Z","data":{"content":"Updated copilot driver to resume via ACP."}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(sessDir, "events.jsonl"), []byte(events), 0o600); err != nil {
		t.Fatal(err)
	}

	// Empty discovery session (no user/assistant messages) must be skipped
	emptyDir := filepath.Join(home, ".copilot", "session-state", "12345678-aaaa-bbbb-cccc-000000000002")
	if err := os.MkdirAll(emptyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(emptyDir, "events.jsonl"), []byte(`{"type":"session.start","timestamp":"2026-12-15T10:01:00Z","data":{"sessionId":"12345678-aaaa-bbbb-cccc-000000000002"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	sessions, err := listLocalHistoryFromHome(home, hub.ListLocalHistoryParams{Limit: 10})
	if err != nil {
		t.Fatalf("listLocalHistoryFromHome failed: %v", err)
	}
	if len(sessions) != 1 {
		t.Fatalf("expected 1 non-empty copilot session, got %d: %+v", len(sessions), sessions)
	}
	got := sessions[0]
	if got.Provider != "copilot" || got.ExternalSessionID != sessID || got.CWD != "/home/dev/vibe-planet" || got.Branch != "feat/copilot" {
		t.Fatalf("unexpected copilot session summary: %+v", got)
	}
	detail, err := getLocalHistoryFromHome(home, hub.GetLocalHistoryParams{SessionID: got.ID})
	if err != nil {
		t.Fatalf("getLocalHistoryFromHome failed: %v", err)
	}
	if len(detail.Events) != 2 || detail.Session.Model != "gpt-5.4" {
		t.Fatalf("unexpected copilot detail: model=%q events=%d", detail.Session.Model, len(detail.Events))
	}
}

func TestParseCopilotWorkspaceYAMLEscapesAndScalars(t *testing.T) {
	cases := []struct {
		name        string
		yaml        string
		wantCWD     string
		wantBranch  string
		wantSummary string
	}{
		{
			name:        "double-quoted unicode escapes (Japanese)",
			yaml:        "cwd: \"/home/dev/repo\"\nbranch: \"main\"\nsummary: \"\\u30C6\\u30B9\\u30C8\\u4F1A\\u8A71\"\n",
			wantCWD:     "/home/dev/repo",
			wantBranch:  "main",
			wantSummary: "テスト会話",
		},
		{
			name:        "double-quoted surrogate pair and 8-digit unicode escape",
			yaml:        "summary: \"\\uD83D\\uDE80 \\u30EA\\u30EA\\u30FC\\u30B9 \\U0001F389\"\n",
			wantSummary: "🚀 リリース 🎉",
		},
		{
			name:        "double-quoted standard escapes and Windows path",
			yaml:        "cwd: \"C:\\\\Users\\\\elda\\\\workspace\\\\vibe-planet\"\nbranch: \"feat/copilot\" # active branch\nsummary: \"Fix \\\"chat\\\" title\\nSecond line\"\n",
			wantCWD:     `C:\Users\elda\workspace\vibe-planet`,
			wantBranch:  "feat/copilot",
			wantSummary: "Fix \"chat\" title\nSecond line",
		},
		{
			name:        "double-quoted hex escapes (UTF-8 sequence and ANSI ESC)",
			yaml:        "summary: \"\\x1b[32m\\xe3\\x83\\x86\\xe3\\x82\\xb9\\xe3\\x83\\x88\\x1b[0m\"\n",
			wantSummary: "\x1b[32mテスト\x1b[0m",
		},
		{
			name:        "double-quoted multiline with backslash continuation",
			yaml:        "summary: \"Copilot \\u3067\\\n  \\u30C1\\u30E3\\u30C3\\u30C8\\u958B\\u59CB\"\n",
			wantSummary: "Copilot でチャット開始",
		},
		{
			name:        "double-quoted multiline folded newline",
			yaml:        "summary: \"First line\n  second line\"\n",
			wantSummary: "First line second line",
		},
		{
			name:        "single-quoted escaped apostrophe and literal Windows path",
			yaml:        "cwd: 'C:\\Users\\elda\\repo'\nsummary: 'Fix ''copilot'' title'\n",
			wantCWD:     `C:\Users\elda\repo`,
			wantSummary: "Fix 'copilot' title",
		},
		{
			name:        "literal block scalar strip",
			yaml:        "cwd: /repo\nsummary: |-\n  Copilot チャット修正\n  詳細メモ\ncreated_at: 2026-12-21T00:00:00Z\n",
			wantCWD:     "/repo",
			wantSummary: "Copilot チャット修正\n詳細メモ",
		},
		{
			name:        "folded block scalar strip",
			yaml:        "summary: >-\n  Copilot チャットの\n  タイトル修正\nbranch: main\n",
			wantBranch:  "main",
			wantSummary: "Copilot チャットの タイトル修正",
		},
		{
			name:        "block scalar with explicit indent and comment",
			yaml:        "summary: |2- # auto generated\n  First line\n  Second line\n",
			wantSummary: "First line\nSecond line",
		},
		{
			name:        "empty block scalar does not return indicator",
			yaml:        "summary: |-\ncreated_at: 2026-12-21T00:00:00Z\n",
			wantSummary: "",
		},
		{
			name:        "yaml null and tilde values treated as empty",
			yaml:        "cwd: null\nbranch: ~\nsummary: null\n",
			wantCWD:     "",
			wantBranch:  "",
			wantSummary: "",
		},
		{
			name:        "nested indented name does not override top-level summary",
			yaml:        "metadata:\n  name: nested-internal-name\n  title: nested-title\nsummary: Real top-level summary\n",
			wantSummary: "Real top-level summary",
		},
		{
			name:        "top-level user name preferred over auto summary",
			yaml:        "summary: Auto summary\nname: Custom Session Name\n",
			wantSummary: "Custom Session Name",
		},
		{
			name:        "next-line indented quoted scalar",
			yaml:        "summary:\n  \"\\u65E5\\u672C\\u8A9E\\u30BF\\u30A4\\u30C8\\u30EB\"\n",
			wantSummary: "日本語タイトル",
		},
		{
			name:        "UTF-8 BOM and CRLF",
			yaml:        "\xef\xbb\xbfcwd: /work/app\r\nbranch: develop\r\nsummary: \"\\u3042\\u3044\\u3046\"\r\n",
			wantCWD:     "/work/app",
			wantBranch:  "develop",
			wantSummary: "あいう",
		},
		{
			name:        "unquoted Windows path preserves backslashes",
			yaml:        "cwd: C:\\Users\\new\\test\nsummary: fix: keep colon in plain scalar\n",
			wantCWD:     `C:\Users\new\test`,
			wantSummary: "fix: keep colon in plain scalar",
		},
		{
			name:        "ANSI-only name does not shadow valid summary",
			yaml:        "name: \"\\x1b[0m\"\nsummary: \"\\u6B63\\u5E38\\u30BF\\u30A4\\u30C8\\u30EB\"\n",
			wantSummary: "正常タイトル",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "workspace.yaml")
			if err := os.WriteFile(p, []byte(tc.yaml), 0o600); err != nil {
				t.Fatal(err)
			}
			gotCWD, gotBranch, gotSummary := parseCopilotWorkspaceYAML(p)
			if gotCWD != tc.wantCWD || gotBranch != tc.wantBranch || gotSummary != tc.wantSummary {
				t.Fatalf("parseCopilotWorkspaceYAML() = (cwd=%q, branch=%q, summary=%q), want (cwd=%q, branch=%q, summary=%q)",
					gotCWD, gotBranch, gotSummary, tc.wantCWD, tc.wantBranch, tc.wantSummary)
			}
		})
	}
}

func TestCleanHistoryTitleStripsEscapes(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "ANSI CSI color codes",
			in:   "\x1b[36mCopilot チャット\x1b[0m",
			want: "Copilot チャット",
		},
		{
			name: "ANSI OSC BEL sequence",
			in:   "\x1b]0;Copilot CLI\x07バグ調査を依頼",
			want: "バグ調査を依頼",
		},
		{
			name: "ANSI OSC ST sequence",
			in:   "\x1b]8;;https://example.com\x1b\\リンク確認\x1b]8;;\x1b\\",
			want: "リンク確認",
		},
		{
			name: "ANSI charset and erase sequences",
			in:   "\x1b(Bタイトル\x1b[2Kテスト",
			want: "タイトルテスト",
		},
		{
			name: "only ANSI escapes becomes empty",
			in:   "\x1b[32m\x1b[0m   ",
			want: "",
		},
		{
			name: "control chars and tabs normalized",
			in:   "Fix\tchat\x00title\r\nsecond line",
			want: "Fix chat title",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := cleanHistoryTitle(tc.in); got != tc.want {
				t.Fatalf("cleanHistoryTitle(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestCopilotLocalHistoryEscapedSummaryAndFallback(t *testing.T) {
	home := t.TempDir()
	now := time.Now().UTC()

	// Session 1: Unicode-escaped Japanese summary + ANSI escapes in workspace.yaml
	s1ID := "12345678-aaaa-bbbb-cccc-000000000011"
	s1Dir := filepath.Join(home, ".copilot", "session-state", s1ID)
	if err := os.MkdirAll(s1Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	s1YAML := "cwd: \"C:\\\\Users\\\\dev\\\\proj\"\nbranch: main\nsummary: \"\\u001b[36m\\u30C1\\u30E3\\u30C3\\u30C8\\u30BF\\u30A4\\u30C8\\u30EB\\u4FEE\\u6B63\\u001b[0m\"\n"
	if err := os.WriteFile(filepath.Join(s1Dir, "workspace.yaml"), []byte(s1YAML), 0o600); err != nil {
		t.Fatal(err)
	}
	s1Events := strings.Join([]string{
		`{"type":"session.start","timestamp":"2026-12-21T10:00:00Z","data":{"sessionId":"12345678-aaaa-bbbb-cccc-000000000011"}}`,
		`{"type":"user.message","timestamp":"2026-12-21T10:00:01Z","data":{"content":"タイトルを直して"}}`,
	}, "\n") + "\n"
	s1Path := filepath.Join(s1Dir, "events.jsonl")
	if err := os.WriteFile(s1Path, []byte(s1Events), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(s1Path, now, now)

	// Session 2: Empty block scalar in workspace.yaml -> must fall back to session.title_changed / user.message array content
	s2ID := "12345678-aaaa-bbbb-cccc-000000000012"
	s2Dir := filepath.Join(home, ".copilot", "session-state", s2ID)
	if err := os.MkdirAll(s2Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	s2YAML := "cwd: /home/dev/proj\nsummary: |-\ncreated_at: 2026-12-21T09:00:00Z\n"
	if err := os.WriteFile(filepath.Join(s2Dir, "workspace.yaml"), []byte(s2YAML), 0o600); err != nil {
		t.Fatal(err)
	}
	s2Events := strings.Join([]string{
		`{"type":"session.start","timestamp":"2026-12-21T09:00:00Z","data":{"sessionId":"12345678-aaaa-bbbb-cccc-000000000012"}}`,
		`{"type":"user.message","timestamp":"2026-12-21T09:00:01Z","data":{"content":[{"type":"text","text":"Copilot の配列メッセージ"}]}}`,
		`{"type":"assistant.message","timestamp":"2026-12-21T09:00:05Z","data":{"content":"確認しました"}}`,
	}, "\n") + "\n"
	s2Path := filepath.Join(s2Dir, "events.jsonl")
	if err := os.WriteFile(s2Path, []byte(s2Events), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(s2Path, now.Add(-time.Minute), now.Add(-time.Minute))

	// Session 3: Empty summary and assistant-only event must never get "events" filename as title
	s3ID := "12345678-aaaa-bbbb-cccc-000000000013"
	s3Dir := filepath.Join(home, ".copilot", "session-state", s3ID)
	if err := os.MkdirAll(s3Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s3Dir, "workspace.yaml"), []byte("cwd: /home/dev/proj\nsummary: null\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s3Events := `{"type":"assistant.message","timestamp":"2026-12-21T08:00:01Z","data":{"content":"Hello"}}` + "\n"
	s3Path := filepath.Join(s3Dir, "events.jsonl")
	if err := os.WriteFile(s3Path, []byte(s3Events), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(s3Path, now.Add(-2*time.Minute), now.Add(-2*time.Minute))

	// Session 4: No workspace.yaml summary -> uses session.title_changed (stripped of ANSI escapes)
	s4ID := "12345678-aaaa-bbbb-cccc-000000000014"
	s4Dir := filepath.Join(home, ".copilot", "session-state", s4ID)
	if err := os.MkdirAll(s4Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s4Dir, "workspace.yaml"), []byte("cwd: /home/dev/proj\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s4Events := strings.Join([]string{
		`{"type":"session.start","timestamp":"2026-12-21T07:00:00Z","data":{"sessionId":"12345678-aaaa-bbbb-cccc-000000000014"}}`,
		`{"type":"user.message","timestamp":"2026-12-21T07:00:01Z","data":{"content":"最初のプロンプト"}}`,
		`{"type":"session.title_changed","timestamp":"2026-12-21T07:00:02Z","data":{"title":"\u001b[32m自動生成タイトル\u001b[0m"}}`,
	}, "\n") + "\n"
	s4Path := filepath.Join(s4Dir, "events.jsonl")
	if err := os.WriteFile(s4Path, []byte(s4Events), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(s4Path, now.Add(-3*time.Minute), now.Add(-3*time.Minute))

	sessions, err := listLocalHistoryFromHome(home, hub.ListLocalHistoryParams{Provider: "copilot", Limit: 10})
	if err != nil {
		t.Fatalf("listLocalHistoryFromHome failed: %v", err)
	}
	if len(sessions) != 4 {
		t.Fatalf("expected 4 copilot sessions, got %d: %+v", len(sessions), sessions)
	}

	byExt := make(map[string]hub.LocalHistorySession, len(sessions))
	for _, s := range sessions {
		byExt[s.ExternalSessionID] = s
	}

	if got := byExt[s1ID]; got.Title != "チャットタイトル修正" || got.CWD != `C:\Users\dev\proj` {
		t.Fatalf("unexpected s1 summary: title=%q cwd=%q", got.Title, got.CWD)
	}
	if got := byExt[s2ID]; got.Title != "Copilot の配列メッセージ" || got.MessageCount != 2 {
		t.Fatalf("unexpected s2 summary: title=%q count=%d", got.Title, got.MessageCount)
	}
	if got := byExt[s3ID]; got.Title == "events" {
		t.Fatalf("copilot fallback title must not be raw filename 'events', got %q", got.Title)
	}
	if got := byExt[s4ID]; got.Title != "自動生成タイトル" {
		t.Fatalf("expected s4 title from session.title_changed, got %q", got.Title)
	}

	d1, err := getLocalHistoryFromHome(home, hub.GetLocalHistoryParams{SessionID: byExt[s1ID].ID})
	if err != nil {
		t.Fatalf("getLocalHistoryFromHome s1 failed: %v", err)
	}
	if d1.Session.Title != "チャットタイトル修正" {
		t.Fatalf("unexpected s1 detail title: %q", d1.Session.Title)
	}
	d2, err := getLocalHistoryFromHome(home, hub.GetLocalHistoryParams{SessionID: byExt[s2ID].ID})
	if err != nil {
		t.Fatalf("getLocalHistoryFromHome s2 failed: %v", err)
	}
	if d2.Session.Title != "Copilot の配列メッセージ" || len(d2.Events) != 2 {
		t.Fatalf("unexpected s2 detail: title=%q events=%d", d2.Session.Title, len(d2.Events))
	}
}
