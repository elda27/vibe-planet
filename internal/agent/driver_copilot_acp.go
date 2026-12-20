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
	"sync/atomic"
	"time"
)

const copilotACPIdleTTL = 20 * time.Minute

type copilotACPHandle struct {
	cmd            *exec.Cmd
	stdin          io.WriteCloser
	conn           *jsonRPCConn
	workDir        string
	permissionMode string
	attachmentsDir string
	acpSessionID   string
	sessRes        acpExtendedSessionResult

	turnMu          sync.Mutex
	stateMu         sync.Mutex
	activeDS        *driverSession
	activeCtx       context.Context
	suppressUpdates atomic.Bool
	idleTimer       *time.Timer
	closed          bool
}

func (h *copilotACPHandle) isAlive() bool {
	if h == nil || h.conn == nil {
		return false
	}
	h.stateMu.Lock()
	closed := h.closed
	h.stateMu.Unlock()
	if closed {
		return false
	}
	select {
	case <-h.conn.done:
		return false
	default:
		return true
	}
}

func (h *copilotACPHandle) setTurn(ctx context.Context, ds *driverSession) {
	h.stateMu.Lock()
	if h.idleTimer != nil {
		h.idleTimer.Stop()
		h.idleTimer = nil
	}
	h.activeCtx = ctx
	h.activeDS = ds
	h.stateMu.Unlock()
}

func (h *copilotACPHandle) clearTurn(onIdle func()) {
	h.stateMu.Lock()
	h.activeCtx = nil
	h.activeDS = nil
	if !h.closed && onIdle != nil {
		h.idleTimer = time.AfterFunc(copilotACPIdleTTL, onIdle)
	}
	h.stateMu.Unlock()
}

func (h *copilotACPHandle) close() {
	if h == nil {
		return
	}
	h.stateMu.Lock()
	if h.closed {
		h.stateMu.Unlock()
		return
	}
	h.closed = true
	if h.idleTimer != nil {
		h.idleTimer.Stop()
		h.idleTimer = nil
	}
	h.activeCtx = nil
	h.activeDS = nil
	h.stateMu.Unlock()

	if h.stdin != nil {
		_ = h.stdin.Close()
	}
	if h.cmd != nil && h.cmd.Process != nil {
		_ = h.cmd.Process.Kill()
		_ = h.cmd.Wait()
	}
}

type acpConfigOptionEntry struct {
	Value       string                 `json:"value,omitempty"`
	Name        string                 `json:"name,omitempty"`
	Description string                 `json:"description,omitempty"`
	Group       string                 `json:"group,omitempty"`
	Options     []acpConfigOptionEntry `json:"options,omitempty"`
}

type acpConfigOption struct {
	ID           string                 `json:"id"`
	Name         string                 `json:"name,omitempty"`
	Type         string                 `json:"type,omitempty"`
	Category     string                 `json:"category,omitempty"`
	CurrentValue string                 `json:"currentValue,omitempty"`
	Options      []acpConfigOptionEntry `json:"options,omitempty"`
}

type acpExtendedSessionResult struct {
	SessionID string `json:"sessionId"`
	Modes     *struct {
		CurrentModeID  string           `json:"currentModeId"`
		AvailableModes []acpSessionMode `json:"availableModes"`
	} `json:"modes,omitempty"`
	Models *struct {
		CurrentModelID  string `json:"currentModelId"`
		AvailableModels []struct {
			ModelID     string `json:"modelId"`
			ID          string `json:"id"`
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"availableModels"`
	} `json:"models,omitempty"`
	ConfigOptions []acpConfigOption `json:"configOptions,omitempty"`
}

func (r *SessionRunner) runCopilotDriver(ctx context.Context, ds *driverSession) {
	resolvedBin, err := resolveProviderBin("copilot")
	if err != nil {
		// Fall back to legacy `gh copilot` if standalone `copilot` CLI is not installed.
		ghBin, ghErr := resolveProviderBin("gh")
		if ghErr != nil {
			ds.emitStderr("failed", `Provider CLI "copilot" is not installed on this agent host. Install GitHub Copilot CLI ("copilot") on the host or choose another provider.`)
			return
		}
		ds.emitSystem("running", fmt.Sprintf("Starting gh copilot session in %s", ds.workDir), map[string]any{
			"provider": "copilot",
			"protocol": "gh-copilot",
		})
		runCopilotLegacyGH(ctx, ds, ghBin)
		return
	}

	ds.emitSystem("running", fmt.Sprintf("Starting copilot session in %s", ds.workDir), map[string]any{
		"provider":         "copilot",
		"model":            sanitizeModelName(ds.params.Model),
		"reasoning_effort": sanitizeReasoningEffort(ds.params.ReasoningEffort),
		"permission_mode":  ds.params.PermissionMode,
		"protocol":         "acp",
	})

	acpErr := runCopilotACP(ctx, ds, resolvedBin)
	if acpErr == nil {
		return
	}
	if errors.Is(acpErr, context.Canceled) || ctx.Err() != nil {
		ds.emitSystem("cancelled", "Session cancelled by user.", nil)
		return
	}

	// If this copilot binary does not support `--acp`, fall back to headless JSONL with `--resume`.
	lowerErr := strings.ToLower(acpErr.Error() + "\n" + ds.stderrSample())
	if strings.Contains(lowerErr, "unknown option") || strings.Contains(lowerErr, "unknown flag") || strings.Contains(lowerErr, "unrecognized option") {
		ds.emitSystem("", "copilot --acp が未対応のため JSONL モードへフォールバックします。", nil)
		runCopilotHeadlessJSONL(ctx, ds, resolvedBin)
		return
	}

	if IsProviderAuthError("copilot", acpErr.Error()+"\n"+ds.stderrSample()) {
		ds.emitAuthRequired("copilot", "copilot のログインエラーが発生しました。UIから認証を完了して再実行してください。")
	}
	ds.emitSystem("failed", fmt.Sprintf("copilot ACP session failed: %v", acpErr), nil)
}

func buildCopilotACPArgs(model, permissionMode, attachmentsDir string) []string {
	args := []string{"--acp", "--stdio"}
	if attachmentsDir != "" {
		args = append(args, "--add-dir", attachmentsDir)
	}
	switch strings.ToLower(strings.TrimSpace(permissionMode)) {
	case "autopilot":
		args = append(args, "--autopilot", "--allow-all")
	case "bypass", "allow-all", "yolo":
		args = append(args, "--allow-all")
	}
	if m := sanitizeModelName(model); m != "" {
		args = append(args, "--model", m)
	}
	return args
}

func runCopilotACP(ctx context.Context, ds *driverSession, resolvedBin string) error {
	rawPrompt := strings.TrimSpace(ds.params.Prompt)
	slashCmd, _ := parseLeadingSlashCommand(rawPrompt)
	isClearCmd := strings.EqualFold(slashCmd, "clear")
	wantExtID := sanitizeExternalSessionID(ds.params.ExternalSessionID)
	normPerm := strings.ToLower(strings.TrimSpace(ds.params.PermissionMode))

	// Check if we already have a warm Copilot ACP process for this Vibe Planet session
	// so multi-turn chats NEVER create 1 conversation per execution even on Copilot CLI
	// builds where sessions are process-local.
	var h *copilotACPHandle
	var evicted *copilotACPHandle
	ds.runner.mu.Lock()
	if existing, ok := ds.runner.copilotClients[ds.params.SessionID]; ok {
		canReuse := !isClearCmd &&
			existing.isAlive() &&
			existing.workDir == ds.workDir &&
			existing.permissionMode == normPerm &&
			(ds.attachmentsDir == "" || existing.attachmentsDir == ds.attachmentsDir) &&
			(wantExtID == "" || existing.acpSessionID == wantExtID)
		if canReuse {
			h = existing
		} else {
			evicted = existing
			delete(ds.runner.copilotClients, ds.params.SessionID)
		}
	}
	ds.runner.mu.Unlock()
	if evicted != nil {
		evicted.close()
	}

	if h != nil {
		err := runCopilotACPTurnOnHandle(ctx, ds, h, false)
		if err == nil {
			return nil
		}
		// If the warm process died mid-turn and context wasn't cancelled, evict it.
		if !h.isAlive() {
			ds.runner.mu.Lock()
			if ds.runner.copilotClients[ds.params.SessionID] == h {
				delete(ds.runner.copilotClients, ds.params.SessionID)
			}
			ds.runner.mu.Unlock()
			h.close()
		}
		return err
	}

	args := buildCopilotACPArgs(ds.params.Model, ds.params.PermissionMode, ds.attachmentsDir)
	cmd := exec.Command(resolvedBin, args...)
	cmd.Dir = ds.workDir
	cmd.Env = SanitizedEnv(ds.workDir)
	hideSubprocessWindow(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}

	if err := cmd.Start(); err != nil {
		return err
	}

	h = newCopilotACPHandle(cmd, stdin, stdout, ds.workDir, normPerm, ds.attachmentsDir)
	go func() {
		sc := bufio.NewScanner(stderr)
		sc.Buffer(make([]byte, 0, 32*1024), 512*1024)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line != "" {
				h.stateMu.Lock()
				curDS := h.activeDS
				h.stateMu.Unlock()
				if curDS != nil {
					curDS.appendStderrSample(line)
				}
			}
		}
	}()

	runErr := runCopilotACPTurnOnHandle(ctx, ds, h, true)
	if runErr != nil || !h.isAlive() {
		h.close()
		return runErr
	}

	// Keep the healthy ACP process warm for subsequent turns in this Vibe Planet session.
	ds.runner.mu.Lock()
	prev := ds.runner.copilotClients[ds.params.SessionID]
	ds.runner.copilotClients[ds.params.SessionID] = h
	ds.runner.mu.Unlock()
	if prev != nil && prev != h {
		prev.close()
	}
	return nil
}

func newCopilotACPHandle(cmd *exec.Cmd, stdin io.WriteCloser, stdout io.Reader, workDir, permMode, attachmentsDir string) *copilotACPHandle {
	h := &copilotACPHandle{
		cmd:            cmd,
		stdin:          stdin,
		workDir:        workDir,
		permissionMode: permMode,
		attachmentsDir: attachmentsDir,
	}
	autoApprove := copilotModeAutoApproves(permMode)

	handleNotification := func(method string, params json.RawMessage) {
		if method != "session/update" || h.suppressUpdates.Load() {
			return
		}
		h.stateMu.Lock()
		curDS := h.activeDS
		h.stateMu.Unlock()
		if curDS != nil {
			handleAgyACPUpdate(curDS, params)
		}
	}

	handleRequest := func(_ context.Context, method string, params json.RawMessage) (any, *rpcError) {
		h.stateMu.Lock()
		curDS := h.activeDS
		curCtx := h.activeCtx
		h.stateMu.Unlock()
		if curCtx == nil {
			curCtx = context.Background()
		}
		switch method {
		case "session/request_permission":
			if autoApprove {
				return autoApproveACPPermission(params), nil
			}
			if curDS == nil {
				return map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}, nil
			}
			return handleAgyACPPermission(curCtx, curDS, params), nil
		case "elicitation/create":
			if curDS == nil {
				return map[string]any{"action": "cancel"}, nil
			}
			return handleAgyACPElicitation(curCtx, curDS, params), nil
		default:
			return nil, &rpcError{Code: -32601, Message: "unsupported client method: " + method}
		}
	}

	h.conn = newJSONRPCConn(stdout, stdin, handleNotification, handleRequest)
	return h
}

func runCopilotACPTurnOnHandle(ctx context.Context, ds *driverSession, h *copilotACPHandle, needInit bool) error {
	h.turnMu.Lock()
	defer h.turnMu.Unlock()

	h.setTurn(ctx, ds)
	defer h.clearTurn(func() {
		if ds.runner != nil {
			ds.runner.mu.Lock()
			if ds.runner.copilotClients[ds.params.SessionID] == h {
				delete(ds.runner.copilotClients, ds.params.SessionID)
			}
			ds.runner.mu.Unlock()
		}
		h.close()
	})

	rawPrompt := strings.TrimSpace(ds.params.Prompt)
	slashCmd, slashArgs := parseLeadingSlashCommand(rawPrompt)
	isClearCmd := strings.EqualFold(slashCmd, "clear")

	if needInit {
		var initRes struct {
			ProtocolVersion int `json:"protocolVersion"`
		}
		if err := h.conn.Call(ctx, "initialize", map[string]any{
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
		}, &initRes); err != nil {
			return fmt.Errorf("copilot acp initialize: %w", err)
		}

		var sessRes acpExtendedSessionResult
		extID := sanitizeExternalSessionID(ds.params.ExternalSessionID)
		opened := false
		if extID != "" && !isClearCmd {
			if err := h.conn.Call(ctx, "session/resume", map[string]any{
				"sessionId":  extID,
				"cwd":        ds.workDir,
				"mcpServers": []any{},
			}, &sessRes); err == nil {
				if sessRes.SessionID == "" {
					sessRes.SessionID = extID
				}
				opened = true
			}
			if !opened {
				h.suppressUpdates.Store(true)
				loadErr := h.conn.Call(ctx, "session/load", map[string]any{
					"sessionId":  extID,
					"cwd":        ds.workDir,
					"mcpServers": []any{},
				}, &sessRes)
				h.suppressUpdates.Store(false)
				if loadErr == nil {
					if sessRes.SessionID == "" {
						sessRes.SessionID = extID
					}
					opened = true
				}
			}
		}
		if !opened {
			if err := h.conn.Call(ctx, "session/new", map[string]any{
				"cwd":        ds.workDir,
				"mcpServers": []any{},
			}, &sessRes); err != nil {
				return fmt.Errorf("copilot acp session/new: %w", err)
			}
		}
		h.sessRes = sessRes
		h.acpSessionID = sessRes.SessionID
	}

	sessionID := h.acpSessionID
	if sessionID != "" {
		ds.emitExternalSessionID(sessionID)
	}

	if isClearCmd && strings.TrimSpace(slashArgs) == "" {
		ds.emitMessage("assistant_message", "会話コンテキストをクリアし、新しい Copilot セッションを開始しました。")
		ds.emitSystem("completed", "copilot session cleared cleanly.", nil)
		return nil
	}

	// Apply permission mode, model, and reasoning effort (best-effort)
	if sessionID != "" {
		if modeID, modeCfgID := mapCopilotACPMode(ds.params.PermissionMode, slashCmd, h.sessRes.Modes, h.sessRes.ConfigOptions); modeID != "" {
			if modeCfgID != "" {
				_ = h.conn.Call(ctx, "session/set_config_option", map[string]any{
					"sessionId": sessionID,
					"configId":  modeCfgID,
					"value":     modeID,
				}, nil)
			} else {
				_ = h.conn.Call(ctx, "session/set_mode", map[string]any{
					"sessionId": sessionID,
					"modeId":    modeID,
				}, nil)
			}
		}

		if modelID := sanitizeModelName(ds.params.Model); modelID != "" {
			modelCfgID := findACPConfigID(h.sessRes.ConfigOptions, []string{"model"}, []string{"model"})
			if modelCfgID == "" {
				modelCfgID = "model"
			}
			if err := h.conn.Call(ctx, "session/set_config_option", map[string]any{
				"sessionId": sessionID,
				"configId":  modelCfgID,
				"value":     modelID,
			}, nil); err != nil {
				_ = h.conn.Call(ctx, "session/set_model", map[string]any{
					"sessionId": sessionID,
					"modelId":   modelID,
				}, nil)
			}
		}

		if effort := sanitizeReasoningEffort(ds.params.ReasoningEffort); effort != "" {
			effortCfgID := findACPConfigID(h.sessRes.ConfigOptions, []string{"thought_level"}, []string{"reasoning_effort", "thought_level", "effort"})
			if effortCfgID == "" {
				effortCfgID = "reasoning_effort"
			}
			if err := h.conn.Call(ctx, "session/set_config_option", map[string]any{
				"sessionId": sessionID,
				"configId":  effortCfgID,
				"value":     effort,
			}, nil); err != nil && effortCfgID != "thought_level" {
				_ = h.conn.Call(ctx, "session/set_config_option", map[string]any{
					"sessionId": sessionID,
					"configId":  "thought_level",
					"value":     effort,
				}, nil)
			}
		}
	}

	cancelDone := make(chan struct{})
	defer close(cancelDone)
	go func() {
		select {
		case <-ctx.Done():
			if sessionID != "" {
				_ = h.conn.Notify("session/cancel", map[string]any{"sessionId": sessionID})
			}
		case <-cancelDone:
		}
	}()

	promptText := ds.params.Prompt
	if isClearCmd && strings.TrimSpace(slashArgs) != "" {
		promptText = strings.TrimSpace(slashArgs)
	}
	effectivePrompt, _ := buildPromptWithAttachmentNotes(promptText, ds.attachments)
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
	if err := h.conn.Call(ctx, "session/prompt", map[string]any{
		"sessionId": sessionID,
		"prompt":    promptBlocks,
	}, &promptRes); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("copilot acp prompt: %w", err)
	}

	if promptRes.StopReason == "cancelled" {
		ds.emitSystem("cancelled", "Session cancelled.", nil)
		return nil
	}
	ds.emitSystem("completed", "copilot session completed cleanly.", nil)
	return nil
}

func copilotModeAutoApproves(permMode string) bool {
	switch strings.ToLower(strings.TrimSpace(permMode)) {
	case "bypass", "allow-all", "yolo", "autopilot":
		return true
	default:
		return false
	}
}

func autoApproveACPPermission(raw json.RawMessage) map[string]any {
	var req struct {
		Options []struct {
			OptionID string `json:"optionId"`
			Kind     string `json:"kind"`
		} `json:"options"`
	}
	if json.Unmarshal(raw, &req) == nil {
		for _, want := range []string{"allow_always", "allow_once"} {
			for _, opt := range req.Options {
				if opt.Kind == want && opt.OptionID != "" {
					return map[string]any{
						"outcome": map[string]any{
							"outcome":  "selected",
							"optionId": opt.OptionID,
						},
					}
				}
			}
		}
		if len(req.Options) > 0 && req.Options[0].OptionID != "" {
			return map[string]any{
				"outcome": map[string]any{
					"outcome":  "selected",
					"optionId": req.Options[0].OptionID,
				},
			}
		}
	}
	return map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}
}

func findACPConfigID(opts []acpConfigOption, categories []string, fallbackIDs []string) string {
	for _, cat := range categories {
		for _, opt := range opts {
			if strings.EqualFold(strings.TrimSpace(opt.Category), cat) && opt.ID != "" {
				return opt.ID
			}
		}
	}
	for _, id := range fallbackIDs {
		for _, opt := range opts {
			if strings.EqualFold(strings.TrimSpace(opt.ID), id) && opt.ID != "" {
				return opt.ID
			}
		}
	}
	return ""
}

func mapCopilotACPMode(permMode, slashCmd string, modes *struct {
	CurrentModeID  string           `json:"currentModeId"`
	AvailableModes []acpSessionMode `json:"availableModes"`
}, configOpts []acpConfigOption) (modeID string, modeConfigID string) {
	want := strings.ToLower(strings.TrimSpace(permMode))
	if strings.EqualFold(slashCmd, "plan") {
		want = "plan"
	}
	if want == "" || want == "default" {
		return "", ""
	}
	var candidates []string
	switch want {
	case "plan":
		candidates = []string{"plan"}
	case "autopilot":
		candidates = []string{"autopilot", "agent", "code"}
	case "bypass", "allow-all", "yolo":
		candidates = []string{"agent", "code", "autopilot"}
	default:
		candidates = []string{want}
	}

	if modes != nil && len(modes.AvailableModes) > 0 {
		for _, cand := range candidates {
			for _, avail := range modes.AvailableModes {
				if strings.EqualFold(avail.ID, cand) {
					return avail.ID, ""
				}
			}
		}
	}
	if cfgID := findACPConfigID(configOpts, []string{"mode"}, []string{"mode"}); cfgID != "" {
		for _, opt := range configOpts {
			if opt.ID != cfgID {
				continue
			}
			for _, cand := range candidates {
				for _, entry := range flattenACPConfigOptions(opt.Options) {
					if strings.EqualFold(entry.Value, cand) {
						return entry.Value, cfgID
					}
				}
			}
		}
	}
	if want == "plan" {
		return "plan", ""
	}
	return "", ""
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

func runCopilotACPOnIO(ctx context.Context, ds *driverSession, r io.Reader, w io.Writer) error {
	h := newCopilotACPHandle(nil, nopWriteCloser{w}, r, ds.workDir, strings.ToLower(strings.TrimSpace(ds.params.PermissionMode)), ds.attachmentsDir)
	defer h.close()
	return runCopilotACPTurnOnHandle(ctx, ds, h, true)
}

// -----------------------------------------------------------------------------
// Fallback: `copilot --output-format json -p <prompt>` (with --resume support)
// -----------------------------------------------------------------------------

func runCopilotHeadlessJSONL(ctx context.Context, ds *driverSession, resolvedBin string) {
	effectivePrompt, _ := buildPromptWithAttachmentNotes(ds.params.Prompt, ds.attachments)
	_, args, description := buildProviderCommand("copilot", ds.params.Model, ds.params.ReasoningEffort, effectivePrompt, ds.params.ExternalSessionID, ds.params.PermissionMode)
	args = append([]string{"--output-format", "json"}, args...)
	if ds.attachmentsDir != "" {
		args = append([]string{"--add-dir", ds.attachmentsDir}, args...)
	}

	ds.emitToolCall("copilot", description, nil)

	cmd := exec.CommandContext(ctx, resolvedBin, args...)
	cmd.Dir = ds.workDir
	cmd.Env = SanitizedEnv(ds.workDir)
	hideSubprocessWindow(cmd)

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

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		parseCopilotJSONLReader(ds, stdout)
	}()
	go func() {
		defer wg.Done()
		sc := bufio.NewScanner(stderr)
		sc.Buffer(make([]byte, 0, 32*1024), 512*1024)
		for sc.Scan() {
			ds.emitStderr("", sc.Text())
		}
	}()
	wg.Wait()

	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		ds.emitSystem("cancelled", "Session cancelled by user.", nil)
		return
	}
	if waitErr != nil {
		if IsProviderAuthError("copilot", ds.stderrSample()) {
			ds.emitAuthRequired("copilot", "copilot のログインエラーが発生しました。UIから認証を完了して再実行してください。")
		}
		ds.emitSystem("failed", fmt.Sprintf("Process exited with error: %v", waitErr), nil)
		return
	}
	ds.emitSystem("completed", "copilot session completed cleanly.", nil)
}

func parseCopilotJSONLReader(ds *driverSession, r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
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
		var env struct {
			Type      string `json:"type"`
			SessionID string `json:"sessionId"`
			SessionUS string `json:"session_id"`
			Content   string `json:"content"`
			Text      string `json:"text"`
			Data      struct {
				SessionID    string          `json:"sessionId"`
				DeltaContent string          `json:"deltaContent"`
				Content      string          `json:"content"`
				ToolName     string          `json:"toolName"`
				Arguments    json.RawMessage `json:"arguments"`
				Result       json.RawMessage `json:"result"`
				Message      string          `json:"message"`
			} `json:"data"`
		}
		if json.Unmarshal([]byte(line), &env) != nil {
			ds.emitMessage("assistant_message", line)
			continue
		}
		if sid := firstNonEmpty(env.SessionID, env.SessionUS, env.Data.SessionID); sid != "" {
			ds.emitExternalSessionID(sid)
		}
		switch env.Type {
		case "assistant.message_delta":
			if env.Data.DeltaContent != "" {
				sawDelta = true
				ds.emitTextDelta(env.Data.DeltaContent)
			}
		case "assistant.message":
			txt := firstNonEmpty(env.Data.Content, env.Content, env.Text)
			if txt != "" && !sawDelta {
				ds.emitMessage("assistant_message", txt)
			}
			sawDelta = false
		case "assistant.reasoning_delta":
			if env.Data.DeltaContent != "" {
				ds.emitThinkingDelta(env.Data.DeltaContent)
			}
		case "tool.execution_start":
			name := firstNonEmpty(env.Data.ToolName, "tool")
			ds.emitToolCall(name, formatRawJSONPreview(env.Data.Arguments, name), nil)
		case "tool.execution_complete":
			name := firstNonEmpty(env.Data.ToolName, "tool")
			if out := formatRawJSONPreview(env.Data.Result, ""); out != "" {
				ds.emitToolResult(name, out, false)
			}
		case "error", "session.error":
			if msg := firstNonEmpty(env.Data.Message, env.Content, env.Text); msg != "" {
				ds.emitStderr("", msg)
			}
		}
	}
}

func runCopilotLegacyGH(ctx context.Context, ds *driverSession, ghBin string) {
	effectivePrompt, _ := buildPromptWithAttachmentNotes(ds.params.Prompt, ds.attachments)
	args := []string{"copilot", "suggest", "-t", "shell", "--", effectivePrompt}
	ds.emitToolCall("copilot", "gh copilot suggest <prompt>", nil)

	cmd := exec.CommandContext(ctx, ghBin, args...)
	cmd.Dir = ds.workDir
	cmd.Env = SanitizedEnv(ds.workDir)
	hideSubprocessWindow(cmd)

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
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			ds.emitMessage("assistant_message", sc.Text())
		}
	}()
	go func() {
		defer wg.Done()
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			ds.emitStderr("", sc.Text())
		}
	}()
	wg.Wait()
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			ds.emitSystem("cancelled", "Session cancelled by user.", nil)
			return
		}
		ds.emitSystem("failed", fmt.Sprintf("Process exited with error: %v", err), nil)
		return
	}
	ds.emitSystem("completed", "copilot session completed cleanly.", nil)
}

func flattenACPConfigOptions(entries []acpConfigOptionEntry) []acpConfigOptionEntry {
	var out []acpConfigOptionEntry
	for _, e := range entries {
		if len(e.Options) > 0 {
			out = append(out, flattenACPConfigOptions(e.Options)...)
			continue
		}
		if strings.TrimSpace(e.Value) != "" {
			out = append(out, e)
		}
	}
	return out
}
