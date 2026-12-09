package streetwidth

import (
	"math"
	"slices"

	"github.com/peterstace/simplefeatures/geom"

	"github.com/jcrussell/solvent-streets/internal/geo"
)

// A city that publishes its streets' pavement as polygons (a planimetric
// roadbed or edge-of-pavement layer) gives a width at a crop's point that
// owes nothing to imagery or to a measurer: the run of pavement along the
// crop's ruler, the line across the street through the sample point. Truth
// measures it on the same ruler a reading is in, so the two compare curb by
// curb.

// TruthReach is how far either side of the line the ruler is followed, in
// meters: past the crop's own 24 m, so a street wider than a crop is
// measured whole and not cut at the crop's edge.
const TruthReach = 40.0

// truthJoin is the largest gap between two pieces of pavement on the ruler
// that is taken for one surface: adjacent polygons of one layer meet at a
// shared edge, but not always to the millimeter.
const truthJoin = 0.3

// truthOnLine is how far from the mapped line pavement may begin and still be
// the street's own: the reader's own center strip, a meter either side.
const truthOnLine = 1.0

// Truth flags.
const (
	// TruthNoPavement: no polygon crosses the ruler within truthOnLine of
	// the line, so the line is not on the layer's pavement (mapped off the
	// street, a gap in the layer, or a street the layer leaves out).
	TruthNoPavement = "off"
	// TruthReachesEnd: the pavement runs to the end of the ruler on a side,
	// so that side's curb is beyond TruthReach (or the street meets a plaza
	// or a lot the layer draws as roadbed).
	TruthReachesEnd = "reach"
	// TruthSplit: another mapped carriageway running beside the line (the
	// other direction of a street drawn as two lines) crosses the ruler on
	// the pavement, with no median between them in the layer, so the
	// surface is cut halfway between the two lines: each line's share, as
	// pvmt buffers each line and as a measurer's rule (c) splits it. A
	// painted divider off the midpoint is not seen.
	TruthSplit = "split"
)

// twinMaxDegrees is how far from the street's own direction another line
// may run and still be its twin rather than a side street, as the profile's
// crossings test takes it.
const twinMaxDegrees = 30.0

// Truth is the pavement at a sample's point by a polygon layer, as a
// Measurement is: the curbs in ruler meters, the line at CropMeters/2. Flag
// is empty, one of the Truth flags, or "reach;split"; with TruthNoPavement
// the curbs are zero.
type Truth struct {
	LeftM, RightM float64
	Flag          string
}

// WidthM is the distance between the curbs.
func (t Truth) WidthM() float64 { return t.RightM - t.LeftM }

// TruthRuler returns the ends of s's ruler, out to TruthReach either side of
// the line, in WGS84 (lon, lat): left end first. A layer has to be fetched
// over the envelope of these to measure s.
func TruthRuler(s Sample) (left, right geom.XY) {
	proj, cx, cy, rx, ry := truthFrame(s)
	lx, ly := proj.FromProjected(cx-TruthReach*rx, cy-TruthReach*ry)
	gx, gy := proj.FromProjected(cx+TruthReach*rx, cy+TruthReach*ry)
	return geom.XY{X: lx, Y: ly}, geom.XY{X: gx, Y: gy}
}

// truthFrame is the frame newFrame and the ruler share: the sample point projected, and r, the unit
// vector to the street's right, along which ruler meters grow.
func truthFrame(s Sample) (proj *geo.UTMProjector, cx, cy, rx, ry float64) {
	proj = geo.NewUTMProjector(s.Lon, s.Lat)
	cx, cy = proj.ToProjected(s.Lon, s.Lat)
	sin, cos := math.Sincos(s.Bearing * math.Pi / 180)
	return proj, cx, cy, cos, -sin
}

// TruthAt measures s's ruler against polygons, a pavement layer's features
// near s in WGS84. Each polygon's crossings of the ruler are pieces of
// pavement; pieces less than truthJoin apart are one; the street is the
// piece over the line. A polygon that cannot be intersected (invalid beyond
// what a zero buffer repairs) is left out.
func TruthAt(s Sample, polygons []geom.Geometry) Truth {
	proj, cx, cy, rx, ry := truthFrame(s)
	ruler := geom.NewLineString(geom.NewSequence([]float64{
		cx - TruthReach*rx, cy - TruthReach*ry,
		cx + TruthReach*rx, cy + TruthReach*ry,
	}, geom.DimXY)).AsGeometry()
	toProjected := func(p geom.XY) geom.XY {
		x, y := proj.ToProjected(p.X, p.Y)
		return geom.XY{X: x, Y: y}
	}
	// u is a point's ruler position relative to the line, in meters.
	u := func(p geom.XY) float64 { return (p.X-cx)*rx + (p.Y-cy)*ry }

	var pieces [][2]float64
	for _, g := range polygons {
		g = g.TransformXY(toProjected)
		if !g.Envelope().Intersects(ruler.Envelope()) {
			continue
		}
		cut, err := geom.Intersection(ruler, g)
		if err != nil {
			fixed, ferr := geom.Buffer(g, 0)
			if ferr != nil {
				continue
			}
			if cut, err = geom.Intersection(ruler, fixed); err != nil {
				continue
			}
		}
		pieces = append(pieces, rulerPieces(cut, u)...)
	}
	return splitAtTwins(truthFromPieces(pieces), twinCrossings(s, proj, cx, cy, rx, ry))
}

// twinCrossings returns where s's other carriageways that run within
// twinMaxDegrees of the street cross its ruler, in meters from the line.
func twinCrossings(s Sample, proj *geo.UTMProjector, cx, cy, rx, ry float64) []float64 {
	// d is along the street: r turned a quarter left.
	dx, dy := -ry, rx
	var out []float64
	for _, line := range s.Others {
		for i := 1; i < len(line); i++ {
			ax, ay := proj.ToProjected(line[i-1][0], line[i-1][1])
			bx, by := proj.ToProjected(line[i][0], line[i][1])
			au, av := (ax-cx)*rx+(ay-cy)*ry, (ax-cx)*dx+(ay-cy)*dy
			bu, bv := (bx-cx)*rx+(by-cy)*ry, (bx-cx)*dx+(by-cy)*dy
			if av*bv > 0 || av == bv {
				continue
			}
			if math.Atan2(math.Abs(bu-au), math.Abs(bv-av))*180/math.Pi > twinMaxDegrees {
				continue
			}
			u := au + (0-av)/(bv-av)*(bu-au)
			if math.Abs(u) <= TruthReach {
				out = append(out, u)
			}
		}
	}
	return out
}

// splitAtTwins cuts t halfway to the nearest twin crossing on each side
// that lies on its pavement, more than truthOnLine from the line. Whether a
// twin is on the pavement is judged against the uncut surface, so the
// result does not turn on the order of the twins.
func splitAtTwins(t Truth, twins []float64) Truth {
	if t.Flag == TruthNoPavement {
		return t
	}
	out := t
	split := false
	for _, u := range twins {
		at := CropMeters/2 + u
		switch {
		case u > truthOnLine && at < t.RightM:
			out.RightM = min(out.RightM, CropMeters/2+u/2)
			split = true
		case u < -truthOnLine && at > t.LeftM:
			out.LeftM = max(out.LeftM, CropMeters/2+u/2)
			split = true
		}
	}
	if split {
		if out.Flag == "" {
			out.Flag = TruthSplit
		} else {
			out.Flag += ";" + TruthSplit
		}
	}
	return out
}

// rulerPieces returns the line pieces of g, an intersection with the ruler,
// as ruler intervals [from, to]; points (a polygon touching the ruler) are
// not pavement across it.
func rulerPieces(g geom.Geometry, u func(geom.XY) float64) [][2]float64 {
	var out [][2]float64
	add := func(ls geom.LineString) {
		seq := ls.Coordinates()
		if seq.Length() < 2 {
			return
		}
		a, b := u(seq.GetXY(0)), u(seq.GetXY(seq.Length()-1))
		out = append(out, [2]float64{min(a, b), max(a, b)})
	}
	switch g.Type() {
	case geom.TypeLineString:
		add(g.MustAsLineString())
	case geom.TypeMultiLineString:
		ml := g.MustAsMultiLineString()
		for i := range ml.NumLineStrings() {
			add(ml.LineStringN(i))
		}
	case geom.TypeGeometryCollection:
		gc := g.MustAsGeometryCollection()
		for i := range gc.NumGeometries() {
			out = append(out, rulerPieces(gc.GeometryN(i), u)...)
		}
	case geom.TypePoint, geom.TypeMultiPoint, geom.TypePolygon, geom.TypeMultiPolygon:
		// a polygon touching the ruler at a point, or nothing: no width
	}
	return out
}

// truthFromPieces joins ruler intervals into surfaces and returns the one
// over the line.
func truthFromPieces(pieces [][2]float64) Truth {
	slices.SortFunc(pieces, func(a, b [2]float64) int {
		switch {
		case a[0] < b[0]:
			return -1
		case a[0] > b[0]:
			return 1
		}
		return 0
	})
	var surfaces [][2]float64
	for _, p := range pieces {
		if p[1]-p[0] <= 0 {
			continue
		}
		if n := len(surfaces); n > 0 && p[0] <= surfaces[n-1][1]+truthJoin {
			surfaces[n-1][1] = max(surfaces[n-1][1], p[1])
			continue
		}
		surfaces = append(surfaces, p)
	}
	for _, s := range surfaces {
		if s[0] > truthOnLine || s[1] < -truthOnLine {
			continue
		}
		t := Truth{LeftM: CropMeters/2 + s[0], RightM: CropMeters/2 + s[1]}
		if s[0] <= -TruthReach+1e-6 || s[1] >= TruthReach-1e-6 {
			t.Flag = TruthReachesEnd
		}
		return t
	}
	return Truth{Flag: TruthNoPavement}
}
