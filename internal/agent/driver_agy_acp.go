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
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/elda27/vibe-planet/internal/hub"
)

var (
	errACPAuthRequired = errors.New("acp authentication required")

	// Timeouts for ACP handshake/setup calls so a wedged CLI process cannot leave
	// a session permanently stuck in "running" state. Overridable in unit tests.
	agyACPInitTimeout   = 30 * time.Second
	agyACPOpenTimeout   = 90 * time.Second
	agyACPConfigTimeout = 15 * time.Second
	agyACPWaitDelay     = 3 * time.Second
)

func (r *SessionRunner) runAgyDriver(ctx context.Context, ds *driverSession) {
	resolvedBin, err := resolveProviderBin("agy")
	if err != nil {
		ds.emitStderr("failed", `Provider CLI "agy" is not installed on this agent host. Install "agy" on the host or choose the 'shell' provider.`)
		return
	}

	ds.emitSystem("running", fmt.Sprintf("Starting agy session in %s", ds.workDir), map[string]any{
		"provider":         "agy",
		"model":            sanitizeModelName(ds.params.Model),
		"reasoning_effort": sanitizeReasoningEffort(ds.params.ReasoningEffort),
		"permission_mode":  ds.params.PermissionMode,
		"protocol":         "acp",
	})

	acpErr := runAgyACP(ctx, ds, resolvedBin)
	if acpErr == nil {
		return
	}
	if errors.Is(acpErr, context.Canceled) || ctx.Err() != nil {
		ds.emitSystem("cancelled", "Session cancelled by user.", nil)
		return
	}
	if errors.Is(acpErr, errACPAuthRequired) {
		// Headless fallback: user may have authenticated CLI (`agy login`) without `agy acp --login`.
		// Automatically fall back to `agy -p --output-format stream-json` so chats still succeed
		// while surfacing how to enable full interactive ACP tool approval.
		ds.emitSystem("", "ACP未認証のため agy stream-json モードへフォールバックします（途中ツール承認を有効にするには `agy acp --login` を実行してください）。", nil)
		runAgyStreamJSON(ctx, ds, resolvedBin)
		return
	}

	if IsProviderAuthError("agy", acpErr.Error()+"\n"+ds.stderrSample()) {
		ds.emitAuthRequired("agy", "agy のログインエラーが発生しました。UIから認証を完了して再実行してください。")
	}
	ds.emitSystem("failed", fmt.Sprintf("agy ACP session failed: %v", acpErr), nil)
}

func runAgyACP(ctx context.Context, ds *driverSession, resolvedBin string) error {
	args := []string{"acp", "--stdio"}
	if ds.attachmentsDir != "" {
		args = append(args, "--add-dir", ds.attachmentsDir)
	}
	if strings.EqualFold(strings.TrimSpace(ds.params.PermissionMode), "bypass") {
		args = append(args, "--dangerously-skip-permissions")
	}

	cmd := exec.CommandContext(ctx, resolvedBin, args...)
	cmd.Dir = ds.workDir
	cmd.Env = SanitizedEnv(ds.workDir)
	hideSubprocessWindow(cmd)
	configureSubprocessGroup(cmd)
	cmd.WaitDelay = agyACPWaitDelay

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderrWriter := newLineCallbackWriter(func(line string) {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			ds.appendStderrSample(trimmed)
		}
	})
	cmd.Stderr = stderrWriter

	if err := cmd.Start(); err != nil {
		return err
	}

	runErr := runAgyACPOnIO(ctx, ds, stdout, stdin, cmd.Env)
	_ = stdin.Close()
	_ = killSubprocessTree(cmd)
	_ = cmd.Wait()
	stderrWriter.Flush()
	return runErr
}

type acpSessionMode struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type acpSessionResult struct {
	SessionID string `json:"sessionId"`
	Modes     *struct {
		CurrentModeID  string           `json:"currentModeId"`
		AvailableModes []acpSessionMode `json:"availableModes"`
	} `json:"modes,omitempty"`
}

func runAgyACPOnIO(ctx context.Context, ds *driverSession, r io.Reader, w io.Writer, env []string) error {
	var (
		sessionMu sync.Mutex
		sessionID string
	)

	handleNotification := func(method string, params json.RawMessage) {
		if method != "session/update" {
			return
		}
		handleAgyACPUpdate(ds, params)
	}

	reqCtx, reqCancel := context.WithCancel(ctx)
	defer reqCancel()

	handleRequest := func(_ context.Context, method string, params json.RawMessage) (any, *rpcError) {
		switch method {
		case "session/request_permission":
			return handleAgyACPPermission(reqCtx, ds, params), nil
		case "elicitation/create":
			return handleAgyACPElicitation(reqCtx, ds, params), nil
		default:
			return nil, &rpcError{Code: -32601, Message: "unsupported client method: " + method}
		}
	}

	conn := newJSONRPCConn(r, w, handleNotification, handleRequest)

	// 1. Initialize handshake
	var initRes struct {
		ProtocolVersion int `json:"protocolVersion"`
		AuthMethods     []struct {
			ID string `json:"id"`
		} `json:"authMethods"`
	}
	initCtx, initCancel := context.WithTimeout(ctx, agyACPInitTimeout)
	initErr := conn.Call(initCtx, "initialize", map[string]any{
		"protocolVersion": 1,
		"clientCapabilities": map[string]any{
			"elicitation": map[string]any{
				"form": map[string]any{},
			},
		},
		"clientInfo": map[string]any{
			"name":    "vibe-planet",
			"version": "1.0.0",
		},
	}, &initRes)
	initCancel()
	if initErr != nil {
		return fmt.Errorf("acp initialize: %w", initErr)
	}

	// 2. Open or resume ACP session
	openSession := func() (acpSessionResult, error) {
		openCtx, openCancel := context.WithTimeout(ctx, agyACPOpenTimeout)
		defer openCancel()
		var res acpSessionResult
		extID := sanitizeExternalSessionID(ds.params.ExternalSessionID)
		if extID != "" {
			if err := conn.Call(openCtx, "session/resume", map[string]any{
				"sessionId":  extID,
				"cwd":        ds.workDir,
				"mcpServers": []any{},
			}, &res); err == nil {
				if res.SessionID == "" {
					res.SessionID = extID
				}
				return res, nil
			} else if isACPAuthError(err) {
				return res, err
			}
			if err := conn.Call(openCtx, "session/load", map[string]any{
				"sessionId":  extID,
				"cwd":        ds.workDir,
				"mcpServers": []any{},
			}, &res); err == nil {
				if res.SessionID == "" {
					res.SessionID = extID
				}
				return res, nil
			} else if isACPAuthError(err) {
				return res, err
			}
		}
		err := conn.Call(openCtx, "session/new", map[string]any{
			"cwd":        ds.workDir,
			"mcpServers": []any{},
		}, &res)
		return res, err
	}

	sessRes, err := openSession()
	if err != nil && isACPAuthError(err) {
		methodID := pickACPAuthMethod(env, initRes.AuthMethods)
		if methodID != "" {
			authCtx, authCancel := context.WithTimeout(ctx, agyACPInitTimeout)
			authErr := conn.Call(authCtx, "authenticate", map[string]any{"methodId": methodID}, nil)
			authCancel()
			if authErr == nil {
				sessRes, err = openSession()
			} else {
				return errACPAuthRequired
			}
		} else {
			return errACPAuthRequired
		}
	}
	if err != nil {
		if isACPAuthError(err) {
			return errACPAuthRequired
		}
		return fmt.Errorf("acp open session: %w", err)
	}

	sessionMu.Lock()
	sessionID = sessRes.SessionID
	sessionMu.Unlock()

	if sessionID != "" {
		ds.emitExternalSessionID(sessionID)
	}

	// 3. Apply permission mode, model, and reasoning effort (best-effort with bounded timeouts)
	callConfig := func(method string, params map[string]any) error {
		cfgCtx, cfgCancel := context.WithTimeout(ctx, agyACPConfigTimeout)
		defer cfgCancel()
		return conn.Call(cfgCtx, method, params, nil)
	}
	if modeID := mapAgyACPMode(ds.params.PermissionMode, sessRes.Modes); modeID != "" && sessionID != "" {
		_ = callConfig("session/set_mode", map[string]any{
			"sessionId": sessionID,
			"modeId":    modeID,
		})
	}
	modelID := sanitizeModelName(ds.params.Model)
	effort := sanitizeReasoningEffort(ds.params.ReasoningEffort)
	if modelID != "" && effort == "" {
		if baseID, parsedEffort := hub.SplitAgyModelAndEffort(modelID); parsedEffort != "" {
			modelID = sanitizeModelName(baseID)
			effort = sanitizeReasoningEffort(parsedEffort)
		}
	}
	if sessionID != "" {
		modelSetViaConfig := false
		if modelID != "" {
			if err := callConfig("session/set_config_option", map[string]any{
				"sessionId": sessionID,
				"configId":  "model",
				"value":     modelID,
			}); err == nil {
				modelSetViaConfig = true
			} else {
				fallbackModel := modelID
				if effort != "" {
					fallbackModel = modelID + "-" + effort
				}
				_ = callConfig("session/set_model", map[string]any{
					"sessionId": sessionID,
					"modelId":   fallbackModel,
				})
			}
		}
		if effort != "" {
			if err := callConfig("session/set_config_option", map[string]any{
				"sessionId": sessionID,
				"configId":  "thought_level",
				"value":     effort,
			}); err != nil && !modelSetViaConfig && modelID != "" {
				_ = callConfig("session/set_model", map[string]any{
					"sessionId": sessionID,
					"modelId":   modelID + "-" + effort,
				})
			}
		}
	}

	// Watch context cancellation and issue ACP session/cancel
	cancelDone := make(chan struct{})
	defer close(cancelDone)
	go func() {
		select {
		case <-ctx.Done():
			sessionMu.Lock()
			sid := sessionID
			sessionMu.Unlock()
			if sid != "" {
				_ = conn.Notify("session/cancel", map[string]any{"sessionId": sid})
			}
		case <-cancelDone:
		}
	}()

	// 4. Build prompt content blocks (text + inline base64 images)
	effectivePrompt, _ := buildPromptWithAttachmentNotes(ds.params.Prompt, ds.attachments)
	promptBlocks := []map[string]any{
		{"type": "text", "text": effectivePrompt},
	}
	for _, att := range ds.attachments {
		if strings.HasPrefix(strings.ToLower(att.MimeType), "image/") {
			if data, rerr := os.ReadFile(att.Path); rerr == nil && len(data) <= 4<<20 {
				promptBlocks = append(promptBlocks, map[string]any{
					"type":     "image",
					"mimeType": att.MimeType,
					"data":     base64.StdEncoding.EncodeToString(data),
				})
			}
		}
	}

	var promptRes struct {
		StopReason string `json:"stopReason"`
	}
	if err := conn.Call(ctx, "session/prompt", map[string]any{
		"sessionId": sessionID,
		"prompt":    promptBlocks,
	}, &promptRes); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if isACPAuthError(err) {
			return errACPAuthRequired
		}
		return fmt.Errorf("acp prompt: %w", err)
	}

	if promptRes.StopReason == "cancelled" {
		ds.emitSystem("cancelled", "Session cancelled.", nil)
		return nil
	}
	ds.emitSystem("completed", "agy session completed cleanly.", nil)
	return nil
}

func isACPAuthError(err error) bool {
	if err == nil {
		return false
	}
	var re *rpcError
	if errors.As(err, &re) {
		if re.Code == -32000 {
			return true
		}
		lower := strings.ToLower(re.Message)
		if strings.Contains(lower, "authentication required") || strings.Contains(lower, "no browser is available") {
			return true
		}
	}
	return IsProviderAuthError("agy", err.Error())
}

func pickACPAuthMethod(env []string, methods []struct {
	ID string `json:"id"`
}) string {
	hasGeminiKey := false
	for _, kv := range env {
		if strings.HasPrefix(kv, "GEMINI_API_KEY=") && len(kv) > len("GEMINI_API_KEY=") {
			hasGeminiKey = true
			break
		}
	}
	if hasGeminiKey {
		for _, m := range methods {
			if m.ID == "gemini-api-key" {
				return m.ID
			}
		}
	}
	for _, m := range methods {
		if m.ID == "oauth-personal" {
			return m.ID
		}
	}
	if len(methods) > 0 {
		return methods[0].ID
	}
	return ""
}

func mapAgyACPMode(permMode string, modes *struct {
	CurrentModeID  string           `json:"currentModeId"`
	AvailableModes []acpSessionMode `json:"availableModes"`
}) string {
	want := strings.ToLower(strings.TrimSpace(permMode))
	if want == "" || want == "default" {
		return ""
	}
	candidates := []string{want}
	switch want {
	case "accept-edits", "acceptedits":
		candidates = []string{"accept-edits", "acceptEdits", "edit"}
	case "auto":
		candidates = []string{"auto"}
	case "plan":
		candidates = []string{"plan"}
	case "bypass":
		candidates = []string{"bypass", "yolo", "auto"}
	}
	if modes != nil && len(modes.AvailableModes) > 0 {
		for _, cand := range candidates {
			for _, avail := range modes.AvailableModes {
				if strings.EqualFold(avail.ID, cand) {
					return avail.ID
				}
			}
		}
		return ""
	}
	return candidates[0]
}

func handleAgyACPUpdate(ds *driverSession, raw json.RawMessage) {
	var env struct {
		SessionID string          `json:"sessionId"`
		Update    json.RawMessage `json:"update"`
	}
	if json.Unmarshal(raw, &env) != nil {
		return
	}
	if env.SessionID != "" {
		ds.emitExternalSessionID(env.SessionID)
	}
	if len(env.Update) == 0 {
		return
	}
	var upd struct {
		SessionUpdate string `json:"sessionUpdate"`
		Content       *struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content,omitempty"`
		ToolCallID string          `json:"toolCallId,omitempty"`
		Title      string          `json:"title,omitempty"`
		Kind       string          `json:"kind,omitempty"`
		Status     string          `json:"status,omitempty"`
		RawInput   json.RawMessage `json:"rawInput,omitempty"`
		RawOutput  json.RawMessage `json:"rawOutput,omitempty"`
		Locations  []struct {
			Path string `json:"path,omitempty"`
		} `json:"locations,omitempty"`
	}
	if json.Unmarshal(env.Update, &upd) != nil {
		return
	}

	switch upd.SessionUpdate {
	case "agent_message_chunk":
		if upd.Content != nil && upd.Content.Text != "" {
			ds.emitTextDelta(upd.Content.Text)
		}
	case "agent_thought_chunk":
		if upd.Content != nil && upd.Content.Text != "" {
			ds.emitThinkingDelta(upd.Content.Text)
		}
	case "tool_call":
		name := firstNonEmpty(upd.Title, upd.Kind, "tool")
		cmdText := formatRawJSONPreview(upd.RawInput, name)
		locPaths := make([]string, 0, len(upd.Locations))
		for _, loc := range upd.Locations {
			if p := strings.TrimSpace(loc.Path); p != "" {
				locPaths = append(locPaths, p)
			}
		}
		paths := mergeToolPaths(locPaths, extractToolInputPaths(upd.RawInput))
		extra := map[string]any{
			"tool_call_id": upd.ToolCallID,
			"kind":         upd.Kind,
		}
		if len(paths) > 0 {
			extra["paths"] = paths
		}
		ds.emitToolCall(name, cmdText, extra)
	case "tool_call_update":
		if upd.Status == "completed" || upd.Status == "failed" || len(upd.RawOutput) > 0 {
			name := firstNonEmpty(upd.Title, upd.Kind, "tool")
			outText := formatRawJSONPreview(upd.RawOutput, upd.Status)
			if outText != "" {
				ds.emitToolResult(name, outText, upd.Status == "failed")
			}
		}
	}
}

func handleAgyACPPermission(ctx context.Context, ds *driverSession, raw json.RawMessage) map[string]any {
	var req struct {
		SessionID string `json:"sessionId"`
		ToolCall  struct {
			ToolCallID string          `json:"toolCallId"`
			Title      string          `json:"title"`
			Kind       string          `json:"kind"`
			RawInput   json.RawMessage `json:"rawInput"`
		} `json:"toolCall"`
		Options []struct {
			OptionID string `json:"optionId"`
			Name     string `json:"name"`
			Kind     string `json:"kind"`
		} `json:"options"`
	}
	if json.Unmarshal(raw, &req) != nil {
		return map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}
	}

	toolName := firstNonEmpty(req.ToolCall.Title, req.ToolCall.Kind, "agy")
	cmdText := formatRawJSONPreview(req.ToolCall.RawInput, toolName)

	uiOpts := make([]permissionOption, 0, len(req.Options))
	for _, opt := range req.Options {
		kind := "deny"
		switch opt.Kind {
		case "allow_once":
			kind = "allow_once"
		case "allow_always":
			kind = "allow_always"
		default:
			kind = "deny"
		}
		uiOpts = append(uiOpts, permissionOption{
			ID:    opt.OptionID,
			Label: firstNonEmpty(opt.Name, opt.OptionID),
			Kind:  kind,
		})
	}

	dec, err := ds.requestPermission(ctx, permissionPrompt{
		Tool:    toolName,
		Title:   req.ToolCall.Title,
		Command: cmdText,
		Prompt:  cmdText,
		WorkDir: ds.workDir,
		Options: uiOpts,
	})
	if err != nil {
		return map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}
	}

	// If UI selected an explicit ACP optionId, verify and return it.
	if dec.OptionID != "" {
		for _, opt := range req.Options {
			if opt.OptionID == dec.OptionID {
				return map[string]any{
					"outcome": map[string]any{
						"outcome":  "selected",
						"optionId": opt.OptionID,
					},
				}
			}
		}
	}

	// Otherwise map decision kind ("allow_always" / "allow_once" / "deny") to best ACP option.
	preferredKinds := []string{"reject_once", "reject_always"}
	if dec.Approved {
		if dec.Decision == "allow_always" {
			preferredKinds = []string{"allow_always", "allow_once"}
		} else {
			preferredKinds = []string{"allow_once", "allow_always"}
		}
	}
	for _, want := range preferredKinds {
		for _, opt := range req.Options {
			if opt.Kind == want {
				return map[string]any{
					"outcome": map[string]any{
						"outcome":  "selected",
						"optionId": opt.OptionID,
					},
				}
			}
		}
	}

	return map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}
}

type acpElicitationChoice struct {
	Const string `json:"const"`
	Title string `json:"title"`
}

type acpElicitationProp struct {
	Type        string                 `json:"type"`
	Title       string                 `json:"title"`
	Description string                 `json:"description"`
	OneOf       []acpElicitationChoice `json:"oneOf"`
	AnyOf       []acpElicitationChoice `json:"anyOf"`
	Items       *struct {
		OneOf []acpElicitationChoice `json:"oneOf"`
		AnyOf []acpElicitationChoice `json:"anyOf"`
	} `json:"items"`
}

func parseElicitationQuestionOrder(key string) (int, bool) {
	if len(key) < 2 || (key[0] != 'q' && key[0] != 'Q') {
		return 0, false
	}
	n, err := strconv.Atoi(key[1:])
	if err != nil {
		return 0, false
	}
	return n, true
}

func parseACPElicitationQuestions(props map[string]acpElicitationProp) []elicitationQuestion {
	if len(props) == 0 {
		return nil
	}
	keys := make([]string, 0, len(props))
	for k := range props {
		if strings.HasSuffix(k, "_other") {
			base := strings.TrimSuffix(k, "_other")
			if _, hasBase := props[base]; hasBase {
				continue
			}
		}
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		ni, oki := parseElicitationQuestionOrder(keys[i])
		nj, okj := parseElicitationQuestionOrder(keys[j])
		if oki && okj {
			return ni < nj
		}
		if oki != okj {
			return oki
		}
		return keys[i] < keys[j]
	})

	out := make([]elicitationQuestion, 0, len(keys))
	for _, k := range keys {
		p := props[k]
		q := elicitationQuestion{
			Key:         k,
			Question:    firstNonEmpty(p.Title, k),
			Description: strings.TrimSpace(p.Description),
			MultiSelect: p.Type == "array",
		}
		var choices []acpElicitationChoice
		if p.Type == "array" && p.Items != nil {
			if len(p.Items.AnyOf) > 0 {
				choices = p.Items.AnyOf
			} else if len(p.Items.OneOf) > 0 {
				choices = p.Items.OneOf
			}
		} else {
			if len(p.OneOf) > 0 {
				choices = p.OneOf
			} else if len(p.AnyOf) > 0 {
				choices = p.AnyOf
			}
		}
		for _, ch := range choices {
			val := strings.TrimSpace(ch.Const)
			if val == "" {
				continue
			}
			q.Options = append(q.Options, elicitationOption{
				Value: val,
				Label: firstNonEmpty(ch.Title, val),
			})
		}
		otherKey := k + "_other"
		if _, hasOther := props[otherKey]; hasOther {
			q.AllowOther = true
			q.OtherKey = otherKey
		} else if len(q.Options) == 0 {
			q.AllowOther = true
		}
		out = append(out, q)
	}
	return out
}

func normalizeElicitationAnswers(raw map[string]any, questions []elicitationQuestion) map[string]any {
	content := make(map[string]any)
	if len(raw) == 0 {
		return content
	}
	allowed := make(map[string]bool, len(questions)*2)
	multiKeys := make(map[string]bool, len(questions))
	for _, q := range questions {
		allowed[q.Key] = true
		if q.MultiSelect {
			multiKeys[q.Key] = true
		}
		if q.OtherKey != "" {
			allowed[q.OtherKey] = true
		}
	}
	for k, v := range raw {
		if len(allowed) > 0 && !allowed[k] {
			continue
		}
		if multiKeys[k] {
			var arr []string
			switch tv := v.(type) {
			case []string:
				for _, s := range tv {
					if trimmed := strings.TrimSpace(s); trimmed != "" {
						arr = append(arr, trimmed)
					}
				}
			case []any:
				for _, item := range tv {
					if s, ok := item.(string); ok {
						if trimmed := strings.TrimSpace(s); trimmed != "" {
							arr = append(arr, trimmed)
						}
					}
				}
			case string:
				if trimmed := strings.TrimSpace(tv); trimmed != "" {
					arr = []string{trimmed}
				}
			}
			if len(arr) > 0 {
				content[k] = arr
			}
			continue
		}
		if s, ok := v.(string); ok {
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				content[k] = trimmed
			}
		}
	}
	return content
}

func handleAgyACPElicitation(ctx context.Context, ds *driverSession, raw json.RawMessage) map[string]any {
	var req struct {
		SessionID       string `json:"sessionId"`
		ToolCallID      string `json:"toolCallId"`
		Mode            string `json:"mode"`
		Message         string `json:"message"`
		RequestedSchema struct {
			Type       string                        `json:"type"`
			Properties map[string]acpElicitationProp `json:"properties"`
		} `json:"requestedSchema"`
	}
	if json.Unmarshal(raw, &req) != nil {
		return map[string]any{"action": "cancel"}
	}

	questions := parseACPElicitationQuestions(req.RequestedSchema.Properties)
	title := "エージェントからの確認質問"
	promptText := strings.TrimSpace(req.Message)
	if len(questions) == 1 && promptText == "" {
		promptText = questions[0].Question
	}

	dec, err := ds.requestPermission(ctx, permissionPrompt{
		Tool:        "ask_question",
		Title:       title,
		Prompt:      promptText,
		WorkDir:     ds.workDir,
		RequestKind: "question",
		Questions:   questions,
	})
	if err != nil {
		return map[string]any{"action": "cancel"}
	}
	if !dec.Approved || dec.Decision == "deny" {
		return map[string]any{"action": "decline"}
	}

	content := normalizeElicitationAnswers(dec.Answers, questions)
	return map[string]any{
		"action":  "accept",
		"content": content,
	}
}

// -----------------------------------------------------------------------------
// Fallback: `agy -p --output-format stream-json` (captures session_id + structured events)
// -----------------------------------------------------------------------------

func runAgyStreamJSON(ctx context.Context, ds *driverSession, resolvedBin string) {
	effectivePrompt, _ := buildPromptWithAttachmentNotes(ds.params.Prompt, ds.attachments)
	_, args, description := buildProviderCommand("agy", ds.params.Model, ds.params.ReasoningEffort, effectivePrompt, ds.params.ExternalSessionID, ds.params.PermissionMode)
	args = append([]string{"--output-format", "stream-json"}, args...)
	if ds.attachmentsDir != "" {
		args = append([]string{"--add-dir", ds.attachmentsDir}, args...)
	}

	ds.emitToolCall("agy", description, nil)

	cmd := exec.CommandContext(ctx, resolvedBin, args...)
	cmd.Dir = ds.workDir
	cmd.Env = SanitizedEnv(ds.workDir)
	hideSubprocessWindow(cmd)
	configureSubprocessGroup(cmd)
	cmd.WaitDelay = agyACPWaitDelay

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		ds.emitStderr("failed", err.Error())
		return
	}
	stderrWriter := newLineCallbackWriter(func(line string) {
		if strings.TrimSpace(line) != "" {
			ds.emitStderr("", line)
		}
	})
	cmd.Stderr = stderrWriter
	if err := cmd.Start(); err != nil {
		ds.emitStderr("failed", err.Error())
		return
	}

	parseAgyStreamJSONReader(ds, stdout)
	waitErr := cmd.Wait()
	stderrWriter.Flush()
	if ctx.Err() != nil {
		ds.emitSystem("cancelled", "Session cancelled by user.", nil)
		return
	}
	if waitErr != nil {
		if IsProviderAuthError("agy", ds.stderrSample()) {
			ds.emitAuthRequired("agy", "agy のログインエラーが発生しました。UIから認証を完了して再実行してください。")
		}
		ds.emitSystem("failed", fmt.Sprintf("Process exited with error: %v", waitErr), nil)
		return
	}
	ds.emitSystem("completed", "agy session completed cleanly.", nil)
}

func parseAgyStreamJSONReader(ds *driverSession, r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	sawDelta := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "{") {
			ds.emitMessage("assistant_message", line)
			continue
		}
		var obj map[string]any
		if json.Unmarshal([]byte(line), &obj) != nil {
			ds.emitMessage("assistant_message", line)
			continue
		}
		if sid := firstStringField(obj, "session_id", "sessionId", "conversation_id", "conversationId"); sid != "" {
			ds.emitExternalSessionID(sid)
		}

		// Handle modern `agy --output-format stream-json` NDJSON schema (`{"event":"init"|"step_update"|"result",...}`)
		if evName, _ := obj["event"].(string); evName != "" {
			switch evName {
			case "init":
				// conversation_id already extracted above
			case "step_update":
				su, _ := obj["step_update"].(map[string]any)
				if su == nil {
					continue
				}
				if sid := firstStringField(su, "conversation_id", "session_id"); sid != "" {
					ds.emitExternalSessionID(sid)
				}
				stepType, _ := su["step_type"].(string)
				state, _ := su["state"].(string)
				switch stepType {
				case "agent_response":
					if td, _ := su["thinking_delta"].(string); td != "" {
						ds.emitThinkingDelta(td)
					}
					if td, _ := su["text_delta"].(string); td != "" {
						sawDelta = true
						ds.emitTextDelta(td)
					}
				case "tool":
					toolName := firstStringField(su, "tool_name", "name")
					toolInfo, _ := su["tool_info"].(map[string]any)
					if toolName == "" && toolInfo != nil {
						toolName = firstStringField(toolInfo, "name", "tool_name")
					}
					toolName = firstNonEmpty(toolName, "tool")
					switch state {
					case "ACTIVE":
						var paramsRaw json.RawMessage
						if toolInfo != nil {
							if params, ok := toolInfo["parameters"]; ok {
								paramsRaw, _ = json.Marshal(params)
							}
						}
						ds.emitToolCall(toolName, formatRawJSONPreview(paramsRaw, toolName), nil)
					case "DONE", "ERROR", "FAILED":
						if toolInfo != nil {
							out := firstStringField(toolInfo, "output", "result", "error")
							if out != "" {
								isErr := state == "ERROR" || state == "FAILED"
								if errFlag, ok := toolInfo["is_error"].(bool); ok && errFlag {
									isErr = true
								}
								ds.emitToolResult(toolName, out, isErr)
							}
						}
					}
				}
			case "result":
				resObj, _ := obj["result"].(map[string]any)
				if resObj == nil {
					continue
				}
				if sid := firstStringField(resObj, "conversation_id", "session_id"); sid != "" {
					ds.emitExternalSessionID(sid)
				}
				if !sawDelta {
					if txt := firstStringField(resObj, "response", "result", "text"); txt != "" {
						ds.emitMessage("assistant_message", txt)
					}
				}
				st := strings.ToUpper(strings.TrimSpace(firstStringField(resObj, "status")))
				if st == "ERROR" || st == "FAILED" {
					if msg := firstStringField(resObj, "error", "message"); msg != "" {
						ds.emitStderr("", msg)
					}
				}
			case "error":
				if msg := firstStringField(obj, "message", "error", "text"); msg != "" {
					ds.emitStderr("", msg)
				}
			}
			continue
		}

		typ, _ := obj["type"].(string)
		switch typ {
		case "init", "system":
			// session_id already extracted above
		case "message", "assistant":
			if role, _ := obj["role"].(string); role == "user" {
				continue
			}
			if isDelta, _ := obj["delta"].(bool); isDelta {
				if txt := extractStreamEventText(obj); txt != "" {
					sawDelta = true
					ds.emitTextDelta(txt)
				}
			} else if !sawDelta {
				if txt := extractStreamEventText(obj); txt != "" {
					ds.emitMessage("assistant_message", txt)
				}
			}
		case "thinking", "thought":
			if txt := extractStreamEventText(obj); txt != "" {
				ds.emitThinkingDelta(txt)
			}
		case "tool_use", "tool_call":
			tool := firstStringField(obj, "tool_name", "name", "tool")
			if tool == "" {
				tool = "tool"
			}
			paramsRaw, _ := json.Marshal(obj["parameters"])
			if string(paramsRaw) == "null" {
				paramsRaw, _ = json.Marshal(obj["input"])
			}
			ds.emitToolCall(tool, formatRawJSONPreview(paramsRaw, tool), nil)
		case "tool_result":
			tool := firstStringField(obj, "tool_name", "name", "tool")
			out := extractStreamEventText(obj)
			if out == "" {
				if raw, ok := obj["output"]; ok {
					b, _ := json.Marshal(raw)
					out = string(b)
				}
			}
			isErr, _ := obj["is_error"].(bool)
			if st, _ := obj["status"].(string); st == "error" || st == "failed" {
				isErr = true
			}
			ds.emitToolResult(firstNonEmpty(tool, "tool"), out, isErr)
		case "result":
			if !sawDelta {
				if txt := firstStringField(obj, "result", "response", "text"); txt != "" {
					ds.emitMessage("assistant_message", txt)
				}
			}
			if isErr, _ := obj["is_error"].(bool); isErr {
				if msg := firstStringField(obj, "error", "message"); msg != "" {
					ds.emitStderr("", msg)
				}
			}
		case "error":
			if msg := firstStringField(obj, "message", "error", "text"); msg != "" {
				ds.emitStderr("", msg)
			}
		}
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func firstStringField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func extractStreamEventText(obj map[string]any) string {
	for _, k := range []string{"text", "content", "delta_text"} {
		if v, ok := obj[k].(string); ok && v != "" {
			return v
		}
	}
	if msg, ok := obj["message"].(map[string]any); ok {
		if s, ok := msg["content"].(string); ok && s != "" {
			return s
		}
		if parts, ok := msg["content"].([]any); ok {
			var sb strings.Builder
			for _, p := range parts {
				if pm, ok := p.(map[string]any); ok {
					if t, _ := pm["text"].(string); t != "" {
						sb.WriteString(t)
					}
				}
			}
			if sb.Len() > 0 {
				return sb.String()
			}
		}
	}
	return ""
}

func formatRawJSONPreview(raw json.RawMessage, fallback string) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" || trimmed == "{}" {
		return fallback
	}
	var obj map[string]any
	if json.Unmarshal(raw, &obj) == nil {
		if cmd := firstStringField(obj, "CommandLine", "command", "cmd", "path", "Path", "file_path", "filePath", "TargetFile", "AbsolutePath", "notebook_path", "query"); cmd != "" {
			return cmd
		}
		if pretty, err := json.MarshalIndent(obj, "", "  "); err == nil {
			s := string(pretty)
			if len(s) > 2000 {
				return s[:2000] + "\n…"
			}
			return s
		}
	}
	var str string
	if json.Unmarshal(raw, &str) == nil && str != "" {
		if len(str) > 2000 {
			return str[:2000] + "\n…"
		}
		return str
	}
	if len(trimmed) > 2000 {
		return trimmed[:2000] + "\n…"
	}
	return trimmed
}

var toolInputPathKeys = map[string]bool{
	"path":          true,
	"Path":          true,
	"file_path":     true,
	"filePath":      true,
	"TargetFile":    true,
	"target_file":   true,
	"AbsolutePath":  true,
	"absolute_path": true,
	"notebook_path": true,
	"notebookPath":  true,
	"CodeFile":      true,
	"new_path":      true,
	"old_path":      true,
	"destination":   true,
	"dest":          true,
}

func extractToolInputPaths(raw json.RawMessage) []string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" || trimmed == "{}" {
		return nil
	}
	var out []string
	var v any
	if json.Unmarshal(raw, &v) == nil {
		if s, ok := v.(string); ok {
			out = append(out, extractPatchHeaderPaths(s)...)
		} else {
			collectPathsFromAny(v, &out, 0)
		}
	} else {
		out = append(out, extractPatchHeaderPaths(trimmed)...)
	}
	return mergeToolPaths(out)
}

func extractToolInputPathsFromMap(m map[string]any) []string {
	if len(m) == 0 {
		return nil
	}
	var out []string
	collectPathsFromAny(m, &out, 0)
	return mergeToolPaths(out)
}

func extractPatchHeaderPaths(text string) []string {
	if !strings.Contains(text, "*** ") {
		return nil
	}
	var out []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		for _, prefix := range []string{"*** Update File:", "*** Add File:", "*** Delete File:", "*** Move to:"} {
			if strings.HasPrefix(line, prefix) {
				if p := strings.TrimSpace(strings.TrimPrefix(line, prefix)); p != "" {
					out = append(out, p)
				}
				break
			}
		}
	}
	return out
}

func collectPathsFromAny(v any, out *[]string, depth int) {
	if depth > 5 || v == nil || len(*out) >= 32 {
		return
	}
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if toolInputPathKeys[k] {
				if s, ok := val.(string); ok && strings.TrimSpace(s) != "" {
					*out = append(*out, strings.TrimSpace(s))
				}
			} else if k == "paths" {
				if arr, ok := val.([]any); ok {
					for _, item := range arr {
						if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
							*out = append(*out, strings.TrimSpace(s))
						}
					}
				}
			} else {
				collectPathsFromAny(val, out, depth+1)
			}
		}
	case []any:
		for _, item := range x {
			collectPathsFromAny(item, out, depth+1)
		}
	case string:
		if strings.Contains(x, "*** ") {
			*out = append(*out, extractPatchHeaderPaths(x)...)
		}
	}
}

func mergeToolPaths(groups ...[]string) []string {
	seen := map[string]bool{}
	var out []string
	for _, grp := range groups {
		for _, raw := range grp {
			p := strings.TrimSpace(raw)
			if p == "" || seen[p] {
				continue
			}
			seen[p] = true
			out = append(out, p)
			if len(out) >= 32 {
				return out
			}
		}
	}
	return out
}
