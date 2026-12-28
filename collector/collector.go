// Package collector reads collections from the osucollector.com API.
package collector

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"kiai/core"
)

const (
	siteURL   = "https://osucollector.com"
	userAgent = "Mozilla/5.0 (compatible; " + core.Name + "/" + core.Version + ")"
	pageSize  = "24"
)

var errNotFound = errors.New("not found")

type Client struct {
	base string
	http *http.Client
}

var _ core.Catalog = (*Client)(nil)

func New() *Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = 30 * time.Second
	t.IdleConnTimeout = 30 * time.Second
	return &Client{base: siteURL, http: &http.Client{Transport: t, Timeout: 90 * time.Second}}
}

type apiUser struct {
	ID       int    `json:"id"`
	Username string `json:"username"`
}

type apiCollection struct {
	ID           int     `json:"id"`
	Name         string  `json:"name"`
	Description  string  `json:"description"`
	Uploader     apiUser `json:"uploader"`
	BeatmapCount int     `json:"beatmapCount"`
	Favourites   int     `json:"favourites"`
	Beatmapsets  []struct {
		ID       int `json:"id"`
		Beatmaps []struct {
			ID       int    `json:"id"`
			Checksum string `json:"checksum"`
		} `json:"beatmaps"`
	} `json:"beatmapsets"`
}

type apiBeatmap struct {
	ID       int     `json:"id"`
	SetID    int     `json:"beatmapset_id"`
	Checksum string  `json:"checksum"`
	Version  string  `json:"version"`
	Mode     string  `json:"mode"`
	Stars    float64 `json:"difficulty_rating"`
	BPM      float64 `json:"bpm"`
	Status   string  `json:"status"`
}

type apiSet struct {
	ID      int     `json:"id"`
	Artist  string  `json:"artist"`
	Title   string  `json:"title"`
	Creator string  `json:"creator"`
	BPM     float64 `json:"bpm"`
	Status  string  `json:"status"`
}

func (c *Client) Collection(ctx context.Context, id int) (*core.Collection, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	type result struct {
		sets map[int]*core.Set
		err  error
	}
	details := make(chan result, 1)
	go func() {
		sets, err := c.details(ctx, id)
		details <- result{sets, err}
	}()

	var raw apiCollection
	err := c.get(ctx, fmt.Sprintf("/api/collections/%d", id), func(r io.Reader) error {
		return json.NewDecoder(r).Decode(&raw)
	})
	if errors.Is(err, errNotFound) {
		return nil, fmt.Errorf("Collection %d does not exist on osucollector.com.", id)
	}
	if err != nil {
		return nil, err
	}
	d := <-details
	if d.err != nil && !errors.Is(d.err, errNotFound) {
		return nil, d.err
	}

	out := &core.Collection{
		ID:           raw.ID,
		Name:         raw.Name,
		Description:  raw.Description,
		Uploader:     raw.Uploader.Username,
		UploaderID:   raw.Uploader.ID,
		BeatmapCount: raw.BeatmapCount,
		Favourites:   raw.Favourites,
		Sets:         make([]core.Set, 0, len(raw.Beatmapsets)),
	}
	for _, listed := range raw.Beatmapsets {
		if listed.ID <= 0 {
			continue
		}
		set := core.Set{ID: listed.ID}
		if s := d.sets[listed.ID]; s != nil {
			set = *s
		}
		for _, b := range listed.Beatmaps {
			known := slices.ContainsFunc(set.Diffs, func(x core.Diff) bool {
				return x.ID == b.ID || x.Checksum == b.Checksum
			})
			if !known {
				set.Diffs = append(set.Diffs, core.Diff{ID: b.ID, Checksum: b.Checksum})
			}
		}
		if set.Diffs == nil {
			set.Diffs = []core.Diff{}
		}
		slices.SortStableFunc(set.Diffs, func(a, b core.Diff) int { return cmp.Compare(a.Stars, b.Stars) })
		out.Sets = append(out.Sets, set)
	}
	return out, nil
}

// details loads artist, title and difficulty data for every set in one request.
func (c *Client) details(ctx context.Context, id int) (map[int]*core.Set, error) {
	sets := map[int]*core.Set{}
	at := func(id int) *core.Set {
		s := sets[id]
		if s == nil {
			s = &core.Set{ID: id}
			sets[id] = s
		}
		return s
	}
	err := c.get(ctx, fmt.Sprintf("/api/collections/%d/beatmapsv3", id), func(r io.Reader) error {
		return eachField(json.NewDecoder(r), func(dec *json.Decoder, key string) error {
			switch key {
			case "beatmaps":
				return eachItem(dec, func(b apiBeatmap) {
					s := at(b.SetID)
					s.Diffs = append(s.Diffs, core.Diff{ID: b.ID, Version: b.Version, Stars: b.Stars, Mode: b.Mode, Checksum: b.Checksum})
					s.Status = cmp.Or(s.Status, b.Status)
					s.BPM = cmp.Or(s.BPM, b.BPM)
				})
			case "beatmapsets":
				return eachItem(dec, func(a apiSet) {
					s := at(a.ID)
					s.Artist, s.Title, s.Creator = a.Artist, a.Title, a.Creator
					s.Status = cmp.Or(a.Status, s.Status)
					s.BPM = cmp.Or(a.BPM, s.BPM)
				})
			}
			var skip json.RawMessage
			return dec.Decode(&skip)
		})
	})
	return sets, err
}

func (c *Client) Browse(ctx context.Context, kind, query, cursor string) (*core.BrowsePage, error) {
	q := url.Values{"perPage": {pageSize}}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	var path string
	switch kind {
	case "popular":
		path = "popularv2"
		q.Set("range", "alltime")
	case "recent":
		path = "recent"
	case "search":
		path = "search"
		q.Set("search", query)
	default:
		return nil, fmt.Errorf("There is no list called %q.", kind)
	}

	var raw struct {
		Next        json.RawMessage `json:"nextPageCursor"`
		HasMore     bool            `json:"hasMore"`
		Collections []struct {
			ID           int     `json:"id"`
			Name         string  `json:"name"`
			Uploader     apiUser `json:"uploader"`
			BeatmapCount int     `json:"beatmapCount"`
			Favourites   int     `json:"favourites"`
		} `json:"collections"`
	}
	err := c.get(ctx, "/api/collections/"+path+"?"+q.Encode(), func(r io.Reader) error {
		return json.NewDecoder(r).Decode(&raw)
	})
	if err != nil {
		return nil, err
	}
	page := &core.BrowsePage{Collections: make([]core.Card, 0, len(raw.Collections))}
	for _, x := range raw.Collections {
		page.Collections = append(page.Collections, core.Card{
			ID: x.ID, Name: x.Name, Uploader: x.Uploader.Username, UploaderID: x.Uploader.ID,
			BeatmapCount: x.BeatmapCount, Favourites: x.Favourites,
		})
	}
	if next := strings.Trim(string(raw.Next), `"`); raw.HasMore && next != "null" {
		page.Next = next
	}
	return page, nil
}

func (c *Client) get(ctx context.Context, path string, read func(io.Reader) error) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("Could not reach osucollector.com. Check your internet connection. Details: %w", err)
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound:
		return errNotFound
	case res.StatusCode == http.StatusTooManyRequests:
		return errors.New("osucollector.com got too many requests. Wait a minute, then try again.")
	case res.StatusCode != http.StatusOK:
		return fmt.Errorf("osucollector.com sent error %d. Try again later.", res.StatusCode)
	}
	if err := read(res.Body); err != nil {
		return fmt.Errorf("Could not read the data from osucollector.com. Try again. Details: %w", err)
	}
	return nil
}

func eachField(dec *json.Decoder, value func(dec *json.Decoder, key string) error) error {
	if err := expect(dec, '{'); err != nil {
		return err
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return err
		}
		if err := value(dec, key.(string)); err != nil {
			return err
		}
	}
	return expect(dec, '}')
}

func eachItem[T any](dec *json.Decoder, item func(T)) error {
	if err := expect(dec, '['); err != nil {
		return err
	}
	for dec.More() {
		var v T
		if err := dec.Decode(&v); err != nil {
			return err
		}
		item(v)
	}
	return expect(dec, ']')
}

func expect(dec *json.Decoder, want json.Delim) error {
	t, err := dec.Token()
	if err != nil {
		return err
	}
	if t != want {
		return fmt.Errorf("expected %v, got %v", want, t)
	}
	return nil
}
