package geo

import (
	"context"
	"math"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/jcrussell/solvent-streets/internal/par"

	"github.com/peterstace/simplefeatures/geom"
)

// localClipLeafHexes is how many straddling hexes a quadtree cell may hold
// before ClipHexes splits it. Small leaves keep each hex's
// boundary piece small; the split itself costs one overlay per child against
// its parent's (already cut down) piece.
const localClipLeafHexes = 8

// localClipMaxDepth caps the quadtree: hex centers are a lattice, so cells
// stop splitting long before this, but a cap keeps a degenerate input (every
// center on one point) from recursing without end.
const localClipMaxDepth = 24

// ClipHexes clips each hex to the boundary. Hexes wholly outside the boundary
// are dropped, hexes straddling it are clipped, and hexes wholly inside are
// kept unchanged, in input order. If counter is non-nil it is incremented
// once for each hex as it is decided. A hex that cannot be clipped fails the
// clip (hexFailures). ctx cancellation returns no hexes and no error; callers
// check ctx.
//
// A hex whose envelope touches no boundary edge cannot cross the boundary
// anywhere inside it, so its center decides it (Contains): inside keeps it
// whole, outside drops it. A concave notch puts boundary edges into the
// envelope of any hex near it, so such a hex is always clipped instead; a
// segment whose bbox touches the envelope but does not enter the hex only
// costs a clip that changes nothing.
//
// The rest straddle the boundary and are clipped against a local piece of
// it rather than the whole of it. Intersecting each with a whole boundary
// part (clipHexesWhole) converts and indexes all of that part's vertices on
// every call, so for a 211,000-vertex boundary (Jacksonville) that clip
// costs O(straddling hexes × boundary vertices), hundreds of CPU-seconds. Here
// the straddling hexes are grouped in a quadtree over their centers, and each
// cell's piece of the boundary is its parent's piece cut to the cell, grown
// by the largest hex's reach beyond its center. Every hex lies inside its
// cell's grown rectangle, so hex ∩ boundary = hex ∩ (boundary ∩ rectangle):
// the result is the same set of hexes with the same shapes, to floating-point
// rounding (an original boundary segment that crosses a rectangle edge is
// carried as the part of it inside, whose endpoint on the rectangle edge is
// rounded). A piece that fails to cut falls back to its parent's piece,
// which is slower but the same clip. Compute stores its per-hex results on
// this clip and export redraws them on it, so the two agree exactly.
//
// The quadtree's pieces are cut with a ray-cast parity count in mind, which
// equals geom.Intersects only for a valid boundary: with overlapping holes or
// parts it flips whole hexes. PrepareBoundary repairs an invalid boundary (16
// of the 505 release boundaries fail Validate as stored, and the repair fixes
// all of them); one it cannot repair takes clipHexesWhole: slower, but the
// same hexes.
func (b *Boundary) ClipHexes(ctx context.Context, hexes []Hex, counter *atomic.Int64) ([]Hex, error) {
	out, err := b.ClipHexesPartial(ctx, hexes, counter)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ClipHexesPartial is ClipHexes that returns the hexes that did clip beside
// the error for those that did not. It is for drawing results already stored,
// where a map short of a few edge hexes beats none; anything measured on the
// grid takes ClipHexes.
func (b *Boundary) ClipHexesPartial(ctx context.Context, hexes []Hex, counter *atomic.Int64) ([]Hex, error) {
	if !b.valid {
		return b.clipHexesWhole(ctx, hexes, counter)
	}

	// Classify every hex: no boundary edge in its envelope means it is wholly
	// inside (kept as is) or wholly outside (dropped), decided by its center;
	// the rest straddle the boundary.
	const (
		drop int8 = iota
		keep
		straddle
	)
	classes := ParallelMap(ctx, hexes, func(_ int, h Hex) []int8 {
		if len(b.idx.SearchIDs(h.Geom.Envelope())) > 0 {
			return []int8{straddle}
		}
		if counter != nil {
			counter.Add(1)
		}
		if b.Contains(h.Geom.Centroid()) {
			return []int8{keep}
		}
		return []int8{drop}
	}, nil)
	if len(classes) != len(hexes) {
		// Canceled part-way: ParallelMap leaves the rest unprocessed.
		return nil, nil
	}

	var straddling []int
	for i, c := range classes {
		if c == straddle {
			straddling = append(straddling, i)
		}
	}
	clipped, err := b.clipStraddling(ctx, hexes, straddling, counter)
	if canceled(ctx) {
		return nil, nil // canceled part-way: some straddling hexes are unclipped
	}

	out := make([]Hex, 0, len(hexes))
	for i := range hexes {
		switch classes[i] {
		case keep:
			out = append(out, hexes[i])
		case straddle:
			if clipped[i] != nil {
				out = append(out, *clipped[i])
			}
		}
	}
	return out, err
}

// clipStraddling clips the hexes at the indices in straddling through the
// quadtree. The result is index-aligned with hexes, nil where a hex is outside
// the boundary or was not asked for, and incomplete once ctx is canceled.
func (b *Boundary) clipStraddling(ctx context.Context, hexes []Hex, straddling []int, counter *atomic.Int64) ([]*Hex, error) {
	clipped := make([]*Hex, len(hexes))
	if len(straddling) == 0 {
		return clipped, nil
	}
	lc := newLocalClipper(hexes, straddling, counter)
	lc.clip(ctx, lc.root, b.Geom, straddling, 0, clipped)
	lc.wg.Wait()
	lc.catch.Repanic()
	if canceled(ctx) {
		return clipped, nil
	}
	return clipped, hexFailures(hexes, lc.errs)
}

// centerInside reports whether c lies inside the boundary whose ring
// segments are segs (indexed by idx), for a center no segment comes near: a
// ray cast to the right, through the segments the index finds on it. It is
// the answer geom.Intersects gives for such a point
// (every ring of a valid polygon counts by parity, holes included), without
// walking every boundary vertex per hex: for a 33,000-vertex boundary and
// 90,000 hexes that walk alone takes seconds.
func centerInside(c geom.Point, segs []geom.Geometry, idx *GeomIndex, maxX float64) bool {
	p, ok := c.XY()
	if !ok || p.X > maxX {
		return false
	}
	ray := geom.NewEnvelope(p, geom.XY{X: maxX, Y: p.Y})
	inside := false
	for _, id := range idx.SearchIDs(ray) {
		ls, ok := segs[id].AsLineString()
		if !ok {
			continue
		}
		seq := ls.Coordinates()
		a, b := seq.GetXY(0), seq.GetXY(1)
		if (a.Y > p.Y) == (b.Y > p.Y) {
			continue // the segment does not cross the ray's line
		}
		if x := a.X + (p.Y-a.Y)*(b.X-a.X)/(b.Y-a.Y); x > p.X {
			inside = !inside
		}
	}
	return inside
}

// localClipper carries one ClipHexes quadtree walk.
type localClipper struct {
	hexes []Hex
	// reach is how far any straddling hex extends beyond its center, on
	// either axis, plus a margin: a cell grown by it contains the whole
	// envelope of every hex whose center lies in the cell.
	reach float64
	root  geom.Envelope
	// sem bounds the goroutines the walk runs its subtrees on; a subtree
	// that finds no slot runs on the caller's goroutine.
	sem chan struct{}
	wg  sync.WaitGroup
	// catch carries a panic on a subtree's goroutine back to ClipHexes.
	catch par.Catcher
	// errs holds each hex's clip failure, index-aligned with hexes. A hex is
	// clipped by one goroutine, so its entry has one writer.
	errs []error
	// counter, when non-nil, counts the straddling hexes decided.
	counter *atomic.Int64
}

func newLocalClipper(hexes []Hex, straddling []int, counter *atomic.Int64) *localClipper {
	var reach float64
	xys := make([]geom.XY, 0, len(straddling))
	for _, i := range straddling {
		h := &hexes[i]
		c := geom.XY{X: h.CenterX, Y: h.CenterY}
		xys = append(xys, c)
		if lo, hi, ok := h.Geom.Envelope().MinMaxXYs(); ok {
			reach = math.Max(reach, math.Max(math.Max(c.X-lo.X, hi.X-c.X), math.Max(c.Y-lo.Y, hi.Y-c.Y)))
		}
	}
	// The margin keeps each rectangle's edges clear of the hexes it serves,
	// so the rounding where a cut meets the boundary is never on a hex.
	reach = reach*1.01 + 1
	return &localClipper{
		hexes:   hexes,
		errs:    make([]error, len(hexes)),
		reach:   reach,
		root:    geom.NewEnvelope(xys...),
		sem:     make(chan struct{}, runtime.NumCPU()),
		counter: counter,
	}
}

// grown is cell expanded by the clipper's reach on every side.
func (lc *localClipper) grown(cell geom.Envelope) geom.Envelope {
	lo, hi, _ := cell.MinMaxXYs()
	return geom.NewEnvelope(
		geom.XY{X: lo.X - lc.reach, Y: lo.Y - lc.reach},
		geom.XY{X: hi.X + lc.reach, Y: hi.Y + lc.reach},
	)
}

// clip clips members (indices of straddling hexes whose centers lie in cell)
// against piece, the boundary already cut to cell's grown rectangle or a
// superset of it, writing each kept hex into out at its index.
func (lc *localClipper) clip(ctx context.Context, cell geom.Envelope, piece geom.Geometry, members []int, depth int, out []*Hex) {
	if ctx.Err() != nil {
		return
	}
	if piece.IsEmpty() {
		lc.done(len(members))
		return // no boundary near any member: every one is outside
	}
	if len(members) <= localClipLeafHexes || depth >= localClipMaxDepth {
		lc.clipLeaf(piece, members, out)
		return
	}
	lo, hi, _ := cell.MinMaxXYs()
	mid := geom.XY{X: (lo.X + hi.X) / 2, Y: (lo.Y + hi.Y) / 2}
	var quads [4][]int
	for _, i := range members {
		h := &lc.hexes[i]
		q := 0
		if h.CenterX > mid.X {
			q |= 1
		}
		if h.CenterY > mid.Y {
			q |= 2
		}
		quads[q] = append(quads[q], i)
	}
	for q, sub := range quads {
		if len(sub) == 0 {
			continue
		}
		qlo, qhi := lo, mid
		if q&1 != 0 {
			qlo.X, qhi.X = mid.X, hi.X
		}
		if q&2 != 0 {
			qlo.Y, qhi.Y = mid.Y, hi.Y
		}
		subCell := geom.NewEnvelope(qlo, qhi)
		run := func() {
			lc.clip(ctx, subCell, lc.cut(piece, subCell), sub, depth+1, out)
		}
		select {
		case lc.sem <- struct{}{}:
			lc.wg.Go(func() {
				defer func() { <-lc.sem }()
				defer lc.catch.Recover()
				run()
			})
		default:
			run()
		}
	}
}

// cut is piece cut to cell's grown rectangle, or piece itself when the cut
// fails (the clip is then the same, only slower).
func (lc *localClipper) cut(piece geom.Geometry, cell geom.Envelope) geom.Geometry {
	inter, err := geom.Intersection(piece, lc.grown(cell).AsGeometry())
	if err != nil {
		return piece
	}
	poly, err := RetainPolygonal(inter)
	if err != nil {
		return piece
	}
	return poly
}

// clipLeaf clips each member against the parts of piece its envelope meets,
// as clipHexesWhole clips against the boundary parts it meets.
func (lc *localClipper) clipLeaf(piece geom.Geometry, members []int, out []*Hex) {
	defer lc.done(len(members))
	parts := piece.Dump()
	for _, i := range members {
		h := lc.hexes[i]
		env := h.Geom.Envelope()
		var candidates []geom.Geometry
		for _, p := range parts {
			if p.IsPolygon() && p.Envelope().Intersects(env) {
				candidates = append(candidates, p)
			}
		}
		if len(candidates) == 0 {
			continue
		}
		c, ok, err := clipHexToCandidates(h, candidates)
		if ok {
			out[i] = &c
		}
		lc.errs[i] = err
	}
}

// done counts n straddling hexes decided.
func (lc *localClipper) done(n int) {
	if lc.counter != nil {
		lc.counter.Add(int64(n))
	}
}
