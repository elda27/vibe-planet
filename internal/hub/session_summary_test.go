package hub

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/elda27/vibe-planet/internal/store"
)

type fakeSessionEventLister struct {
	events []store.SessionEvent
	err    error
}

func (f *fakeSessionEventLister) ListSessionEvents(_ context.Context, _, _ string, _ int64, _ int) ([]store.SessionEvent, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.events, nil
}

func TestIsGenericSessionCompletionNote(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"", true},
		{"   ", true},
		{"agy session completed cleanly.", true},
		{"agy session completed cleanly", true},
		{"CLAUDE SESSION COMPLETED CLEANLY.", true},
		{"codex session completed cleanly.", true},
		{"copilot session completed cleanly.", true},
		{"copilot session cleared cleanly.", true},
		{"session completed cleanly.", true},
		{"completed", true},
		{"done", true},
		{"認証ミドルウェアのテストを修正し、全12件のユニットテストがパスしました。", false},
		{"PR #42 を作成しました", false},
	}
	for _, tc := range cases {
		if got := IsGenericSessionCompletionNote(tc.in); got != tc.want {
			t.Errorf("IsGenericSessionCompletionNote(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestSummarizeCompletedSessionEvents(t *testing.T) {
	t.Run("prefers final assistant response after last tool call over intermediate narration", func(t *testing.T) {
		events := []store.SessionEvent{
			{ID: 1, Kind: "user_prompt", Payload: json.RawMessage(`{"text":"旧ターンの質問"}`)},
			{ID: 2, Kind: "assistant_message", Payload: json.RawMessage(`{"text":"旧ターンの回答"}`)},
			{ID: 3, Kind: "user_prompt", Payload: json.RawMessage(`{"text":"通知詳細を改善して"}`)},
			{ID: 4, Kind: "assistant_message", Payload: json.RawMessage(`{"text":"まず関連ファイルを調査します。"}`)},
			{ID: 5, Kind: "tool_call", Payload: json.RawMessage(`{"tool":"read_file","command":"internal/hub/hub.go"}`)},
			{ID: 6, Kind: "tool_result", Payload: json.RawMessage(`{"tool":"read_file","text":"ok"}`)},
			{ID: 7, Kind: "assistant_message", Payload: json.RawMessage(`{"text":"### 完了報告\n\n","delta":true}`)},
			{ID: 8, Kind: "assistant_message", Payload: json.RawMessage(`{"text":"**通知詳細**に最終回答のサマリーを表示するように修正し、`+"`go test -race ./...`"+` がパスしました。","delta":true}`)},
			{ID: 9, Kind: "system", Payload: json.RawMessage(`{"message":"agy session completed cleanly."}`)},
		}

		got := SummarizeCompletedSessionEvents(events, 360)
		if strings.Contains(got, "旧ターン") {
			t.Fatalf("should ignore previous turn, got %q", got)
		}
		if strings.Contains(got, "まず関連ファイルを調査") {
			t.Fatalf("should prefer final answer after last tool call, got %q", got)
		}
		if strings.Contains(got, "agy session completed cleanly") {
			t.Fatalf("should not contain generic completion message, got %q", got)
		}
		if !strings.Contains(got, "完了報告") || !strings.Contains(got, "通知詳細に最終回答のサマリーを表示するように修正し、go test -race ./... がパスしました。") {
			t.Fatalf("expected cleaned final response summary, got %q", got)
		}
	})

	t.Run("strips vp-workspace-actions fenced block and formats markdown cleanly", func(t *testing.T) {
		raw := "脆弱性スキャンを完了しました。重大な問題は検出されませんでした。\n\n```vp-workspace-actions\n{\"actions\":[{\"type\":\"create_task\"}]}\n```\n\n詳細は [レポート](https://example.com/report) を確認してください。"
		payload, _ := json.Marshal(map[string]any{"text": raw})
		events := []store.SessionEvent{
			{ID: 1, Kind: "user_prompt", Payload: json.RawMessage(`{"text":"スキャン実行"}`)},
			{ID: 2, Kind: "assistant_message", Payload: payload},
		}

		got := SummarizeCompletedSessionEvents(events, 360)
		if strings.Contains(got, "vp-workspace-actions") || strings.Contains(got, "create_task") {
			t.Fatalf("should strip vp-workspace-actions block, got %q", got)
		}
		if !strings.Contains(got, "脆弱性スキャンを完了しました。") || !strings.Contains(got, "詳細は レポート を確認してください。") {
			t.Fatalf("expected readable markdown-stripped summary, got %q", got)
		}
	})

	t.Run("falls back to earlier assistant message in turn when final step was a tool call", func(t *testing.T) {
		events := []store.SessionEvent{
			{ID: 1, Kind: "user_prompt", Payload: json.RawMessage(`{"text":"デプロイして"}`)},
			{ID: 2, Kind: "assistant_message", Payload: json.RawMessage(`{"text":"dev 環境へのデプロイスクリプトを実行します。"}`)},
			{ID: 3, Kind: "tool_call", Payload: json.RawMessage(`{"tool":"run_command","command":"./deploy/kubernetes/dev-deploy.sh"}`)},
			{ID: 4, Kind: "tool_result", Payload: json.RawMessage(`{"tool":"run_command","text":"deployed"}`)},
		}

		got := SummarizeCompletedSessionEvents(events, 360)
		if !strings.Contains(got, "dev 環境へのデプロイスクリプトを実行します。") {
			t.Fatalf("expected fallback to earlier assistant message, got %q", got)
		}
	})

	t.Run("falls back to tool call summary when no assistant text exists", func(t *testing.T) {
		events := []store.SessionEvent{
			{ID: 1, Kind: "user_prompt", Payload: json.RawMessage(`{"text":"テスト実行"}`)},
			{ID: 2, Kind: "tool_call", Payload: json.RawMessage(`{"tool":"edit_file","command":"internal/hub/hub.go"}`)},
			{ID: 3, Kind: "tool_call", Payload: json.RawMessage(`{"tool":"bash","command":"go test ./..."}`)},
		}

		got := SummarizeCompletedSessionEvents(events, 360)
		if !strings.Contains(got, "edit_file") || !strings.Contains(got, "bash") {
			t.Fatalf("expected tool summary fallback, got %q", got)
		}
	})
}

func TestResolveCompletedSessionDetail(t *testing.T) {
	evStore := &fakeSessionEventLister{
		events: []store.SessionEvent{
			{ID: 1, Kind: "user_prompt", Payload: json.RawMessage(`{"text":"バグ修正"}`)},
			{ID: 2, Kind: "assistant_message", Payload: json.RawMessage(`{"text":"通知ハンドラのフォールバック処理を修正しました。"}`)},
		},
	}
	sess := store.AgentSession{
		ID:       "sess-1",
		Provider: "agy",
		Model:    "gemini-4-neon",
		Prompt:   "バグ修正",
	}

	// Generic payload message should be replaced with assistant summary from session events
	got := resolveCompletedSessionDetail(context.Background(), evStore, "user-alice", sess, json.RawMessage(`{"message":"agy session completed cleanly."}`))
	if strings.Contains(got, "agy session completed cleanly") {
		t.Fatalf("expected generic message to be replaced, got %q", got)
	}
	if !strings.Contains(got, "通知ハンドラのフォールバック処理を修正しました。") {
		t.Fatalf("expected assistant summary, got %q", got)
	}

	// Explicit meaningful payload summary should be preserved
	explicit := resolveCompletedSessionDetail(context.Background(), evStore, "user-alice", sess, json.RawMessage(`{"summary":"PR #128 をマージ準備完了にしました"}`))
	if explicit != "PR #128 をマージ準備完了にしました" {
		t.Fatalf("expected explicit payload summary to be preserved, got %q", explicit)
	}
}

func TestApplyTaskAutomationTransitionCompletedPreservesMeaningfulNote(t *testing.T) {
	h := NewHub(nil)
	fs := &fakeTaskAutomationStore{
		tasks: map[string]store.Task{
			"task-1": {
				ID:             "task-1",
				OwnerUserID:    "user-alice",
				ProjectID:      "proj-1",
				Title:          "Fix auth bug",
				Status:         "in_progress",
				AgentStatus:    "running",
				AutomationNote: "MCP update_task で記録した調査メモ",
			},
		},
	}

	// When completed payload only contains generic "agy session completed cleanly.", keep existing meaningful note
	h.applyTaskAutomationTransition(context.Background(), fs, "user-alice", "task-1", "sess-1", "completed", json.RawMessage(`{"message":"agy session completed cleanly."}`), "")
	got := fs.tasks["task-1"]
	if got.AutomationNote != "MCP update_task で記録した調査メモ" {
		t.Fatalf("expected existing meaningful automation_note to be preserved, got %q", got.AutomationNote)
	}

	// When resolvedDetail has actual assistant summary, update automation_note and attempt summary with it
	fs.tasks["task-1"] = store.Task{
		ID:          "task-1",
		OwnerUserID: "user-alice",
		ProjectID:   "proj-1",
		Title:       "Fix auth bug",
		Status:      "in_progress",
		AgentStatus: "running",
	}
	h.applyTaskAutomationTransition(context.Background(), fs, "user-alice", "task-1", "sess-2", "completed", json.RawMessage(`{"message":"agy session completed cleanly."}`), "ログイン検証の境界値チェックを追加し、全テストがパスしました。")
	got = fs.tasks["task-1"]
	if got.AutomationNote != "ログイン検証の境界値チェックを追加し、全テストがパスしました。" {
		t.Fatalf("expected resolvedDetail in automation_note, got %q", got.AutomationNote)
	}
	if len(fs.finished) < 2 || fs.finished[1].summary != "ログイン検証の境界値チェックを追加し、全テストがパスしました。" {
		t.Fatalf("expected resolvedDetail in finished attempt summary, got %+v", fs.finished)
	}
}
