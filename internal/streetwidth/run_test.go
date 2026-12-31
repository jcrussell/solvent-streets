package streetwidth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
	"github.com/jcrussell/solvent-streets/internal/fsutil"
)

// imagery is an imagery service of gray pictures: a catalog of one flight
// over everything and an export service. Its fields switch faults on.
type imagery struct {
	srv        *httptest.Server
	exports    atomic.Int64
	failExport atomic.Bool // every export is refused
	noRasters  atomic.Bool // the catalog holds nothing
	badCatalog atomic.Bool // the catalog answers with something that is no catalog
	halfFlown  atomic.Bool // the one flight stops halfway along the test city's streets
	coarse     atomic.Bool // the one flight is of 1 m
}

func newImagery(t *testing.T) *imagery {
	t.Helper()
	im := &imagery{}
	im.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/query") {
			if im.noRasters.Load() {
				fmt.Fprint(w, `{"features":[]}`)
				return
			}
			if im.badCatalog.Load() {
				fmt.Fprint(w, `<html>maintenance</html>`)
				return
			}
			east := "-121"
			if im.halfFlown.Load() {
				east = "-122.002"
			}
			pixel := "060"
			if im.coarse.Load() {
				pixel = "1"
			}
			fmt.Fprintf(w, `{"features":[{"attributes":{"Name":"m_3812201_ne_10_%s_20240520"},
				"geometry":{"rings":[[[-123,37],[-123,39],[%s,39],[%s,37],[-123,37]]]}}]}`, pixel, east, east)
			return
		}
		im.exports.Add(1)
		if im.failExport.Load() {
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		var wpx, hpx int
		if _, err := fmt.Sscanf(r.URL.Query().Get("size"), "%d,%d", &wpx, &hpx); err != nil {
			t.Errorf("size: %v", err)
		}
		img := image.NewGray(image.Rect(0, 0, wpx, hpx))
		for i := range img.Pix {
			img.Pix[i] = 120
		}
		if err := jpeg.Encode(w, img, nil); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(im.srv.Close)
	return im
}

func (im *imagery) source() runSource {
	return runSource{ReaderSource, Source{Name: "test", ExportURL: im.srv.URL + "/exportImage", CatalogWhere: "1=1", Cite: "USDA NAIP color infrared", Zoom: 19}}
}

// testCity stores a city of streets east-west streets, 350 m long and 55 m
// apart, inside its boundary, and returns the database.
func testCity(t *testing.T, streets int) *db.RootStore {
	t.Helper()
	ctx := context.Background()
	root, _, store := dbtest.OpenCity(t, "testville-ca", "Testville, CA", "test")
	if err := store.SaveBoundary(ctx, `{"type":"Polygon","coordinates":[[[-122.1,37.9],[-121.9,37.9],[-121.9,38.4],[-122.1,38.4],[-122.1,37.9]]]}`, "test"); err != nil {
		t.Fatal(err)
	}
	features := make([]db.Feature, streets)
	for i := range features {
		lat := 38 + 0.0005*float64(i)
		features[i] = db.Feature{ID: fmt.Sprintf("osm:way:%d", i+1), Name: fmt.Sprintf("Street %d", i+1),
			Tags:         map[string]string{"highway": "residential", "name": fmt.Sprintf("Street %d", i+1)},
			GeometryJSON: fmt.Sprintf(`{"type":"LineString","coordinates":[[-122.004,%.4f],[-122,%.4f]]}`, lat, lat),
			SourceAPI:    "overpass"}
	}
	if err := store.UpsertFeatures(ctx, "roads", features, []string{"overpass"}); err != nil {
		t.Fatal(err)
	}
	return root
}

func testRun(t *testing.T, root *db.RootStore, im *imagery) *Run {
	t.Helper()
	wait := exportRetryWait
	exportRetryWait = time.Millisecond
	t.Cleanup(func() { exportRetryWait = wait })
	model, err := LoadModel("")
	if err != nil {
		t.Fatal(err)
	}
	return &Run{Layout: Layout{Dir: t.TempDir(), Run: "trial"}, DB: root, Client: im.srv.Client(), Model: model,
		Revision: "abc123", streets: 5, Fetchers: 2, StopAfter: 2, sources: []runSource{im.source()},
		freeBytes: func(string) (uint64, error) { return 1 << 40, nil }}
}

var testville = []City{{Name: "Testville, CA", Slug: "testville-ca"}}

// A city is read once: its width file and its row are written, with the
// source an import stores it under, and the next run passes it over without
// asking the service for anything.
func TestMeasure_ACityIsDoneOnce(t *testing.T) {
	im := newImagery(t)
	run := testRun(t, testCity(t, 6), im)
	rows, err := run.Measure(context.Background(), testville)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Status != StatusDone || rows[0].Mode != ModeFull || rows[0].CandidateWays != 6 || rows[0].Streets != 6 {
		t.Fatalf("rows = %+v, want one done city read in full with 6 streets", rows)
	}
	r := rows[0]
	if r.FlownTo != "2024-05-20" || r.Observed != "2024-05-20" || r.ResolutionM != "0.60" || r.CoveredPct != 100 {
		t.Errorf("flights = %q %q %q %d%%, want 2024-05-20 at 0.60 m over all of it", r.FlownTo, r.Observed, r.ResolutionM, r.CoveredPct)
	}
	if want := "pvmt abc123 reader " + run.Model.SHA + " on every street, a point every 30 m; USDA NAIP color infrared, 0.60 m, flown 2024-05-20 to 2024-05-20"; r.Source != want {
		t.Errorf("source = %q, want %q", r.Source, want)
	}
	if !exists(run.Layout.Widths("testville-ca")) {
		t.Error("no width file")
	}
	if entries, _ := os.ReadDir(run.Layout.Work("testville-ca")); len(entries) == 0 {
		t.Error("the work directory keeps nothing")
	}
	if _, err := os.Stat(run.Layout.Work("testville-ca") + "/grid"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the grid was kept (stat: %v)", err)
	}
	table, err := ReadTable(run.Layout.Table())
	if err != nil || len(table) != 1 || table[0] != r {
		t.Errorf("table = %+v, %v; want the row returned", table, err)
	}

	asked := im.exports.Load()
	again, err := run.Measure(context.Background(), testville)
	if err != nil || len(again) != 0 || im.exports.Load() != asked {
		t.Errorf("second run: %d rows, %v, %d more exports; want the city passed over", len(again), err, im.exports.Load()-asked)
	}
}

// A city whose fetch fails is recorded with the reason, and the next run
// tries it again.
func TestMeasure_AFailedFetchIsTriedAgain(t *testing.T) {
	im := newImagery(t)
	im.failExport.Store(true)
	run := testRun(t, testCity(t, 6), im)
	rows, err := run.Measure(context.Background(), testville)
	if err != nil || len(rows) != 1 || rows[0].Status != StatusFailedFetch || rows[0].Reason == "" {
		t.Fatalf("rows = %+v, %v; want one failed_fetch city with a reason", rows, err)
	}
	if exists(run.Layout.Widths("testville-ca")) {
		t.Error("a width file was written for a city that failed")
	}
	im.failExport.Store(false)
	rows, err = run.Measure(context.Background(), testville)
	if err != nil || len(rows) != 1 || rows[0].Status != StatusDone {
		t.Fatalf("second run: rows = %+v, %v; want the city done", rows, err)
	}
	if table, _ := ReadTable(run.Layout.Table()); len(table) != 1 || table[0].Status != StatusDone {
		t.Errorf("table = %+v, want the one row replaced", table)
	}
}

// Cities failing on the service one after another stop the run: that is the
// service, and the cities after would fail the same way.
func TestMeasure_StopsWhenTheServiceKeepsFailing(t *testing.T) {
	im := newImagery(t)
	im.failExport.Store(true)
	run := testRun(t, testCity(t, 6), im)
	cities := []City{testville[0], testville[0], testville[0]}
	rows, err := run.Measure(context.Background(), cities)
	if !errors.Is(err, ErrServiceDown) || len(rows) != 2 {
		t.Errorf("%d rows, err %v; want the run stopped after 2 cities", len(rows), err)
	}
}

// Cities failing on the second service alone do not stop the run: the first
// answers, and may cover the cities after them.
func TestMeasure_GoesOnWhenTheSecondServiceKeepsFailing(t *testing.T) {
	for name, fail := range map[string]func(*imagery){
		"catalog": func(im *imagery) { im.badCatalog.Store(true) },
		"fetch":   func(im *imagery) { im.failExport.Store(true) },
	} {
		t.Run(name, func(t *testing.T) {
			first, second := newImagery(t), newImagery(t)
			first.noRasters.Store(true)
			fail(second)
			run := testRun(t, testCity(t, 6), first)
			fallback := second.source()
			fallback.name = FallbackSource
			run.sources = append(run.sources, fallback)
			cities := []City{testville[0], testville[0], testville[0]}
			rows, err := run.Measure(context.Background(), cities)
			if err != nil || len(rows) != 3 {
				t.Fatalf("%d rows, err %v; want all 3 cities tried", len(rows), err)
			}
			for _, r := range rows {
				if !Failed(r.Status) {
					t.Errorf("status %q, want the city recorded as failed", r.Status)
				}
			}
		})
	}
}

// A city the service has no imagery of is recorded as such and is not a
// failure of the service.
func TestMeasure_NoImagery(t *testing.T) {
	im := newImagery(t)
	im.noRasters.Store(true)
	run := testRun(t, testCity(t, 6), im)
	run.StopAfter = 1
	rows, err := run.Measure(context.Background(), testville)
	if err != nil || len(rows) != 1 || rows[0].Status != StatusNoImagery || rows[0].CoveredPct != 0 {
		t.Errorf("rows = %+v, %v; want one city without imagery", rows, err)
	}
	if im.exports.Load() != 0 {
		t.Errorf("%d exports asked for of a city with no imagery", im.exports.Load())
	}
}

// A city the first service does not cover is read on the second, and its
// row, its source and its tiles say so.
func TestMeasure_FallsBackToTheSecondService(t *testing.T) {
	for _, tt := range []struct {
		name          string
		first, second func(*imagery)
		status        string
		imagery       string
		covered       int
		firstExports  bool
	}{
		{name: "first covers", status: StatusDone, imagery: ReaderSource, covered: 100, firstExports: true},
		{name: "first has none", first: func(im *imagery) { im.noRasters.Store(true) }, status: StatusDone, imagery: FallbackSource, covered: 100},
		{name: "first covers part", first: func(im *imagery) { im.halfFlown.Store(true) }, status: StatusDone, imagery: FallbackSource, covered: 100},
		{name: "neither has any", first: func(im *imagery) { im.noRasters.Store(true) }, second: func(im *imagery) { im.noRasters.Store(true) }, status: StatusNoImagery},
		{name: "second too coarse", first: func(im *imagery) { im.noRasters.Store(true) }, second: func(im *imagery) { im.coarse.Store(true) }, status: StatusNoImagery},
		{name: "second fails", first: func(im *imagery) { im.noRasters.Store(true) }, second: func(im *imagery) { im.badCatalog.Store(true) }, status: StatusFailedCoverage},
	} {
		t.Run(tt.name, func(t *testing.T) {
			first, second := newImagery(t), newImagery(t)
			if tt.first != nil {
				tt.first(first)
			}
			if tt.second != nil {
				tt.second(second)
			}
			run := testRun(t, testCity(t, 6), first)
			fallback := second.source()
			fallback.name, fallback.Cite, fallback.CoarsestM = FallbackSource, "the other NAIP", 0.6
			run.sources = append(run.sources, fallback)
			rows, err := run.Measure(context.Background(), testville)
			if err != nil || len(rows) != 1 {
				t.Fatalf("rows = %+v, %v", rows, err)
			}
			r := rows[0]
			if r.Status != tt.status {
				t.Fatalf("status %q (%s), want %q", r.Status, r.Reason, tt.status)
			}
			if (first.exports.Load() > 0) != tt.firstExports || (second.exports.Load() > 0) != (tt.imagery == FallbackSource) {
				t.Errorf("%d and %d exports asked of the two services", first.exports.Load(), second.exports.Load())
			}
			if tt.status == StatusFailedCoverage {
				return
			}
			if r.Imagery != tt.imagery || r.CoveredPct != tt.covered {
				t.Errorf("imagery %q over %d%%, want %q over %d%%", r.Imagery, r.CoveredPct, tt.imagery, tt.covered)
			}
			if tt.imagery != FallbackSource {
				return
			}
			if !strings.Contains(r.Source, "; the other NAIP, 0.60 m, flown") {
				t.Errorf("source = %q, want it to name the second service", r.Source)
			}
			if _, err := os.Stat(run.Layout.TileCache(FallbackSource)); err != nil {
				t.Errorf("the second service's tiles: %v", err)
			}
			if _, err := os.Stat(run.Layout.TileCache(ReaderSource)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the first service's cache: %v, want none", err)
			}
		})
	}
}

// A run stops before a city when the disk is nearly full.
func TestMeasure_StopsOnAFullDisk(t *testing.T) {
	im := newImagery(t)
	run := testRun(t, testCity(t, 6), im)
	run.freeBytes = func(string) (uint64, error) { return 1 << 30, nil }
	rows, err := run.Measure(context.Background(), testville)
	if err == nil || len(rows) != 0 || !strings.Contains(err.Error(), "free disk") {
		t.Errorf("%d rows, err %v; want the run stopped for the disk", len(rows), err)
	}
}

// A city of fullUnderWays streets or more is read by a sample: the points
// of the sample's streets are read, the other streets' are the incidental ones, and
// the widths are written against the sample's own population.
func TestDraw_SplitsASampledCity(t *testing.T) {
	im := newImagery(t)
	run := testRun(t, testCity(t, fullUnderWays), im)
	var row CityRow
	work := t.TempDir()
	points, incidental, population, err := run.draw(context.Background(), testville[0], work, &row)
	if err != nil {
		t.Fatal(err)
	}
	if row.Mode != ModeSample || row.CandidateWays != fullUnderWays || len(population) != fullUnderWays {
		t.Fatalf("mode %q, %d ways, population %d; want a sampled city of %d", row.Mode, row.CandidateWays, len(population), fullUnderWays)
	}
	sampled := map[string]bool{}
	for _, s := range points {
		sampled[s.ID] = true
	}
	if len(sampled) != run.streets || row.Points != len(points) {
		t.Errorf("%d streets in the points and %d points in the row; want %d streets and %d points", len(sampled), row.Points, run.streets, len(points))
	}
	rest := map[string]bool{}
	for _, s := range incidental {
		if sampled[s.ID] {
			t.Fatalf("street %s is in the sample and in the incidental", s.ID)
		}
		rest[s.ID] = true
	}
	if len(rest) != fullUnderWays-run.streets {
		t.Errorf("%d incidental streets, want the other %d", len(rest), fullUnderWays-run.streets)
	}
	if !exists(work+"/along.csv") || exists(work+"/all.csv") {
		t.Error("want the sample's points kept and the draw of every street removed")
	}
	// The same city read in full: every street's points, and no incidental.
	run.Full = true
	row = CityRow{}
	points, incidental, population, err = run.draw(context.Background(), testville[0], t.TempDir(), &row)
	if err != nil {
		t.Fatal(err)
	}
	streets := map[string]bool{}
	for _, s := range points {
		streets[s.ID] = true
	}
	if row.Mode != ModeFull || len(streets) != fullUnderWays || len(incidental) != 0 || len(population) != fullUnderWays {
		t.Errorf("--full: mode %q, %d streets in the points, %d incidental points; want every one of %d streets read", row.Mode, len(streets), len(incidental), fullUnderWays)
	}
}

// TestTable_BeforeV060: a status table written before v0.6.0 was tagged
// names the incidental columns harvested and harvest_points and spells its
// statuses and modes with hyphens, and is read as if it were written now.
func TestTable_BeforeV060(t *testing.T) {
	path := t.TempDir() + "/status.tsv"
	table := strings.Join(tableHeaderOld, "\t") + "\n" +
		"a-ca\tA, CA\tsample-along\t500\t120\t110\t40\t900\t2000\t100\t2024-05-01\t2024-05-02\t0.30\tdone\t\tabc\tdef\tsrc\t2024-05-02\n"
	for old, now := range map[string]string{"no-imagery": StatusNoImagery, "held-partly-covered": StatusHeld,
		"failed-draw": StatusFailedDraw, "failed-coverage": StatusFailedCoverage, "failed-fetch": StatusFailedFetch, "failed-read": StatusFailedRead} {
		table += now + "\t\t\t\t\t\t\t\t\t\t\t\t\t" + old + "\treason\tabc\tdef\t\t\n"
	}
	if err := os.WriteFile(path, []byte(table), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadTable(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 7 || got[0].Incidental != 40 || got[0].IncidentalPoints != 2000 || got[0].Mode != ModeSample || got[0].Status != StatusDone || got[0].Imagery != ReaderSource {
		t.Fatalf("read %+v, want first a sampled row with 40 incidental streets and 2000 incidental points", got)
	}
	for _, r := range got[1:] {
		if r.Status != r.Slug {
			t.Errorf("status %q read as %q, want %q", r.Slug, r.Status, r.Slug)
		}
	}
}

// A table written before a run named its imagery is of the USDA service's.
func TestTable_BeforeTheImageryColumn(t *testing.T) {
	path := t.TempDir() + "/status.tsv"
	table := strings.Join(tableHeaderNoImagery, "\t") + "\n" +
		"a-ca\tA, CA\tfull\t5\t5\t5\t0\t9\t0\t100\t2024-05-01\t2024-05-02\t0.30\tdone\t\tabc\tdef\tsrc\t2024-05-02\n"
	if err := os.WriteFile(path, []byte(table), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadTable(path)
	if err != nil || len(got) != 1 || got[0].Observed != "2024-05-02" || got[0].Imagery != ReaderSource {
		t.Errorf("read %+v, %v; want one row of %s", got, err, ReaderSource)
	}
}

func TestTable_RoundTrip(t *testing.T) {
	path := t.TempDir() + "/status.tsv"
	rows := []CityRow{
		{Slug: "a-ca", Name: "A, CA", Mode: ModeSample, CandidateWays: 500, Streets: 120, StreetsRead: 110, Incidental: 40, Points: 900,
			IncidentalPoints: 2000, CoveredPct: 100, FlownFrom: "2024-05-01", FlownTo: "2024-05-02", ResolutionM: "0.30+0.60",
			Status: StatusDone, Revision: "abc", ModelSHA: "def", Source: "a source; with, punctuation", Observed: "2024-05-02", Imagery: FallbackSource},
		{Slug: "b-ca", Name: "B, CA", Status: StatusFailedDraw, Reason: "a reason\twith a tab\nand a line", Revision: "abc", ModelSHA: "def"},
	}
	if err := WriteTable(path, rows); err != nil {
		t.Fatal(err)
	}
	got, err := ReadTable(path)
	if err != nil {
		t.Fatal(err)
	}
	rows[1].Reason = "a reason with a tab and a line"
	if len(got) != 2 || got[0] != rows[0] || got[1] != rows[1] {
		t.Errorf("read back %+v, want %+v", got, rows)
	}
	if err := putRow(path, CityRow{Slug: "b-ca", Name: "B, CA", Status: StatusNoImagery}); err != nil {
		t.Fatal(err)
	}
	if got, _ := ReadTable(path); len(got) != 2 || got[1].Status != StatusNoImagery {
		t.Errorf("after putRow: %+v, want b-ca's row replaced", got)
	}
}

// A run stopped while a city is being read records nothing of it, so the
// next run reads it whole: a width file is never there without its row.
func TestMeasure_AStoppedCityIsReadAgain(t *testing.T) {
	im := newImagery(t)
	run := testRun(t, testCity(t, 6), im)
	ctx, cancel := context.WithCancel(context.Background())
	run.Log = writerFunc(func(p []byte) (int, error) {
		if strings.Contains(string(p), "fetching") {
			cancel()
		}
		return len(p), nil
	})
	rows, err := run.Measure(ctx, testville)
	if !errors.Is(err, context.Canceled) || len(rows) != 0 {
		t.Fatalf("%d rows, err %v; want the run canceled with no row", len(rows), err)
	}
	if exists(run.Layout.Widths("testville-ca")) {
		t.Error("a stopped city has a width file")
	}
	if table, _ := ReadTable(run.Layout.Table()); len(table) != 0 {
		t.Errorf("a stopped city has a row: %+v", table)
	}
	run.Log = nil
	rows, err = run.Measure(context.Background(), testville)
	if err != nil || len(rows) != 1 || rows[0].Status != StatusDone || !exists(run.Layout.Widths("testville-ca")) {
		t.Errorf("next run: rows %+v, err %v; want the city read and done", rows, err)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// With KeepGrids a city's grid stays in its work directory.
func TestMeasure_KeepGrids(t *testing.T) {
	im := newImagery(t)
	run := testRun(t, testCity(t, 6), im)
	run.KeepGrids = true
	if _, err := run.Measure(context.Background(), testville); err != nil {
		t.Fatal(err)
	}
	if !exists(run.Layout.Work("testville-ca") + "/grid/grid.u8") {
		t.Error("the grid was not kept")
	}
}

// A city that cannot be drawn says nothing of the imagery service: it
// neither counts toward stopping the run nor clears the count.
func TestMeasure_AFailedDrawLeavesTheServiceCount(t *testing.T) {
	im := newImagery(t)
	im.failExport.Store(true)
	run := testRun(t, testCity(t, 6), im)
	cities := []City{testville[0], {Name: "Nowhere, CA", Slug: "nowhere-ca"}, testville[0], testville[0]}
	rows, err := run.Measure(context.Background(), cities)
	if !errors.Is(err, ErrServiceDown) || len(rows) != 3 || rows[1].Status != StatusFailedDraw {
		t.Errorf("%d rows, err %v; want the run stopped at the second service failure, the undrawn city between them", len(rows), err)
	}
}

// A field may hold a quote: the table is tabs and lines, nothing else.
func TestTable_AQuoteInAField(t *testing.T) {
	path := t.TempDir() + "/status.tsv"
	row := CityRow{Slug: "a-ca", Name: "A, CA", Status: StatusFailedDraw, Reason: `"Main St" is not a road`}
	if err := putRow(path, row); err != nil {
		t.Fatal(err)
	}
	got, err := ReadTable(path)
	if err != nil || len(got) != 1 || got[0] != row {
		t.Errorf("read back %+v, %v; want %+v", got, err, row)
	}
}

// A forest with no confidence floor would keep every reading; it is refused.
func TestLoadModel_RefusesAForestWithoutAFloor(t *testing.T) {
	path := t.TempDir() + "/forest.json"
	features, err := json.Marshal(ReaderFeatures())
	if err != nil {
		t.Fatal(err)
	}
	forest := `{"features":` + string(features) + `,"baseline":0,"trees":[]}`
	if err := os.WriteFile(path, []byte(forest), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadModel(path); err == nil || !strings.Contains(err.Error(), "no confidence floor") {
		t.Errorf("err = %v, want the forest refused for its missing floor", err)
	}
}

// A city the imagery covers only part of is held back, not read from the
// part it has, and is not a failure.
func TestMeasure_HoldsAPartlyCoveredCity(t *testing.T) {
	im := newImagery(t)
	im.halfFlown.Store(true)
	run := testRun(t, testCity(t, 6), im)
	rows, err := run.Measure(context.Background(), testville)
	if err != nil || len(rows) != 1 || rows[0].Status != StatusHeld {
		t.Fatalf("rows = %+v, %v; want one held city", rows, err)
	}
	if pct := rows[0].CoveredPct; pct <= 0 || pct >= minCoveredPct {
		t.Errorf("covered %d%%, want part of the city under %d%%", pct, minCoveredPct)
	}
	if exists(run.Layout.Widths("testville-ca")) || im.exports.Load() != 0 {
		t.Errorf("a held city has a width file or was fetched (%d exports)", im.exports.Load())
	}
}

// A catalog that cannot be read fails the city on the service, with the
// reason in its row.
func TestMeasure_ACatalogThatIsNoCatalogFailsCoverage(t *testing.T) {
	im := newImagery(t)
	im.badCatalog.Store(true)
	run := testRun(t, testCity(t, 6), im)
	run.StopAfter = 5
	rows, err := run.Measure(context.Background(), testville)
	if err != nil || len(rows) != 1 || rows[0].Status != StatusFailedCoverage || rows[0].Reason == "" {
		t.Errorf("rows = %+v, %v; want one city failed on its coverage, with a reason", rows, err)
	}
}

// A run records what it drew each city's streets from, and a review of the
// city is refused once its stored roads are others.
func TestReviewCity_RefusesRoadsThatChanged(t *testing.T) {
	ctx := context.Background()
	im := newImagery(t)
	root := testCity(t, 6)
	run := testRun(t, root, im)
	rows, err := run.Measure(ctx, []City{{Name: "Testville, CA", Slug: "testville-ca"}})
	if err != nil || len(rows) != 1 || rows[0].Status != StatusDone {
		t.Fatalf("rows = %+v, %v", rows, err)
	}
	drawn, ok, err := ReadDrawn(run.Layout.Work("testville-ca"))
	if err != nil || !ok || drawn.Roads == "" {
		t.Fatalf("drawn = %+v, %v, %v; want the roads the run drew from", drawn, ok, err)
	}
	review := func() error {
		_, err := ReviewCity(ctx, root, run.Layout, rows[0], []string{"osm:way:1"}, map[string]WidthStreet{"osm:way:1": {Width: "9", Basis: BasisSample}},
			run.Model.Forest.ConfFloor, CachedTiles(run.Layout.TileCache(ReaderSource)), nil, 19, t.TempDir())
		return err
	}
	if err := review(); err != nil {
		t.Fatalf("review of the roads the run drew from: %v", err)
	}
	cities, err := root.ListCities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	more := db.Feature{ID: "osm:way:50", Name: "New Street", SourceAPI: "overpass", Tags: map[string]string{"highway": "residential"},
		GeometryJSON: `{"type":"LineString","coordinates":[[-122.004,38.02],[-122,38.02]]}`}
	if err := root.ForCity(cities[0].ID).UpsertFeatures(ctx, "roads", []db.Feature{more}, nil); err != nil {
		t.Fatal(err)
	}
	if err := review(); !errors.Is(err, ErrRoadsChanged) {
		t.Errorf("review after a road was added: %v, want ErrRoadsChanged", err)
	}
}

// A run records the digest of its draw, and a review whose draw does not
// match it is refused: the crop names, which the readings are kept by,
// would name other points.
func TestReviewCity_RefusesADrawThatChanged(t *testing.T) {
	ctx := context.Background()
	im := newImagery(t)
	root := testCity(t, 6)
	run := testRun(t, root, im)
	rows, err := run.Measure(ctx, []City{{Name: "Testville, CA", Slug: "testville-ca"}})
	if err != nil || len(rows) != 1 || rows[0].Status != StatusDone {
		t.Fatalf("rows = %+v, %v", rows, err)
	}
	work := run.Layout.Work("testville-ca")
	drawn, ok, err := ReadDrawn(work)
	if err != nil || !ok || drawn.Draw == "" {
		t.Fatalf("drawn = %+v, %v, %v; want the digest of the run's draw", drawn, ok, err)
	}
	review := func() error {
		_, err := ReviewCity(ctx, root, run.Layout, rows[0], []string{"osm:way:1"}, map[string]WidthStreet{"osm:way:1": {Width: "9", Basis: BasisSample}},
			run.Model.Forest.ConfFloor, CachedTiles(run.Layout.TileCache(ReaderSource)), nil, 19, t.TempDir())
		return err
	}
	if err := review(); err != nil {
		t.Fatalf("review of the run's own draw: %v", err)
	}
	drawn.Draw = "0000000000000000"
	if err := writeDrawn(work, drawn); err != nil {
		t.Fatal(err)
	}
	if err := review(); !errors.Is(err, ErrDrawChanged) {
		t.Errorf("review of a draw that changed: %v, want ErrDrawChanged", err)
	}
}

// sameDraw's table for a run that recorded no digest of its draw: the
// points it kept to read are checked one by one, from the file of its
// mode.
func TestSameDraw_KeptPoints(t *testing.T) {
	line := [][2]float64{{-122, 38}, {-122.01, 38}}
	drawnNow := []Sample{
		{Crop: "c0001", ID: "osm:way:1", Lon: -122.1, Lat: 38.1, Bearing: 90, Line: line},
		{Crop: "c0002", ID: "osm:way:2", Lon: -122.2, Lat: 38.2, Bearing: 0, Line: line},
		{Crop: "c0003", ID: "osm:way:3", Lon: -122.3, Lat: 38.3, Bearing: 45, Line: line},
	}
	moved := slices.Clone(drawnNow[:2])
	moved[1].Lon += 0.0001
	renamed := slices.Clone(drawnNow[:2])
	renamed[0].Crop, renamed[1].Crop = renamed[1].Crop, renamed[0].Crop
	turned := slices.Clone(drawnNow[:1])
	turned[0].Bearing = 91
	for _, tt := range []struct {
		name  string
		mode  string
		files map[string][]Sample
		ok    bool
	}{
		{"a sample's points drawn again", ModeSample, map[string][]Sample{"along.csv": drawnNow[:2]}, true},
		{"a full city's points drawn again", ModeFull, map[string][]Sample{"all.csv": drawnNow}, true},
		{"a full city beside a stale sample split", ModeFull, map[string][]Sample{"all.csv": drawnNow, "along.csv": renamed}, true},
		{"crop names on other streets", ModeSample, map[string][]Sample{"along.csv": renamed}, false},
		{"a point moved along its street", ModeSample, map[string][]Sample{"along.csv": moved}, false},
		{"a point turned", ModeSample, map[string][]Sample{"along.csv": turned}, false},
		{"a point no longer drawn", ModeSample, map[string][]Sample{"along.csv": {{Crop: "c0009", ID: "osm:way:9", Line: line}}}, false},
		{"nothing kept to check by", ModeSample, map[string][]Sample{"all.csv": drawnNow}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			work := t.TempDir()
			for name, kept := range tt.files {
				if err := fsutil.WriteFileFunc(filepath.Join(work, name), resultPerm, func(w io.Writer) error { return WriteSamples(w, kept) }); err != nil {
					t.Fatal(err)
				}
			}
			err := sameDraw(work, CityRow{Mode: tt.mode}, Drawn{Roads: "r"}, drawnNow)
			if tt.ok && err != nil {
				t.Errorf("sameDraw = %v, want the draw accepted", err)
			}
			if !tt.ok && !errors.Is(err, ErrDrawChanged) {
				t.Errorf("sameDraw = %v, want ErrDrawChanged", err)
			}
		})
	}
	// With a digest recorded, the digest decides.
	if err := sameDraw(t.TempDir(), CityRow{Mode: ModeSample}, Drawn{Draw: DrawDigest(drawnNow)}, drawnNow); err != nil {
		t.Errorf("sameDraw by the run's digest = %v, want accepted", err)
	}
	if err := sameDraw(t.TempDir(), CityRow{Mode: ModeSample}, Drawn{Draw: DrawDigest(renamed)}, drawnNow); !errors.Is(err, ErrDrawChanged) {
		t.Errorf("sameDraw by another digest = %v, want ErrDrawChanged", err)
	}
}

// A forest fitted on other features than this build computes is refused,
// a forest on their first part included.
func TestLoadModel_RefusesAForestOnOtherFeatures(t *testing.T) {
	path := t.TempDir() + "/forest.json"
	features, err := json.Marshal(ReaderFeatures()[:3])
	if err != nil {
		t.Fatal(err)
	}
	forest := `{"features":` + string(features) + `,"baseline":0,"conf_floor":1,"trees":[]}`
	if err := os.WriteFile(path, []byte(forest), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadModel(path); err == nil || !strings.Contains(err.Error(), "fitted on 3 features") {
		t.Errorf("err = %v, want the forest refused for its features", err)
	}
}
