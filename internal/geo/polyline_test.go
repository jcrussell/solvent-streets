package geo

import "testing"

// TestPolyline: a line's length is the sum of its segments, and a point along
// it is interpolated on its segment, at a vertex on the segment ending there,
// past either end at that end, and over a zero-length segment without
// dividing by zero.
func TestPolyline(t *testing.T) {
	p := NewPolyline([][2]float64{{0, 0}, {3, 4}, {3, 4}, {3, 14}})
	if got := p.Length(); got != 15 {
		t.Errorf("Length = %v, want 15", got)
	}
	for _, c := range []struct {
		d, x, y float64
	}{
		{-1, 0, 0},
		{0, 0, 0},
		{2.5, 1.5, 2},
		{5, 3, 4},
		{10, 3, 9},
		{15, 3, 14},
		{99, 3, 14},
	} {
		if x, y := p.At(c.d); x != c.x || y != c.y {
			t.Errorf("At(%v) = (%v, %v), want (%v, %v)", c.d, x, y, c.x, c.y)
		}
	}
	if x, y := NewPolyline([][2]float64{{7, 8}}).At(3); x != 7 || y != 8 {
		t.Errorf("a one-point line At(3) = (%v, %v), want its point", x, y)
	}
}
