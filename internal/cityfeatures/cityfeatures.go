// Package cityfeatures reads a city's stored features of one resource as
// compute measures them: the stored rows, less what is not pavement to
// measure and all but one road network (resource.MeasuredFeatures), at the
// widths compute buffers them to (resource.ResolveWidths over the city's
// stored width readings). The roads compute, the combined pass, service
// routing and `pvmt <resource> list` all read through it, so they see the
// same features at the same widths.
package cityfeatures

import (
	"context"
	"fmt"
	"slices"

	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/featattr"
	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/resource"
)

// Loaded is a resource's stored features as compute measures them.
type Loaded struct {
	// Features are the features compute measures, in stored order.
	Features []resource.Feature
	// Stored is how many rows of the resource are stored, measured or not.
	Stored int
	// Source is the road network measured where a city holds roads from two
	// sources ("" otherwise), and LeftOut how many rows of the other it left
	// out (resource.MeasuredFeatures).
	Source  string
	LeftOut int
	// Basis is where the roads' widths come from (zero for a resource with
	// no width attribute, and before widths are resolved).
	Basis resource.WidthBasis
}

// Measured reads the stored features of resource t and keeps the ones
// compute measures, at their tag widths: Load without the width readings,
// for a pass that routes over roads rather than buffering them.
func Measured(ctx context.Context, store db.Store, t resource.Type) (Loaded, error) {
	rows, err := store.ListFeatures(ctx, t)
	if err != nil {
		return Loaded{}, fmt.Errorf("list features: %w", err)
	}
	features, source, leftOut := resource.MeasuredFeatures(t, db.ResourceFeatures(rows))
	return Loaded{Features: features, Stored: len(rows), Source: source, LeftOut: leftOut}, nil
}

// Load is Measured with each feature at the width compute buffers it to,
// projected by proj (the city's, from its boundary).
func Load(ctx context.Context, store db.Store, t resource.Type, proj geo.Projector) (Loaded, error) {
	l, err := Measured(ctx, store, t)
	if err != nil || len(l.Features) == 0 {
		return l, err
	}
	l.Features, l.Basis, err = Widths(ctx, store, t, l.Features, proj)
	return l, err
}

// Widths gives the features of resource t their measured widths
// (resource.ResolveWidths over the city's stored width readings, which may
// be none), and reports where each road's width comes from. A resource with
// no width attribute gets features back untouched and a zero basis.
//
// It reads the widths only of a resource whose compute lists them among its
// inputs (db.ProducerAttributes), so a stored width is never read without
// its digest being recorded with the run; compute reads the digest before
// this reads the rows.
func Widths(ctx context.Context, store db.Store, t resource.Type, features []resource.Feature, proj geo.Projector) ([]resource.Feature, resource.WidthBasis, error) {
	if !slices.Contains(db.ProducerAttributes(t), featattr.Width) {
		return features, resource.WidthBasis{}, nil
	}
	rows, err := store.ListFeatureAttributes(ctx, t, featattr.Width)
	if err != nil {
		return nil, resource.WidthBasis{}, fmt.Errorf("list measured widths: %w", err)
	}
	read := make(map[string]resource.WidthReading, len(rows))
	for _, r := range rows {
		// Only a width measured on the road itself is a reading; any other
		// method is someone else's fill, which ResolveWidths does itself.
		if r.Method == featattr.MethodRead {
			reading := resource.WidthReading{WidthM: r.Value}
			if r.Represents != nil {
				reading.RepresentsM = *r.Represents
			}
			read[r.FeatureID] = reading
		}
	}
	resolved, basis := resource.ResolveWidths(features, read, proj)
	return resolved, basis, nil
}
