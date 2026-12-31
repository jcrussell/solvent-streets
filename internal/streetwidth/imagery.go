package streetwidth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/jcrussell/solvent-streets/internal/fsutil"
	"github.com/jcrussell/solvent-streets/internal/httpio"
)

// Source is one aerial imagery service, an ArcGIS ImageServer read as
// web-mercator tiles.
type Source struct {
	Name string
	// ExportURL is the service's exportImage endpoint. A tile is one export
	// of the tile's web-mercator extent, as JPEG at the service's own
	// quality (75 on NAIP's), and is kept as JPEG of that quality.
	ExportURL string
	// ExportParams are further exportImage query parameters ("&name=value"),
	// such as the bands to draw.
	ExportParams string
	// CatalogWhere is the query that selects the source rasters, and not
	// their overviews, in the service's catalog (see Catalog).
	CatalogWhere string
	// CoarsestM, when set, is the largest pixel a raster may have to count
	// as imagery here; one whose name does not say its pixel does not count.
	CoarsestM float64
	// Cite is how a width's source names the imagery.
	Cite string
	// TrueColor is the name in Sources of the same flights in true color.
	TrueColor string
	// Zoom is the level crops are built from.
	Zoom int
	// License is what the service says of its terms.
	License string
}

// The imagery sources a run reads, by their names in Sources.
const (
	// ReaderSource is the imagery the reader was fitted on and reads.
	ReaderSource = "naip-cir"
	// FallbackSource is read for a city ReaderSource does not cover.
	FallbackSource = "geoplatform-naip-cir"
)

// Sources are the imagery services, by the name their tiles are cached
// under. NAIP covers most of the country, though not all of it (its service
// held nothing of Colorado or Phoenix, 2026-11-27), at 30 or 60 cm by
// flight, and is flown in leaf. Catalog tells which flight covers a place.
//
// The USDA service's catalog calls its overviews primary rasters
// (Category = 1) like its flights; only their year_ts, which is null, tells
// them apart. They cover states it holds no flight of, whose exports are
// black (2026-12-30), so a query by Category would count those as covered.
var Sources = map[string]Source{
	// False color (near infrared, red, green), in which vegetation is red
	// and so cannot be taken for pavement or its shadow: the imagery the
	// reader was fitted on and reads.
	"naip-cir": {
		Name:         "USDA NAIP, latest, color infrared",
		ExportURL:    "https://apps.geo.fpac.usda.gov/geo-imagery/rest/services/naip/conus_naip/ImageServer/exportImage",
		ExportParams: "&bandIds=3,0,1",
		CatalogWhere: "year_ts IS NOT NULL",
		Cite:         "USDA NAIP color infrared",
		TrueColor:    "naip",
		Zoom:         19, // 0.3 m/px at the equator: the service's own pixel size
		License:      `"Public access service, unknown terms." on the item that points at it (7b0a0fc0e0b34ef28975b9d556beff2f); NAIP itself is a USDA product in the public domain`,
	},
	// The same flights in true color, for a person to look at beside the
	// false color the reader read (pvmt widths review).
	"naip": {
		Name:         "USDA NAIP, latest, true color",
		ExportURL:    "https://apps.geo.fpac.usda.gov/geo-imagery/rest/services/naip/conus_naip/ImageServer/exportImage",
		CatalogWhere: "year_ts IS NOT NULL",
		Zoom:         19,
		License:      `as "naip-cir"`,
	},
	// The Forest Service's mosaic of each place's latest flight on the
	// GeoPlatform, older than the USDA service's where that has one: 2023 in
	// Arizona, Maryland, Delaware and Washington state, 2021 in Colorado and
	// 2022 in Hawaii, which that one lacks (2026-12-30), at 30 or 60 cm. Its
	// defaults are the raw bands and bilinear resampling, as the USDA
	// service's are. Its catalog lists its overviews and the mosaics it is
	// made of beside the flights, whose names alone begin with m_.
	"geoplatform-naip-cir": {
		Name:         "GeoPlatform NAIP, latest mosaic, color infrared",
		ExportURL:    "https://imagery.geoplatform.gov/iipp/rest/services/NAIP/NAIP_plus/ImageServer/exportImage",
		ExportParams: "&bandIds=3,0,1",
		CatalogWhere: "name LIKE 'm_%'",
		CoarsestM:    0.6,
		Cite:         "NAIP color infrared from the GeoPlatform",
		TrueColor:    "geoplatform-naip",
		Zoom:         19,
		License:      `none stated; the service's copyright text credits the USDA's Farm Production and Conservation office and the Forest Service, which serves it; NAIP is a USDA product in the public domain`,
	},
	"geoplatform-naip": {
		Name:         "GeoPlatform NAIP, latest mosaic, true color",
		ExportURL:    "https://imagery.geoplatform.gov/iipp/rest/services/NAIP/NAIP_plus/ImageServer/exportImage",
		ExportParams: "&bandIds=0,1,2",
		CatalogWhere: "name LIKE 'm_%'",
		CoarsestM:    0.6,
		Zoom:         19,
		License:      `as "geoplatform-naip-cir"`,
	},
}

// exportAddress is the URL of one export of the nx by ny tiles of zoom z
// whose north-west tile is column x, row y.
func exportAddress(src Source, z, x, y, nx, ny int) string {
	// The web-mercator square is 2*pi*R on a side, R = 6378137 m.
	const half = math.Pi * 6378137
	side := 2 * half / math.Exp2(float64(z))
	minX, maxY := -half+float64(x)*side, half-float64(y)*side
	return fmt.Sprintf("%s?bbox=%.4f,%.4f,%.4f,%.4f&bboxSR=3857&imageSR=3857&size=%d,%d&format=jpg&f=image%s",
		src.ExportURL, minX, maxY-float64(ny)*side, minX+float64(nx)*side, maxY, nx*tileSize, ny*tileSize, src.ExportParams)
}

// TileFetcher returns the tile at zoom z, column x, row y.
type TileFetcher func(ctx context.Context, z, x, y int) (image.Image, error)

// ErrNoImagery is a tile an export service drew black: it answers a place
// it holds no imagery of with a black image, not an error.
var ErrNoImagery = errors.New("the imagery service has no imagery here")

const (
	// maxBlockBytes bounds the answer to one export.
	maxBlockBytes = 32 << 20

	// blockTileQuality is the JPEG quality a block's tiles are kept at: the
	// quality NAIP's service answers in, at which cutting a block into tiles
	// compresses each to what the service would have sent for it alone
	// (mean difference 0.015 of 255 on 149 tiles of Ann Arbor, 2026-11-27).
	blockTileQuality = 75
)

// HTTPTiles fetches src's tiles with client and keeps each on disk under
// cacheDir, so a crop can be rendered again without asking the server twice.
// The service is asked for the block of blockTiles by blockTiles tiles a
// missing tile lies in, and every tile of the block is kept: it draws every
// answer on demand and most of a request's cost is the same whatever its
// size (0.5 s for one tile of NAIP, 2 s for 8 by 8). A black tile is not
// kept: it is ErrNoImagery, marked in the cache so that its block is asked
// for once.
func HTTPTiles(client *http.Client, src Source, cacheDir string, blockTiles int) TileFetcher {
	blockTiles = max(blockTiles, 1)
	var mu sync.Mutex
	return func(ctx context.Context, z, x, y int) (image.Image, error) {
		mu.Lock()
		defer mu.Unlock()
		path := tilePath(cacheDir, z, x, y)
		if img, err := cachedTile(path); err == nil {
			// A black tile in the cache is no imagery, whoever kept it.
			if isBlack(img) {
				return nil, fmt.Errorf("tile %d/%d/%d: %w", z, y, x, ErrNoImagery)
			}
			return img, nil
		}
		if !blackMarked(path) {
			e := Export{x - mod(x, blockTiles), y - mod(y, blockTiles), blockTiles, blockTiles}
			url := exportRectAddress(src, z, e)
			_, block, err := getImage(ctx, client, url, maxBlockBytes)
			if err != nil {
				return nil, err
			}
			if _, _, err := keepRect(cacheDir, z, e, block); err != nil {
				return nil, fmt.Errorf("tile %s: %w", url, err)
			}
		}
		if blackMarked(path) {
			return nil, fmt.Errorf("tile %d/%d/%d: %w", z, y, x, ErrNoImagery)
		}
		// Read back, so that a tile is the same pixels on its first use as
		// on every later one.
		return cachedTile(path)
	}
}

// getImage is the image at url and the bytes it came as.
func getImage(ctx context.Context, client *http.Client, url string, limit int64) ([]byte, image.Image, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, nil, err
	}
	b, err := httpio.Do(client, req, limit)
	if err != nil {
		return nil, nil, fmt.Errorf("tile %s: %w", url, err)
	}
	img, err := decodeTile(b)
	if err != nil {
		return nil, nil, fmt.Errorf("tile %s: %w", url, err)
	}
	return b, img, nil
}

// writeTile caches a fetched tile atomically: an interrupted write must not
// leave a truncated image a later run reads as the tile.
func writeTile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	return fsutil.WriteFile(path, b, 0o600)
}

// keepBlock cuts block, nx by ny tiles with its north-west tile at column
// bx, row by, into its tiles and keeps each under cacheDir as JPEG of the
// service's quality, but for the black ones, which it marks in black.
func keepBlock(cacheDir string, z, bx, by, nx, ny int, block image.Image, black map[[3]int]bool) error {
	sub, ok := block.(interface {
		SubImage(image.Rectangle) image.Image
	})
	if want := image.Pt(nx*tileSize, ny*tileSize); !ok || block.Bounds().Size() != want {
		return fmt.Errorf("got a %T of %v, want %v pixels", block, block.Bounds().Size(), want)
	}
	for ty := range ny {
		for tx := range nx {
			at := block.Bounds().Min.Add(image.Pt(tx*tileSize, ty*tileSize))
			tile := sub.SubImage(image.Rectangle{Min: at, Max: at.Add(image.Pt(tileSize, tileSize))})
			if isBlack(tile) {
				black[[3]int{z, bx + tx, by + ty}] = true
				continue
			}
			var b bytes.Buffer
			if err := jpeg.Encode(&b, tile, &jpeg.Options{Quality: blockTileQuality}); err != nil {
				return err
			}
			if err := writeTile(tilePath(cacheDir, z, bx+tx, by+ty), b.Bytes()); err != nil {
				return err
			}
		}
	}
	return nil
}

// isBlack reports whether no pixel of img is brighter than JPEG's noise
// about black.
func isBlack(img image.Image) bool {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if r, g, bl, _ := img.At(x, y).RGBA(); max(r, g, bl)>>8 > blackLevel {
				return false
			}
		}
	}
	return true
}

// CachedTiles reads tiles from a directory HTTPTiles or FetchExports filled
// and never asks a server: a tile that is not there is an error, and one
// marked as having no imagery is ErrNoImagery.
func CachedTiles(cacheDir string) TileFetcher {
	return func(_ context.Context, z, x, y int) (image.Image, error) {
		path := tilePath(cacheDir, z, x, y)
		if blackMarked(path) {
			return nil, fmt.Errorf("tile %d/%d/%d: %w", z, y, x, ErrNoImagery)
		}
		img, err := cachedTile(path)
		if err != nil {
			return nil, fmt.Errorf("tile %d/%d/%d is not in the cache: %w", z, y, x, err)
		}
		return img, nil
	}
}

// tilePath is where a tile is kept under cacheDir.
func tilePath(cacheDir string, z, x, y int) string {
	return filepath.Join(cacheDir, fmt.Sprintf("%d/%d/%d.tile", z, y, x))
}

func cachedTile(path string) (image.Image, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return decodeTile(b)
}

// decodeTile decodes the image of a tile, or of an export of a block of
// tiles, as the service sent it or the cache keeps it. SharedTiles keeps
// what it decodes to, so that a tile is decoded once for all the crops
// near it.
//
// An image's header states its size and the decoder allocates for it before
// reading a pixel, so one that claims more than the largest export a fetch
// asks for is refused unread: a few bytes could otherwise claim gigabytes.
func decodeTile(b []byte) (image.Image, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if maxW, maxH := MaxExportTilesWide*tileSize, MaxExportTilesHigh*tileSize; cfg.Width > maxW || cfg.Height > maxH {
		return nil, fmt.Errorf("image of %d by %d pixels is larger than any export (%d by %d)", cfg.Width, cfg.Height, maxW, maxH)
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	return img, err
}

// tileSize is the side of a web-mercator tile in pixels.
const tileSize = 256

// MercatorPixel returns lon/lat's position in the web-mercator pixel grid of
// zoom z: x grows east, y grows south, and a tile is 256 pixels.
func MercatorPixel(lon, lat float64, z int) (x, y float64) {
	n := float64(tileSize) * math.Exp2(float64(z))
	x = (lon + 180) / 360 * n
	y = (1 - math.Asinh(math.Tan(lat*math.Pi/180))/math.Pi) / 2 * n
	return x, y
}
