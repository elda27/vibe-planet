package agent

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// @owasp OWASP-A02-05, ASVS-V13-03
func TestSanitizedEnvCaseInsensitiveAndDeduplication(t *testing.T) {
	t.Setenv("vp_master_key", "lower-secret")
	t.Setenv("Vp_Token", "mixed-token")
	t.Setenv("database_uri", "postgres://lower")
	t.Setenv("Tunnel_Token", "mixed-tunnel")
	t.Setenv("vp_agent_key_path", "/secret/key")
	t.Setenv("term", "dumb")

	env := SanitizedEnv("/tmp/work")
	termCount := 0
	for _, kv := range env {
		upper := strings.ToUpper(kv)
		for _, blocked := range []string{
			"VP_MASTER_KEY=",
			"VP_TOKEN=",
			"DATABASE_URI=",
			"TUNNEL_TOKEN=",
			"VP_AGENT_KEY",
		} {
			if strings.HasPrefix(upper, blocked) {
				t.Fatalf("case-variant secret leaked into SanitizedEnv: %s", kv)
			}
		}
		if strings.HasPrefix(upper, "TERM=") {
			termCount++
			if kv != "TERM=xterm-256color" {
				t.Fatalf("expected TERM override to xterm-256color, got %q", kv)
			}
		}
	}
	if termCount != 1 {
		t.Fatalf("expected exactly 1 TERM entry after deduplication, got %d", termCount)
	}

	t.Setenv("display", ":0")
	t.Setenv("Browser", "chrome")
	t.Setenv("no_browser", "0")
	loginEnv := HeadlessLoginEnv("/tmp/work")
	noBrowserCount := 0
	for _, kv := range loginEnv {
		upper := strings.ToUpper(kv)
		if strings.HasPrefix(upper, "DISPLAY=") || strings.HasPrefix(upper, "BROWSER=") {
			t.Fatalf("case-variant desktop browser var leaked into HeadlessLoginEnv: %s", kv)
		}
		if strings.HasPrefix(upper, "NO_BROWSER=") {
			noBrowserCount++
			if kv != "NO_BROWSER=1" {
				t.Fatalf("expected NO_BROWSER=1, got %q", kv)
			}
		}
	}
	if noBrowserCount != 1 {
		t.Fatalf("expected exactly 1 NO_BROWSER entry, got %d", noBrowserCount)
	}
}

// @owasp OWASP-A01-10, ASVS-V05-02, ASVS-V05-03
func TestResolveSafePathRejectsWindowsDriveAndUNC(t *testing.T) {
	root := t.TempDir()

	for _, bad := range []string{
		`C:\Windows\System32\cmd.exe`,
		`c:/Users/evil/secret.txt`,
		`C:relative-drive.txt`,
		`\\evil-server\share\payload.txt`,
		`//evil-server/share/payload.txt`,
		`foo\..\..\outside.txt`,
	} {
		if got, err := ResolveSafePath(root, bad); err == nil {
			t.Fatalf("ResolveSafePath(%q) unexpectedly succeeded with %q", bad, got)
		}
	}

	// Normal relative path with Windows backslashes inside workspace stays contained
	safe, err := ResolveSafePath(root, `src\pkg\main.go`)
	if err != nil {
		t.Fatalf("ResolveSafePath with relative backslashes failed: %v", err)
	}
	wantSuffix := filepath.Join("src", "pkg", "main.go")
	if !strings.HasSuffix(safe, wantSuffix) {
		t.Fatalf("resolved path %q does not end with %q", safe, wantSuffix)
	}
}

func TestExpandTildeSupportsBackslash(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("no user home directory")
	}

	want := filepath.Join(home, "workspace", "demo")
	if got := expandTildePath(`~\workspace\demo`); got != want {
		t.Fatalf("expandTildePath backslash = %q, want %q", got, want)
	}
	if got := expandLeadingTilde(`~\workspace\demo`); got != want {
		t.Fatalf("expandLeadingTilde backslash = %q, want %q", got, want)
	}
	if got := expandTildePath("~/workspace/demo"); got != want {
		t.Fatalf("expandTildePath slash = %q, want %q", got, want)
	}
}

func TestResolveProviderBinForWindows(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "Users", "alice")
	appData := filepath.Join(home, "AppData", "Roaming")
	localAppData := filepath.Join(home, "AppData", "Local")
	npmDir := filepath.Join(appData, "npm")
	localBinDir := filepath.Join(home, ".local", "bin")

	if err := os.MkdirAll(npmDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(localBinDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// On Windows files do not have POSIX 0o111 execute bits (mode 0o644 must still match!)
	codexCmd := filepath.Join(npmDir, "codex.cmd")
	if err := os.WriteFile(codexCmd, []byte("@echo off\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	claudeExe := filepath.Join(localBinDir, "claude.exe")
	if err := os.WriteFile(claudeExe, []byte("MZ"), 0o644); err != nil {
		t.Fatal(err)
	}

	envLookup := func(key string) string {
		switch strings.ToUpper(key) {
		case "APPDATA":
			return appData
		case "LOCALAPPDATA":
			return localAppData
		case "PATHEXT":
			return ".COM;.EXE;.BAT;.CMD"
		default:
			return ""
		}
	}
	noPathLookup := func(string) (string, error) {
		return "", os.ErrNotExist
	}

	gotCodex, err := resolveProviderBinForOS("windows", "codex", home, envLookup, noPathLookup)
	if err != nil {
		t.Fatalf("resolveProviderBinForOS(codex) failed: %v", err)
	}
	if gotCodex != codexCmd {
		t.Fatalf("got %q, want %q", gotCodex, codexCmd)
	}

	gotClaude, err := resolveProviderBinForOS("windows", "claude", home, envLookup, noPathLookup)
	if err != nil {
		t.Fatalf("resolveProviderBinForOS(claude) failed: %v", err)
	}
	if gotClaude != claudeExe {
		t.Fatalf("got %q, want %q", gotClaude, claudeExe)
	}
}

func TestShellCommandSelectionForWindowsAndUnix(t *testing.T) {
	t.Run("non-interactive shell exec prefers pwsh then powershell then cmd on windows", func(t *testing.T) {
		// 1. pwsh available
		bin, args, desc := buildShellExecCommandForOS("windows", "echo hi", func(k string) string { return "" }, func(name string) (string, error) {
			if name == "pwsh.exe" || name == "pwsh" {
				return `C:\Program Files\PowerShell\7\pwsh.exe`, nil
			}
			return "", os.ErrNotExist
		})
		if bin != `C:\Program Files\PowerShell\7\pwsh.exe` || !reflect.DeepEqual(args, []string{"-NoProfile", "-NonInteractive", "-Command", "echo hi"}) {
			t.Fatalf("pwsh selection = (%q, %v, %q)", bin, args, desc)
		}

		// 2. powershell.exe fallback
		bin, args, desc = buildShellExecCommandForOS("windows", "echo hi", func(k string) string { return "" }, func(name string) (string, error) {
			if name == "powershell.exe" || name == "powershell" {
				return `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`, nil
			}
			return "", os.ErrNotExist
		})
		if bin != `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe` || !reflect.DeepEqual(args, []string{"-NoProfile", "-NonInteractive", "-Command", "echo hi"}) {
			t.Fatalf("powershell selection = (%q, %v, %q)", bin, args, desc)
		}

		// 3. COMSPEC / cmd.exe fallback
		bin, args, desc = buildShellExecCommandForOS("windows", "echo hi", func(k string) string {
			if strings.EqualFold(k, "COMSPEC") {
				return `C:\Windows\System32\cmd.exe`
			}
			return ""
		}, func(string) (string, error) { return "", os.ErrNotExist })
		if bin != `C:\Windows\System32\cmd.exe` || !reflect.DeepEqual(args, []string{"/C", "echo hi"}) {
			t.Fatalf("cmd fallback = (%q, %v, %q)", bin, args, desc)
		}

		// 4. Unix remains sh -c
		bin, args, desc = buildShellExecCommandForOS("linux", "echo hi", func(string) string { return "" }, func(string) (string, error) { return "", os.ErrNotExist })
		if bin != "sh" || !reflect.DeepEqual(args, []string{"-c", "echo hi"}) || desc != "sh -c <command>" {
			t.Fatalf("linux shell = (%q, %v, %q)", bin, args, desc)
		}
	})

	t.Run("interactive PTY shell selection on windows and unix", func(t *testing.T) {
		// Windows prefers pwsh -> powershell.exe -> COMSPEC -> cmd.exe
		got := resolveInteractiveShellForOS("windows", func(string) string { return "" }, func(name string) (string, error) {
			if name == "powershell.exe" {
				return `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`, nil
			}
			return "", os.ErrNotExist
		})
		if got != `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe` {
			t.Fatalf("windows interactive shell = %q", got)
		}

		// Explicit VP_SHELL overrides default
		gotOverride := resolveInteractiveShellForOS("windows", func(k string) string {
			if k == "VP_SHELL" {
				return `C:\Program Files\Git\bin\bash.exe`
			}
			return ""
		}, func(string) (string, error) { return "", os.ErrNotExist })
		if gotOverride != `C:\Program Files\Git\bin\bash.exe` {
			t.Fatalf("VP_SHELL override = %q", gotOverride)
		}

		// Unix prefers $SHELL -> bash -> sh
		gotUnix := resolveInteractiveShellForOS("linux", func(k string) string {
			if k == "SHELL" {
				return "/bin/zsh"
			}
			return ""
		}, func(string) (string, error) { return "", os.ErrNotExist })
		if gotUnix != "/bin/zsh" {
			t.Fatalf("unix interactive shell = %q", gotUnix)
		}
	})
}

// @owasp OWASP-A08-01, ASVS-V15-02
func TestReplaceBinaryWithBackupAndRollback(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "vibe-planet-agent.exe")
	staged := filepath.Join(dir, ".vibe-planet-agent-update-123.exe")

	if err := os.WriteFile(target, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staged, []byte("new-binary"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Normal backup swap replaces target and removes backup when not locked
	if err := replaceBinaryWithBackup(staged, target); err != nil {
		t.Fatalf("replaceBinaryWithBackup failed: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read target: %v", err)
	}
	if string(got) != "new-binary" {
		t.Fatalf("target content = %q, want new-binary", string(got))
	}
	if _, err := os.Stat(target + ".old"); !os.IsNotExist(err) {
		t.Fatalf("expected .old backup to be removed when unlocked, err=%v", err)
	}

	// Failure when staged is missing rolls back original binary cleanly
	if err := replaceBinaryWithBackup(filepath.Join(dir, "missing.exe"), target); err == nil {
		t.Fatal("expected error when staged file is missing")
	}
	afterFail, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read target after failed swap: %v", err)
	}
	if string(afterFail) != "new-binary" {
		t.Fatalf("rollback failed: target content = %q, want new-binary", string(afterFail))
	}
}

func TestCleanupStaleUpdateFilesRemovesOldBackup(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "vibe-planet-agent.exe")
	old := exe + ".old"
	if err := os.WriteFile(exe, []byte("current"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte("stale"), 0o755); err != nil {
		t.Fatal(err)
	}

	cleanupStaleUpdateFileForPath(exe)

	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("expected stale .old file to be removed, stat err=%v", err)
	}
	if _, err := os.Stat(exe); err != nil {
		t.Fatalf("expected current exe to remain intact: %v", err)
	}
}

func TestWindowsEnvBlockAndCommandLineHelpers(t *testing.T) {
	sorted := normalizeWindowsEnv([]string{
		"Path=C:\\Windows",
		"ZEBRA=1",
		"alpha=first",
		"PATH=C:\\Custom;C:\\Windows",
		"Alpha=second",
	})
	want := []string{
		"Alpha=second",
		"PATH=C:\\Custom;C:\\Windows",
		"ZEBRA=1",
	}
	if !reflect.DeepEqual(sorted, want) {
		t.Fatalf("normalizeWindowsEnv = %#v, want %#v", sorted, want)
	}

	app, args := prepareWindowsPTYCommand(`C:\Users\alice\AppData\Roaming\npm\codex.cmd`, []string{"login", "--device-auth"}, `C:\Windows\System32\cmd.exe`)
	if app != `C:\Windows\System32\cmd.exe` {
		t.Fatalf("expected .cmd to wrap via comspec, got %q", app)
	}
	wantArgs := []string{"/c", `C:\Users\alice\AppData\Roaming\npm\codex.cmd`, "login", "--device-auth"}
	if !reflect.DeepEqual(args, wantArgs) {
		t.Fatalf("wrapped args = %#v, want %#v", args, wantArgs)
	}

	appExe, argsExe := prepareWindowsPTYCommand(`C:\Tools\claude.exe`, []string{"auth", "login"}, `C:\Windows\System32\cmd.exe`)
	if appExe != `C:\Tools\claude.exe` || !reflect.DeepEqual(argsExe, []string{"auth", "login"}) {
		t.Fatalf("exe command = (%q, %#v)", appExe, argsExe)
	}
}
