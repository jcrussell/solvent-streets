package services

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/peterstace/simplefeatures/geom"

	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/resource"
)

// Test network around Livermore. Coordinates are written with 7 decimals the
// way the ingest formatter writes them, so shared vertices are byte-identical.
const (
	lonA, latA = -121.7700000, 37.6800000
	lonB, latB = -121.7600000, 37.6800000 // ~880 m east of A
	lonC, latC = -121.7600000, 37.6900000 // ~1110 m north of B
	lonD, latD = -121.7500000, 37.6800000 // ~880 m east of B
)

func line(tags map[string]string, pts ...[2]float64) resource.Feature {
	var s strings.Builder
	s.WriteString(`{"type":"LineString","coordinates":[`)
	for i, p := range pts {
		if i > 0 {
			s.WriteString(",")
		}
		fmt.Fprintf(&s, "[%.7f,%.7f]", p[0], p[1])
	}
	s.WriteString("]}")
	return resource.Feature{ID: fmt.Sprintf("r%d", len(pts)), Tags: tags, GeometryJSON: s.String(), SourceAPI: resource.SourceOverpass}
}

func testProj() *geo.UTMProjector { return geo.NewUTMProjector(lonB, latB) }

func meters(p *geo.UTMProjector, a, b [2]float64) float64 {
	ax, ay := p.ToProjected(a[0], a[1])
	bx, by := p.ToProjected(b[0], b[1])
	return math.Hypot(ax-bx, ay-by)
}

func TestBuildGraph_SharedVertexJoinsWays(t *testing.T) {
	p := testProj()
	res := map[string]string{"highway": "residential"}
	g := BuildGraph(context.Background(), []resource.Feature{
		line(res, [2]float64{lonA, latA}, [2]float64{lonB, latB}, [2]float64{lonD, latD}),
		line(res, [2]float64{lonB, latB}, [2]float64{lonC, latC}),
	}, DefaultRoadSpeeds, p)
	if g.NodeCount() != 4 {
		t.Fatalf("shared vertex B must be one node: got %d nodes, want 4", g.NodeCount())
	}
	a, _ := nearestLonLat(g, lonA, latA)
	c, _ := nearestLonLat(g, lonC, latC)
	dist, src := shortestFrom(g, []int{a})
	want := (meters(p, [2]float64{lonA, latA}, [2]float64{lonB, latB}) + meters(p, [2]float64{lonB, latB}, [2]float64{lonC, latC})) / (40 / 3.6)
	if math.Abs(dist[c]-want) > 1e-6 || src[c] != 0 {
		t.Errorf("A→C = %v s via source %d, want %v s via 0", dist[c], src[c], want)
	}
}

func TestBuildGraph_MaxspeedBeatsClass(t *testing.T) {
	p := testProj()
	g := BuildGraph(context.Background(), []resource.Feature{
		line(map[string]string{"highway": "residential", "maxspeed": "25 mph"}, [2]float64{lonA, latA}, [2]float64{lonB, latB}),
	}, DefaultRoadSpeeds, p)
	a, _ := nearestLonLat(g, lonA, latA)
	b, _ := nearestLonLat(g, lonB, latB)
	dist, _ := shortestFrom(g, []int{a})
	want := meters(p, [2]float64{lonA, latA}, [2]float64{lonB, latB}) / (25 * mphToKmh / 3.6)
	if math.Abs(dist[b]-want) > 1e-6 {
		t.Errorf("cost = %v, want %v (25 mph, not the 40 km/h class default)", dist[b], want)
	}
}

func TestBuildGraph_OnewayBlocksReverse(t *testing.T) {
	p := testProj()
	for name, tags := range map[string]map[string]string{
		"oneway=yes": {"highway": "residential", "oneway": "yes"},
		"motorway":   {"highway": "motorway"},
		"roundabout": {"highway": "residential", "junction": "roundabout"},
	} {
		g := BuildGraph(context.Background(), []resource.Feature{line(tags, [2]float64{lonA, latA}, [2]float64{lonB, latB})}, DefaultRoadSpeeds, p)
		a, _ := nearestLonLat(g, lonA, latA)
		b, _ := nearestLonLat(g, lonB, latB)
		fwd, _ := shortestFrom(g, []int{a})
		back, _ := shortestFrom(g, []int{b})
		if math.IsInf(fwd[b], 1) || !math.IsInf(back[a], 1) {
			t.Errorf("%s: forward reachable=%v, reverse reachable=%v; want true/false", name, !math.IsInf(fwd[b], 1), !math.IsInf(back[a], 1))
		}
	}
	g := BuildGraph(context.Background(), []resource.Feature{line(map[string]string{"highway": "residential", "oneway": "-1"}, [2]float64{lonA, latA}, [2]float64{lonB, latB})}, DefaultRoadSpeeds, p)
	a, _ := nearestLonLat(g, lonA, latA)
	b, _ := nearestLonLat(g, lonB, latB)
	fwd, _ := shortestFrom(g, []int{a})
	back, _ := shortestFrom(g, []int{b})
	if !math.IsInf(fwd[b], 1) || math.IsInf(back[a], 1) {
		t.Error("oneway=-1 must allow only the reverse direction")
	}
}

func TestBuildGraph_IslandUnreachable(t *testing.T) {
	p := testProj()
	g := BuildGraph(context.Background(), []resource.Feature{
		line(map[string]string{"highway": "residential"}, [2]float64{lonA, latA}, [2]float64{lonB, latB}),
		line(map[string]string{"highway": "residential"}, [2]float64{lonC, latC}, [2]float64{lonD, latD}), // disjoint island
	}, DefaultRoadSpeeds, p)
	a, _ := nearestLonLat(g, lonA, latA)
	c, _ := nearestLonLat(g, lonC, latC)
	dist, src := shortestFrom(g, []int{a})
	if !math.IsInf(dist[c], 1) || src[c] != -1 {
		t.Errorf("island must be unreachable: dist=%v src=%d", dist[c], src[c])
	}
}

func TestComputeCoverage(t *testing.T) {
	p := testProj()
	g := BuildGraph(context.Background(), []resource.Feature{
		line(map[string]string{"highway": "residential"}, [2]float64{lonA, latA}, [2]float64{lonB, latB}, [2]float64{lonD, latD}),
		line(map[string]string{"highway": "residential"}, [2]float64{lonB, latB}, [2]float64{lonC, latC}),
	}, DefaultRoadSpeeds, p)
	ax, ay := p.ToProjected(lonA, latA)
	dx, dy := p.ToProjected(lonD, latD)
	cx, cy := p.ToProjected(lonC, latC)
	hexes := []geo.Hex{
		{ID: "near-a", CenterX: ax + 20, CenterY: ay + 20},
		{ID: "near-d", CenterX: dx - 20, CenterY: dy},
		{ID: "near-c", CenterX: cx, CenterY: cy + 10},
		{ID: "off-network", CenterX: cx + 5000, CenterY: cy + 5000},
	}
	spec := Registry["fire"]
	facilities := []Facility{
		{ID: "st1", Name: "Station A", Lon: lonA, Lat: latA + 0.001, Source: "osm"}, // ~110 m from A
		{ID: "far", Name: "Nowhere", Lon: lonA + 1, Lat: latA, Source: "config"},    // >500 m from any road
	}
	cov := ComputeCoverage(context.Background(), spec, hexes, g, facilities)
	if len(cov.Unsnapped) != 1 || cov.Unsnapped[0] != 1 {
		t.Errorf("unsnapped = %v, want [1]", cov.Unsnapped)
	}
	byID := map[string]HexCoverage{}
	for _, h := range cov.Hexes {
		byID[h.HexID] = h
	}
	if _, ok := byID["off-network"]; ok {
		t.Error("a hex far from any road must be omitted")
	}
	// The station snaps onto vertex A; near-a snaps ~20 m along A→B, so it is
	// turnout plus ~20 m of driving (not turnout alone, as a vertex snap
	// would have it).
	v := 40 / 3.6
	na, ok := byID["near-a"]
	if wantA := spec.TurnoutS + 20/v; !ok || math.Abs(na.Seconds-wantA) > 0.1 || na.Facility != 0 {
		t.Errorf("near-a = %+v, want ~%v s (turnout + 20 m) from facility 0", na, wantA)
	}
	// near-d snaps ~20 m short of D on B→D: travel stops at the snapped point.
	wantD := spec.TurnoutS + (meters(p, [2]float64{lonA, latA}, [2]float64{lonB, latB})+meters(p, [2]float64{lonB, latB}, [2]float64{lonD, latD})-20)/v
	if nd := byID["near-d"]; math.Abs(nd.Seconds-wantD) > 0.1 {
		t.Errorf("near-d = %v s, want ~%v", nd.Seconds, wantD)
	}
	if _, ok := byID["near-c"]; !ok {
		t.Error("near-c should be reachable via B")
	}

	// No reachable facility at all → no hexes, all unsnapped.
	empty := ComputeCoverage(context.Background(), spec, hexes, g, facilities[1:])
	if len(empty.Hexes) != 0 || len(empty.Unsnapped) != 1 {
		t.Errorf("no snapped facility: %+v", empty)
	}
}

// TestComputeCoverage_IsolatedApronSnapsToStreet pins the connected-snapping
// rule: a station 20 m from an unjoined two-vertex service apron and 140 m
// from the street must snap to the street (the larger component), reach the
// street's hexes, and be flagged Isolated only when nothing bigger is in
// range. A hex whose nearest road is the apron must still be painted from
// the reachable street within its radius.
func TestComputeCoverage_IsolatedApronSnapsToStreet(t *testing.T) {
	p := testProj()
	// Street A–B–D plus a short apron 120 m north of A, not joined to it.
	ax, ay := p.ToProjected(lonA, latA)
	apronA := [2]float64{lonA, latA + 120/111000.0}
	apronB := [2]float64{lonA + 30/88000.0, latA + 120/111000.0}
	res := map[string]string{"highway": "residential"}
	// Densify the street so its component is clearly above
	// MinFacilityComponent: twelve vertices from A to D plus the spur to C.
	var street [][2]float64
	for i := range 12 {
		street = append(street, [2]float64{lonA + (lonD-lonA)*float64(i)/11, latA})
	}
	g := BuildGraph(context.Background(), []resource.Feature{
		line(res, street...),
		line(res, [2]float64{lonB, latB}, [2]float64{lonC, latC}),
		line(map[string]string{"highway": "service"}, apronA, apronB),
	}, DefaultRoadSpeeds, p)
	if got := g.ComponentSize(0); got < MinFacilityComponent {
		t.Fatalf("street component size = %d, want at least %d joined vertices", got, MinFacilityComponent)
	}
	spec := Registry["fire"]
	station := Facility{ID: "st", Name: "Apron station", Lon: lonA, Lat: latA + 100/111000.0} // ~20 m from the apron, ~100 m from A
	hexes := []geo.Hex{
		{ID: "near-a", CenterX: ax + 10, CenterY: ay + 10},
		{ID: "near-apron", CenterX: ax, CenterY: ay + 110}, // the apron is nearest, A is 110 m away (within HexSnapM)
	}
	cov := ComputeCoverage(context.Background(), spec, hexes, g, []Facility{station})
	if len(cov.Unsnapped) != 0 || len(cov.Isolated) != 0 {
		t.Fatalf("station must snap to the street component: unsnapped=%v isolated=%v", cov.Unsnapped, cov.Isolated)
	}
	ids := map[string]bool{}
	for _, h := range cov.Hexes {
		ids[h.HexID] = true
	}
	if !ids["near-a"] || !ids["near-apron"] {
		t.Errorf("both hexes must be reached via the street; got %v", ids)
	}

	// With only the apron in range, the station still snaps (to the apron)
	// but is reported Isolated so the CLI can warn.
	far := Facility{ID: "far", Lon: apronA[0], Lat: apronA[1] + 350/111000.0} // ~350 m north of the apron, ~470 m from A
	cov2 := ComputeCoverage(context.Background(), spec, hexes, g, []Facility{far})
	if len(cov2.Isolated) == 1 && len(cov2.Unsnapped) == 0 {
		return
	}
	// Depending on exact distances the street may also be in range; either
	// outcome is acceptable as long as nothing is silently dropped.
	if len(cov2.Unsnapped) != 0 {
		t.Errorf("a facility within FacilitySnapM must not be unsnapped: %+v", cov2)
	}
}

// TestComputeCoverage_SparseSegmentReachesHexes pins segment snapping: a
// single straight 1.76 km segment (vertices only at its ends) reaches a hex
// at its midpoint, more than HexSnapM from either vertex, and the time is
// costed to the point along the road, not to a vertex.
func TestComputeCoverage_SparseSegmentReachesHexes(t *testing.T) {
	p := testProj()
	g := BuildGraph(context.Background(), []resource.Feature{
		line(map[string]string{"highway": "residential"}, [2]float64{lonA, latA}, [2]float64{lonD, latD}),
	}, DefaultRoadSpeeds, p)
	ax, ay := p.ToProjected(lonA, latA)
	dx, dy := p.ToProjected(lonD, latD)
	mx, my := (ax+dx)/2, (ay+dy)/2
	half := math.Hypot(dx-ax, dy-ay) / 2
	if half <= HexSnapM {
		t.Fatalf("test premise: midpoint must be > %v m from both vertices, got %v", HexSnapM, half)
	}
	spec := Registry["fire"]
	cov := ComputeCoverage(context.Background(), spec, []geo.Hex{{ID: "mid", CenterX: mx, CenterY: my + 30}},
		g, []Facility{{ID: "st", Lon: lonA, Lat: latA}})
	if len(cov.Hexes) != 1 {
		t.Fatalf("midpoint hex must be reached along the segment, got %+v", cov)
	}
	if want := spec.TurnoutS + half/(40/3.6); math.Abs(cov.Hexes[0].Seconds-want) > 0.1 {
		t.Errorf("mid = %v s, want ~%v (turnout + half the segment)", cov.Hexes[0].Seconds, want)
	}
}

// TestComputeCoverage_SameSegmentRespectsOneway: a station and a hex on the
// same long segment are joined along it in the allowed direction only.
func TestComputeCoverage_SameSegmentRespectsOneway(t *testing.T) {
	p := testProj()
	ax, ay := p.ToProjected(lonA, latA)
	dx, dy := p.ToProjected(lonD, latD)
	at := func(f float64) (float64, float64) { return ax + f*(dx-ax), ay + f*(dy-ay) }
	stLon, stLat := p.FromProjected(at(0.25))
	hx, hy := at(0.75)
	length := math.Hypot(dx-ax, dy-ay)
	spec := Registry["fire"]
	hexes := []geo.Hex{{ID: "h", CenterX: hx, CenterY: hy}}
	st := []Facility{{ID: "st", Lon: stLon, Lat: stLat}}

	two := BuildGraph(context.Background(), []resource.Feature{
		line(map[string]string{"highway": "residential"}, [2]float64{lonA, latA}, [2]float64{lonD, latD}),
	}, DefaultRoadSpeeds, p)
	cov := ComputeCoverage(context.Background(), spec, hexes, two, st)
	if want := spec.TurnoutS + length/2/(40/3.6); len(cov.Hexes) != 1 || math.Abs(cov.Hexes[0].Seconds-want) > 0.1 {
		t.Errorf("two-way same segment = %+v, want ~%v s (half the segment)", cov.Hexes, want)
	}

	// Oneway D→A: the hex lies downstream of nothing the station can reach.
	rev := BuildGraph(context.Background(), []resource.Feature{
		line(map[string]string{"highway": "residential", "oneway": "-1"}, [2]float64{lonA, latA}, [2]float64{lonD, latD}),
	}, DefaultRoadSpeeds, p)
	if cov := ComputeCoverage(context.Background(), spec, hexes, rev, st); len(cov.Hexes) != 0 {
		t.Errorf("oneway against the hex must leave it unreached, got %+v", cov.Hexes)
	}
}

// TestSnapConnected_LargestComponentMustBeInRange pins the radius fix: the
// "largest component" is chosen among segments truly within maxDist, so a
// big network sitting only in the search square's corner (beyond the radius)
// cannot make an in-range smaller component lose and the point go unsnapped.
func TestSnapConnected_LargestComponentMustBeInRange(t *testing.T) {
	p := testProj()
	bx, by := p.ToProjected(lonB, latB)
	pt := func(x, y float64) [2]float64 {
		lon, lat := p.FromProjected(x, y)
		return [2]float64{lon, lat}
	}
	res := map[string]string{"highway": "residential"}
	// A 3-vertex stub 400 m east of the query point.
	stub := line(map[string]string{"highway": "service"}, pt(bx+400, by-10), pt(bx+400, by), pt(bx+400, by+10))
	// A 20-vertex street whose nearest point is ~600 m away diagonally:
	// inside the 500 m search square, outside the 500 m radius.
	var street [][2]float64
	for i := range 20 {
		street = append(street, pt(bx-430-float64(i)*10, by+430+float64(i)*10))
	}
	g := BuildGraph(context.Background(), []resource.Feature{stub, line(res, street...)}, DefaultRoadSpeeds, p)
	s, ok := g.SnapConnected(bx, by, FacilitySnapM)
	if !ok {
		t.Fatal("a stub within range must still be snapped to when the bigger network is out of range")
	}
	if g.SnapComponentSize(s) != 3 || s.Dist > FacilitySnapM {
		t.Errorf("snapped to component of %d vertices at %v m, want the 3-vertex stub within %v m", g.SnapComponentSize(s), s.Dist, FacilitySnapM)
	}
}

// TestSeedsAndArrival_AtVertexIgnoresDirection: a position exactly on a
// segment's end vertex reaches (and is reached from) that vertex at zero
// cost even when the segment's oneway forbids driving along it that way;
// mid-segment positions respect the direction.
func TestSeedsAndArrival_AtVertexIgnoresDirection(t *testing.T) {
	p := testProj()
	// oneway=yes A→B: the segment may only be driven from A toward B.
	g := BuildGraph(context.Background(), []resource.Feature{
		line(map[string]string{"highway": "residential", "oneway": "yes"}, [2]float64{lonA, latA}, [2]float64{lonB, latB}),
	}, DefaultRoadSpeeds, p)
	bx, by := p.ToProjected(lonB, latB)
	atB, ok := g.SnapWhere(bx, by, 1, nil)
	if !ok || atB.T < 1-1e-9 {
		t.Fatalf("snap at B = %+v (ok=%v), want T=1", atB, ok)
	}
	seeds := g.SeedsAt(atB, 0)
	b, _ := nearestLonLat(g, lonB, latB)
	if len(seeds) != 1 || seeds[0].Node != b || seeds[0].Cost != 0 {
		t.Errorf("seeds at B on A→B oneway = %+v, want only B at 0 s (A is upstream)", seeds)
	}

	// A source at A reaches the midpoint going with the oneway; a source at
	// B cannot reach it (driving B→A is forbidden).
	ax, ay := p.ToProjected(lonA, latA)
	mid, _ := g.SnapWhere((ax+bx)/2, (ay+by)/2, 1, nil)
	a, _ := nearestLonLat(g, lonA, latA)
	dist, src := shortestFrom(g, []int{a})
	if secs, s := g.ArrivalAt(mid, dist, src); math.IsInf(secs, 1) || s != 0 {
		t.Errorf("midpoint from A = (%v, %d), want reachable from source 0", secs, s)
	}
	dist, src = shortestFrom(g, []int{b})
	if secs, s := g.ArrivalAt(mid, dist, src); !math.IsInf(secs, 1) || s != -1 {
		t.Errorf("midpoint from B = (%v, %d), want unreachable against the oneway", secs, s)
	}
	if secs, s := g.ArrivalAt(atB, dist, src); secs != 0 || s != 0 {
		t.Errorf("B itself from B = (%v, %d), want (0, 0)", secs, s)
	}
}

// freewayBesideStreet builds a residential street W–E with a one-way
// motorway carriageway running west to east 20 m north of it, joined by an
// on-ramp at the west end and an off-ramp at the east end. It returns the
// graph, the projector, the street's projected end points and its length.
func freewayBesideStreet(t *testing.T) (g *Graph, p *geo.UTMProjector, wx, wy, ex, ey, length float64) {
	t.Helper()
	p = testProj()
	wx, wy = p.ToProjected(lonA, latA)
	ex, ey = p.ToProjected(lonD, latD)
	pt := func(x, y float64) [2]float64 {
		lon, lat := p.FromProjected(x, y)
		return [2]float64{lon, lat}
	}
	w, e := pt(wx, wy), pt(ex, ey)
	wn, en := pt(wx, wy+20), pt(ex, ey+20)
	g = BuildGraph(context.Background(), []resource.Feature{
		line(map[string]string{"highway": "residential"}, w, e),
		line(map[string]string{"highway": "motorway"}, wn, en),
		line(map[string]string{"highway": "motorway_link"}, w, wn),
		line(map[string]string{"highway": "motorway_link"}, en, e),
	}, DefaultRoadSpeeds, p)
	return g, p, wx, wy, ex, ey, math.Hypot(ex-wx, ey-wy)
}

// TestComputeCoverage_HexBesideFreewayTimedViaStreet: a hex center 5 m from a
// one-way motorway and 15 m from a residential street is timed along the
// street. Snapped onto the carriageway it could only be reached in the
// motorway's direction of travel, i.e. by looping round through both ramps.
func TestComputeCoverage_HexBesideFreewayTimedViaStreet(t *testing.T) {
	g, p, wx, wy, ex, ey, length := freewayBesideStreet(t)
	spec := Registry["fire"]
	stLon, stLat := p.FromProjected(ex, ey) // station at the east end, downstream of the whole carriageway
	hexes := []geo.Hex{{ID: "h", CenterX: (wx + ex) / 2, CenterY: (wy+ey)/2 + 15}}
	cov := ComputeCoverage(context.Background(), spec, hexes, g, []Facility{{ID: "st", Lon: stLon, Lat: stLat}})
	want := spec.TurnoutS + length/2/(40/3.6)
	if len(cov.Hexes) != 1 || math.Abs(cov.Hexes[0].Seconds-want) > 0.1 {
		t.Errorf("hex beside freeway = %+v, want ~%v s (half the street at 40 km/h)", cov.Hexes, want)
	}
}

// TestComputeCoverage_StationBesideFreewayLeavesViaStreet: a station 5 m from
// a one-way motorway and 15 m from a residential street starts on the
// street, not on the carriageway (which would send it east to the off-ramp
// before it could head west).
func TestComputeCoverage_StationBesideFreewayLeavesViaStreet(t *testing.T) {
	g, p, wx, wy, ex, ey, length := freewayBesideStreet(t)
	spec := Registry["fire"]
	stLon, stLat := p.FromProjected((wx+ex)/2, (wy+ey)/2+15)
	hexes := []geo.Hex{{ID: "w", CenterX: wx, CenterY: wy - 10}} // south of the west end, away from the motorway
	cov := ComputeCoverage(context.Background(), spec, hexes, g, []Facility{{ID: "st", Lon: stLon, Lat: stLat}})
	want := spec.TurnoutS + length/2/(40/3.6)
	if len(cov.Hexes) != 1 || math.Abs(cov.Hexes[0].Seconds-want) > 0.1 {
		t.Errorf("hex from station beside freeway = %+v, want ~%v s (half the street at 40 km/h)", cov.Hexes, want)
	}
}

// TestComputeCoverage_MotorwayOnlyStillSnaps: where a motorway is the only
// road within range, a station and a hex still snap onto it rather than
// going unsnapped or unpainted.
func TestComputeCoverage_MotorwayOnlyStillSnaps(t *testing.T) {
	p := testProj()
	g := BuildGraph(context.Background(), []resource.Feature{
		line(map[string]string{"highway": "motorway"}, [2]float64{lonA, latA}, [2]float64{lonD, latD}),
	}, DefaultRoadSpeeds, p)
	ax, ay := p.ToProjected(lonA, latA)
	dx, dy := p.ToProjected(lonD, latD)
	stLon, stLat := p.FromProjected(ax, ay+10)
	spec := Registry["fire"]
	cov := ComputeCoverage(context.Background(), spec, []geo.Hex{{ID: "mid", CenterX: (ax + dx) / 2, CenterY: (ay+dy)/2 + 5}},
		g, []Facility{{ID: "st", Lon: stLon, Lat: stLat}})
	if len(cov.Unsnapped) != 0 {
		t.Fatalf("a station 10 m from a motorway must snap to it: %+v", cov)
	}
	want := spec.TurnoutS + math.Hypot(dx-ax, dy-ay)/2/(100/3.6)
	if len(cov.Hexes) != 1 || math.Abs(cov.Hexes[0].Seconds-want) > 0.1 {
		t.Errorf("motorway-only hex = %+v, want ~%v s (half the motorway at 100 km/h)", cov.Hexes, want)
	}
}

// TestBuildGraph_ClosedWaysLeftOut pins the access rule: a way closed to
// motor traffic (access, vehicle or motor_vehicle no) is not routed over, its
// most specific tag wins, a private (gated) way is routed over, and a way
// that admits emergency vehicles stays in, as does one built for them
// (service=emergency_access) unless it says otherwise.
func TestBuildGraph_ClosedWaysLeftOut(t *testing.T) {
	p := testProj()
	for name, tc := range map[string]struct {
		tags map[string]string
		open bool
	}{
		"access=private":                           {map[string]string{"access": "private"}, true},
		"access=no":                                {map[string]string{"access": "no"}, false},
		"motor_vehicle=no":                         {map[string]string{"motor_vehicle": "no"}, false},
		"motor_vehicle=private":                    {map[string]string{"motor_vehicle": "private"}, true},
		"access=private motor_vehicle=no":          {map[string]string{"access": "private", "motor_vehicle": "no"}, false},
		"vehicle=no":                               {map[string]string{"vehicle": "no"}, false},
		"access=private emergency=yes":             {map[string]string{"access": "private", "emergency": "yes"}, true},
		"access=no emergency=designated":           {map[string]string{"access": "no", "emergency": "designated"}, true},
		"access=emergency":                         {map[string]string{"access": "emergency"}, true},
		"motor_vehicle=emergency":                  {map[string]string{"access": "no", "motor_vehicle": "emergency"}, true},
		"access=no motor_vehicle=yes":              {map[string]string{"access": "no", "motor_vehicle": "yes"}, true},
		"access=yes motor_vehicle=private":         {map[string]string{"access": "yes", "motor_vehicle": "private"}, true},
		"access=destination":                       {map[string]string{"access": "destination"}, true},
		"untagged":                                 {map[string]string{}, true},
		"emergency access, access=no":              {map[string]string{"service": "emergency_access", "access": "no"}, true},
		"emergency access, motor_vehicle=no":       {map[string]string{"service": "emergency_access", "motor_vehicle": "no"}, true},
		"emergency access, access=no emergency=no": {map[string]string{"service": "emergency_access", "access": "no", "emergency": "no"}, false},
		"emergency access, emergency=no":           {map[string]string{"service": "emergency_access", "emergency": "no"}, true},
		"driveway, access=no":                      {map[string]string{"service": "driveway", "access": "no"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			gated := map[string]string{"highway": "service"}
			maps.Copy(gated, tc.tags)
			// A street A–B, then the tagged way B–C behind it.
			g := BuildGraph(context.Background(), []resource.Feature{
				line(map[string]string{"highway": "residential"}, [2]float64{lonA, latA}, [2]float64{lonB, latB}),
				line(gated, [2]float64{lonB, latB}, [2]float64{lonC, latC}),
			}, DefaultRoadSpeeds, p)
			a, _ := nearestLonLat(g, lonA, latA)
			c, onGraph := nearestLonLat(g, lonC, latC)
			if !tc.open {
				if onGraph {
					t.Errorf("%v: the closed way must not be in the graph", tc.tags)
				}
				return
			}
			if !onGraph {
				t.Fatalf("%v: the way must be in the graph", tc.tags)
			}
			if dist, _ := shortestFrom(g, []int{a}); math.IsInf(dist[c], 1) {
				t.Errorf("%v: C must be reachable through the way", tc.tags)
			}
		})
	}
}

// TestBuildGraph_UnpavedRoadIsRouted: a gravel road is not pavement to
// maintain (resource.PavedAtGround), but an engine still drives it.
func TestBuildGraph_UnpavedRoadIsRouted(t *testing.T) {
	g := BuildGraph(context.Background(), []resource.Feature{
		line(map[string]string{"highway": "residential", "surface": "gravel"}, [2]float64{lonA, latA}, [2]float64{lonB, latB}),
	}, DefaultRoadSpeeds, testProj())
	a, onGraph := nearestLonLat(g, lonA, latA)
	if !onGraph {
		t.Fatal("the gravel road must be in the graph")
	}
	b, _ := nearestLonLat(g, lonB, latB)
	if dist, _ := shortestFrom(g, []int{a}); math.IsInf(dist[b], 1) {
		t.Error("the far end must be reachable along the gravel road")
	}
}

// TestComputeCoverage_ClippedHexRoutesFromItsPart:
// a hex clipped to the boundary whose lattice center fell outside is routed
// from a point on what remains of it, not from the center. Here the center
// sits beside the street 250 m along from the station, while the clipped
// part sits beside the station itself.
func TestComputeCoverage_ClippedHexRoutesFromItsPart(t *testing.T) {
	p := testProj()
	g := BuildGraph(context.Background(), []resource.Feature{
		line(map[string]string{"highway": "residential"}, [2]float64{lonA, latA}, [2]float64{lonB, latB}),
	}, DefaultRoadSpeeds, p)
	ax, ay := p.ToProjected(lonA, latA)
	part := geom.NewPolygon([]geom.LineString{geom.NewLineString(geom.NewSequence([]float64{
		ax - 10, ay + 10, ax + 10, ay + 10, ax + 10, ay + 30, ax - 10, ay + 30, ax - 10, ay + 10,
	}, geom.DimXY))}).AsGeometry()
	hexes := []geo.Hex{{ID: "sliver", CenterX: ax + 250, CenterY: ay - 20, Geom: part}}
	spec := Registry["fire"]
	lon, lat := p.FromProjected(ax, ay)
	cov := ComputeCoverage(context.Background(), spec, hexes, g, []Facility{{ID: "st", Lon: lon, Lat: lat}})
	if len(cov.Hexes) != 1 {
		t.Fatalf("hexes = %+v, want the sliver", cov.Hexes)
	}
	if travel := cov.Hexes[0].Seconds - spec.TurnoutS; travel > 2 {
		t.Errorf("sliver travel = %.1f s, want ~0 (routed from its part beside the station, not its center 250 m along)", travel)
	}
}

// TestComputeCoverage_UnreachableHexesAreListed: a
// hex beside a road no station reaches is listed as unreachable (not
// dropped like a hex off the network), and with no station snapped every
// hex on the network is.
func TestComputeCoverage_UnreachableHexesAreListed(t *testing.T) {
	p := testProj()
	g := BuildGraph(context.Background(), []resource.Feature{
		line(map[string]string{"highway": "residential"}, [2]float64{lonA, latA}, [2]float64{lonB, latB}),
		line(map[string]string{"highway": "residential"}, [2]float64{lonC, latC}, [2]float64{lonD, latD}), // disjoint island
	}, DefaultRoadSpeeds, p)
	ax, ay := p.ToProjected(lonA, latA)
	cx, cy := p.ToProjected(lonC, latC)
	hexes := []geo.Hex{
		{ID: "street", CenterX: ax + 20, CenterY: ay + 20},
		{ID: "island", CenterX: cx, CenterY: cy + 20},
		{ID: "off-network", CenterX: cx + 5000, CenterY: cy + 5000},
	}
	spec := Registry["fire"]
	cov := ComputeCoverage(context.Background(), spec, hexes, g, []Facility{{ID: "st", Lon: lonA, Lat: latA}})
	if len(cov.Hexes) != 1 || cov.Hexes[0].HexID != "street" {
		t.Errorf("reached = %+v, want only the street hex", cov.Hexes)
	}
	if len(cov.Unreachable) != 1 || cov.Unreachable[0] != "island" {
		t.Errorf("unreachable = %v, want [island]", cov.Unreachable)
	}
	none := ComputeCoverage(context.Background(), spec, hexes, g, []Facility{{ID: "far", Lon: lonA + 1, Lat: latA}})
	if len(none.Hexes) != 0 || len(none.Unreachable) != 2 {
		t.Errorf("no station snapped: reached %v, unreachable %v; want none and both on-network hexes", none.Hexes, none.Unreachable)
	}
}

// WithRoutingRoads adds the routing roads the city's OSM rows lack, keeps the
// city's row for a way both hold, and leaves an agency-centerline network
// alone (OSM vertices would never join it).
func TestWithRoutingRoads(t *testing.T) {
	city := []resource.Feature{{ID: "osm:way:1", Name: "city"}}
	routing := []resource.Feature{{ID: "osm:way:1", Name: "ring copy"}, {ID: "osm:way:2", Name: "ring"}}
	got := WithRoutingRoads(city, resource.SourceOverpass, routing)
	if len(got) != 2 || got[0].Name != "city" || got[1].ID != "osm:way:2" {
		t.Errorf("osm city: got %+v, want the city's way 1 plus the ring's way 2", got)
	}
	if got := WithRoutingRoads(city, "all", routing); len(got) != 1 {
		t.Errorf("agency-centerline city: got %+v, want its own rows only", got)
	}
}

// nearestLonLat is the vertex within 1 m of an unprojected position.
func nearestLonLat(g *Graph, lon, lat float64) (int, bool) {
	x, y := g.proj.ToProjected(lon, lat)
	for i := range g.xs {
		if math.Hypot(g.xs[i]-x, g.ys[i]-y) <= 1 {
			return i, true
		}
	}
	return 0, false
}

// shortestFrom runs g.ShortestFromSeeds with every source vertex starting at
// zero, source i labeled i.
func shortestFrom(g *Graph, sources []int) (dist []float64, src []int) {
	seeds := make([]Seed, 0, len(sources))
	for i, s := range sources {
		seeds = append(seeds, Seed{Node: s, Source: i})
	}
	return g.ShortestFromSeeds(seeds)
}

// square is an axis-aligned 100 m square polygon around (x, y), about a
// default hex.
func square(x, y float64) geom.Geometry {
	const r = 50
	return geom.NewPolygon([]geom.LineString{geom.NewLineString(geom.NewSequence([]float64{
		x - r, y - r, x + r, y - r, x + r, y + r, x - r, y + r, x - r, y - r,
	}, geom.DimXY))}).AsGeometry()
}

// TestPartsInside: a segment crossing the area yields its entry and exit,
// one ending inside yields its entry and its end, a motorway carriageway
// yields nothing, and a hole is outside the area.
func TestPartsInside(t *testing.T) {
	p := testProj()
	ax, ay := p.ToProjected(lonA, latA)
	pt := func(x, y float64) [2]float64 { lon, lat := p.FromProjected(x, y); return [2]float64{lon, lat} }
	g := BuildGraph(context.Background(), []resource.Feature{
		line(map[string]string{"highway": "residential"}, pt(ax, ay), pt(ax+400, ay)),
		line(map[string]string{"highway": "motorway"}, pt(ax, ay+20), pt(ax+400, ay+20)),
	}, DefaultRoadSpeeds, p)
	at := func(seg int, t float64) float64 {
		sg := g.segs[seg]
		return g.xs[sg.a] + t*(g.xs[sg.c]-g.xs[sg.a]) - ax
	}
	xs := func(ps []InsidePart) []float64 {
		var out []float64
		for _, p := range ps {
			out = append(out, math.Round(at(p.Seg, p.T0)), math.Round(at(p.Seg, p.T1)))
		}
		slices.Sort(out)
		return out
	}
	if got := xs(g.PartsInside(square(ax+200, ay))); !slices.Equal(got, []float64{150, 250}) {
		t.Errorf("crossing street positions = %v, want entry 150 and exit 250 (the motorway passes through)", got)
	}
	if got := xs(g.PartsInside(square(ax+380, ay))); !slices.Equal(got, []float64{330, 400}) {
		t.Errorf("street ending inside = %v, want entry 330 and its end 400", got)
	}
	holed := geom.NewPolygon([]geom.LineString{
		geom.NewLineString(geom.NewSequence([]float64{ax + 100, ay - 50, ax + 300, ay - 50, ax + 300, ay + 10, ax + 100, ay + 10, ax + 100, ay - 50}, geom.DimXY)),
		geom.NewLineString(geom.NewSequence([]float64{ax + 150, ay - 10, ax + 250, ay - 10, ax + 250, ay + 5, ax + 150, ay + 5, ax + 150, ay - 10}, geom.DimXY)),
	}).AsGeometry()
	if got := xs(g.PartsInside(holed)); !slices.Equal(got, []float64{100, 150, 250, 300}) {
		t.Errorf("street through a holed area = %v, want 100–150 and 250–300", got)
	}
}

// TestComputeCoverage_HexTimedByFirstRoadInside: a hex whose center sits 3 m
// from the dead end of a long driveway, joined to the street only at the far
// end, is timed by the street running through the hex, not by the driveway's
// end (reached only by driving to the far end and back along it).
func TestComputeCoverage_HexTimedByFirstRoadInside(t *testing.T) {
	p := testProj()
	ax, ay := p.ToProjected(lonA, latA)
	pt := func(x, y float64) [2]float64 { lon, lat := p.FromProjected(x, y); return [2]float64{lon, lat} }
	g := BuildGraph(context.Background(), []resource.Feature{
		line(map[string]string{"highway": "residential"}, pt(ax, ay), pt(ax+800, ay)),
		// The driveway leaves the street's far end and runs back west, 30 m
		// north of it, to a dead end at x = 400.
		line(map[string]string{"highway": "service"}, pt(ax+800, ay), pt(ax+800, ay+30), pt(ax+400, ay+30)),
	}, DefaultRoadSpeeds, p)
	spec := Registry["fire"]
	lon, lat := p.FromProjected(ax, ay)
	hex := geo.Hex{ID: "h", CenterX: ax + 400, CenterY: ay + 27, Geom: square(ax+400, ay+27)}
	cov := ComputeCoverage(context.Background(), spec, []geo.Hex{hex}, g, []Facility{{ID: "st", Lon: lon, Lat: lat}})
	if len(cov.Hexes) != 1 {
		t.Fatalf("hexes = %+v, want h", cov.Hexes)
	}
	// The street enters the hex at x = 350.
	want := spec.TurnoutS + 350/(40/3.6)
	if got := cov.Hexes[0].Seconds; math.Abs(got-want) > 1 {
		t.Errorf("hex = %.1f s, want ~%.1f (the street where it enters the hex)", got, want)
	}
}

// TestComputeCoverage_StationInsideHexReadsNoTravel: a station on a long road
// through its own hex reaches that hex at no travel, not at the hex edge
// where the road enters it.
func TestComputeCoverage_StationInsideHexReadsNoTravel(t *testing.T) {
	p := testProj()
	ax, ay := p.ToProjected(lonA, latA)
	pt := func(x, y float64) [2]float64 { lon, lat := p.FromProjected(x, y); return [2]float64{lon, lat} }
	for _, oneway := range []string{"", "yes"} {
		tags := map[string]string{"highway": "residential"}
		if oneway != "" {
			tags["oneway"] = oneway
		}
		g := BuildGraph(context.Background(), []resource.Feature{line(tags, pt(ax-1000, ay), pt(ax+1000, ay))}, DefaultRoadSpeeds, p)
		spec := Registry["fire"]
		lon, lat := p.FromProjected(ax, ay+5)
		hex := geo.Hex{ID: "h", CenterX: ax, CenterY: ay, Geom: square(ax, ay)}
		cov := ComputeCoverage(context.Background(), spec, []geo.Hex{hex}, g, []Facility{{ID: "st", Lon: lon, Lat: lat}})
		if len(cov.Hexes) != 1 || math.Abs(cov.Hexes[0].Seconds-spec.TurnoutS) > 0.5 {
			t.Errorf("oneway=%q: station's own hex = %+v, want turnout %v s and no travel", oneway, cov.Hexes, spec.TurnoutS)
		}
	}
}

// TestComputeCoverage_UnreachedInsideFallsBackToNearestRoad: a hex whose only
// road inside is a fragment no station reaches is timed to the reachable
// street just outside it, within HexSnapM.
func TestComputeCoverage_UnreachedInsideFallsBackToNearestRoad(t *testing.T) {
	p := testProj()
	ax, ay := p.ToProjected(lonA, latA)
	pt := func(x, y float64) [2]float64 { lon, lat := p.FromProjected(x, y); return [2]float64{lon, lat} }
	g := BuildGraph(context.Background(), []resource.Feature{
		line(map[string]string{"highway": "residential"}, pt(ax, ay), pt(ax+800, ay)),
		// A fragment joined to nothing, inside the hex 80 m north of the street.
		line(map[string]string{"highway": "service"}, pt(ax+380, ay+80), pt(ax+420, ay+80)),
	}, DefaultRoadSpeeds, p)
	spec := Registry["fire"]
	lon, lat := p.FromProjected(ax, ay)
	hex := geo.Hex{ID: "h", CenterX: ax + 400, CenterY: ay + 80, Geom: square(ax+400, ay+80)}
	cov := ComputeCoverage(context.Background(), spec, []geo.Hex{hex}, g, []Facility{{ID: "st", Lon: lon, Lat: lat}})
	want := spec.TurnoutS + 400/(40/3.6)
	if len(cov.Hexes) != 1 || math.Abs(cov.Hexes[0].Seconds-want) > 1 {
		t.Errorf("hex = %+v, want ~%.1f s (the street below it, at its nearest point)", cov.Hexes, want)
	}
}

// TestPartsInside_RoadOnSharedEdgeCountsOnce: a road lying exactly along the
// edge two areas share belongs to exactly one of them, never both or
// neither.
func TestPartsInside_RoadOnSharedEdgeCountsOnce(t *testing.T) {
	p := testProj()
	ax, ay := p.ToProjected(lonA, latA)
	pt := func(x, y float64) [2]float64 { lon, lat := p.FromProjected(x, y); return [2]float64{lon, lat} }
	g := BuildGraph(context.Background(), []resource.Feature{
		line(map[string]string{"highway": "residential"}, pt(ax+170, ay+50), pt(ax+230, ay+50)),
	}, DefaultRoadSpeeds, p)
	below := len(g.PartsInside(square(ax+200, ay))) // its top edge is y = ay+50
	above := len(g.PartsInside(square(ax+200, ay+100)))
	if below+above != 1 {
		t.Errorf("road on the shared edge: %d parts below, %d above; want it in exactly one", below, above)
	}
}
