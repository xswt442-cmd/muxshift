//go:build !windows

package win

import "os/exec"

// HideWindow has nothing to configure outside Windows.
func HideWindow(cmd *exec.Cmd) {}
