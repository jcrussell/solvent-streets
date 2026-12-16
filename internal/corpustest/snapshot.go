package corpustest

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/export"
	"github.com/jcrussell/solvent-streets/internal/forecast"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/results"
)

// Snapshot is the corpus's newest snapshot, read through the cities of one
// pvmt.toml: what `pvmt export` of that config would publish.
type Snapshot struct {
	root *db.RootStore
	cfg  *config.Config
	// Name is the snapshot's name.
	Name string
}

// NewestSnapshot opens the newest snapshot of the database Main opened,
// for the cities of the pvmt.toml at configPath. It skips the test when
// EnvDB is unset (see DB) and fails it when the database has no snapshot.
func NewestSnapshot(t *testing.T, configPath string) *Snapshot {
	t.Helper()
	root := DB(t)
	cfg, err := config.Load(configPath)
	if err != nil {
		t.Fatal(err)
	}
	snaps, err := root.ListSnapshots(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) == 0 {
		t.Fatalf("%s has no snapshot: run 'pvmt snapshots create <name>' after a full compute", shared.path)
	}
	t.Logf("reading snapshot %s of %s in %s", snaps[0].Name, cfg.ConfigID, shared.path)
	return &Snapshot{root: root, cfg: cfg, Name: snaps[0].Name} // newest first
}

// Roads is one city's city-maintained roads in a snapshot.
type Roads struct {
	// Area is the road area in m² that export and `pvmt validate` price.
	Area float64
	// Cohorts are the road classes the forecast builds its cohorts from
	// (results.Load, as export.BuildScopedCohorts reads them), ordered by
	// class.
	Cohorts []forecast.BacktestCohort
	// UncertaintyBasis is how the roads' widths were arrived at (export.UncertaintyBasis):
	// "full", "sample", "none" or "".
	UncertaintyBasis string
}

// CityRoads reads the city-maintained roads of the city slug names.
func (s *Snapshot) CityRoads(t *testing.T, slug string) Roads {
	t.Helper()
	store, err := s.cityStore(t, slug)
	if err != nil {
		t.Fatalf("%s: %v", slug, err)
	}
	r, err := readRoads(t, store)
	if err != nil {
		t.Fatalf("%s: %v", slug, err)
	}
	return r
}

func (s *Snapshot) cityStore(t *testing.T, slug string) (db.Store, error) {
	t.Helper()
	ctx := t.Context()
	i := slices.IndexFunc(s.cfg.Cities, func(c config.CityConfig) bool { return c.Slug() == slug })
	if i < 0 {
		return nil, errors.New("not a city of " + s.cfg.SourcePath)
	}
	city := &s.cfg.Cities[i]
	id, err := s.root.LookupCity(ctx, slug, s.cfg.CityConfigID(city))
	if err != nil {
		return nil, err
	}
	base := s.root.ForCity(id)
	snapID, err := base.ResolveSnapshot(ctx, s.Name)
	if err != nil {
		return nil, err
	}
	return base.WithSnapshot(snapID, s.Name), nil
}

func readRoads(t *testing.T, store db.Store) (Roads, error) {
	t.Helper()
	ctx := t.Context()
	roads := resource.TypeRoads.With(resource.ScopeCity)
	totals, cohorts, err := results.Load(ctx, store, []resource.Type{roads})
	if err != nil {
		return Roads{}, err
	}
	total, ok := totals[roads]
	if !ok {
		return Roads{}, errors.New("no city-maintained roads computed")
	}
	widths, err := results.LoadRoadWidths(ctx, store, roads)
	if err != nil {
		return Roads{}, err
	}
	r := Roads{Area: total.Area}
	for _, c := range cohorts[roads] {
		r.Cohorts = append(r.Cohorts, forecast.BacktestCohort{Classification: c.Class, Area: c.Area})
	}
	slices.SortFunc(r.Cohorts, func(a, b forecast.BacktestCohort) int {
		return strings.Compare(a.Classification, b.Classification)
	})
	if i := slices.IndexFunc(widths, func(w results.RoadWidth) bool { return w.Class == "" }); i >= 0 {
		r.UncertaintyBasis = export.UncertaintyBasis(widths[i])
	}
	return r, nil
}
