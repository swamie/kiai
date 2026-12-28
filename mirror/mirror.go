// Package mirror downloads beatmap sets from public osu! mirrors.
package mirror

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"kiai/core"
)

const (
	userAgent     = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 " + core.Name + "/" + core.Version
	bufferSize    = 64 << 10
	progressEvery = 200 * time.Millisecond
	maxCooldown   = 60 * time.Second
	maxNameBytes  = 150
	maxWait       = 90 * time.Second // spent on cooling mirrors, per Fetch
	maxPathBytes  = 240              // osu! and Explorer cannot open paths over 259 characters
)

var (
	errNoMap error = finalError("No mirror has this map.")
	errBusy        = errors.New("The mirrors are busy or offline. Try again later.")
	errTired error = finalError(errBusy.Error())
)

type finalError string

func (e finalError) Error() string        { return string(e) }
func (e finalError) Is(target error) bool { return target == core.ErrFinal }

// source is one mirror. The URLs hold a single %d for the set id.
type source struct {
	name    string
	full    string
	noVideo string
}

// Fastest first.
var defaultSources = []source{
	{"catboy.best", "https://catboy.best/d/%d", "https://catboy.best/d/%dn"},
	{"osu.direct", "https://osu.direct/api/d/%d", "https://osu.direct/api/d/%d?noVideo=true"},
	{"beatconnect.io", "https://beatconnect.io/b/%d", "https://beatconnect.io/b/%d?novideo=1"},
	{"sayobot.cn", "https://dl.sayobot.cn/beatmaps/download/full/%d", "https://dl.sayobot.cn/beatmaps/download/novideo/%d"},
}

type Fetcher struct {
	client   *http.Client
	sources  []source
	stall    time.Duration
	cooldown time.Duration
	maxWait  time.Duration

	mu    sync.Mutex
	until []time.Time
}

var _ core.Fetcher = (*Fetcher)(nil)

func New() *Fetcher { return newFetcher(defaultSources) }

func newFetcher(sources []source) *Fetcher {
	return &Fetcher{
		client: &http.Client{Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          64,
			MaxIdleConnsPerHost:   16,
			IdleConnTimeout:       60 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 20 * time.Second,
			DisableCompression:    true,
		}},
		sources:  sources,
		stall:    30 * time.Second,
		cooldown: 10 * time.Second,
		maxWait:  maxWait,
		until:    make([]time.Time, len(sources)),
	}
}

// coolError means the mirror itself failed, so Fetch leaves it alone for a while.
type coolError struct {
	wait  time.Duration
	retry bool
}

func (e *coolError) Error() string { return "mirror unavailable" }

// diskError stops the fallback, since another mirror cannot fix it.
type diskError struct {
	err     error
	oneFile bool // other sets can still be saved
}

func (e *diskError) Error() string { return "Could not save the map: " + e.err.Error() }
func (e *diskError) Unwrap() error { return e.err }
func (e *diskError) Is(target error) bool {
	return target == core.ErrDisk && !e.oneFile
}

func (f *Fetcher) Fetch(ctx context.Context, setID int, noVideo bool, dir string, progress func(got, size int64, mirror string)) (string, error) {
	if progress == nil {
		progress = func(int64, int64, string) {}
	}
	pending := make([]int, len(f.sources))
	for i := range pending {
		pending[i] = i
	}
	retried := make([]bool, len(f.sources))
	result := errNoMap
	var waited time.Duration

	for len(pending) > 0 {
		at, wait, probe := f.pick(pending)
		if wait > 0 {
			if waited >= f.maxWait {
				return "", errTired
			}
			wait = min(wait, time.Second) // a probe may clear the mirror early
			waited += wait
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(wait):
			}
			continue
		}
		i := pending[at]
		path, err := f.try(ctx, f.sources[i], setID, noVideo, dir, progress)
		if err == nil {
			f.clear(i, probe)
			return path, nil
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		var disk *diskError
		if errors.As(err, &disk) {
			return "", err
		}
		var cool *coolError
		if errors.As(err, &cool) {
			f.cool(i, cool.wait)
			if cool.retry && !retried[i] {
				retried[i] = true
				continue
			}
			result = errBusy
		} else {
			f.clear(i, probe)
		}
		pending = append(pending[:at], pending[at+1:]...)
	}
	return "", result
}

// pick returns the position in pending of the first mirror that is not cooling
// down. If all are, it returns how long until the first one is ready. A mirror
// that just cooled down is given to one caller as a probe and keeps cooling for
// the rest, so a mirror that never responds does not block every worker at once.
func (f *Fetcher) pick(pending []int) (at int, wait time.Duration, probe time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	var shortest time.Duration
	for at, i := range pending {
		wait := f.until[i].Sub(now)
		if wait <= 0 {
			if !f.until[i].IsZero() {
				f.until[i] = now.Add(f.cooldown)
			}
			return at, 0, f.until[i]
		}
		if shortest == 0 || wait < shortest {
			shortest = wait
		}
	}
	return 0, shortest, time.Time{}
}

// clear ends the cooldown after a good probe, unless the mirror failed again since.
func (f *Fetcher) clear(i int, probe time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.until[i].Equal(probe) {
		f.until[i] = time.Time{}
	}
}

func (f *Fetcher) cool(i int, wait time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t := time.Now().Add(wait); t.After(f.until[i]) {
		f.until[i] = t
	}
}

func (f *Fetcher) try(parent context.Context, src source, setID int, noVideo bool, dir string, progress func(int64, int64, string)) (string, error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	format := src.full
	if noVideo {
		format = src.noVideo
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf(format, setID), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", userAgent)

	resp, err := f.client.Do(req)
	if err != nil {
		return "", &coolError{wait: f.cooldown}
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return "", &coolError{wait: f.retryAfter(resp.Header.Get("Retry-After")), retry: true}
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("status %d", resp.StatusCode)
	}
	kind := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(kind, "json") || strings.Contains(kind, "html") {
		return "", errors.New("not a beatmap file")
	}

	stall := time.AfterFunc(f.stall, cancel)
	defer stall.Stop()

	var magic [4]byte
	if _, err := io.ReadFull(resp.Body, magic[:]); err == io.EOF || err == io.ErrUnexpectedEOF {
		return "", errors.New("empty file")
	} else if err != nil {
		return "", &coolError{wait: f.cooldown}
	}
	if string(magic[:]) != "PK\x03\x04" {
		return "", errors.New("not a zip file")
	}

	part := filepath.Join(dir, strconv.Itoa(setID)+".osz.part")
	if err := f.save(part, magic[:], resp, stall, src.name, progress); err != nil {
		os.Remove(part)
		return "", err
	}
	if err := parent.Err(); err != nil {
		os.Remove(part)
		return "", err
	}
	final := filepath.Join(dir, fileName(setID, resp.Header.Get("Content-Disposition")))
	if len(final) > maxPathBytes {
		final = filepath.Join(dir, strconv.Itoa(setID)+".osz")
	}
	if err := patiently(parent, func() error { return os.Rename(part, final) }); err != nil {
		os.Remove(part)
		return "", &diskError{err: err, oneFile: true}
	}
	return final, nil
}

// patiently repeats do for about 3 seconds. On Windows an antivirus scan can
// hold a new or just deleted file open for a moment.
func patiently(ctx context.Context, do func() error) error {
	for wait := 100 * time.Millisecond; ; wait *= 2 {
		err := do()
		if err == nil || wait > 2*time.Second {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(wait):
		}
	}
}

func (f *Fetcher) save(part string, head []byte, resp *http.Response, stall *time.Timer, mirror string, progress func(int64, int64, string)) (err error) {
	var out *os.File
	err = patiently(resp.Request.Context(), func() (err error) {
		out, err = os.Create(part)
		return err
	})
	if err != nil {
		return &diskError{err: err}
	}
	defer func() {
		if cerr := out.Close(); cerr != nil && err == nil {
			err = &diskError{err: cerr}
		}
	}()
	if _, err := out.Write(head); err != nil {
		return &diskError{err: err}
	}

	got, size := int64(len(head)), max(resp.ContentLength, 0)
	progress(got, size, mirror)
	last := time.Now()
	buf := make([]byte, bufferSize)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			stall.Reset(f.stall)
			if _, err := out.Write(buf[:n]); err != nil {
				return &diskError{err: err}
			}
			got += int64(n)
			if now := time.Now(); now.Sub(last) >= progressEvery {
				last = now
				progress(got, size, mirror)
			}
		}
		if rerr == io.EOF {
			progress(got, size, mirror)
			return nil
		}
		if rerr != nil {
			return &coolError{wait: f.cooldown}
		}
	}
}

func (f *Fetcher) retryAfter(header string) time.Duration {
	wait := f.cooldown
	if secs, err := strconv.Atoi(header); err == nil && secs >= 0 {
		wait = time.Duration(secs) * time.Second
	} else if at, err := http.ParseTime(header); err == nil {
		wait = time.Until(at)
	}
	return min(max(wait, 0), maxCooldown)
}

// fileName always starts with the set id, which is how owned sets are found.
func fileName(setID int, disposition string) string {
	id := strconv.Itoa(setID)
	_, params, _ := mime.ParseMediaType(disposition)
	name := strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || r == utf8.RuneError || strings.ContainsRune(`<>:"/\|?*`, r) {
			return -1
		}
		return r
	}, params["filename"])
	if ext := len(name) - len(".osz"); ext >= 0 && strings.EqualFold(name[ext:], ".osz") {
		name = name[:ext]
	}
	// beatconnect.io prefixes no-video files with "n".
	if rest, ok := strings.CutPrefix(strings.TrimPrefix(name, "n"), id); ok {
		name = rest
	}
	if len(name) > maxNameBytes {
		cut := maxNameBytes
		for !utf8.RuneStart(name[cut]) {
			cut--
		}
		name = name[:cut]
	}
	name = strings.Trim(name, " .")
	if name == "" {
		return id + ".osz"
	}
	return id + " " + name + ".osz"
}
