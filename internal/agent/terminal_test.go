package agent

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elda27/vibe-planet/internal/hub"
)

// @owasp OWASP-A01-17, ASVS-V08-10
func TestResolveSessionWorkDirForShell(t *testing.T) {
	stateDir := t.TempDir()
	allowed := t.TempDir()
	outside := t.TempDir()

	d := NewDaemon(stateDir, []string{allowed})

	// Empty path defaults to the first existing allowed root
	got, err := d.resolveSessionWorkDir("")
	if err != nil {
		t.Fatalf("resolveSessionWorkDir empty failed: %v", err)
	}
	wantAllowed, _ := filepath.EvalSymlinks(allowed)
	if got != wantAllowed {
		t.Fatalf("got %q, want %q", got, wantAllowed)
	}

	// Explicit path inside allowed root passes
	gotExplicit, err := d.resolveSessionWorkDir(allowed)
	if err != nil {
		t.Fatalf("resolveSessionWorkDir explicit failed: %v", err)
	}
	if gotExplicit != wantAllowed {
		t.Fatalf("got %q, want %q", gotExplicit, wantAllowed)
	}

	// Path outside allowed_roots is rejected
	if _, err := d.resolveSessionWorkDir(outside); err == nil {
		t.Fatal("expected outside path to be rejected")
	}

	// Protected agent stateDir is rejected even if attempted
	if _, err := d.resolveSessionWorkDir(stateDir); err == nil {
		t.Fatal("expected protected stateDir to be rejected")
	}

	// Managed Git worktree inside stateDir/worktrees is allowed for shell access
	managedWorktree := filepath.Join(stateDir, "worktrees", "repo-feat-shell")
	if err := os.MkdirAll(managedWorktree, 0o755); err != nil {
		t.Fatalf("mkdir managed worktree: %v", err)
	}
	gotManagedWT, err := d.resolveSessionWorkDir(managedWorktree)
	if err != nil {
		t.Fatalf("resolveSessionWorkDir managed worktree failed: %v", err)
	}
	wantManagedWT, _ := filepath.EvalSymlinks(managedWorktree)
	if gotManagedWT != wantManagedWT {
		t.Fatalf("got managed worktree %q, want %q", gotManagedWT, wantManagedWT)
	}

	// Non-existent subdirectory INSIDE allowed_roots falls back safely to the existing allowed root
	// instead of crashing subprocess startup with chdir: no such file or directory.
	missingInside := filepath.Join(allowed, "deleted-repo")
	gotFallback, err := d.resolveSessionWorkDir(missingInside)
	if err != nil {
		t.Fatalf("resolveSessionWorkDir missing inside allowed_root failed: %v", err)
	}
	if gotFallback != wantAllowed {
		t.Fatalf("expected fallback to %q when authorized subdir is missing, got %q", wantAllowed, gotFallback)
	}

	// Non-existent path OUTSIDE allowed_roots is still rejected (never falls back across sandbox boundary)
	missingOutside := filepath.Join(outside, "nope")
	if _, err := d.resolveSessionWorkDir(missingOutside); err == nil {
		t.Fatal("expected missing path outside allowed_roots to be rejected")
	}
}

// @owasp OWASP-A06-07, ASVS-V15-06
func TestTerminalManagerConcurrencyLimitIdleTimeoutAndProcessGroupCleanup(t *testing.T) {
	workDir := t.TempDir()

	t.Run("enforces concurrent PTY session limit", func(t *testing.T) {
		tm := NewTerminalManager(func(string, string) {}, func(string, int, string) {})
		defer tm.CloseAll()
		tm.SetMaxSessions(2)

		if err := tm.OpenCommand(hub.TerminalOpenParams{TerminalID: "t1", Cols: 80, Rows: 24}, workDir, "sh", []string{"-c", "sleep 30"}, SanitizedEnv(workDir)); err != nil {
			t.Fatalf("open t1: %v", err)
		}
		if err := tm.OpenCommand(hub.TerminalOpenParams{TerminalID: "t2", Cols: 80, Rows: 24}, workDir, "sh", []string{"-c", "sleep 30"}, SanitizedEnv(workDir)); err != nil {
			t.Fatalf("open t2: %v", err)
		}
		if err := tm.OpenCommand(hub.TerminalOpenParams{TerminalID: "t3", Cols: 80, Rows: 24}, workDir, "sh", []string{"-c", "sleep 30"}, SanitizedEnv(workDir)); err == nil {
			t.Fatal("expected 3rd concurrent PTY session to be rejected by maxSessions limit")
		}
		tm.Close("t1")
		if err := tm.OpenCommand(hub.TerminalOpenParams{TerminalID: "t3", Cols: 80, Rows: 24}, workDir, "sh", []string{"-c", "sleep 30"}, SanitizedEnv(workDir)); err != nil {
			t.Fatalf("expected t3 to succeed after closing t1, got %v", err)
		}
	})

	t.Run("disconnects idle PTY automatically", func(t *testing.T) {
		exited := make(chan string, 1)
		tm := NewTerminalManager(func(string, string) {}, func(id string, _ int, _ string) {
			select {
			case exited <- id:
			default:
			}
		})
		defer tm.CloseAll()
		tm.SetIdleTimeout(200 * time.Millisecond)

		if err := tm.OpenCommand(hub.TerminalOpenParams{TerminalID: "idle-1", Cols: 80, Rows: 24}, workDir, "sh", []string{"-c", "sleep 30"}, SanitizedEnv(workDir)); err != nil {
			t.Fatalf("open idle-1: %v", err)
		}
		select {
		case id := <-exited:
			if id != "idle-1" {
				t.Fatalf("unexpected exited id %q", id)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("expected idle PTY to be terminated automatically after idle timeout")
		}
	})

	t.Run("terminates entire PTY process group on Close preventing orphan children", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX shell process group probe requires unix")
		}
		var mu sync.Mutex
		var outBuf strings.Builder
		gotChildPID := make(chan int, 1)

		tm := NewTerminalManager(func(_ string, dataB64 string) {
			raw, _ := base64.StdEncoding.DecodeString(dataB64)
			mu.Lock()
			outBuf.Write(raw)
			text := outBuf.String()
			mu.Unlock()
			for _, line := range strings.Split(text, "\n") {
				line = strings.TrimSpace(line)
				if strings.HasPrefix(line, "CHILD_PID=") {
					if pid, err := strconv.Atoi(strings.TrimPrefix(line, "CHILD_PID=")); err == nil && pid > 0 {
						select {
						case gotChildPID <- pid:
						default:
						}
					}
				}
			}
		}, func(string, int, string) {})
		defer tm.CloseAll()

		// Spawn a background child process in the PTY session and print its PID
		script := "sleep 60 & echo CHILD_PID=$!; wait"
		if err := tm.OpenCommand(hub.TerminalOpenParams{TerminalID: "pgid-1", Cols: 80, Rows: 24}, workDir, "sh", []string{"-c", script}, SanitizedEnv(workDir)); err != nil {
			t.Fatalf("open pgid-1: %v", err)
		}

		var childPID int
		select {
		case childPID = <-gotChildPID:
		case <-time.After(3 * time.Second):
			t.Fatal("did not observe background child PID from PTY")
		}

		// Close PTY — must kill entire process group (-pgid), including the background sleep child
		tm.Close("pgid-1")

		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if !testIsProcessAlive(childPID) {
				return // Child process is dead/reaped!
			}
			time.Sleep(25 * time.Millisecond)
		}
		testForceKillPID(childPID)
		t.Fatalf("background child process %d survived PTY Close (orphan shell leak)", childPID)
	})
}

// @owasp OWASP-A07-08, ASVS-V12-06
func TestAgentDisconnectImmediatelyTerminatesRunningPTYs(t *testing.T) {
	stateDir := t.TempDir()
	allowed := t.TempDir()
	d := NewDaemon(stateDir, []string{allowed})

	exited := make(chan string, 2)
	d.terminals = NewTerminalManager(func(string, string) {}, func(id string, _ int, _ string) {
		exited <- id
	})
	if err := d.terminals.OpenCommand(hub.TerminalOpenParams{TerminalID: "revoked-pty", Cols: 80, Rows: 24}, allowed, "sh", []string{"-c", "sleep 30"}, SanitizedEnv(allowed)); err != nil {
		t.Fatalf("open revoked-pty: %v", err)
	}
	if d.terminals.ActiveCount() != 1 {
		t.Fatalf("expected 1 active PTY, got %d", d.terminals.ActiveCount())
	}

	// Simulate control-plane disconnect / certificate revocation cleanup
	d.cleanupOnControlPlaneDisconnect()

	if d.terminals.ActiveCount() != 0 {
		t.Fatalf("expected 0 active PTYs immediately after disconnect cleanup, got %d", d.terminals.ActiveCount())
	}
	select {
	case id := <-exited:
		if id != "revoked-pty" {
			t.Fatalf("unexpected exited id %q", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected running PTY process to exit immediately on agent disconnect/revocation")
	}
}

func TestTerminalManagerReplayBufferAndAttach(t *testing.T) {
	workDir := t.TempDir()

	t.Run("full replay, incremental delta attach, resize, and not-found", func(t *testing.T) {
		var mu sync.Mutex
		var lastSeq uint64
		var combined strings.Builder
		gotMarker := make(chan string, 10)

		tm := NewTerminalManagerWithSeq(func(_ string, dataB64 string, seq uint64) {
			raw, _ := base64.StdEncoding.DecodeString(dataB64)
			mu.Lock()
			if seq > lastSeq {
				lastSeq = seq
			}
			combined.Write(raw)
			text := combined.String()
			mu.Unlock()
			if strings.Contains(text, "FIRST_MARKER") {
				select {
				case gotMarker <- "FIRST_MARKER":
				default:
				}
			}
			if strings.Contains(text, "SECOND_MARKER") {
				select {
				case gotMarker <- "SECOND_MARKER":
				default:
				}
			}
		}, func(string, int, string) {})
		defer tm.CloseAll()

		if err := tm.OpenCommand(hub.TerminalOpenParams{TerminalID: "reattach-1", Cols: 80, Rows: 24}, workDir, "sh", nil, SanitizedEnv(workDir)); err != nil {
			t.Fatalf("open shell: %v", err)
		}
		if err := tm.Input(hub.TerminalInputParams{
			TerminalID: "reattach-1",
			DataB64:    base64.StdEncoding.EncodeToString([]byte("printf '%s_%s\\n' FIRST MARKER\n")),
		}); err != nil {
			t.Fatalf("input first: %v", err)
		}

		waitFor := func(want string) {
			t.Helper()
			deadline := time.After(3 * time.Second)
			for {
				select {
				case m := <-gotMarker:
					if m == want {
						return
					}
				case <-deadline:
					mu.Lock()
					got := combined.String()
					mu.Unlock()
					t.Fatalf("timed out waiting for %q, output=%q", want, got)
				}
			}
		}
		waitFor("FIRST_MARKER")

		// 1. Fresh attach (after_seq = 0) replays full buffer including FIRST_MARKER and applies resize
		res1, err := tm.Attach(hub.TerminalAttachParams{
			TerminalID: "reattach-1",
			AfterSeq:   0,
			Cols:       110,
			Rows:       34,
		})
		if err != nil {
			t.Fatalf("attach full: %v", err)
		}
		if res1.Cols != 110 || res1.Rows != 34 {
			t.Fatalf("expected resized dims 110x34, got %dx%d", res1.Cols, res1.Rows)
		}
		replay1, _ := base64.StdEncoding.DecodeString(res1.ReplayB64)
		if !strings.Contains(string(replay1), "FIRST_MARKER") {
			t.Fatalf("expected full replay to include FIRST_MARKER, got %q", string(replay1))
		}
		if res1.Seq == 0 {
			t.Fatalf("expected non-zero seq after output")
		}

		// 2. Produce more output and attach incrementally from res1.Seq
		if err := tm.Input(hub.TerminalInputParams{
			TerminalID: "reattach-1",
			DataB64:    base64.StdEncoding.EncodeToString([]byte("printf '%s_%s\\n' SECOND MARKER\n")),
		}); err != nil {
			t.Fatalf("input second: %v", err)
		}
		waitFor("SECOND_MARKER")

		res2, err := tm.Attach(hub.TerminalAttachParams{
			TerminalID: "reattach-1",
			AfterSeq:   res1.Seq,
		})
		if err != nil {
			t.Fatalf("attach incremental: %v", err)
		}
		if res2.Truncated {
			t.Fatalf("expected non-truncated incremental replay")
		}
		replay2, _ := base64.StdEncoding.DecodeString(res2.ReplayB64)
		if !strings.Contains(string(replay2), "SECOND_MARKER") {
			t.Fatalf("expected incremental replay to include SECOND_MARKER, got %q", string(replay2))
		}
		if strings.Contains(string(replay2), "FIRST_MARKER") {
			t.Fatalf("incremental replay should not duplicate FIRST_MARKER, got %q", string(replay2))
		}

		// 3. Reattach at current head returns empty replay
		res3, err := tm.Attach(hub.TerminalAttachParams{
			TerminalID: "reattach-1",
			AfterSeq:   res2.Seq,
		})
		if err != nil {
			t.Fatalf("attach at head: %v", err)
		}
		if res3.ReplayB64 != "" {
			t.Fatalf("expected empty replay at head, got %q", res3.ReplayB64)
		}

		// 4. Nonexistent terminal returns ErrTerminalNotFound
		if _, err := tm.Attach(hub.TerminalAttachParams{TerminalID: "missing"}); err != ErrTerminalNotFound {
			t.Fatalf("expected ErrTerminalNotFound, got %v", err)
		}
	})

	t.Run("replay buffer bounds memory and signals truncation", func(t *testing.T) {
		rb := newPTYReplayBuffer(16)
		_, end1 := rb.Append([]byte("0123456789")) // 0..10
		if end1 != 10 {
			t.Fatalf("end1 = %d, want 10", end1)
		}
		_, end2 := rb.Append([]byte("abcdefghij")) // 10..20, base becomes 4 ("456789abcdefghij")
		if end2 != 20 {
			t.Fatalf("end2 = %d, want 20", end2)
		}
		snap, _, end, truncated := rb.ReadSince(2)
		if !truncated || end != 20 || string(snap) != "456789abcdefghij" {
			t.Fatalf("ReadSince(2) = (%q, end=%d, trunc=%v), want truncated tail", string(snap), end, truncated)
		}
		snap2, _, end2b, truncated2 := rb.ReadSince(10)
		if truncated2 || end2b != 20 || string(snap2) != "abcdefghij" {
			t.Fatalf("ReadSince(10) = (%q, end=%d, trunc=%v), want exact delta", string(snap2), end2b, truncated2)
		}
	})
}
