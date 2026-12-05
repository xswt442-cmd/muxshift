//go:build windows

package win

import (
	"os/exec"
	"syscall"
)

// HideWindow keeps a console-subsystem child from opening a console window for
// this GUI process.
func HideWindow(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
}
