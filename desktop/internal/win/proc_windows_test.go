//go:build windows

package win

import (
	"os/exec"
	"testing"
)

func TestAlignWinHideWindowSetsSysProcAttr(t *testing.T) {
	cmd := exec.Command("cmd.exe", "/c", "exit", "0")
	HideWindow(cmd)
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.HideWindow {
		t.Fatal("HideWindow did not set SysProcAttr.HideWindow")
	}
}
