package ingest

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/hint"
	ingestpkg "github.com/jcrussell/solvent-streets/internal/ingest"
)

// stripCoverageMinRatio is the minimum fraction of bbox-queried road
// features whose first coord must fall inside a stored boundary for the
// boundary to pass the post-strip road-coverage gate. Calibrated on
// 2026-05-28 against the broken cohort (Brisbane, SF, Albany, Pinole,
// Belvedere: 0.000–0.006) versus the worst working case (Tiburon at
// 0.383, NYC at 0.473). The 0.15 threshold gives a 60× margin above
// the broken cohort and a 2.5× margin below the worst working case.
// Living-document: tune up only with evidence that a real-world
// working city dropped below this floor; tune down only after seeing a
// real inversion squeak through.
const stripCoverageMinRatio = 0.15

// ErrBoundaryInvertedVsRoads signals that BOTH the stripped boundary
// AND the unstripped Nominatim boundary contain too few of the city's
// own ingested road features. This is the last-resort hard error after
// the rollback path also fails — it almost always means Nominatim
// returned the wrong administrative unit (or the relation-id override
// points at the wrong city). Sentinel so callers can errors.Is.
var ErrBoundaryInvertedVsRoads = errors.New("boundary excludes most of the city's own roads")

// validateBoundaryAgainstRoads returns the fraction of road features
// whose first coord falls strictly inside boundaryGJSON. ok is false
// when there's nothing to measure (no roads, or the boundary geometry
// is unparseable); callers should skip the gate in that case rather
// than fail.
//
// Roads are unimpeachable land probes: a `highway=*` way's first node
// is its starting intersection, virtually always on land. Bridge
// midpoints over water are not relevant because we only consult coords[0],
// which lives at the bridge's land-side approach. A road-based gate is the
// right shape of defense because the boundary's own PointOnSurface cannot
// tell a land-dominated polygon from a water-dominated one.
func validateBoundaryAgainstRoads(boundaryGJSON string, roads []db.Feature) (float64, bool) {
	if len(roads) == 0 {
		return 0, false
	}
	_, polys, err := geo.ParseLonLatPolygons(boundaryGJSON)
	if err != nil || !slices.ContainsFunc(polys, func(p geo.LonLatPolygon) bool { return len(p) > 0 && len(p[0]) > 0 }) {
		return 0, false
	}
	// Bbox-rejecting per polygon turns the worst-case O(probes × vertices)
	// into O(probes_in_polygon_bbox × vertices) plus O(probes).
	inBoundary := geo.NewPolygonsTester(polys)
	var inside, total int
	for _, r := range roads {
		coord, ok := extractFirstCoord(r.GeometryJSON)
		if !ok {
			continue
		}
		total++
		if inBoundary(coord) {
			inside++
		}
	}
	if total == 0 {
		return 0, false
	}
	return float64(inside) / float64(total), true
}

// extractFirstCoord returns the first [lon, lat] of a GeoJSON
// LineString / Polygon / MultiLineString. Polygons return the
// exterior ring's first vertex. Other types return ok=false.
func extractFirstCoord(geometryJSON string) ([2]float64, bool) {
	gtype, parts := geo.LonLatParts(geometryJSON)
	if gtype == geo.GeomPoint || len(parts) == 0 || len(parts[0]) == 0 {
		return [2]float64{}, false
	}
	return parts[0][0], true
}

// describeGateFailure produces the hint text for ErrBoundaryInvertedVsRoads.
// Extracted so the message lives next to the threshold and stays in sync
// when either is tuned.
func describeGateFailure(cityName string, ratioStripped, ratioOriginal float64) string {
	return fmt.Sprintf(
		"Stripped boundary coverage %.1f%%; unstripped Nominatim coverage %.1f%%; "+
			"both below %.0f%% threshold. Nominatim probably returned the wrong "+
			"administrative unit for %q. Fix: find the OSM admin_level=8 relation "+
			"at https://overpass-turbo.eu/ and set [[cities]].boundary_relation_id "+
			"in pvmt.toml.",
		100*ratioStripped, 100*ratioOriginal, 100*stripCoverageMinRatio, cityName,
	)
}

// chooseBoundary is the road-coverage backstop,
// run on a fresh boundary before it is saved: it returns the boundary to
// save, its source label, and a note to warn with when it replaced the
// stripped one. unstripped is the fetched boundary and stripped what the
// water strip left of it ("" when nothing was stripped); roads are the
// roads fetched over the unstripped boundary's bbox.
//
// The stripped boundary is kept when at least stripCoverageMinRatio of the
// roads touching its bbox have their first coord inside it: the roads a
// fetch over its bbox returns, which is what the ratio is calibrated on.
// When the strip is inverted it tries, in order: (1) the geometric
// complement of the stripped shape, which recovers the land when the water
// polygon came back covering land instead of water; (2) failing that, the
// unstripped shape. When even the unstripped shape fails it returns
// ErrBoundaryInvertedVsRoads wrapped with an operator-actionable hint. Every
// candidate is measured against the same road set. With no roads to measure
// it keeps the stripped boundary.
//
// Why the complement is preferred over the unstripped rollback: when
// the stitched OSM water polygon is inverted (covers land, not water —
// e.g. SF, where two coastline land-probes can't disambiguate the
// bay), B-water yields the WATER part, so B-(B-water) = B∩water_poly
// recovers the land. That fixes both the paved-area numerator AND the
// paved_share denominator (a land-only boundary), whereas the unstripped
// rollback leaves the bay/ocean in the boundary and understates
// paved_share for coastal cities. Validated on SF: B-water=481 km² at
// 0.6% road coverage; B-(B-water)=119.5 km² (≈SF land) at 43%.
//
// The roads are the water strip's own land probes too (fetchBoundary), so
// the backstop firing means the strip went wrong despite them.
func chooseBoundary(
	ctx context.Context,
	cityName, unstripped, stripped, strippedSource, unstrippedSource string,
	roads []db.Feature,
) (gjson, source, note string, err error) {
	current, currentSource := unstripped, unstrippedSource
	if stripped != "" {
		current, currentSource = stripped, strippedSource
	}
	if bbox, err := geo.BBoxFromGeoJSON(current); err == nil {
		roads = ingestpkg.FeaturesTouchingBBox(roads, bbox)
	}
	ratioStripped, ok := validateBoundaryAgainstRoads(current, roads)
	if !ok || ratioStripped >= stripCoverageMinRatio {
		return current, currentSource, "", nil
	}

	// Strip is inverted. First try the complement B-(B-water), which
	// recovers a land-only boundary when the water polygon covered land.
	// Only when a water strip actually happened; otherwise current is B
	// and the complement is empty.
	if stripped != "" {
		if inverted, err := geo.SubtractGeoJSON(ctx, unstripped, stripped); err == nil && inverted != "" {
			if ratioInv, ok := validateBoundaryAgainstRoads(inverted, roads); ok && ratioInv >= stripCoverageMinRatio {
				invSource := strippedSource + "-inverted"
				return inverted, invSource, fmt.Sprintf(
					"Water-strip inversion recovered for %s: stripped boundary contained %.1f%% of road centroids (< %.0f%% threshold); restored land via complement (%.1f%% coverage, source=%s).",
					cityName, 100*ratioStripped, 100*stripCoverageMinRatio, 100*ratioInv, invSource,
				), nil
			}
		}
	}

	// Complement didn't recover the land either. Roll back to the
	// unstripped boundary — safe for the paved-area numerator, but leaves
	// any water in the paved_share denominator.
	ratioOriginal, ok := validateBoundaryAgainstRoads(unstripped, roads)
	if !ok || ratioOriginal < stripCoverageMinRatio {
		return "", "", "", hint.Withf(
			fmt.Errorf("%w: city=%q stripped=%.3f original=%.3f", ErrBoundaryInvertedVsRoads, cityName, ratioStripped, ratioOriginal),
			"%s", describeGateFailure(cityName, ratioStripped, ratioOriginal),
		)
	}
	return unstripped, unstrippedSource, fmt.Sprintf(
		"Water-strip rollback for %s: stripped boundary contained %.1f%% of road centroids (< %.0f%% threshold); restored unstripped boundary (%.1f%% coverage, source=%s).",
		cityName, 100*ratioStripped, 100*stripCoverageMinRatio, 100*ratioOriginal, unstrippedSource,
	), nil
}
