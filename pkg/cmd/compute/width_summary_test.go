package compute

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
	"github.com/jcrussell/solvent-streets/internal/featattr"
	"github.com/jcrussell/solvent-streets/internal/metric"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/results"
	"github.com/jcrussell/solvent-streets/internal/units"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"
)

// widthSummary computes widthFixture under widths (nil: none stored) and
// returns the stored width summary of rt by class.
func widthSummary(t *testing.T, rt resource.Type, widths map[string]float64) map[string]results.RoadWidth {
	t.Helper()
	var readings map[string]resource.WidthReading
	if widths != nil {
		readings = map[string]resource.WidthReading{}
		for id, w := range widths {
			readings[id] = resource.WidthReading{WidthM: w}
		}
	}
	return readingSummary(t, rt, readings)
}

// readingSummary is widthSummary for readings that may stand for street
// beyond themselves.
func readingSummary(t *testing.T, rt resource.Type, readings map[string]resource.WidthReading) map[string]results.RoadWidth {
	t.Helper()
	store := computedStore(t, readings)
	list, err := results.LoadRoadWidths(context.Background(), store, rt)
	if err != nil {
		t.Fatalf("LoadRoadWidths: %v", err)
	}
	out := map[string]results.RoadWidth{}
	for _, w := range list {
		out[w.Class] = w
	}
	return out
}

// computedStore computes widthFixture under readings (nil: none stored) and
// returns the store holding what the computes saved.
func computedStore(t *testing.T, readings map[string]resource.WidthReading) *dbtest.MockStore {
	t.Helper()
	store := &dbtest.MockStore{
		GetBoundaryFunc:  func(_ context.Context) (string, error) { return testBoundary, nil },
		ListFeaturesFunc: widthFixture,
	}
	if readings != nil {
		var rows []db.FeatureAttribute
		for id, r := range readings {
			row := db.FeatureAttribute{FeatureID: id, Value: r.WidthM, Method: featattr.MethodRead, Source: "test",
				ObservedAt: time.Date(2024, 5, 15, 0, 0, 0, 0, time.UTC)}
			if r.RepresentsM > 0 {
				row.Represents = &r.RepresentsM
			}
			rows = append(rows, row)
		}
		if err := store.ReplaceFeatureAttributes(context.Background(), resource.TypeRoads, featattr.Width, rows); err != nil {
			t.Fatalf("store widths: %v", err)
		}
	}
	computeEverything(t, store)
	return store
}

// hexValues returns the stored per-hex values of key under subject, by hex.
func hexValues(store *dbtest.MockStore, key, subject string) map[string]float64 {
	out := map[string]float64{}
	for _, m := range store.HexMetrics {
		if m.Metric == key && m.Subject == subject {
			out[m.HexID] = m.Value
		}
	}
	return out
}

func near(got, want float64) bool { return math.Abs(got-want) <= 1e-6*math.Max(math.Abs(want), 1) }

// TestCompute_WidthSummary_NoWidths: a city with no measured width stores a
// summary that says so: nothing rests on a reading of its own, the classes
// the cross-city table holds are buffered to its means, and the rest are
// left to tags at the width the tags imply.
func TestCompute_WidthSummary_NoWidths(t *testing.T) {
	for _, rt := range []resource.Type{resource.TypeRoads, resource.TypeRoads.With(resource.ScopeCity)} {
		got := widthSummary(t, rt, nil)
		if len(got) < 3 {
			t.Fatalf("%s: %d classes in the summary, want the total and the fixture's classes: %+v", rt, len(got), got)
		}
		var classes float64
		for class, w := range got {
			switch class {
			case "":
				if w.Measured() != 0 || w.Prior <= 0 || w.Tags() <= 0 || !near(w.Prior+w.Tags(), w.Length) {
					t.Errorf("%s total: %+v, want its length split between the cross-city mean and tags", rt, w)
				}
			case "residential", "tertiary", "secondary":
				// Every way of these classes takes its class and direction's
				// cross-city mean: the fixture's secondary is one-way.
				mean := map[string]float64{"residential": 9.19, "tertiary": 11.34, "secondary": 9.57}[class]
				if w.Length <= 0 || !near(w.Prior, w.Length) || !near(w.MeanWidth, mean) {
					t.Errorf("%s %q: %+v, want all of its length at the cross-city mean %.2f", rt, class, w, mean)
				}
			default:
				if w.Length <= 0 || !near(w.Tags(), w.Length) || !near(w.MeanWidth, w.MeanTagWidth) {
					t.Errorf("%s %q: %+v, want all of its length on tags at the tag width", rt, class, w)
				}
			}
			if class != "" {
				classes += w.Length
			}
		}
		if !near(classes, got[""].Length) {
			t.Errorf("%s: the classes' lengths sum to %.3f, the total is %.3f", rt, classes, got[""].Length)
		}
	}
	// The trunk road is not the city's: it is in the all-owner summary only.
	if _, ok := widthSummary(t, resource.TypeRoads.With(resource.ScopeCity), nil)["trunk"]; ok {
		t.Error("the city summary has a trunk class")
	}
}

// TestCompute_WidthSummary_Measured: with w1 read, the summary puts each
// road's length under the source its width came from, as
// TestCompute_StoredWidthsReachBothPasses buffers them.
func TestCompute_WidthSummary_Measured(t *testing.T) {
	rt := resource.TypeRoads.With(resource.ScopeCity)
	before, got := widthSummary(t, rt, nil), widthSummary(t, rt, map[string]float64{"w1": 11})

	res := got["residential"]
	// w1 and w2 are the two halves of Elm Street, equal to within the
	// projection's scale; w5 and w6 take the class mean.
	if res.Read <= 0 || math.Abs(res.Read-res.Name) > 1e-3*res.Read {
		t.Errorf("residential: read %.3f m and same-name %.3f m, want Elm Street's two halves", res.Read, res.Name)
	}
	if !near(res.Read+res.Name+res.ClassMean, res.Length) || res.Near != 0 || res.Prior != 0 || !near(res.Tags(), 0) {
		t.Errorf("residential: %+v, want its whole length read, same-name or class mean", res)
	}
	if !near(res.Length, before["residential"].Length) || !near(res.MeanTagWidth, before["residential"].MeanTagWidth) {
		t.Errorf("residential: length and tag width moved with a reading: %+v, before %+v", res, before["residential"])
	}
	class := (1*11 + 4.5*9.19) / (1 + 4.5)
	if want := ((res.Read+res.Name)*11 + res.ClassMean*class) / res.Length; !near(res.MeanWidth, want) {
		t.Errorf("residential mean width %.4f, want %.4f", res.MeanWidth, want)
	}
	// No tertiary or secondary way is read: both take the cross-city mean.
	for class, prior := range map[string]float64{"tertiary": 11.34, "secondary": 9.57} {
		w := got[class]
		if !near(w.Prior, w.Length) || !near(w.MeanWidth, prior) {
			t.Errorf("%s: %+v, want all of it at the cross-city mean %.2f", class, w, prior)
		}
	}
	// The alley's class has no cross-city mean: it stays on its tags.
	if w := got["service"]; !near(w.Tags(), w.Length) || !near(w.MeanWidth, w.MeanTagWidth) {
		t.Errorf("service: %+v, want all of it on tags", w)
	}
	tot := got[""]
	if want := res.Read; !near(tot.Read, want) {
		t.Errorf("total read %.3f, want %.3f", tot.Read, want)
	}
	if !near(tot.Tags(), got["service"].Length) {
		t.Errorf("total on tags %.3f m, want the alley's %.3f", tot.Tags(), got["service"].Length)
	}
}

// TestCompute_WidthSummary_ReadingStats: the summary says what the readings
// themselves look like. In a city read street by street every reading is
// described together, by length; a city without readings has counts of zero
// and no quantile.
func TestCompute_WidthSummary_ReadingStats(t *testing.T) {
	rt := resource.TypeRoads.With(resource.ScopeCity)
	for class, w := range widthSummary(t, rt, nil) {
		if w.ReadCount != 0 || w.SampleCount != 0 || w.HarvestCount != 0 || w.ReadQuantiles != (results.Quantiles{}) {
			t.Errorf("no readings, %q: %+v, want reading statistics of none", class, w)
		}
	}

	// w1 (Elm Street, short) reads 11 m and w5 (Pine Street, about four
	// times as long) 9 m: by length, 9 m is the width up to the 75th
	// percentile.
	got := widthSummary(t, rt, map[string]float64{"w1": 11, "w5": 9})
	for _, class := range []string{"", "residential"} {
		w := got[class]
		if w.ReadCount != 2 || w.SampleCount != 0 || w.HarvestCount != 0 || w.MainCount() != 2 {
			t.Errorf("%q: %d read, %d sampled, %d beside a sample; want 2, 0 and 0", class, w.ReadCount, w.SampleCount, w.HarvestCount)
		}
		if want := (results.Quantiles{9, 9, 9, 9, 11}); !quantilesNear(w.ReadQuantiles, want) {
			t.Errorf("%q: quantiles %v, want %v", class, w.ReadQuantiles, want)
		}
		if w.HarvestQuantiles != (results.Quantiles{}) {
			t.Errorf("%q: harvest quantiles %v in a city with no sample", class, w.HarvestQuantiles)
		}
	}
	if w := got["tertiary"]; w.ReadCount != 0 {
		t.Errorf("tertiary: %+v, want reading statistics of none", w)
	}
}

// TestCompute_WidthSummary_SampleAndHarvest: where some streets of a class
// were drawn as a sample, the summary describes the class's other readings
// apart, as its mean is taken from the sample alone. A class with no sampled
// street has no such readings, in its own entry or in the total: every one
// of its readings counts toward its mean.
func TestCompute_WidthSummary_SampleAndHarvest(t *testing.T) {
	rt := resource.TypeRoads.With(resource.ScopeCity)
	got := readingSummary(t, rt, map[string]resource.WidthReading{
		"w1": {WidthM: 11, RepresentsM: 500},
		"w5": {WidthM: 9, RepresentsM: 500},
		"w6": {WidthM: 13}, // residential: beside the residential sample
		"w3": {WidthM: 12}, // tertiary: no tertiary street is sampled
	})
	res := got["residential"]
	if res.ReadCount != 3 || res.SampleCount != 2 || res.HarvestCount != 1 || res.MainCount() != 2 {
		t.Errorf("residential: %d read, %d sampled, %d beside the sample; want 3, 2 and 1", res.ReadCount, res.SampleCount, res.HarvestCount)
	}
	// Two sampled streets standing for the same length: half the weight is
	// at 9 m, so 9 m is the width up to the median.
	if want := (results.Quantiles{9, 9, 9, 11, 11}); !quantilesNear(res.ReadQuantiles, want) {
		t.Errorf("residential sample quantiles %v, want %v", res.ReadQuantiles, want)
	}
	if want := (results.Quantiles{13, 13, 13, 13, 13}); !quantilesNear(res.HarvestQuantiles, want) {
		t.Errorf("residential harvest quantiles %v, want %v", res.HarvestQuantiles, want)
	}
	ter := got["tertiary"]
	if ter.ReadCount != 1 || ter.SampleCount != 0 || ter.HarvestCount != 0 ||
		!quantilesNear(ter.ReadQuantiles, results.Quantiles{12, 12, 12, 12, 12}) {
		t.Errorf("tertiary: %+v, want its one reading described as its own", ter)
	}
	// The total holds the two sampled streets and the tertiary reading
	// together, and only the residential street beside its sample apart.
	tot := got[""]
	if tot.ReadCount != 4 || tot.SampleCount != 2 || tot.HarvestCount != 1 || tot.MainCount() != 3 {
		t.Errorf("total: %d read, %d sampled, %d beside a sample; want 4, 2 and 1", tot.ReadCount, tot.SampleCount, tot.HarvestCount)
	}
	if q := tot.ReadQuantiles; !near(q[0], 9) || !near(q[4], 12) {
		t.Errorf("total quantiles %v, want from the sample's 9 m to the tertiary street's 12 m", q)
	}
	if want := (results.Quantiles{13, 13, 13, 13, 13}); !quantilesNear(tot.HarvestQuantiles, want) {
		t.Errorf("total harvest quantiles %v, want %v", tot.HarvestQuantiles, want)
	}
}

// TestCompute_HexWidths_NoReadings: a roads compute stores each hex's mean
// road width under both scopes, on the hexes that scope's roads pave, and a
// city with no readings stores no share of locally measured length.
func TestCompute_HexWidths_NoReadings(t *testing.T) {
	store := computedStore(t, nil)
	for _, subject := range []string{"roads", "roads:city"} {
		widths, paved := hexValues(store, metric.MeanWidth, subject), hexValues(store, metric.PavedArea, subject)
		if len(widths) == 0 {
			t.Fatalf("%s: no per-hex mean width stored", subject)
		}
		for id := range paved {
			if _, ok := widths[id]; !ok {
				t.Errorf("%s: hex %s has paved area and no mean width", subject, id)
			}
		}
		for id, w := range widths {
			// The fixture's narrowest road is its alley and its widest the
			// trunk road, 12 m by its tags.
			if !(w >= 3 && w <= 12+1e-9) {
				t.Errorf("%s: hex %s mean width %.3f m, want within the fixture's road widths", subject, id, w)
			}
		}
		if local := hexValues(store, metric.WidthLocalShare, subject); len(local) != 0 {
			t.Errorf("%s: %d hexes have a share of locally measured length in a city with no readings", subject, len(local))
		}
	}
	for _, other := range []string{"parking", "sidewalks", "combined"} {
		if got := hexValues(store, metric.MeanWidth, other); len(got) != 0 {
			t.Errorf("%s has %d per-hex mean widths; only roads are buffered to a width", other, len(got))
		}
	}
	// The trunk road is not the city's, so some hex reads differently in
	// the two scopes.
	all, city := hexValues(store, metric.MeanWidth, "roads"), hexValues(store, metric.MeanWidth, "roads:city")
	differ := false
	for id, w := range all {
		if c, ok := city[id]; !ok || !near(c, w) {
			differ = true
		}
	}
	if !differ {
		t.Error("every hex has the same mean width for all roads as for the city's, though a state road crosses the fixture")
	}
}

// TestCompute_HexWidths_Measured: with Elm Street's first half read, the
// hexes it and its namesake half run through are measured locally and the
// rest of the city is not, and the reading widens those hexes' mean.
func TestCompute_HexWidths_Measured(t *testing.T) {
	before := hexValues(computedStore(t, nil), metric.MeanWidth, "roads:city")
	store := computedStore(t, map[string]resource.WidthReading{"w1": {WidthM: 14}})
	for _, subject := range []string{"roads", "roads:city"} {
		widths, local := hexValues(store, metric.MeanWidth, subject), hexValues(store, metric.WidthLocalShare, subject)
		if len(local) != len(widths) {
			t.Errorf("%s: %d hexes with a local share, %d with a mean width; want one for each", subject, len(local), len(widths))
		}
		var some, none int
		for id, v := range local {
			switch {
			case v < 0 || v > 1:
				t.Errorf("%s: hex %s local share %.4f, want within 0..1", subject, id, v)
			case v > 0:
				some++
			default:
				none++
			}
		}
		if some == 0 || none == 0 {
			t.Errorf("%s: %d hexes with locally measured road and %d with none, want some of each", subject, some, none)
		}
	}
	local, after := hexValues(store, metric.WidthLocalShare, "roads:city"), hexValues(store, metric.MeanWidth, "roads:city")
	for id, share := range local {
		switch {
		case share > 0 && !(after[id] > before[id]):
			t.Errorf("hex %s: locally measured at 14 m, yet its mean width went from %.3f to %.3f", id, before[id], after[id])
		case share == 0 && after[id] > 14:
			t.Errorf("hex %s: no local measurement and a mean width of %.3f m", id, after[id])
		}
	}
}

func quantilesNear(got, want results.Quantiles) bool {
	for i := range got {
		if !near(got[i], want[i]) {
			return false
		}
	}
	return true
}

// TestCompute_HexWidths_ByLength: a hex's mean width counts each road by its
// length in the hex, not by its paved area there. Two parallel roads of equal
// length, a primary and a residential one, run through the same hexes at
// their classes' cross-city means, so those hexes read halfway between the
// two; weighting by area would read the wider road heavier.
func TestCompute_HexWidths_ByLength(t *testing.T) {
	road := func(id, highway string, lat float64) db.Feature {
		return db.Feature{
			ID: id, ResourceType: resource.TypeRoads, SourceAPI: "overpass",
			Tags:         map[string]string{"highway": highway},
			GeometryJSON: fmt.Sprintf(`{"type":"LineString","coordinates":[[-121.7800,%f],[-121.7600,%f]]}`, lat, lat),
		}
	}
	store := &dbtest.MockStore{
		GetBoundaryFunc: func(_ context.Context) (string, error) { return testBoundary, nil },
		ListFeaturesFunc: func(_ context.Context, rt resource.Type) ([]db.Feature, error) {
			if rt != resource.TypeRoads {
				return nil, nil
			}
			return []db.Feature{road("p", "primary", 37.68000), road("r", "residential", 37.68002)}, nil
		},
	}
	ios, _, _, _ := iostreams.Test()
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
		t.Fatal(err)
	}
	const primary, residential = 15.54, 9.19
	widths := hexValues(store, metric.MeanWidth, "roads:city")
	if len(widths) < 3 {
		t.Fatalf("%d hexes with a mean width, want the row of hexes the two roads cross", len(widths))
	}
	vals := slices.Sorted(maps.Values(widths))
	byLength, byArea := (primary+residential)/2, (primary*primary+residential*residential)/(primary+residential)
	if median := vals[len(vals)/2]; math.Abs(median-byLength) > 0.05 {
		t.Errorf("the median hex reads %.3f m, want %.3f (each road by its length; by area it would be %.3f)", median, byLength, byArea)
	}
}

// TestCompute_UnmatchedReadingsWarn: readings of roads the city no longer
// has are warned of, on the warning stream, so the warning reaches a run
// whose progress is discarded (--json); a city whose every reading matched
// is not warned about.
func TestCompute_UnmatchedReadingsWarn(t *testing.T) {
	warnings := func(widths map[string]float64) string {
		store := &dbtest.MockStore{
			GetBoundaryFunc:  func(_ context.Context) (string, error) { return testBoundary, nil },
			ListFeaturesFunc: widthFixture,
		}
		storeWidths(t, store, widths)
		ios, _, stdout, stderr := iostreams.Test()
		f := &cmdutil.Factory{
			IOStreams:   ios,
			UnitSystem:  func() units.System { return units.Metric },
			CityDB:      func() (db.Store, error) { return store, nil },
			CurrentCity: func() (*config.CityConfig, error) { return testCity, nil },
			Config:      func() (*config.Config, error) { return testCfg, nil },
		}
		cmd := NewCmdCompute(f, &resource.Pavement{}, nil)
		cmd.SilenceErrors, cmd.SilenceUsage = true, true
		cmd.SetArgs([]string{"--json", "city,area"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("roads compute: %v\n%s", err, stderr.String())
		}
		if strings.Contains(stdout.String(), "warning") {
			t.Errorf("a warning reached stdout:\n%s", stdout.String())
		}
		return stderr.String()
	}
	if got := warnings(map[string]float64{"w1": 11}); strings.Contains(got, "warning") {
		t.Errorf("every reading matched, got:\n%s", got)
	}
	got := warnings(map[string]float64{"w1": 11, "gone:1": 12, "gone:2": 13})
	if !strings.Contains(got, "warning: "+testCity.Name+": 2 stored width readings are of no road the city has now") {
		t.Errorf("stderr under --json:\n%s\nwant a warning naming the 2 readings", got)
	}
}
