package census

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/hint"
	"github.com/jcrussell/solvent-streets/internal/metric"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/pkg/cmd/cmdtest"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"
)

const testBoundary = `{"type":"Polygon","coordinates":[[[-121.78,37.675],[-121.75,37.675],[-121.75,37.69],[-121.78,37.69],[-121.78,37.675]]]}`

// Two blocks well inside the boundary.
var testBlocks = []db.Feature{
	{ID: "census:1", ResourceType: resource.TypeCensusBlocks, SourceAPI: "tigerweb",
		Tags:         map[string]string{resource.TagPOP100: "120", resource.TagHU100: "50"},
		GeometryJSON: `{"type":"Polygon","coordinates":[[[-121.775,37.678],[-121.770,37.678],[-121.770,37.682],[-121.775,37.682],[-121.775,37.678]]]}`},
	{ID: "census:2", ResourceType: resource.TypeCensusBlocks, SourceAPI: "tigerweb",
		Tags:         map[string]string{resource.TagPOP100: "80", resource.TagHU100: "30"},
		GeometryJSON: `{"type":"Polygon","coordinates":[[[-121.765,37.680],[-121.760,37.680],[-121.760,37.685],[-121.765,37.685],[-121.765,37.680]]]}`},
}

type saved map[string][]db.HexMetric

// fixtureStore serves the blocks and boundary, records every saved metric in
// out, and checks the save went to a "census" run; commits are the store's
// Commits. No roads compute is mocked: population does not depend on one.
func fixtureStore(out saved) *dbtest.MockStore {
	store := &dbtest.MockStore{
		GetBoundaryFunc: func(context.Context) (string, error) { return testBoundary, nil },
		ListFeaturesFunc: func(_ context.Context, rt resource.Type) ([]db.Feature, error) {
			if rt == resource.TypeCensusBlocks {
				return testBlocks, nil
			}
			return nil, nil
		},
	}
	store.SaveHexMetricsFunc = func(_ context.Context, runID int64, rows []db.HexMetric) error {
		if got := store.RunProducers()[runID]; got != Producer {
			return fmt.Errorf("metrics saved under run %d (%q), want a %q run", runID, got, Producer)
		}
		for _, r := range rows {
			out[r.Metric] = append(out[r.Metric], r)
		}
		return nil
	}
	return store
}

func testFactory(store db.Store, city *config.CityConfig) *cmdutil.Factory {
	ios, _, _, _ := iostreams.Test()
	return cmdtest.Factory(ios, store, city, &config.Config{ConfigID: "test", Cities: []config.CityConfig{*city}})
}

// TestBlockHint: a block whose geometry fails says how to fetch it again, and
// no other error is given that advice.
func TestBlockHint(t *testing.T) {
	city := &config.CityConfig{Name: "Test City"}
	failed := fmt.Errorf("apportion census blocks: %w", &geo.HexError{Failed: 1, Total: 9, Hex: "hex:1:2", Err: errors.New("union"), Name: "census:1"})
	if got := strings.Join(hint.Hints(blockHint(failed, city)), "\n"); !strings.Contains(got, "pvmt --city test-city census ingest --force") {
		t.Errorf("hint %q does not fetch the blocks again", got)
	}
	if got := hint.Hints(blockHint(errors.New("disk full"), city)); len(got) != 0 {
		t.Errorf("another error got the hint %q", got)
	}
}

// TestCensusCompute_StoresPopulationMetrics drives `pvmt census compute`
// over the mock store: all three keys are saved under one census run, that run
// is committed as the snapshot's census part, and the apportioned population
// sums back to the blocks' 200 residents.
func TestCensusCompute_StoresPopulationMetrics(t *testing.T) {
	out := saved{}
	city := &config.CityConfig{Name: "Livermore, CA", Overpass: true}
	store := fixtureStore(out)
	cmd := NewCmdCensus(testFactory(store, city))
	if err := cmdtest.Run(cmd, "compute"); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{metric.Population, metric.HousingUnits, metric.PopulationDensity} {
		if len(out[k]) == 0 {
			t.Errorf("no rows saved for %s", k)
		}
	}
	var total float64
	for _, r := range out[metric.Population] {
		total += r.Value
	}
	if math.Abs(total-200) > 1e-6 {
		t.Errorf("apportioned population = %v, want 200", total)
	}
	commits := store.CommittedParts()
	if len(commits) != 1 || len(commits[0]) != 1 || commits[0][Producer] == 0 {
		t.Errorf("commits = %v, want one snapshot swapping in only the %q part", commits, Producer)
	}
}

// TestCensusCompute_NoBlocksIsNoResults: a city without ingested blocks is an
// empty result, not a failure, and it removes the census part, so population
// computed from blocks that are now gone stops being published.
func TestCensusCompute_NoBlocksIsNoResults(t *testing.T) {
	store := fixtureStore(saved{})
	store.ListFeaturesFunc = func(context.Context, resource.Type) ([]db.Feature, error) { return nil, nil }
	city := &config.CityConfig{Name: "Livermore, CA", Overpass: true}
	err := RunComputeForCity(context.Background(), testFactory(store, city), nil, nil)
	if !errors.Is(err, cmdutil.ErrNoResults) {
		t.Errorf("err = %v, want ErrNoResults", err)
	}
	commits := store.CommittedParts()
	if len(commits) != 1 || len(commits[0]) != 1 || commits[0][Producer] != 0 {
		t.Errorf("commits = %v, want one that drops the census part (census: 0)", commits)
	}
}

// TestCensus_OptOutSkips: census = false keeps a city out of the `pvmt all`
// census steps, quietly.
func TestCensus_OptOutSkips(t *testing.T) {
	off := false
	city := &config.CityConfig{Name: "Toronto, ON", Overpass: true, Census: &off}
	store := fixtureStore(saved{})
	store.ListFeaturesFunc = func(context.Context, resource.Type) ([]db.Feature, error) {
		t.Fatal("an opted-out city must not be computed")
		return nil, nil
	}
	f := testFactory(store, city)
	for name, run := range map[string]func() error{
		"ingest":  func() error { return RunIngestForCity(context.Background(), f) },
		"compute": func() error { return RunComputeForCity(context.Background(), f, nil, nil) },
	} {
		if err := run(); !errors.Is(err, cmdutil.ErrNoResults) {
			t.Errorf("%s: err = %v, want ErrNoResults", name, err)
		}
	}
	if !strings.Contains(f.IOStreams.ErrOut.(interface{ String() string }).String(), "census = false") {
		t.Error("the skip should say why")
	}
	// Opting out after population was computed must stop publishing it.
	commits := store.CommittedParts()
	if len(commits) != 1 || commits[0][Producer] != 0 {
		t.Errorf("compute commits = %v, want one dropping the census part", commits)
	}
}

// A canceled run stops before the census compute opens the store, like the
// other per-city computes `pvmt all compute` chains.
func TestRunComputeForCity_CanceledBeforeStart(t *testing.T) {
	ios, _, _, _ := iostreams.Test()
	opened := false
	cf := &cmdutil.Factory{
		IOStreams: ios,
		CityDB:    func(context.Context) (db.Store, error) { opened = true; return nil, errors.New("must not be opened") },
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := RunComputeForCity(ctx, cf, nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if opened {
		t.Error("the store was opened for a canceled run")
	}
}

// TestCensusCompute_RecordsInputs: the census run records the digests of the
// boundary and the census blocks.
func TestCensusCompute_RecordsInputs(t *testing.T) {
	store := fixtureStore(saved{})
	store.Digests = map[string]string{"boundary": "b", "layer-census-blocks": "c", "roads": "r"}
	city := &config.CityConfig{Name: "Livermore, CA", Overpass: true}
	cmd := NewCmdCensus(testFactory(store, city))
	if err := cmdtest.Run(cmd, "compute"); err != nil {
		t.Fatal(err)
	}
	var recorded map[string]string
	for id, producer := range store.RunProducers() {
		if producer == Producer {
			recorded = store.RunInputs[id]
		}
	}
	want := map[string]string{"boundary": "b", "layer-census-blocks": "c"}
	if !maps.Equal(recorded, want) {
		t.Errorf("census run inputs = %v, want %v", recorded, want)
	}
}
