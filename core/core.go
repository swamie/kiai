// Package core holds the types every other package shares.
//
// Kiai is a free downloader for osucollector.com collections. It is one binary
// and uses only the standard library. It serves a local web page on 127.0.0.1
// and answers the site's osucollector://collections/<id> links.
//
// Package map (each package imports core and nothing else of ours, except
// job, server and main):
//
//	collector  reads the osucollector.com API         implements Catalog
//	mirror     downloads .osz files from the mirrors  implements Fetcher
//	osudir     finds the osu! Songs folder, lists owned sets
//	colldb     reads and writes osu! stable collection.db
//	proto      registers the osucollector:// link handler per OS
//	winreg     reads the Windows registry, used by osudir and proto
//	job        runs the download queue                implements Jobs
//	server     local HTTP API, SSE, embedded page, single instance, idle exit
//	ui         index.html, style.css, app.js, embed.go (var FS embed.FS)
//	main.go    wiring
//
// Local HTTP API, all JSON, served by package server on 127.0.0.1:Port:
//
//	GET  /api/state                  returns State
//	POST /api/settings   Settings    returns State        (saves config)
//	GET  /api/collection?id=N        returns Collection   (Sets[].Have filled in)
//	GET  /api/browse?kind=popular|recent|search&q=&cursor=  returns BrowsePage
//	POST /api/download   DownloadRequest returns JobSnapshot
//	POST /api/cancel                 returns JobSnapshot
//	POST /api/colldb     {"id":N}    returns {"added":int,"path":string}
//	POST /api/protocol   {"enable":bool} returns State
//	POST /api/open       {"id":N}    returns {}   (a second launch sends its link here)
//	POST /api/quit                   returns {}
//	GET  /api/events                 returns text/event-stream
//	       event: job   data: JobSnapshot   (at most 4 per second)
//	                    doneIds holds only the IDs not yet sent on this stream
//	       event: open  data: {"id":N}      (a link arrived, show that collection)
//
// Errors are {"error":"plain sentence"} with a 4xx or 5xx status.
// The page opens at http://127.0.0.1:Port/#/c/<id> for a collection and
// http://127.0.0.1:Port/ for the home view.
package core

import (
	"context"
	"errors"
)

const (
	Name    = "Kiai"
	Version = "1.0.0"
	Port    = 7270
	Scheme  = "osucollector"
)

// Diff is one difficulty of a beatmap set.
type Diff struct {
	ID       int     `json:"id"`
	Version  string  `json:"version"`
	Stars    float64 `json:"stars"`
	Mode     string  `json:"mode"`
	Checksum string  `json:"checksum"`
}

// Set is one beatmap set, the unit Kiai downloads.
type Set struct {
	ID      int     `json:"id"`
	Artist  string  `json:"artist"`
	Title   string  `json:"title"`
	Creator string  `json:"creator"`
	Status  string  `json:"status"`
	BPM     float64 `json:"bpm"`
	Diffs   []Diff  `json:"diffs"`
	Have    bool    `json:"have"`
}

// Collection is one osucollector.com collection with all its sets.
type Collection struct {
	ID           int    `json:"id"`
	Name         string `json:"name"`
	Description  string `json:"description"`
	Uploader     string `json:"uploader"`
	UploaderID   int    `json:"uploaderId"`
	BeatmapCount int    `json:"beatmapCount"`
	Favourites   int    `json:"favourites"`
	Sets         []Set  `json:"sets"`
}

// Card is a collection in a browse list, without its sets.
type Card struct {
	ID           int    `json:"id"`
	Name         string `json:"name"`
	Uploader     string `json:"uploader"`
	UploaderID   int    `json:"uploaderId"`
	BeatmapCount int    `json:"beatmapCount"`
	Favourites   int    `json:"favourites"`
}

type BrowsePage struct {
	Collections []Card `json:"collections"`
	Next        string `json:"next"`
}

// Catalog reads osucollector.com.
type Catalog interface {
	// Collection returns the collection with every set and difficulty.
	Collection(ctx context.Context, id int) (*Collection, error)
	// Browse lists collections. kind is "popular", "recent" or "search".
	Browse(ctx context.Context, kind, query, cursor string) (*BrowsePage, error)
}

// Fetcher downloads one set as an .osz file into dir and returns the file path.
// It streams to disk, tries the mirrors in order, and calls progress with the
// bytes written so far and the expected size, or 0 when the size is unknown.
type Fetcher interface {
	Fetch(ctx context.Context, setID int, noVideo bool, dir string, progress func(got, size int64, mirror string)) (string, error)
}

// Fetch errors that change what the job does next, matched with errors.Is.
var (
	// ErrDisk would hit every other set too, such as a full disk. It stops the job.
	ErrDisk = errors.New("the download folder cannot be written")
	// ErrFinal means another try right away would not help this set.
	ErrFinal = errors.New("not worth another try")
)

type Settings struct {
	SongsDir string `json:"songsDir"`
	Parallel int    `json:"parallel"`
	NoVideo  bool   `json:"noVideo"`
}

type State struct {
	Version     string       `json:"version"`
	Settings    Settings     `json:"settings"`
	SongsDirOK  bool         `json:"songsDirOk"`
	CollDBPath  string       `json:"collDbPath"`
	Protocol    bool         `json:"protocol"`
	ProtocolCan bool         `json:"protocolCan"`
	Job         *JobSnapshot `json:"job"`
}

// DownloadRequest starts a download. An empty SetIDs means every set the
// user does not have yet.
type DownloadRequest struct {
	ID     int   `json:"id"`
	SetIDs []int `json:"setIds"`
}

type ActiveDownload struct {
	SetID  int    `json:"setId"`
	Title  string `json:"title"`
	Got    int64  `json:"got"`
	Size   int64  `json:"size"`
	Mirror string `json:"mirror"`
}

type FailedSet struct {
	SetID  int    `json:"setId"`
	Title  string `json:"title"`
	Reason string `json:"reason"`
}

// JobSnapshot is the whole download state the page needs to draw progress.
type JobSnapshot struct {
	CollectionID int              `json:"collectionId"`
	Name         string           `json:"name"`
	Running      bool             `json:"running"`
	Total        int              `json:"total"`
	Done         int              `json:"done"`
	Skipped      int              `json:"skipped"`
	Failed       []FailedSet      `json:"failed"`
	DoneIDs      []int            `json:"doneIds"`
	Bytes        int64            `json:"bytes"`
	BytesPerSec  int64            `json:"bytesPerSec"`
	Active       []ActiveDownload `json:"active"`
}

// Jobs runs one download job at a time.
type Jobs interface {
	// Start queues the sets into dir. If a job is running it adds to it.
	Start(collectionID int, name string, sets []Set, dir string, parallel int, noVideo bool) JobSnapshot
	Cancel() JobSnapshot
	Snapshot() *JobSnapshot
	// Subscribe returns a channel of snapshots and a function that ends it.
	Subscribe() (<-chan JobSnapshot, func())
}
