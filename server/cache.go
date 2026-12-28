package server

import (
	"context"
	"sync"
	"time"

	"kiai/core"
)

const (
	cacheSize = 4
	cacheFor  = 10 * time.Minute
)

type cached struct {
	collection *core.Collection
	at         time.Time
}

// collectionCache keeps the newest collections, oldest first. Cached
// collections are shared between requests and must not be modified.
type collectionCache struct {
	mu      sync.Mutex
	entries []cached
}

func (c *collectionCache) get(id int) *core.Collection {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range c.entries {
		if e.collection.ID == id && time.Since(e.at) < cacheFor {
			return e.collection
		}
	}
	return nil
}

func (c *collectionCache) put(col *core.Collection) {
	c.mu.Lock()
	defer c.mu.Unlock()
	kept := make([]cached, 0, cacheSize)
	for _, e := range c.entries {
		if e.collection.ID != col.ID && time.Since(e.at) < cacheFor {
			kept = append(kept, e)
		}
	}
	if len(kept) == cacheSize {
		kept = append(kept[:0], kept[1:]...)
	}
	c.entries = append(kept, cached{col, time.Now()})
}

// pickMore adds the wanted sets that picked lacks from every kept collection.
func (c *collectionCache) pickMore(picked []core.Set, ids []int) []core.Set {
	missing := make(map[int]bool, len(ids))
	for _, id := range ids {
		missing[id] = true
	}
	for _, set := range picked {
		delete(missing, set.ID)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range c.entries {
		for _, set := range e.collection.Sets {
			if missing[set.ID] {
				delete(missing, set.ID)
				picked = append(picked, set)
			}
		}
	}
	return picked
}

func (s *Server) collection(ctx context.Context, id int) (*core.Collection, error) {
	if col := s.cache.get(id); col != nil {
		return col, nil
	}
	col, err := s.d.Catalog.Collection(ctx, id)
	if err != nil {
		return nil, err
	}
	s.cache.put(col)
	return col, nil
}

func markHave(sets []core.Set, owned map[int]struct{}) []core.Set {
	marked := make([]core.Set, len(sets))
	for i, set := range sets {
		_, set.Have = owned[set.ID]
		marked[i] = set
	}
	return marked
}
