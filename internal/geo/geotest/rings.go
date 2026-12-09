// Package geotest builds test geometry for the lon/lat ring code in geo and
// its callers: irregular rings and random points to check a fast path
// against a brute-force one.
package geotest

import (
	"math"
	"math/rand/v2"
)

// NoisyRing is a closed CW ring of n vertices around (cx, cy): a circle of
// radius r whose radius jumps at random by up to 30% from vertex to vertex,
// so it is non-convex and its edges straddle many latitude bands.
func NoisyRing(rng *rand.Rand, cx, cy, r float64, n int) [][2]float64 {
	return wobblyRing(cx, cy, r, n, func(float64) float64 { return 0.7 + 0.3*rng.Float64() })
}

// CoastRing is a closed CW ring of n vertices shaped like a coastline: a
// circle of radius r with smooth bays and headlands, whose edges are short.
func CoastRing(cx, cy, r float64, n int) [][2]float64 {
	return wobblyRing(cx, cy, r, n, func(a float64) float64 { return 1 + 0.15*math.Sin(9*a) + 0.05*math.Sin(41*a) })
}

// RandomPoints is n points drawn uniformly from the box.
func RandomPoints(rng *rand.Rand, n int, minX, minY, maxX, maxY float64) [][2]float64 {
	pts := make([][2]float64, n)
	for i := range pts {
		pts[i] = [2]float64{minX + rng.Float64()*(maxX-minX), minY + rng.Float64()*(maxY-minY)}
	}
	return pts
}

// wobblyRing is a closed CW ring of n vertices around (cx, cy): a circle of
// radius r scaled at each vertex by scale(angle).
func wobblyRing(cx, cy, r float64, n int, scale func(a float64) float64) [][2]float64 {
	ring := make([][2]float64, 0, n+1)
	for i := range n {
		a := -2 * math.Pi * float64(i) / float64(n) // negative: CW
		rr := r * scale(a)
		ring = append(ring, [2]float64{cx + rr*math.Cos(a), cy + rr*math.Sin(a)})
	}
	return append(ring, ring[0])
}
