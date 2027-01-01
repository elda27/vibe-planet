//go:build windows

package agent

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// hideSubprocessWindow configures background child processes on Windows so they
// never flash visible console windows on the user's desktop while preserving
// redirected stdin/stdout/stderr pipes.
func hideSubprocessWindow(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
}

func configureSubprocessGroup(cmd *exec.Cmd) {
	hideSubprocessWindow(cmd)
}

func killSubprocessTree(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}
