package results

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
	"github.com/jcrussell/solvent-streets/internal/resource"
)

var (
	roads       = resource.TypeRoads
	roadsCity   = resource.TypeRoads.With(resource.ScopeCity)
	parking     = resource.TypeParking
	parkingCity = resource.TypeParking.With(resource.ScopeCity)
)

// TestRoundTrip: what the row builders write, the loaders read back, through
// the store's own ordering.
func TestRoundTrip(t *testing.T) {
	ctx := context.Background()
	store := &dbtest.MockStore{}
	rows := append(TotalRows(roads, Totals{Area: 1000, Features: 4}),
		CohortRows(roads, []Cohort{{Class: "residential", Area: 700, Features: 3}, {Class: "primary", Area: 300, Features: 1}})...)
	rows = append(rows, TotalRows(parkingCity, Totals{Area: 50, Features: 2, Spaces: 9})...)
	if err := store.SaveCityMetrics(ctx, 7, rows); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveHexMetrics(ctx, 7, HexCoverageRows(roads, []HexCoverage{{HexID: "b", Area: 2, Share: 0.2}, {HexID: "a", Area: 1, Share: 0.1}})); err != nil {
		t.Fatal(err)
	}

	totals, cohorts, err := Load(ctx, store, []resource.Type{roads, roadsCity, parkingCity})
	if err != nil {
		t.Fatal(err)
	}
	wantTotals := map[resource.Type]Totals{
		roads:       {Area: 1000, Features: 4, RunID: 7},
		parkingCity: {Area: 50, Features: 2, Spaces: 9, RunID: 7},
	}
	if diff := cmp.Diff(wantTotals, totals); diff != "" {
		t.Errorf("totals (-want +got):\n%s", diff)
	}
	// Cohorts come back ordered by class, whatever order they were written in.
	wantCohorts := map[resource.Type][]Cohort{
		roads: {{Class: "primary", Area: 300, Features: 1}, {Class: "residential", Area: 700, Features: 3}},
	}
	if diff := cmp.Diff(wantCohorts, cohorts); diff != "" {
		t.Errorf("cohorts (-want +got):\n%s", diff)
	}

	if _, ok, err := LoadTotal(ctx, store, roadsCity); err != nil || ok {
		t.Errorf("LoadTotal(roads:city) = (_, %v, %v), want not computed", ok, err)
	}
	cov, err := LoadHexCoverage(ctx, store, roads)
	if err != nil {
		t.Fatal(err)
	}
	if want := []HexCoverage{{HexID: "a", Area: 1, Share: 0.1}, {HexID: "b", Area: 2, Share: 0.2}}; !slices.Equal(cov, want) {
		t.Errorf("coverage = %+v, want %+v (by hex id)", cov, want)
	}
	if ok, err := HasHexCoverage(ctx, store, []resource.Type{parking, roads}); err != nil || !ok {
		t.Errorf("HasHexCoverage(parking, roads) = (%v, %v), want true", ok, err)
	}
	if ok, _ := HasHexCoverage(ctx, store, []resource.Type{parking}); ok {
		t.Error("HasHexCoverage(parking) = true, want false")
	}
}

// TestTotalRows_SpacesOnlyForParking: every total is written even when 0 (a
// missing row means never computed), and parking_spaces only for parking.
func TestTotalRows_SpacesOnlyForParking(t *testing.T) {
	metrics := func(rows []db.CityMetric) []string {
		var out []string
		for _, r := range rows {
			out = append(out, r.Metric)
		}
		return out
	}
	if got := metrics(TotalRows(roads, Totals{})); !slices.Equal(got, []string{"paved_area", "feature_count"}) {
		t.Errorf("roads rows = %v", got)
	}
	if got := metrics(TotalRows(parkingCity, Totals{})); !slices.Equal(got, []string{"paved_area", "feature_count", "parking_spaces"}) {
		t.Errorf("parking:city rows = %v", got)
	}
}

// TestTotals_SidewalkLength: a sidewalks total writes its length, 0 included,
// and reads it back; a total stored without the row reads as having none, so
// a reader can tell "no sidewalk inside" from "stored before lengths were".
func TestTotals_SidewalkLength(t *testing.T) {
	ctx := context.Background()
	sidewalks := resource.TypeSidewalks
	for _, length := range []float64{0, 1234.5} {
		store := &dbtest.MockStore{}
		if err := store.SaveCityMetrics(ctx, 1, TotalRows(sidewalks, Totals{Area: 10, Features: 2, Length: length})); err != nil {
			t.Fatal(err)
		}
		got, ok, err := LoadTotal(ctx, store, sidewalks)
		if err != nil || !ok || !got.HasLength || got.Length != length {
			t.Errorf("length %v read back as %+v (ok %v, err %v)", length, got, ok, err)
		}
	}
	store := &dbtest.MockStore{}
	rows := TotalRows(sidewalks, Totals{Area: 10, Features: 2, Length: 99})
	if err := store.SaveCityMetrics(ctx, 1, rows[:2]); err != nil {
		t.Fatal(err)
	}
	if got, _, err := LoadTotal(ctx, store, sidewalks); err != nil || got.HasLength || got.Length != 0 || got.Area != 10 {
		t.Errorf("a total without the length row read as %+v (err %v), want no length", got, err)
	}
	if rows := TotalRows(roads, Totals{Length: 5}); len(rows) != 2 {
		t.Errorf("roads total wrote %d rows, want no length row: %+v", len(rows), rows)
	}
}

// TestPivot_NewerRunWins: should two runs in one view both write a subject,
// the newer run's totals and cohorts are read, never a mix.
func TestPivot_NewerRunWins(t *testing.T) {
	var rows []db.CityMetric
	for _, r := range []struct {
		run  int64
		area float64
	}{{2, 200}, {1, 100}} {
		for _, m := range append(TotalRows(roads, Totals{Area: r.area}), CohortRows(roads, []Cohort{{Class: "primary", Area: r.area}, {Class: "service", Area: r.area}})...) {
			m.RunID = r.run
			rows = append(rows, m)
		}
	}
	// The store's order: subject, class, metric, run.
	slices.SortStableFunc(rows, func(a, b db.CityMetric) int {
		if a.Class != b.Class {
			if a.Class < b.Class {
				return -1
			}
			return 1
		}
		if a.Metric != b.Metric {
			if a.Metric < b.Metric {
				return -1
			}
			return 1
		}
		return int(a.RunID - b.RunID)
	})
	totals, cohorts := pivot(rows)
	if got := totals[roads]; got.Area != 200 || got.RunID != 2 {
		t.Errorf("totals = %+v, want run 2's 200", got)
	}
	want := []Cohort{{Class: "primary", Area: 200}, {Class: "service", Area: 200}}
	if diff := cmp.Diff(want, cohorts[roads]); diff != "" {
		t.Errorf("cohorts (-want +got):\n%s", diff)
	}
}

// NewestRun keeps each subject's rows of its newest run, so a subject an
// older run wrote does not hide another's, and a newer run's rows are never
// mixed with an older one's.
func TestNewestRun(t *testing.T) {
	row := func(subject, class string, run int64) db.CityMetric {
		return db.CityMetric{Metric: "paved_area", Subject: subject, Class: class, RunID: run}
	}
	rows := []db.CityMetric{
		row("roads", "", 1), row("roads", "", 2), row("roads", "primary", 1),
		row("roads:city", "", 1), row("parking", "", 3),
	}
	want := []db.CityMetric{row("roads", "", 2), row("roads:city", "", 1), row("parking", "", 3)}
	if diff := cmp.Diff(want, NewestRun(rows)); diff != "" {
		t.Errorf("NewestRun (-want +got):\n%s", diff)
	}
}

// LoadRoadWidths reads the newer run's summary when two runs write the
// subject, the older run's classes included.
func TestLoadRoadWidths_NewerRunWins(t *testing.T) {
	var rows []db.CityMetric
	for _, r := range []struct {
		run     int64
		classes []string
	}{{1, []string{"", "primary", "service"}}, {2, []string{"", "primary"}}} {
		var widths []RoadWidth
		for _, c := range r.classes {
			widths = append(widths, RoadWidth{Class: c, Length: float64(r.run)})
		}
		for _, m := range RoadWidthRows(roads, widths) {
			m.RunID = r.run
			rows = append(rows, m)
		}
	}
	got, err := LoadRoadWidths(context.Background(), &dbtest.MockStore{CityMetrics: rows}, roads)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Length != 2 || got[1].Class != "primary" || got[1].Length != 2 {
		t.Errorf("LoadRoadWidths = %+v, want run 2's total and primary alone", got)
	}
}

// PavedArea prefers the combined (de-duplicated) total in the asked scope and
// otherwise sums that scope's per-resource totals.
func TestPavedArea(t *testing.T) {
	ctx := context.Background()
	var rows []db.CityMetric
	rows = append(rows, TotalRows(resource.TypeRoads, Totals{Area: 100})...)
	rows = append(rows, TotalRows(resource.TypeParking, Totals{Area: 30})...)
	rows = append(rows, TotalRows(resource.TypeRoads.With(resource.ScopeCity), Totals{Area: 60})...)
	store := &dbtest.MockStore{CityMetrics: rows}

	area, deduped, err := PavedArea(ctx, store, resource.ScopeAll)
	if err != nil || deduped || area != 130 {
		t.Errorf("no combined total: got (%v, %v, %v), want the per-resource sum 130, not de-duplicated", area, deduped, err)
	}
	area, deduped, err = PavedArea(ctx, store, resource.ScopeCity)
	if err != nil || deduped || area != 60 {
		t.Errorf("city scope: got (%v, %v, %v), want 60", area, deduped, err)
	}

	store.CityMetrics = append(store.CityMetrics, TotalRows(resource.CombinedAll, Totals{Area: 120})...)
	area, deduped, err = PavedArea(ctx, store, resource.ScopeAll)
	if err != nil || !deduped || area != 120 {
		t.Errorf("with a combined total: got (%v, %v, %v), want 120, de-duplicated", area, deduped, err)
	}
	if area, deduped, _ = PavedArea(ctx, store, resource.ScopeCity); deduped || area != 60 {
		t.Errorf("an all-scope combined total must not answer for the city scope: got (%v, %v)", area, deduped)
	}

	failing := &dbtest.MockStore{ListCityMetricsFunc: func(context.Context, []string) ([]db.CityMetric, error) {
		return nil, errors.New("db unavailable")
	}}
	if _, _, err := PavedArea(ctx, failing, resource.ScopeAll); err == nil {
		t.Error("a read failure must be returned, not reported as zero area")
	}
}

// TestParking_RoundTrip: what a parking total is made of reads back as
// written, kinds in order, beside the total and cohort rows of the same
// subject; and those still pivot to the one total and the one "parking"
// cohort the forecast reads, whatever kinds are stored with them.
func TestParking_RoundTrip(t *testing.T) {
	ctx := context.Background()
	store := &dbtest.MockStore{}
	want := Parking{
		Lots: 7, TaggedSpaces: 40,
		Kinds: []ParkingKind{
			{Kind: "multi_story", Lots: 1, Area: 700, Spaces: 80},
			{Kind: "surface", Lots: 5, Area: 3500, Spaces: 100},
			{Kind: "underground", Lots: 1, Area: 0, Spaces: 60},
		},
		SurfaceSizes: Quantiles{100, 300, 500, 900, 1700}, HasSizes: true,
	}
	rows := append(TotalRows(parking, Totals{Area: 4000, Features: 9, Spaces: 240}),
		CohortRows(parking, []Cohort{{Class: "parking", Area: 4000, Features: 9}})...)
	if err := store.SaveCityMetrics(ctx, 1, append(rows, ParkingRows(parking, want)...)); err != nil {
		t.Fatal(err)
	}
	got, ok, err := LoadParking(ctx, store, parking)
	if err != nil || !ok {
		t.Fatalf("LoadParking: ok %v, err %v", ok, err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("parking read back differently (-want +got):\n%s", diff)
	}

	totals, cohorts, err := Load(ctx, store, []resource.Type{parking})
	if err != nil {
		t.Fatal(err)
	}
	if tot := totals[parking]; tot.Area != 4000 || tot.Features != 9 || tot.Spaces != 240 {
		t.Errorf("total beside the kinds = %+v, want area 4000, 9 features, 240 spaces", tot)
	}
	if diff := cmp.Diff([]Cohort{{Class: "parking", Area: 4000, Features: 9}}, cohorts[parking]); diff != "" {
		t.Errorf("cohorts beside the kinds (-want +got):\n%s", diff)
	}
}

// TestParking_ZerosAndAbsence: a city with no parking inside its boundary
// stores that (a count of 0 and no sizes); a total stored before the kinds
// were reads as not having them.
func TestParking_ZerosAndAbsence(t *testing.T) {
	ctx := context.Background()
	store := &dbtest.MockStore{}
	if err := store.SaveCityMetrics(ctx, 1, ParkingRows(parkingCity, Parking{})); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := LoadParking(ctx, store, parkingCity); err != nil || !ok || got.Lots != 0 || got.HasSizes || len(got.Kinds) != 0 {
		t.Errorf("empty parking read as %+v (ok %v, err %v)", got, ok, err)
	}
	old := &dbtest.MockStore{}
	if err := old.SaveCityMetrics(ctx, 1, TotalRows(parking, Totals{Area: 10, Features: 1, Spaces: 3})); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := LoadParking(ctx, old, parking); err != nil || ok {
		t.Errorf("a total stored without the kinds: ok %v, err %v, want not ok", ok, err)
	}
}
