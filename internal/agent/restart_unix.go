//go:build unix

package agent

import "syscall"

// execSelf replaces the current process image in-place with the newly installed binary,
// preserving PID, CLI arguments, environment variables, and supervisor tracking (systemd/launchd/containers).
func execSelf(execPath string, args, env []string) error {
	return syscall.Exec(execPath, args, env)
}
