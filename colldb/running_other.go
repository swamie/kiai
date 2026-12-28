//go:build !windows

package colldb

import (
	"os"
	"path/filepath"
	"strings"
)

// OsuRunning reports whether osu! is open under Wine. The game overwrites
// collection.db when it exits.
func OsuRunning() bool {
	dirs, _ := filepath.Glob("/proc/[0-9]*")
	for _, dir := range dirs {
		comm, _ := os.ReadFile(dir + "/comm")
		if isOsu(strings.TrimSpace(string(comm))) {
			return true
		}
		cmdline, _ := os.ReadFile(dir + "/cmdline")
		for arg := range strings.SplitSeq(string(cmdline), "\x00") {
			if isOsu(arg) {
				return true
			}
		}
	}
	return false
}

func isOsu(arg string) bool {
	return strings.EqualFold(arg[strings.LastIndexAny(arg, `/\`)+1:], "osu!.exe")
}
