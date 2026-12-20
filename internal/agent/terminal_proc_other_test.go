//go:build !unix

package agent

import "os"

func testIsProcessAlive(pid int) bool {
	proc, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return proc != nil
}

func testForceKillPID(pid int) {
	if proc, err := os.FindProcess(pid); err == nil && proc != nil {
		_ = proc.Kill()
	}
}
