package collector

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

var fixtures = map[string]string{
	"/api/collections/7": `{"id":7,"name":"farm","description":null,"uploader":{"id":3,"username":"Mita","rank":1},"beatmapCount":3,"favourites":2,
		"beatmapsets":[{"id":20,"beatmaps":[{"id":201,"checksum":"a"},{"id":202,"checksum":"b"}]},{"id":10,"beatmaps":[{"id":101,"checksum":"c"}]}]}`,
	"/api/collections/7/beatmapsv3": `{"extra":{"x":[1]},"beatmaps":[
		{"id":201,"beatmapset_id":20,"checksum":"a","version":"Extra","mode":"osu","difficulty_rating":6.4,"bpm":119.15,"status":"ranked"},
		{"id":202,"beatmapset_id":20,"checksum":"b","version":"Easy","mode":"osu","difficulty_rating":1.5,"bpm":119.15,"status":"ranked"}],
		"beatmapsets":[{"id":20,"creator":"Mita","artist":"Asuka","title":"Mine","bpm":160,"status":null}]}`,
	"/api/collections/recent": `{"nextPageCursor":24882,"hasMore":true,"collections":[{"id":9,"name":"n","uploader":{"username":"u","id":4},"beatmapCount":5,"favourites":6}]}`,
	"/api/collections/search": `{"nextPageCursor":null,"hasMore":false,"collections":[]}`,
}

func testClient(t *testing.T) *Client {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := fixtures[r.URL.Path]
		if !ok {
			http.Error(w, "No collection found", http.StatusNotFound)
			return
		}
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c := New()
	c.base = srv.URL
	return c
}

func TestCollection(t *testing.T) {
	c := testClient(t)
	got, err := c.Collection(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "farm" || got.Uploader != "Mita" || got.Description != "" || len(got.Sets) != 2 {
		t.Fatalf("unexpected collection: %+v", got)
	}
	s := got.Sets[0]
	if s.ID != 20 || s.Title != "Mine" || s.BPM != 160 || s.Status != "ranked" || len(s.Diffs) != 2 || s.Diffs[0].Version != "Easy" {
		t.Errorf("unexpected set: %+v", s)
	}
	s = got.Sets[1]
	if s.ID != 10 || s.Title != "" || len(s.Diffs) != 1 || s.Diffs[0].Checksum != "c" {
		t.Errorf("set without metadata was not kept: %+v", s)
	}
}

func TestCollectionNotFound(t *testing.T) {
	_, err := testClient(t).Collection(context.Background(), 1)
	if err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("got %v", err)
	}
}

func TestBrowse(t *testing.T) {
	c := testClient(t)
	p, err := c.Browse(context.Background(), "recent", "", "")
	if err != nil || p.Next != "24882" || len(p.Collections) != 1 || p.Collections[0].Uploader != "u" {
		t.Errorf("recent: %+v %v", p, err)
	}
	p, err = c.Browse(context.Background(), "search", "x", "")
	if err != nil || p.Next != "" || p.Collections == nil {
		t.Errorf("search: %+v %v", p, err)
	}
	if _, err = c.Browse(context.Background(), "other", "", ""); err == nil {
		t.Error("unknown kind was accepted")
	}
}

// TestLive runs only with KIAI_LIVE set to a collection id.
func TestLive(t *testing.T) {
	id, _ := strconv.Atoi(os.Getenv("KIAI_LIVE"))
	if id == 0 {
		t.Skip("KIAI_LIVE is not set")
	}
	c := New()
	start := time.Now()
	got, err := c.Collection(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	took := time.Since(start)
	untitled, diffs := 0, 0
	for _, s := range got.Sets {
		diffs += len(s.Diffs)
		if s.Title == "" {
			untitled++
		}
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	t.Logf("%q: %d sets, %d diffs of %d, %d untitled, %v, sys %d MB", got.Name, len(got.Sets), diffs, got.BeatmapCount, untitled, took, m.Sys>>20)
	for _, kind := range []string{"popular", "recent", "search"} {
		a, err := c.Browse(context.Background(), kind, "jump farm", "")
		if err != nil {
			t.Fatal(err)
		}
		b, err := c.Browse(context.Background(), kind, "jump farm", a.Next)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %d cards, next %q, page 2 repeats page 1: %v", kind, len(a.Collections), a.Next, len(b.Collections) > 0 && a.Collections[0].ID == b.Collections[0].ID)
	}
}
