package mirror

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"kiai/core"
)

var zipBody = "PK\x03\x04" + strings.Repeat("x", 200<<10)

func serve(t *testing.T, h http.HandlerFunc) source {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return source{s.URL, s.URL + "/d/%d", s.URL + "/d/%dn"}
}

func good(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="42 Some: Artist - Song?.osz"`)
	w.Write([]byte(zipBody))
}

func wantFiles(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("files = %q, want %q", got, want)
	}
}

func TestFetchSavesFile(t *testing.T) {
	var asked string
	src := serve(t, func(w http.ResponseWriter, r *http.Request) { asked = r.URL.Path; good(w, r) })
	dir := t.TempDir()
	var got int64
	path, err := newFetcher([]source{src}).Fetch(context.Background(), 42, true, dir, func(g, _ int64, _ string) { got = g })
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(dir, "42 Some Artist - Song.osz") {
		t.Fatalf("path = %q", path)
	}
	if data, _ := os.ReadFile(path); string(data) != zipBody {
		t.Fatalf("saved %d bytes, want the served body", len(data))
	}
	if got != int64(len(zipBody)) || asked != "/d/42n" {
		t.Fatalf("progress = %d, asked = %q", got, asked)
	}
	wantFiles(t, dir, "42 Some Artist - Song.osz")
}

func TestLongFolderGetsShortName(t *testing.T) {
	dir := filepath.Join(t.TempDir(), strings.Repeat("d", 200))
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := newFetcher([]source{serve(t, good)}).Fetch(context.Background(), 42, true, dir, nil); err != nil {
		t.Fatal(err)
	}
	wantFiles(t, dir, "42.osz")
}

func TestBadBodiesFallBack(t *testing.T) {
	html := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<html>sorry</html>"))
	})
	notZip := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write([]byte("nope, no file"))
	})
	cutShort := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", "500000")
		w.Write([]byte(zipBody))
	})
	last := serve(t, good)
	dir := t.TempDir()
	if _, err := newFetcher([]source{html, notZip, cutShort, last}).Fetch(context.Background(), 42, false, dir, nil); err != nil {
		t.Fatal(err)
	}
	wantFiles(t, dir, "42 Some Artist - Song.osz")

	if _, err := newFetcher([]source{html, notZip}).Fetch(context.Background(), 7, false, dir, nil); !errors.Is(err, errNoMap) {
		t.Fatalf("err = %v", err)
	}
}

func TestRateLimitedMirrorCoolsDown(t *testing.T) {
	var hits atomic.Int32
	limited := serve(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	f := newFetcher([]source{limited, serve(t, good)})
	for id := 42; id < 45; id++ {
		if _, err := f.Fetch(context.Background(), id, false, t.TempDir(), nil); err != nil {
			t.Fatal(err)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("limited mirror asked %d times, want 1", hits.Load())
	}
}

func TestRetriesWhenEveryMirrorIsLimited(t *testing.T) {
	var hits atomic.Int32
	src := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		good(w, r)
	})
	f := newFetcher([]source{src})
	f.cooldown = 20 * time.Millisecond
	if _, err := f.Fetch(context.Background(), 42, false, t.TempDir(), nil); err != nil {
		t.Fatal(err)
	}
}

func hang(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Write([]byte(zipBody))
	w.(http.Flusher).Flush()
	<-r.Context().Done()
}

func TestCancelRemovesPartFile(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sawPart := false
	_, err := newFetcher([]source{serve(t, hang)}).Fetch(ctx, 42, false, dir, func(int64, int64, string) {
		_, serr := os.Stat(filepath.Join(dir, "42.osz.part"))
		sawPart = serr == nil
		cancel()
	})
	if !errors.Is(err, context.Canceled) || !sawPart {
		t.Fatalf("err = %v, sawPart = %v", err, sawPart)
	}
	wantFiles(t, dir)
}

func TestStalledDownloadFallsBack(t *testing.T) {
	f := newFetcher([]source{serve(t, hang), serve(t, good)})
	f.stall = 50 * time.Millisecond
	dir := t.TempDir()
	if _, err := f.Fetch(context.Background(), 42, false, dir, nil); err != nil {
		t.Fatal(err)
	}
	wantFiles(t, dir, "42 Some Artist - Song.osz")
}

func TestFileName(t *testing.T) {
	for in, want := range map[string]string{
		"":                                     "42.osz",
		`attachment; filename="n42 A - B.osz"`: "42 A - B.osz",
		`attachment; filename="A - B.osz"`:     "42 A - B.osz",
		`attachment; filename="../../42.osz"`:  "42 42.osz",
		`attachment; filename="42%20A.osz"; filename*=utf-8''42%20A%20-.osz`: "42 A -.osz",
	} {
		if got := fileName(42, in); got != want {
			t.Errorf("fileName(%q) = %q, want %q", in, got, want)
		}
	}
	if got := fileName(42, `attachment; filename="`+strings.Repeat("a", 400)+`.osz"`); len(got) > 160 {
		t.Errorf("long name kept %d bytes", len(got))
	}
}

func TestLive(t *testing.T) {
	dir := os.Getenv("KIAI_LIVE_DIR")
	if dir == "" {
		t.Skip("set KIAI_LIVE_DIR to download a real set")
	}
	start := time.Now()
	path, err := New().Fetch(context.Background(), 1011011, true, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s, %d bytes, %.2fs", path, info.Size(), time.Since(start).Seconds())
}

func TestDeadSetGivesUpOnLimitedMirror(t *testing.T) {
	missing := serve(t, http.NotFound)
	limited := serve(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTooManyRequests) })
	f := newFetcher([]source{missing, limited})
	f.cooldown, f.maxWait = time.Hour, 50*time.Millisecond
	f.cool(1, time.Hour)
	begin := time.Now()
	_, err := f.Fetch(context.Background(), 42, false, t.TempDir(), nil)
	if !errors.Is(err, core.ErrFinal) || err.Error() != errBusy.Error() || time.Since(begin) > 5*time.Second {
		t.Fatalf("err = %v after %v", err, time.Since(begin))
	}
}

func TestOneProbeAfterCooldown(t *testing.T) {
	f := newFetcher([]source{{}, {}})
	f.until[0] = time.Now().Add(-time.Second)
	at, _, probe := f.pick([]int{0, 1})
	if other, _, _ := f.pick([]int{0, 1}); at != 0 || other != 1 {
		t.Fatalf("picked %d then %d, want 0 then 1", at, other)
	}
	f.clear(0, probe)
	if at, _, _ := f.pick([]int{0, 1}); at != 0 {
		t.Fatal("a good probe did not end the cooldown")
	}
	f.cool(0, time.Minute)
	f.clear(0, time.Time{})
	if at, _, _ := f.pick([]int{0, 1}); at != 1 {
		t.Fatal("an older download ended the cooldown")
	}
}

func TestDiskErrors(t *testing.T) {
	src := serve(t, good)
	_, err := newFetcher([]source{src}).Fetch(context.Background(), 42, false, filepath.Join(t.TempDir(), "gone"), nil)
	if !errors.Is(err, core.ErrDisk) {
		t.Fatalf("missing folder: %v", err)
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "42 Some Artist - Song.osz")
	os.MkdirAll(target, 0o755)
	_, err = newFetcher([]source{src}).Fetch(context.Background(), 42, false, dir, nil)
	if err == nil || errors.Is(err, core.ErrDisk) {
		t.Fatalf("blocked rename: %v", err)
	}
	wantFiles(t, dir, filepath.Base(target))

	time.AfterFunc(250*time.Millisecond, func() { os.Remove(target) })
	if _, err = newFetcher([]source{src}).Fetch(context.Background(), 42, false, dir, nil); err != nil {
		t.Fatalf("briefly blocked rename: %v", err)
	}
}
