// Package job runs the download queue. It runs one job at a time with a set
// number of workers and sends progress snapshots to subscribers.
package job

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"time"

	"kiai/core"
)

const (
	retryDelay   = 2 * time.Second
	publishEvery = 250 * time.Millisecond
	rateSamples  = 8
)

type item struct {
	id      int
	title   string
	dir     string
	noVideo bool
}

// run is the state of one job. Manager.mu guards every field.
type run struct {
	collectionID int
	name         string
	ctx          context.Context
	cancel       context.CancelFunc
	running      bool
	parallel     int
	workers      int
	queue        []item
	seen         map[int]bool // skipped, queued, active or done. Failed sets leave it so they can be queued again.
	active       map[int]*core.ActiveDownload
	total        int
	skipped      int
	failed       []core.FailedSet
	done         []int
	bytes        int64
	bytesPerSec  int64

	// ready closes when the previous job's workers have all exited, so a
	// restart right after a cancel never has two fetches on the same file.
	ready <-chan struct{}
	idle  chan struct{}
}

type Manager struct {
	fetcher core.Fetcher

	mu   sync.Mutex
	run  *run
	idle <-chan struct{}
	subs map[chan core.JobSnapshot]struct{}
}

var _ core.Jobs = (*Manager)(nil)

func New(f core.Fetcher) *Manager {
	idle := make(chan struct{})
	close(idle)
	return &Manager{fetcher: f, idle: idle, subs: map[chan core.JobSnapshot]struct{}{}}
}

func (m *Manager) Start(collectionID int, name string, sets []core.Set, dir string, parallel int, noVideo bool) core.JobSnapshot {
	dirErr := os.MkdirAll(dir, 0o755)

	m.mu.Lock()
	defer m.mu.Unlock()

	fresh := m.run == nil || !m.run.running
	if fresh {
		ctx, cancel := context.WithCancel(context.Background())
		m.run = &run{
			collectionID: collectionID,
			name:         name,
			ctx:          ctx,
			cancel:       cancel,
			running:      true,
			seen:         make(map[int]bool, len(sets)),
			active:       map[int]*core.ActiveDownload{},
			ready:        m.idle,
			idle:         make(chan struct{}),
		}
	}
	r := m.run
	r.parallel = max(parallel, 1)

	for _, s := range sets {
		if r.seen[s.ID] {
			continue
		}
		if i := slices.IndexFunc(r.failed, func(f core.FailedSet) bool { return f.SetID == s.ID }); i >= 0 {
			r.failed = slices.Delete(r.failed, i, i+1)
		} else {
			r.total++
		}
		switch {
		case s.Have:
			r.seen[s.ID] = true
			r.skipped++
		case dirErr != nil:
			r.failed = append(r.failed, core.FailedSet{SetID: s.ID, Title: title(s), Reason: "Could not create the Songs folder: " + dirErr.Error()})
		default:
			r.seen[s.ID] = true
			r.queue = append(r.queue, item{id: s.ID, title: title(s), dir: dir, noVideo: noVideo})
		}
	}

	for n := min(r.parallel-r.workers, len(r.queue)); n > 0; n-- {
		r.workers++
		go m.work(r)
	}
	if r.workers == 0 {
		r.stop()
	} else if fresh {
		m.idle = r.idle
		go m.tick(r)
	}
	m.publish()
	return r.snapshot()
}

func (m *Manager) Cancel() core.JobSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.run == nil {
		return (&run{}).snapshot()
	}
	if m.run.running {
		m.run.stop()
		m.publish()
	}
	return m.run.snapshot()
}

func (m *Manager) Snapshot() *core.JobSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.run == nil {
		return nil
	}
	s := m.run.snapshot()
	return &s
}

// Subscribe returns a channel that holds only the newest snapshot, starting
// with the current one. Snapshots are shared between subscribers: read only.
func (m *Manager) Subscribe() (<-chan core.JobSnapshot, func()) {
	ch := make(chan core.JobSnapshot, 1)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.subs[ch] = struct{}{}
	if m.run != nil {
		ch <- m.run.snapshot()
	}
	return ch, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if _, ok := m.subs[ch]; ok {
			delete(m.subs, ch)
			close(ch)
		}
	}
}

func (m *Manager) work(r *run) {
	<-r.ready
	for {
		it, ok := m.next(r)
		if !ok {
			return
		}
		err := m.fetch(r, it)
		if err != nil && !errors.Is(err, core.ErrDisk) && !errors.Is(err, core.ErrFinal) {
			select {
			case <-r.ctx.Done():
			case <-time.After(retryDelay):
				err = m.fetch(r, it)
			}
		}
		m.settle(r, it, err)
	}
}

// next returns the next set to download, or false when the calling worker must exit.
func (m *Manager) next(r *run) (item, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(r.queue) > 0 && r.workers <= r.parallel {
		it := r.queue[0]
		r.queue = r.queue[1:]
		r.active[it.id] = &core.ActiveDownload{SetID: it.id, Title: it.title}
		return it, true
	}
	r.workers--
	if r.workers == 0 {
		if r.running {
			r.stop()
			m.publish()
		}
		close(r.idle)
	}
	return item{}, false
}

func (m *Manager) fetch(r *run, it item) error {
	var last int64
	_, err := m.fetcher.Fetch(r.ctx, it.id, it.noVideo, it.dir, func(got, size int64, mirror string) {
		m.mu.Lock()
		defer m.mu.Unlock()
		a := r.active[it.id]
		if a == nil {
			return
		}
		if got < last { // the next mirror started from zero
			last = 0
		}
		r.bytes += got - last
		last = got
		a.Got, a.Size, a.Mirror = got, size, mirror
	})
	return err
}

func (m *Manager) settle(r *run, it item, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !r.running {
		return
	}
	delete(r.active, it.id)
	if err != nil {
		delete(r.seen, it.id)
		r.failed = append(r.failed, core.FailedSet{SetID: it.id, Title: it.title, Reason: err.Error()})
		if errors.Is(err, core.ErrDisk) {
			r.stop()
			m.publish()
		}
		return
	}
	r.done = append(r.done, it.id)
}

// tick measures speed and publishes progress until the job stops.
func (m *Manager) tick(r *run) {
	t := time.NewTicker(publishEvery)
	defer t.Stop()
	type sample struct {
		at    time.Time
		bytes int64
	}
	samples := []sample{{at: time.Now()}}
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-t.C:
		}
		m.mu.Lock()
		if !r.running {
			m.mu.Unlock()
			return
		}
		now := time.Now()
		oldest := samples[0]
		if span := now.Sub(oldest.at).Seconds(); span > 0 {
			r.bytesPerSec = int64(float64(r.bytes-oldest.bytes) / span)
		}
		if len(samples) == rateSamples {
			samples = slices.Delete(samples, 0, 1)
		}
		samples = append(samples, sample{now, r.bytes})
		m.publish()
		m.mu.Unlock()
	}
}

// publish needs m.mu held, which makes it the only sender.
func (m *Manager) publish() {
	if len(m.subs) == 0 {
		return
	}
	s := m.run.snapshot()
	for ch := range m.subs {
		select {
		case <-ch:
		default:
		}
		ch <- s
	}
}

func (r *run) stop() {
	r.cancel()
	r.running = false
	r.queue = nil
	r.seen = nil
	r.bytesPerSec = 0
	clear(r.active)
}

func (r *run) snapshot() core.JobSnapshot {
	s := core.JobSnapshot{
		CollectionID: r.collectionID,
		Name:         r.name,
		Running:      r.running,
		Total:        r.total,
		Done:         len(r.done),
		Skipped:      r.skipped,
		Failed:       append([]core.FailedSet{}, r.failed...),
		DoneIDs:      append([]int{}, r.done...),
		Bytes:        r.bytes,
		BytesPerSec:  r.bytesPerSec,
		Active:       make([]core.ActiveDownload, 0, len(r.active)),
	}
	for _, a := range r.active {
		s.Active = append(s.Active, *a)
	}
	slices.SortFunc(s.Active, func(a, b core.ActiveDownload) int { return a.SetID - b.SetID })
	return s
}

func title(s core.Set) string {
	switch {
	case s.Artist == "" && s.Title == "":
		return fmt.Sprintf("Mapset %d", s.ID)
	case s.Artist == "":
		return s.Title
	case s.Title == "":
		return s.Artist
	}
	return s.Artist + " - " + s.Title
}
