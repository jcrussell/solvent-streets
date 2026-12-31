package streetwidth

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/offlinetest"
)

func TestMain(m *testing.M) { offlinetest.Main(m) }

func TestMercatorPixel(t *testing.T) {
	// Boston City Hall is in tile 20/387833/317313 (zoom/row/column) of the
	// MassGIS service, which serves it.
	x, y := MercatorPixel(-71.0589, 42.3601, 20)
	if col, row := int(x/tileSize), int(y/tileSize); col != 317313 || row != 387833 {
		t.Errorf("tile = column %d row %d, want column 317313 row 387833", col, row)
	}
}

// eastward returns a line running due east from a point in Boston through
// the given distances in meters.
func eastward(meters ...float64) [][2]float64 {
	proj := geo.NewUTMProjector(-71.06, 42.36)
	x0, y0 := proj.ToProjected(-71.06, 42.36)
	line := make([][2]float64, len(meters))
	for i, m := range meters {
		line[i][0], line[i][1] = proj.FromProjected(x0+m, y0)
	}
	return line
}

func TestSamplePoints(t *testing.T) {
	line := eastward(0, 40, 100, 200)
	none := func([2]float64) bool { return false }
	distance := func(p Point) float64 {
		proj := geo.NewUTMProjector(-71.06, 42.36)
		x0, _ := proj.ToProjected(-71.06, 42.36)
		x, _ := proj.ToProjected(p.Lon, p.Lat)
		return x - x0
	}
	at := func(points []Point) []float64 {
		out := make([]float64, len(points))
		for i, p := range points {
			out[i] = math.Round(distance(p)*100) / 100
		}
		return out
	}

	// No junctions: the middle, then 20 m either side of it.
	points, length := SamplePoints(line, none, 3)
	if got := at(points); math.Abs(length-200) > 0.01 || fmt.Sprint(got) != "[100 80 120]" {
		t.Errorf("no junctions: points at %v of %.2f m, want [100 80 120] of 200", got, length)
	}
	// Grid north and true north differ by the meridian convergence, well
	// under a degree here.
	if math.Abs(points[0].Bearing-90) > 1 {
		t.Errorf("bearing = %.2f, want about 90", points[0].Bearing)
	}

	// A junction at 100 m: the first point moves 15 m off it, and the others
	// stay on its side of the junction, where only one more fits 15 m clear
	// of both ends of the stretch.
	junction := func(p [2]float64) bool { return p == line[2] }
	points, _ = SamplePoints(line, junction, 3)
	if got := at(points); fmt.Sprint(got) != "[85 65 45]" && fmt.Sprint(got) != "[115 135 155]" {
		t.Errorf("junction at 100 m: points at %v, want [85 65 45] or [115 135 155]", got)
	}

	// 25 m between junctions leaves no point 15 m from both.
	if points, _ := SamplePoints(eastward(0, 25), none, 3); len(points) != 0 {
		t.Errorf("a 25 m line has %d sample points, want none", len(points))
	}
	// 50 m leaves a 20 m clear stretch: the middle and nothing 20 m from it.
	if points, _ := SamplePoints(eastward(0, 50), none, 3); len(points) != 1 {
		t.Errorf("a 50 m line has %d sample points, want 1", len(points))
	}
}

func TestAlongPoints(t *testing.T) {
	line := eastward(0, 100, 130, 250)
	distance := func(p Point) float64 {
		proj := geo.NewUTMProjector(-71.06, 42.36)
		x0, _ := proj.ToProjected(-71.06, 42.36)
		x, _ := proj.ToProjected(p.Lon, p.Lat)
		return math.Round((x-x0)*100) / 100
	}
	// Junctions at 100 m and 130 m. The first stretch clears from 15 to 85 m
	// and holds three points 30 m apart, centered; the 30 m between the
	// junctions holds one, at its middle; the last, 145 to 235 m, holds four.
	junction := func(p [2]float64) bool { return p == line[1] || p == line[2] }
	var got []float64
	for _, p := range AlongPoints(line, junction, 30) {
		got = append(got, distance(p))
	}
	if want := "[20 50 80 115 145 175 205 235]"; fmt.Sprint(got) != want {
		t.Errorf("points at %v, want %s", got, want)
	}
	if points := AlongPoints(eastward(0, 25), junction, 30); len(points) != 0 {
		t.Errorf("a 25 m line has %d points, want none", len(points))
	}
}

func TestDraw(t *testing.T) {
	var cands []Sample
	for i := range 400 {
		cands = append(cands, Sample{
			ID: fmt.Sprintf("w%03d", i), Lon: float64(i % 20), Lat: float64(i / 20), LengthM: 100,
		})
	}
	// One segment as long as all the others together is drawn in about half
	// the seeds' first picks; here it only has to be drawn at all.
	cands = append(cands, Sample{ID: "long", Lon: 10, Lat: 10, LengthM: 40000})

	got := Draw(cands, 10, 7)
	if len(got) != 10 {
		t.Fatalf("drew %d, want 10", len(got))
	}
	seen := map[string]bool{}
	for _, s := range got {
		if seen[s.ID] {
			t.Errorf("%s drawn twice", s.ID)
		}
		seen[s.ID] = true
	}
	if !seen["long"] {
		t.Error("the segment holding half the length was not drawn")
	}
	again := Draw(cands, 10, 7)
	for i := range got {
		if got[i].ID != again[i].ID {
			t.Fatalf("same seed drew %s then %s at %d", got[i].ID, again[i].ID, i)
		}
	}
}

// stripeTiles serves imagery of one white street on black: every pixel
// within half of width meters of the line through (lon, lat) on the given
// bearing.
func stripeTiles(lon, lat, bearing, width float64) TileFetcher {
	proj := geo.NewUTMProjector(lon, lat)
	x0, y0 := proj.ToProjected(lon, lat)
	sin, cos := math.Sincos(bearing * math.Pi / 180)
	return func(_ context.Context, z, tx, ty int) (image.Image, error) {
		img := image.NewRGBA(image.Rect(0, 0, tileSize, tileSize))
		n := float64(tileSize) * math.Exp2(float64(z))
		for py := range tileSize {
			for px := range tileSize {
				mx, my := float64(tx*tileSize+px)+0.5, float64(ty*tileSize+py)+0.5
				pLon := mx/n*360 - 180
				pLat := math.Atan(math.Sinh(math.Pi*(1-2*my/n))) * 180 / math.Pi
				x, y := proj.ToProjected(pLon, pLat)
				c := color.RGBA{A: 255}
				// Distance from the street's axis: the offset's component
				// to the right of the bearing.
				if math.Abs((x-x0)*cos-(y-y0)*sin) < width/2 {
					c = color.RGBA{R: 255, G: 255, B: 255, A: 255}
				}
				img.SetRGBA(px, py, c)
			}
		}
		return img, nil
	}
}

// TestRenderScale is the check the calibration rests on: a street of known
// width, on any bearing, reads that width on the ruler row, centered at 24 m.
func TestRenderScale(t *testing.T) {
	const width = 9.0
	for _, bearing := range []float64{0, 37, 90, 211} {
		s := Sample{Crop: "t", Lon: -71.0589, Lat: 42.3601, Bearing: bearing}
		crop, err := Render(t.Context(), stripeTiles(s.Lon, s.Lat, bearing, width), 20, s)
		if err != nil {
			t.Fatal(err)
		}
		first, last := -1, -1
		for x := range CropPixels {
			if crop.RGBAAt(x, rulerRow).R > 127 {
				if first < 0 {
					first = x
				}
				last = x
			}
		}
		left, right := float64(first)*MetersPerPixel, float64(last+1)*MetersPerPixel
		// The source pixel is 0.11 m, so an edge is known to about that.
		if math.Abs(right-left-width) > 0.15 || math.Abs((left+right)/2-CropMeters/2) > 0.1 {
			t.Errorf("bearing %v: street reads %.2f to %.2f m (%.2f wide), want %.1f wide centered on %.0f",
				bearing, left, right, right-left, width, CropMeters/2)
		}
		// The ruler and a read curb draw without disturbing the size, the
		// curb where it was read.
		ruled := WithRuler(crop, s, 20)
		drawCurb(ruled, left, rulerColor)
		if ruled.Bounds() != crop.Bounds() {
			t.Errorf("ruled crop is %v, want %v", ruled.Bounds(), crop.Bounds())
		}
		if got := ruled.RGBAAt(first, 10); got != rulerColor {
			t.Errorf("bearing %v: curb pixel = %v, want %v", bearing, got, rulerColor)
		}
	}
}

func TestSamplesRoundTrip(t *testing.T) {
	in := []Sample{{
		Crop: "c001", ID: "osm:way:1", City: "Boston, MA", Class: "residential", Name: `Kemp "K" Street`,
		Lon: -71.0589123, Lat: 42.3601456, Bearing: 123.456, LengthM: 88.5,
		WidthTag: "12.5", Lanes: "1", Oneway: "yes", Source: "massgis", InferWidthM: 12.5,
		Line:   [][2]float64{{-71.0590001, 42.3600002}, {-71.0588003, 42.3602004}},
		Others: [][][2]float64{{{-71.0591, 42.3601}, {-71.0589, 42.3603}}, {{-71.0592, 42.36}, {-71.0593, 42.3601}}},
		Tags:   `{"highway":"residential","name":"Kemp, Street"}`,
	}}
	var buf bytes.Buffer
	if err := WriteSamples(&buf, in); err != nil {
		t.Fatal(err)
	}
	out, err := ReadSamples(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || fmt.Sprint(out[0]) != fmt.Sprint(in[0]) {
		t.Errorf("round trip:\n got %v\nwant %v", out, in)
	}
}

// A source a run reads is false color, and names itself and its flights in
// true color.
func TestSources(t *testing.T) {
	for key, src := range Sources {
		if src.ExportURL == "" || src.CatalogWhere == "" || src.Zoom == 0 || src.License == "" || src.Name == "" {
			t.Errorf("source %s is incomplete: %+v", key, src)
		}
	}
	for _, key := range []string{ReaderSource, FallbackSource} {
		src := Sources[key]
		if !strings.HasPrefix(src.ExportParams, "&bandIds=3,0,1") || src.Cite == "" {
			t.Errorf("source %s: %+v, want color infrared and a citation", key, src)
		}
		if trueColor, ok := Sources[src.TrueColor]; !ok || strings.Contains(trueColor.ExportParams, "bandIds=3") || trueColor.ExportURL != src.ExportURL {
			t.Errorf("source %s: true color %q is not the same service in true color", key, src.TrueColor)
		}
	}
}

func TestWritePopulation(t *testing.T) {
	var b strings.Builder
	err := WritePopulation(&b, []Candidate{
		{ID: "osm:way:1", City: "Livermore, CA", Class: "residential", Name: "A, Street", LengthM: 120.04,
			Oneway: "yes", InferWidthM: 5.5, Junctions: 2, Lon: -121.7, Lat: 37.68, Drawn: true},
		{ID: "osm:way:2", City: "Livermore, CA", Class: "primary", LengthM: 80},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "id,city,class,name,length_m,lanes,oneway,width_tag,infer_width_m,junctions,lon,lat,drawn\n" +
		"osm:way:1,\"Livermore, CA\",residential,\"A, Street\",120.0,,yes,,5.50,2,-121.7000000,37.6800000,1\n" +
		"osm:way:2,\"Livermore, CA\",primary,,80.0,,,,0.00,0,0.0000000,0.0000000,0\n"
	if got := b.String(); got != want {
		t.Errorf("WritePopulation:\n got %q\nwant %q", got, want)
	}
}
