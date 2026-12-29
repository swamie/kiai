package server

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"kiai/core"
)

const host = "127.0.0.1:7270"

type fakeCatalog struct{ fetches atomic.Int32 }

func (f *fakeCatalog) Collection(_ context.Context, id int) (*core.Collection, error) {
	f.fetches.Add(1)
	if id == 404 {
		return nil, errors.New("That collection does not exist.")
	}
	return &core.Collection{ID: id, Name: "Streams", Sets: []core.Set{
		{ID: 10, Diffs: []core.Diff{{Checksum: "a"}, {Checksum: "b"}}},
		{ID: 20, Diffs: []core.Diff{{Checksum: "c"}}},
	}}, nil
}

func (f *fakeCatalog) Browse(_ context.Context, kind, q, cursor string) (*core.BrowsePage, error) {
	return &core.BrowsePage{Next: kind + q + cursor}, nil
}

type fakeJobs struct {
	mu      sync.Mutex
	snap    *core.JobSnapshot
	started []core.Set
	ch      chan core.JobSnapshot
}

func (f *fakeJobs) Start(id int, name string, sets []core.Set, dir string, parallel int, noVideo bool) core.JobSnapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started = sets
	return core.JobSnapshot{CollectionID: id, Name: name, Total: len(sets)}
}
func (f *fakeJobs) Cancel() core.JobSnapshot { return core.JobSnapshot{Name: "cancelled"} }
func (f *fakeJobs) Snapshot() *core.JobSnapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snap
}
func (f *fakeJobs) set(j *core.JobSnapshot) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snap = j
}
func (f *fakeJobs) Subscribe() (<-chan core.JobSnapshot, func()) { return f.ch, func() {} }

type world struct {
	*Server
	catalog  *fakeCatalog
	jobs     *fakeJobs
	settings core.Settings
	dbPath   string
	osu      bool
	sums     []string
	proto    bool
	quits    atomic.Int32
}

func newWorld() *world {
	w := &world{catalog: &fakeCatalog{}, jobs: &fakeJobs{ch: make(chan core.JobSnapshot, 4)},
		settings: core.Settings{SongsDir: "/songs", Parallel: 4}, dbPath: "/osu/collection.db"}
	w.Server = New(Deps{
		Catalog: w.catalog, Jobs: w.jobs,
		Static:          fstest.MapFS{"index.html": {Data: []byte("<h1>Kiai</h1>")}},
		Load:            func() core.Settings { return w.settings },
		Save:            func(s core.Settings) error { w.settings = s; return nil },
		Owned:           func(string) (map[int]struct{}, error) { return map[int]struct{}{10: {}}, nil },
		Usable:          func(dir string) bool { return strings.HasPrefix(dir, "/songs") },
		CollDBPath:      func(string) string { return w.dbPath },
		CollDBAdd:       func(_, _ string, sums []string) (int, error) { w.sums = sums; return len(sums), nil },
		OsuRunning:      func() bool { return w.osu },
		ProtoSupported:  func() bool { return true },
		ProtoRegistered: func() bool { return w.proto },
		ProtoSet:        func(on bool) error { w.proto = on; return nil },
		Quit:            func() { w.quits.Add(1) },
	})
	return w
}

func (w *world) do(method, path, body string, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = host
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	w.Handler().ServeHTTP(rec, r)
	return rec
}

func want(t *testing.T, rec *httptest.ResponseRecorder, status int, contains string) {
	t.Helper()
	if rec.Code != status || !strings.Contains(rec.Body.String(), contains) {
		t.Fatalf("got %d %q, want %d containing %q", rec.Code, rec.Body, status, contains)
	}
}

func TestStateAndSettings(t *testing.T) {
	w := newWorld()
	var st core.State
	json.Unmarshal(w.do("GET", "/api/state", "").Body.Bytes(), &st)
	if !st.SongsDirOK || !st.ProtocolCan || st.CollDBPath != w.dbPath || st.Version != core.Version {
		t.Fatalf("state %+v", st)
	}
	want(t, w.do("POST", "/api/settings", `{"songsDir":"/songs","parallel":17}`), 400, "error")
	want(t, w.do("POST", "/api/settings", `{"songsDir":"/songs","parallel":0}`), 400, "error")
	want(t, w.do("POST", "/api/settings", `{"songsDir":"/nope","parallel":4}`), 400, "error")
	want(t, w.do("POST", "/api/settings", `not json`), 400, "error")
	if w.settings.Parallel != 4 {
		t.Fatal("rejected settings were saved")
	}
	want(t, w.do("POST", "/api/settings", `{"songsDir":"/songs2","parallel":16}`), 200, `"songsDir":"/songs2"`)
	want(t, w.do("POST", "/api/protocol", `{"enable":true}`), 200, `"protocol":true`)
}

func TestGuard(t *testing.T) {
	w := newWorld()
	for _, c := range []struct {
		host, origin string
		status       int
	}{
		{host, "", 200},
		{"localhost:7270", "http://localhost:7270", 200},
		{host, "http://" + host, 200},
		{"evil.example:7270", "", 403},
		{"127.0.0.1", "", 403},
		{host, "https://osucollector.com", 403},
		{host, "null", 403},
	} {
		r := httptest.NewRequest("POST", "/api/cancel", nil)
		r.Host = c.host
		if c.origin != "" {
			r.Header.Set("Origin", c.origin)
		}
		rec := httptest.NewRecorder()
		w.Handler().ServeHTTP(rec, r)
		if rec.Code != c.status {
			t.Errorf("host %q origin %q: got %d, want %d", c.host, c.origin, rec.Code, c.status)
		}
	}
}

func TestStatic(t *testing.T) {
	rec := newWorld().do("GET", "/", "")
	want(t, rec, 200, "<h1>Kiai</h1>")
	if rec.Header().Get("Cache-Control") != "no-cache" {
		t.Fatal("static files must be no-cache")
	}
}

func TestCollection(t *testing.T) {
	w := newWorld()
	rec := w.do("GET", "/api/collection?id=5", "", "Accept-Encoding", "gzip, br")
	zip, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	var col core.Collection
	if err := json.NewDecoder(zip).Decode(&col); err != nil {
		t.Fatal(err)
	}
	if len(col.Sets) != 2 || !col.Sets[0].Have || col.Sets[1].Have {
		t.Fatalf("have flags wrong: %+v", col.Sets)
	}
	want(t, w.do("GET", "/api/collection?id=5", ""), 200, `"have":true`)
	if n := w.catalog.fetches.Load(); n != 1 {
		t.Fatalf("fetched %d times, want 1", n)
	}
	for _, id := range []string{"6", "7", "8", "9", "5"} {
		w.do("GET", "/api/collection?id="+id, "")
	}
	if n := w.catalog.fetches.Load(); n != 6 {
		t.Fatalf("fetched %d times, want 6 after the oldest was dropped", n)
	}
	want(t, w.do("GET", "/api/collection?id=x", ""), 400, "error")
	want(t, w.do("GET", "/api/collection?id=404", ""), 502, "does not exist")
}

func TestBrowse(t *testing.T) {
	w := newWorld()
	want(t, w.do("GET", "/api/browse?kind=search&q=jump&cursor=2", ""), 200, `{"collections":[],"next":"searchjump2"}`)
	want(t, w.do("GET", "/api/browse?kind=other", ""), 400, "error")
}

func TestDownload(t *testing.T) {
	w := newWorld()
	want(t, w.do("POST", "/api/download", `{"id":5}`), 200, `"total":2`)
	if !w.jobs.started[0].Have || w.jobs.started[1].Have {
		t.Fatalf("have flags wrong: %+v", w.jobs.started)
	}
	want(t, w.do("POST", "/api/download", `{"id":5,"setIds":[20,99]}`), 200, `"total":1`)
	if w.jobs.started[0].ID != 20 {
		t.Fatalf("started %+v", w.jobs.started)
	}
	if n := w.catalog.fetches.Load(); n != 1 {
		t.Fatalf("fetched %d times, want 1", n)
	}
	want(t, w.do("POST", "/api/download", `{"id":5,"setIds":[99]}`), 400, "error")
	w.settings.SongsDir = ""
	want(t, w.do("POST", "/api/download", `{"id":5}`), 400, "Set a download location in Settings first.")
}

func TestCollDB(t *testing.T) {
	w := newWorld()
	want(t, w.do("POST", "/api/colldb", `{"id":5}`), 200, `{"added":3,"path":"/osu/collection.db"}`)
	if !reflect.DeepEqual(w.sums, []string{"a", "b", "c"}) {
		t.Fatalf("checksums %v", w.sums)
	}
	w.sums, w.osu = nil, true
	want(t, w.do("POST", "/api/colldb", `{"id":5}`), 409, "Close osu! first.")
	if w.sums != nil {
		t.Fatal("wrote collection.db while osu! was running")
	}
	w.dbPath = ""
	want(t, w.do("POST", "/api/colldb", `{"id":5}`), 400, "Kiai could not find osu! stable")
}

func (w *world) start(t *testing.T) (base string, done chan error) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done = make(chan error, 1)
	go func() { done <- w.Run(ln) }()
	return "http://" + ln.Addr().String(), done
}

func call(t *testing.T, method, url, body string) *http.Response {
	t.Helper()
	r, _ := http.NewRequest(method, url, strings.NewReader(body))
	r.Host = host
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

func nextLine(t *testing.T, lines *bufio.Scanner, prefix string) {
	t.Helper()
	for lines.Scan() {
		if strings.HasPrefix(lines.Text(), prefix) {
			return
		}
	}
	t.Fatalf("stream ended before %q", prefix)
}

func (w *world) waitQuit(t *testing.T, done chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil || w.quits.Load() != 1 {
			t.Fatalf("Run returned %v with %d quits", err, w.quits.Load())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not quit")
	}
}

func stillUp(t *testing.T, done chan error, d time.Duration) {
	t.Helper()
	select {
	case <-done:
		t.Fatal("server quit while it was in use")
	case <-time.After(d):
	}
}

func TestEventsAndQuit(t *testing.T) {
	w := newWorld()
	w.heartbeat = 30 * time.Millisecond
	w.jobs.snap = &core.JobSnapshot{Name: "current"}
	shown := make(chan int, 2)
	w.d.ShowPage = func(id int) { shown <- id }
	base, done := w.start(t)

	call(t, "POST", base+"/api/open", `{"id":7}`)
	if id := <-shown; id != 7 {
		t.Fatalf("showed %d", id)
	}
	lines := bufio.NewScanner(call(t, "GET", base+"/api/events", "").Body)
	nextLine(t, lines, "event: job")
	nextLine(t, lines, `data: {"collectionId":0,"name":"current"`)
	nextLine(t, lines, "event: open")
	nextLine(t, lines, `data: {"id":7}`)
	w.jobs.ch <- core.JobSnapshot{Name: "later"}
	nextLine(t, lines, `data: {"collectionId":0,"name":"later"`)
	call(t, "POST", base+"/api/open", `{"id":8}`)
	nextLine(t, lines, `data: {"id":8}`)
	nextLine(t, lines, ": ")
	if len(shown) != 0 {
		t.Fatal("opened a second page while one was connected")
	}

	res := call(t, "POST", base+"/api/quit", "")
	if body, _ := io.ReadAll(res.Body); strings.TrimSpace(string(body)) != "{}" {
		t.Fatalf("quit answered %q", body)
	}
	w.waitQuit(t, done)
}

func TestStalePendingOpenIsDropped(t *testing.T) {
	w := newWorld()
	w.Open(7)
	w.pending.at = time.Now().Add(-time.Minute)
	if page := w.connect(); len(page) != 0 {
		t.Fatal("delivered a stale link")
	}
}

func TestIdleExit(t *testing.T) {
	const idle = 150 * time.Millisecond

	t.Run("no page ever", func(t *testing.T) {
		w := newWorld()
		w.idleAfter = idle
		_, done := w.start(t)
		w.waitQuit(t, done)
	})
	t.Run("after the page closes", func(t *testing.T) {
		w := newWorld()
		w.idleAfter = idle
		base, done := w.start(t)
		res := call(t, "GET", base+"/api/events", "")
		stillUp(t, done, 3*idle)
		res.Body.Close()
		w.waitQuit(t, done)
	})
	t.Run("after the job ends", func(t *testing.T) {
		w := newWorld()
		w.idleAfter = idle
		w.jobs.set(&core.JobSnapshot{Running: true})
		_, done := w.start(t)
		stillUp(t, done, 3*idle)
		w.jobs.set(&core.JobSnapshot{})
		w.waitQuit(t, done)
	})
}

func TestHandoff(t *testing.T) {
	w := newWorld()
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		r.Host = host
		w.Handler().ServeHTTP(rw, r)
	}))
	if !handoff(srv.URL, 9) {
		t.Fatal("handoff refused")
	}
	if page := w.connect(); <-page != 9 {
		t.Fatal("wrong link")
	}
	srv.Close()
	if handoff(srv.URL, 9) {
		t.Fatal("handoff to nobody succeeded")
	}
}

func TestRetryAcrossCollections(t *testing.T) {
	w := newWorld()
	w.cache.put(&core.Collection{ID: 6, Sets: []core.Set{{ID: 20}, {ID: 77}}})
	want(t, w.do("POST", "/api/download", `{"id":5,"setIds":[20,77]}`), 200, `"total":2`)
	if s := w.jobs.started; s[0].ID != 20 || s[1].ID != 77 {
		t.Fatalf("started %+v", s)
	}
}

func TestEventsSendDoneIDsOnce(t *testing.T) {
	w := newWorld()
	ids := make([]int, 8000)
	for i := range ids {
		ids[i] = 1000000 + i
	}
	w.jobs.snap = &core.JobSnapshot{DoneIDs: ids[:7999]}
	base, done := w.start(t)
	lines := bufio.NewScanner(call(t, "GET", base+"/api/events", "").Body)
	lines.Buffer(nil, 1<<20)
	next := func() []int {
		nextLine(t, lines, "data: ")
		var job core.JobSnapshot
		if err := json.Unmarshal([]byte(strings.TrimPrefix(lines.Text(), "data: ")), &job); err != nil || job.DoneIDs == nil {
			t.Fatalf("%v in %.200q", err, lines.Text())
		}
		t.Logf("%d IDs, %d bytes", len(job.DoneIDs), len(lines.Text()))
		return job.DoneIDs
	}
	if got := next(); len(got) != 7999 {
		t.Fatalf("first event has %d IDs", len(got))
	}
	for _, step := range []struct{ send, want []int }{
		{ids, ids[7999:]},
		{ids, []int{}},
		{[]int{5}, []int{5}}, // a new job
		{[]int{5, 6}, []int{6}},
	} {
		w.jobs.ch <- core.JobSnapshot{DoneIDs: step.send}
		if got := next(); !reflect.DeepEqual(got, step.want) {
			t.Fatalf("got %d IDs, want %v", len(got), step.want)
		}
	}
	call(t, "POST", base+"/api/quit", "")
	w.waitQuit(t, done)
}
