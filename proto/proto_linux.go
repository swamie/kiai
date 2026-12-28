//go:build linux

package proto

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func applicationsDir() (string, error) {
	if data := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(data) {
		return filepath.Join(data, "applications"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "applications"), nil
}

func Supported() bool { return true }

func Registered() bool {
	exe, err := executable()
	if err != nil {
		return false
	}
	dir, err := applicationsDir()
	if err != nil {
		return false
	}
	entry, err := os.ReadFile(filepath.Join(dir, desktopFile))
	if err != nil || string(entry) != desktopEntry(exe) {
		return false
	}
	out, err := exec.Command("xdg-mime", "query", "default", mimeType).Output()
	return err == nil && strings.TrimSpace(string(out)) == desktopFile
}

func Register() error {
	exe, err := executable()
	if err != nil {
		return err
	}
	dir, err := applicationsDir()
	if err != nil {
		return err
	}
	if _, err := exec.LookPath("xdg-mime"); err != nil {
		return errors.New("Kiai needs xdg-utils to open links from osucollector.com. Install it and try again.")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, desktopFile), []byte(desktopEntry(exe)), 0o644); err != nil {
		return err
	}
	if err := exec.Command("xdg-mime", "default", desktopFile, mimeType).Run(); err != nil {
		return errors.New("Linux did not let Kiai open links from osucollector.com.")
	}
	refresh(dir)
	return nil
}

func Unregister() error {
	if !Registered() {
		return nil
	}
	dir, err := applicationsDir()
	if err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(dir, desktopFile)); err != nil {
		return err
	}
	refresh(dir)
	return nil
}

// refresh only updates a cache, so a missing tool is fine.
func refresh(dir string) {
	_ = exec.Command("update-desktop-database", dir).Run()
}

func OpenBrowser(url string) error { return start("xdg-open", url) }
