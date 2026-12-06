package streetwidth

import (
	"context"
	"image"
	"image/color"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/geo"
)

// northward returns a line running due north through the point east meters
// east of a point in Boston, from south meters below it to north above.
func northward(east, south, north float64) [][2]float64 {
	proj := geo.NewUTMProjector(-71.06, 42.36)
	x0, y0 := proj.ToProjected(-71.06, 42.36)
	var line [][2]float64
	for _, m := range []float64{-south, north} {
		lon, lat := proj.FromProjected(x0+east, y0+m)
		line = append(line, [2]float64{lon, lat})
	}
	return line
}

// halfTiles paints tiles one color within east meters east of the point
// lon, lat's meridian line and another color beyond: a crop of a line
// running north through the point has the edge between them at 24 m plus
// east on its ruler.
func halfTiles(lon, lat, east float64, left, rest color.RGBA) TileFetcher {
	proj := geo.NewUTMProjector(lon, lat)
	x0, _ := proj.ToProjected(lon, lat)
	return func(_ context.Context, z, tx, ty int) (image.Image, error) {
		img := image.NewRGBA(image.Rect(0, 0, tileSize, tileSize))
		n := float64(tileSize) * math.Exp2(float64(z))
		for py := range tileSize {
			for px := range tileSize {
				mx, my := float64(tx*tileSize+px)+0.5, float64(ty*tileSize+py)+0.5
				x, _ := proj.ToProjected(mx/n*360-180, math.Atan(math.Sinh(math.Pi*(1-2*my/n)))*180/math.Pi)
				c := rest
				if x-x0 < east {
					c = left
				}
				img.SetRGBA(px, py, c)
			}
		}
		return img, nil
	}
}

func TestMakeProfile(t *testing.T) {
	// Imagery whose left 10 m of the crop is one color and the rest another.
	left, rest := color.RGBA{R: 200, G: 40, B: 60, A: 255}, color.RGBA{R: 90, G: 120, B: 130, A: 255}
	s := Sample{
		Lon: -71.06, Lat: 42.36,
		Line: northward(0, 100, 100),
		Others: [][][2]float64{
			northward(6, 100, 100), // the opposite roadway, 6 m east
			eastward(-100, 100),    // a side street across the crop
		},
	}
	p, err := MakeProfile(context.Background(), halfTiles(s.Lon, s.Lat, -14, left, rest), 20, s)
	if err != nil {
		t.Fatal(err)
	}
	// The cells a quarter meter clear of the edge either side: a cell at
	// the edge itself is a blend, the imagery's pixels being about 0.1 m.
	if got := p.Cells[0][38]; got != [3]uint8{200, 40, 60} {
		t.Errorf("cell at 9.5 m = %v, want the left color", got)
	}
	if got := p.Cells[47][41]; got != [3]uint8{90, 120, 130} {
		t.Errorf("cell at 10.25 m = %v, want the other color", got)
	}
	for _, tr := range []int{0, 24, 47} {
		if math.Abs(p.LineM[tr]-24) > 0.05 {
			t.Errorf("transect %d: line at %.2f m, want 24", tr, p.LineM[tr])
		}
		// UTM grid north is not quite true north in Boston, so the parallel
		// line is 6 m away to within a few centimeters.
		if len(p.OthersM[tr]) != 1 || math.Abs(p.OthersM[tr][0]-30) > 0.1 {
			t.Errorf("transect %d: other roadways at %v, want one at 30 (the side street does not count)", tr, p.OthersM[tr])
		}
	}
}

func TestMakeProfile_LineLeavesCrop(t *testing.T) {
	// The street ends 10 m north of the sample point: the transects beyond
	// have no line.
	s := Sample{Lon: -71.06, Lat: 42.36, Line: northward(0, 100, 10)}
	gray := color.RGBA{R: 100, G: 100, B: 100, A: 255}
	p, err := MakeProfile(context.Background(), halfTiles(s.Lon, s.Lat, 0, gray, gray), 20, s)
	if err != nil {
		t.Fatal(err)
	}
	if !math.IsNaN(p.LineM[0]) {
		t.Errorf("top transect: line at %.2f m, want none", p.LineM[0])
	}
	if math.Abs(p.LineM[47]-24) > 0.05 {
		t.Errorf("bottom transect: line at %.2f m, want 24", p.LineM[47])
	}
}

// A cell's color taken at ten places is what the mean of the hundred
// pixels a person's crop has of it comes to, to a few levels of 255 at the
// harshest: the reader was fitted on the hundred.
func TestCellMean_IsTheCropsMeanToALevel(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 0))
	s := Sample{Lon: -122.25, Lat: 37.77, Bearing: 33}
	// Imagery like the service's: 0.6 m ground pixels drawn three tile
	// pixels to a side, each a random gray.
	tx0, ty0, tx1, ty1 := CropTiles(s, 19)
	mosaic := image.NewRGBA(image.Rect(tx0*tileSize, ty0*tileSize, (tx1+1)*tileSize, (ty1+1)*tileSize))
	b := mosaic.Bounds()
	coarse := map[[2]int]uint8{}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			k := [2]int{x / 3, y / 3}
			if _, ok := coarse[k]; !ok {
				coarse[k] = uint8(rng.IntN(256))
			}
			v := coarse[k]
			mosaic.SetRGBA(x, y, color.RGBA{R: v, G: v, B: v, A: 255})
		}
	}
	f := newFrame(s, 19)
	crop := resample(mosaic, f)
	const down, across = CropPixels / ProfileTransects, CropPixels / ProfileCells
	worst, total := 0.0, 0.0
	for tr := range ProfileTransects {
		for c := range ProfileCells {
			sum := 0.0
			for y := tr * down; y < (tr+1)*down; y++ {
				for x := c * across; x < (c+1)*across; x++ {
					sum += float64(crop.RGBAAt(x, y).R)
				}
			}
			d := math.Abs(float64(cellMean(mosaic, f, tr, c)[0]) - sum/(down*across))
			worst, total = max(worst, d), total+d
		}
	}
	// Random grays from 0 to 255 are far harsher than imagery, where
	// neighbors are alike and no cell is more than a level off.
	if mean := total / (ProfileTransects * ProfileCells); worst > 6 || mean > 1.5 {
		t.Errorf("cells are %.2f levels from the crop's mean on average and %.1f at worst; want under 1.5 and 6", mean, worst)
	}
}

func TestCachedTiles_Missing(t *testing.T) {
	fetch := CachedTiles(t.TempDir())
	if _, err := fetch(context.Background(), 19, 1, 2); err == nil {
		t.Error("a tile that is not in the cache: got no error")
	}
}
