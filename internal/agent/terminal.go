package agent

import (
	"encoding/base64"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"

	"github.com/creack/pty"
	"github.com/elda27/vibe-planet/internal/hub"
)

type ptySession struct {
	id   string
	cmd  *exec.Cmd
	ptmx *os.File
}

type TerminalManager struct {
	mu       sync.Mutex
	sessions map[string]*ptySession
	emitOut  func(termID, dataB64 string)
	emitExit func(termID string, exitCode int, errMsg string)
}

func NewTerminalManager(emitOut func(string, string), emitExit func(string, int, string)) *TerminalManager {
	return &TerminalManager{
		sessions: make(map[string]*ptySession),
		emitOut:  emitOut,
		emitExit: emitExit,
	}
}

func (tm *TerminalManager) Open(p hub.TerminalOpenParams, validatedWorkDir string) error {
	shell := os.Getenv("SHELL")
	if shell == "" {
		if _, err := exec.LookPath("bash"); err == nil {
			shell = "bash"
		} else {
			shell = "sh"
		}
	}
	return tm.OpenCommand(p, validatedWorkDir, shell, nil, SanitizedEnv(validatedWorkDir))
}

func (tm *TerminalManager) OpenCommand(p hub.TerminalOpenParams, validatedWorkDir, bin string, args, env []string) error {
	if p.TerminalID == "" {
		return errors.New("terminal_id is required")
	}
	if bin == "" {
		return errors.New("command binary is required")
	}
	cmd := exec.Command(bin, args...)
	cmd.Dir = validatedWorkDir
	if len(env) > 0 {
		cmd.Env = env
	} else {
		cmd.Env = SanitizedEnv(validatedWorkDir)
	}

	cols, rows := p.Cols, p.Rows
	if cols == 0 {
		cols = 100
	}
	if rows == 0 {
		rows = 30
	}
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: cols, Rows: rows})
	if err != nil {
		return err
	}

	ps := &ptySession{id: p.TerminalID, cmd: cmd, ptmx: ptmx}
	tm.mu.Lock()
	if old, ok := tm.sessions[p.TerminalID]; ok {
		_ = old.ptmx.Close()
		if old.cmd.Process != nil {
			_ = old.cmd.Process.Kill()
		}
	}
	tm.sessions[p.TerminalID] = ps
	tm.mu.Unlock()

	go func() {
		buf := make([]byte, 4096)
		for {
			n, rerr := ptmx.Read(buf)
			if n > 0 {
				tm.emitOut(p.TerminalID, base64.StdEncoding.EncodeToString(buf[:n]))
			}
			if rerr != nil {
				if !errors.Is(rerr, io.EOF) {
					// normal on pty close
				}
				break
			}
		}
		exitCode := 0
		var errMsg string
		if werr := cmd.Wait(); werr != nil {
			var ee *exec.ExitError
			if errors.As(werr, &ee) {
				exitCode = ee.ExitCode()
			} else {
				errMsg = werr.Error()
			}
		}
		_ = ptmx.Close()
		tm.mu.Lock()
		if cur, ok := tm.sessions[p.TerminalID]; ok && cur == ps {
			delete(tm.sessions, p.TerminalID)
		}
		tm.mu.Unlock()
		tm.emitExit(p.TerminalID, exitCode, errMsg)
	}()

	return nil
}

func (tm *TerminalManager) Input(p hub.TerminalInputParams) error {
	tm.mu.Lock()
	ps, ok := tm.sessions[p.TerminalID]
	tm.mu.Unlock()
	if !ok {
		return errors.New("terminal session not found")
	}
	raw, err := base64.StdEncoding.DecodeString(p.DataB64)
	if err != nil {
		return err
	}
	_, err = ps.ptmx.Write(raw)
	return err
}

func (tm *TerminalManager) Resize(p hub.TerminalResizeParams) error {
	tm.mu.Lock()
	ps, ok := tm.sessions[p.TerminalID]
	tm.mu.Unlock()
	if !ok {
		return errors.New("terminal session not found")
	}
	return pty.Setsize(ps.ptmx, &pty.Winsize{Cols: p.Cols, Rows: p.Rows})
}

func (tm *TerminalManager) Close(termID string) {
	tm.mu.Lock()
	ps, ok := tm.sessions[termID]
	if ok {
		delete(tm.sessions, termID)
	}
	tm.mu.Unlock()
	if ok {
		_ = ps.ptmx.Close()
		if ps.cmd.Process != nil {
			_ = ps.cmd.Process.Kill()
		}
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
		_ = ps.ptmx.Close()
		if ps.cmd.Process != nil {
			_ = ps.cmd.Process.Kill()
		}
	}
}
