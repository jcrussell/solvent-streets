package compute

import (
	"context"

	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/results"
)

// lineLength returns rt's centerline length inside the boundary over
// features (results.LengthInside) for the resource that stores one
// (sidewalks), and 0 for every other: roads store theirs with their widths
// (widthRows) and parking has none.
func (c *computer) lineLength(ctx context.Context, rt resource.Type, features []resource.Feature) (float64, error) {
	if rt.Bare() != resource.TypeSidewalks {
		return 0, nil
	}
	return results.LengthInside(ctx, features, c.boundary)
}
