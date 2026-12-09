package export

import (
	"context"

	"github.com/jcrussell/solvent-streets/internal/geo"
)

// Test shorthands for the …On builders, each drawing its own grid. Production
// shares one DrawnGrid across meta.json, hexgrid.geojson and hex-metrics.json.

func BuildMeta(ctx context.Context, entry CityEntry, snapshotID int64) (MetaJSON, error) {
	return BuildMetaOn(ctx, entry, snapshotID, NewDrawnGrid(ctx, entry, nil))
}

func BuildHexGeoJSON(ctx context.Context, entry CityEntry, proj *geo.UTMProjector) (map[string]any, error) {
	return BuildHexGeoJSONOn(ctx, entry, NewDrawnGrid(ctx, entry, proj))
}

func BuildHexMetrics(ctx context.Context, entry CityEntry) (*HexMetricsJSON, error) {
	return BuildHexMetricsOn(ctx, entry, NewDrawnGrid(ctx, entry, nil))
}
