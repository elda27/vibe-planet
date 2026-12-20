package agent

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/elda27/vibe-planet/internal/hub"
)

type ptyBackend interface {
	Read(p []byte) (int, error)
	Write(p []byte) (int, error)
	Resize(cols, rows uint16) error
	Wait() (exitCode int, err error)
	Terminate()
	Close() error
}

const (
	defaultMaxPTYSessions        = 8
	defaultPTYIdleTimeout        = 30 * time.Minute
	defaultPTYReplayBufferBytes  = 256 * 1024 // 256 KiB scrollback replay per session
)

var ErrTerminalNotFound = errors.New("terminal session not found")

type ptyReplayBuffer struct {
	mu         sync.Mutex
	maxBytes   int
	data       []byte
	baseOffset uint64
	endOffset  uint64
}

func newPTYReplayBuffer(maxBytes int) *ptyReplayBuffer {
	if maxBytes <= 0 {
		maxBytes = defaultPTYReplayBufferBytes
	}
	return &ptyReplayBuffer{
		maxBytes: maxBytes,
	}
}

func (rb *ptyReplayBuffer) Append(chunk []byte) (startOffset, endOffset uint64) {
	rb.mu.Lock()
	defer rb.mu.Unlock()
	startOffset = rb.endOffset
	if len(chunk) == 0 {
		return startOffset, rb.endOffset
	}
	rb.endOffset += uint64(len(chunk))
	if len(chunk) >= rb.maxBytes {
		tail := chunk[len(chunk)-rb.maxBytes:]
		if cap(rb.data) < rb.maxBytes {
			rb.data = make([]byte, rb.maxBytes)
		} else {
			rb.data = rb.data[:rb.maxBytes]
		}
		copy(rb.data, tail)
		rb.baseOffset = rb.endOffset - uint64(len(rb.data))
		return startOffset, rb.endOffset
	}
	total := len(rb.data) + len(chunk)
	if total <= rb.maxBytes {
		rb.data = append(rb.data, chunk...)
		return startOffset, rb.endOffset
	}
	excess := total - rb.maxBytes
	keep := len(rb.data) - excess
	if keep > 0 {
		copy(rb.data, rb.data[excess:])
		rb.data = rb.data[:keep]
	} else {
		rb.data = rb.data[:0]
	}
	rb.data = append(rb.data, chunk...)
	rb.baseOffset += uint64(excess)
	return startOffset, rb.endOffset
}

func (rb *ptyReplayBuffer) ReadSince(afterOffset uint64) (snapshot []byte, baseOffset, endOffset uint64, truncated bool) {
	rb.mu.Lock()
	defer rb.mu.Unlock()
	endOffset = rb.endOffset
	if afterOffset == 0 {
		if len(rb.data) > 0 {
			snapshot = make([]byte, len(rb.data))
			copy(snapshot, rb.data)
		}
		return snapshot, rb.baseOffset, rb.endOffset, rb.baseOffset > 0
	}
	if afterOffset >= rb.endOffset {
		return nil, rb.endOffset, rb.endOffset, false
	}
	if afterOffset < rb.baseOffset {
		if len(rb.data) > 0 {
			snapshot = make([]byte, len(rb.data))
			copy(snapshot, rb.data)
		}
		return snapshot, rb.baseOffset, rb.endOffset, true
	}
	rel := int(afterOffset - rb.baseOffset)
	if rel < len(rb.data) {
		snapshot = make([]byte, len(rb.data)-rel)
		copy(snapshot, rb.data[rel:])
	}
	return snapshot, afterOffset, rb.endOffset, false
}

type ptySession struct {
	id           string
	workDir      string
	backend      ptyBackend
	createdAt    time.Time
	sizeMu       sync.Mutex
	cols         uint16
	rows         uint16
	replay       *ptyReplayBuffer
	lastActivity atomic.Int64 // UnixNano
	stopWatch    chan struct{}
	stopOnce     sync.Once
}

func (ps *ptySession) touch() {
	ps.lastActivity.Store(time.Now().UnixNano())
}

func (ps *ptySession) terminate() {
	ps.stopOnce.Do(func() {
		close(ps.stopWatch)
	})
	if ps.backend != nil {
		ps.backend.Terminate()
	}
}

type TerminalManager struct {
	mu                sync.Mutex
	sessions          map[string]*ptySession
	maxSessions       int
	idleTimeout       time.Duration
	replayBufferBytes int
	emitOut           func(termID, dataB64 string, seq uint64)
	emitExit          func(termID string, exitCode int, errMsg string)
}

func NewTerminalManager(emitOut func(string, string), emitExit func(string, int, string)) *TerminalManager {
	return NewTerminalManagerWithSeq(func(termID, dataB64 string, _ uint64) {
		if emitOut != nil {
			emitOut(termID, dataB64)
		}
	}, emitExit)
}

func NewTerminalManagerWithSeq(emitOut func(termID, dataB64 string, seq uint64), emitExit func(string, int, string)) *TerminalManager {
	if emitOut == nil {
		emitOut = func(string, string, uint64) {}
	}
	if emitExit == nil {
		emitExit = func(string, int, string) {}
	}
	return &TerminalManager{
		sessions:          make(map[string]*ptySession),
		maxSessions:       defaultMaxPTYSessions,
		idleTimeout:       defaultPTYIdleTimeout,
		replayBufferBytes: defaultPTYReplayBufferBytes,
		emitOut:           emitOut,
		emitExit:          emitExit,
	}
}

func (tm *TerminalManager) SetReplayBufferBytes(maxBytes int) {
	tm.mu.Lock()
	if maxBytes > 0 {
		tm.replayBufferBytes = maxBytes
	}
	tm.mu.Unlock()
}

func (tm *TerminalManager) SetMaxSessions(max int) {
	tm.mu.Lock()
	if max > 0 {
		tm.maxSessions = max
	}
	tm.mu.Unlock()
}

func (tm *TerminalManager) SetIdleTimeout(d time.Duration) {
	tm.mu.Lock()
	tm.idleTimeout = d
	tm.mu.Unlock()
}

func (tm *TerminalManager) ActiveCount() int {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	return len(tm.sessions)
}

func resolveInteractiveShellForOS(goos string, getenv func(string) string, lookPath func(string) (string, error)) string {
	get := func(k string) string {
		if getenv == nil {
			return ""
		}
		return strings.TrimSpace(getenv(k))
	}
	if custom := get("VP_SHELL"); custom != "" {
		return custom
	}
	if sh := get("SHELL"); sh != "" {
		return sh
	}
	if goos == "windows" {
		if lookPath != nil {
			for _, cand := range []string{"pwsh.exe", "pwsh", "powershell.exe", "powershell"} {
				if p, err := lookPath(cand); err == nil && p != "" {
					return p
				}
			}
		}
		if comspec := get("COMSPEC"); comspec != "" {
			return comspec
		}
		return "cmd.exe"
	}
	if lookPath != nil {
		if _, err := lookPath("bash"); err == nil {
			return "bash"
		}
	}
	return "sh"
}

// normalizeWindowsEnv deduplicates environment variables case-insensitively (last wins)
// and sorts them alphabetically by uppercase key name as required by Win32 CreateProcess
// with CREATE_UNICODE_ENVIRONMENT.
func normalizeWindowsEnv(env []string) []string {
	type entry struct {
		keyUpper string
		raw      string
	}
	byKey := make(map[string]string, len(env))
	for _, kv := range env {
		idx := strings.IndexByte(kv, '=')
		if idx <= 0 {
			continue
		}
		keyUpper := strings.ToUpper(kv[:idx])
		byKey[keyUpper] = kv
	}
	items := make([]entry, 0, len(byKey))
	for k, v := range byKey {
		items = append(items, entry{keyUpper: k, raw: v})
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].keyUpper < items[j].keyUpper
	})
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.raw
	}
	return out
}

// prepareWindowsPTYCommand wraps .cmd / .bat batch scripts with COMSPEC /c so
// CreateProcess inside ConPTY can launch npm-installed CLIs seamlessly.
func prepareWindowsPTYCommand(bin string, args []string, comspec string) (string, []string) {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(bin)))
	if ext == ".cmd" || ext == ".bat" {
		shell := strings.TrimSpace(comspec)
		if shell == "" {
			shell = "cmd.exe"
		}
		wrapped := make([]string, 0, len(args)+2)
		wrapped = append(wrapped, "/c", bin)
		wrapped = append(wrapped, args...)
		return shell, wrapped
	}
	return bin, args
}

func (tm *TerminalManager) Open(p hub.TerminalOpenParams, validatedWorkDir string) error {
	shell := resolveInteractiveShellForOS(runtime.GOOS, os.Getenv, exec.LookPath)
	return tm.OpenCommand(p, validatedWorkDir, shell, nil, SanitizedEnv(validatedWorkDir))
}

func (tm *TerminalManager) OpenCommand(p hub.TerminalOpenParams, validatedWorkDir, bin string, args, env []string) error {
	if p.TerminalID == "" {
		return errors.New("terminal_id is required")
	}
	if bin == "" {
		return errors.New("command binary is required")
	}

	tm.mu.Lock()
	maxSessions := tm.maxSessions
	if maxSessions <= 0 {
		maxSessions = defaultMaxPTYSessions
	}
	idleTimeout := tm.idleTimeout
	replayBytes := tm.replayBufferBytes
	_, replacing := tm.sessions[p.TerminalID]
	if !replacing && len(tm.sessions) >= maxSessions {
		tm.mu.Unlock()
		return fmt.Errorf("concurrent PTY session limit reached (max %d)", maxSessions)
	}
	tm.mu.Unlock()

	if len(env) == 0 {
		env = SanitizedEnv(validatedWorkDir)
	}

	cols, rows := p.Cols, p.Rows
	if cols == 0 {
		cols = 100
	}
	if rows == 0 {
		rows = 30
	}
	backend, err := startPTYProcess(validatedWorkDir, bin, args, env, cols, rows)
	if err != nil {
		return err
	}

	ps := &ptySession{
		id:        p.TerminalID,
		workDir:   validatedWorkDir,
		backend:   backend,
		createdAt: time.Now().UTC(),
		cols:      cols,
		rows:      rows,
		replay:    newPTYReplayBuffer(replayBytes),
		stopWatch: make(chan struct{}),
	}
	ps.touch()

	var old *ptySession
	tm.mu.Lock()
	if prev, ok := tm.sessions[p.TerminalID]; ok {
		old = prev
	} else if len(tm.sessions) >= maxSessions {
		tm.mu.Unlock()
		ps.terminate()
		_, _ = backend.Wait()
		_ = backend.Close()
		return fmt.Errorf("concurrent PTY session limit reached (max %d)", maxSessions)
	}
	tm.sessions[p.TerminalID] = ps
	tm.mu.Unlock()

	if old != nil {
		old.terminate()
	}

	if idleTimeout > 0 {
		go tm.watchIdle(ps, idleTimeout)
	}

	go func() {
		buf := make([]byte, 4096)
		for {
			n, rerr := backend.Read(buf)
			if n > 0 {
				ps.touch()
				_, endOffset := ps.replay.Append(buf[:n])
				tm.emitOut(p.TerminalID, base64.StdEncoding.EncodeToString(buf[:n]), endOffset)
			}
			if rerr != nil {
				if !errors.Is(rerr, io.EOF) {
					// normal on pty close
				}
				break
			}
		}
		exitCode, werr := backend.Wait()
		var errMsg string
		if werr != nil {
			errMsg = werr.Error()
		}
		ps.stopOnce.Do(func() { close(ps.stopWatch) })
		_ = backend.Close()
		tm.mu.Lock()
		if cur, ok := tm.sessions[p.TerminalID]; ok && cur == ps {
			delete(tm.sessions, p.TerminalID)
		}
		tm.mu.Unlock()
		tm.emitExit(p.TerminalID, exitCode, errMsg)
	}()

	return nil
}

func (tm *TerminalManager) watchIdle(ps *ptySession, idleTimeout time.Duration) {
	checkEvery := idleTimeout / 4
	if checkEvery < 25*time.Millisecond {
		checkEvery = 25 * time.Millisecond
	}
	if checkEvery > 5*time.Second {
		checkEvery = 5 * time.Second
	}
	ticker := time.NewTicker(checkEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ps.stopWatch:
			return
		case now := <-ticker.C:
			last := time.Unix(0, ps.lastActivity.Load())
			if now.Sub(last) >= idleTimeout {
				tm.Close(ps.id)
				return
			}
		}
	}
}

func (tm *TerminalManager) Input(p hub.TerminalInputParams) error {
	tm.mu.Lock()
	ps, ok := tm.sessions[p.TerminalID]
	tm.mu.Unlock()
	if !ok {
		return ErrTerminalNotFound
	}
	raw, err := base64.StdEncoding.DecodeString(p.DataB64)
	if err != nil {
		return err
	}
	ps.touch()
	_, err = ps.backend.Write(raw)
	return err
}

func (tm *TerminalManager) Resize(p hub.TerminalResizeParams) error {
	tm.mu.Lock()
	ps, ok := tm.sessions[p.TerminalID]
	tm.mu.Unlock()
	if !ok {
		return ErrTerminalNotFound
	}
	ps.touch()
	if err := ps.backend.Resize(p.Cols, p.Rows); err != nil {
		return err
	}
	ps.sizeMu.Lock()
	ps.cols = p.Cols
	ps.rows = p.Rows
	ps.sizeMu.Unlock()
	return nil
}

func (tm *TerminalManager) Attach(p hub.TerminalAttachParams) (hub.TerminalAttachResult, error) {
	if p.TerminalID == "" {
		return hub.TerminalAttachResult{}, errors.New("terminal_id is required")
	}
	tm.mu.Lock()
	ps, ok := tm.sessions[p.TerminalID]
	tm.mu.Unlock()
	if !ok {
		return hub.TerminalAttachResult{}, ErrTerminalNotFound
	}
	ps.touch()

	if p.Cols > 0 && p.Rows > 0 {
		if err := ps.backend.Resize(p.Cols, p.Rows); err == nil {
			ps.sizeMu.Lock()
			ps.cols = p.Cols
			ps.rows = p.Rows
			ps.sizeMu.Unlock()
		}
	}

	ps.sizeMu.Lock()
	cols, rows := ps.cols, ps.rows
	ps.sizeMu.Unlock()

	snapshot, _, endOffset, truncated := ps.replay.ReadSince(p.AfterSeq)
	res := hub.TerminalAttachResult{
		TerminalID: ps.id,
		WorkDir:    ps.workDir,
		Cols:       cols,
		Rows:       rows,
		Seq:        endOffset,
		Truncated:  truncated,
	}
	if len(snapshot) > 0 {
		res.ReplayB64 = base64.StdEncoding.EncodeToString(snapshot)
	}
	return res, nil
}

func (tm *TerminalManager) List() []hub.TerminalSessionSummary {
	tm.mu.Lock()
	out := make([]hub.TerminalSessionSummary, 0, len(tm.sessions))
	for _, ps := range tm.sessions {
		ps.sizeMu.Lock()
		cols, rows := ps.cols, ps.rows
		ps.sizeMu.Unlock()
		out = append(out, hub.TerminalSessionSummary{
			TerminalID:     ps.id,
			WorkDir:        ps.workDir,
			Cols:           cols,
			Rows:           rows,
			CreatedAt:      ps.createdAt,
			LastActivityAt: time.Unix(0, ps.lastActivity.Load()).UTC(),
		})
	}
	tm.mu.Unlock()
	return out
}

func (tm *TerminalManager) Close(termID string) {
	tm.mu.Lock()
	ps, ok := tm.sessions[termID]
	if ok {
		delete(tm.sessions, termID)
	}
	tm.mu.Unlock()
	if ok {
		ps.terminate()
	}
}

func (tm *TerminalManager) CloseAll() {
	tm.mu.Lock()
	all := make([]*ptySession, 0, len(tm.sessions))
	for id, ps := range tm.sessions {
		all = append(all, ps)
		delete(tm.sessions, id)
	}
	tm.mu.Unlock()
	for _, ps := range all {
		ps.terminate()
	}
}
