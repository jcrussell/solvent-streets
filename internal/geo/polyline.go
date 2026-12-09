package geo

import "math"

// A Polyline is a line in projected meters with the distance along it to each
// of its vertices, for walking along it.
type Polyline struct {
	// XY are the vertices.
	XY [][2]float64
	// Cum is the distance along the line to each vertex: Cum[0] is 0 and
	// each next one adds its segment's math.Hypot length.
	Cum []float64
}

// NewPolyline measures the line through xy, which holds at least one point.
func NewPolyline(xy [][2]float64) Polyline {
	p := Polyline{XY: xy, Cum: make([]float64, len(xy))}
	for i := 1; i < len(xy); i++ {
		p.Cum[i] = p.Cum[i-1] + math.Hypot(xy[i][0]-xy[i-1][0], xy[i][1]-xy[i-1][1])
	}
	return p
}

// Length is the line's length.
func (p Polyline) Length() float64 { return p.Cum[len(p.Cum)-1] }

// At is the point d meters along the line, d clamped to the line. A d at a
// vertex is placed on the segment that ends there.
func (p Polyline) At(d float64) (x, y float64) {
	if len(p.XY) == 1 {
		return p.XY[0][0], p.XY[0][1]
	}
	d = min(max(d, 0), p.Length())
	i := 1
	for i < len(p.Cum)-1 && p.Cum[i] < d {
		i++
	}
	t := 0.0
	if seg := p.Cum[i] - p.Cum[i-1]; seg > 0 {
		t = (d - p.Cum[i-1]) / seg
	}
	a, b := p.XY[i-1], p.XY[i]
	return a[0] + t*(b[0]-a[0]), a[1] + t*(b[1]-a[1])
}
