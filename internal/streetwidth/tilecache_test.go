package streetwidth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

// texturedTiles serves tiles of a street grid's imagery that differ pixel to
// pixel and tile to tile, as JPEG decodes them: pavement-gray bands every
// 40 pixels east-west, with noise drawn from the tile's own seed. A tile
// whose column and row are both multiples of 4 holds no imagery. It counts
// the tiles it is asked for, and decodes each anew as CachedTiles does.
func texturedTiles(asked *atomic.Int64) TileFetcher {
	var mu sync.Mutex
	encoded := map[[2]int][]byte{}
	return func(_ context.Context, z, x, y int) (image.Image, error) {
		asked.Add(1)
		if x%4 == 0 && y%4 == 0 {
			return nil, fmt.Errorf("tile %d/%d/%d: %w", z, y, x, ErrNoImagery)
		}
		mu.Lock()
		b, ok := encoded[[2]int{x, y}]
		mu.Unlock()
		if !ok {
			var err error
			if b, err = texturedTile(x, y); err != nil {
				return nil, err
			}
			mu.Lock()
			encoded[[2]int{x, y}] = b
			mu.Unlock()
		}
		return decodeTile(b)
	}
}

// texturedTile is the JPEG of texturedTiles' tile at column x, row y.
func texturedTile(x, y int) ([]byte, error) {
	rng := rand.New(rand.NewPCG(uint64(x), uint64(y)))
	img := image.NewRGBA(image.Rect(0, 0, tileSize, tileSize))
	for py := range tileSize {
		for px := range tileSize {
			c := color.RGBA{R: 150, G: 60, B: 70, A: 255} // vegetation, in false color
			if (x*tileSize+px)%40 < 18 {
				c = color.RGBA{R: 110, G: 110, B: 115, A: 255} // pavement
			}
			n := uint8(rng.IntN(30))
			img.SetRGBA(px, py, color.RGBA{R: c.R + n, G: c.G + n/2, B: c.B + n/3, A: 255})
		}
	}
	var b bytes.Buffer
	err := jpeg.Encode(&b, img, &jpeg.Options{Quality: blockTileQuality})
	return b.Bytes(), err
}

// texturedSamples are n points of streets running north, scattered over a
// few hundred meters of Boston in no order.
func texturedSamples(n int) []Sample {
	rng := rand.New(rand.NewPCG(1, 2))
	samples := make([]Sample, n)
	for i := range samples {
		lon, lat := -71.06+rng.Float64()*0.004, 42.36+rng.Float64()*0.003
		samples[i] = Sample{
			Crop: fmt.Sprintf("c%03d", i), Lon: lon, Lat: lat,
			Line: [][2]float64{{lon, lat - 0.001}, {lon, lat + 0.001}},
		}
	}
	return samples
}

// TestProfileCached_SameBytesAsInTheSamplesOrder: the grid and the
// readings of crops made in tileOrder from shared tiles are byte for byte
// those of each crop made in the samples' own order from tiles fetched for
// it alone, and samples missing a tile are left out of both.
func TestProfileCached_SameBytesAsInTheSamplesOrder(t *testing.T) {
	const zoom = 19
	samples := texturedSamples(30)
	var asked atomic.Int64
	tiles := texturedTiles(&asked)

	want := filepath.Join(t.TempDir(), "want")
	g, err := CreateGrid(want)
	if err != nil {
		t.Fatal(err)
	}
	wantMissing := 0
	for _, s := range samples {
		p, err := MakeProfile(t.Context(), tiles, zoom, s)
		if errors.Is(err, ErrNoImagery) {
			wantMissing++
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := g.Add(s.Crop, p); err != nil {
			t.Fatal(err)
		}
	}
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	if wantMissing == 0 || wantMissing == len(samples) {
		t.Fatalf("%d of %d samples miss a tile: the test wants some and not all", wantMissing, len(samples))
	}
	unshared := asked.Swap(0)

	got := filepath.Join(t.TempDir(), "got")
	n, err := ProfileCached(t.Context(), got, tiles, zoom, samples)
	if err != nil {
		t.Fatal(err)
	}
	if n.Missing != wantMissing || n.Profiled != len(samples)-wantMissing {
		t.Errorf("counts %+v, want %d missing of %d", n, wantMissing, len(samples))
	}
	if shared := asked.Load(); shared*2 > unshared {
		t.Errorf("%d tiles fetched, of %d unshared: want under half", shared, unshared)
	}
	for _, name := range []string{gridCellsFile, gridIndexFile} {
		a, b := readTestFile(t, filepath.Join(want, name)), readTestFile(t, filepath.Join(got, name))
		if !bytes.Equal(a, b) {
			t.Errorf("%s differs", name)
		}
	}
	entries, err := os.ReadDir(got)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Errorf("grid directory holds %d files, want the grid's 2: %v", len(entries), entries)
	}

	model, err := LoadModel("")
	if err != nil {
		t.Fatal(err)
	}
	var readings [2]bytes.Buffer
	for i, dir := range []string{want, got} {
		read, _, err := WriteReadings(&readings[i], dir, model.Forest)
		if err != nil {
			t.Fatal(err)
		}
		if read == 0 {
			t.Fatal("no crop read: the readings compare nothing")
		}
	}
	if !bytes.Equal(readings[0].Bytes(), readings[1].Bytes()) {
		t.Error("readings differ")
	}
}

// TestProfileCached_AFailedCallLeavesNothing: a cancelled call leaves
// neither a grid nor its scratch file.
func TestProfileCached_AFailedCallLeavesNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var asked atomic.Int64
	dir := t.TempDir()
	if _, err := ProfileCached(ctx, dir, texturedTiles(&asked), 19, texturedSamples(10)); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want cancelled", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("left %v", entries)
	}
}

func readTestFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// keyTiles serves 1-by-1 tiles whose pixel encodes the tile's column, and
// counts its fetches by column.
type keyTiles struct {
	mu      sync.Mutex
	fetches map[int]int
	// failFirst makes each column's first fetch an error.
	failFirst bool
}

func (k *keyTiles) fetch(_ context.Context, _, x, _ int) (image.Image, error) {
	k.mu.Lock()
	k.fetches[x]++
	first := k.fetches[x] == 1
	k.mu.Unlock()
	if k.failFirst && first {
		return nil, errors.New("the first time fails")
	}
	img := image.NewGray(image.Rect(0, 0, 1, 1))
	img.Pix[0] = uint8(x)
	return img, nil
}

// TestSharedTiles_FetchesATileOnceAtATime: callers on many goroutines get
// the tile they asked for, as RGBA, and with room for every tile each is
// fetched once.
func TestSharedTiles_FetchesATileOnceAtATime(t *testing.T) {
	k := &keyTiles{fetches: map[int]int{}}
	shared := SharedTiles(k.fetch, 16)
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Go(func() {
			for i := range 200 {
				x := (i*7 + g) % 16
				img, err := shared(t.Context(), 19, x, 0)
				if err != nil {
					t.Error(err)
					return
				}
				rgba, ok := img.(*image.RGBA)
				if !ok || rgba.Pix[0] != uint8(x) {
					t.Errorf("tile %d: got %T %v", x, img, img.At(0, 0))
					return
				}
			}
		})
	}
	wg.Wait()
	for x, n := range k.fetches {
		if n != 1 {
			t.Errorf("tile %d fetched %d times, want once", x, n)
		}
	}
}

// TestSharedTiles_KeepsAtMostItsCapacity: the least recently asked for tile
// is dropped, and asked for again is fetched again.
func TestSharedTiles_KeepsAtMostItsCapacity(t *testing.T) {
	k := &keyTiles{fetches: map[int]int{}}
	shared := SharedTiles(k.fetch, 2)
	for _, x := range []int{0, 1, 0, 2, 0, 1} {
		if _, err := shared(t.Context(), 19, x, 0); err != nil {
			t.Fatal(err)
		}
	}
	// 0 1 kept; 0 again kept; 2 drops 1; 0 kept; 1 drops 2 and is fetched again.
	if want := map[int]int{0: 1, 1: 2, 2: 1}; fmt.Sprint(k.fetches) != fmt.Sprint(want) {
		t.Errorf("fetches %v, want %v", k.fetches, want)
	}
}

// TestSharedTiles_DoesNotKeepAnError: a tile whose fetch failed is fetched
// again.
func TestSharedTiles_DoesNotKeepAnError(t *testing.T) {
	k := &keyTiles{fetches: map[int]int{}, failFirst: true}
	shared := SharedTiles(k.fetch, 4)
	if _, err := shared(t.Context(), 19, 3, 0); err == nil {
		t.Fatal("the first fetch did not fail")
	}
	img, err := shared(t.Context(), 19, 3, 0)
	if err != nil {
		t.Fatal(err)
	}
	if r, _, _, _ := img.At(0, 0).RGBA(); r>>8 != 3 {
		t.Errorf("tile 3 reads %d", r>>8)
	}
}

// TestHilbert_StepsToANeighbor: the curve passes every tile of a zoom once,
// each a neighbor of the one before.
func TestHilbert_StepsToANeighbor(t *testing.T) {
	for _, zoom := range []int{1, 2, 3, 5} {
		n := 1 << zoom
		at := make([][2]int, n*n)
		seen := make([]bool, n*n)
		for y := range n {
			for x := range n {
				d := hilbert(zoom, x, y)
				if d >= int64(n*n) || seen[d] {
					t.Fatalf("zoom %d: tile %d,%d at %d, which is off the curve or taken", zoom, x, y, d)
				}
				seen[d], at[d] = true, [2]int{x, y}
			}
		}
		for d := 1; d < n*n; d++ {
			dx, dy := at[d][0]-at[d-1][0], at[d][1]-at[d-1][1]
			if dx*dx+dy*dy != 1 {
				t.Fatalf("zoom %d: step %d goes from %v to %v", zoom, d, at[d-1], at[d])
			}
		}
	}
	if got := hilbert(2, -1, 9); got != hilbert(2, 0, 3) {
		t.Errorf("a tile off the grid is at %d, want its nearest edge's %d", got, hilbert(2, 0, 3))
	}
}
