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

// TestCompute_ParkingByKind: the parking compute stores what each scope's
// total is made of. The kinds' spaces sum to the total's, since one clip
// apportions both; an underground garage has spaces and no ground; a lot
// that crosses the boundary (its east edge is at -121.68) has the part of
// its spaces and ground inside, and is counted as a lot only when its center
// is inside; and the size spread is of the surface lots alone.
func TestCompute_ParkingByKind(t *testing.T) {
	lot := func(id string, lon, lat, d float64, tags map[string]string) db.Feature {
		tags["amenity"] = "parking"
		return db.Feature{
			ID: id, ResourceType: resource.TypeParking, Tags: tags,
			GeometryJSON: fmt.Sprintf(`{"type":"Polygon","coordinates":[[[%f,%f],[%f,%f],[%f,%f],[%f,%f],[%f,%f]]]}`,
				lon, lat, lon+d, lat, lon+d, lat+d, lon, lat+d, lon, lat),
		}
	}
	features := []db.Feature{
		lot("small", -121.7700, 37.6800, 0.0002, map[string]string{"parking": "surface", "capacity": "40"}),
		lot("mid", -121.7600, 37.6800, 0.0004, map[string]string{}),
		lot("large", -121.7500, 37.6800, 0.0008, map[string]string{"parking": "surface"}),
		lot("garage", -121.7400, 37.6800, 0.0004, map[string]string{"parking": "multi-storey", "parking:levels": "3"}),
		lot("under", -121.7300, 37.6800, 0.0004, map[string]string{"parking": "underground"}),
		// Three quarters of this lot is east of the boundary, and so is its
		// center.
		lot("edge", -121.6802, 37.6800, 0.0008, map[string]string{"parking": "surface"}),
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
	cmd := NewCmdCompute(f, &resource.Parking{}, nil)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetArgs([]string{})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("parking compute: %v\nstderr:\n%s", err, stderr.String())
	}

	ctx := context.Background()
	for _, rt := range []resource.Type{resource.TypeParking, resource.TypeParking.With(resource.ScopeCity)} {
		p, ok, err := results.LoadParking(ctx, store, rt)
		if err != nil || !ok {
			t.Fatalf("%s: LoadParking ok %v, err %v", rt, ok, err)
		}
		total, _, err := results.LoadTotal(ctx, store, rt)
		if err != nil {
			t.Fatal(err)
		}
		kinds := map[string]results.ParkingKind{}
		var spaces int
		var ground float64
		for _, k := range p.Kinds {
			kinds[k.Kind] = k
			spaces += k.Spaces
			ground += k.Area
		}
		// Each kind is rounded to a whole space on its own.
		if d := spaces - total.Spaces; d < -len(p.Kinds) || d > len(p.Kinds) {
			t.Errorf("%s: the kinds hold %d spaces, the total %d", rt, spaces, total.Spaces)
		}
		// No two fixture lots overlap, so the kinds' ground is the paved area.
		if math.Abs(ground-total.Area) > 1e-6*total.Area {
			t.Errorf("%s: the kinds pave %.1f m², the total %.1f m²", rt, ground, total.Area)
		}
		if p.Lots != 5 {
			t.Errorf("%s: %d lots, want the 5 whose center is inside the boundary", rt, p.Lots)
		}
		if p.TaggedSpaces != 40 {
			t.Errorf("%s: %d spaces from capacity tags, want 40", rt, p.TaggedSpaces)
		}
		surface, unspecified := kinds[resource.ParkingSurface], kinds[resource.ParkingUnspecified]
		if surface.Lots != 2 || unspecified.Lots != 1 || kinds[resource.ParkingMultiStory].Lots != 1 || kinds[resource.ParkingUnderground].Lots != 1 {
			t.Errorf("%s: lots by kind %+v, want 2 surface, 1 unspecified, 1 multi-story, 1 underground", rt, p.Kinds)
		}
		// The edge lot is as large as "large": a quarter of it is inside.
		if lone := surface.Area; lone <= 0 || !p.HasSizes {
			t.Fatalf("%s: surface area %.1f, sizes stored %v", rt, lone, p.HasSizes)
		}
		small, mid, large := p.SurfaceSizes[0], p.SurfaceSizes[2], p.SurfaceSizes[4]
		if !(small < mid && mid < large) || math.Abs(mid-4*small) > 0.01*mid || math.Abs(large-4*mid) > 0.01*large {
			t.Errorf("%s: surface lot sizes %v, want the three inside lots, each four times the last", rt, p.SurfaceSizes)
		}
		if want := small + large*1.25; math.Abs(surface.Area-want) > 0.02*want {
			t.Errorf("%s: surface ground %.1f m², want the small and large lots and a quarter of the edge lot, %.1f m²", rt, surface.Area, want)
		}
		if u := kinds[resource.ParkingUnderground]; u.Area != 0 || u.Spaces <= 0 {
			t.Errorf("%s: underground %+v, want spaces and no ground", rt, u)
		}
		if g := kinds[resource.ParkingMultiStory]; math.Abs(g.Area-mid) > 0.01*mid || g.Spaces < 3*int(mid/resource.ParkingSpaceAreaM2)-3 {
			t.Errorf("%s: garage %+v, want one deck of ground (%.1f m²) and three decks of spaces", rt, g, mid)
		}
	}
}
