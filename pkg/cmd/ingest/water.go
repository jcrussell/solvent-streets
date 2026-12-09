package ingest

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/jcrussell/solvent-streets/internal/geo"
	ingestpkg "github.com/jcrussell/solvent-streets/internal/ingest"
)

// waterStripMinAreaRatio is the lower bound on stripped-to-original
// boundary area that we accept from the OSM water subtraction. This is
// the BACKSTOP guard — the per-polygon validation in
// internal/ingest/water.go (acceptWaterPolygon) plus the clip-to-
// boundary intersection in internal/geo/subtract.go are the primary
// defenses against mis-stitched water polygons. The aggregate guard
// only fires when the stripped boundary is reduced to a sliver despite
// those primary defenses passing — almost always a sign the entire
// pipeline is producing garbage rather than a single rogue polygon.
//
// Calibrated against Boston: Boston's Nominatim boundary legitimately
// contains ~50% harbor water (Boston has municipal jurisdiction over
// Boston Harbor, the Inner Harbor, parts of Massachusetts Bay, etc.),
// so a correct strip leaves ~50% of original area as land. A threshold
// of 0.1 means we abort only when 90%+ of the boundary was subtracted,
// well past any plausible real city. Tune up if a future city
// genuinely strips below 10% (it shouldn't); tune down if false
// positives appear on cities with extreme water ratios.
const waterStripMinAreaRatio = 0.1

// ErrWaterStripOverSubtracted signals that the post-subtraction
// boundary is too small relative to the original, which almost always
// indicates a mis-stitched OSM water polygon (or the union of several)
// covering far more area than actual water. Sentinel so callers can
// errors.Is and so tests can pin the failure mode.
var ErrWaterStripOverSubtracted = errors.New("water strip over-subtracted")

// ErrWaterFetch signals that the OSM water fetch itself failed (network
// error, upstream timeout, a response still truncated at the deepest
// quadrant split). It is a HARD failure, unlike the geometry-side soft
// failures: falling back would save the UNSTRIPPED boundary, and every
// later ingest reuses a saved boundary ("Using cached boundary"), so one
// transient Overpass hiccup would permanently leave open water in the
// city's area denominator. Failing saves nothing,
// so the next ingest retries.
var ErrWaterFetch = errors.New("water fetch failed")

// ErrRoadsFetch signals that every road source failed while resolving a
// fresh boundary. The roads are the water strip's land evidence, so it is a
// HARD failure like ErrWaterFetch: nothing is saved, and the next ingest
// retries.
var ErrRoadsFetch = errors.New("roads fetch failed")

// waterFetcher abstracts the OSM water fetch so tests can inject a
// fake response without spinning up an httptest server inside the
// internal/ingest package. The interface is intentionally narrow and is
// defined in the consumer, not in internal/ingest.
// probes are points on the city's land (ingestpkg.LandProbes); the
// water-stitching pipeline uses them to drop water candidates that hold
// city land and to disambiguate coastline closures.
type waterFetcher func(ctx context.Context, client *http.Client, bbox [4]float64, probes ingestpkg.LandProbes) (string, error)

// stripWaterFromBoundary tries to subtract OSM water from boundaryGJSON,
// with probes as the city's land (see ingest.FetchOSMWater).
//
// Returns (stripped, warn, err):
//   - (gjson, "", nil)  - success; use stripped boundary, caller appends
//     "+osm-water" to its existing source label
//   - ("", "", nil)     - no water in bbox; use unstripped boundary
//   - ("", warn, nil)   - soft failure (geometry: bbox, subtract); log warn
//     and fall back. These are deterministic, so a retry could not succeed
//     where this run failed.
//   - ("", "", err)     - HARD failure: the water fetch failed
//     (ErrWaterFetch; retryable, so nothing may be saved) or the
//     over-subtraction guard tripped (ErrWaterStripOverSubtracted); abort
//
// boundaryGJSON itself is preserved verbatim: the caller holds onto it for
// the road-coverage backstop (chooseBoundary), whose fallbacks are built
// from it.
//
// The err return wraps ErrWaterFetch or ErrWaterStripOverSubtracted (the
// latter with areas + ratio); callers should attach the city name via
// ErrHint so the operator can identify which city is affected.
//
// The source label is composed by the caller (fetchBoundary) so the
// upstream fetch (nominatim vs overpass-relation) is preserved in the
// final label — e.g., "nominatim+osm-water" or "overpass-relation+osm-water".
func stripWaterFromBoundary(
	ctx context.Context,
	client *http.Client,
	fetchWater waterFetcher,
	boundaryGJSON string,
	probes ingestpkg.LandProbes,
) (gjson, warn string, err error) {
	bbox, err := geo.BBoxFromGeoJSON(boundaryGJSON)
	if err != nil {
		return "", fmt.Sprintf("water strip skipped: bbox: %v", err), nil
	}
	waterGJSON, err := fetchWater(ctx, client, bbox, probes)
	if err != nil {
		return "", "", fmt.Errorf("%w: %w", ErrWaterFetch, err)
	}
	if waterGJSON == "" {
		return "", "", nil
	}
	stripped, err := geo.SubtractGeoJSON(ctx, boundaryGJSON, waterGJSON)
	if err != nil {
		return "", fmt.Sprintf("water strip skipped: subtract: %v", err), nil
	}
	origArea, errOrig := geo.BoundaryArea(ctx, boundaryGJSON)
	stripArea, errStrip := geo.BoundaryArea(ctx, stripped)
	if errOrig == nil && errStrip == nil && !acceptStripRatio(origArea, stripArea, waterStripMinAreaRatio) {
		return "", "", fmt.Errorf("%w: stripped %.0f sq m is %.1f%% of original %.0f sq m",
			ErrWaterStripOverSubtracted, stripArea, 100*stripArea/origArea, origArea)
	}
	return stripped, "", nil
}

// acceptStripRatio returns true iff the stripped boundary is at least
// `threshold` fraction of the original. Extracted as a pure helper so
// the ratio guard can be unit-tested without httptest, geometry, or
// network plumbing. A zero or negative original area is treated as a
// degenerate input that can't be ratio-checked — accept it and let
// downstream surface the real problem.
func acceptStripRatio(orig, stripped, threshold float64) bool {
	if orig <= 0 {
		return true
	}
	return stripped/orig >= threshold
}
