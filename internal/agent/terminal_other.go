//go:build !unix && !windows

package agent

import "errors"

func startPTYProcess(workDir, bin string, args, env []string, cols, rows uint16) (ptyBackend, error) {
	return nil, errors.New("interactive PTY is not supported on this operating system")
}
