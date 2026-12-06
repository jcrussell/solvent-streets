package streetwidth

import (
	"image"
	"image/color"
	"math"
	"math/rand/v2"
	"testing"
)

// bilinear samples m at the fractional pixel-center position (x, y).
func bilinear(m *image.RGBA, x, y float64) color.RGBA {
	x0, y0 := math.Floor(x), math.Floor(y)
	fx, fy := x-x0, y-y0
	b := m.Bounds()
	at := func(dx, dy int) color.RGBA {
		px := min(max(int(x0)+dx, b.Min.X), b.Max.X-1)
		py := min(max(int(y0)+dy, b.Min.Y), b.Max.Y-1)
		return m.RGBAAt(px, py)
	}
	c00, c10, c01, c11 := at(0, 0), at(1, 0), at(0, 1), at(1, 1)
	mix := func(a, b, c, d uint8) uint8 {
		top := float64(a)*(1-fx) + float64(b)*fx
		bot := float64(c)*(1-fx) + float64(d)*fx
		return uint8(math.Round(top*(1-fy) + bot*fy))
	}
	return color.RGBA{
		R: mix(c00.R, c10.R, c01.R, c11.R),
		G: mix(c00.G, c10.G, c01.G, c11.G),
		B: mix(c00.B, c10.B, c01.B, c11.B),
		A: 255,
	}
}

// resample gives, pixel for pixel, what sampling the mosaic one pixel at a
// time through its accessors gives: at the mosaic's edges too, where a
// crop's corner looks past them.
func TestResample_IsBilinearPixelForPixel(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 0))
	mosaic := image.NewRGBA(image.Rect(512, 768, 512+3*tileSize, 768+3*tileSize))
	for i := range mosaic.Pix {
		mosaic.Pix[i] = uint8(rng.IntN(256))
	}
	// A crop turned 33 degrees whose corners reach past the mosaic.
	c, s := math.Cos(33*math.Pi/180), math.Sin(33*math.Pi/180)
	const scale = 0.9
	f := frame{ox: 512 + 40, oy: 768 + 380, ax: scale * c, ay: scale * s, bx: -scale * s, by: scale * c}
	got := resample(mosaic, f)
	for py := range CropPixels {
		for px := range CropPixels {
			x, y := f.merc(float64(px)+0.5, float64(py)+0.5)
			if want := bilinear(mosaic, x-0.5, y-0.5); got.RGBAAt(px, py) != want {
				t.Fatalf("pixel %d,%d = %v, want %v", px, py, got.RGBAAt(px, py), want)
			}
		}
	}
}
