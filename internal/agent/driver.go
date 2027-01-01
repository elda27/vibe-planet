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
	"sync/atomic"
	"time"

	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/google/uuid"
)

type permissionOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Kind  string `json:"kind"` // "allow_once", "allow_always", "deny"
}

type elicitationOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type elicitationQuestion struct {
	Key         string              `json:"key"`
	Question    string              `json:"question"`
	Description string              `json:"description,omitempty"`
	MultiSelect bool                `json:"multi_select"`
	Options     []elicitationOption `json:"options,omitempty"`
	AllowOther  bool                `json:"allow_other"`
	OtherKey    string              `json:"other_key,omitempty"`
}

type permissionDecision struct {
	Approved bool
	Decision string // "allow_once", "allow_always", "deny"
	OptionID string
	Answers  map[string]any
	Reason   string
}

type permissionPrompt struct {
	Tool        string
	Title       string
	Command     string
	Prompt      string
	WorkDir     string
	RequestKind string // "" for standard tool permission, "question" for ACP elicitation/create
	Options     []permissionOption
	Questions   []elicitationQuestion
}

// driverSession wraps per-turn event emission, delta coalescing, external_session_id
// propagation, and interactive permission approval waits for bidirectional provider drivers.
type driverSession struct {
	runner         *SessionRunner
	ar             *activeRun
	params         hub.StartSessionParams
	provider       string
	workDir        string
	attachments    []savedAttachment
	attachmentsDir string

	mu            sync.Mutex
	lastExtID     string
	deltaKind     string
	deltaBuf      strings.Builder
	deltaTimer    *time.Timer
	stderrCap     strings.Builder
	maxStderrCap  int
	closed        bool
}

func newDriverSession(r *SessionRunner, ar *activeRun, p hub.StartSessionParams, provider, workDir string, attachments []savedAttachment, attachmentsDir string) *driverSession {
	return &driverSession{
		runner:         r,
		ar:             ar,
		params:         p,
		provider:       provider,
		workDir:        workDir,
		attachments:    attachments,
		attachmentsDir: attachmentsDir,
		lastExtID:      sanitizeExternalSessionID(p.ExternalSessionID),
		maxStderrCap:   16 * 1024,
	}
}

func (ds *driverSession) close() {
	ds.flushDeltas()
	ds.mu.Lock()
	ds.closed = true
	if ds.deltaTimer != nil {
		ds.deltaTimer.Stop()
		ds.deltaTimer = nil
	}
	ds.mu.Unlock()
}

func (ds *driverSession) appendStderrSample(s string) {
	ds.mu.Lock()
	defer ds.mu.Unlock()
	if ds.stderrCap.Len() >= ds.maxStderrCap || s == "" {
		return
	}
	if ds.stderrCap.Len() > 0 {
		ds.stderrCap.WriteByte('\n')
	}
	rem := ds.maxStderrCap - ds.stderrCap.Len()
	if len(s) > rem {
		ds.stderrCap.WriteString(s[:rem])
	} else {
		ds.stderrCap.WriteString(s)
	}
}

func (ds *driverSession) stderrSample() string {
	ds.mu.Lock()
	defer ds.mu.Unlock()
	return ds.stderrCap.String()
}

func (ds *driverSession) emitExternalSessionID(extID string) {
	safe := sanitizeExternalSessionID(extID)
	if safe == "" {
		return
	}
	ds.mu.Lock()
	if ds.lastExtID == safe {
		ds.mu.Unlock()
		return
	}
	ds.lastExtID = safe
	ds.mu.Unlock()

	raw, _ := json.Marshal(map[string]any{"external_session_id": safe})
	ds.runner.emit(hub.SessionEventFrame{
		SessionID:         ds.params.SessionID,
		TaskID:            ds.params.TaskID,
		ExternalSessionID: safe,
		Kind:              "session_meta",
		Payload:           raw,
	})
}

func (ds *driverSession) emitDelta(kind, chunk string) {
	if chunk == "" {
		return
	}
	type pendingFlush struct {
		kind string
		text string
	}
	var flushes []pendingFlush
	ds.mu.Lock()
	if ds.closed {
		ds.mu.Unlock()
		return
	}
	if ds.deltaKind != "" && ds.deltaKind != kind && ds.deltaBuf.Len() > 0 {
		flushes = append(flushes, pendingFlush{
			kind: ds.deltaKind,
			text: ds.deltaBuf.String(),
		})
		ds.deltaBuf.Reset()
		if ds.deltaTimer != nil {
			ds.deltaTimer.Stop()
			ds.deltaTimer = nil
		}
	}
	ds.deltaKind = kind
	ds.deltaBuf.WriteString(chunk)
	if ds.deltaBuf.Len() >= 512 {
		flushes = append(flushes, pendingFlush{
			kind: ds.deltaKind,
			text: ds.deltaBuf.String(),
		})
		ds.deltaBuf.Reset()
		ds.deltaKind = ""
		if ds.deltaTimer != nil {
			ds.deltaTimer.Stop()
			ds.deltaTimer = nil
		}
	} else if ds.deltaTimer == nil {
		ds.deltaTimer = time.AfterFunc(120*time.Millisecond, func() {
			ds.flushDeltas()
		})
	}
	ds.mu.Unlock()

	for _, fl := range flushes {
		if fl.kind != "" && fl.text != "" {
			ds.runner.emitEvent(ds.params.SessionID, ds.params.TaskID, fl.kind, "", map[string]any{
				"text":  fl.text,
				"delta": true,
			})
		}
	}
}

func (ds *driverSession) emitTextDelta(chunk string) {
	ds.emitDelta("assistant_message", chunk)
}

func (ds *driverSession) emitThinkingDelta(chunk string) {
	ds.emitDelta("thinking", chunk)
}

func (ds *driverSession) flushDeltas() {
	ds.mu.Lock()
	if ds.deltaTimer != nil {
		ds.deltaTimer.Stop()
		ds.deltaTimer = nil
	}
	kind := ds.deltaKind
	text := ds.deltaBuf.String()
	ds.deltaBuf.Reset()
	ds.deltaKind = ""
	ds.mu.Unlock()

	if kind != "" && text != "" {
		ds.runner.emitEvent(ds.params.SessionID, ds.params.TaskID, kind, "", map[string]any{
			"text":  text,
			"delta": true,
		})
	}
}

func (ds *driverSession) emitMessage(kind, text string) {
	if text == "" {
		return
	}
	ds.flushDeltas()
	ds.runner.emitEvent(ds.params.SessionID, ds.params.TaskID, kind, "", map[string]any{
		"text": text,
	})
}

func (ds *driverSession) emitToolCall(tool, command string, extra map[string]any) {
	ds.flushDeltas()
	payload := map[string]any{
		"tool":    tool,
		"command": command,
	}
	for k, v := range extra {
		payload[k] = v
	}
	ds.runner.emitEvent(ds.params.SessionID, ds.params.TaskID, "tool_call", "", payload)
}

func (ds *driverSession) emitToolResult(tool, text string, isError bool) {
	ds.flushDeltas()
	payload := map[string]any{
		"tool":     tool,
		"text":     text,
		"is_error": isError,
	}
	ds.runner.emitEvent(ds.params.SessionID, ds.params.TaskID, "tool_result", "", payload)
}

func (ds *driverSession) emitSystem(status, message string, extra map[string]any) {
	ds.flushDeltas()
	payload := map[string]any{"message": message}
	for k, v := range extra {
		payload[k] = v
	}
	ds.runner.emitEvent(ds.params.SessionID, ds.params.TaskID, "system", status, payload)
}

func (ds *driverSession) emitStderr(status, text string) {
	if text == "" {
		return
	}
	ds.appendStderrSample(text)
	ds.flushDeltas()
	ds.runner.emitEvent(ds.params.SessionID, ds.params.TaskID, "stderr", status, map[string]any{"text": text})
}

func (ds *driverSession) emitAuthRequired(loginProvider, message string) {
	ds.flushDeltas()
	norm := NormalizeLoginProvider(loginProvider)
	if norm == "" {
		norm = NormalizeLoginProvider(ds.provider)
	}
	_, _, loginCmd, _ := buildProviderLoginCommand(norm)
	if message == "" {
		message = fmt.Sprintf("%s のログインエラーが発生しました。UIから認証を完了して再実行してください。", norm)
	}
	ds.runner.emitEvent(ds.params.SessionID, ds.params.TaskID, "auth_required", "", map[string]any{
		"provider": norm,
		"command":  loginCmd,
		"message":  message,
	})
}

func (ds *driverSession) requestPermission(ctx context.Context, req permissionPrompt) (permissionDecision, error) {
	ds.flushDeltas()
	reqID := uuid.NewString()
	waitCh := make(chan permissionDecision, 1)

	ds.ar.permMu.Lock()
	ds.ar.permWaits[reqID] = waitCh
	ds.ar.permMu.Unlock()

	defer func() {
		ds.ar.permMu.Lock()
		delete(ds.ar.permWaits, reqID)
		ds.ar.permMu.Unlock()
	}()

	payload := map[string]any{
		"request_id": reqID,
		"tool":       req.Tool,
		"title":      req.Title,
		"command":    req.Command,
		"prompt":     req.Prompt,
		"work_dir":   req.WorkDir,
	}
	if req.RequestKind != "" {
		payload["request_kind"] = req.RequestKind
	}
	if len(req.Options) > 0 {
		payload["options"] = req.Options
	}
	if len(req.Questions) > 0 {
		payload["questions"] = req.Questions
	}
	ds.runner.emitEvent(ds.params.SessionID, ds.params.TaskID, "permission_request", "waiting_permission", payload)

	releaseAndNextStatus := func(defaultStatus string) string {
		ds.ar.permMu.Lock()
		delete(ds.ar.permWaits, reqID)
		hasMore := len(ds.ar.permWaits) > 0
		ds.ar.permMu.Unlock()
		if hasMore && defaultStatus == "running" {
			return "waiting_permission"
		}
		return defaultStatus
	}

	select {
	case dec := <-waitCh:
		ds.runner.emitEvent(ds.params.SessionID, ds.params.TaskID, "permission_response", releaseAndNextStatus("running"), map[string]any{
			"request_id": reqID,
			"approved":   dec.Approved,
			"decision":   dec.Decision,
			"option_id":  dec.OptionID,
			"reason":     dec.Reason,
		})
		return dec, nil
	case <-ctx.Done():
		ds.runner.emitEvent(ds.params.SessionID, ds.params.TaskID, "permission_response", releaseAndNextStatus("cancelled"), map[string]any{
			"request_id": reqID,
			"approved":   false,
			"decision":   "deny",
			"reason":     "cancelled",
		})
		return permissionDecision{Approved: false, Decision: "deny", Reason: "cancelled"}, ctx.Err()
	case <-time.After(15 * time.Minute):
		ds.runner.emitEvent(ds.params.SessionID, ds.params.TaskID, "permission_response", releaseAndNextStatus("running"), map[string]any{
			"request_id": reqID,
			"approved":   false,
			"decision":   "deny",
			"reason":     "timeout",
		})
		return permissionDecision{Approved: false, Decision: "deny", Reason: "timeout"}, errors.New("permission request timed out")
	}
}

// buildPromptWithAttachmentNotes appends saved host attachment paths to the user prompt text.
func buildPromptWithAttachmentNotes(prompt string, attachments []savedAttachment) (string, []string) {
	var imagePaths []string
	if len(attachments) == 0 {
		return prompt, nil
	}
	var sb strings.Builder
	sb.WriteString(strings.TrimSpace(prompt))
	sb.WriteString("\n\n[Attached files saved on host:]")
	for _, att := range attachments {
		sb.WriteString(fmt.Sprintf("\n- %s (%s): %s", att.Name, att.MimeType, att.Path))
		if strings.HasPrefix(strings.ToLower(att.MimeType), "image/") {
			imagePaths = append(imagePaths, att.Path)
		}
	}
	return sb.String(), imagePaths
}

// lineCallbackWriter implements io.Writer and invokes onLine for each completed line.
// Using it directly on exec.Cmd.Stderr together with cmd.WaitDelay avoids indefinite
// blocks when a descendant process inherits stderr and outlives the direct child.
type lineCallbackWriter struct {
	mu     sync.Mutex
	buf    strings.Builder
	onLine func(string)
}

func newLineCallbackWriter(onLine func(string)) *lineCallbackWriter {
	return &lineCallbackWriter{onLine: onLine}
}

func (w *lineCallbackWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	var lines []string
	for _, b := range p {
		if b == '\n' {
			lines = append(lines, strings.TrimSuffix(w.buf.String(), "\r"))
			w.buf.Reset()
		} else if w.buf.Len() < 512*1024 {
			w.buf.WriteByte(b)
		}
	}
	w.mu.Unlock()
	if w.onLine != nil {
		for _, line := range lines {
			w.onLine(line)
		}
	}
	return len(p), nil
}

func (w *lineCallbackWriter) Flush() {
	w.mu.Lock()
	rem := strings.TrimSuffix(w.buf.String(), "\r")
	w.buf.Reset()
	w.mu.Unlock()
	if rem != "" && w.onLine != nil {
		w.onLine(rem)
	}
}

// -----------------------------------------------------------------------------
// Shared newline-delimited JSON-RPC 2.0 stdio transport (used by agy ACP & Codex app-server)
// -----------------------------------------------------------------------------

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *rpcError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("rpc error (%d): %s", e.Code, e.Message)
}

type rpcEnvelope struct {
	JSONRPC string          `json:"jsonrpc,omitempty"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type jsonRPCConn struct {
	w       io.Writer
	writeMu sync.Mutex
	nextID  atomic.Int64

	pendMu  sync.Mutex
	pending map[string]chan rpcEnvelope

	onNotification func(method string, params json.RawMessage)
	onRequest      func(ctx context.Context, method string, params json.RawMessage) (any, *rpcError)

	done chan struct{}
	err  error
}

func newJSONRPCConn(
	r io.Reader,
	w io.Writer,
	onNotification func(method string, params json.RawMessage),
	onRequest func(ctx context.Context, method string, params json.RawMessage) (any, *rpcError),
) *jsonRPCConn {
	c := &jsonRPCConn{
		w:              w,
		pending:        make(map[string]chan rpcEnvelope),
		onNotification: onNotification,
		onRequest:      onRequest,
		done:           make(chan struct{}),
	}
	go c.readLoop(r)
	return c
}

const maxJSONRPCLineBytes = 64 * 1024 * 1024

func (c *jsonRPCConn) readLoop(r io.Reader) {
	defer func() {
		close(c.done)
		c.pendMu.Lock()
		for k, ch := range c.pending {
			close(ch)
			delete(c.pending, k)
		}
		c.pendMu.Unlock()
	}()

	br := bufio.NewReaderSize(r, 64*1024)
	for {
		lineBytes, err := readLineBounded(br, maxJSONRPCLineBytes)
		if len(lineBytes) > 0 {
			line := strings.TrimSpace(string(lineBytes))
			if line != "" && strings.HasPrefix(line, "{") {
				var env rpcEnvelope
				if json.Unmarshal([]byte(line), &env) == nil {
					// Case 1: Server-initiated request (has both method and id)
					if env.Method != "" && len(env.ID) > 0 && string(env.ID) != "null" {
						idCopy := append(json.RawMessage(nil), env.ID...)
						methodCopy := env.Method
						paramsCopy := append(json.RawMessage(nil), env.Params...)
						go func() {
							var res any
							var rerr *rpcError
							if c.onRequest != nil {
								res, rerr = c.onRequest(context.Background(), methodCopy, paramsCopy)
							} else {
								rerr = &rpcError{Code: -32601, Message: "method not handled: " + methodCopy}
							}
							_ = c.reply(idCopy, res, rerr)
						}()
					} else if env.Method != "" {
						// Case 2: Notification (has method, no id)
						if c.onNotification != nil {
							c.onNotification(env.Method, env.Params)
						}
					} else if len(env.ID) > 0 && string(env.ID) != "null" {
						// Case 3: Response to our Call (has id, no method)
						key := normalizeRPCID(env.ID)
						c.pendMu.Lock()
						ch, ok := c.pending[key]
						if ok {
							delete(c.pending, key)
						}
						c.pendMu.Unlock()
						if ok {
							ch <- env
						}
					}
				}
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				c.err = err
			}
			return
		}
	}
}

func readLineBounded(br *bufio.Reader, maxBytes int) ([]byte, error) {
	var buf []byte
	exceeded := false
	for {
		chunk, isPrefix, err := br.ReadLine()
		if len(chunk) > 0 && !exceeded {
			if len(buf)+len(chunk) <= maxBytes {
				buf = append(buf, chunk...)
			} else {
				exceeded = true
				buf = nil
			}
		}
		if err != nil {
			if exceeded {
				return nil, err
			}
			return buf, err
		}
		if !isPrefix {
			if exceeded {
				return nil, nil
			}
			return buf, nil
		}
	}
}

func normalizeRPCID(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	var num int64
	if json.Unmarshal(raw, &num) == nil {
		return fmt.Sprintf("n:%d", num)
	}
	var str string
	if json.Unmarshal(raw, &str) == nil {
		return "s:" + str
	}
	return s
}

func (c *jsonRPCConn) writeJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.w.Write(b)
	return err
}

func (c *jsonRPCConn) Notify(method string, params any) error {
	msg := map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
	}
	if params != nil {
		msg["params"] = params
	}
	return c.writeJSON(msg)
}

func (c *jsonRPCConn) reply(id json.RawMessage, result any, rerr *rpcError) error {
	msg := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
	}
	if rerr != nil {
		msg["error"] = rerr
	} else {
		if result == nil {
			result = map[string]any{}
		}
		msg["result"] = result
	}
	return c.writeJSON(msg)
}

func (c *jsonRPCConn) Call(ctx context.Context, method string, params any, out any) error {
	id := c.nextID.Add(1)
	key := fmt.Sprintf("n:%d", id)
	ch := make(chan rpcEnvelope, 1)

	c.pendMu.Lock()
	select {
	case <-c.done:
		c.pendMu.Unlock()
		return errors.New("rpc connection closed")
	default:
		c.pending[key] = ch
	}
	c.pendMu.Unlock()

	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
	}
	if params != nil {
		req["params"] = params
	}
	if err := c.writeJSON(req); err != nil {
		c.pendMu.Lock()
		delete(c.pending, key)
		c.pendMu.Unlock()
		return err
	}

	select {
	case env, ok := <-ch:
		if !ok {
			return errors.New("rpc connection closed before response")
		}
		if env.Error != nil {
			return env.Error
		}
		if out != nil && len(env.Result) > 0 {
			if err := json.Unmarshal(env.Result, out); err != nil {
				return fmt.Errorf("decode %s result: %w", method, err)
			}
		}
		return nil
	case <-ctx.Done():
		c.pendMu.Lock()
		delete(c.pending, key)
		c.pendMu.Unlock()
		return ctx.Err()
	}
}
