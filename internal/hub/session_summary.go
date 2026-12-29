package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/elda27/vibe-planet/internal/store"
)

type sessionEventLister interface {
	ListSessionEvents(ctx context.Context, userID, sessionID string, afterID int64, limit int) ([]store.SessionEvent, error)
}

var (
	reWorkspaceActionsBlock = regexp.MustCompile("(?s)```vp-workspace-actions\\s*.*?```")
	reAnyFencedCodeBlock    = regexp.MustCompile("(?s)```[^\\n]*\\n?.*?```")
	reMarkdownImage         = regexp.MustCompile(`!\[([^\]]*)\]\([^)]+\)`)
	reMarkdownLink          = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
	reMarkdownHeading       = regexp.MustCompile(`^\s{0,3}#{1,6}\s+`)
	reMarkdownBlockquote    = regexp.MustCompile(`^\s*>\s*`)
	reMarkdownBullet        = regexp.MustCompile(`^\s*[-*+]\s+`)
	reMarkdownOrdered       = regexp.MustCompile(`^\s*\d+\.\s+`)
	reMarkdownRule          = regexp.MustCompile(`^\s*([-*_]\s*){3,}$`)
)

// IsGenericSessionCompletionNote reports whether a completion note is just a
// provider-emitted boilerplate status line (e.g. "agy session completed cleanly.")
// rather than a meaningful summary of what the agent actually did.
func IsGenericSessionCompletionNote(raw string) bool {
	norm := strings.ToLower(strings.TrimSpace(raw))
	norm = strings.TrimRight(norm, ".。!！ ")
	if norm == "" {
		return true
	}
	if strings.HasSuffix(norm, "session completed cleanly") ||
		strings.HasSuffix(norm, "session cleared cleanly") {
		return true
	}
	switch norm {
	case "completed", "session completed", "done", "agent completed attempt and is ready for review":
		return true
	default:
		return false
	}
}

// SummarizeCompletedSessionEvents extracts a concise, user-readable summary of the
// latest turn from persisted session events. It prefers the final assistant response
// emitted after the last tool invocation so intermediate narration does not hide the
// actual outcome.
func SummarizeCompletedSessionEvents(events []store.SessionEvent, maxRunes int) string {
	if len(events) == 0 {
		return ""
	}
	if maxRunes <= 0 {
		maxRunes = 360
	}

	lastUserIdx := -1
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Kind == "user_prompt" {
			lastUserIdx = i
			break
		}
	}
	turnEvents := events[lastUserIdx+1:]
	if len(turnEvents) == 0 {
		return ""
	}

	// Group assistant_message chunks into segments separated by tool/action boundaries.
	var segments []string
	var cur strings.Builder
	flushSegment := func() {
		if cur.Len() > 0 {
			segments = append(segments, cur.String())
			cur.Reset()
		}
	}

	for _, ev := range turnEvents {
		switch ev.Kind {
		case "assistant_message":
			var p struct {
				Text  string `json:"text"`
				Delta bool   `json:"delta"`
			}
			if err := json.Unmarshal(ev.Payload, &p); err == nil && p.Text != "" {
				if cur.Len() > 0 && !p.Delta {
					cur.WriteByte('\n')
				}
				cur.WriteString(p.Text)
			}
		case "tool_call", "tool_result", "permission_request", "workspace_actions":
			flushSegment()
		}
	}
	flushSegment()

	// Prefer the most recent non-empty cleaned assistant segment (final answer).
	for i := len(segments) - 1; i >= 0; i-- {
		cleaned := cleanMarkdownForNotification(segments[i], maxRunes)
		if cleaned != "" && !IsGenericSessionCompletionNote(cleaned) {
			return cleaned
		}
	}

	// Fallback: summarize tool executions performed during the turn.
	if toolSummary := summarizeToolCallsForNotification(turnEvents, maxRunes); toolSummary != "" {
		return toolSummary
	}
	return ""
}

func cleanMarkdownForNotification(raw string, maxRunes int) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// Strip internal workspace-actions JSON fences completely.
	s = reWorkspaceActionsBlock.ReplaceAllString(s, "\n")

	// Prefer natural-language prose outside fenced code blocks; if the response was
	// purely code blocks, unwrap the fences instead of dropping everything.
	withoutCode := strings.TrimSpace(reAnyFencedCodeBlock.ReplaceAllString(s, "\n"))
	if withoutCode != "" {
		s = withoutCode
	} else {
		var unwrapped []string
		for _, line := range strings.Split(s, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "```") {
				continue
			}
			unwrapped = append(unwrapped, line)
		}
		s = strings.Join(unwrapped, "\n")
	}

	s = reMarkdownImage.ReplaceAllString(s, "$1")
	s = reMarkdownLink.ReplaceAllString(s, "$1")

	lines := strings.Split(s, "\n")
	parts := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || reMarkdownRule.MatchString(line) {
			continue
		}
		line = reMarkdownBlockquote.ReplaceAllString(line, "")
		line = reMarkdownHeading.ReplaceAllString(line, "")
		if reMarkdownBullet.MatchString(line) {
			line = "・" + reMarkdownBullet.ReplaceAllString(line, "")
		} else if reMarkdownOrdered.MatchString(line) {
			line = reMarkdownOrdered.ReplaceAllString(line, "")
		}
		line = strings.NewReplacer("**", "", "__", "", "~~", "", "`", "").Replace(line)
		line = strings.TrimSpace(line)
		if line != "" {
			parts = append(parts, line)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	joined := strings.Join(parts, " / ")
	return store.SanitizeNotificationText(joined, maxRunes)
}

func summarizeToolCallsForNotification(events []store.SessionEvent, maxRunes int) string {
	type toolItem struct {
		name    string
		command string
	}
	var calls []toolItem
	seen := make(map[string]bool)
	var uniqueNames []string

	for _, ev := range events {
		if ev.Kind != "tool_call" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal(ev.Payload, &m); err != nil {
			continue
		}
		name, _ := m["tool"].(string)
		if strings.TrimSpace(name) == "" {
			name, _ = m["tool_name"].(string)
		}
		name = strings.TrimSpace(name)
		cmd, _ := m["command"].(string)
		cmd = strings.TrimSpace(cmd)
		if name == "" && cmd == "" {
			continue
		}
		if name == "" {
			name = "tool"
		}
		calls = append(calls, toolItem{name: name, command: cmd})
		if !seen[name] {
			seen[name] = true
			uniqueNames = append(uniqueNames, name)
		}
	}
	if len(calls) == 0 {
		return ""
	}
	last := calls[len(calls)-1]
	nameList := strings.Join(uniqueNames, ", ")
	var summary string
	if last.command != "" {
		cmdShort := store.SanitizeNotificationText(last.command, 80)
		summary = fmt.Sprintf("ツール %d 件を実行して完了しました（%s / 直近: %s）", len(calls), nameList, cmdShort)
	} else {
		summary = fmt.Sprintf("ツール %d 件を実行して完了しました（%s）", len(calls), nameList)
	}
	return store.SanitizeNotificationText(summary, maxRunes)
}

func resolveCompletedSessionDetail(ctx context.Context, evStore sessionEventLister, userID string, sess store.AgentSession, payload json.RawMessage) string {
	if note := extractSessionPayloadNote(payload, ""); note != "" && !IsGenericSessionCompletionNote(note) {
		return note
	}
	if evStore != nil && strings.TrimSpace(sess.ID) != "" {
		if events, err := evStore.ListSessionEvents(ctx, userID, sess.ID, 0, 300); err == nil {
			if summary := SummarizeCompletedSessionEvents(events, 360); summary != "" {
				return summary
			}
		}
	}
	return ""
}
