package osudir

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"kiai/core"
)

func touch(t testing.TB, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func setHome(t *testing.T) string {
	home := t.TempDir()
	for _, k := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(k, home)
	}
	return home
}

func TestOwned(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "1011011 Artist - Title"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"22.osz", "33 Artist - Title.osz", "44", "0 x",
		"abc", "12abc", " 5 x", "-6 x", "77.osz.part", "88 A - B.osz.part", "99999999999999999999 x",
	} {
		touch(t, filepath.Join(dir, name), "")
	}
	got, err := Owned(dir)
	if err != nil {
		t.Fatal(err)
	}
	ids := slices.Sorted(maps.Keys(got))
	if want := []int{0, 22, 33, 44, 1011011}; !slices.Equal(ids, want) {
		t.Fatalf("got %v, want %v", ids, want)
	}
	if got, err := Owned(filepath.Join(dir, "missing")); err != nil || len(got) != 0 {
		t.Fatalf("missing folder: %v, %v", got, err)
	}
}

func BenchmarkOwned20k(b *testing.B) {
	dir := b.TempDir()
	for i := range 20000 {
		touch(b, filepath.Join(dir, fmt.Sprintf("%d Artist - Title", 1000000+i)), "")
	}
	for b.Loop() {
		if got, err := Owned(dir); err != nil || len(got) != 20000 {
			b.Fatal(len(got), err)
		}
	}
}

func TestCollDBPath(t *testing.T) {
	for _, marker := range []string{"osu!.exe", "collection.db", "osu!.db"} {
		dir := t.TempDir()
		songs := filepath.Join(dir, "Songs")
		if got := CollDBPath(songs); got != "" {
			t.Fatalf("empty parent gave %q", got)
		}
		touch(t, filepath.Join(dir, marker), "")
		if got := CollDBPath(songs + string(filepath.Separator)); got != filepath.Join(dir, "collection.db") {
			t.Fatalf("%s gave %q", marker, got)
		}
	}
}

func TestCollDBPathWithSongsElsewhere(t *testing.T) {
	home, songs := setHome(t), t.TempDir()
	dir := filepath.Join(home, "osu!")
	touch(t, filepath.Join(dir, "osu!.me.cfg"), "BeatmapDirectory = "+songs)
	if got := CollDBPath(songs); got != filepath.Join(dir, "collection.db") {
		t.Fatalf("got %q", got)
	}
}

func TestBeatmapDirectory(t *testing.T) {
	for body, want := range map[string]string{
		"# osu!\r\nBeatmapDirectory = Songs\r\nVolume = 5\r\n": "Songs",
		"\ufeffBeatmapDirectory = E:\\my maps\\a=b":            `E:\my maps\a=b`,
		"BeatmapDirectoryOld = x\n":                            "",
		"":                                                     "",
	} {
		if got := beatmapDirectory(strings.NewReader(body)); got != want {
			t.Errorf("%q gave %q, want %q", body, got, want)
		}
	}
}

func TestSongsIn(t *testing.T) {
	dir, custom := t.TempDir(), t.TempDir()
	t.Setenv("USERNAME", "me")
	if got := songsIn(dir); got != "" {
		t.Fatalf("got %q", got)
	}
	songs := filepath.Join(dir, "Songs")
	os.Mkdir(songs, 0o755)
	cfg := filepath.Join(dir, "osu!.me.cfg")
	touch(t, filepath.Join(dir, "osu!.another.cfg"), "BeatmapDirectory = Songs")
	touch(t, cfg, "BeatmapDirectory = "+custom)
	if got := songsIn(dir); got != custom {
		t.Fatalf("absolute: got %q", got)
	}
	os.Mkdir(filepath.Join(dir, "Maps"), 0o755)
	touch(t, cfg, "BeatmapDirectory = Maps")
	if got := songsIn(dir); got != filepath.Join(dir, "Maps") {
		t.Fatalf("relative: got %q", got)
	}
	touch(t, cfg, "BeatmapDirectory = Gone")
	if got := songsIn(dir); got != songs {
		t.Fatalf("missing target: got %q", got)
	}
}

func TestRegFolder(t *testing.T) {
	for command, want := range map[string]string{
		`"D:\игры\osu!\osu!.exe" "%1"`: `D:\игры\osu!`,
		`D:\osu!\osu!.exe "%1"`:        `D:\osu!`,
		"":                             "",
	} {
		if got := regFolder(command); got != want {
			t.Errorf("%q gave %q, want %q", command, got, want)
		}
	}
}

func TestConfig(t *testing.T) {
	home := setHome(t)
	path, err := configPath()
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "linux" {
		want := core.Settings{SongsDir: filepath.Join(home, "Downloads", "Kiai"), Parallel: 6, NoVideo: true}
		if got := LoadConfig(); got != want {
			t.Fatalf("defaults: %+v", got)
		}
		songs := filepath.Join(home, ".local/share/osu-wine/osu!/Songs")
		os.MkdirAll(songs, 0o755)
		want.SongsDir = songs
		touch(t, path, `{"parallel":3,`)
		if got := LoadConfig(); got != want {
			t.Fatalf("invalid file: %+v", got)
		}
	}
	want := core.Settings{SongsDir: home, Parallel: 9}
	for range 2 {
		if err := SaveConfig(want); err != nil {
			t.Fatal(err)
		}
	}
	if got := LoadConfig(); got != want {
		t.Fatalf("round trip: %+v", got)
	}
	if left, _ := os.ReadDir(filepath.Dir(path)); len(left) != 1 {
		t.Fatalf("leftover files: %v", left)
	}
	for body, n := range map[string]int{`{"parallel":99}`: 16, `{"parallel":-1}`: 1, `{}`: 6} {
		touch(t, path, body)
		if got := LoadConfig(); got.Parallel != n || !got.NoVideo {
			t.Errorf("%s gave %+v", body, got)
		}
	}
}

func TestUsable(t *testing.T) {
	dir := t.TempDir()
	touch(t, filepath.Join(dir, "file"), "")
	for path, want := range map[string]bool{
		dir:                              true,
		filepath.Join(dir, "new", "sub"): true,
		filepath.Join(dir, "file"):       false,
		filepath.Join(dir, "file", "x"):  false,
		"":                               false,
		"relative":                       false,
	} {
		if got := Usable(path); got != want {
			t.Errorf("Usable(%q) = %v", path, got)
		}
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Fatalf("Usable left files: %v", left)
	}
}
