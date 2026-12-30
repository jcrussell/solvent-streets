package export

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
	"github.com/jcrussell/solvent-streets/internal/logs"
	"github.com/jcrussell/solvent-streets/internal/metric"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/results"
)

var (
	mtRoads     = resource.TypeRoads
	mtParking   = resource.TypeParking
	mtSidewalks = resource.TypeSidewalks
	mtCombined  = resource.CombinedAll
)

// boundaryGeoJSON is a small square polygon (~111km × 111km in degrees, but
// area is computed in projected meters; the actual number isn't asserted on).
const boundaryGeoJSON = `{"type":"Polygon","coordinates":[[[-122.5,37.5],[-122.4,37.5],[-122.4,37.6],[-122.5,37.6],[-122.5,37.5]]]}`

func newMockEntry(totals map[resource.Type]results.Totals) CityEntry {
	store := &dbtest.MockStore{
		CityMetrics: totalsFixture(totals),
		GetBoundaryFunc: func(_ context.Context) (string, error) {
			return boundaryGeoJSON, nil
		},
	}
	return CityEntry{
		Config: &config.Config{},
		City:   config.CityConfig{Name: "Test City"},
		Store:  store,
		Slug:   "test-city",
	}
}

// TestBuildMeta_PrefersCombinedOverSum: when the
// "combined" totals exist, BuildMeta must use it for total_paved
// instead of the (overcounted) sum of per-resource rows.
func TestBuildMeta_PrefersCombinedOverSum(t *testing.T) {
	totals := map[resource.Type]results.Totals{
		mtRoads:     {Area: 1000},
		mtParking:   {Area: 500},
		mtSidewalks: {Area: 300},
		mtCombined:  {Area: 1500}, // less than 1800 sum because of buffer overlap
	}
	entry := newMockEntry(totals)
	meta, err := BuildMeta(context.Background(), entry, 0)
	if err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	if meta.TotalPaved != 1500 {
		t.Errorf("total_paved = %v; want 1500 (from combined row, not 1800 sum)", meta.TotalPaved)
	}
	statByType := map[string]float64{}
	for _, s := range meta.Stats {
		statByType[s.ResourceType] = s.Area
	}
	want := map[string]float64{"roads": 1000, "parking": 500, "sidewalks": 300}
	if diff := cmp.Diff(want, statByType); diff != "" {
		t.Errorf("per-resource cards (-want +got):\n%s", diff)
	}
}

func newMockEntryWithBoundary(totals map[resource.Type]results.Totals, boundary string) CityEntry {
	store := &dbtest.MockStore{
		CityMetrics: totalsFixture(totals),
		GetBoundaryFunc: func(_ context.Context) (string, error) {
			return boundary, nil
		},
	}
	return CityEntry{
		Config: &config.Config{},
		City:   config.CityConfig{Name: "Test City"},
		Store:  store,
		Slug:   "test-city",
	}
}

// TestBuildMeta_FallsBackToSumWhenCombinedMissing: with no combined totals
// stored, BuildMeta still produces a non-zero total_paved by summing
// per-resource rows. The sum overcounts buffer overlap, but reporting zero
// would be worse.
func TestBuildMeta_FallsBackToSumWhenCombinedMissing(t *testing.T) {
	totals := map[resource.Type]results.Totals{
		mtRoads:     {Area: 1000},
		mtParking:   {Area: 500},
		mtSidewalks: {Area: 300},
	}
	entry := newMockEntry(totals)
	meta, err := BuildMeta(context.Background(), entry, 0)
	if err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	if meta.TotalPaved != 1800 {
		t.Errorf("total_paved = %v; want 1800 (sum fallback)", meta.TotalPaved)
	}
}

// TestBuildMeta_SnapshotDateUsesPinnedComputedAt:
// for a pinned snapshot (snapshotID > 0) the snapshot_date must reflect that
// snapshot's computed_at, not today — otherwise the time-travel UI shows the
// render date for a months-old snapshot (and freezes it in the lifetime cache).
func TestBuildMeta_SnapshotDateUsesPinnedComputedAt(t *testing.T) {
	computed := time.Date(2025, 11, 3, 9, 30, 0, 0, time.UTC)
	store := &dbtest.MockStore{
		GetBoundaryFunc: func(_ context.Context) (string, error) { return boundaryGeoJSON, nil },
		ListSnapshotsFunc: func(_ context.Context) ([]db.SnapshotCity, error) {
			return []db.SnapshotCity{
				{ID: 7, CreatedAt: computed},
				{ID: 6, CreatedAt: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)},
			}, nil
		},
	}
	entry := CityEntry{
		Config: &config.Config{},
		City:   config.CityConfig{Name: "Test City"},
		Store:  store,
		Slug:   "test-city",
	}
	meta, err := BuildMeta(context.Background(), entry, 7)
	if err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	if want := "2025-11-03"; meta.SnapshotDate != want {
		t.Errorf("snapshot_date = %q; want %q (pinned snapshot's computed_at, not today)", meta.SnapshotDate, want)
	}
}

// TestBuildMeta_SnapshotDateLatestIsToday verifies the unpinned/latest path
// (snapshotID <= 0) still reports today's date.
func TestBuildMeta_SnapshotDateLatestIsToday(t *testing.T) {
	entry := newMockEntry(nil)
	meta, err := BuildMeta(context.Background(), entry, 0)
	if err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	if want := time.Now().Format(time.DateOnly); meta.SnapshotDate != want {
		t.Errorf("latest snapshot_date = %q; want today %q", meta.SnapshotDate, want)
	}
}

// TestBuildMeta_CarriesParkingSpaces: the parking stat in meta.json carries
// the compute pass's estimated space count; other resources omit the key.
func TestBuildMeta_CarriesParkingSpaces(t *testing.T) {
	entry := hexEntry(t, nil, map[resource.Type]results.Totals{
		rtRoads:      {Area: 1000, Features: 10},
		rtParkingAll: {Area: 300, Features: 3, Spaces: 42},
	})
	meta, err := BuildMeta(t.Context(), entry, 0)
	if err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	raw, err := json.Marshal(meta.Stats)
	if err != nil {
		t.Fatal(err)
	}
	var stats []map[string]any
	if err := json.Unmarshal(raw, &stats); err != nil {
		t.Fatal(err)
	}
	for _, st := range stats {
		switch st["resource_type"] {
		case "parking":
			if st["parking_spaces"] != float64(42) {
				t.Errorf("parking parking_spaces = %v; want 42", st["parking_spaces"])
			}
		default:
			if _, ok := st["parking_spaces"]; ok {
				t.Errorf("%v must omit parking_spaces", st["resource_type"])
			}
		}
	}
}

// TestBuildMeta_MissingResources: a resource whose
// compute had no features, or that was never computed, is named in
// missing_resources so the dashboard does not present it as a real zero.
func TestBuildMeta_MissingResources(t *testing.T) {
	entry := hexEntry(t, nil, map[resource.Type]results.Totals{
		rtRoads:                {Area: 1000, Features: 10},
		resource.TypeSidewalks: {Area: 0, Features: 0},
		// parking: never computed
	})
	meta, err := BuildMeta(t.Context(), entry, 0)
	if err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	if want := []string{"parking", "sidewalks"}; !slices.Equal(meta.MissingResources, want) {
		t.Errorf("MissingResources = %v; want %v", meta.MissingResources, want)
	}

	full := hexEntry(t, nil, map[resource.Type]results.Totals{
		rtRoads:                {Area: 1000, Features: 10},
		rtParkingAll:           {Area: 300, Features: 3},
		resource.TypeSidewalks: {Area: 200, Features: 5},
	})
	meta, err = BuildMeta(t.Context(), full, 0)
	if err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	raw, _ := json.Marshal(meta)
	if strings.Contains(string(raw), "missing_resources") {
		t.Errorf("a city with every layer must omit missing_resources: %s", raw)
	}
}

// TestBuildMeta_IngestFailures: a configured source
// whose newest attempt failed and that holds no rows is named per resource,
// whether the resource has data from another source (partial) or none
// (failed). A source with an earlier successful fetch keeps its rows and is
// not named, nor is a source the city no longer configures.
func TestBuildMeta_IngestFailures(t *testing.T) {
	entry := hexEntry(t, nil, map[resource.Type]results.Totals{
		rtRoads:                {Area: 1000, Features: 10},
		rtParkingAll:           {Area: 300, Features: 3},
		resource.TypeSidewalks: {Area: 0, Features: 0},
	})
	entry.City.Overpass = true
	entry.City.ArcGISURL = "https://example.com/query"
	failed := db.IngestAttempt{Outcome: db.IngestFailed, Error: "502 Gateway Timeout"}
	ok := db.IngestAttempt{Outcome: db.IngestOK, FeatureCount: 903}
	entry.Store.(*dbtest.MockStore).IngestHistoryFunc = func(context.Context) ([]db.IngestHistory, error) {
		return []db.IngestHistory{
			{Input: "parking", Source: "overpass", Latest: failed, LastFailure: &failed, LastSuccess: &ok},
			{Input: "roads", Source: "arcgis", Latest: ok, LastSuccess: &ok},
			{Input: "roads", Source: "overpass", Latest: failed, LastFailure: &failed},
			{Input: "roads", Source: "tigerweb", Latest: failed, LastFailure: &failed},
			{Input: "sidewalks", Source: "overpass", Latest: failed, LastFailure: &failed},
		}, nil
	}
	meta, err := BuildMeta(t.Context(), entry, 0)
	if err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	want := map[string][]string{"roads": {"overpass"}, "sidewalks": {"overpass"}}
	if !maps.EqualFunc(meta.FailingSources, want, slices.Equal) {
		t.Errorf("FailingSources = %v; want %v", meta.FailingSources, want)
	}

	entry.Store.(*dbtest.MockStore).IngestHistoryFunc = func(context.Context) ([]db.IngestHistory, error) {
		return nil, errors.New("database is locked")
	}
	if _, err := BuildMeta(t.Context(), entry, 0); err == nil {
		t.Error("BuildMeta swallowed an ingest-history error; serve would cache the partial meta")
	}
}

// TestBuildMeta_EmptyResources: a missing layer every
// configured source answered empty for is named with those sources, so the
// dashboard and check-site can say upstream maps none rather than asking for
// a re-ingest. A layer with a source never asked, or one that failed, or one
// with data, is not named.
func TestBuildMeta_EmptyResources(t *testing.T) {
	entry := hexEntry(t, nil, map[resource.Type]results.Totals{
		rtRoads:                {Area: 1000, Features: 10},
		rtParkingAll:           {Area: 0, Features: 0},
		resource.TypeSidewalks: {Area: 0, Features: 0},
	})
	entry.City.Overpass = true
	empty := db.IngestAttempt{Outcome: db.IngestEmpty}
	failed := db.IngestAttempt{Outcome: db.IngestFailed, Error: "502"}
	history := []db.IngestHistory{
		{Input: "parking", Source: "overpass", Latest: failed, LastFailure: &failed},
		{Input: "roads", Source: "overpass", Latest: empty, LastSuccess: &empty},
		{Input: "sidewalks", Source: "overpass", Latest: empty, LastSuccess: &empty},
	}
	entry.Store.(*dbtest.MockStore).IngestHistoryFunc = func(context.Context) ([]db.IngestHistory, error) {
		return history, nil
	}
	meta, err := BuildMeta(t.Context(), entry, 0)
	if err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	want := map[string][]string{"sidewalks": {"overpass"}}
	if !maps.EqualFunc(meta.EmptySources, want, slices.Equal) {
		t.Errorf("EmptySources = %v; want %v", meta.EmptySources, want)
	}
	if !slices.Contains(meta.MissingResources, "sidewalks") {
		t.Errorf("an empty layer must stay in MissingResources (kept out of rankings): %v", meta.MissingResources)
	}

	// A second configured source never asked: the layer is not known empty.
	entry.City.ArcGISURL = "https://example.com/query"
	if meta, err = BuildMeta(t.Context(), entry, 0); err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	if len(meta.EmptySources) != 0 {
		t.Errorf("EmptySources = %v; want none while arcgis has not answered", meta.EmptySources)
	}
}

// TestBuildMeta_StampFromTheView: an export pins each city to its snapshot
// with snapshotID 0, so meta.json dates the data and names the snapshot from
// the view (ViewSnapshot) rather than reporting today; a latest compute is
// marked and dated by its newest run.
func TestBuildMeta_StampFromTheView(t *testing.T) {
	created := time.Date(2025, 11, 3, 9, 30, 0, 0, time.UTC)
	entry := newMockEntry(nil)
	entry.Store.(*dbtest.MockStore).ViewSnapshotFunc = func(context.Context) (*db.SnapshotCity, error) {
		return &db.SnapshotCity{ID: 9, Name: "v0.5.0", CreatedAt: created}, nil
	}
	meta, err := BuildMeta(context.Background(), entry, 0)
	if err != nil {
		t.Fatal(err)
	}
	if meta.SnapshotDate != "2025-11-03" || meta.Snapshot != "v0.5.0" || meta.LatestCompute {
		t.Errorf("snapshot view stamp = (%q, %q, %v), want (2025-11-03, v0.5.0, false)", meta.SnapshotDate, meta.Snapshot, meta.LatestCompute)
	}

	// Only a snapshot from before unpaved roads were left out counts them.
	for epoch, want := range map[int]bool{config.PavedRoadsEpoch - 1: true, config.PavedRoadsEpoch: false} {
		entry.Store.(*dbtest.MockStore).ViewSnapshotFunc = func(context.Context) (*db.SnapshotCity, error) {
			return &db.SnapshotCity{ID: 9, CreatedAt: created, ComputeEpoch: epoch}, nil
		}
		if meta, err := BuildMeta(t.Context(), entry, 0); err != nil || meta.CountsUnpaved != want {
			t.Errorf("epoch %d: counts_unpaved = %v (%v), want %v", epoch, meta.CountsUnpaved, err, want)
		}
	}

	latest := LatestComputeEntry(newMockEntry(nil), []db.LatestPart{
		{Part: "roads", RunID: 1, ComputedAt: created},
		{Part: "parking", RunID: 2, ComputedAt: created.AddDate(0, 1, 0)},
	})
	meta, err = BuildMeta(context.Background(), latest, 0)
	if err != nil {
		t.Fatal(err)
	}
	if meta.SnapshotDate != "2025-12-03" || meta.Snapshot != "" || !meta.LatestCompute {
		t.Errorf("latest compute stamp = (%q, %q, %v), want (2025-12-03, \"\", true)", meta.SnapshotDate, meta.Snapshot, meta.LatestCompute)
	}
	b, _ := json.Marshal(MetaJSON{})
	if strings.Contains(string(b), `"snapshot"`) || strings.Contains(string(b), "latest_compute") {
		t.Errorf("empty meta marshals %s; snapshot and latest_compute must be omitempty", b)
	}
}

// degenerateBoundaryGeoJSON is a two-part boundary whose second part is a
// collapsed ring that cleaning drops (see geo's
// TestGeoJSONToProjectedGeometryDropped_MultiPolygon).
const degenerateBoundaryGeoJSON = `{"type":"MultiPolygon","coordinates":[` +
	`[[[-121.77,37.68],[-121.76,37.68],[-121.76,37.69],[-121.77,37.69],[-121.77,37.68]]],` +
	`[[[-121.50,37.50],[-121.50,37.50],[-121.50,37.50],[-121.50,37.50]]]]}`

// TestBoundaryArea_DegenerateNoteNamesCity: the export-side "dropped
// degenerate sub-polygons" record must say which city it is about, or an
// operator cannot tell which source to fix. It is logged at info, below the default
// level, so a plain export prints no raw log line for it.
func TestBoundaryArea_DegenerateNoteNamesCity(t *testing.T) {
	var buf, quiet bytes.Buffer
	ctx := logs.WithLogger(context.Background(), slog.New(slog.NewTextHandler(&buf, nil)))
	atDefault := logs.WithLogger(context.Background(),
		slog.New(slog.NewTextHandler(&quiet, &slog.HandlerOptions{Level: slog.LevelWarn})))
	if _, err := BuildMeta(atDefault, newMockEntryWithBoundary(nil, degenerateBoundaryGeoJSON), 0); err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	if quiet.Len() > 0 {
		t.Errorf("a logger at the default warn level printed %q, want nothing", quiet.String())
	}

	entry := newMockEntryWithBoundary(nil, degenerateBoundaryGeoJSON)
	entry.City.Name = "Degenerate Town"
	if _, err := BuildMeta(ctx, entry, 0); err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	if want := `city="Degenerate Town"`; !strings.Contains(buf.String(), want) {
		t.Errorf("record lacks %s; log:\n%s", want, buf.String())
	}
}

// TestCompareMeta_KeepsMissingAndFailingLayers: compare.json's slice of a
// city's meta.json carries the layers the city has no data for, or only part
// of, so Compare and Aggregate leave it out of a ranking from the rollup as
// they do from the per-city file, instead of ranking the gap as a zero.
func TestCompareMeta_KeepsMissingAndFailingLayers(t *testing.T) {
	meta := MetaJSON{
		MissingResources: []string{"sidewalks"},
		FailingSources:   map[string][]string{"roads": {"overpass"}, "sidewalks": {"overpass"}},
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	var got compareMeta
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.MissingResources, meta.MissingResources) {
		t.Errorf("missing_resources = %v, want %v", got.MissingResources, meta.MissingResources)
	}
	if diff := cmp.Diff(meta.FailingSources, got.FailingSources); diff != "" {
		t.Errorf("failing_sources (-want +got):\n%s", diff)
	}
	// They reach the rollup's bytes under meta.json's keys, which is what
	// the page reads.
	out, err := json.Marshal(CompareCity{Slug: "alpha-ca", Meta: &got})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"missing_resources":["sidewalks"]`, `"failing_sources":{`} {
		if !strings.Contains(string(out), key) {
			t.Errorf("compare.json entry lacks %s: %s", key, out)
		}
	}
}

// TestCompareMeta_KeepsDateAndLengths: the rollup carries meta.json's date,
// which Compare counts forecast years from, and each stat's length.
func TestCompareMeta_KeepsDateAndLengths(t *testing.T) {
	raw, err := json.Marshal(MetaJSON{
		SnapshotDate: "2019-05-01",
		Stats:        []StatJSON{{ResourceType: "roads", LengthM: 2000}},
		CityStats:    []StatJSON{{ResourceType: "roads", LengthM: 1000}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var got compareMeta
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(CompareCity{Slug: "alpha-ca", Meta: &got})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"snapshot_date":"2019-05-01"`, `"length_m":2000`, `"length_m":1000`} {
		if !strings.Contains(string(out), want) {
			t.Errorf("compare.json entry lacks %s: %s", want, out)
		}
	}
}

// TestCompareMeta_KeepsResidents: the rollup carries meta.json's count of
// residents, so Compare shows the Data tab's.
func TestCompareMeta_KeepsResidents(t *testing.T) {
	total := 94829.12
	raw, err := json.Marshal(MetaJSON{Metrics: map[string]MetricSummaryJSON{metric.Population: {Total: &total}}})
	if err != nil {
		t.Fatal(err)
	}
	var got compareMeta
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if want := `"metrics":{"population":{"total":94829.12}}`; !strings.Contains(string(out), want) {
		t.Errorf("compare.json meta lacks %s: %s", want, out)
	}
}
