package streetwidth

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// TestCropTiles_AreTheTilesRenderDraws: the tiles CropTiles names for a crop
// are exactly those Render asks for, at bearings that turn the crop's
// footprint.
func TestCropTiles_AreTheTilesRenderDraws(t *testing.T) {
	gray := image.NewGray(image.Rect(0, 0, tileSize, tileSize))
	for _, bearing := range []float64{0, 30, 45, 117, 290} {
		s := Sample{Crop: "c1", Lon: -119.0187, Lat: 35.3733, Bearing: bearing}
		asked := map[Tile]bool{}
		fetch := func(_ context.Context, _, x, y int) (image.Image, error) {
			asked[Tile{x, y}] = true
			return gray, nil
		}
		if _, err := Render(context.Background(), fetch, 19, s); err != nil {
			t.Fatal(err)
		}
		x0, y0, x1, y1 := CropTiles(s, 19)
		want := map[Tile]bool{}
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				want[Tile{x, y}] = true
			}
		}
		if len(asked) != len(want) {
			t.Fatalf("bearing %v: Render asked for %d tiles, CropTiles names %d", bearing, len(asked), len(want))
		}
		for tile := range asked {
			if !want[tile] {
				t.Errorf("bearing %v: Render asked for %v, which CropTiles does not name", bearing, tile)
			}
		}
		if got := NeededTiles([]Sample{s, s}, 19); len(got) != len(want) {
			t.Errorf("bearing %v: NeededTiles of the crop twice is %d tiles, want %d", bearing, len(got), len(want))
		}
	}
}

// covers reports whether exports cover every tile of tiles and returns how
// many tiles they ask for in all.
func covers(t *testing.T, tiles []Tile, exports []Export, maxW, maxH int) int {
	t.Helper()
	asked := 0
	for _, e := range exports {
		if e.NX < 1 || e.NY < 1 || e.NX > maxW || e.NY > maxH {
			t.Errorf("export %+v is outside 1..%d by 1..%d tiles", e, maxW, maxH)
		}
		asked += e.NX * e.NY
	}
	for _, tile := range tiles {
		in := false
		for _, e := range exports {
			if tile.X >= e.X && tile.X < e.X+e.NX && tile.Y >= e.Y && tile.Y < e.Y+e.NY {
				in = true
				break
			}
		}
		if !in {
			t.Errorf("tile %v is in no export", tile)
		}
	}
	return asked
}

// TestPlans_CoverEveryTile: both plans cover every tile wanted within the
// service's largest export; a long street is asked for in fewer exports
// than fixed blocks would need, and a lone tile is one export of itself.
func TestPlans_CoverEveryTile(t *testing.T) {
	// A street running east 300 tiles, two tiles wide, a diagonal one, and
	// a scatter about negative columns.
	var tiles []Tile
	for x := range 300 {
		tiles = append(tiles, Tile{x, 10}, Tile{x, 11})
	}
	for i := range 40 {
		tiles = append(tiles, Tile{500 + i, 100 + i}, Tile{501 + i, 100 + i})
	}
	for i := range 9 {
		tiles = append(tiles, Tile{-7 * i, -3 * i})
	}
	rects := PlanRects(tiles, 0.3, MaxExportTilesWide, MaxExportTilesHigh)
	asked := covers(t, tiles, rects, MaxExportTilesWide, MaxExportTilesHigh)
	// Fixed blocks of 8 by 8 tiles would need 77 exports for the two streets.
	if len(rects) >= 77 {
		t.Errorf("%d rectangles, want fewer than the 77 fixed blocks of 8 would be", len(rects))
	}
	if asked > 4*len(tiles) {
		t.Errorf("rectangles ask for %d tiles to get %d", asked, len(tiles))
	}
	if got := PlanRects([]Tile{{3, 4}}, 0.3, 58, 16); len(got) != 1 || got[0] != (Export{3, 4, 1, 1}) {
		t.Errorf("one tile: %+v", got)
	}
}

// TestFetchExports_KeepsTilesAndMarksBlack: a fetch keeps every tile of its
// exports, marks the black ones, never has more exports in flight than
// asked, and leaves nothing missing for a second plan to ask for.
func TestFetchExports_KeepsTilesAndMarksBlack(t *testing.T) {
	const x0 = 1 << 17 // a column well inside zoom 19
	var inFlight, most atomic.Int64
	var requests atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		n := inFlight.Add(1)
		for {
			m := most.Load()
			if n <= m || most.CompareAndSwap(m, n) {
				break
			}
		}
		defer inFlight.Add(-1)
		time.Sleep(30 * time.Millisecond)
		var wpx, hpx int
		var west float64
		if _, err := fmt.Sscanf(r.URL.Query().Get("size"), "%d,%d", &wpx, &hpx); err != nil {
			t.Errorf("size: %v", err)
		}
		if _, err := fmt.Sscanf(r.URL.Query().Get("bbox"), "%g,", &west); err != nil {
			t.Errorf("bbox: %v", err)
		}
		const half = 20037508.342789244
		col := int((west+half)/(2*half/(1<<19)) + 0.5)
		img := image.NewGray(image.Rect(0, 0, wpx, hpx))
		for y := range hpx {
			for x := range wpx {
				if col+x/tileSize != x0+5 { // column x0+5 has no imagery
					img.SetGray(x, y, color.Gray{Y: 120})
				}
			}
		}
		if err := jpeg.Encode(w, img, &jpeg.Options{Quality: blockTileQuality}); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)
	src := Source{Name: "test", ExportURL: srv.URL + "/exportImage", Zoom: 19}

	var tiles []Tile
	for x := x0; x < x0+40; x++ {
		tiles = append(tiles, Tile{x, 100}, Tile{x, 101})
	}
	exports := make([]Export, 10) // ten exports of 4 by 2
	for i := range exports {
		exports[i] = Export{x0 + 4*i, 100, 4, 2}
	}
	dir := t.TempDir()
	stats, err := FetchExports(context.Background(), http.DefaultClient, src, dir, 19, exports, 3, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Exports != 10 || stats.Failed != 0 || stats.Tiles != 78 || stats.Black != 2 {
		t.Errorf("stats %+v, want 10 exports, 78 tiles and 2 black", stats)
	}
	if m := most.Load(); m > 3 || m < 2 {
		t.Errorf("%d exports in flight at most, want 2 or 3 of the 3 allowed", m)
	}
	if left := Missing(tiles, dir, 19); len(left) != 0 {
		t.Errorf("%d tiles still missing after the fetch: %v", len(left), left)
	}
	cached := CachedTiles(dir)
	if _, err := cached(context.Background(), 19, x0+5, 100); !errors.Is(err, ErrNoImagery) {
		t.Errorf("a black tile from the cache: err = %v, want ErrNoImagery", err)
	}
	if _, err := cached(context.Background(), 19, x0+6, 101); err != nil {
		t.Errorf("a kept tile: %v", err)
	}
	// The one-tile-at-a-time fetcher takes the marker and asks no server.
	before := requests.Load()
	if _, err := HTTPTiles(http.DefaultClient, src, dir, 2)(context.Background(), 19, x0+5, 101); !errors.Is(err, ErrNoImagery) {
		t.Errorf("HTTPTiles on a marked tile: err = %v, want ErrNoImagery", err)
	}
	if requests.Load() != before {
		t.Errorf("HTTPTiles asked the server for a tile marked black")
	}
}

// TestFetchExports_StopsPastItsBudget: exports that fail are counted and
// left out, and one more than the budget stops the run.
func TestFetchExports_StopsPastItsBudget(t *testing.T) {
	wait := exportRetryWait
	exportRetryWait = time.Millisecond
	t.Cleanup(func() { exportRetryWait = wait })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "refused", http.StatusBadRequest)
	}))
	t.Cleanup(srv.Close)
	src := Source{Name: "test", ExportURL: srv.URL + "/exportImage", Zoom: 19}
	exports := make([]Export, 20)
	for i := range exports {
		exports[i] = Export{i * 2, 0, 2, 2}
	}
	stats, err := FetchExports(context.Background(), http.DefaultClient, src, t.TempDir(), 19, exports, 1, 3, nil)
	if !errors.Is(err, ErrTooManyFailed) {
		t.Fatalf("err = %v, want ErrTooManyFailed", err)
	}
	if stats.Failed != 4 || stats.Exports != 4 {
		t.Errorf("stats %+v, want the run stopped at the fourth failure", stats)
	}
}

// TestFetchExports_AsksAgainForAnExportThatFailedOnce: a service that
// refuses an export once is asked again and the export is not lost. An
// answer that is not an image (ArcGIS sends its errors as JSON with status
// 200) is asked for again too.
func TestFetchExports_AsksAgainForAnExportThatFailedOnce(t *testing.T) {
	wait := exportRetryWait
	exportRetryWait = time.Millisecond
	t.Cleanup(func() { exportRetryWait = wait })
	var requests atomic.Int64
	block := image.NewGray(image.Rect(0, 0, tileSize, tileSize))
	for i := range block.Pix {
		block.Pix[i] = 120
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		switch requests.Add(1) {
		case 1:
			http.Error(w, "busy", http.StatusBadRequest)
		case 2:
			fmt.Fprint(w, `{"error":{"code":500,"message":"Error exporting image"}}`)
		default:
			if err := jpeg.Encode(w, block, nil); err != nil {
				t.Error(err)
			}
		}
	}))
	t.Cleanup(srv.Close)
	src := Source{Name: "test", ExportURL: srv.URL + "/exportImage", Zoom: 19}
	stats, err := FetchExports(context.Background(), http.DefaultClient, src, t.TempDir(), 19, []Export{{1, 1, 1, 1}}, 1, 0, nil)
	if err != nil || stats.Failed != 0 || stats.Tiles != 1 || requests.Load() != 3 {
		t.Errorf("stats %+v, err %v, %d requests: want the export kept on its third request", stats, err, requests.Load())
	}
}
