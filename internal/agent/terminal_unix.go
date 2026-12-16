//go:build unix

package agent

import (
	"os/exec"
	"syscall"
)

func killPTYProcessGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	pid := cmd.Process.Pid
	if pid > 0 {
		// pty.StartWithSize calls Setsid(), making pid the session & process group leader.
		// Killing -pid terminates the shell and all forked child/background processes.
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	}
	_ = cmd.Process.Kill()
}
