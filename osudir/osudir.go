// Package osudir finds the osu! folders and keeps the Kiai settings file.
package osudir

import (
	"bufio"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// DetectSongs returns the osu! stable Songs folder, or "" if none is found.
func DetectSongs() string {
	for dir := range osuDirs {
		if songs := songsIn(dir); songs != "" {
			return songs
		}
	}
	return ""
}

// Fallback returns a folder in Downloads for players without osu! stable.
func Fallback() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = os.TempDir()
	}
	return filepath.Join(home, "Downloads", "Kiai")
}

// Owned returns the IDs of the sets in songsDir. A missing folder owns nothing.
func Owned(songsDir string) (map[int]struct{}, error) {
	owned := map[int]struct{}{}
	f, err := os.Open(songsDir)
	if errors.Is(err, fs.ErrNotExist) {
		return owned, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	for {
		names, err := f.Readdirnames(1024)
		for _, name := range names {
			if id, ok := setID(name); ok {
				owned[id] = struct{}{}
			}
		}
		if err == io.EOF {
			return owned, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

func setID(name string) (int, bool) {
	if strings.HasSuffix(strings.ToLower(name), ".part") {
		return 0, false
	}
	n := 0
	for n < len(name) && name[n] >= '0' && name[n] <= '9' {
		n++
	}
	if n == 0 || n < len(name) && name[n] != ' ' && name[n] != '.' {
		return 0, false
	}
	id, err := strconv.Atoi(name[:n])
	return id, err == nil
}

// CollDBPath returns where collection.db belongs, or "" when songsDir is not
// the Songs folder of an osu! stable install.
func CollDBPath(songsDir string) string {
	if songsDir == "" {
		return ""
	}
	osuDir := filepath.Dir(filepath.Clean(songsDir))
	for _, name := range []string{"osu!.exe", "collection.db", "osu!.db"} {
		if st, err := os.Stat(filepath.Join(osuDir, name)); err == nil && !st.IsDir() {
			return filepath.Join(osuDir, "collection.db")
		}
	}
	// The osu! settings can place Songs elsewhere, for example on another drive.
	for dir := range osuDirs {
		if songs := songsIn(dir); songs != "" && strings.EqualFold(songs, filepath.Clean(songsDir)) {
			return filepath.Join(dir, "collection.db")
		}
	}
	return ""
}

// Usable reports whether dir is writable, or could be created. It does not
// create dir: it probes the nearest folder that exists.
func Usable(dir string) bool {
	if !filepath.IsAbs(dir) {
		return false
	}
	dir = filepath.Clean(dir)
	for {
		st, err := os.Stat(dir)
		if err == nil {
			return st.IsDir() && writable(dir)
		}
		parent := filepath.Dir(dir)
		if !errors.Is(err, fs.ErrNotExist) || parent == dir {
			return false
		}
		dir = parent
	}
}

func writable(dir string) bool {
	f, err := os.CreateTemp(dir, ".kiai-*")
	if err != nil {
		return false
	}
	f.Close()
	return os.Remove(f.Name()) == nil
}

func isDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

func songsIn(osuDir string) string {
	if !filepath.IsAbs(osuDir) || !isDir(osuDir) {
		return ""
	}
	for _, cfg := range userConfigs(osuDir) {
		f, err := os.Open(cfg)
		if err != nil {
			continue
		}
		dir := beatmapDirectory(f)
		f.Close()
		if dir == "" {
			continue
		}
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(osuDir, dir)
		}
		if isDir(dir) {
			return filepath.Clean(dir)
		}
	}
	if songs := filepath.Join(osuDir, "Songs"); isDir(songs) {
		return songs
	}
	return ""
}

// userConfigs lists the osu!.<username>.cfg files, the current user's first.
func userConfigs(osuDir string) []string {
	entries, _ := os.ReadDir(osuDir)
	user := os.Getenv("USERNAME")
	if user == "" {
		user = os.Getenv("USER")
	}
	var mine, others []string
	for _, e := range entries {
		name := strings.ToLower(e.Name())
		if !strings.HasPrefix(name, "osu!.") || !strings.HasSuffix(name, ".cfg") || name == "osu!.cfg" {
			continue
		}
		path := filepath.Join(osuDir, e.Name())
		if strings.EqualFold(e.Name(), "osu!."+user+".cfg") {
			mine = append(mine, path)
		} else {
			others = append(others, path)
		}
	}
	return append(mine, others...)
}

func beatmapDirectory(r io.Reader) string {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		key, value, ok := strings.Cut(strings.TrimPrefix(sc.Text(), "\ufeff"), "=")
		if ok && strings.TrimSpace(key) == "BeatmapDirectory" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

var regExe = regexp.MustCompile(`(?i)^\s*"?([^"]+)\\osu!\.exe`)

// regFolder reads the osu!.exe folder from a registered open command.
func regFolder(command string) string {
	if m := regExe.FindStringSubmatch(command); m != nil {
		return m[1]
	}
	return ""
}
