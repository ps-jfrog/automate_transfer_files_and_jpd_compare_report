//go:build !windows

package cli

import (
	"os/exec"
	"syscall"
)

// detach puts the child in its own session so it survives the terminal closing.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
