package compute

import (
	"context"
	"fmt"

	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/filter"
	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/metric"
	"github.com/jcrussell/solvent-streets/internal/resource"
)

// widthBasisLine is the progress line for a resource whose widths are measured.
func widthBasisLine(b resource.WidthBasis) string {
	return fmt.Sprintf("  Widths: %d measured, %d from roads of the same name, %d from the nearest measured roads, %d from the city's class mean, %d from the cross-city class mean, %d from tags",
		b.Read, b.Name, b.Near, b.Class, b.Prior, b.Inferred)
}

// widthHexRows returns, for roads, what each hex's carriageways are buffered
// to and how near the evidence for it lies: metric.MeanWidth, the mean width
// by length of the carriageway in the hex, and metric.WidthLocalShare, the
// part of that length whose width is the road's own reading or is filled
// from measured roads of its name or near it (the rest takes a class mean or
// its tags). Both are stored for every owner's roads (the roads subject) and
// for the city's own (roads:city), as the coverage is.
//
// A road's length is spread over the hexes its buffered polygon overlaps, by
// the part of the polygon in each (geo.ComputeHexWeightedSharesN), so a road
// crossing a hex edge counts in both hexes and a junction's overlap counts
// once per road: this is a mean over roads, not a measure of area. A road
// resource.RoadWidths has no length or width for takes no part. A city none
// of whose roads is measured locally stores no share rows, so a city
// without readings has no such coloring to offer rather than one of zeros;
// any other stores the share in both scopes, on every hex that has a mean
// width, so the two colorings always cover the same hexes of the same
// scope.
//
// Other resources get no rows. ctx cancellation yields partial rows, like
// every hex pass; the caller checks ctx.Err() before saving.
func (c *computer) widthHexRows(ctx context.Context, buffered []resource.BufferedFeature, hexes []geo.Hex) []db.HexMetric {
	rt := c.opts.ResourceType.Type()
	if rt.Bare() != resource.TypeRoads {
		return nil
	}
	cols := make([][]float64, 2*widthColsPerScope)
	for i := range cols {
		cols[i] = make([]float64, len(buffered))
	}
	for i, b := range buffered {
		length, width, _, _, _, ok := resource.RoadWidths(b.Feature, c.proj)
		if !ok {
			continue
		}
		var local float64
		switch b.Feature.WidthFrom {
		case resource.WidthFromRead, resource.WidthFromName, resource.WidthFromNear:
			local = length
		case resource.WidthFromClass, resource.WidthFromPrior, resource.WidthFromTags:
		}
		scopes := 1
		if filter.ClassifyJurisdiction(b.Feature.Tags) == filter.JurisdictionCity {
			scopes = 2
		}
		for s := range scopes {
			cols[s*widthColsPerScope+widthColLength][i] = length
			cols[s*widthColsPerScope+widthColWidth][i] = length * width
			cols[s*widthColsPerScope+widthColLocal][i] = local
		}
	}
	shares := geo.ComputeHexWeightedSharesN(ctx, hexes, resource.Geoms(buffered), cols, nil)
	// Every owner's roads include the city's, so the first scope's local
	// column says whether any road at all is measured locally.
	var anyLocal bool
	for _, sh := range shares {
		anyLocal = anyLocal || sh.Values[widthColLocal] > 0
	}
	var rows []db.HexMetric
	for s, scope := range []resource.Type{rt, rt.With(resource.ScopeCity)} {
		rows = append(rows, widthHexScopeRows(resource.Subject(scope), shares, s*widthColsPerScope, anyLocal)...)
	}
	return rows
}

// The columns widthHexRows spreads over the hexes for each scope: a road's
// length, its length times its width, and its length where its width is
// measured locally. Every owner's roads take the first three columns and the
// city's the next three.
const (
	widthColLength = iota
	widthColWidth
	widthColLocal
	widthColsPerScope
)

// widthHexScopeRows turns one scope's columns of shares, starting at column
// first, into its rows under subject; withLocal says whether to store the
// share of locally measured length.
func widthHexScopeRows(subject string, shares []geo.HexShares, first int, withLocal bool) []db.HexMetric {
	var rows []db.HexMetric
	for _, sh := range shares {
		length := sh.Values[first+widthColLength]
		if length <= 0 {
			continue
		}
		rows = append(rows, db.HexMetric{HexID: sh.HexID, Metric: metric.MeanWidth, Subject: subject,
			Value: sh.Values[first+widthColWidth] / length})
		if withLocal {
			rows = append(rows, db.HexMetric{HexID: sh.HexID, Metric: metric.WidthLocalShare, Subject: subject,
				Value: min(sh.Values[first+widthColLocal]/length, 1)})
		}
	}
	return rows
}
