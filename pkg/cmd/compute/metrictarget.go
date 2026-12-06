package compute

import (
	"context"
	"io"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/geo"
)

// MetricTarget is the shared geometry a per-hex metric producer (service
// coverage, population) computes against: the boundary-clipped hex grid the
// pavement passes use, in the city's projection, so hex ids line up. Each
// producer writes its rows under its own run, independent of any compute,
// so recomputing roads never hides them.
type MetricTarget struct {
	Proj *geo.UTMProjector
	Grid []geo.Hex
}

// LoadMetricTarget resolves a MetricTarget for one city. prebuilt is the
// boundary and grid `pvmt all compute` already built for the city (nil builds
// them here).
func LoadMetricTarget(ctx context.Context, store db.Store, cfg *config.Config, city *config.CityConfig,
	prebuilt *geo.CityGeometry, errOut io.Writer) (*MetricTarget, error) {
	if prebuilt == nil {
		// Same grid the pavement passes use, so hex ids line up.
		var err error
		if prebuilt, err = LoadCityGeometry(ctx, store, cfg, city, errOut); err != nil {
			return nil, err
		}
	}
	return &MetricTarget{Proj: prebuilt.Boundary.Proj, Grid: prebuilt.Grid}, nil
}
