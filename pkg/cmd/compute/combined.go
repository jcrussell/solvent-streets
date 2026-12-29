package compute

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/jcrussell/solvent-streets/internal/cityfeatures"
	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/filter"
	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/recovery"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/results"
	"github.com/jcrussell/solvent-streets/internal/units"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"
)

// RunCombined buffers features from every resource type, indexes them as one
// geometry collection, and runs the hex pipeline once to produce a true
// cross-resource paved-area total. ComputeHexStats's per-hex local union dedupes
// overlap between, e.g., a road buffer and a sidewalk buffer that sit inside
// it. Per-resource compute results are unaffected; this writes new rows under
// the "combined" / "combined:city" labels.
//
// Run after `all compute` has populated each resource's features. A resource
// with no stored features is left out; one whose features fail to load or
// buffer fails the pass (see CombinedResourceError), which then saves nothing
// and leaves the previous combined part in place.
//
// prebuilt is the prepared boundary and clipped hex grid to run the union passes
// against; pass the one `all compute` built once per city (see BuildCityGrid)
// so the boundary preparation and clip aren't repeated here. Pass nil to have
// RunCombined build its own (standalone use).
//
// The pass is the draft's "combined" part (both labels' rows share one run).
// draft is the latest-compute update the caller is assembling; nil commits its own.
func RunCombined(ctx context.Context, f *cmdutil.Factory, prebuilt *geo.CityGeometry, draft *db.Draft) error {
	cfg, err := f.Config()
	if err != nil {
		return err
	}
	city, err := f.CurrentCity()
	if err != nil {
		return err
	}
	store, err := f.CityDB(ctx)
	if err != nil {
		return err
	}
	ios := f.IOStreams

	producer := string(resource.CombinedAll)
	// Digests first: an ingest landing after this makes the run stale, never
	// falsely current.
	inputs, err := db.ReadProducerInputs(ctx, store, producer)
	if err != nil {
		return err
	}
	var boundary *geo.Boundary
	if prebuilt != nil {
		boundary = prebuilt.Boundary
	} else if boundary, err = LoadBoundary(ctx, store, city, ios.ErrOut); err != nil {
		return err
	}

	bufs, err := bufferAllResources(ctx, store, resource.All, boundary.Proj, ios.ErrOut)
	if err != nil {
		return err
	}
	if bufs.allCount == 0 {
		// Nothing mapped: drop the part rather than keep an old total. A city
		// with features but no pavement among them (gravel roads, a garage
		// underground) has a total, of zero.
		fmt.Fprintf(ios.ErrOut, "Skipping the combined pass: no resource has any features.\n")
		return WithDraft(ctx, draft, store, cfg, city, func(draft *db.Draft) error {
			draft.Drop(producer)
			return nil
		})
	}

	// Reuse the grid `all compute` already built + clipped for this city; only
	// build one here when called standalone (prebuilt == nil).
	if prebuilt == nil {
		if prebuilt, err = cityGeometry(ctx, cfg, city, boundary); err != nil {
			return err
		}
	}
	hexes := prebuilt.Grid
	return WithDraft(ctx, draft, store, cfg, city, func(draft *db.Draft) error {
		runID, err := draft.NewRun(ctx, producer, inputs)
		if err != nil {
			return err
		}
		cr := &combinedRunner{store: store, io: ios, sys: f.UnitSystem(), runID: runID, city: city}
		if err := cr.save(ctx, combinedPass{hexes: hexes, buffered: bufs.all, typeOf: bufs.allType, label: resource.CombinedAll, featureCount: bufs.allCount}); err != nil {
			return err
		}
		if bufs.anyCity {
			footprint := func(ctx context.Context) (float64, error) { return cityFootprint(ctx, bufs, hexes) }
			if err := cr.save(ctx, combinedPass{hexes: hexes, area: footprint, typeOf: bufs.footprintType, label: resource.CombinedCity, featureCount: bufs.cityCount}); err != nil {
				return err
			}
		}
		draft.Put(producer, runID)
		return nil
	})
}

type combinedBuffers struct {
	all []resource.BufferedFeature
	// allTypes and overTypes are the resource of each of all and cityOver.
	allTypes, overTypes []resource.Type
	// roads is every owner's roads at ground level, cityOver the city's
	// other pavement (parking, sidewalks): the inputs of cityFootprint.
	roads     []resource.BufferedFeature
	cityOver  []resource.BufferedFeature
	anyCity   bool
	allCount  int
	cityCount int
}

// allType is the resource of the i'th of all.
func (b combinedBuffers) allType(i int) resource.Type { return b.allTypes[i] }

// footprintType is the resource of the i'th feature cityFootprint measures:
// cityOver's, then the roads.
func (b combinedBuffers) footprintType(i int) resource.Type {
	if i < len(b.overTypes) {
		return b.overTypes[i]
	}
	return resource.TypeRoads
}

// CombinedResourceError reports that the combined pass could not use a
// resource that has stored features: they did not load, or none of them
// buffered. The pass saves nothing then, because a total without that layer
// would read as the city's whole paved area.
type CombinedResourceError struct {
	Resource resource.Type
	Err      error
}

func (e *CombinedResourceError) Error() string {
	return fmt.Sprintf("%s: %v", e.Resource, e.Err)
}

func (e *CombinedResourceError) Unwrap() error { return e.Err }

// errNoValidGeoms is the cause of a CombinedResourceError for a resource
// whose stored features yield no geometry at all.
var errNoValidGeoms = errors.New("no valid geometries to process")

// combinedFeatures loads the features of resource t that its own pass
// measures (and warns about), at the same widths; none when nothing is stored
// or none of it is pavement to measure.
func combinedFeatures(ctx context.Context, store db.Store, t resource.Type, proj geo.Projector) ([]resource.Feature, error) {
	loaded, err := cityfeatures.Load(ctx, store, t, proj)
	return loaded.Features, err
}

// bufferAllResources loads and buffers the features of each source, returning
// two slices: every-jurisdiction and city-only. Each feature is buffered
// exactly once; the city slice is derived by filtering the buffered set on
// jurisdiction. A source with no stored features is left out. A source that
// has features but fails to load or buffer them is a *CombinedResourceError.
// A geometry panic on the calling goroutine is caught (stack to errOut) and
// reported the same way.
func bufferAllResources(ctx context.Context, store db.Store, sources []resource.Source, proj *geo.UTMProjector, errOut io.Writer) (combinedBuffers, error) {
	var bufs combinedBuffers
	for _, rt := range sources {
		resFeatures, err := combinedFeatures(ctx, store, rt.Type(), proj)
		if err != nil {
			return combinedBuffers{}, &CombinedResourceError{Resource: rt.Type(), Err: err}
		}
		if len(resFeatures) == 0 {
			continue // nothing stored, or none of it pavement to measure
		}
		var paired []resource.BufferedFeature
		err = recovery.Guard(errOut, func() error {
			paired = rt.BufferFeaturesPaired(ctx, resFeatures, proj)
			return nil
		})
		// BufferFeaturesPaired returns a partial slice with no error on
		// cancellation; report the cancellation, not an empty resource.
		if ctxErr := ctx.Err(); ctxErr != nil {
			return combinedBuffers{}, fmt.Errorf("combined pass canceled: %w", ctxErr)
		}
		if err == nil && len(paired) == 0 {
			err = errNoValidGeoms
		}
		if err != nil {
			return combinedBuffers{}, &CombinedResourceError{Resource: rt.Type(), Err: err}
		}
		// Judged on every feature, paved or not: a city whose own streets are
		// all gravel still has a city total, of what else it maintains.
		bufs.anyCity = bufs.anyCity || slices.ContainsFunc(paired, func(bf resource.BufferedFeature) bool {
			return filter.IsCity(bf.Feature.Tags)
		})
		for _, bf := range resource.AtSurface(paired) {
			bufs.all, bufs.allTypes = append(bufs.all, bf), append(bufs.allTypes, rt.Type())
			// The city footprint is measured on the one road split the
			// roads pass makes (partitionRoads): every owner's roads go in,
			// since another owner's road can claim pavement a city street
			// shares, and the city's other pavement is laid over them
			// (cityFootprint).
			switch {
			case rt.HasCohorts():
				bufs.roads = append(bufs.roads, bf)
			case filter.IsCity(bf.Feature.Tags):
				bufs.cityOver, bufs.overTypes = append(bufs.cityOver, bf), append(bufs.overTypes, rt.Type())
			}
		}
		// Counts are input feature counts per jurisdiction, not the
		// post-buffer survivor count.
		bufs.allCount += len(resFeatures)
		bufs.cityCount += filter.Summary(resFeatures)[filter.JurisdictionCity]
	}
	return bufs, nil
}

// BuildCityGrid loads and prepares the city boundary and clips the hex grid to
// it. `all compute` builds it once per city and threads it into each
// per-resource compute (RunResourceForCity), RunCombined and the metric
// producers, so the boundary is parsed and indexed, and the lattice clipped,
// once instead of once per pass.
//
// On any failure loading the boundary it returns nil and the error. The
// geometry depends only on (boundary, hex edge), so a boundary failure here
// means every pass would fail identically; `all compute` surfaces the error
// once and skips the city rather than repeating it. A caller may instead pass
// nil to RunResourceForCity/RunCombined to have each pass build its own.
func BuildCityGrid(ctx context.Context, f *cmdutil.Factory) (*geo.CityGeometry, error) {
	cfg, err := f.Config()
	if err != nil {
		return nil, err
	}
	city, err := f.CurrentCity()
	if err != nil {
		return nil, err
	}
	store, err := f.CityDB(ctx)
	if err != nil {
		return nil, err
	}
	return LoadCityGeometry(ctx, store, cfg, city, f.IOStreams.ErrOut)
}

// LoadCityGeometry loads and prepares the city boundary (LoadBoundary,
// warning on warnOut) and clips the city's hex grid to it.
func LoadCityGeometry(ctx context.Context, store db.Store, cfg *config.Config, city *config.CityConfig, warnOut io.Writer) (*geo.CityGeometry, error) {
	boundary, err := LoadBoundary(ctx, store, city, warnOut)
	if err != nil {
		return nil, err
	}
	return cityGeometry(ctx, cfg, city, boundary)
}

// cityGeometry is boundary with the city's hex grid clipped to it.
func cityGeometry(ctx context.Context, cfg *config.Config, city *config.CityConfig, boundary *geo.Boundary) (*geo.CityGeometry, error) {
	grid, err := BuildClippedHexGrid(ctx, cfg, city, boundary)
	if err != nil {
		return nil, geometryHint(err, city, resource.TypeRoads)
	}
	return &geo.CityGeometry{Boundary: boundary, Grid: grid}, nil
}

// BuildClippedHexGrid generates the city's hex lattice over the boundary's
// bbox and clips it to the boundary — the grid every per-city pass shares
// (see BuildCityGrid). On cancellation the grid is incomplete; callers check
// ctx before storing anything measured on it.
func BuildClippedHexGrid(ctx context.Context, cfg *config.Config, city *config.CityConfig, boundary *geo.Boundary) ([]geo.Hex, error) {
	hexes, err := boundary.ClipHexes(ctx, geo.CityLattice(boundary.Proj, boundary.BBox, cfg.ResolvedHexEdge(city)), nil)
	if err != nil {
		return nil, fmt.Errorf("clip the hex grid: %w", err)
	}
	return hexes, nil
}

// combinedRunner bundles the cross-pass dependencies (DB, IO, units, run)
// so each combinedPass save() invocation carries only its varying payload.
// Mirrors the `computer` struct in compute.go.
type combinedRunner struct {
	store db.Store
	io    *iostreams.IOStreams
	sys   units.System
	runID int64
	city  *config.CityConfig
}

// combinedPass is one cross-resource union pass: the buffered features to
// index, the hex grid to clip them against, the row label, and the input
// feature count to persist with the combined totals.
type combinedPass struct {
	hexes    []geo.Hex
	buffered []resource.BufferedFeature
	// area, when set, measures the pass instead of the union of buffered.
	area func(context.Context) (float64, error)
	// typeOf is the resource of the i'th feature the pass measures.
	typeOf       func(i int) resource.Type
	label        resource.Type
	featureCount int
}

// cityFootprint is the city's paved footprint: the union of its parking
// and sidewalks, and its share of the road split (partitionRoads) outside
// them. Each road's pavement is the city's or another owner's by the roads
// pass's rule, so the footprint never exceeds the sum of the city's
// roads, parking and sidewalks: where a city street crosses a state road of
// a higher class, the crossing is the state's in both.
func cityFootprint(ctx context.Context, bufs combinedBuffers, hexes []geo.Hex) (float64, error) {
	shares, err := resource.PartitionRoadAreasUnder(ctx, bufs.cityOver, bufs.roads, filter.Owners(bufs.roads), filter.RoadOwnerPrecedence(), hexes, nil)
	if err != nil {
		return 0, err
	}
	var area float64
	city := filter.JurisdictionCity.String()
	for _, sh := range shares {
		if sh.Owner == city || sh.Owner == resource.OverRoadsOwner {
			area += sh.Area
		}
	}
	return area, nil
}

func (cr *combinedRunner) save(ctx context.Context, p combinedPass) error {
	var area float64
	if err := recovery.Guard(cr.io.ErrOut, func() error {
		if p.area != nil {
			var err error
			area, err = p.area(ctx)
			return err
		}
		idx := geo.NewGeomIndexFromGeoms(resource.Geoms(p.buffered))
		hexStats, err := geo.ComputeHexStats(ctx, p.hexes, idx, string(p.label), nil)
		if err != nil {
			return resource.NameFeature(err, p.buffered)
		}
		for _, s := range hexStats {
			area += s.Area
		}
		return nil
	}); err != nil {
		err = fmt.Errorf("compute %s hex stats: %w", p.label, err)
		if he, ok := errors.AsType[*geo.HexError](err); ok && he.Geom >= 0 {
			return geometryHint(err, cr.city, p.typeOf(he.Geom))
		}
		return err
	}
	// ComputeHexStats (ParallelMap-backed) returns partial results with no
	// error on cancellation; bail before persisting a truncated combined
	// result (the run is then discarded, never committed).
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("compute %s canceled: %w", p.label, err)
	}
	// Only the city totals are persisted — deliberately no per-hex rows,
	// unlike doCompute. Per-hex coverage is only ever read for the
	// resource.All types — "roads", "parking", "sidewalks" (× ":city") — so
	// "combined"/"combined:city" hex rows would never be read; every combined
	// consumer reads the totals instead. Nor would they all render if
	// something did read them: the export grid (cityHexGrid) agrees with the
	// grid used here on hex ids, but additionally drops sliver hexes, so that
	// subset of the rows would land on hexes the export excludes and be
	// silently dropped by buildHexFeature's hexMap lookup. Writing them would
	// add a row per covered hex per scope for zero readers.
	if err := cr.store.SaveCityMetrics(ctx, cr.runID,
		results.TotalRows(p.label, results.Totals{Area: area, Features: p.featureCount})); err != nil {
		return fmt.Errorf("save %s result: %w", p.label, err)
	}
	suffix := "Results (all)"
	if p.label == resource.CombinedCity {
		suffix = "Results (city only)"
	}
	printResults(cr.io.Out, cr.city.Slug(), "combined "+suffix, p.featureCount, area, 0, cr.sys)
	return nil
}
