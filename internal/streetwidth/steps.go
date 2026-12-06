package streetwidth

import (
	"bufio"
	"cmp"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
)

// ProfileCounts is what became of the samples of a ProfileCached call.
type ProfileCounts struct {
	// Profiled samples are in the grid; Missing ones were left out because
	// a tile of theirs is not in the cache or holds no imagery.
	Profiled, Missing int
}

// SharedTilesKept is how many decoded tiles ProfileCached and a review keep
// (SharedTiles), 64 MB of them. Taken in tileOrder, the 9,496 crops of
// Berkeley, on 6,880 tiles, decode 7,285 tiles with 256 kept, 8,344 with 32,
// and 36,599 in their own order (2026-12-06).
const SharedTilesKept = 256

// ProfileCached writes the transect grid of samples to dir, their crops made
// from the tile cache alone: grid.u8 holds the cells, one sample after
// another in the order of index.csv, which is the samples' order. A sample
// with a tile that is not in the cache, or that the service holds no imagery
// of, is left out and counted. A call that fails leaves no grid: part of one
// would read as a grid of fewer samples.
//
// The crops are made in tileOrder, a batch at a time on every core, so
// that each tile is decoded about once (SharedTiles): samples come shuffled,
// and in their own order neighbors are far apart. Their cells go to a
// scratch file in that order and are copied into the grid in the samples'
// order at the end; a profile's cells are a fixed size, and its index row is
// kept until then.
func ProfileCached(ctx context.Context, dir string, tiles TileFetcher, zoom int, samples []Sample) (ProfileCounts, error) {
	grid, err := CreateGrid(dir)
	if err != nil {
		return ProfileCounts{}, err
	}
	whole := false
	defer func() {
		_ = grid.Close() // for an early return; the close that counts is checked below
		if !whole {
			_ = RemoveGrid(dir) // best effort: the error that counts is the one returned
		}
	}()
	file, err := os.CreateTemp(dir, "cells-*.tmp")
	if err != nil {
		return ProfileCounts{}, err
	}
	defer func() {
		_ = file.Close()           // the cells were read back, or the call failed
		_ = os.Remove(file.Name()) // best effort: a scratch file is no grid
	}()
	made := scratchProfiles{file: file, at: make([]int64, len(samples)), index: make([][]string, len(samples)), missing: make([]error, len(samples))}
	if err := made.make(ctx, SharedTiles(tiles, SharedTilesKept), zoom, samples); err != nil {
		return ProfileCounts{}, err
	}
	n, lastErr, err := made.copyTo(grid)
	if err != nil {
		return n, err
	}
	if err := grid.Close(); err != nil {
		return n, err
	}
	whole = true
	if n.Profiled == 0 && len(samples) > 0 {
		return n, fmt.Errorf("none of %d samples could be profiled: %w", len(samples), lastErr)
	}
	return n, nil
}

// scratchProfiles are the profiles of samples made out of their order:
// per sample, where in file its cells are and its index row, or why it has
// no profile.
type scratchProfiles struct {
	file    *os.File
	at      []int64
	index   [][]string
	missing []error
}

// make makes the profiles of samples in tileOrder, a batch at a time on
// every core, into the scratch file.
func (sp *scratchProfiles) make(ctx context.Context, tiles TileFetcher, zoom int, samples []Sample) error {
	const batch = 256
	order := tileOrder(samples, zoom)
	made := 0
	cells := bufio.NewWriterSize(sp.file, 1<<20)
	buf := make([]byte, 0, profileBytes)
	part := make([]Sample, 0, batch)
	out := make([]madeProfile, batch)
	for start := 0; start < len(order); start += batch {
		ids := order[start:min(start+batch, len(order))]
		part = part[:0]
		for _, i := range ids {
			part = append(part, samples[i])
		}
		profileBatch(ctx, tiles, zoom, part, out)
		if ctx.Err() != nil {
			return fmt.Errorf("after %d samples: %w", start, ctx.Err())
		}
		for k, m := range out[:len(part)] {
			i := ids[k]
			if m.err != nil {
				sp.missing[i] = m.err
				continue
			}
			buf = appendCells(buf[:0], &m.p)
			if _, err := cells.Write(buf); err != nil {
				return err
			}
			sp.at[i], sp.index[i] = int64(made)*profileBytes, indexRecord(samples[i].Crop, m.p)
			made++
		}
	}
	return cells.Flush()
}

// copyTo adds the profiles to grid in the samples' order, and counts them;
// lastErr is why the last sample without one has none.
func (sp *scratchProfiles) copyTo(grid *GridWriter) (n ProfileCounts, lastErr, err error) {
	buf := make([]byte, profileBytes)
	for i, missing := range sp.missing {
		if missing != nil {
			n.Missing++
			lastErr = missing
			continue
		}
		n.Profiled++
		if _, err := sp.file.ReadAt(buf, sp.at[i]); err != nil {
			return n, lastErr, err
		}
		if err := grid.addRecord(buf, sp.index[i]); err != nil {
			return n, lastErr, err
		}
	}
	return n, lastErr, nil
}

// tileOrder is the indices of samples sorted by the first tile of each
// one's crop (CropTiles), along a Hilbert curve through the tiles of zoom,
// and in their own order within a tile: crops made one after another in
// this order draw on the same few tiles, however wide the city.
func tileOrder(samples []Sample, zoom int) []int {
	type first struct {
		d int64
		i int
	}
	keys := make([]first, len(samples))
	for i, s := range samples {
		x0, y0, _, _ := CropTiles(s, zoom)
		keys[i] = first{hilbert(zoom, x0, y0), i}
	}
	slices.SortFunc(keys, func(a, b first) int { return cmp.Or(cmp.Compare(a.d, b.d), cmp.Compare(a.i, b.i)) })
	order := make([]int, len(keys))
	for k, key := range keys {
		order[k] = key.i
	}
	return order
}

// hilbert is how far along the Hilbert curve through the 2^zoom by 2^zoom
// tiles of zoom the tile at column x, row y lies. A tile off the grid, as
// a crop at its edge can ask for, is taken at the nearest edge.
func hilbert(zoom, x, y int) int64 {
	n := int64(1) << zoom
	ux, uy := min(max(int64(x), 0), n-1), min(max(int64(y), 0), n-1)
	var d int64
	for s := n / 2; s > 0; s /= 2 {
		var rx, ry int64
		if ux&s != 0 {
			rx = 1
		}
		if uy&s != 0 {
			ry = 1
		}
		d += s * s * ((3 * rx) ^ ry)
		// Turn the quadrant so the curve runs on through it.
		if ry == 0 {
			if rx == 1 {
				ux, uy = s-1-ux&(s-1), s-1-uy&(s-1)
			}
			ux, uy = uy, ux
		}
	}
	return d
}

// madeProfile is one sample's profile, or why it has none.
type madeProfile struct {
	p   Profile
	err error
}

// profileBatch makes the profile of each of part into out, a worker a core.
func profileBatch(ctx context.Context, tiles TileFetcher, zoom int, part []Sample, out []madeProfile) {
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(runtime.NumCPU(), len(part)) {
		wg.Go(func() {
			for i := int(next.Add(1)) - 1; i < len(part); i = int(next.Add(1)) - 1 {
				p, err := MakeProfile(ctx, tiles, zoom, part[i])
				out[i] = madeProfile{p: p, err: err}
			}
		})
	}
	wg.Wait()
}

// WriteReadings reads every profile of the grid in dir with forest and
// writes one row per crop to w, in the grid's order: the curbs in ruler
// meters, the width, and the reader's confidence in each curb. A crop it
// cannot read (its line misses the crop's middle) has an empty row. A batch
// of profiles at a time is read on every core. It returns how many crops
// were read of how many.
func WriteReadings(w io.Writer, dir string, forest Forest) (read, total int, err error) {
	cw := csv.NewWriter(w)
	if err := cw.Write(ReadingHeader); err != nil {
		return 0, 0, err
	}
	var crops []string
	var profiles []Profile
	flush := func() error {
		readings, oks := readBatch(forest, profiles)
		for i, crop := range crops {
			total++
			if oks[i] {
				read++
			}
			if err := cw.Write(ReadingRecord(crop, readings[i], oks[i])); err != nil {
				return err
			}
		}
		crops, profiles = crops[:0], profiles[:0]
		return nil
	}
	if err := ReadGrid(dir, func(crop string, p *Profile) error {
		crops, profiles = append(crops, crop), append(profiles, *p)
		if len(crops) == readBatchSize {
			return flush()
		}
		return nil
	}); err != nil {
		return read, total, err
	}
	if err := flush(); err != nil {
		return read, total, err
	}
	cw.Flush()
	return read, total, cw.Error()
}

// readBatchSize is how many profiles WriteReadings takes from a grid at a
// time.
const readBatchSize = 512

// readBatch reads profiles with forest, a worker a core.
func readBatch(forest Forest, profiles []Profile) ([]Reading, []bool) {
	readings, oks := make([]Reading, len(profiles)), make([]bool, len(profiles))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(runtime.NumCPU(), max(len(profiles), 1)) {
		wg.Go(func() {
			for i := int(next.Add(1)) - 1; i < len(profiles); i = int(next.Add(1)) - 1 {
				readings[i], oks[i] = Read(forest, profiles[i])
			}
		})
	}
	wg.Wait()
	return readings, oks
}
