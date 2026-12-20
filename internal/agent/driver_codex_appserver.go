package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"sync"
)

func (r *SessionRunner) runCodexDriver(ctx context.Context, ds *driverSession) {
	resolvedBin, err := resolveProviderBin("codex")
	if err != nil {
		ds.emitStderr("failed", `Provider CLI "codex" is not installed on this agent host. Install "codex" on the host or choose the 'shell' provider.`)
		return
	}

	ds.emitSystem("running", fmt.Sprintf("Starting codex session in %s", ds.workDir), map[string]any{
		"provider":         "codex",
		"model":            sanitizeModelName(ds.params.Model),
		"reasoning_effort": sanitizeReasoningEffort(ds.params.ReasoningEffort),
		"permission_mode":  ds.params.PermissionMode,
		"protocol":         "app-server",
	})

	cmd := exec.CommandContext(ctx, resolvedBin, "app-server")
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

	runErr := runCodexAppServerOnIO(ctx, ds, stdout, stdin)
	_ = stdin.Close()
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	stderrWG.Wait()
	_ = cmd.Wait()

	if runErr == nil {
		return
	}
	if errors.Is(runErr, context.Canceled) || ctx.Err() != nil {
		ds.emitSystem("cancelled", "Session cancelled by user.", nil)
		return
	}
	if IsProviderAuthError("codex", runErr.Error()+"\n"+ds.stderrSample()) {
		ds.emitAuthRequired("codex", "codex のログインエラーが発生しました。UIから認証を完了して再実行してください。")
	}
	ds.emitSystem("failed", fmt.Sprintf("codex app-server session failed: %v", runErr), nil)
}

type codexPolicies struct {
	approvalPolicy    string
	approvalsReviewer string
	sandboxMode       string
	sandboxPolicy     map[string]any
}

func mapCodexPolicies(permMode string) codexPolicies {
	switch strings.ToLower(strings.TrimSpace(permMode)) {
	case "bypass":
		return codexPolicies{
			approvalPolicy:    "never",
			approvalsReviewer: "user",
			sandboxMode:       "danger-full-access",
			sandboxPolicy:     map[string]any{"type": "dangerFullAccess"},
		}
	case "approve-for-me":
		return codexPolicies{
			approvalPolicy:    "on-request",
			approvalsReviewer: "auto_review",
			sandboxMode:       "workspace-write",
			sandboxPolicy:     map[string]any{"type": "workspaceWrite"},
		}
	case "read-only":
		return codexPolicies{
			approvalPolicy:    "on-request",
			approvalsReviewer: "user",
			sandboxMode:       "read-only",
			sandboxPolicy:     map[string]any{"type": "readOnly"},
		}
	default:
		// default / workspace-write: interactive approvals routed directly to Vibe Planet UI
		return codexPolicies{
			approvalPolicy:    "on-request",
			approvalsReviewer: "user",
			sandboxMode:       "workspace-write",
			sandboxPolicy:     map[string]any{"type": "workspaceWrite"},
		}
	}
}

type codexTurnOutcome struct {
	status string
	errMsg string
}

func runCodexAppServerOnIO(ctx context.Context, ds *driverSession, r io.Reader, w io.Writer) error {
	var (
		stateMu          sync.Mutex
		threadID         string
		turnID           string
		streamedMsgItems = make(map[string]bool)
	)
	turnDoneCh := make(chan codexTurnOutcome, 1)
	signalTurnDone := func(out codexTurnOutcome) {
		select {
		case turnDoneCh <- out:
		default:
		}
	}

	handleNotification := func(method string, params json.RawMessage) {
		switch method {
		case "thread/started":
			var p struct {
				Thread struct {
					ID string `json:"id"`
				} `json:"thread"`
			}
			if json.Unmarshal(params, &p) == nil && p.Thread.ID != "" {
				ds.emitExternalSessionID(p.Thread.ID)
			}

		case "item/agentMessage/delta":
			var p struct {
				ItemID string `json:"itemId"`
				Delta  string `json:"delta"`
			}
			if json.Unmarshal(params, &p) == nil && p.Delta != "" {
				if p.ItemID != "" {
					stateMu.Lock()
					streamedMsgItems[p.ItemID] = true
					stateMu.Unlock()
				}
				ds.emitTextDelta(p.Delta)
			}

		case "item/reasoning/textDelta", "item/reasoning/summaryTextDelta":
			var p struct {
				Delta string `json:"delta"`
			}
			if json.Unmarshal(params, &p) == nil && p.Delta != "" {
				ds.emitThinkingDelta(p.Delta)
			}

		case "item/started":
			var p struct {
				Item map[string]any `json:"item"`
			}
			if json.Unmarshal(params, &p) != nil || p.Item == nil {
				return
			}
			itemType, _ := p.Item["type"].(string)
			switch itemType {
			case "commandExecution":
				cmdStr := firstStringField(p.Item, "command")
				if cmdStr == "" {
					if arr, ok := p.Item["command"].([]any); ok {
						parts := make([]string, 0, len(arr))
						for _, a := range arr {
							if s, ok := a.(string); ok {
								parts = append(parts, s)
							}
						}
						cmdStr = strings.Join(parts, " ")
					}
				}
				ds.emitToolCall("command", firstNonEmpty(cmdStr, "commandExecution"), nil)
			case "fileChange":
				summary := summarizeCodexFileChanges(p.Item)
				var extra map[string]any
				if paths := extractToolInputPathsFromMap(p.Item); len(paths) > 0 {
					extra = map[string]any{"paths": paths}
				}
				ds.emitToolCall("file_change", summary, extra)
			case "mcpToolCall":
				tool := firstNonEmpty(firstStringField(p.Item, "tool", "name"), "mcp")
				rawArgs, _ := json.Marshal(p.Item["arguments"])
				ds.emitToolCall(tool, formatRawJSONPreview(rawArgs, tool), nil)
			case "webSearch":
				ds.emitToolCall("web_search", firstNonEmpty(firstStringField(p.Item, "query"), "web_search"), nil)
			}

		case "item/completed":
			var p struct {
				Item map[string]any `json:"item"`
			}
			if json.Unmarshal(params, &p) != nil || p.Item == nil {
				return
			}
			itemType, _ := p.Item["type"].(string)
			itemID, _ := p.Item["id"].(string)
			switch itemType {
			case "agentMessage":
				stateMu.Lock()
				already := itemID != "" && streamedMsgItems[itemID]
				stateMu.Unlock()
				if !already {
					if txt := firstStringField(p.Item, "text"); txt != "" {
						ds.emitMessage("assistant_message", txt)
					}
				}
			case "commandExecution":
				out := firstStringField(p.Item, "aggregatedOutput", "output")
				isErr := false
				if st, _ := p.Item["status"].(string); st == "failed" || st == "declined" {
					isErr = true
				}
				if code, ok := p.Item["exitCode"].(float64); ok && int(code) != 0 {
					isErr = true
					if out == "" {
						out = fmt.Sprintf("exit code %d", int(code))
					}
				}
				if out != "" {
					if len(out) > 4000 {
						out = out[:4000] + "\n…"
					}
					ds.emitToolResult("command", out, isErr)
				}
			case "fileChange":
				st, _ := p.Item["status"].(string)
				summary := summarizeCodexFileChanges(p.Item)
				ds.emitToolResult("file_change", firstNonEmpty(summary, st), st == "failed" || st == "declined")
			case "mcpToolCall":
				tool := firstNonEmpty(firstStringField(p.Item, "tool", "name"), "mcp")
				rawRes, _ := json.Marshal(p.Item["result"])
				st, _ := p.Item["status"].(string)
				ds.emitToolResult(tool, formatRawJSONPreview(rawRes, st), st == "failed")
			case "exitedReviewMode":
				if rev := firstStringField(p.Item, "review"); rev != "" {
					ds.emitMessage("assistant_message", rev)
				}
			case "plan":
				if txt := firstStringField(p.Item, "text"); txt != "" {
					ds.emitMessage("assistant_message", txt)
				}
			case "contextCompaction":
				ds.emitSystem("", "Codex thread context compacted.", nil)
			}

		case "turn/completed":
			var p struct {
				Turn struct {
					Status string `json:"status"`
					Error  *struct {
						Message string `json:"message"`
					} `json:"error,omitempty"`
				} `json:"turn"`
			}
			if json.Unmarshal(params, &p) == nil {
				errMsg := ""
				if p.Turn.Error != nil {
					errMsg = p.Turn.Error.Message
				}
				signalTurnDone(codexTurnOutcome{status: p.Turn.Status, errMsg: errMsg})
			} else {
				signalTurnDone(codexTurnOutcome{status: "completed"})
			}

		case "error":
			var p struct {
				WillRetry bool `json:"willRetry"`
				Error     struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal(params, &p) == nil && p.Error.Message != "" {
				ds.appendStderrSample(p.Error.Message)
				if !p.WillRetry {
					ds.emitStderr("", p.Error.Message)
				}
			}
		}
	}

	handleRequest := func(_ context.Context, method string, params json.RawMessage) (any, *rpcError) {
		switch method {
		case "item/commandExecution/requestApproval":
			return handleCodexCommandApproval(ctx, ds, params), nil
		case "item/fileChange/requestApproval":
			return handleCodexFileChangeApproval(ctx, ds, params), nil
		case "item/permissions/requestApproval":
			return handleCodexPermissionsApproval(ctx, ds, params), nil
		case "item/tool/requestUserInput":
			return handleCodexUserInputRequest(ctx, ds, params), nil
		default:
			return nil, &rpcError{Code: -32601, Message: "unsupported server request: " + method}
		}
	}

	conn := newJSONRPCConn(r, w, handleNotification, handleRequest)

	// 1. Initialize handshake
	if err := conn.Call(ctx, "initialize", map[string]any{
		"clientInfo": map[string]any{
			"name":    "vibe-planet",
			"version": "1.0.0",
		},
	}, nil); err != nil {
		return fmt.Errorf("codex initialize: %w", err)
	}
	if err := conn.Notify("initialized", map[string]any{}); err != nil {
		return fmt.Errorf("codex initialized notify: %w", err)
	}

	// 2. Start or resume thread
	pol := mapCodexPolicies(ds.params.PermissionMode)
	threadParams := map[string]any{
		"cwd":               ds.workDir,
		"approvalPolicy":    pol.approvalPolicy,
		"approvalsReviewer": pol.approvalsReviewer,
		"sandbox":           pol.sandboxMode,
	}
	if m := sanitizeModelName(ds.params.Model); m != "" {
		threadParams["model"] = m
	}

	var threadRes struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	extID := sanitizeExternalSessionID(ds.params.ExternalSessionID)
	var threadErr error
	if extID != "" {
		resumeParams := make(map[string]any, len(threadParams)+1)
		for k, v := range threadParams {
			resumeParams[k] = v
		}
		resumeParams["threadId"] = extID
		threadErr = conn.Call(ctx, "thread/resume", resumeParams, &threadRes)
		if threadErr != nil {
			// Fallback to starting a fresh thread if the old thread is missing/corrupted
			threadErr = conn.Call(ctx, "thread/start", threadParams, &threadRes)
		}
	} else {
		threadErr = conn.Call(ctx, "thread/start", threadParams, &threadRes)
	}
	if threadErr != nil {
		return fmt.Errorf("codex open thread: %w", threadErr)
	}

	stateMu.Lock()
	threadID = firstNonEmpty(threadRes.Thread.ID, extID)
	stateMu.Unlock()
	if threadID != "" {
		ds.emitExternalSessionID(threadID)
	}

	// 3. Dispatch native Codex slash commands (/compact, /review, /prompts:<name>) or standard turn/start
	rawPrompt := strings.TrimSpace(ds.params.Prompt)
	cmdName, cmdArgs := parseLeadingSlashCommand(rawPrompt)
	handledSpecialTurn := false

	switch strings.ToLower(cmdName) {
	case "compact":
		ds.emitSystem("", "Compacting Codex thread context...", nil)
		if err := conn.Call(ctx, "thread/compact/start", map[string]any{
			"threadId": threadID,
		}, nil); err != nil {
			return fmt.Errorf("codex thread/compact/start: %w", err)
		}
		handledSpecialTurn = true

	case "review":
		target := parseCodexReviewTarget(cmdArgs)
		var revRes struct {
			Turn struct {
				ID string `json:"id"`
			} `json:"turn"`
		}
		if err := conn.Call(ctx, "review/start", map[string]any{
			"threadId": threadID,
			"target":   target,
			"delivery": "inline",
		}, &revRes); err != nil {
			return fmt.Errorf("codex review/start: %w", err)
		}
		stateMu.Lock()
		turnID = revRes.Turn.ID
		stateMu.Unlock()
		handledSpecialTurn = true
	}

	if !handledSpecialTurn {
		promptForTurn := ds.params.Prompt
		if strings.HasPrefix(strings.ToLower(cmdName), "prompts:") {
			promptName := strings.TrimSpace(cmdName[len("prompts:"):])
			if expanded, ok := expandCodexCustomPrompt("", promptName, cmdArgs); ok {
				promptForTurn = expanded
			}
		}

		// Build turn input (text + optional resolved $skills + localImage attachments)
		effectivePrompt, imagePaths := buildPromptWithAttachmentNotes(promptForTurn, ds.attachments)
		inputs := []map[string]any{
			{"type": "text", "text": effectivePrompt},
		}

		if skillRefs := extractCodexDollarSkills(promptForTurn); len(skillRefs) > 0 {
			if availSkills, serr := fetchCodexSkillsRPC(ctx, conn, ds.workDir); serr == nil && len(availSkills) > 0 {
				byLower := make(map[string]struct{ name, path string }, len(availSkills))
				for _, sk := range availSkills {
					if sk.Name != "" && sk.Path != "" {
						byLower[strings.ToLower(sk.Name)] = struct{ name, path string }{name: sk.Name, path: sk.Path}
					}
				}
				seenSkill := make(map[string]bool)
				for _, ref := range skillRefs {
					key := strings.ToLower(ref)
					if seenSkill[key] {
						continue
					}
					if sk, ok := byLower[key]; ok {
						seenSkill[key] = true
						inputs = append(inputs, map[string]any{
							"type": "skill",
							"name": sk.name,
							"path": sk.path,
						})
					}
				}
			}
		}

		for _, img := range imagePaths {
			inputs = append(inputs, map[string]any{
				"type": "localImage",
				"path": img,
			})
		}

		turnParams := map[string]any{
			"threadId":          threadID,
			"input":             inputs,
			"cwd":               ds.workDir,
			"approvalPolicy":    pol.approvalPolicy,
			"approvalsReviewer": pol.approvalsReviewer,
			"sandboxPolicy":     pol.sandboxPolicy,
		}
		if m := sanitizeModelName(ds.params.Model); m != "" {
			turnParams["model"] = m
		}
		if e := sanitizeReasoningEffort(ds.params.ReasoningEffort); e != "" {
			turnParams["effort"] = e
		}

		var turnRes struct {
			Turn struct {
				ID string `json:"id"`
			} `json:"turn"`
		}
		if err := conn.Call(ctx, "turn/start", turnParams, &turnRes); err != nil {
			return fmt.Errorf("codex turn/start: %w", err)
		}
		stateMu.Lock()
		turnID = turnRes.Turn.ID
		stateMu.Unlock()
	}

	// 4. Wait for turn/completed, connection close, or cancellation
	finishTurn := func(out codexTurnOutcome) error {
		switch out.status {
		case "interrupted":
			ds.emitSystem("cancelled", "Session cancelled.", nil)
			return nil
		case "failed":
			if out.errMsg != "" {
				ds.appendStderrSample(out.errMsg)
				return errors.New(out.errMsg)
			}
			return errors.New("codex turn failed")
		default:
			ds.emitSystem("completed", "codex session completed cleanly.", nil)
			return nil
		}
	}

	select {
	case out := <-turnDoneCh:
		return finishTurn(out)
	case <-ctx.Done():
		stateMu.Lock()
		tid, trid := threadID, turnID
		stateMu.Unlock()
		if tid != "" && trid != "" {
			_ = conn.Notify("turn/interrupt", map[string]any{"threadId": tid, "turnId": trid})
		}
		return ctx.Err()
	case <-conn.done:
		select {
		case out := <-turnDoneCh:
			return finishTurn(out)
		default:
			return errors.New("codex app-server closed unexpectedly before turn completed")
		}
	}
}

func codexStandardApprovalOptions() []permissionOption {
	return []permissionOption{
		{ID: "accept", Label: "許可 (1回)", Kind: "allow_once"},
		{ID: "acceptForSession", Label: "セッション中許可", Kind: "allow_always"},
		{ID: "decline", Label: "拒否", Kind: "deny"},
	}
}

func mapCodexDecision(dec permissionDecision) string {
	if !dec.Approved || dec.Decision == "deny" {
		return "decline"
	}
	if dec.OptionID == "accept" || dec.OptionID == "acceptForSession" || dec.OptionID == "decline" {
		return dec.OptionID
	}
	if dec.Decision == "allow_always" {
		return "acceptForSession"
	}
	return "accept"
}

func handleCodexCommandApproval(ctx context.Context, ds *driverSession, raw json.RawMessage) map[string]any {
	var req struct {
		Command string `json:"command"`
		CWD     string `json:"cwd"`
		Reason  string `json:"reason"`
	}
	_ = json.Unmarshal(raw, &req)

	body := firstNonEmpty(req.Command, "(command execution)")
	if req.Reason != "" {
		body = req.Reason + "\n\n" + body
	}
	dec, err := ds.requestPermission(ctx, permissionPrompt{
		Tool:    "codex:command",
		Title:   "コマンド実行の承認",
		Command: req.Command,
		Prompt:  body,
		WorkDir: firstNonEmpty(req.CWD, ds.workDir),
		Options: codexStandardApprovalOptions(),
	})
	if err != nil {
		return map[string]any{"decision": "decline"}
	}
	return map[string]any{"decision": mapCodexDecision(dec)}
}

func handleCodexFileChangeApproval(ctx context.Context, ds *driverSession, raw json.RawMessage) map[string]any {
	var req struct {
		Reason    string `json:"reason"`
		GrantRoot string `json:"grantRoot"`
	}
	_ = json.Unmarshal(raw, &req)

	body := firstNonEmpty(req.Reason, req.GrantRoot, "ファイル変更の適用を許可しますか？")
	if req.Reason != "" && req.GrantRoot != "" {
		body = fmt.Sprintf("%s\n対象ディレクトリ: %s", req.Reason, req.GrantRoot)
	}
	dec, err := ds.requestPermission(ctx, permissionPrompt{
		Tool:    "codex:file_change",
		Title:   "ファイル変更の承認",
		Command: firstNonEmpty(req.GrantRoot, "file change"),
		Prompt:  body,
		WorkDir: firstNonEmpty(req.GrantRoot, ds.workDir),
		Options: codexStandardApprovalOptions(),
	})
	if err != nil {
		return map[string]any{"decision": "decline"}
	}
	return map[string]any{"decision": mapCodexDecision(dec)}
}

func handleCodexPermissionsApproval(ctx context.Context, ds *driverSession, raw json.RawMessage) map[string]any {
	var req struct {
		Reason      string          `json:"reason"`
		Permissions json.RawMessage `json:"permissions"`
	}
	_ = json.Unmarshal(raw, &req)

	permPreview := formatRawJSONPreview(req.Permissions, "additional permissions")
	body := permPreview
	if req.Reason != "" {
		body = req.Reason + "\n\n" + permPreview
	}
	dec, err := ds.requestPermission(ctx, permissionPrompt{
		Tool:    "codex:permissions",
		Title:   "追加権限の承認",
		Command: permPreview,
		Prompt:  body,
		WorkDir: ds.workDir,
		Options: codexStandardApprovalOptions(),
	})
	if err != nil || !dec.Approved {
		return map[string]any{"permissions": map[string]any{}, "scope": "turn"}
	}
	scope := "turn"
	if dec.Decision == "allow_always" || dec.OptionID == "acceptForSession" {
		scope = "session"
	}
	var granted any
	if json.Unmarshal(req.Permissions, &granted) != nil || granted == nil {
		granted = map[string]any{}
	}
	return map[string]any{"permissions": granted, "scope": scope}
}

func handleCodexUserInputRequest(ctx context.Context, ds *driverSession, raw json.RawMessage) map[string]any {
	var req struct {
		Questions []struct {
			ID       string `json:"id"`
			Header   string `json:"header"`
			Question string `json:"question"`
			IsOther  bool   `json:"isOther"`
			IsSecret bool   `json:"isSecret"`
			Options  []struct {
				Label       string `json:"label"`
				Description string `json:"description"`
			} `json:"options"`
		} `json:"questions"`
	}
	if json.Unmarshal(raw, &req) != nil || len(req.Questions) == 0 {
		return map[string]any{"answers": map[string]any{}}
	}

	uiQuestions := make([]elicitationQuestion, 0, len(req.Questions))
	for i, q := range req.Questions {
		key := firstNonEmpty(strings.TrimSpace(q.ID), fmt.Sprintf("q%d", i))
		otherKey := ""
		if q.IsOther || len(q.Options) == 0 {
			otherKey = key + "_other"
		}
		eq := elicitationQuestion{
			Key:         key,
			Question:    firstNonEmpty(strings.TrimSpace(q.Question), strings.TrimSpace(q.Header), key),
			Description: strings.TrimSpace(q.Header),
			MultiSelect: false,
			AllowOther:  q.IsOther || len(q.Options) == 0,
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
		Tool:        "request_user_input",
		Title:       "Codex からの確認質問",
		Prompt:      uiQuestions[0].Question,
		WorkDir:     ds.workDir,
		RequestKind: "question",
		Questions:   uiQuestions,
	})
	if err != nil || !dec.Approved || dec.Decision == "deny" {
		return map[string]any{"answers": map[string]any{}}
	}

	norm := normalizeElicitationAnswers(dec.Answers, uiQuestions)
	outAnswers := make(map[string]any, len(uiQuestions))
	for _, eq := range uiQuestions {
		var vals []string
		switch v := norm[eq.Key].(type) {
		case string:
			if strings.TrimSpace(v) != "" {
				vals = append(vals, strings.TrimSpace(v))
			}
		case []string:
			vals = append(vals, v...)
		}
		if eq.OtherKey != "" {
			if extra, ok := norm[eq.OtherKey].(string); ok && strings.TrimSpace(extra) != "" {
				vals = append(vals, strings.TrimSpace(extra))
			}
		}
		if len(vals) > 0 {
			outAnswers[eq.Key] = map[string]any{"answers": vals}
		}
	}
	return map[string]any{"answers": outAnswers}
}

func summarizeCodexFileChanges(item map[string]any) string {
	changes, ok := item["changes"].([]any)
	if !ok || len(changes) == 0 {
		return "file change"
	}
	paths := make([]string, 0, len(changes))
	for _, ch := range changes {
		if m, ok := ch.(map[string]any); ok {
			if p := firstStringField(m, "path"); p != "" {
				paths = append(paths, p)
			}
		}
	}
	if len(paths) == 0 {
		return fmt.Sprintf("%d file(s)", len(changes))
	}
	return strings.Join(paths, "\n")
}

func parseLeadingSlashCommand(prompt string) (name string, args string) {
	trimmed := strings.TrimSpace(prompt)
	if !strings.HasPrefix(trimmed, "/") {
		return "", ""
	}
	rest := trimmed[1:]
	idx := strings.IndexAny(rest, " \t\r\n")
	if idx < 0 {
		name = rest
	} else {
		name = rest[:idx]
		args = strings.TrimSpace(rest[idx+1:])
	}
	if name == "" || strings.Contains(name, "/") {
		return "", ""
	}
	return name, args
}

func parseCodexReviewTarget(rawArgs string) map[string]any {
	args := strings.TrimSpace(rawArgs)
	if args == "" || strings.EqualFold(args, "uncommitted") {
		return map[string]any{"type": "uncommittedChanges"}
	}
	fields := strings.Fields(args)
	if len(fields) >= 2 && strings.EqualFold(fields[0], "base") {
		return map[string]any{
			"type":   "baseBranch",
			"branch": strings.TrimSpace(strings.Join(fields[1:], " ")),
		}
	}
	if len(fields) >= 2 && strings.EqualFold(fields[0], "commit") {
		return map[string]any{
			"type": "commit",
			"sha":  fields[1],
		}
	}
	return map[string]any{
		"type":         "custom",
		"instructions": args,
	}
}

var codexDollarSkillRe = regexp.MustCompile(`(?:^|[\s(\[「])\$([a-zA-Z0-9][a-zA-Z0-9._:-]{0,63})`)

func extractCodexDollarSkills(prompt string) []string {
	matches := codexDollarSkillRe.FindAllStringSubmatch(prompt, -1)
	if len(matches) == 0 {
		return nil
	}
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		if len(m) >= 2 && m[1] != "" {
			out = append(out, m[1])
		}
	}
	return out
}
