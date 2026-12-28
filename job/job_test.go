package job

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"kiai/core"
)

type fake struct {
	delay time.Duration
	fails map[int]int // set ID to the number of attempts that fail

	mu       sync.Mutex
	calls    map[int]int
	inFlight map[int]bool
	overlap  bool
	slowStop time.Duration
}

func (f *fake) Fetch(ctx context.Context, id int, _ bool, dir string, progress func(int64, int64, string)) (string, error) {
	f.mu.Lock()
	if f.calls == nil {
		f.calls, f.inFlight = map[int]int{}, map[int]bool{}
	}
	f.calls[id]++
	n := f.calls[id]
	f.overlap = f.overlap || f.inFlight[id]
	f.inFlight[id] = true
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.inFlight[id] = false
		f.mu.Unlock()
	}()

	if n <= f.fails[id] {
		return "", errors.New("mirror down")
	}
	for i := int64(1); i <= 10; i++ {
		select {
		case <-ctx.Done():
			time.Sleep(f.slowStop)
			return "", ctx.Err()
		case <-time.After(f.delay / 10):
		}
		progress(i*100, 1000, "fake")
	}
	return filepath.Join(dir, "x.osz"), nil
}

func sets(from, to int) []core.Set {
	var out []core.Set
	for i := from; i <= to; i++ {
		out = append(out, core.Set{ID: i, Artist: "A", Title: "T"})
	}
	return out
}

func final(t *testing.T, ch <-chan core.JobSnapshot) core.JobSnapshot {
	t.Helper()
	timeout := time.After(time.Minute)
	for {
		select {
		case s := <-ch:
			if !s.Running {
				return s
			}
		case <-timeout:
			t.Fatal("no final snapshot")
		}
	}
}

func TestAllSucceedWithSkips(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{delay: time.Second}
		m := New(f)
		if m.Snapshot() != nil {
			t.Fatal("snapshot before any job")
		}
		ch, stop := m.Subscribe()
		dir := filepath.Join(t.TempDir(), "a", "b")
		in := sets(1, 40)
		in[0].Have, in[1].Have = true, true
		m.Start(7, "col", in, dir, 16, false)

		time.Sleep(600 * time.Millisecond)
		mid := m.Snapshot()
		if len(mid.Active) != 16 || mid.BytesPerSec <= 0 || mid.Active[0].Title != "A - T" ||
			!slices.IsSortedFunc(mid.Active, func(a, b core.ActiveDownload) int { return a.SetID - b.SetID }) {
			t.Fatalf("mid job: %+v", mid)
		}

		s := final(t, ch)
		if s.Total != 40 || s.Done != 38 || s.Skipped != 2 || len(s.DoneIDs) != 38 || s.Bytes != 38000 ||
			s.Failed == nil || s.Active == nil || len(s.Active) != 0 || s.CollectionID != 7 || s.Name != "col" {
			t.Fatalf("final: %+v", s)
		}
		if f.calls[1]+f.calls[2] != 0 {
			t.Fatal("fetched an owned set")
		}
		if _, err := os.Stat(dir); err != nil {
			t.Fatal(err)
		}
		stop()
		stop()
		if _, ok := <-ch; ok {
			t.Fatal("channel still open")
		}
	})
}

func TestRetryAndFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{fails: map[int]int{1: 1, 2: 99}}
		m := New(f)
		ch, stop := m.Subscribe()
		defer stop()
		begin := time.Now()
		m.Start(1, "c", []core.Set{{ID: 1}, {ID: 2}, {ID: 3}}, t.TempDir(), 2, false)
		s := final(t, ch)
		want := core.FailedSet{SetID: 2, Title: "Mapset 2", Reason: "mirror down"}
		if s.Done != 2 || len(s.Failed) != 1 || s.Failed[0] != want {
			t.Fatalf("final: %+v", s)
		}
		if f.calls[1] != 2 || f.calls[2] != 2 || time.Since(begin) < 2*time.Second {
			t.Fatalf("calls %v after %v", f.calls, time.Since(begin))
		}
	})
}

func TestCancelThenRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{delay: time.Second, slowStop: 300 * time.Millisecond}
		m := New(f)
		ch, stop := m.Subscribe()
		defer stop()
		dir := t.TempDir()
		m.Start(1, "c", sets(1, 100), dir, 4, false)
		time.Sleep(1500 * time.Millisecond)

		begin := time.Now()
		s := m.Cancel()
		if s.Running || s.Done != 4 || len(s.Failed) != 0 || len(s.Active) != 0 || time.Since(begin) != 0 {
			t.Fatalf("cancel: %+v", s)
		}
		if got := final(t, ch); got.Done != 4 {
			t.Fatalf("subscriber: %+v", got)
		}

		m.Start(2, "d", sets(5, 8), dir, 4, false)
		if s := final(t, ch); s.Done != 4 || s.Total != 4 || s.CollectionID != 2 {
			t.Fatalf("restart: %+v", s)
		}
		if f.overlap {
			t.Fatal("two fetches of one set at once")
		}
	})
}

func TestStartWhileRunningAppends(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{delay: time.Second, fails: map[int]int{3: 2}}
		m := New(f)
		ch, stop := m.Subscribe()
		defer stop()
		dir := t.TempDir()
		m.Start(1, "c", sets(1, 6), dir, 3, false)
		time.Sleep(2500 * time.Millisecond)
		if s := m.Snapshot(); len(s.Failed) != 1 {
			t.Fatalf("expected a failure by now: %+v", s)
		}
		if s := m.Start(1, "c", sets(1, 10), dir, 3, false); s.Total != 10 || len(s.Failed) != 0 {
			t.Fatalf("append: %+v", s)
		}
		s := final(t, ch)
		if s.Done != 10 || s.Total != 10 || len(s.Failed) != 0 || f.calls[1] != 1 {
			t.Fatalf("final: %+v calls %v", s, f.calls)
		}
	})
}

func TestNothingToFetch(t *testing.T) {
	m := New(&fake{})
	if s := m.Cancel(); s.Failed == nil || s.DoneIDs == nil {
		t.Fatal("nil slices")
	}
	if s := m.Start(1, "c", []core.Set{{ID: 1, Have: true}}, t.TempDir(), 4, false); s.Running || s.Skipped != 1 {
		t.Fatalf("%+v", s)
	}
}

func TestBadFolderFailsEverySet(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	s := New(&fake{}).Start(1, "c", sets(1, 3), filepath.Join(file, "x"), 4, false)
	if s.Running || len(s.Failed) != 3 {
		t.Fatalf("%+v", s)
	}
}

func TestPublishRate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := New(&fake{delay: 100 * time.Millisecond})
		ch, stop := m.Subscribe()
		defer stop()
		m.Start(1, "c", sets(1, 320), t.TempDir(), 16, false)
		n := 0
		for s := range ch {
			n++
			if !s.Running {
				break
			}
		}
		if n < 6 || n > 10 {
			t.Fatalf("%d snapshots in 2 seconds", n)
		}
	})
}

func TestNoGoroutineLeak(t *testing.T) {
	before := runtime.NumGoroutine()
	m := New(&fake{delay: time.Millisecond})
	ch, stop := m.Subscribe()
	defer stop()
	m.Start(1, "c", sets(1, 500), t.TempDir(), 16, false)
	if s := final(t, ch); s.Done != 500 {
		t.Fatalf("%+v", s)
	}
	time.Sleep(50 * time.Millisecond)
	if after := runtime.NumGoroutine(); after > before+2 {
		t.Fatalf("goroutines: %d before, %d after", before, after)
	}
}

type broken struct {
	err   error
	calls atomic.Int32
}

func (b *broken) Fetch(context.Context, int, bool, string, func(int64, int64, string)) (string, error) {
	b.calls.Add(1)
	return "", b.err
}

func TestDiskErrorStopsJob(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &broken{err: fmt.Errorf("disk full%w", core.ErrDisk)}
		m := New(f)
		m.Start(1, "c", sets(1, 500), t.TempDir(), 4, false)
		synctest.Wait()
		if s := m.Snapshot(); s.Running || len(s.Failed) != 1 || f.calls.Load() > 4 {
			t.Fatalf("calls %d, %+v", f.calls.Load(), s)
		}
	})
}

func TestFinalErrorIsNotRetried(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &broken{err: core.ErrFinal}
		m := New(f)
		m.Start(1, "c", sets(1, 5), t.TempDir(), 2, false)
		synctest.Wait()
		if s := m.Snapshot(); s.Running || len(s.Failed) != 5 || f.calls.Load() != 5 {
			t.Fatalf("calls %d, %+v", f.calls.Load(), s)
		}
	})
}
