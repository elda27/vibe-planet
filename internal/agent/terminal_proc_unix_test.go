//go:build unix

package agent

import "syscall"

func testIsProcessAlive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}

func testForceKillPID(pid int) {
	_ = syscall.Kill(pid, syscall.SIGKILL)
}
