package colldb

import (
	"bytes"
	"os/exec"
	"syscall"
)

// OsuRunning reports whether osu! is open. The game overwrites collection.db
// when it exits.
func OsuRunning() bool {
	cmd := exec.Command("tasklist", "/FI", "IMAGENAME eq osu!.exe", "/NH")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	return err == nil && bytes.Contains(bytes.ToLower(out), []byte("osu!.exe"))
}
