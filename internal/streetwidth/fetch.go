package streetwidth

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"image"
	"maps"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/jcrussell/solvent-streets/internal/par"
)

// The largest export NAIP's service draws is 15,000 by 4,100 pixels
// (maxImageWidth and maxImageHeight of its ImageServer, 2026-11-28): 58 by
// 16 tiles.
const (
	MaxExportTilesWide = 15000 / tileSize
	MaxExportTilesHigh = 4100 / tileSize
)

// MaxFetchers bounds how many exports are asked for at once. NAIP's service
// publishes no rate limit but draws every export on demand; four in flight
// is what the maintainer allowed (2026-11-28).
const MaxFetchers = 4

// A Tile is one tile of the zoom a source is fetched at.
type Tile struct{ X, Y int }

// An Export is one request to an export service: NX by NY tiles whose
// north-west tile is X, Y.
type Export struct{ X, Y, NX, NY int }

// CropTiles is the range of tiles, columns x0 to x1 and rows y0 to y1, that
// Render draws s's crop from at zoom.
func CropTiles(s Sample, zoom int) (x0, y0, x1, y1 int) {
	f := newFrame(s, zoom)
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, c := range [][2]float64{{0, 0}, {CropPixels, 0}, {0, CropPixels}, {CropPixels, CropPixels}} {
		x, y := f.merc(c[0], c[1])
		minX, maxX = min(minX, x), max(maxX, x)
		minY, maxY = min(minY, y), max(maxY, y)
	}
	return int(math.Floor((minX - 1) / tileSize)), int(math.Floor((minY - 1) / tileSize)),
		int(math.Floor((maxX + 1) / tileSize)), int(math.Floor((maxY + 1) / tileSize))
}

// NeededTiles is every tile the crops of samples draw on at zoom, once each,
// by row and then column.
func NeededTiles(samples []Sample, zoom int) []Tile {
	seen := map[Tile]bool{}
	for _, s := range samples {
		x0, y0, x1, y1 := CropTiles(s, zoom)
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				seen[Tile{x, y}] = true
			}
		}
	}
	return sortedTiles(seen)
}

func sortedTiles(set map[Tile]bool) []Tile {
	return slices.SortedFunc(maps.Keys(set), func(a, b Tile) int { return cmp.Or(cmp.Compare(a.Y, b.Y), cmp.Compare(a.X, b.X)) })
}

// Missing is the tiles of tiles that are neither kept under cacheDir nor
// marked as having no imagery there.
func Missing(tiles []Tile, cacheDir string, zoom int) []Tile {
	var out []Tile
	for _, t := range tiles {
		path := tilePath(cacheDir, zoom, t.X, t.Y)
		if _, err := os.Stat(path); err == nil {
			continue
		}
		if blackMarked(path) {
			continue
		}
		out = append(out, t)
	}
	return out
}

// mod is a modulo n, never negative.
func mod(a, n int) int { return ((a % n) + n) % n }

// PlanRects covers tiles with few exports of at most maxW by maxH tiles: the
// box around a group of them is asked for whole when at least fill of its
// tiles are wanted, and is split across its longer side at the median tile
// when not, or when it is too big. Fewer exports cost the service less to
// answer than many small ones (about 0.5 s each), and each tile drawn costs
// it about 0.03 s more, so fill trades one against the other.
func PlanRects(tiles []Tile, fill float64, maxW, maxH int) []Export {
	if len(tiles) == 0 {
		return nil
	}
	maxW, maxH = max(1, min(maxW, MaxExportTilesWide)), max(1, min(maxH, MaxExportTilesHigh))
	var out []Export
	todo := [][]Tile{slices.Clone(tiles)}
	for len(todo) > 0 {
		group := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		x0, y0, x1, y1 := group[0].X, group[0].Y, group[0].X, group[0].Y
		for _, t := range group {
			x0, y0, x1, y1 = min(x0, t.X), min(y0, t.Y), max(x1, t.X), max(y1, t.Y)
		}
		w, h := x1-x0+1, y1-y0+1
		if w <= maxW && h <= maxH && (float64(len(group)) >= fill*float64(w*h) || len(group) == 1) {
			out = append(out, Export{x0, y0, w, h})
			continue
		}
		// Split across the side that most exceeds its bound.
		byX := float64(w)/float64(maxW) >= float64(h)/float64(maxH)
		key := func(t Tile) int {
			if byX {
				return t.X
			}
			return t.Y
		}
		slices.SortFunc(group, func(a, b Tile) int { return cmp.Compare(key(a), key(b)) })
		cut := len(group) / 2
		// Keep tiles of one column (or row) together, so both halves shrink.
		for cut > 0 && key(group[cut-1]) == key(group[cut]) {
			cut--
		}
		if cut == 0 {
			for cut = len(group) / 2; cut < len(group) && key(group[cut-1]) == key(group[cut]); cut++ {
			}
		}
		todo = append(todo, group[:cut:cut], group[cut:])
	}
	slices.SortFunc(out, func(a, b Export) int { return cmp.Or(cmp.Compare(a.Y, b.Y), cmp.Compare(a.X, b.X)) })
	return out
}

// FetchStats is what a FetchExports run did.
type FetchStats struct {
	Exports, Failed, Tiles, Black int
	Bytes                         int64
}

// ErrTooManyFailed stops a fetch whose exports fail past its budget.
var ErrTooManyFailed = errors.New("too many exports failed")

// FetchExports asks src's export service for each of exports with up to
// fetchers requests in flight (at most MaxFetchers) and keeps their tiles
// under cacheDir as HTTPTiles does, with a marker for each black one. An
// export that fails, after the client's own retries, is counted and left
// out, up to failBudget of them; past that the run stops with
// ErrTooManyFailed. done, when not nil, is called after each export.
func FetchExports(ctx context.Context, client *http.Client, src Source, cacheDir string, zoom int,
	exports []Export, fetchers, failBudget int, done func(FetchStats)) (FetchStats, error) {
	if src.ExportURL == "" {
		return FetchStats{}, fmt.Errorf("fetch: %s is not an export service", src.Name)
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	t := &fetchTally{budget: failBudget, cancel: cancel, done: done}
	par.For(ctx, len(exports), min(max(fetchers, 1), MaxFetchers), func(i int) {
		n, kept, black, err := fetchExport(ctx, client, src, cacheDir, zoom, exports[i])
		t.add(ctx, n, kept, black, err)
	})
	if err := context.Cause(ctx); err != nil && !errors.Is(err, context.Canceled) {
		return t.stats, err
	}
	return t.stats, ctx.Err()
}

// fetchExport asks for export e and keeps its tiles, returning the bytes it
// came as and how many tiles it kept and marked black.
//
// An export is asked for up to exportTries times: a service may answer one
// request with an error page, or not at all, and the next with the image,
// which the transport's own retries of a failed response do not cover.
func fetchExport(ctx context.Context, client *http.Client, src Source, cacheDir string, zoom int, e Export) (int64, int, int, error) {
	var b []byte
	var img image.Image
	err := tryAgain(ctx, func() (err error) {
		b, img, err = getImage(ctx, client, exportRectAddress(src, zoom, e), maxBlockBytes)
		return err
	})
	if err != nil {
		return 0, 0, 0, err
	}
	kept, black, err := keepRect(cacheDir, zoom, e, img)
	return int64(len(b)), kept, black, err
}

// tryAgain calls ask until it succeeds, exportTries times at most, and
// returns its last error.
func tryAgain(ctx context.Context, ask func() error) error {
	var err error
	for try := range exportTries {
		if err = ask(); err == nil || ctx.Err() != nil {
			break
		}
		if try < exportTries-1 {
			select {
			case <-ctx.Done():
			case <-time.After(time.Duration(try+1) * exportRetryWait):
			}
		}
	}
	return err
}

// exportTries is how often one export, or a catalog, is asked for before it
// counts as failed, and exportRetryWait the wait before the second try, which grows
// by as much again before each later one. A test shortens the wait.
const exportTries = 4

var exportRetryWait = 5 * time.Second

// fetchTally counts what a FetchExports run's exports came to, for its
// fetchers at once, and stops the run past its budget of failures.
type fetchTally struct {
	mu     sync.Mutex
	stats  FetchStats
	budget int
	cancel context.CancelCauseFunc
	done   func(FetchStats)
}

func (t *fetchTally) add(ctx context.Context, n int64, kept, black int, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.stats.Exports++
	switch {
	case err == nil:
		t.stats.Tiles += kept
		t.stats.Black += black
		t.stats.Bytes += n
	case ctx.Err() == nil:
		t.stats.Failed++
		if t.stats.Failed > t.budget {
			t.cancel(fmt.Errorf("%w: %d of %d, the last: %w", ErrTooManyFailed, t.stats.Failed, t.stats.Exports, err))
		}
	}
	if t.done != nil {
		t.done(t.stats)
	}
}

// exportRectAddress is the URL of export e at zoom z.
func exportRectAddress(src Source, z int, e Export) string {
	return exportAddress(src, z, e.X, e.Y, e.NX, e.NY)
}

// keepRect cuts img, the tiles of export e, into its tiles and keeps each
// under cacheDir, with a marker in place of each black one. It returns how
// many tiles it kept and how many it marked.
func keepRect(cacheDir string, z int, e Export, img image.Image) (kept, black int, err error) {
	marks := map[[3]int]bool{}
	if err := keepBlock(cacheDir, z, e.X, e.Y, e.NX, e.NY, img, marks); err != nil {
		return 0, 0, err
	}
	for k := range marks {
		if err := markBlack(tilePath(cacheDir, k[0], k[1], k[2])); err != nil {
			return 0, 0, err
		}
	}
	return e.NX*e.NY - len(marks), len(marks), nil
}

// blackSuffix names the marker a tile with no imagery leaves in the cache in
// place of the tile, so that a later run does not ask for it again.
const blackSuffix = ".black"

func markBlack(tile string) error {
	if err := os.MkdirAll(filepath.Dir(tile), 0o750); err != nil {
		return err
	}
	return os.WriteFile(tile+blackSuffix, nil, 0o600)
}

func blackMarked(tile string) bool {
	_, err := os.Stat(tile + blackSuffix)
	return err == nil
}
