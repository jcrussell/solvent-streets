package metrics

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/results"
	"github.com/jcrussell/solvent-streets/internal/units"
	"github.com/jcrussell/solvent-streets/pkg/cmd/cmdtest"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"
)

var (
	roads     = resource.TypeRoads
	roadsCity = resource.TypeRoads.With(resource.ScopeCity)
)

type testCity struct {
	f              *cmdutil.Factory
	stdout, stderr interface{ String() string }
}

// newTestCity is Test City's database, its latest compute holding a roads
// run unless computed is false, and a Factory over it.
func newTestCity(t *testing.T, sys units.System, computed bool) testCity {
	t.Helper()
	ctx := context.Background()
	city := cmdtest.NewTestCity()
	cfg := cmdtest.NewTestConfig(city)
	_, _, store := dbtest.OpenCity(t, city.Slug(), city.Name, "test")
	if computed {
		seedRoads(t, ctx, store, cfg, city)
	}
	ios, _, stdout, stderr := iostreams.Test()
	f := cmdtest.Factory(ios, store.WithLatestCompute(cfg.CityHash(city)), city, cfg)
	f.UnitSystem = cmdtest.Units(sys)
	f.CityDB = func(context.Context) (db.Store, error) { return nil, errors.New("metrics opened the writing store") }
	return testCity{f: f, stdout: stdout, stderr: stderr}
}

// seedRoads commits a roads run with compute's own row builders: totals
// and two classes under every owner, a total under the city, and two
// hexes' coverage under each.
func seedRoads(t *testing.T, ctx context.Context, store db.Store, cfg *config.Config, city *config.CityConfig) {
	t.Helper()
	draft := db.NewDraft(store, cfg.CityHash(city), config.ComputeEpoch)
	run, err := draft.NewRun(ctx, string(roads), nil)
	if err != nil {
		t.Fatal(err)
	}
	rows := append(results.TotalRows(roads, results.Totals{Area: 1000, Features: 4}),
		results.CohortRows(roads, []results.Cohort{{Class: "primary", Area: 300, Features: 1}, {Class: "residential", Area: 700, Features: 3}})...)
	rows = append(rows, results.RoadWidthRows(roads, []results.RoadWidth{{Length: 100, MeanWidth: 10}})...)
	rows = append(rows, results.TotalRows(roadsCity, results.Totals{Area: 600, Features: 3})...)
	if err := store.SaveCityMetrics(ctx, run, rows); err != nil {
		t.Fatal(err)
	}
	hexes := append(results.HexCoverageRows(roads, []results.HexCoverage{{HexID: "h2", Area: 400, Share: 0.4}, {HexID: "h1", Area: 600, Share: 0.6}}),
		results.HexCoverageRows(roadsCity, []results.HexCoverage{{HexID: "h1", Area: 600, Share: 0.6}})...)
	if err := store.SaveHexMetrics(ctx, run, hexes); err != nil {
		t.Fatal(err)
	}
	draft.Put(string(roads), run)
	if err := draft.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

func (c testCity) run(args ...string) error {
	return cmdtest.Run(NewCmdMetrics(c.f, &resource.Pavement{}, nil), args...)
}

func (c testCity) json(t *testing.T, args ...string) []map[string]any {
	t.Helper()
	if err := c.run(args...); err != nil {
		t.Fatalf("%v: %v (stderr %s)", args, err, c.stderr.String())
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(c.stdout.String()), &rows); err != nil {
		t.Fatalf("%v: %v in %s", args, err, c.stdout.String())
	}
	return rows
}

// key is a row's scope, class or hex, and metric, joined.
func key(r map[string]any) string {
	second, _ := r["class"].(string)
	if h, ok := r["hex_id"].(string); ok {
		second = h
	}
	return r["scope"].(string) + "/" + second + "/" + r["metric"].(string)
}

func keys(rows []map[string]any) string {
	var out []string
	for _, r := range rows {
		out = append(out, key(r))
	}
	return strings.Join(out, " ")
}

func TestMetrics_PavedAreaByScopeAndClass(t *testing.T) {
	c := newTestCity(t, units.Metric, true)
	rows := c.json(t, "--metric", "paved_area", "--json", "city,scope,class,metric,value,unit,run_id")
	if got, want := keys(rows), "all/total/paved_area all/primary/paved_area all/residential/paved_area city/total/paved_area"; got != want {
		t.Fatalf("rows %s, want %s", got, want)
	}
	if r := rows[0]; r["value"] != 1000.0 || r["unit"] != "m2" || r["city"] != "test-city" || r["run_id"] == 0.0 {
		t.Errorf("total row %v, want 1000 m2 of test-city from its run", r)
	}
	if r := rows[3]; r["value"] != 600.0 {
		t.Errorf("city-scope total %v, want 600", r)
	}
}

func TestMetrics_Filters(t *testing.T) {
	c := newTestCity(t, units.Metric, true)
	rows := c.json(t, "--scope", "all", "--class", "total", "--metric", "paved_area,feature_count,mean_width", "--json", "scope,class,metric")
	if got, want := keys(rows), "all/total/feature_count all/total/mean_width all/total/paved_area"; got != want {
		t.Errorf("rows %s, want %s", got, want)
	}
}

func TestMetrics_Hex(t *testing.T) {
	c := newTestCity(t, units.Metric, true)
	rows := c.json(t, "--hex", "paved_share", "--json", "scope,hex_id,metric,value,class")
	if got, want := keys(rows), "all/h1/paved_share all/h2/paved_share city/h1/paved_share"; got != want {
		t.Fatalf("rows %s, want %s", got, want)
	}
	if _, ok := rows[0]["class"]; ok || rows[0]["value"] != 0.6 {
		t.Errorf("hex row %v, want h1's 0.6 and no class", rows[0])
	}
}

func TestMetrics_FlagErrors(t *testing.T) {
	c := newTestCity(t, units.Metric, true)
	for _, args := range [][]string{
		{"--metric", "bogus"},
		{"--metric", "paved_share"}, // stored per hex only
		{"--hex", "road_length"},    // stored city-wide only
		{"--scope", "county"},
		{"--class", "multi_story"},
		{"--class", "living_street"},
	} {
		if err := c.run(args...); !isFlagError(err) {
			t.Errorf("%v: err %v, want a flag error", args, err)
		}
	}
	// cobra refuses the flag group itself; pvmtcmd maps it to exit 2.
	if err := c.run("--hex", "paved_area", "--metric", "paved_area"); err == nil {
		t.Error("--hex with --metric: no error")
	}
}

func TestMetrics_NeverComputed(t *testing.T) {
	c := newTestCity(t, units.Metric, false)
	err := c.run()
	if !errors.Is(err, cmdutil.ErrNoResults) || !strings.Contains(c.stderr.String(), "pvmt --city test-city roads compute") {
		t.Errorf("err %v, stderr %q; want no results and the compute hint", err, c.stderr.String())
	}
}

func TestMetrics_TableInImperial(t *testing.T) {
	c := newTestCity(t, units.Imperial, true)
	if err := c.run("--metric", "paved_area,road_length,feature_count", "--scope", "all", "--class", "total"); err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"test-city\tall\ttotal\tfeature_count\t4\tcount",
		"test-city\tall\ttotal\tpaved_area\t10763.9\tsq ft",
		"test-city\tall\ttotal\troad_length\t328.08\tft",
	}, "\n") + "\n"
	if got := c.stdout.String(); got != want {
		t.Errorf("table:\n%s\nwant:\n%s", got, want)
	}
}

// Parking's lot count, lot area and spaces are split by kind of lot, and
// their rows carry the kind; paved area and feature count stay under class
// parking, as meta.json keeps stats[].classes[] apart from parking.kinds[].
func TestMetrics_ParkingKinds(t *testing.T) {
	ctx := context.Background()
	city := cmdtest.NewTestCity()
	cfg := cmdtest.NewTestConfig(city)
	_, _, store := dbtest.OpenCity(t, city.Slug(), city.Name, "test")
	parking := resource.TypeParking
	draft := db.NewDraft(store, cfg.CityHash(city), config.ComputeEpoch)
	run, err := draft.NewRun(ctx, string(parking), nil)
	if err != nil {
		t.Fatal(err)
	}
	rows := append(results.TotalRows(parking, results.Totals{Area: 500, Features: 2}),
		results.CohortRows(parking, []results.Cohort{{Class: "parking", Area: 500, Features: 2}})...)
	rows = append(rows, results.ParkingRows(parking, results.Parking{Lots: 2, Kinds: []results.ParkingKind{
		{Kind: resource.ParkingSurface, Lots: 1, Area: 400, Spaces: 16}, {Kind: resource.ParkingMultiStory, Lots: 1, Area: 100, Spaces: 200}}})...)
	if err := store.SaveCityMetrics(ctx, run, rows); err != nil {
		t.Fatal(err)
	}
	draft.Put(string(parking), run)
	if err := draft.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	ios, _, stdout, stderr := iostreams.Test()
	f := cmdtest.Factory(ios, store.WithLatestCompute(cfg.CityHash(city)), city, cfg)
	f.UnitSystem = cmdtest.Units(units.Metric)
	runJSON := func(args ...string) []map[string]any {
		t.Helper()
		before := len(stdout.String())
		if err := cmdtest.Run(NewCmdMetrics(f, &resource.Parking{}, nil), args...); err != nil {
			t.Fatalf("%v: %v (stderr %s)", args, err, stderr.String())
		}
		var out []map[string]any
		if err := json.Unmarshal([]byte(stdout.String()[before:]), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	got := runJSON("--metric", "paved_area,parking_lot_count", "--json", "class,kind,metric,value")
	var named []string
	for _, r := range got {
		c, hasClass := r["class"].(string)
		k, hasKind := r["kind"].(string)
		if hasClass == hasKind {
			t.Errorf("row %v has both or neither of class and kind", r)
		}
		named = append(named, c+k+"/"+r["metric"].(string))
	}
	if want := "total/parking_lot_count total/paved_area multi_story/parking_lot_count parking/paved_area surface/parking_lot_count"; strings.Join(named, " ") != want {
		t.Errorf("rows %v, want %s", named, want)
	}
	if got := runJSON("--kind", "multi_story", "--json", "kind,metric,value"); len(got) != 3 {
		t.Errorf("--kind multi_story: %v, want its lot count, area and spaces", got)
	}
	err = cmdtest.Run(NewCmdMetrics(f, &resource.Parking{}, nil), "--kind", "multi-storey")
	if _, ok := errors.AsType[*cmdutil.FlagError](err); !ok {
		t.Errorf("--kind multi-storey: %v, want a flag error", err)
	}
}

func isFlagError(err error) bool {
	_, ok := errors.AsType[*cmdutil.FlagError](err)
	return ok
}
