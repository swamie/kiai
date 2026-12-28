// Package proto connects osucollector:// links to Kiai for the current user.
package proto

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"kiai/core"
)

// ParseLink reads a collection id from a site link, an osucollector:// link or a bare number.
func ParseLink(arg string) (id int, ok bool) {
	s := strings.TrimSpace(arg)
	if id, ok := parseID(s); ok {
		return id, true
	}
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSuffix(s, "/")

	if rest, ok := cutPrefixFold(s, core.Scheme+"://collections/"); ok {
		return parseID(rest)
	}
	if rest, ok := cutPrefixFold(s, "https://"); ok {
		s = rest
	}
	rest, ok := cutPrefixFold(s, "osucollector.com/")
	if !ok {
		return 0, false
	}
	rest, ok = strings.CutPrefix(rest, "collections/")
	if !ok {
		return 0, false
	}
	num, name, _ := strings.Cut(rest, "/")
	if strings.Contains(name, "/") {
		return 0, false
	}
	return parseID(num)
}

func parseID(s string) (int, bool) {
	if strings.Trim(s, "0123456789") != "" {
		return 0, false
	}
	id, err := strconv.Atoi(s)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) < len(prefix) || !strings.EqualFold(s[:len(prefix)], prefix) {
		return s, false
	}
	return s[len(prefix):], true
}

func executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return exe, nil
}

// start waits for the process in the background, so no zombie process is left behind.
func start(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
