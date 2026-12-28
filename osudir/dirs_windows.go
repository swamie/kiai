package osudir

import (
	"os"
	"path/filepath"
	"syscall"

	"kiai/winreg"
)

func osuDirs(yield func(string) bool) {
	if local := os.Getenv("LOCALAPPDATA"); local != "" && !yield(filepath.Join(local, "osu!")) {
		return
	}
	for _, class := range []string{"osustable.File.osz", "osu"} {
		if dir := regFolder(winreg.Default(syscall.HKEY_CLASSES_ROOT, class+`\shell\open\command`)); dir != "" && !yield(dir) {
			return
		}
	}
	for _, dir := range []string{
		filepath.Join(os.Getenv("USERPROFILE"), "osu!"),
		`C:\osu!`, `D:\osu!`, `E:\osu!`,
		`C:\Games\osu!`, `D:\Games\osu!`,
		`C:\Program Files\osu!`, `C:\Program Files (x86)\osu!`,
	} {
		if !yield(dir) {
			return
		}
	}
}
