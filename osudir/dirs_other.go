//go:build !windows

package osudir

import (
	"os"
	"path/filepath"
	"runtime"
)

func osuDirs(yield func(string) bool) {
	home, err := os.UserHomeDir()
	if err != nil || runtime.GOOS == "darwin" {
		return
	}
	for _, dir := range []string{
		".local/share/osu-wine/osu!",
		".local/share/osu-wine",
		".local/share/osu-stable",
		".local/share/osu-stable/osu!",
		".wine/drive_c/users/" + os.Getenv("USER") + "/AppData/Local/osu!",
		".wine/drive_c/osu!",
		"osu!",
	} {
		if !yield(filepath.Join(home, dir)) {
			return
		}
	}
}
