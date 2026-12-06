package streetwidth

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"strconv"

	"github.com/jcrussell/solvent-streets/internal/geo"
)

// Every crop is CropMeters square, CropPixels on a side, with the street
// running up the image through its center, so a street's width is a
// horizontal distance on the center row.
const (
	CropMeters     = 48.0
	MetersPerPixel = 0.05
	CropPixels     = 960
)

// frame maps crop pixels to web-mercator pixels: merc = o + px*a + py*b.
// Over 48 m the map is affine to well under a millimeter.
type frame struct {
	ox, oy, ax, ay, bx, by float64
	zoom                   int
}

func newFrame(s Sample, zoom int) frame {
	proj := geo.NewUTMProjector(s.Lon, s.Lat)
	mx, my := proj.ToProjected(s.Lon, s.Lat)
	sin, cos := math.Sincos(s.Bearing * math.Pi / 180)
	// d points along the street (up the crop), r to its right.
	dx, dy, rx, ry := sin, cos, cos, -sin
	merc := func(u, v float64) (float64, float64) {
		lon, lat := proj.FromProjected(mx+u*rx+v*dx, my+u*ry+v*dy)
		return MercatorPixel(lon, lat, zoom)
	}
	const span = 20.0
	cx, cy := merc(0, 0)
	ux, uy := merc(span, 0)
	vx, vy := merc(0, span)
	f := frame{
		ax: (ux - cx) / span * MetersPerPixel, ay: (uy - cy) / span * MetersPerPixel,
		bx: -(vx - cx) / span * MetersPerPixel, by: -(vy - cy) / span * MetersPerPixel,
		zoom: zoom,
	}
	// Crop pixel (px, py) is centered at px+0.5, py+0.5; the center of the
	// crop is the sample point.
	const half = CropPixels / 2
	f.ox = cx - half*f.ax - half*f.bx
	f.oy = cy - half*f.ay - half*f.by
	return f
}

// merc is the mercator position of the crop-pixel coordinate (px, py), where
// a pixel's center is at its index plus one half.
func (f frame) merc(px, py float64) (float64, float64) {
	return f.ox + px*f.ax + py*f.bx, f.oy + px*f.ay + py*f.by
}

// crop is the inverse of merc.
func (f frame) crop(x, y float64) (float64, float64) {
	x, y = x-f.ox, y-f.oy
	det := f.ax*f.by - f.bx*f.ay
	return (x*f.by - y*f.bx) / det, (y*f.ax - x*f.ay) / det
}

// Render returns the bare aerial crop of s from tiles at the given zoom: the
// picture a person looks at. The reader does not go through it (MakeProfile).
func Render(ctx context.Context, fetch TileFetcher, zoom int, s Sample) (*image.RGBA, error) {
	mosaic, err := tileMosaic(ctx, fetch, zoom, s)
	if err != nil {
		return nil, err
	}
	return resample(mosaic, newFrame(s, zoom)), nil
}

// tileMosaic joins the tiles s's crop draws on at zoom into one image, in
// the mercator pixel grid of that zoom.
func tileMosaic(ctx context.Context, fetch TileFetcher, zoom int, s Sample) (*image.RGBA, error) {
	tx0, ty0, tx1, ty1 := CropTiles(s, zoom)
	mosaic := image.NewRGBA(image.Rect(tx0*tileSize, ty0*tileSize, (tx1+1)*tileSize, (ty1+1)*tileSize))
	for ty := ty0; ty <= ty1; ty++ {
		for tx := tx0; tx <= tx1; tx++ {
			tile, err := fetch(ctx, zoom, tx, ty)
			if err != nil {
				return nil, fmt.Errorf("crop %s: %w", s.Crop, err)
			}
			at := image.Pt(tx*tileSize, ty*tileSize)
			draw.Draw(mosaic, image.Rectangle{Min: at, Max: at.Add(image.Pt(tileSize, tileSize))}, tile, tile.Bounds().Min, draw.Src)
		}
	}
	return mosaic, nil
}

// resample draws the crop of f from mosaic: each crop pixel is the mosaic
// at its center (mosaicAt).
func resample(mosaic *image.RGBA, f frame) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, CropPixels, CropPixels))
	at := 0
	for py := range CropPixels {
		for px := range CropPixels {
			v := mosaicAt(mosaic, f, float64(px)+0.5, float64(py)+0.5)
			for band := range 3 {
				out.Pix[at+band] = uint8(math.Round(v[band]))
			}
			out.Pix[at+3] = 255
			at += 4
		}
	}
	return out
}

// mosaicAt is the color of mosaic at the place of f's crop that is px
// crop pixels from its left edge and py from its top: between the four
// mosaic pixels around the place (bilinear), and the nearest inside for a
// place past the mosaic's edge. It reads the pixel array itself: it is
// called ninety thousand times a crop the reader reads.
func mosaicAt(mosaic *image.RGBA, f frame, px, py float64) [3]float64 {
	b := mosaic.Bounds()
	x, y := f.merc(px, py)
	x, y = x-0.5, y-0.5
	x0, y0 := math.Floor(x), math.Floor(y)
	fx, fy := x-x0, y-y0
	ix, iy := int(x0)-b.Min.X, int(y0)-b.Min.Y
	w, h := b.Dx(), b.Dy()
	left, right := 4*min(max(ix, 0), w-1), 4*min(max(ix+1, 0), w-1)
	top, bottom := mosaic.Stride*min(max(iy, 0), h-1), mosaic.Stride*min(max(iy+1, 0), h-1)
	var v [3]float64
	for band := range v {
		above := float64(mosaic.Pix[top+left+band])*(1-fx) + float64(mosaic.Pix[top+right+band])*fx
		below := float64(mosaic.Pix[bottom+left+band])*(1-fx) + float64(mosaic.Pix[bottom+right+band])*fx
		v[band] = above*(1-fy) + below*fy
	}
	return v
}

var (
	rulerColor  = color.RGBA{R: 255, G: 230, B: 0, A: 255}
	centerColor = color.RGBA{R: 0, G: 229, B: 255, A: 255}
	otherColor  = color.RGBA{R: 255, G: 140, B: 0, A: 255}
	shadowColor = color.RGBA{A: 255}
)

// rulerRow is the crop row the ruler lies on: the row through the sample
// point, perpendicular to the street.
const rulerRow = CropPixels / 2

// WithRuler returns a copy of crop with the street's centerline in cyan, the
// other carriageway centerlines near it in orange, and a ruler across it. The ruler reads meters from the crop's left edge, a tick per
// meter and a labeled long tick every five; the sample point is at 24. The
// centerline stops short of the ruler so the pavement there stays clean.
func WithRuler(crop *image.RGBA, s Sample, zoom int) *image.RGBA {
	out := image.NewRGBA(crop.Bounds())
	draw.Draw(out, out.Bounds(), crop, image.Point{}, draw.Src)

	f := newFrame(s, zoom)
	for _, other := range s.Others {
		drawLine(out, f, other, otherColor)
	}
	drawLine(out, f, s.Line, centerColor)

	for x := range CropPixels {
		blend(out, x, rulerRow, rulerColor, 0.55)
	}
	pxPerMeter := int(math.Round(1 / MetersPerPixel))
	for m := 0; m <= int(CropMeters); m++ {
		x := m * pxPerMeter
		length, width := 8, 1
		if m%5 == 0 {
			length, width = 20, 2
		}
		fillRect(out, x+1, rulerRow+1, width, length, shadowColor)
		fillRect(out, x, rulerRow+1, width, length, rulerColor)
		if m%5 == 0 && m > 0 && m < int(CropMeters) {
			drawNumber(out, x, rulerRow+26, m)
		}
	}
	return out
}

// drawLine draws a centerline on a crop, stopping 4 m short of the ruler row
// on either side so the pavement there stays clean.
func drawLine(out *image.RGBA, f frame, line [][2]float64, c color.RGBA) {
	const gap = 4 / MetersPerPixel
	for i := 1; i < len(line); i++ {
		ax, ay := f.crop(MercatorPixel(line[i-1][0], line[i-1][1], f.zoom))
		bx, by := f.crop(MercatorPixel(line[i][0], line[i][1], f.zoom))
		// Only the part inside the crop is worth walking.
		if max(ax, bx) < 0 || min(ax, bx) > CropPixels || max(ay, by) < 0 || min(ay, by) > CropPixels {
			continue
		}
		steps := int(math.Hypot(bx-ax, by-ay)*2) + 1
		for k := range steps + 1 {
			t := float64(k) / float64(steps)
			x, y := ax+t*(bx-ax), ay+t*(by-ay)
			if math.Abs(y-rulerRow) < gap {
				continue
			}
			blend(out, int(x), int(y), c, 0.8)
		}
	}
}

func blend(img *image.RGBA, x, y int, c color.RGBA, alpha float64) {
	if !image.Pt(x, y).In(img.Bounds()) {
		return
	}
	old := img.RGBAAt(x, y)
	mix := func(a, b uint8) uint8 { return uint8(float64(a)*(1-alpha) + float64(b)*alpha) }
	img.SetRGBA(x, y, color.RGBA{R: mix(old.R, c.R), G: mix(old.G, c.G), B: mix(old.B, c.B), A: 255})
}

func fillRect(img *image.RGBA, x, y, w, h int, c color.RGBA) {
	draw.Draw(img, image.Rect(x, y, x+w, y+h).Intersect(img.Bounds()), image.NewUniform(c), image.Point{}, draw.Src)
}

// digits are 3x5 glyphs, one string of fifteen cells per digit, row by row.
var digits = [10]string{
	"111101101101111", "010110010010111", "111001111100111", "111001111001111", "101101111001001",
	"111100111001111", "111100111101111", "111001001001001", "111101111101111", "111101111001111",
}

// drawNumber draws n centered on x with its top at y, yellow on a dark plate.
func drawNumber(img *image.RGBA, x, y, n int) {
	const scale = 3
	text := strconv.Itoa(n)
	width := len(text)*4*scale - scale
	left := x - width/2
	fillRect(img, left-3, y-3, width+6, 5*scale+6, shadowColor)
	for i, ch := range text {
		glyph := digits[ch-'0']
		for cell, on := range glyph {
			if on == '1' {
				fillRect(img, left+(i*4+cell%3)*scale, y+(cell/3)*scale, scale, scale, rulerColor)
			}
		}
	}
}
