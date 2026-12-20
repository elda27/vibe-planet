//go:build windows

package agent

import (
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

var procGetConsoleWindow = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleWindow")

func hasAttachedConsoleWindow() bool {
	if err := procGetConsoleWindow.Find(); err != nil {
		return false
	}
	hwnd, _, _ := procGetConsoleWindow.Call()
	return hwnd != 0
}

// execSelf launches the newly installed Windows binary with identical arguments and
// environment, then exits the current process so the updated binary takes over cleanly.
// When running headless (e.g. under Windows Task Scheduler without a console window),
// the respawned process stays completely hidden.
func execSelf(execPath string, args, env []string) error {
	var rest []string
	if len(args) > 1 {
		rest = args[1:]
	}
	cmd := exec.Command(execPath, rest...)
	cmd.Env = env
	if hasAttachedConsoleWindow() {
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
	} else {
		cmd.SysProcAttr = &syscall.SysProcAttr{
			HideWindow:    true,
			CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP,
		}
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	os.Exit(0)
	return nil
}
