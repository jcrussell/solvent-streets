package ingest

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/httpio"
	"github.com/jcrussell/solvent-streets/internal/logs"
	"github.com/jcrussell/solvent-streets/internal/resource"
)

// FetchOSMWater queries Overpass for OSM water polygons inside bbox and
// returns a single GeoJSON MultiPolygon string. Three source shapes
// are supported: closed `natural=water` ways, `natural=water`
// multipolygon relations (whose outer/inner member ways are stitched
// into rings here), and `natural=coastline` linestrings (which only
// enclose the sea once their endpoints are closed along the query
// bbox). Empty water responses return ("", nil) — callers must treat
// this as a benign no-op (no water in the bbox).
//
// probes are lon/lat points on the city's land (LandProbes): dense road
// probes (RoadLandProbes), or sparse interior points, one per sub-polygon
// of the city boundary (InteriorLandProbes). A candidate holding more than
// probes.MaxHits of them (any, for sparse probes) holds city land: a water
// way or relation polygon that does is dropped. They also disambiguate
// coastline closures: an open chain's closure produces two candidate rings
// (CW and CCW around bbox edges), and the water-side ring is the one that
// holds no city land. If both candidates hold land, the chain doesn't
// cleanly separate water from land and is dropped. This invariant catches
// OSM coastline ways digitized in inconsistent orientations relative to the
// right-hand-water convention.
//
// baseURL is the Overpass interpreter to query; empty uses
// DefaultOverpassURL.
func FetchOSMWater(ctx context.Context, client *http.Client, baseURL string, bbox [4]float64, probes LandProbes) (string, error) {
	return fetchOSMWater(ctx, client, cmp.Or(baseURL, DefaultOverpassURL), bbox, probes)
}

func fetchOSMWater(ctx context.Context, client *http.Client, baseURL string, bbox [4]float64, probes LandProbes) (string, error) {
	// Split only the FETCH on truncation — never the ASSEMBLY. Each
	// quadrant query returns full geometry for every element it
	// intersects, so the deduped union of quadrant elements equals the
	// full-bbox element set. assembleWaterGeoJSON then runs ONCE against
	// the ORIGINAL bbox, so coastline closing and the land-probe logic
	// (both tied to the query bbox) behave identically to a single big
	// successful query — quadrant edges never enter the geometry.
	elements, err := fetchSplitting(bbox, splitLogger(ctx),
		func(bbox [4]float64) ([]overpassElement, error) {
			body, err := postOverpass(ctx, client, baseURL, buildWaterQuery(bbox))
			if err != nil {
				return nil, err
			}
			return parseWaterElements(body)
		},
		func(e overpassElement) string { return fmt.Sprintf("%s:%d", e.Type, e.ID) })
	if err != nil {
		return "", err
	}
	return assembleWaterGeoJSON(ctx, elements, bbox, probes)
}

// parseWaterElements unmarshals an Overpass water response body. Malformed
// JSON (a response cut off mid-stream) and a server truncation remark
// (runtime timeout / OOM) both return an isParseError-class error, so
// fetchSplitting splits the bbox on either and a single-response caller
// fails loudly: a truncated water response would under-report water and
// silently inflate land area.
func parseWaterElements(data []byte) ([]overpassElement, error) {
	elements, err := decodeOverpass(data)
	if err != nil {
		return nil, fmt.Errorf("water: %w", err)
	}
	return elements, nil
}

// maxResponseBodyBytes caps every external API response (Overpass,
// ArcGIS, Nominatim). It is seeded from the shared httpio limit so the
// ingest read paths and the cache transport share one default. A var (not
// const) so tests can shrink it without round-tripping 100 MB through an
// httptest.Server. Read via httpio.ReadAllLimit, which errors on overflow
// instead of silently truncating.
var maxResponseBodyBytes = httpio.MaxResponseBodyBytes

// postOverpass issues the project-standard Overpass query POST and
// returns the raw response body. Used by all Overpass call sites so
// the HTTP shape (UA, retry, response-size cap, status check) lives
// in one place.
func postOverpass(ctx context.Context, client *http.Client, baseURL, query string) ([]byte, error) {
	req, err := http.NewRequestWithContext(httpio.AllowRetry(ctx), http.MethodPost, baseURL, strings.NewReader(url.Values{"data": {query}}.Encode()))
	if err != nil {
		return nil, fmt.Errorf("create overpass request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// User-Agent is stamped unconditionally by userAgentTransport.RoundTrip.

	body, err := httpio.Do(client, req, maxResponseBodyBytes)
	if err != nil {
		return nil, fmt.Errorf("overpass: %w", err)
	}
	return body, nil
}

func buildWaterQuery(bbox [4]float64) string {
	// bbox is [south, west, north, east] — Overpass expects the same order.
	// The coastline query is separate from the water query because the
	// post-processing differs (coastline ways need bbox-edge closing).
	return fmt.Sprintf(
		`[out:json][timeout:%d];(way["natural"="water"](%f,%f,%f,%f);relation["natural"="water"](%f,%f,%f,%f);way["natural"="coastline"](%f,%f,%f,%f););out geom;`,
		resource.OverpassTimeoutS,
		bbox[0], bbox[1], bbox[2], bbox[3],
		bbox[0], bbox[1], bbox[2], bbox[3],
		bbox[0], bbox[1], bbox[2], bbox[3],
	)
}

// ringPolygon is an outer ring with optional holes (lon/lat pairs): a water
// body, a boundary part or an OSM multipolygon member.
type ringPolygon struct {
	outer [][2]float64
	holes [][][2]float64
}

// areas returns the unsigned lon/lat areas of the outer ring and of the
// holes together. Holes of a valid polygon do not overlap, so their areas add
// up, and outer-holes is the polygon's area.
func (p ringPolygon) areas() (outer, holes float64) {
	outer = math.Abs(ringSignedArea(p.outer))
	for _, h := range p.holes {
		holes += math.Abs(ringSignedArea(h))
	}
	return outer, holes
}

// assembleWaterGeoJSON builds the water MultiPolygon GeoJSON from a set of
// raw Overpass elements against bbox: closed water ways, water relations,
// and coastline ways closed along the bbox edges (see FetchOSMWater). This
// is the bbox-tied assembly stage — it MUST run once against the original
// query bbox, never per quadrant, or coastlines would close along quadrant
// edges and corrupt land area. Returns ("", nil) when no water survives.
func assembleWaterGeoJSON(ctx context.Context, elements []overpassElement, bbox [4]float64, landProbes LandProbes) (string, error) {
	bboxArea := bboxLonLatArea(bbox)
	probes := newLandProbeIndexFor(landProbes)
	polys := make([]ringPolygon, 0, len(elements))
	coastWays := make([][][2]float64, 0, len(elements))
	var sumBBoxFrac float64
	for _, e := range elements {
		coastline, addedPolys, addedFrac := classifyWaterElement(ctx, e, bboxArea, probes)
		if coastline != nil {
			coastWays = append(coastWays, coastline)
		}
		polys = append(polys, addedPolys...)
		sumBBoxFrac += addedFrac
	}

	chains := stitchCoastlineChains(coastWays)
	if probes.dense {
		// With road probes the coastlines cut the bbox into faces, each
		// classified by the roads it holds; an
		// island's closed CCW ring is land, a hole in the face around it.
		boundary := boundaryLonLat(landProbes.Boundary)
		for _, p := range coastlineFaces(ctx, chains, bbox, probes, coastlineIslands(chains, bbox), boundary) {
			sumBBoxFrac += logAcceptedWaterPolygon(ctx, "water coastline: accepted face", "holes", int64(len(p.holes)), p.outer, bboxArea)
			polys = append(polys, p)
		}
	} else {
		for chainIdx, chain := range chains {
			coastlinePolys, addedFrac := closeAndAcceptCoastline(ctx, chainIdx, chain, bbox, bboxArea, probes)
			polys = append(polys, coastlinePolys...)
			sumBBoxFrac += addedFrac
		}
	}

	logs.From(ctx).Debug("water parse: summary",
		"accepted_polygons", len(polys),
		"sum_bbox_frac", sumBBoxFrac,
	)

	if len(polys) == 0 {
		return "", nil
	}
	polys = clipWaterToBBox(ctx, polys, bbox)
	if len(polys) == 0 {
		return "", nil
	}
	return polysToMultiPolygonGeoJSON(polys)
}

// classifyWaterElement handles one Overpass element. For coastlines it
// returns the raw coordinate sequence (the caller stitches them later);
// for closed water ways and water relations it returns the accepted
// polygons. The non-coastline path applies acceptWaterPolygon AND a
// per-polygon land-probe check (water polygons whose outer ring
// contains a presumed-land point are dropped — they're traced around
// land in the wrong direction). Rejected polygons are logged at WARN
// with their OSM id and reason.
func classifyWaterElement(ctx context.Context, e overpassElement, bboxArea float64, probes *landProbeIndex) (coastline [][2]float64, polys []ringPolygon, fracSum float64) {
	switch e.Type {
	case elementWay:
		coords := resolveWayCoords(e, nil)
		if e.Tags["natural"] == "coastline" {
			return coords, nil, 0
		}
		if !isClosedRing(coords) {
			return nil, nil, 0
		}
		if ok, reason := acceptWaterPolygon(coords, probes.capArea(bboxArea)); !ok {
			logs.From(ctx).Debug("water way: rejected polygon",
				"way", e.ID, "reason", reason, "vertices", len(coords),
			)
			return nil, nil, 0
		}
		if hits := probes.RingHits(coords); probes.landHit(hits) {
			logs.From(ctx).Debug("water way: dropped polygon containing city land",
				"way", e.ID, "land_hits", hits, "land_probes", probes.Len(),
				"vertices", len(coords),
			)
			return nil, nil, 0
		}
		frac := logAcceptedWaterPolygon(ctx, "water way: accepted polygon", "way", e.ID, coords, bboxArea)
		return nil, []ringPolygon{{outer: coords}}, frac
	case elementRelation:
		relPolys := polygonsFromRelation(ctx, e, probes.capArea(bboxArea))
		kept := make([]ringPolygon, 0, len(relPolys))
		var total float64
		for _, p := range relPolys {
			if hits := probes.PolygonHits(p); probes.landHit(hits) {
				logs.From(ctx).Debug("water relation: dropped polygon containing city land",
					"relation", e.ID, "land_hits", hits, "land_probes", probes.Len(),
					"outer_vertices", len(p.outer), "holes", len(p.holes),
				)
				continue
			}
			total += logAcceptedWaterPolygon(ctx, "water relation: accepted polygon", "relation", e.ID, p.outer, bboxArea)
			kept = append(kept, p)
		}
		return nil, kept, total
	default:
		return nil, nil, 0
	}
}

// closeAndAcceptCoastline closes one stitched coastline chain into water-
// side rings. Returns the surviving rings as ringPolygons plus the sum of
// their bbox-area fractions for the summary log.
//
// Unlike the closed-way and relation-outer paths, coastline rings are NOT
// gated by the maxOuterBboxAreaFraction cap. By the time a ring is returned
// from closeCoastlineChain it has already passed that path's principled
// water/land discriminators — closed, CW orientation (CCW islands dropped),
// and RingHits == 0 (contains none of the city's land probes). The bbox-
// fraction cap adds nothing here and actively misfires for cities whose
// admin boundary extends into open water: their query bbox is mostly water,
// so the legitimate bay ring exceeds the cap and gets wrongly rejected
// (Foster City's SF Bay ring, 85.6% of a bay-dominated bbox). The
// downstream clip-to-boundary (geo.SubtractGeoJSON) and the aggregate
// waterStripMinAreaRatio backstop guard against any over-subtraction.
func closeAndAcceptCoastline(ctx context.Context, chainIdx int, chain [][2]float64, bbox [4]float64, bboxArea float64, probes *landProbeIndex) (polys []ringPolygon, fracSum float64) {
	for _, ring := range closeCoastlineChain(ctx, chain, bbox, probes) {
		if !isClosedRing(ring) {
			logs.From(ctx).Debug("water coastline: rejected ring",
				"reason", "ring not closed", "vertices", len(ring),
			)
			continue
		}
		fracSum += logAcceptedWaterPolygon(ctx, "water coastline: accepted ring", "chain", int64(chainIdx), ring, bboxArea)
		polys = append(polys, ringPolygon{outer: ring})
	}
	return polys, fracSum
}

// coastlineIslands returns the closed CCW coastline rings inside bbox: land
// with the sea around it (OSM puts the water on a coastline's right).
func coastlineIslands(chains [][][2]float64, bbox [4]float64) [][][2]float64 {
	var islands [][][2]float64
	for _, chain := range chains {
		for _, sub := range clipChainToBBox(chain, bbox) {
			if isClosedRing(sub) && !ringIsCW(sub) {
				islands = append(islands, sub)
			}
		}
	}
	return islands
}

// withIslands is ring as a water polygon whose holes are the islands inside
// it. Coastlines do not cross, so an island with a vertex inside the ring
// lies wholly inside it.
func withIslands(ring [][2]float64, islands [][][2]float64) ringPolygon {
	p := ringPolygon{outer: ring}
	for _, isl := range islands {
		if geo.PointInRing(isl[0], ring) {
			p.holes = append(p.holes, isl)
		}
	}
	return p
}

// logAcceptedWaterPolygon emits one Debug-level log line per accepted
// water polygon and returns the polygon's bbox-area fraction so the
// caller can accumulate a summary. Mirrors the WARN-shape of the
// per-source rejection logs so accept/reject traces diff cleanly.
func logAcceptedWaterPolygon(ctx context.Context, msg, idKey string, idVal int64, outer [][2]float64, bboxArea float64) float64 {
	area := math.Abs(ringSignedArea(outer))
	var frac float64
	if bboxArea > 0 {
		frac = area / bboxArea
	}
	logs.From(ctx).Debug(msg,
		idKey, idVal,
		"vertices", len(outer),
		"area_lonlat_sq", area,
		"bbox_frac", frac,
	)
	return frac
}

// Dense (road) land probes: their hit allowance and dedupe grid
// (RoadLandProbes). A candidate water polygon is land-side when it holds
// more than max(waterLandHitFloor, ceil(waterLandHitFrac * probes)) of
// them: a few road probes legitimately sit in water (an ArcGIS centerline
// over a bridge, which carries no bridge tag; a dam-crest road across a
// reservoir such as Livermore's; a mistagged pier), while a land-side
// candidate holds hundreds. Probes are deduplicated to one per
// roadProbeCellDeg cell, about 100 m, so a dense downtown grid does not
// outweigh the rest of the city.
//
// These are first guesses, not calibrated values: calibrate them against
// each city's boundary area versus Census land area, tuning the floor up only for a city whose real
// water is dropped "containing city land" with a handful of hits, and down
// only for one whose land-side candidate slipped under it.
const (
	waterLandHitFloor = 3
	waterLandHitFrac  = 0.001
	roadProbeCellDeg  = 0.001
)

// maxOuterBboxAreaFraction caps the planar lon/lat area of any single
// water outer ring at this fraction of the query bbox area. A larger
// outer almost always indicates a stitching error — e.g. inverted
// outer/inner roles producing a continent-sized polygon. This guard
// applies only to closed `natural=water` ways and relation outer rings
// (classifyWaterElement / polygonsFromRelation), where no other water/
// land discriminator has run.
//
// Nor is it applied with dense (road) land probes (landProbeIndex.capArea):
// there the probes are the discriminator, and a real lake or river is
// often far larger than a small city's bbox (Lake Champlain's relation
// covers 15 times Burlington's). A mis-tagged giant
// polygon holds the city's streets and is dropped "containing city land";
// one that holds none of them can remove only water, because the subtract
// clips it to the boundary first.
//
// It is intentionally NOT applied to coastline-closure rings: those are
// already validated by land probes + CW orientation in closeCoastlineChain
// (see closeAndAcceptCoastline). The cap would misfire there for cities
// whose admin boundary extends into open water — Foster City's bbox is
// ~85% San Francisco Bay, so its legitimate bay ring (85.6% of bbox) would
// be wrongly rejected by a tighter cap. A city's query
// bbox is NOT always land-scale; a boundary reaching into a bay or ocean
// produces a legitimate near-bbox-sized water ring. Tune alongside
// waterStripMinAreaRatio (pkg/cmd/ingest/ingest.go) since both gate the
// same failure class for the way/relation paths.
const maxOuterBboxAreaFraction = 0.8

// acceptWaterPolygon decides whether outer is a plausible water-polygon
// outer ring inside the query bbox. Returns (true, "") on accept,
// (false, reason) on reject so the caller can log with whatever
// context it has (OSM way id, relation id, source). Pure: no logging
// or I/O — Single Responsibility, testable in isolation.
//
// Orientation is intentionally NOT checked here. For `natural=water`
// ways and relation outer rings, OSM does not strictly enforce CW vs
// CCW — orientation is a convention. Callers normalize to CW for
// downstream consistency. The CW=water/CCW=island distinction is
// semantic only for *coastline*-derived rings and lives in
// closeCoastlineChain, which drops CCW closed
// rings outright rather than reversing them.
//
// Rejection rules compose: adding a new check appends another clause
// without disturbing the existing ones.
func acceptWaterPolygon(outer [][2]float64, bboxArea float64) (bool, string) {
	if !isClosedRing(outer) {
		return false, "ring not closed"
	}
	if bboxArea > 0 {
		area := math.Abs(ringSignedArea(outer))
		if frac := area / bboxArea; frac > maxOuterBboxAreaFraction {
			return false, fmt.Sprintf("outer covers %.1f%% of bbox (max %.0f%%)",
				100*frac, 100*maxOuterBboxAreaFraction)
		}
	}
	return true, ""
}

// bboxLonLatArea returns the planar lon/lat area of bbox. Used as the
// denominator for the per-polygon area fraction check — both numerator
// (ringSignedArea) and denominator are in the same lon/lat units, so
// the ratio is meaningful even though neither value is in m².
func bboxLonLatArea(bbox [4]float64) float64 {
	south, west, north, east := bbox[0], bbox[1], bbox[2], bbox[3]
	return (north - south) * (east - west)
}

// relationToPolygons walks one OSM relation's member ways, stitches
// outer/inner rings, assigns each inner to its containing outer, and
// returns the raw polygons. The optional acceptOuter filter rejects
// outers before inner-ring assignment, so an inner ring contained by a
// rejected outer falls through to the next surviving outer instead of
// being silently dropped. Water passes acceptWaterPolygon; admin-boundary
// fetches pass nil (accept any closed ring). Dropped unclosed member
// ways are logged with the relation id so operators can fix OSM data.
//
// The returned slice uses ringPolygon as a shared shape; the name is
// a historical artifact of where the type was first defined. The
// fields (outer + holes) are equally accurate for any OSM polygon.
func relationToPolygons(ctx context.Context, e overpassElement, stitch func([]stitchInput) ([][][2]float64, []int64), acceptOuter func([][2]float64) bool) []ringPolygon {
	var outerWays, innerWays []stitchInput
	for _, m := range e.Members {
		if m.Type != elementWay || len(m.Geometry) < 2 {
			continue
		}
		coords := make([][2]float64, len(m.Geometry))
		for i, g := range m.Geometry {
			coords[i] = [2]float64{g.Lon, g.Lat}
		}
		in := stitchInput{id: m.Ref, coords: coords}
		switch m.Role {
		case "outer", "":
			// Per the OSM multipolygon spec the role should always be
			// "outer" or "inner", but very old relations sometimes have
			// blank roles — treat those as outer (the spec's default).
			outerWays = append(outerWays, in)
		case "inner":
			innerWays = append(innerWays, in)
		}
	}

	outerRings, droppedOuter := stitch(outerWays)
	innerRings, droppedInner := stitch(innerWays)
	if len(droppedOuter) > 0 || len(droppedInner) > 0 {
		logs.From(ctx).Debug("relation: dropped unclosed member ways",
			"relation", e.ID,
			"dropped_outer", droppedOuter,
			"dropped_inner", droppedInner,
		)
	}

	// Filter outers BEFORE inner-ring assignment so an inner contained
	// by a rejected outer can still fall through to the next surviving
	// outer (deep harbors, multi-island archipelagos).
	polys := make([]ringPolygon, 0, len(outerRings))
	for _, o := range outerRings {
		if acceptOuter != nil && !acceptOuter(o) {
			continue
		}
		polys = append(polys, ringPolygon{outer: o})
	}
	for _, h := range innerRings {
		// Assign each inner ring to the first outer ring that contains
		// its first vertex. For the consumers' use (subtracting/clipping),
		// any containing outer gives the right union, so first-match is
		// sufficient.
		for i, p := range polys {
			if geo.PointInRing(h[0], p.outer) {
				polys[i].holes = append(polys[i].holes, h)
				break
			}
		}
	}
	return polys
}

func polygonsFromRelation(ctx context.Context, e overpassElement, bboxArea float64) []ringPolygon {
	// Water/coastline stitching uses the exact, tail-only stitcher: its
	// thresholds are calibrated against real coastlines and a tolerant
	// snap could merge a near-miss that should stay open.
	return relationToPolygons(ctx, e, stitchRings, func(outer [][2]float64) bool {
		ok, reason := acceptWaterPolygon(outer, bboxArea)
		if !ok {
			logs.From(ctx).Debug("water relation: rejected outer ring",
				"relation", e.ID, "reason", reason, "vertices", len(outer),
			)
		}
		return ok
	})
}

// stitchCoastlineChains chains coastline ways head-to-tail preserving
// orientation. OSM coastline ways have water on the right when walked
// start→end (the OSM convention), so reversal is forbidden — a reversed
// way would flip the water side and break the right-hand rule that
// downstream bbox closing depends on. Result chains may be closed
// (first == last) or open. Each input way is consumed at most once.
func stitchCoastlineChains(ways [][][2]float64) [][][2]float64 {
	// Map each unused way's start vertex to its index for O(1) extension.
	// A vertex with multiple starts is rare in OSM coastline data but
	// possible at junction tags; we keep all candidates and pick any
	// unused one.
	startsAt := make(map[[2]float64][]int)
	for i, w := range ways {
		if len(w) >= 2 {
			startsAt[w[0]] = append(startsAt[w[0]], i)
		}
	}
	endsAt := make(map[[2]float64][]int)
	for i, w := range ways {
		if len(w) >= 2 {
			endsAt[w[len(w)-1]] = append(endsAt[w[len(w)-1]], i)
		}
	}

	used := make([]bool, len(ways))
	pickUnused := func(idxs []int) (int, bool) {
		for _, i := range idxs {
			if !used[i] {
				return i, true
			}
		}
		return 0, false
	}

	var chains [][][2]float64
	for i := range ways {
		if used[i] || len(ways[i]) < 2 {
			continue
		}
		headIdx := findChainHead(i, ways, endsAt, used)
		chain := buildChainForward(headIdx, ways, startsAt, used, pickUnused)
		chains = append(chains, chain)
	}
	return chains
}

// findChainHead walks back from seed through predecessor ways (whose
// tails match the current head's start vertex) until none remain. The
// walkback uses a local seen-set so closed loops terminate at the seed
// rather than running forever, and does not mark `used` so the forward
// pass can still consume the predecessor ways.
func findChainHead(seed int, ways [][][2]float64, endsAt map[[2]float64][]int, used []bool) int {
	headIdx := seed
	seen := map[int]bool{seed: true}
	for {
		next := -1
		for _, idx := range endsAt[ways[headIdx][0]] {
			if !used[idx] && !seen[idx] {
				next = idx
				break
			}
		}
		if next < 0 {
			return headIdx
		}
		headIdx = next
		seen[next] = true
	}
}

// buildChainForward extends the chain starting at headIdx by repeatedly
// looking up the unused way whose start vertex matches the chain's
// current tail. Stops when no successor exists or the chain closes on
// itself.
func buildChainForward(
	headIdx int,
	ways [][][2]float64,
	startsAt map[[2]float64][]int,
	used []bool,
	pickUnused func([]int) (int, bool),
) [][2]float64 {
	chain := append([][2]float64{}, ways[headIdx]...)
	used[headIdx] = true
	for {
		tail := chain[len(chain)-1]
		next, ok := pickUnused(startsAt[tail])
		if !ok {
			return chain
		}
		chain = append(chain, ways[next][1:]...)
		used[next] = true
		if chain[0] == chain[len(chain)-1] {
			return chain
		}
	}
}

// closeCoastlineChain clips chain to bbox and closes any open sub-chain
// along the bbox boundary using the city's interior as a land probe.
// Returns one or more closed rings. Sub-chains whose endpoints do not
// land on the bbox boundary after clipping are dropped — they cannot
// enclose a water region without one. Already-closed sub-chains pass
// through only when their orientation places water inside the ring
// (see ringIsCW); CCW closed rings are dropped because they represent
// islands (land inside, water outside) rather than water polygons.
//
// landProbes are lon/lat points known to be inside the city's land
// (one per sub-polygon of the Nominatim boundary; see
// geo.InteriorPoints). Open sub-chains produce two candidate rings
// (CW and CCW bbox-edge closures) that together partition the bbox;
// the water-side ring is the one that contains NONE of the probes.
// This is a global correctness invariant: a water polygon used to
// subtract from a city boundary cannot contain any point of the
// city's land. A local right-hand-water probe would rely on the OSM
// coastline direction convention, and guesses wrong for ways digitized
// inconsistently with it, as some in NYC are.
//
// When a chain's closure produces two candidate rings that both
// contain land probes (NYC chain=30 cuts through multiple boroughs),
// the chain doesn't separate water from land at all and is dropped.
func closeCoastlineChain(ctx context.Context, chain [][2]float64, bbox [4]float64, probes *landProbeIndex) [][][2]float64 {
	var rings [][][2]float64
	for _, sub := range clipChainToBBox(chain, bbox) {
		if len(sub) < 2 {
			continue
		}
		if isClosedRing(sub) {
			if p, ok := closedCoastlineRing(ctx, sub, probes, nil); ok {
				rings = append(rings, p.outer)
			}
			continue
		}
		ring, ok := closeOpenSubChain(ctx, sub, bbox, probes)
		if !ok {
			continue
		}
		rings = append(rings, ring)
	}
	return rings
}

// closedCoastlineRing decides a coastline sub-chain that closes inside the
// bbox. A CW ring has water inside (a lagoon); it is water, with the
// islands inside it as holes, unless it holds city land. A CCW ring is an
// island: with dense probes it is land that coastlineIslands collected, and
// with sparse probes it is dropped.
func closedCoastlineRing(ctx context.Context, sub [][2]float64, probes *landProbeIndex, islands [][][2]float64) (ringPolygon, bool) {
	if !ringIsCW(sub) {
		if probes.dense {
			logs.From(ctx).Debug("water coastline: kept CCW closed ring as an island", "vertices", len(sub))
			return ringPolygon{}, false
		}
		logs.From(ctx).Debug("water coastline: dropped CCW closed ring (island, not water polygon)",
			"vertices", len(sub),
		)
		return ringPolygon{}, false
	}
	// A closed coastline ring should not enclose any of the city's land
	// probes — if it does, it's traced around land in the wrong direction
	// (data error) and would over-subtract.
	p := withIslands(sub, islands)
	if hits := probes.PolygonHits(p); probes.landHit(hits) {
		logs.From(ctx).Debug("water coastline: dropped CW closed ring containing city land",
			"vertices", len(sub),
			"land_hits", hits, "land_probes", probes.Len(),
		)
		return ringPolygon{}, false
	}
	return p, true
}

// closeOpenSubChain closes one open clipped sub-chain into a water-side
// ring by picking the candidate (CW or CCW bbox-edge closure) that
// contains NONE of the city's land probes. A candidate containing
// even one probe overlaps the city's land and is wrong.
//
// Returns (nil, false) when:
//   - the chain endpoints aren't on the bbox boundary
//   - neither candidate ring is well-formed
//   - both candidate rings contain at least one land probe (the chain
//     doesn't cleanly separate water from land — e.g. NYC chain=30 cuts
//     through multiple boroughs so both sides include land)
//
// When both candidates are land-free (landProbes far from this chain —
// common for chains in bbox corners well away from the city), the
// smaller-area ring is chosen. The smaller ring is geometrically more
// likely to represent the water immediately adjacent to the coastline;
// the larger candidate would over-claim. Logged at Debug so operators
// can see the tiebreak when it happens.
func closeOpenSubChain(ctx context.Context, sub [][2]float64, bbox [4]float64, probes *landProbeIndex) ([][2]float64, bool) {
	head := sub[0]
	tail := sub[len(sub)-1]
	if !onBBoxEdge(head, bbox) || !onBBoxEdge(tail, bbox) {
		return nil, false
	}
	ringCW, okCW := assembleClosedRing(sub, bboxWalkCW(tail, head, bbox))
	ringCCW, okCCW := assembleClosedRing(sub, bboxWalkCCW(tail, head, bbox))
	if !okCW && !okCCW {
		return nil, false
	}

	var cwHits, ccwHits int
	if okCW {
		cwHits = probes.RingHits(ringCW)
	}
	if okCCW {
		ccwHits = probes.RingHits(ringCCW)
	}

	switch {
	case okCW && cwHits == 0 && (!okCCW || ccwHits > 0):
		return ringCW, true
	case okCCW && ccwHits == 0 && (!okCW || cwHits > 0):
		return ringCCW, true
	case okCW && okCCW && cwHits == 0 && ccwHits == 0:
		// Both candidates are land-free — usually a chain in a bbox corner
		// far from the city. Pick the smaller ring; the larger would
		// over-claim water area beyond the immediate coastline.
		cwArea := math.Abs(ringSignedArea(ringCW))
		ccwArea := math.Abs(ringSignedArea(ringCCW))
		if cwArea <= ccwArea {
			logs.From(ctx).Debug("water coastline: both candidates land-free, picked smaller CW",
				"vertices", len(sub), "cw_area", cwArea, "ccw_area", ccwArea)
			return ringCW, true
		}
		logs.From(ctx).Debug("water coastline: both candidates land-free, picked smaller CCW",
			"vertices", len(sub), "cw_area", cwArea, "ccw_area", ccwArea)
		return ringCCW, true
	default:
		// Both candidates contain at least one land probe (chain weaves
		// through land — NYC chain=30 case). Drop rather than over-
		// subtract.
		logs.From(ctx).Debug("water coastline: dropped chain — both candidates overlap city land",
			"vertices", len(sub),
			"cw_valid", okCW, "ccw_valid", okCCW,
			"cw_land_hits", cwHits, "ccw_land_hits", ccwHits,
			"total_probes", probes.Len(),
		)
		return nil, false
	}
}

// assembleClosedRing joins sub with the corner sequence and a closing
// vertex, returning the result iff isClosedRing accepts it. Empty
// corners with same-edge endpoints produce a 3-vertex degenerate ring
// that fails the check and is rejected here.
func assembleClosedRing(sub, corners [][2]float64) ([][2]float64, bool) {
	ring := make([][2]float64, 0, len(sub)+len(corners)+1)
	ring = append(ring, sub...)
	ring = append(ring, corners...)
	ring = append(ring, sub[0])
	if !isClosedRing(ring) {
		return nil, false
	}
	return ring, true
}
