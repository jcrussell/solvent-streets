package resource

import (
	"context"
	"fmt"

	"github.com/jcrussell/solvent-streets/internal/geo"
)

type Sidewalk struct{}

func (s *Sidewalk) Type() Type       { return TypeSidewalks }
func (s *Sidewalk) HasCohorts() bool { return false }

// Sidewalks are concrete, not asphalt — see forecast/material.go.
func (s *Sidewalk) AsphaltSurfaced() bool { return false }

func (s *Sidewalk) OverpassQuery(bbox [4]float64) string {
	return fmt.Sprintf(`[out:json][timeout:%d];
(
  way["footway"="sidewalk"](%f,%f,%f,%f);
);
out geom;`, OverpassTimeoutS, bbox[0], bbox[1], bbox[2], bbox[3])
}

func (s *Sidewalk) BufferFeaturesPaired(ctx context.Context, features []Feature, proj geo.Projector) []BufferedFeature {
	return bufferFeaturesPaired(ctx, features, proj, func(f Feature) float64 { return geo.InferSidewalkWidth(f.Tags) })
}
