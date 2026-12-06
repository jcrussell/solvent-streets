package compute

import (
	"context"
	"fmt"
	"math"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/results"
	"github.com/jcrussell/solvent-streets/internal/units"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"
)

// sidewalkTotals computes the sidewalks whose end points are given as
// (lon0, lon1) pairs along latitude 37.70 and returns the stored totals of
// both scopes.
func sidewalkTotals(t *testing.T, spans ...[2]float64) map[resource.Type]results.Totals {
	t.Helper()
	var features []db.Feature
	for i, s := range spans {
		features = append(features, db.Feature{
			ID: fmt.Sprintf("s%d", i), ResourceType: resource.TypeSidewalks,
			Tags:         map[string]string{"footway": "sidewalk"},
			GeometryJSON: fmt.Sprintf(`{"type":"LineString","coordinates":[[%.4f,37.70],[%.4f,37.70]]}`, s[0], s[1]),
		})
	}
	store := &dbtest.MockStore{
		GetBoundaryFunc:  func(_ context.Context) (string, error) { return testBoundary, nil },
		ListFeaturesFunc: func(_ context.Context, _ resource.Type) ([]db.Feature, error) { return features, nil },
	}
	ios, _, _, stderr := iostreams.Test()
	f := &cmdutil.Factory{
		IOStreams:   ios,
		UnitSystem:  func() units.System { return units.Metric },
		CityDB:      func() (db.Store, error) { return store, nil },
		CurrentCity: func() (*config.CityConfig, error) { return testCity, nil },
		Config:      func() (*config.Config, error) { return testCfg, nil },
	}
	cmd := NewCmdCompute(f, &resource.Sidewalk{}, nil)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetArgs([]string{})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("sidewalks compute: %v\nstderr:\n%s", err, stderr.String())
	}
	totals, err := results.LoadTotals(context.Background(), store,
		[]resource.Type{resource.TypeSidewalks, resource.TypeSidewalks.With(resource.ScopeCity)})
	if err != nil {
		t.Fatalf("LoadTotals: %v", err)
	}
	return totals
}

// TestCompute_SidewalkLength: the sidewalks compute stores the centerline
// length of the sidewalks inside the boundary, in both scopes: a sidewalk
// that crosses the boundary (its east edge is at -121.68) counts by the part
// of it inside, wherever its midpoint is, as a road does.
func TestCompute_SidewalkLength(t *testing.T) {
	inside := [2]float64{-121.7700, -121.7690}     // about 88 m
	midInside := [2]float64{-121.6830, -121.6790}  // crosses; 0.003° of it inside
	midOutside := [2]float64{-121.6810, -121.6750} // crosses; 0.001° of it inside
	beyond := [2]float64{-121.6700, -121.6690}     // wholly outside
	all := resource.TypeSidewalks

	one := sidewalkTotals(t, inside)[all]
	if !one.HasLength || one.Length < 85 || one.Length > 91 {
		t.Fatalf("one 0.001° sidewalk: length %.2f (stored: %v), want about 88 m", one.Length, one.HasLength)
	}
	// Each want is a multiple of the first sidewalk's span, to within the
	// projection's scale.
	crossing := sidewalkTotals(t, inside, midInside)[all]
	if want := one.Length * 4; math.Abs(crossing.Length-want) > 1e-3*want {
		t.Errorf("with a sidewalk whose midpoint is inside: %.2f m, want the first and the 0.003° inside, %.2f m", crossing.Length, want)
	}
	got := sidewalkTotals(t, inside, midOutside, beyond)
	if want := one.Length * 2; math.Abs(got[all].Length-want) > 1e-3*want {
		t.Errorf("with sidewalks whose midpoints are outside: %.2f m, want the first and the 0.001° inside, %.2f m", got[all].Length, want)
	}
	for rt, tot := range got {
		if !tot.HasLength {
			t.Errorf("%s: no length stored", rt)
		}
		if tot.Features != 3 {
			t.Errorf("%s: feature count %d, want the 3 fetched: the length rule does not change it", rt, tot.Features)
		}
	}
	if len(got) != 2 {
		t.Errorf("totals for %d subjects, want sidewalks and sidewalks:city: %+v", len(got), got)
	}
}
