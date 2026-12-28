// Package server serves Kiai's page and its local HTTP API on 127.0.0.1.
package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"kiai/core"
)

const pendingOpenFor = 30 * time.Second

var ownHosts = map[string]bool{
	"127.0.0.1:" + strconv.Itoa(core.Port): true,
	"localhost:" + strconv.Itoa(core.Port): true,
}

type Deps struct {
	Catalog         core.Catalog
	Jobs            core.Jobs
	Static          fs.FS // index.html at its root
	Load            func() core.Settings
	Save            func(core.Settings) error
	Owned           func(songsDir string) (map[int]struct{}, error)
	Usable          func(dir string) bool
	CollDBPath      func(songsDir string) string // "" when there is no osu! stable install
	CollDBAdd       func(path, name string, checksums []string) (int, error)
	OsuRunning      func() bool
	ProtoSupported  func() bool
	ProtoRegistered func() bool
	ProtoSet        func(enable bool) error
	Quit            func() // called once, after the server has shut down

	// ShowPage is optional. It runs when a second launch hands over a link
	// and no page is connected, so main can open the browser.
	ShowPage func(id int)
}

type Server struct {
	d         Deps
	cache     collectionCache
	idleAfter time.Duration
	heartbeat time.Duration

	quitOnce sync.Once
	quit     chan struct{}

	mu       sync.Mutex
	pages    map[chan int]struct{}
	lastBusy time.Time
	pending  *pendingOpen
}

type pendingOpen struct {
	id int
	at time.Time
}

func New(d Deps) *Server {
	return &Server{
		d:         d,
		idleAfter: 45 * time.Second,
		heartbeat: 20 * time.Second,
		quit:      make(chan struct{}),
		pages:     map[chan int]struct{}{},
		lastBusy:  time.Now(),
	}
}

func address() string { return net.JoinHostPort("127.0.0.1", strconv.Itoa(core.Port)) }

func Listen() (net.Listener, error) { return net.Listen("tcp4", address()) }

// Handoff gives a link to the Kiai that is already running. It reports whether
// that instance took it.
func Handoff(id int) bool { return handoff("http://"+address(), id) }

func handoff(base string, id int) bool {
	body, _ := json.Marshal(idRequest{ID: id})
	client := http.Client{Timeout: time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	res, err := client.Post(base+"/api/open", "application/json", bytes.NewReader(body))
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode == http.StatusOK
}

// Open tells every connected page to show a collection, or the home view for
// id 0. With no page connected, the next one to connect within 30 seconds gets it.
func (s *Server) Open(id int) { s.open(id) }

func (s *Server) open(id int) (delivered bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastBusy = time.Now()
	if len(s.pages) == 0 {
		s.pending = &pendingOpen{id: id, at: time.Now()}
		return false
	}
	for page := range s.pages {
		select {
		case page <- id:
		default:
		}
	}
	return true
}

func (s *Server) connect() chan int {
	page := make(chan int, 8)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending != nil && time.Since(s.pending.at) < pendingOpenFor {
		page <- s.pending.id
	}
	s.pending = nil
	s.pages[page] = struct{}{}
	return page
}

func (s *Server) disconnect(page chan int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pages, page)
	s.lastBusy = time.Now()
}

func (s *Server) idle() bool {
	job := s.d.Jobs.Snapshot()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.pages) > 0 || (job != nil && job.Running) {
		s.lastBusy = time.Now()
	}
	return time.Since(s.lastBusy) >= s.idleAfter
}

func (s *Server) stop() { s.quitOnce.Do(func() { close(s.quit) }) }

// Run serves until /api/quit or the idle exit, calls Deps.Quit and returns nil.
func (s *Server) Run(ln net.Listener) error {
	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       time.Minute,
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()

	s.mu.Lock()
	s.lastBusy = time.Now()
	s.mu.Unlock()
	tick := time.NewTicker(s.idleAfter / 15)
	defer tick.Stop()
	for {
		select {
		case err := <-failed:
			return err
		case <-tick.C:
			if s.idle() {
				s.stop()
			}
		case <-s.quit:
			s.d.Jobs.Cancel() // the workers remove their .part files
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if err := srv.Shutdown(ctx); errors.Is(err, context.DeadlineExceeded) {
				srv.Close()
			}
			s.d.Quit()
			return nil
		}
	}
}
