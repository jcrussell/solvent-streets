package services

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
	"github.com/jcrussell/solvent-streets/internal/metric"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/services"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"
)

const testBoundary = `{"type":"Polygon","coordinates":[[[-121.78,37.675],[-121.75,37.675],[-121.75,37.69],[-121.78,37.69],[-121.78,37.675]]]}`

var testCity = &config.CityConfig{Name: "Livermore, CA", Overpass: true}

func testCfg() *config.Config {
	return &config.Config{ConfigID: "test", Cities: []config.CityConfig{*testCity}}
}

// fixtureStore holds one straight road (two segments) and one fire station
// beside it. No roads compute is mocked: coverage routes over the road
// features and needs none. Saved rows are recorded with the producer of the
// run they were saved under (in Metric's place for an empty save, see
// below), and each committed manifest is appended to *commits when non-nil.
func fixtureStore(saved *[]db.HexMetric, commits *[]map[string]int64) *dbtest.MockStore {
	runs := map[int64]string{}
	var next int64
	return &dbtest.MockStore{
		GetBoundaryFunc: func(context.Context) (string, error) { return testBoundary, nil },
		ListFeaturesFunc: func(_ context.Context, rt resource.Type) ([]db.Feature, error) {
			if rt == resource.TypeRoads {
				return []db.Feature{{
					ID: "osm:way:1", ResourceType: rt, SourceAPI: "overpass",
					Tags:         map[string]string{"highway": "residential"},
					GeometryJSON: `{"type":"LineString","coordinates":[[-121.7750000,37.6800000],[-121.7650000,37.6800000],[-121.7550000,37.6800000]]}`,
				}}, nil
			}
			if rt == resource.FacilityType("fire") {
				return []db.Feature{{
					ID: "osm:node:9", ResourceType: rt, Name: "Station 9", SourceAPI: "overpass",
					GeometryJSON: `{"type":"Point","coordinates":[-121.7750000,37.6805000]}`,
				}}, nil
			}
			return nil, nil
		},
		CreateRunFunc: func(_ context.Context, producer, hash string, _ map[string]string) (*db.Run, error) {
			next++
			runs[next] = producer
			return &db.Run{ID: next, Producer: producer, ConfigHash: hash}, nil
		},
		SaveHexMetricsFunc: func(_ context.Context, runID int64, rows []db.HexMetric) error {
			if runs[runID] != db.ServiceProducer("fire") {
				return fmt.Errorf("metrics saved under run %d (%q), want a %q run", runID, runs[runID], db.ServiceProducer("fire"))
			}
			for _, r := range rows {
				r.RunID = runID
				*saved = append(*saved, r)
			}
			if len(rows) == 0 {
				*saved = append(*saved, db.HexMetric{Metric: metric.FireResponseS, RunID: runID, HexID: "<empty>"})
			}
			return nil
		},
		CommitLatestFunc: func(_ context.Context, _ string, parts map[string]int64) error {
			if commits != nil {
				*commits = append(*commits, parts)
			}
			return nil
		},
	}
}

// committedOnlyFire reports whether commits is exactly one snapshot that
// swaps in only the fire part, filled by runID.
func committedOnlyFire(commits []map[string]int64, runID int64) bool {
	return len(commits) == 1 && len(commits[0]) == 1 && commits[0][db.ServiceProducer("fire")] == runID
}

func testFactory(store db.Store) *cmdutil.Factory {
	ios, _, _, _ := iostreams.Test()
	return &cmdutil.Factory{
		IOStreams:   ios,
		CityDB:      func() (db.Store, error) { return store, nil },
		CurrentCity: func() (*config.CityConfig, error) { return testCity, nil },
		Config:      func() (*config.Config, error) { return testCfg(), nil },
	}
}

// TestServicesCompute_StoresFireMetric drives `pvmt services compute` end to
// end over the mock store: every saved row is the fire metric under one fire
// run, that run is committed as the snapshot's only new part, every row
// carries at least the turnout and references the station, and the hex
// nearest the station is faster than one at the far end of the road.
func TestServicesCompute_StoresFireMetric(t *testing.T) {
	var saved []db.HexMetric
	var commits []map[string]int64
	f := testFactory(fixtureStore(&saved, &commits))
	cmd := NewCmdServices(f)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetArgs([]string{"compute"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if len(saved) == 0 {
		t.Fatal("no hex metrics saved")
	}
	spec := services.Registry["fire"]
	var minV, maxV = saved[0].Value, saved[0].Value
	for _, m := range saved {
		if m.Metric != metric.FireResponseS || m.RunID != saved[0].RunID || m.Ref != "osm:node:9" {
			t.Fatalf("row %+v: want metric %s under one run referencing osm:node:9", m, metric.FireResponseS)
		}
		if m.Value < spec.TurnoutS {
			t.Errorf("row %+v below turnout %v", m, spec.TurnoutS)
		}
		minV, maxV = min(minV, m.Value), max(maxV, m.Value)
	}
	if maxV <= minV {
		t.Errorf("expected a spread of response times along the road, got min=max=%v", minV)
	}
	if !committedOnlyFire(commits, saved[0].RunID) {
		t.Errorf("commits = %v, want one snapshot swapping in only %s = run %d", commits, db.ServiceProducer("fire"), saved[0].RunID)
	}
}

func TestServicesCompute_UnknownServiceIsFlagError(t *testing.T) {
	var saved []db.HexMetric
	f := testFactory(fixtureStore(&saved, nil))
	cmd := NewCmdServices(f)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetArgs([]string{"compute", "--service", "police"})
	err := cmd.Execute()
	// A usage error (exit 2) quoting the value it does not know.
	var fe *cmdutil.FlagError
	if !errors.As(err, &fe) || !strings.Contains(err.Error(), `"police"`) {
		t.Fatalf("expected an unknown-service flag error naming police, got %v", err)
	}
	if len(saved) != 0 {
		t.Error("nothing must be saved for an unknown service")
	}
}

// TestServicesCompute_NoFacilitiesIsNoResults: without stations the city is an
// empty result (exit 3 / silent skip in `all`), not a failure, and the
// service's part is removed: a city whose stations disappeared must not keep
// publishing the coverage they produced.
func TestServicesCompute_NoFacilitiesIsNoResults(t *testing.T) {
	var saved []db.HexMetric
	var commits []map[string]int64
	store := fixtureStore(&saved, &commits)
	inner := store.ListFeaturesFunc
	store.ListFeaturesFunc = func(ctx context.Context, rt resource.Type) ([]db.Feature, error) {
		if rt.IsFacility() {
			return nil, nil
		}
		return inner(ctx, rt)
	}
	f := testFactory(store)
	err := RunComputeForCity(context.Background(), f, "fire", nil, nil)
	if err == nil || !strings.Contains(err.Error(), cmdutil.ErrNoResults.Error()) {
		t.Fatalf("expected ErrNoResults, got %v", err)
	}
	if len(commits) != 1 || len(commits[0]) != 1 || commits[0][db.ServiceProducer("fire")] != 0 {
		t.Errorf("commits = %v, want one dropping the fire part (service:fire: 0)", commits)
	}
	if len(saved) != 0 {
		t.Errorf("saved %d metric rows with no facilities", len(saved))
	}
}

// TestServicesCompute_ConfigFacilityAndOverrides: a [[cities.facilities]]
// station is routed from like an OSM one (referenced as config:fire:0), and a
// [[services]] override changes the turnout every row carries.
func TestServicesCompute_ConfigFacilityAndOverrides(t *testing.T) {
	var saved []db.HexMetric
	store := fixtureStore(&saved, nil)
	inner := store.ListFeaturesFunc
	store.ListFeaturesFunc = func(ctx context.Context, rt resource.Type) ([]db.Feature, error) {
		if rt.IsFacility() {
			return nil, nil
		}
		return inner(ctx, rt)
	}
	f := testFactory(store)
	city := *testCity
	city.Facilities = []config.FacilityConfig{{Service: "fire", Name: "Manual", Lat: 37.6805, Lon: -121.755}}
	f.CurrentCity = func() (*config.CityConfig, error) { return &city, nil }
	f.Config = func() (*config.Config, error) {
		cfg := testCfg()
		cfg.Services = []config.ServiceOverride{{Name: "fire", TurnoutS: new(200.0)}}
		return cfg, nil
	}
	if err := RunComputeForCity(context.Background(), f, "fire", nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(saved) == 0 {
		t.Fatal("no rows saved from the config facility")
	}
	for _, m := range saved {
		if m.Ref != services.ConfigFacilityID("fire", -121.755, 37.6805) {
			t.Fatalf("row %+v should reference the config facility", m)
		}
		if m.Value < 200 {
			t.Fatalf("row %+v below the overridden 200 s turnout", m)
		}
	}
}

// TestServicesCompute_CanceledSavesNothing pins the guard between routing
// and persistence: the context is canceled from inside a store callback, so
// the pre-check passes and routing runs under a canceled ctx; the
// post-routing ctx.Err() check is what must stop the save.
func TestServicesCompute_CanceledSavesNothing(t *testing.T) {
	var saved []db.HexMetric
	var commits []map[string]int64
	store := fixtureStore(&saved, &commits)
	ctx, cancel := context.WithCancel(context.Background())
	inner := store.GetBoundaryFunc
	store.GetBoundaryFunc = func(ctx context.Context) (string, error) {
		cancel() // after inputs are loaded, before routing
		return inner(ctx)
	}
	f := testFactory(store)
	err := RunComputeForCity(ctx, f, "fire", nil, nil)
	if err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("expected a cancellation error, got %v", err)
	}
	if len(saved) != 0 {
		t.Errorf("canceled run persisted %d rows", len(saved))
	}
	if len(commits) != 0 {
		t.Errorf("canceled run committed %v", commits)
	}
}

// TestServicesCompute_ZeroTurnoutIsHonored: [[services]] turnout_s = 0
// stores travel time alone, so every hex comes out exactly the registry
// turnout faster than with no override, rather than the 0 being read as
// "unset" and the default staying in force.
func TestServicesCompute_ZeroTurnoutIsHonored(t *testing.T) {
	byHex := func(override []config.ServiceOverride) map[string]float64 {
		t.Helper()
		var saved []db.HexMetric
		f := testFactory(fixtureStore(&saved, nil))
		f.Config = func() (*config.Config, error) {
			cfg := testCfg()
			cfg.Services = override
			return cfg, nil
		}
		if err := RunComputeForCity(context.Background(), f, "fire", nil, nil); err != nil {
			t.Fatal(err)
		}
		out := map[string]float64{}
		for _, m := range saved {
			out[m.HexID] = m.Value
		}
		return out
	}
	def := byHex(nil)
	zero := byHex([]config.ServiceOverride{{Name: "fire", TurnoutS: new(0.0)}})
	if len(def) == 0 || len(zero) != len(def) {
		t.Fatalf("default run stored %d hexes, turnout 0 run %d; want the same non-empty set", len(def), len(zero))
	}
	turnout := services.Registry["fire"].TurnoutS
	for id, v := range def {
		if got := zero[id]; math.Abs(v-got-turnout) > 1e-9 {
			t.Errorf("hex %s: %v s with turnout_s = 0, want %v (default %v minus the %v s turnout)", id, got, v-turnout, v, turnout)
		}
	}
}

// TestServicesCompute_NoReachCommitsEmptyRun: when routing reaches no hex
// (the only station is beyond the snap radius) a fire run with no times is
// still committed, so the snapshot's fire part hides the previous run's
// coverage instead of carrying it forward. The hexes on the network are
// recorded as unreachable.
func TestServicesCompute_NoReachCommitsEmptyRun(t *testing.T) {
	var saved []db.HexMetric
	var commits []map[string]int64
	store := fixtureStore(&saved, &commits)
	inner := store.ListFeaturesFunc
	store.ListFeaturesFunc = func(ctx context.Context, rt resource.Type) ([]db.Feature, error) {
		if rt.IsFacility() {
			return []db.Feature{{ID: "osm:node:far", ResourceType: rt, Name: "Far", SourceAPI: "overpass",
				GeometryJSON: `{"type":"Point","coordinates":[-121.7750000,37.6880000]}`}}, nil // ~900 m north of the road
		}
		return inner(ctx, rt)
	}
	f := testFactory(store)
	ios, _, out, errOut := iostreams.Test()
	f.IOStreams = ios
	if err := RunComputeForCity(context.Background(), f, "fire", nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(saved) == 0 {
		t.Fatal("expected the network's hexes saved as unreachable, got nothing")
	}
	// No station routed, so there is no coverage figure to print: a 0% would
	// measure the missing station, and the export shows none either.
	if strings.Contains(out.String(), "%") {
		t.Errorf("printed a within-threshold share with no station routing:\n%s", out.String())
	}
	// Three warnings: the missing routing roads (with the command that
	// fetches them), the station, which names it and not the city, and last
	// the summary, which names the service and the city left without a
	// coverage figure.
	warned := warningLines(errOut.String())
	if len(warned) != 3 || !strings.Contains(warned[0], "'pvmt services ingest'") ||
		!strings.Contains(warned[1], "osm:node:far") || strings.Contains(warned[1], testCity.Name) ||
		!strings.Contains(warned[2], "fire") || !strings.Contains(warned[2], testCity.Name) || strings.Contains(warned[2], "'pvmt services ingest'") {
		t.Errorf("warnings = %q, want the routing roads', the far station's, then the summary naming fire and %s", warned, testCity.Name)
	}
	for _, r := range saved {
		if r.Metric != metric.FireResponseS || r.Subject != services.SubjectUnreachable || r.RunID != saved[0].RunID {
			t.Fatalf("expected only unreachable %s rows of one run, got %+v", metric.FireResponseS, r)
		}
	}
	if !committedOnlyFire(commits, saved[0].RunID) {
		t.Errorf("commits = %v, want the empty fire run %d committed", commits, saved[0].RunID)
	}
}

// warningLines returns the "warning: ..." lines of a run's stderr.
func warningLines(stderr string) []string {
	var ws []string
	for line := range strings.SplitSeq(stderr, "\n") {
		if strings.HasPrefix(line, "warning: ") {
			ws = append(ws, line)
		}
	}
	return ws
}

// TestSummarize_ShareIsAFraction: within_threshold_share is a 0..1 fraction
// alongside the threshold it is measured against, the median is the response
// time in seconds, and the row is keyed by the city slug.
func TestSummarize_ShareIsAFraction(t *testing.T) {
	spec := services.Spec{Name: "fire", TurnoutS: 60, TravelThresholdS: 240}
	cov := services.Coverage{
		Hexes: []services.HexCoverage{
			{HexID: "a", Seconds: 100}, {HexID: "b", Seconds: 200},
			{HexID: "c", Seconds: 300}, {HexID: "d", Seconds: 400},
		},
		Unsnapped: []int{2},
	}
	row := summarize(testCity.Slug(), spec, cov, 3, 9)
	out := row.ExportData(computeFields.Names())
	want := map[string]any{
		"city": "livermore-ca", "service": "fire", "facility_count": 3, "unsnapped_count": 1,
		"hex_count": 4, "unreachable_count": 0, "threshold_s": 240.0, "within_threshold_share": 0.75,
		"median_response_s": 300.0, "run_id": int64(9),
	}
	if len(out) != len(want) {
		t.Fatalf("got %d keys, want %d: %v", len(out), len(want), out)
	}
	for k, v := range want {
		if out[k] != v {
			t.Errorf("%s = %v (%T), want %v (%T)", k, out[k], out[k], v, v)
		}
	}

	// No hex on the network: the share and median are not applicable and
	// are omitted.
	empty := summarize(testCity.Slug(), spec, services.Coverage{}, 3, 9).ExportData(computeFields.Names())
	for _, k := range []string{"within_threshold_share", "median_response_s"} {
		if v, ok := empty[k]; ok {
			t.Errorf("%s = %v with no hexes reached; want it omitted", k, v)
		}
	}
}

// TestSummarize_UnreachableLowersShare: a hex on
// the network that no station reaches counts in the within-threshold share's
// denominator (it is not covered), but not in the median, which has no time
// for it.
func TestSummarize_UnreachableLowersShare(t *testing.T) {
	spec := services.Spec{Name: "fire", TurnoutS: 60, TravelThresholdS: 240}
	cov := services.Coverage{
		Hexes: []services.HexCoverage{
			{HexID: "a", Seconds: 100}, {HexID: "b", Seconds: 200},
			{HexID: "c", Seconds: 300}, {HexID: "d", Seconds: 400},
		},
		Unreachable: []string{"e", "f"},
	}
	row := summarize(testCity.Slug(), spec, cov, 1, 9)
	if row.UnreachableCount != 2 || row.HexCount != 4 {
		t.Errorf("counts = %d reached, %d unreachable; want 4, 2", row.HexCount, row.UnreachableCount)
	}
	if row.WithinThresholdShare == nil || *row.WithinThresholdShare != 0.5 {
		t.Errorf("share = %v, want 0.5 (3 within of 6 on the network)", row.WithinThresholdShare)
	}
	if row.MedianResponseS == nil || *row.MedianResponseS != 300 {
		t.Errorf("median = %v, want 300 over the reached hexes", row.MedianResponseS)
	}

	// Nothing reached: no facility routed, so there is no share (the export
	// shows none either) and no median.
	none := summarize(testCity.Slug(), spec, services.Coverage{Unreachable: []string{"e"}, Unsnapped: []int{0}}, 1, 9)
	if none.WithinThresholdShare != nil || none.MedianResponseS != nil {
		t.Errorf("all unreachable: share %v, median %v; want neither", none.WithinThresholdShare, none.MedianResponseS)
	}
}

// TestServicesCompute_RecordsInputs: the fire run records the digests of the
// boundary, the roads it routed over and the fire stations, as they were
// before the compute read them.
func TestServicesCompute_RecordsInputs(t *testing.T) {
	var saved []db.HexMetric
	store := fixtureStore(&saved, nil)
	store.Digests = map[string]string{"boundary": "b", "roads": "r", "routing-roads": "rr", "facility-fire": "f", "parking": "p"}
	var recorded map[string]string
	create := store.CreateRunFunc
	store.CreateRunFunc = func(ctx context.Context, producer, hash string, inputs map[string]string) (*db.Run, error) {
		recorded = inputs
		return create(ctx, producer, hash, inputs)
	}
	cmd := NewCmdServices(testFactory(store))
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetArgs([]string{"compute"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"boundary": "b", "roads": "r", "routing-roads": "rr", "facility-fire": "f"}
	if !maps.Equal(recorded, want) {
		t.Errorf("fire run inputs = %v, want %v", recorded, want)
	}
}

// TestServicesCompute_FreezesFacilitiesAndTurnout: the fire run records the
// facilities it routed from (OSM and [[cities.facilities]]) and the turnout
// its times include, so export draws markers and legend for the run as
// computed.
func TestServicesCompute_FreezesFacilitiesAndTurnout(t *testing.T) {
	var saved []db.HexMetric
	store := fixtureStore(&saved, nil)
	var facilities []db.RunFacility
	var facilityRun int64
	store.SaveRunFacilitiesFunc = func(_ context.Context, runID int64, fs []db.RunFacility) error {
		facilityRun, facilities = runID, fs
		return nil
	}
	f := testFactory(store)
	city := *testCity
	city.Facilities = []config.FacilityConfig{{Service: "fire", Name: "Manual", Lat: 37.6805, Lon: -121.755}}
	f.CurrentCity = func() (*config.CityConfig, error) { return &city, nil }
	f.Config = func() (*config.Config, error) {
		cfg := testCfg()
		cfg.Services = []config.ServiceOverride{{Name: "fire", TurnoutS: new(200.0)}}
		return cfg, nil
	}
	if err := RunComputeForCity(context.Background(), f, "fire", nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(saved) == 0 || facilityRun != saved[0].RunID {
		t.Fatalf("facilities saved under run %d, want the fire run %+v", facilityRun, saved)
	}
	want := []db.RunFacility{
		{ID: "osm:node:9", Name: "Station 9", Source: "osm", Lon: -121.775, Lat: 37.6805},
		{ID: services.ConfigFacilityID("fire", -121.755, 37.6805), Name: "Manual", Source: "config", Lon: -121.755, Lat: 37.6805},
	}
	if !slices.Equal(facilities, want) {
		t.Errorf("frozen facilities = %+v, want %+v", facilities, want)
	}
	var turnout []db.CityMetric
	for _, m := range store.CityMetrics {
		if m.Metric == metric.TurnoutS {
			turnout = append(turnout, m)
		}
	}
	if len(turnout) != 1 || turnout[0].Subject != db.ServiceProducer("fire") || turnout[0].Value != 200 || turnout[0].RunID != facilityRun {
		t.Errorf("turnout rows = %+v, want one 200 s row for %s under run %d", turnout, db.ServiceProducer("fire"), facilityRun)
	}
}

// TestServicesCompute_StationOutsideTheBoundaryServesEdgeHexes pins:
// A neighboring station 2 km west of the boundary,
// 2.5 km from the city's own road, is routed in over the routing roads
// fetched around the city and serves the west edge hexes. Without the
// routing roads it is unplaced and reaches nothing.
func TestServicesCompute_StationOutsideTheBoundaryServesEdgeHexes(t *testing.T) {
	run := func(withRouting bool) []db.HexMetric {
		t.Helper()
		var saved []db.HexMetric
		store := fixtureStore(&saved, nil)
		inner := store.ListFeaturesFunc
		store.ListFeaturesFunc = func(ctx context.Context, rt resource.Type) ([]db.Feature, error) {
			switch {
			case rt.IsFacility():
				return []db.Feature{{ID: "osm:node:west", ResourceType: rt, Name: "Neighbor", SourceAPI: "overpass",
					GeometryJSON: `{"type":"Point","coordinates":[-121.8030000,37.6805000]}`}}, nil
			case rt == resource.TypeRoutingRoads && withRouting:
				// Joins the city's road at its west end, a shared OSM node.
				return []db.Feature{{ID: "osm:way:2", ResourceType: rt, SourceAPI: "overpass",
					Tags:         map[string]string{"highway": "tertiary"},
					GeometryJSON: `{"type":"LineString","coordinates":[[-121.8030000,37.6800000],[-121.7750000,37.6800000]]}`}}, nil
			}
			return inner(ctx, rt)
		}
		f := testFactory(store)
		ios, _, _, errOut := iostreams.Test()
		f.IOStreams = ios
		if err := RunComputeForCity(context.Background(), f, "fire", nil, nil); err != nil {
			t.Fatal(err)
		}
		// Missing routing roads are warned about, since they cost the edge
		// hexes, with the command that fetches them.
		warned := slices.ContainsFunc(warningLines(errOut.String()), func(w string) bool {
			return strings.Contains(w, "'pvmt services ingest'")
		})
		if warned == withRouting {
			t.Errorf("with routing roads %v: routing-roads warning shown = %v; stderr:\n%s", withRouting, warned, errOut.String())
		}
		var reached []db.HexMetric
		for _, r := range saved {
			if r.Subject == "" && r.HexID != "<empty>" {
				reached = append(reached, r)
			}
		}
		return reached
	}
	if got := run(false); len(got) != 0 {
		t.Errorf("without routing roads the outside station reached %d hexes, want 0", len(got))
	}
	got := run(true)
	if len(got) == 0 {
		t.Fatal("with routing roads the outside station must reach the city's hexes")
	}
	for _, r := range got {
		if r.Ref != "osm:node:west" {
			t.Errorf("hex %s served by %q, want the outside station", r.HexID, r.Ref)
		}
	}
}
