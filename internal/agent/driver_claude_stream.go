package agent

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
)

func (r *SessionRunner) runClaudeDriver(ctx context.Context, ds *driverSession) {
	resolvedBin, err := resolveProviderBin("claude")
	if err != nil {
		ds.emitStderr("failed", `Provider CLI "claude" is not installed on this agent host. Install "claude" on the host or choose the 'shell' provider.`)
		return
	}

	rawPrompt := strings.TrimSpace(ds.params.Prompt)
	slashCmd, _ := parseLeadingSlashCommand(rawPrompt)
	resumeID := ds.params.ExternalSessionID
	if strings.EqualFold(slashCmd, "clear") {
		resumeID = ""
	}
	args := buildClaudeStreamArgs(ds.params.Model, ds.params.ReasoningEffort, resumeID, ds.params.PermissionMode)

	ds.emitSystem("running", fmt.Sprintf("Starting claude session in %s", ds.workDir), map[string]any{
		"provider":         "claude",
		"model":            sanitizeModelName(ds.params.Model),
		"reasoning_effort": sanitizeReasoningEffort(ds.params.ReasoningEffort),
		"permission_mode":  ds.params.PermissionMode,
		"protocol":         "stream-json-host",
	})

	cmd := exec.CommandContext(ctx, resolvedBin, args...)
	cmd.Dir = ds.workDir
	cmd.Env = SanitizedEnv(ds.workDir)
	hideSubprocessWindow(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		ds.emitStderr("failed", err.Error())
		return
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		ds.emitStderr("failed", err.Error())
		return
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		ds.emitStderr("failed", err.Error())
		return
	}

	if err := cmd.Start(); err != nil {
		ds.emitStderr("failed", err.Error())
		return
	}

	var stderrWG sync.WaitGroup
	stderrWG.Add(1)
	go func() {
		defer stderrWG.Done()
		sc := bufio.NewScanner(stderr)
		sc.Buffer(make([]byte, 0, 32*1024), 512*1024)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line != "" {
				ds.appendStderrSample(line)
			}
		}
	}()

	runErr := runClaudeStreamOnIO(ctx, ds, stdout, stdin, func() { _ = stdin.Close() })
	_ = stdin.Close()
	stderrWG.Wait()
	waitErr := cmd.Wait()

	if ctx.Err() != nil {
		ds.emitSystem("cancelled", "Session cancelled by user.", nil)
		return
	}
	if runErr != nil {
		if IsProviderAuthError("claude", runErr.Error()+"\n"+ds.stderrSample()) {
			ds.emitAuthRequired("claude", "claude のログインエラーが発生しました。UIから認証を完了して再実行してください。")
		}
		ds.emitSystem("failed", fmt.Sprintf("claude session failed: %v", runErr), nil)
		return
	}
	if waitErr != nil {
		if IsProviderAuthError("claude", ds.stderrSample()) {
			ds.emitAuthRequired("claude", "claude のログインエラーが発生しました。UIから認証を完了して再実行してください。")
		}
		ds.emitSystem("failed", fmt.Sprintf("Process exited with error: %v", waitErr), nil)
		return
	}
	ds.emitSystem("completed", "claude session completed cleanly.", nil)
}

func buildClaudeStreamArgs(model, reasoningEffort, externalSessionID, permissionMode string) []string {
	args := []string{
		"-p",
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose",
		"--include-partial-messages",
		"--permission-prompts", "host",
	}
	if resumeID := sanitizeExternalSessionID(externalSessionID); resumeID != "" {
		args = append(args, "--resume", resumeID)
	}
	switch strings.ToLower(strings.TrimSpace(permissionMode)) {
	case "acceptedits", "accept-edits":
		args = append(args, "--permission-mode", "acceptEdits")
	case "plan":
		args = append(args, "--permission-mode", "plan")
	case "auto":
		args = append(args, "--permission-mode", "auto")
	case "bypass", "bypasspermissions", "bypass-permissions":
		args = append(args, "--dangerously-skip-permissions")
	}
	if m := sanitizeModelName(model); m != "" {
		args = append(args, "--model", m)
	}
	if e := sanitizeReasoningEffort(reasoningEffort); e != "" {
		args = append(args, "--effort", e)
	}
	return args
}

func runClaudeStreamOnIO(ctx context.Context, ds *driverSession, r io.Reader, w io.Writer, closeInput func()) error {
	var writeMu sync.Mutex
	writeLine := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		b = append(b, '\n')
		writeMu.Lock()
		defer writeMu.Unlock()
		_, err = w.Write(b)
		return err
	}

	// Build initial user message (text + optional inline base64 images)
	effectivePrompt, _ := buildPromptWithAttachmentNotes(ds.params.Prompt, ds.attachments)
	var content any = effectivePrompt
	var blocks []map[string]any
	for _, att := range ds.attachments {
		if strings.HasPrefix(strings.ToLower(att.MimeType), "image/") {
			if data, rerr := os.ReadFile(att.Path); rerr == nil && len(data) <= 4<<20 {
				blocks = append(blocks, map[string]any{
					"type": "image",
					"source": map[string]any{
						"type":       "base64",
						"media_type": att.MimeType,
						"data":       base64.StdEncoding.EncodeToString(data),
					},
				})
			}
		}
	}
	if len(blocks) > 0 {
		blocks = append([]map[string]any{{"type": "text", "text": effectivePrompt}}, blocks...)
		content = blocks
	}

	if err := writeLine(map[string]any{
		"type": "user",
		"message": map[string]any{
			"role":    "user",
			"content": content,
		},
	}); err != nil {
		return fmt.Errorf("write claude initial prompt: %w", err)
	}

	var (
		permWG               sync.WaitGroup
		sawTextDelta         bool
		sawThinkDelta        bool
		emittedAssistantText bool
		resultErr            error
		resultReceived       bool
		seenToolUseIDs       = make(map[string]bool)
	)

	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)

	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "{") {
			ds.emitMessage("assistant_message", line)
			continue
		}

		var env struct {
			Type      string          `json:"type"`
			Subtype   string          `json:"subtype"`
			SessionID string          `json:"session_id"`
			RequestID string          `json:"request_id"`
			Request   json.RawMessage `json:"request"`
			Event     json.RawMessage `json:"event"`
			Message   json.RawMessage `json:"message"`
			Result    string          `json:"result"`
			IsError   bool            `json:"is_error"`
		}
		if err := json.Unmarshal([]byte(line), &env); err != nil {
			continue
		}

		if env.SessionID != "" {
			ds.emitExternalSessionID(env.SessionID)
		}

		switch env.Type {
		case "system":
			// init event carries session_id (already captured above)

		case "stream_event":
			var se struct {
				Type  string `json:"type"`
				Delta *struct {
					Type     string `json:"type"`
					Text     string `json:"text"`
					Thinking string `json:"thinking"`
				} `json:"delta,omitempty"`
			}
			if json.Unmarshal(env.Event, &se) == nil && se.Type == "content_block_delta" && se.Delta != nil {
				switch se.Delta.Type {
				case "text_delta":
					if se.Delta.Text != "" {
						sawTextDelta = true
						emittedAssistantText = true
						ds.emitTextDelta(se.Delta.Text)
					}
				case "thinking_delta":
					if se.Delta.Thinking != "" {
						sawThinkDelta = true
						ds.emitThinkingDelta(se.Delta.Thinking)
					}
				}
			}

		case "assistant":
			var msg struct {
				Content []struct {
					Type     string          `json:"type"`
					ID       string          `json:"id"`
					Name     string          `json:"name"`
					Text     string          `json:"text"`
					Thinking string          `json:"thinking"`
					Input    json.RawMessage `json:"input"`
				} `json:"content"`
			}
			if json.Unmarshal(env.Message, &msg) == nil {
				for _, blk := range msg.Content {
					switch blk.Type {
					case "thinking":
						if blk.Thinking != "" && !sawThinkDelta {
							ds.emitMessage("thinking", blk.Thinking)
						}
					case "text":
						if blk.Text != "" && !sawTextDelta {
							emittedAssistantText = true
							ds.emitMessage("assistant_message", blk.Text)
						}
					case "tool_use":
						if blk.ID != "" && seenToolUseIDs[blk.ID] {
							continue
						}
						if blk.ID != "" {
							seenToolUseIDs[blk.ID] = true
						}
						name := firstNonEmpty(blk.Name, "tool")
						extra := map[string]any{
							"tool_call_id": blk.ID,
						}
						if paths := extractToolInputPaths(blk.Input); len(paths) > 0 {
							extra["paths"] = paths
						}
						ds.emitToolCall(name, formatRawJSONPreview(blk.Input, name), extra)
					}
				}
			}
			// Reset per-message streaming flags for the next assistant message in this turn
			sawTextDelta = false
			sawThinkDelta = false

		case "user":
			var msg struct {
				Content json.RawMessage `json:"content"`
			}
			if json.Unmarshal(env.Message, &msg) == nil && len(msg.Content) > 0 {
				var rawStr string
				if json.Unmarshal(msg.Content, &rawStr) == nil {
					if stdout := extractClaudeLocalCommandOutput(rawStr, "local-command-stdout"); stdout != "" {
						emittedAssistantText = true
						ds.emitMessage("assistant_message", stdout)
					}
					if stderr := extractClaudeLocalCommandOutput(rawStr, "local-command-stderr"); stderr != "" {
						ds.emitStderr("", stderr)
					}
				} else {
					var blocks []struct {
						Type      string          `json:"type"`
						ToolUseID string          `json:"tool_use_id"`
						IsError   bool            `json:"is_error"`
						Content   json.RawMessage `json:"content"`
					}
					if json.Unmarshal(msg.Content, &blocks) == nil {
						for _, blk := range blocks {
							if blk.Type == "tool_result" {
								out := extractClaudeToolResultText(blk.Content)
								if out != "" {
									if len(out) > 4000 {
										out = out[:4000] + "\n…"
									}
									ds.emitToolResult("tool", out, blk.IsError)
								}
							}
						}
					}
				}
			}

		case "control_request":
			reqID := env.RequestID
			reqRaw := append(json.RawMessage(nil), env.Request...)
			permWG.Add(1)
			go func() {
				defer permWG.Done()
				resp := handleClaudeControlRequest(ctx, ds, reqID, reqRaw)
				if resp != nil {
					_ = writeLine(resp)
				}
			}()

		case "result":
			resultReceived = true
			if env.IsError {
				msg := firstNonEmpty(env.Result, "claude returned an error result")
				ds.appendStderrSample(msg)
				ds.emitStderr("", msg)
				resultErr = errors.New(msg)
			} else if strings.TrimSpace(env.Result) != "" && !emittedAssistantText {
				emittedAssistantText = true
				ds.emitMessage("assistant_message", env.Result)
			}
			if closeInput != nil {
				closeInput()
			}
		}
	}

	permWG.Wait()
	if err := sc.Err(); err != nil && !resultReceived && ctx.Err() == nil {
		return err
	}
	return resultErr
}

func handleClaudeControlRequest(ctx context.Context, ds *driverSession, requestID string, raw json.RawMessage) map[string]any {
	var req struct {
		Subtype               string          `json:"subtype"`
		ToolName              string          `json:"tool_name"`
		Input                 json.RawMessage `json:"input"`
		PermissionSuggestions json.RawMessage `json:"permission_suggestions"`
		BlockedPath           string          `json:"blocked_path"`
		DecisionReason        string          `json:"decision_reason"`
	}
	if json.Unmarshal(raw, &req) != nil {
		return nil
	}

	if req.Subtype != "can_use_tool" {
		// Acknowledge unknown control requests gracefully
		return map[string]any{
			"type": "control_response",
			"response": map[string]any{
				"subtype":    "success",
				"request_id": requestID,
				"response":   map[string]any{},
			},
		}
	}

	toolName := firstNonEmpty(req.ToolName, "claude")
	if strings.EqualFold(toolName, "AskUserQuestion") {
		return handleClaudeAskUserQuestion(ctx, ds, requestID, req.Input)
	}
	preview := formatRawJSONPreview(req.Input, toolName)
	body := preview
	if req.DecisionReason != "" {
		body = req.DecisionReason + "\n\n" + preview
	}

	opts := []permissionOption{
		{ID: "allow_once", Label: "許可 (1回)", Kind: "allow_once"},
		{ID: "allow_always", Label: "セッション中許可", Kind: "allow_always"},
		{ID: "deny", Label: "拒否", Kind: "deny"},
	}

	dec, err := ds.requestPermission(ctx, permissionPrompt{
		Tool:    toolName,
		Title:   fmt.Sprintf("ツール実行の承認: %s", toolName),
		Command: preview,
		Prompt:  body,
		WorkDir: firstNonEmpty(req.BlockedPath, ds.workDir),
		Options: opts,
	})

	if err != nil || !dec.Approved {
		reason := firstNonEmpty(dec.Reason, "Denied by user via Vibe Planet")
		return map[string]any{
			"type": "control_response",
			"response": map[string]any{
				"subtype":    "success",
				"request_id": requestID,
				"response": map[string]any{
					"behavior": "deny",
					"message":  reason,
				},
			},
		}
	}

	var updatedInput any = map[string]any{}
	if len(req.Input) > 0 {
		_ = json.Unmarshal(req.Input, &updatedInput)
	}
	allowResp := map[string]any{
		"behavior":     "allow",
		"updatedInput": updatedInput,
	}
	if (dec.Decision == "allow_always" || dec.OptionID == "allow_always") && len(req.PermissionSuggestions) > 0 && string(req.PermissionSuggestions) != "null" {
		var sugg any
		if json.Unmarshal(req.PermissionSuggestions, &sugg) == nil && sugg != nil {
			allowResp["updatedPermissions"] = sugg
		}
	}

	return map[string]any{
		"type": "control_response",
		"response": map[string]any{
			"subtype":    "success",
			"request_id": requestID,
			"response":   allowResp,
		},
	}
}

func handleClaudeAskUserQuestion(ctx context.Context, ds *driverSession, requestID string, rawInput json.RawMessage) map[string]any {
	var parsed struct {
		Questions []struct {
			Question    string `json:"question"`
			Header      string `json:"header"`
			MultiSelect bool   `json:"multiSelect"`
			Options     []struct {
				Label       string `json:"label"`
				Description string `json:"description"`
			} `json:"options"`
		} `json:"questions"`
	}
	if json.Unmarshal(rawInput, &parsed) != nil || len(parsed.Questions) == 0 {
		return map[string]any{
			"type": "control_response",
			"response": map[string]any{
				"subtype":    "success",
				"request_id": requestID,
				"response": map[string]any{
					"behavior": "deny",
					"message":  "Invalid AskUserQuestion payload",
				},
			},
		}
	}

	uiQuestions := make([]elicitationQuestion, 0, len(parsed.Questions))
	for i, q := range parsed.Questions {
		key := fmt.Sprintf("q%d", i)
		otherKey := key + "_other"
		eq := elicitationQuestion{
			Key:         key,
			Question:    firstNonEmpty(strings.TrimSpace(q.Question), strings.TrimSpace(q.Header), key),
			Description: strings.TrimSpace(q.Header),
			MultiSelect: q.MultiSelect,
			AllowOther:  true,
			OtherKey:    otherKey,
		}
		for _, opt := range q.Options {
			lbl := strings.TrimSpace(opt.Label)
			if lbl == "" {
				continue
			}
			display := lbl
			if desc := strings.TrimSpace(opt.Description); desc != "" {
				display = fmt.Sprintf("%s — %s", lbl, desc)
			}
			eq.Options = append(eq.Options, elicitationOption{
				Value: lbl,
				Label: display,
			})
		}
		uiQuestions = append(uiQuestions, eq)
	}

	dec, err := ds.requestPermission(ctx, permissionPrompt{
		Tool:        "AskUserQuestion",
		Title:       "Claude Code からの確認質問",
		Prompt:      uiQuestions[0].Question,
		WorkDir:     ds.workDir,
		RequestKind: "question",
		Questions:   uiQuestions,
	})
	if err != nil || !dec.Approved || dec.Decision == "deny" {
		reason := firstNonEmpty(dec.Reason, "User skipped question")
		return map[string]any{
			"type": "control_response",
			"response": map[string]any{
				"subtype":    "success",
				"request_id": requestID,
				"response": map[string]any{
					"behavior": "deny",
					"message":  reason,
				},
			},
		}
	}

	norm := normalizeElicitationAnswers(dec.Answers, uiQuestions)
	answersByQuestion := make(map[string]string, len(parsed.Questions))
	for i, q := range parsed.Questions {
		qText := strings.TrimSpace(q.Question)
		if qText == "" {
			continue
		}
		key := fmt.Sprintf("q%d", i)
		otherKey := key + "_other"
		var parts []string
		switch v := norm[key].(type) {
		case string:
			if strings.TrimSpace(v) != "" {
				parts = append(parts, strings.TrimSpace(v))
			}
		case []string:
			for _, s := range v {
				if strings.TrimSpace(s) != "" {
					parts = append(parts, strings.TrimSpace(s))
				}
			}
		}
		if extra, ok := norm[otherKey].(string); ok && strings.TrimSpace(extra) != "" {
			parts = append(parts, strings.TrimSpace(extra))
		}
		if len(parts) > 0 {
			answersByQuestion[qText] = strings.Join(parts, ", ")
		}
	}

	var updatedInput map[string]any
	if json.Unmarshal(rawInput, &updatedInput) != nil || updatedInput == nil {
		updatedInput = map[string]any{}
	}
	updatedInput["answers"] = answersByQuestion

	return map[string]any{
		"type": "control_response",
		"response": map[string]any{
			"subtype":    "success",
			"request_id": requestID,
			"response": map[string]any{
				"behavior":     "allow",
				"updatedInput": updatedInput,
			},
		},
	}
}

func extractClaudeToolResultText(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var sb strings.Builder
		for _, p := range parts {
			if p.Text != "" {
				if sb.Len() > 0 {
					sb.WriteByte('\n')
				}
				sb.WriteString(p.Text)
			}
		}
		return sb.String()
	}
	return trimmed
}

func extractClaudeLocalCommandOutput(raw, tag string) string {
	openTag := "<" + tag + ">"
	closeTag := "</" + tag + ">"
	start := strings.Index(raw, openTag)
	if start < 0 {
		return ""
	}
	rest := raw[start+len(openTag):]
	end := strings.Index(rest, closeTag)
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(rest[:end])
}
