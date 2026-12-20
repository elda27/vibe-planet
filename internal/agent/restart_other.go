//go:build !unix && !windows

package agent

import (
	"os"
	"os/exec"
)

// execSelf launches the updated binary as a new process and exits the current process.
func execSelf(execPath string, args, env []string) error {
	var rest []string
	if len(args) > 1 {
		rest = args[1:]
	}
	cmd := exec.Command(execPath, rest...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = env
	if err := cmd.Start(); err != nil {
		return err
	}
	os.Exit(0)
	return nil
}
