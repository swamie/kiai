package proto

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRegisterRoundTrip(t *testing.T) {
	home, bin := t.TempDir(), t.TempDir()
	script := "#!/bin/sh\ncase $1 in\ndefault) echo \"$2\" > \"$HOME/default\" ;;\nquery) read -r v < \"$HOME/default\"; echo \"$v\" ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(bin, "xdg-mime"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("PATH", bin)

	if Registered() {
		t.Fatal("registered before Register")
	}
	if err := Register(); err != nil || !Registered() {
		t.Fatalf("Register: %v, Registered %v", err, Registered())
	}
	entry := filepath.Join(home, ".local/share/applications", desktopFile)
	if _, err := os.Stat(entry); err != nil {
		t.Fatal(err)
	}
	if err := Unregister(); err != nil || Registered() {
		t.Fatalf("Unregister: %v", err)
	}

	other := []byte(desktopEntry("/other/kiai"))
	if err := os.WriteFile(entry, other, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Unregister(); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(entry); string(got) != string(other) {
		t.Error("Unregister touched another program's entry")
	}
}
