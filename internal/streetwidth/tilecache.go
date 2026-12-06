package streetwidth

import (
	"container/list"
	"context"
	"image"
	"image/draw"
	"sync"
)

// SharedTiles wraps fetch so that the tiles it returned last, up to
// capacity of them, are kept decoded and handed out again instead of being
// fetched and decoded anew: neighboring crops draw on the same tiles. A tile
// is kept as RGBA, the pixels tileMosaic draws it into, so that it is
// converted once too; the pixels are the same as fetch's. It is safe for
// concurrent use, and a tile asked for while it is being fetched is fetched
// once, its callers all waiting on that one fetch. An error is not kept:
// the next call asks fetch again. Callers must not change the images it
// returns, which are shared.
func SharedTiles(fetch TileFetcher, capacity int) TileFetcher {
	c := &tileCache{fetch: fetch, capacity: max(capacity, 1), entries: map[tileKey]*tileEntry{}, recent: list.New()}
	return c.get
}

type tileKey struct{ z, x, y int }

// A tileEntry is a tile kept, or being fetched: ready is closed once img
// and err are set.
type tileEntry struct {
	key   tileKey
	ready chan struct{}
	img   image.Image
	err   error
	place *list.Element
}

type tileCache struct {
	fetch    TileFetcher
	capacity int

	mu      sync.Mutex
	entries map[tileKey]*tileEntry
	// recent holds the entries, the most recently asked for first.
	recent *list.List
}

func (c *tileCache) get(ctx context.Context, z, x, y int) (image.Image, error) {
	k := tileKey{z, x, y}
	c.mu.Lock()
	if e, ok := c.entries[k]; ok {
		c.recent.MoveToFront(e.place)
		c.mu.Unlock()
		select {
		case <-e.ready:
			return e.img, e.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	e := &tileEntry{key: k, ready: make(chan struct{})}
	e.place = c.recent.PushFront(e)
	c.entries[k] = e
	for c.recent.Len() > c.capacity {
		oldest, _ := c.recent.Back().Value.(*tileEntry) // recent holds entries alone
		c.forget(oldest)
	}
	c.mu.Unlock()

	e.img, e.err = c.fetch(ctx, z, x, y)
	if e.err == nil {
		e.img = asRGBA(e.img)
	}
	if e.err != nil {
		c.mu.Lock()
		if c.entries[k] == e {
			c.forget(e)
		}
		c.mu.Unlock()
	}
	close(e.ready)
	return e.img, e.err
}

// forget drops e from the cache; callers waiting on it still get it. c.mu
// must be held.
func (c *tileCache) forget(e *tileEntry) {
	c.recent.Remove(e.place)
	delete(c.entries, e.key)
}

// asRGBA is img as RGBA pixels, as tileMosaic draws it.
func asRGBA(img image.Image) image.Image {
	if _, ok := img.(*image.RGBA); ok {
		return img
	}
	out := image.NewRGBA(img.Bounds())
	draw.Draw(out, out.Bounds(), img, img.Bounds().Min, draw.Src)
	return out
}
