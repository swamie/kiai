package server

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"kiai/core"
)

const maxBody = 1 << 20

type idRequest struct {
	ID int `json:"id"`
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/state", s.getState)
	mux.HandleFunc("POST /api/settings", s.postSettings)
	mux.HandleFunc("GET /api/collection", s.getCollection)
	mux.HandleFunc("GET /api/browse", s.getBrowse)
	mux.HandleFunc("POST /api/download", s.postDownload)
	mux.HandleFunc("POST /api/cancel", s.postCancel)
	mux.HandleFunc("POST /api/colldb", s.postCollDB)
	mux.HandleFunc("POST /api/protocol", s.postProtocol)
	mux.HandleFunc("POST /api/open", s.postOpen)
	mux.HandleFunc("POST /api/quit", s.postQuit)
	mux.HandleFunc("GET /api/events", s.getEvents)
	static := http.FileServerFS(s.d.Static)
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		static.ServeHTTP(w, r)
	})
	return guard(mux)
}

// guard refuses API requests from other sites. The Host check stops DNS
// rebinding and the Origin check stops cross-site requests.
func guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if !ownHosts[r.Host] || (origin != "" && origin != "http://"+r.Host) {
			fail(w, http.StatusForbidden, "Only the Kiai page can do that.")
			return
		}
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": message})
}

func read(w http.ResponseWriter, r *http.Request, into any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(into); err != nil {
		fail(w, http.StatusBadRequest, "Kiai could not read what the page sent. Reload the page.")
		return false
	}
	return true
}

func (s *Server) state() core.State {
	settings := s.d.Load()
	return core.State{
		Version:     core.Version,
		Settings:    settings,
		SongsDirOK:  s.d.Usable(settings.SongsDir),
		CollDBPath:  s.d.CollDBPath(settings.SongsDir),
		Protocol:    s.d.ProtoRegistered(),
		ProtocolCan: s.d.ProtoSupported(),
		Job:         s.d.Jobs.Snapshot(),
	}
}

func (s *Server) getState(w http.ResponseWriter, r *http.Request) { reply(w, s.state()) }

func (s *Server) postSettings(w http.ResponseWriter, r *http.Request) {
	var settings core.Settings
	if !read(w, r, &settings) {
		return
	}
	if settings.Parallel < 1 || settings.Parallel > 16 {
		fail(w, http.StatusBadRequest, "Downloads at the same time must be a number from 1 to 16.")
		return
	}
	if !s.d.Usable(settings.SongsDir) {
		fail(w, http.StatusBadRequest, "Kiai cannot save maps in that folder. Check the path or use another folder.")
		return
	}
	if err := s.d.Save(settings); err != nil {
		fail(w, http.StatusInternalServerError, "Could not save your settings: "+err.Error())
		return
	}
	reply(w, s.state())
}

func (s *Server) getCollection(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.URL.Query().Get("id"))
	if err != nil || id < 1 {
		fail(w, http.StatusBadRequest, "That is not a collection ID.")
		return
	}
	col, err := s.collection(r.Context(), id)
	if err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	var owned map[int]struct{}
	if dir := s.d.Load().SongsDir; s.d.Usable(dir) {
		// If the folder cannot be read, the page still shows the maps, all as missing.
		owned, _ = s.d.Owned(dir)
	}
	view := *col
	view.Sets = markHave(col.Sets, owned)

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Vary", "Accept-Encoding")
	var out io.Writer = w
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		w.Header().Set("Content-Encoding", "gzip")
		zip, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
		defer zip.Close()
		out = zip
	}
	json.NewEncoder(out).Encode(view)
}

func (s *Server) getBrowse(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind := q.Get("kind")
	switch kind {
	case "popular", "recent", "search":
	default:
		fail(w, http.StatusBadRequest, "Kiai cannot show that list.")
		return
	}
	page, err := s.d.Catalog.Browse(r.Context(), kind, q.Get("q"), q.Get("cursor"))
	if err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	view := *page
	if view.Collections == nil {
		view.Collections = []core.Card{}
	}
	reply(w, view)
}

func (s *Server) postDownload(w http.ResponseWriter, r *http.Request) {
	var req core.DownloadRequest
	if !read(w, r, &req) {
		return
	}
	settings := s.d.Load()
	if !s.d.Usable(settings.SongsDir) {
		fail(w, http.StatusBadRequest, "Set your Songs folder in Settings first.")
		return
	}
	col, err := s.collection(r.Context(), req.ID)
	if err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	sets := pick(col.Sets, req.SetIDs)
	if len(sets) < len(req.SetIDs) {
		// A job can hold sets from several collections, and retry names only one.
		sets = s.cache.pickMore(sets, req.SetIDs)
	}
	if len(sets) == 0 {
		fail(w, http.StatusBadRequest, "There are no maps to download here.")
		return
	}
	owned, err := s.d.Owned(settings.SongsDir)
	if err != nil {
		fail(w, http.StatusInternalServerError, "Could not read your Songs folder: "+err.Error())
		return
	}
	reply(w, s.d.Jobs.Start(col.ID, col.Name, markHave(sets, owned), settings.SongsDir, settings.Parallel, settings.NoVideo))
}

func pick(sets []core.Set, ids []int) []core.Set {
	if len(ids) == 0 {
		return sets
	}
	wanted := make(map[int]struct{}, len(ids))
	for _, id := range ids {
		wanted[id] = struct{}{}
	}
	var picked []core.Set
	for _, set := range sets {
		if _, ok := wanted[set.ID]; ok {
			picked = append(picked, set)
		}
	}
	return picked
}

func (s *Server) postCancel(w http.ResponseWriter, r *http.Request) { reply(w, s.d.Jobs.Cancel()) }

func (s *Server) postCollDB(w http.ResponseWriter, r *http.Request) {
	var req idRequest
	if !read(w, r, &req) {
		return
	}
	path := s.d.CollDBPath(s.d.Load().SongsDir)
	if path == "" {
		fail(w, http.StatusBadRequest, "Kiai could not find osu! stable. Check the Songs folder in Settings.")
		return
	}
	col, err := s.collection(r.Context(), req.ID)
	if err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	var checksums []string
	for _, set := range col.Sets {
		for _, diff := range set.Diffs {
			if diff.Checksum != "" {
				checksums = append(checksums, diff.Checksum)
			}
		}
	}
	if s.d.OsuRunning() {
		fail(w, http.StatusConflict, "Close osu! first. If osu! is open, it erases the new collection when it closes.")
		return
	}
	added, err := s.d.CollDBAdd(path, col.Name, checksums)
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error()+". Your osu! collections were not changed.")
		return
	}
	reply(w, struct {
		Added int    `json:"added"`
		Path  string `json:"path"`
	}{added, path})
}

func (s *Server) postProtocol(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enable bool `json:"enable"`
	}
	if !read(w, r, &req) {
		return
	}
	if !s.d.ProtoSupported() {
		fail(w, http.StatusBadRequest, "Kiai cannot open links from osucollector.com on this computer.")
		return
	}
	if err := s.d.ProtoSet(req.Enable); err != nil {
		fail(w, http.StatusInternalServerError, "Could not change the link setting: "+err.Error())
		return
	}
	reply(w, s.state())
}

func (s *Server) postOpen(w http.ResponseWriter, r *http.Request) {
	var req idRequest
	if !read(w, r, &req) {
		return
	}
	if !s.open(req.ID) && s.d.ShowPage != nil {
		go s.d.ShowPage(req.ID)
	}
	reply(w, struct{}{})
}

func (s *Server) postQuit(w http.ResponseWriter, r *http.Request) {
	reply(w, struct{}{})
	s.stop()
}

func (s *Server) getEvents(w http.ResponseWriter, r *http.Request) {
	out := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")

	jobs, unsubscribe := s.d.Jobs.Subscribe()
	defer unsubscribe()
	opens := s.connect()
	defer s.disconnect(opens)

	send := func(event string, v any) error {
		fmt.Fprintf(w, "event: %s\ndata: ", event)
		json.NewEncoder(w).Encode(v)
		io.WriteString(w, "\n")
		return out.Flush()
	}
	var sent []int // done IDs this page already has
	sendJob := func(job core.JobSnapshot) error {
		all := job.DoneIDs
		if len(all) >= len(sent) && slices.Equal(all[:len(sent)], sent) {
			job.DoneIDs = all[len(sent):]
		}
		sent = all
		return send("job", job)
	}
	if job := s.d.Jobs.Snapshot(); job != nil {
		if sendJob(*job) != nil {
			return
		}
	} else if out.Flush() != nil {
		return
	}

	beat := time.NewTicker(s.heartbeat)
	defer beat.Stop()
	for {
		var err error
		select {
		case <-r.Context().Done():
			return
		case <-s.quit:
			return
		case job, ok := <-jobs:
			if !ok {
				jobs = nil
				continue
			}
			err = sendJob(job)
		case id := <-opens:
			err = send("open", idRequest{ID: id})
		case <-beat.C:
			io.WriteString(w, ": still here\n\n")
			err = out.Flush()
		}
		if err != nil {
			return
		}
	}
}
