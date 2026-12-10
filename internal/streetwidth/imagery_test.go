package streetwidth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

// exportServer answers every export with one image of the size asked for,
// drawn by shade from the pixel's position, and counts the requests.
func exportServer(t *testing.T, shade func(x, y int) uint8) (Source, *int) {
	t.Helper()
	requests := 0
	var sizes []int
	t.Cleanup(func() {
		for _, s := range sizes {
			if s != sizes[0] {
				t.Errorf("export sizes %v: want one size", sizes)
				break
			}
		}
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		var side int
		if _, err := fmt.Sscanf(r.URL.Query().Get("size"), "%d,%d", &side, &side); err != nil {
			t.Errorf("size: %v", err)
		}
		sizes = append(sizes, side)
		img := image.NewGray(image.Rect(0, 0, side, side))
		for y := range side {
			for x := range side {
				img.SetGray(x, y, color.Gray{Y: shade(x, y)})
			}
		}
		if err := jpeg.Encode(w, img, &jpeg.Options{Quality: blockTileQuality}); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)
	return Source{ExportURL: srv.URL + "/exportImage", Zoom: 19}, &requests
}

func grayAt(img image.Image, x, y int) int {
	b := img.Bounds()
	return int(color.GrayModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.Gray).Y)
}

func TestHTTPTiles_ExportServiceIsAskedForABlock(t *testing.T) {
	// Each tile of the block is one flat shade, by its column and row.
	src, requests := exportServer(t, func(x, y int) uint8 {
		return uint8(40 + 20*(x/tileSize) + 3*(y/tileSize))
	})
	dir := t.TempDir()
	fetch := HTTPTiles(http.DefaultClient, src, dir, 8)
	ctx := context.Background()

	// Tile 21,10 lies in the block whose north-west tile is 16,8.
	for _, xy := range [][2]int{{21, 10}, {16, 8}, {23, 15}, {21, 10}} {
		tile, err := fetch(ctx, 19, xy[0], xy[1])
		if err != nil {
			t.Fatal(err)
		}
		if got := tile.Bounds().Size(); got != image.Pt(tileSize, tileSize) {
			t.Fatalf("tile %v is %v", xy, got)
		}
		want := 40 + 20*(xy[0]-16) + 3*(xy[1]-8)
		if got := grayAt(tile, 128, 128); got < want-2 || got > want+2 {
			t.Errorf("tile %v: shade %d, want %d", xy, got, want)
		}
	}
	if *requests != 1 {
		t.Errorf("%d requests for four tiles of one block, want 1", *requests)
	}
	// The whole block is in the cache, for a run that asks no server.
	cached := CachedTiles(dir)
	for y := 8; y < 16; y++ {
		for x := 16; x < 24; x++ {
			if _, err := cached(ctx, 19, x, y); err != nil {
				t.Fatalf("tile %d,%d: %v", x, y, err)
			}
		}
	}
	// A tile of the next block is another request.
	if _, err := fetch(ctx, 19, 24, 10); err != nil {
		t.Fatal(err)
	}
	if *requests != 2 {
		t.Errorf("%d requests after a tile of a second block, want 2", *requests)
	}
}

func TestHTTPTiles_BlockOfTwo(t *testing.T) {
	src, requests := exportServer(t, func(x, y int) uint8 {
		return uint8(40 + 60*(x/tileSize) + 20*(y/tileSize))
	})
	fetch := HTTPTiles(http.DefaultClient, src, t.TempDir(), 2)
	// Tiles 5,7 and 4,6 share the block at 4,6; tile 6,7 is in the next.
	for _, c := range []struct{ x, y, want, requests int }{{5, 7, 120, 1}, {4, 6, 40, 1}, {6, 7, 60, 2}} {
		tile, err := fetch(context.Background(), 19, c.x, c.y)
		if err != nil {
			t.Fatal(err)
		}
		if got := grayAt(tile, 128, 128); got < c.want-2 || got > c.want+2 {
			t.Errorf("tile %d,%d: shade %d, want %d", c.x, c.y, got, c.want)
		}
		if *requests != c.requests {
			t.Errorf("after tile %d,%d: %d requests, want %d", c.x, c.y, *requests, c.requests)
		}
	}
}

func TestHTTPTiles_BlackTileIsNoImagery(t *testing.T) {
	// The service holds imagery of the block's western half alone.
	src, requests := exportServer(t, func(x, _ int) uint8 {
		if x < 4*tileSize {
			return 120
		}
		return 0
	})
	dir := t.TempDir()
	fetch := HTTPTiles(http.DefaultClient, src, dir, 8)
	ctx := context.Background()

	if _, err := fetch(ctx, 19, 3, 0); err != nil {
		t.Fatalf("a tile with imagery: %v", err)
	}
	for range 2 {
		if _, err := fetch(ctx, 19, 4, 0); !errors.Is(err, ErrNoImagery) {
			t.Fatalf("a black tile: err = %v, want ErrNoImagery", err)
		}
	}
	if *requests != 1 {
		t.Errorf("%d requests, want the block asked for once", *requests)
	}
	if _, err := os.Stat(tilePath(dir, 19, 4, 0)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the black tile was kept (stat: %v)", err)
	}
}

func TestExportAddress_Block(t *testing.T) {
	// The four zoom-1 tiles are the world.
	got := exportAddress(Source{ExportURL: "https://example.test/exportImage", ExportParams: "&bandIds=3,0,1"}, 1, 0, 0, 2, 2)
	want := "https://example.test/exportImage?bbox=-20037508.3428,-20037508.3428,20037508.3428,20037508.3428" +
		"&bboxSR=3857&imageSR=3857&size=512,512&format=jpg&f=image&bandIds=3,0,1"
	if got != want {
		t.Errorf("export address = %s\nwant %s", got, want)
	}
}

func TestHTTPTiles_BlackTileInTheCacheIsNoImagery(t *testing.T) {
	src, requests := exportServer(t, func(int, int) uint8 { return 120 })
	dir := t.TempDir()
	var black bytes.Buffer
	if err := jpeg.Encode(&black, image.NewGray(image.Rect(0, 0, tileSize, tileSize)), nil); err != nil {
		t.Fatal(err)
	}
	if err := writeTile(tilePath(dir, 19, 3, 0), black.Bytes()); err != nil {
		t.Fatal(err)
	}
	if _, err := HTTPTiles(http.DefaultClient, src, dir, 8)(context.Background(), 19, 3, 0); !errors.Is(err, ErrNoImagery) {
		t.Errorf("a black tile kept by an earlier fetcher: err = %v, want ErrNoImagery", err)
	}
	if *requests != 0 {
		t.Errorf("%d requests, want none", *requests)
	}
}

// TestDecodeTile_RefusesAnImageLargerThanAnyExport: the size an image's
// header claims is checked before it is decoded, so a small answer cannot
// make the decoder allocate for more pixels than any export holds.
func TestDecodeTile_RefusesAnImageLargerThanAnyExport(t *testing.T) {
	encode := func(w, h int) []byte {
		var b bytes.Buffer
		if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, w, h)), nil); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	if _, err := decodeTile(encode(tileSize, MaxExportTilesHigh*tileSize)); err != nil {
		t.Errorf("an image as tall as the tallest export: %v", err)
	}
	if img, err := decodeTile(encode(1, (MaxExportTilesHigh+1)*tileSize)); err == nil {
		t.Errorf("decoded an image of %v, taller than any export", img.Bounds().Size())
	}
	if img, err := decodeTile(encode((MaxExportTilesWide+1)*tileSize, 1)); err == nil {
		t.Errorf("decoded an image of %v, wider than any export", img.Bounds().Size())
	}
}
