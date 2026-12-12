package streetwidth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/resource"
)

// TestSampleClasses_AreTheMeasuredWidthClasses: compute uses a reading only
// of a road of a class the reader measures (resource.MeasuredWidthClass), so
// the classes drawn are those classes.
func TestSampleClasses_AreTheMeasuredWidthClasses(t *testing.T) {
	for _, class := range SampleClasses {
		if !resource.MeasuredWidthClass(class) {
			t.Errorf("resource.MeasuredWidthClass(%q) = false, want true for a sampled class", class)
		}
	}
	for _, class := range []string{"service", "unclassified", "living_street", "tertiary_link", "trunk", "motorway"} {
		if resource.MeasuredWidthClass(class) {
			t.Errorf("resource.MeasuredWidthClass(%q) = true, want false for a class not sampled", class)
		}
	}
}

// TestDrawCity_Total: a draw of a city's classes together takes the number
// asked for, gives each class about its share of the street length, and
// counts every candidate; a draw by class takes each class's own number;
// and a draw kept to named streets draws from them alone.
func TestDrawCity_Total(t *testing.T) {
	byClass := map[string][]candidate{}
	add := func(class string, n int, length float64) {
		for i := range n {
			id := fmt.Sprintf("%s%03d", class, i)
			byClass[class] = append(byClass[class], candidate{
				ID: id, City: "Testville", Class: class, Lon: float64(i % 20), Lat: float64(i / 20), LengthM: length,
				points: []Point{{Lon: 1}, {Lon: 2}},
			})
		}
	}
	// 30 km residential, 6 km tertiary, 3 km secondary, 1 km primary.
	add("residential", 300, 100)
	add("tertiary", 30, 200)
	add("secondary", 15, 200)
	add("primary", 5, 200)
	// A class nobody samples is no part of either draw.
	add("service", 50, 100)
	others := func(Sample) [][][2]float64 { return nil }

	samples, population, counts := drawCity("Testville", byClass, StreetDraw{Total: 40, Seed: 1, Want: map[string]int{"residential": 1}}, others)
	if len(population) != 350 || len(samples) != 80 {
		t.Fatalf("%d candidates and %d points, want 350 and 80 (two points on each of 40 streets)", len(population), len(samples))
	}
	// 40 streets over 40 km is one a kilometer: 30, 6, 3 and 1.
	want := map[string][2]int{"primary": {5, 1}, "residential": {300, 30}, "secondary": {15, 3}, "tertiary": {30, 6}}
	if len(counts) != len(want) {
		t.Fatalf("counts %+v, want the four sampled classes", counts)
	}
	for i, c := range counts {
		w := want[c.Class]
		if c.Class != SampleClasses[i] || c.City != "Testville" || c.Candidates != w[0] || c.Points != 2*c.Drawn {
			t.Errorf("counts[%d] = %+v, want %d candidates of %s and two points a street", i, c, w[0], SampleClasses[i])
		}
		if c.Drawn < w[1]-1 || c.Drawn > w[1]+1 {
			t.Errorf("%s: drew %d, want %d, its share of the length, give or take one", c.Class, c.Drawn, w[1])
		}
	}

	_, population, counts = drawCity("Testville", byClass, StreetDraw{Seed: 1, Want: map[string]int{"primary": 9, "residential": 7}}, others)
	if len(population) != 305 || len(counts) != 2 || counts[0].Drawn != 5 || counts[1].Drawn != 7 {
		t.Errorf("by class: %d candidates, counts %+v, want every primary street and 7 residential", len(population), counts)
	}
}

// scanNear is the line index's answer found by scanning every
// carriageway's extent.
func scanNear(kept []candidate, s Sample) [][][2]float64 {
	dLat := nearMeters / geo.MetersPerDegreeEquator
	dLon := dLat / math.Cos(s.Lat*math.Pi/180)
	var near [][][2]float64
	for _, c := range kept {
		if c.ID == s.ID || len(c.Line) == 0 {
			continue
		}
		minLon, minLat, maxLon, maxLat := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
		for _, p := range c.Line {
			minLon, maxLon = min(minLon, p[0]), max(maxLon, p[0])
			minLat, maxLat = min(minLat, p[1]), max(maxLat, p[1])
		}
		if minLon <= s.Lon+dLon && maxLon >= s.Lon-dLon && minLat <= s.Lat+dLat && maxLat >= s.Lat-dLat {
			near = append(near, c.Line)
		}
	}
	return near
}

// TestLineIndex_FindsWhatAScanFinds: the index gives the same lines in the
// same order as scanning every carriageway, for streets short and long,
// across cell edges.
func TestLineIndex_FindsWhatAScanFinds(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 7))
	var kept []candidate
	for i := range 400 {
		x, y := -122.3+rng.Float64()*0.05, 37.8+rng.Float64()*0.05
		n := 2 + rng.IntN(6)
		var line [][2]float64
		for range n {
			line = append(line, [2]float64{x, y})
			x += (rng.Float64() - 0.5) * 0.004 * float64(1+i%3*5)
			y += (rng.Float64() - 0.5) * 0.004
		}
		kept = append(kept, candidate{ID: fmt.Sprintf("w%d", i), Line: line})
	}
	kept = append(kept, candidate{ID: "empty"})
	ix := newLineIndex(kept)
	for i := range 2000 {
		s := Sample{ID: kept[i%len(kept)].ID, Lon: -122.31 + rng.Float64()*0.07, Lat: 37.79 + rng.Float64()*0.07}
		got, want := ix.near(s), scanNear(kept, s)
		if len(got) != len(want) {
			t.Fatalf("point %d: %d lines, want %d", i, len(got), len(want))
		}
		for k := range got {
			if &got[k][0] != &want[k][0] {
				t.Fatalf("point %d: line %d differs from the scan's", i, k)
			}
		}
	}
}

// gridCity stores a city of crossing streets: east-west residential streets
// and north-south tertiary ones that share their crossings, a one-way
// secondary pair beside one of them, and a service road no draw takes.
func gridCity(t *testing.T) *db.RootStore {
	t.Helper()
	ctx := context.Background()
	root, _, store := dbtest.OpenCity(t, "gridville-ca", "Gridville, CA", "test")
	if err := store.SaveBoundary(ctx, `{"type":"Polygon","coordinates":[[[-122.1,37.9],[-121.9,37.9],[-121.9,38.1],[-122.1,38.1],[-122.1,37.9]]]}`, "test"); err != nil {
		t.Fatal(err)
	}
	var features []db.Feature
	add := func(tags map[string]string, coords string) {
		n := len(features) + 1
		tags["name"] = fmt.Sprintf("Street %d", n)
		features = append(features, db.Feature{ID: fmt.Sprintf("osm:way:%d", n), Name: tags["name"], Tags: tags,
			GeometryJSON: `{"type":"LineString","coordinates":[` + coords + `]}`, SourceAPI: "overpass"})
	}
	for i := range 6 {
		lat := 38 + 0.0009*float64(i)
		add(map[string]string{"highway": "residential"},
			fmt.Sprintf("[-122.006,%.4f],[-122.003,%.4f],[-122,%.4f],[-121.997,%.4f]", lat, lat, lat, lat))
	}
	for _, lon := range []float64{-122.003, -122} {
		add(map[string]string{"highway": "tertiary", "lanes": "2"},
			fmt.Sprintf("[%.3f,38],[%.3f,38.0009],[%.3f,38.0018],[%.3f,38.0027],[%.3f,38.0036],[%.3f,38.0045]", lon, lon, lon, lon, lon, lon))
	}
	add(map[string]string{"highway": "secondary", "oneway": "yes", "lanes": "2"}, "[-122.006,38.0050],[-121.997,38.0050]")
	add(map[string]string{"highway": "secondary", "oneway": "yes", "lanes": "2"}, "[-121.997,38.0051],[-122.006,38.0051]")
	add(map[string]string{"highway": "service"}, "[-122.002,38.0004],[-122.001,38.0004]")
	if err := store.UpsertFeatures(ctx, "roads", features, []string{"overpass"}); err != nil {
		t.Fatal(err)
	}
	return root
}

// A stored run's review draws its city again and refuses a draw whose
// digest differs from the one the run recorded, so a change to how streets
// are drawn, their points placed or their crops named strands every stored
// run. The digests of a city drawn the way a run draws it are pinned here,
// with the whole of each draw as its samples file has it (the lines beside
// each point among it), so such a change is seen before it ships.
func TestDraw_IsTheDrawStoredRunsRecorded(t *testing.T) {
	ctx := context.Background()
	root := gridCity(t)
	digest := func(samples []Sample) (string, string) {
		var b bytes.Buffer
		if err := WriteSamples(&b, samples); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(b.Bytes())
		return DrawDigest(samples), hex.EncodeToString(sum[:8])
	}
	every, _, err := DrawEvery(ctx, root, "Gridville, CA")
	if err != nil {
		t.Fatal(err)
	}
	d := StreetDraw{Cities: []string{"Gridville, CA"}, Total: 4, Seed: drawSeed, PerSegment: samplePoints, Want: map[string]int{}}
	sample, _, _, err := DrawStreets(ctx, root, d)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name          string
		samples       []Sample
		draw, written string
	}{
		{"every street", every, "1b47754ce3865453", "6e129b32dd8a30d3"},
		{"a sample", sample, "81c702031a108d86", "a6ab8fd54fcfad8e"},
	} {
		draw, written := digest(c.samples)
		if draw != c.draw || written != c.written {
			t.Errorf("%s: draw %s and samples file %s, want %s and %s", c.name, draw, written, c.draw, c.written)
		}
	}
}
