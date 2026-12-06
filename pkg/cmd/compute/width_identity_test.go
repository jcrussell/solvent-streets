package compute

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
	"github.com/jcrussell/solvent-streets/internal/featattr"
	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/metric"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/units"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"
)

// widthFixture is a small network that takes every branch of the width
// rules: class defaults, a lanes tag, an OSM width tag, a parking lane, a
// one-way street, a service road and a way that is not a carriageway; with
// a lot and a sidewalk for the combined pass.
func widthFixture(_ context.Context, rt resource.Type) ([]db.Feature, error) {
	line := func(x0, y0, x1, y1 float64) string {
		return fmt.Sprintf(`{"type":"LineString","coordinates":[[%.4f,%.4f],[%.4f,%.4f]]}`, x0, y0, x1, y1)
	}
	road := func(id, name, geometry string, tags map[string]string) db.Feature {
		return db.Feature{ID: id, ResourceType: resource.TypeRoads, Name: name, Tags: tags, GeometryJSON: geometry, SourceAPI: "overpass"}
	}
	switch rt { //nolint:exhaustive // test fixture: other resource types are intentionally empty
	case resource.TypeRoads:
		return []db.Feature{
			road("w1", "Elm Street", line(-121.7700, 37.6800, -121.7690, 37.6810), map[string]string{"highway": "residential", "name": "Elm Street"}),
			road("w2", "Elm Street", line(-121.7690, 37.6810, -121.7680, 37.6820), map[string]string{"highway": "residential", "name": "Elm Street"}),
			road("w3", "Oak Avenue", line(-121.7700, 37.6820, -121.7680, 37.6800), map[string]string{"highway": "tertiary", "name": "Oak Avenue", "lanes": "2"}),
			road("w4", "Main Street", line(-121.7720, 37.6790, -121.7660, 37.6790), map[string]string{"highway": "secondary", "name": "Main Street", "oneway": "yes", "lanes": "3"}),
			road("w5", "Pine Street", line(-121.7720, 37.6830, -121.7660, 37.6830), map[string]string{"highway": "residential", "name": "Pine Street", "width": "9.5"}),
			road("w6", "Ash Street", line(-121.7710, 37.6795, -121.7710, 37.6835), map[string]string{"highway": "residential", "name": "Ash Street", "parking:lane:both": "parallel"}),
			road("w7", "", line(-121.7705, 37.6805, -121.7700, 37.6805), map[string]string{"highway": "service", "service": "alley"}),
			road("w8", "State Route", line(-121.7730, 37.6840, -121.7650, 37.6845), map[string]string{"highway": "trunk", "name": "State Route"}),
			road("w9", "", line(-121.7702, 37.6802, -121.7701, 37.6803), map[string]string{"highway": "platform"}),
		}, nil
	case resource.TypeParking:
		return []db.Feature{{
			ID: "p1", ResourceType: resource.TypeParking, Tags: map[string]string{"amenity": "parking"}, SourceAPI: "overpass",
			GeometryJSON: `{"type":"Polygon","coordinates":[[[-121.7698,37.6806],[-121.7692,37.6806],[-121.7692,37.6812],[-121.7698,37.6812],[-121.7698,37.6806]]]}`,
		}}, nil
	case resource.TypeSidewalks:
		return []db.Feature{{
			ID: "s1", ResourceType: resource.TypeSidewalks, Tags: map[string]string{"footway": "sidewalk"}, SourceAPI: "overpass",
			GeometryJSON: line(-121.7700, 37.6801, -121.7690, 37.6811),
		}}, nil
	default:
		return nil, nil
	}
}

// computeEverything runs each pavement compute and the combined pass over
// store, as `all compute` does, and returns every stored row as sorted text
// lines with values to three decimals.
func computeEverything(t *testing.T, store *dbtest.MockStore) []string {
	t.Helper()
	ios, _, _, stderr := iostreams.Test()
	f := &cmdutil.Factory{
		IOStreams:   ios,
		UnitSystem:  func() units.System { return units.Metric },
		CityDB:      func() (db.Store, error) { return store, nil },
		CurrentCity: func() (*config.CityConfig, error) { return testCity, nil },
		Config:      func() (*config.Config, error) { return testCfg, nil },
	}
	for _, rt := range resource.All {
		cmd := NewCmdCompute(f, rt, nil)
		cmd.SilenceErrors, cmd.SilenceUsage = true, true
		cmd.SetArgs([]string{})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("%s compute: %v\nstderr:\n%s", rt.Type(), err, stderr.String())
		}
	}
	if err := RunCombined(context.Background(), f, nil, nil); err != nil {
		t.Fatalf("combined: %v\nstderr:\n%s", err, stderr.String())
	}
	var lines []string
	for _, r := range store.CityMetrics {
		lines = append(lines, fmt.Sprintf("city|%s|%s|%s|%.3f", r.Metric, r.Subject, r.Class, r.Value))
	}
	for _, r := range store.HexMetrics {
		lines = append(lines, fmt.Sprintf("hex|%s|%s|%s|%.3f", r.Metric, r.Subject, r.HexID, r.Value))
	}
	slices.Sort(lines)
	return lines
}

func linesDigest(lines []string) string {
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:])
}

// widthFixtureRows and widthFixtureDigest are what the computes store for
// widthFixture with no measured width stored: its residential, tertiary and
// secondary ways at the cross-city mean of their class and direction, the
// rest at their tags' width. A change that moves them changes what is stored
// for every city without measurements (config.ComputeEpoch). A change that
// only adds rows leaves them as they are once the new rows are dropped:
// pin it here by the digest of the rows less the new ones
// (CONTRIBUTING.md, "Changes that affect stored results").
const (
	widthFixtureRows   = 326
	widthFixtureDigest = "924fb24436222390f78e8327b58dfa251eb36c89d8893bba96a4112e1475849a"
)

// TestCompute_NoStoredWidthsStoresTheSameRows pins every row the pavement
// computes and the combined pass store for widthFixture.
func TestCompute_NoStoredWidthsStoresTheSameRows(t *testing.T) {
	store := &dbtest.MockStore{
		GetBoundaryFunc:  func(_ context.Context) (string, error) { return testBoundary, nil },
		ListFeaturesFunc: widthFixture,
	}
	lines := computeEverything(t, store)
	if got := linesDigest(lines); len(lines) != widthFixtureRows || got != widthFixtureDigest {
		t.Errorf("stored %d rows with digest %s, want %d rows with digest %s; the city rows are:\n%s",
			len(lines), got, widthFixtureRows, widthFixtureDigest, strings.Join(cityLines(lines), "\n"))
	}
}

func cityLines(lines []string) []string {
	var out []string
	for _, l := range lines {
		if strings.HasPrefix(l, "city|") {
			out = append(out, l)
		}
	}
	return out
}

func storeWidths(t *testing.T, store *dbtest.MockStore, widths map[string]float64) {
	t.Helper()
	var rows []db.FeatureAttribute
	for id, w := range widths {
		rows = append(rows, db.FeatureAttribute{FeatureID: id, Value: w, Method: featattr.MethodRead, Source: "test",
			ObservedAt: time.Date(2024, 5, 15, 0, 0, 0, 0, time.UTC)})
	}
	if err := store.ReplaceFeatureAttributes(context.Background(), resource.TypeRoads, featattr.Width, rows); err != nil {
		t.Fatalf("store widths: %v", err)
	}
}

// TestCompute_WidthsRemovedStoresTheSameRows: widths that were stored and
// then removed leave no trace in what a compute stores, and neither does a
// stored value that is not a reading.
func TestCompute_WidthsRemovedStoresTheSameRows(t *testing.T) {
	store := &dbtest.MockStore{
		GetBoundaryFunc:  func(_ context.Context) (string, error) { return testBoundary, nil },
		ListFeaturesFunc: widthFixture,
	}
	storeWidths(t, store, map[string]float64{"w1": 14, "w3": 16})
	storeWidths(t, store, nil)
	if got := linesDigest(computeEverything(t, store)); got != widthFixtureDigest {
		t.Errorf("after widths were removed the rows' digest is %s, want %s", got, widthFixtureDigest)
	}

	filled := &dbtest.MockStore{
		GetBoundaryFunc:  func(_ context.Context) (string, error) { return testBoundary, nil },
		ListFeaturesFunc: widthFixture,
		Attributes: map[string][]db.FeatureAttribute{db.AttributeInput(resource.TypeRoads, featattr.Width): {
			{FeatureID: "w1", Value: 14, Method: "name", Source: "someone else's fill"},
		}},
	}
	if got := linesDigest(computeEverything(t, filled)); got != widthFixtureDigest {
		t.Errorf("with only a filled value stored the rows' digest is %s, want %s", got, widthFixtureDigest)
	}
}

// TestCompute_StoredWidthsReachBothPasses: with a road's width measured, the
// roads compute stores the area of that width for it and for its namesake
// and of the class mean for the other roads of its class, and leaves the
// other classes as they were without it, at the cross-city mean or their
// tags' width; and the combined pass buffers the same widths.
func TestCompute_StoredWidthsReachBothPasses(t *testing.T) {
	onlyRoads := func(ctx context.Context, rt resource.Type) ([]db.Feature, error) {
		if rt != resource.TypeRoads {
			return nil, nil
		}
		return widthFixture(ctx, rt)
	}
	areas := func(widths map[string]float64) map[string]float64 {
		store := &dbtest.MockStore{
			GetBoundaryFunc:  func(_ context.Context) (string, error) { return testBoundary, nil },
			ListFeaturesFunc: onlyRoads,
		}
		if widths != nil {
			storeWidths(t, store, widths)
		}
		ios, _, _, stderr := iostreams.Test()
		f := &cmdutil.Factory{
			IOStreams:   ios,
			UnitSystem:  func() units.System { return units.Metric },
			CityDB:      func() (db.Store, error) { return store, nil },
			CurrentCity: func() (*config.CityConfig, error) { return testCity, nil },
			Config:      func() (*config.Config, error) { return testCfg, nil },
		}
		cmd := NewCmdCompute(f, &resource.Pavement{}, nil)
		cmd.SilenceErrors, cmd.SilenceUsage = true, true
		cmd.SetArgs([]string{})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("roads compute: %v\n%s", err, stderr.String())
		}
		if err := RunCombined(context.Background(), f, nil, nil); err != nil {
			t.Fatalf("combined: %v", err)
		}
		if !strings.Contains(stderr.String(), "Widths: ") {
			t.Errorf("progress does not name the widths' basis with widths %v:\n%s", widths, stderr.String())
		}
		out := map[string]float64{}
		for _, r := range store.CityMetrics {
			if r.Metric == metric.PavedArea {
				out[r.Subject+"/"+r.Class] = r.Value
			}
		}
		return out
	}
	before := areas(nil)
	// w1 is one of two Elm Street residential ways. Read at 11 m, it gives
	// its namesake w2 11 m, and the two other residential ways, which have no
	// namesake and too few read neighbors, the class mean: one reading of
	// 11 shrunk toward the cross-city 9.19, which all four had before,
	// whatever their own width and parking tags say.
	after := areas(map[string]float64{"w1": 11})
	class := (1*11 + 4.5*9.19) / (1 + 4.5)
	spelled := areas(map[string]float64{"w1": 11, "w2": 11, "w5": class, "w6": class})
	if got, want := after["roads/residential"], spelled["roads/residential"]; math.Abs(got-want) > 1e-6*want {
		t.Errorf("residential area %.3f m², want %.3f: Elm Street at 11 m and the others at the class mean %.3f", got, want, class)
	}
	if after["roads/residential"] <= before["roads/residential"] {
		t.Errorf("residential area did not grow: %.3f to %.3f", before["roads/residential"], after["roads/residential"])
	}
	// No tertiary or one-way secondary way is read, so each keeps the
	// cross-city mean of its class and direction, and a class the cross-city
	// table does not hold keeps its tags' width: a residential reading moves
	// none of them.
	for _, class := range []string{"tertiary", "secondary", "service", "trunk"} {
		if k := "roads/" + class; after[k] != before[k] {
			t.Errorf("%s area moved from %.3f to %.3f though no road of the class was read", class, before[k], after[k])
		}
	}
	for name, a := range map[string]map[string]float64{"without widths": before, "with widths": after} {
		if math.Abs(a["combined/"]-a["roads/"]) > 1e-6*a["roads/"] {
			t.Errorf("%s the combined pass stores %.3f m² and the roads compute %.3f for the same roads", name, a["combined/"], a["roads/"])
		}
	}
}

// TestMeasuredWidths_Represents: what a stored reading stands for reaches
// the class mean. Two Elm Street readings, 11 m standing for 100 m of street
// and 5 m standing for 900 m, give the unread residential ways their
// weighted mean, 5.6 m, counted as 1000^2 / (100^2 + 900^2) readings.
func TestMeasuredWidths_Represents(t *testing.T) {
	ctx := context.Background()
	rows, err := widthFixture(ctx, resource.TypeRoads)
	if err != nil {
		t.Fatal(err)
	}
	a, b := 100.0, 900.0
	at := time.Date(2024, 5, 15, 0, 0, 0, 0, time.UTC)
	store := &dbtest.MockStore{}
	if err := store.ReplaceFeatureAttributes(ctx, resource.TypeRoads, featattr.Width, []db.FeatureAttribute{
		{FeatureID: "w1", Value: 11, Represents: &a, Method: featattr.MethodRead, Source: "test", ObservedAt: at},
		{FeatureID: "w2", Value: 5, Represents: &b, Method: featattr.MethodRead, Source: "test", ObservedAt: at},
	}); err != nil {
		t.Fatal(err)
	}
	got, basis, err := measuredWidths(ctx, store, resource.TypeRoads, db.ResourceFeatures(rows), geo.NewUTMProjector(-121.77, 37.68))
	if err != nil {
		t.Fatal(err)
	}
	n := 1000.0 * 1000 / (100*100 + 900*900)
	want := (n*5.6 + 4.5*9.19) / (n + 4.5)
	for _, f := range got {
		if (f.ID == "w5" || f.ID == "w6") && math.Abs(f.WidthM-want) > 1e-9 {
			t.Errorf("%s: width %v, want the weighted class mean %v", f.ID, f.WidthM, want)
		}
	}
	if basis.Read != 2 || basis.Class != 2 || basis.Prior != 2 {
		t.Errorf("basis %+v, want 2 read, 2 from the class mean and 2 from the cross-city mean", basis)
	}
}
