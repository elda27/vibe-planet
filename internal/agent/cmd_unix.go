//go:build !windows

package agent

import "os/exec"

func hideSubprocessWindow(_ *exec.Cmd) {}
