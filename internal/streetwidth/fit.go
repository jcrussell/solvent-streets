package streetwidth

import (
	"errors"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"

	"github.com/jcrussell/solvent-streets/internal/par"
)

// Fitting a reader's forest: gradient-boosted trees on binned features, for
// a yes-or-no target under log loss. Each feature's values are cut into at
// most fitBins bins at their quantiles, a tree is grown a leaf at a time by
// the split that lowers the loss most, and a tenth of the rows, held out of
// the fit, says when more trees have stopped helping.
//
// The same rows, weights and options give the same forest, byte for byte, on
// any machine: every sum is taken in a fixed order, and the work shared out
// between cores is shared by feature, each of which is summed on one.

// FitOptions are the settings of a fit.
type FitOptions struct {
	// MaxTrees is the most trees to fit.
	MaxTrees int
	// LearningRate scales each tree's addition to the score.
	LearningRate float64
	// MaxLeaves is the most leaves a tree has, and MinLeaf the fewest rows
	// a leaf holds.
	MaxLeaves, MinLeaf int
	// L2 is added to a leaf's sum of second derivatives, pulling its value
	// toward zero.
	L2 float64
	// Seed draws the rows held out to stop the fit.
	Seed uint64
	// Log, when not nil, is told how the fit is going.
	Log func(format string, args ...any)
}

// DefaultFit is the recipe the reader's forest is fitted by.
func DefaultFit() FitOptions {
	return FitOptions{MaxTrees: 300, LearningRate: 0.1, MaxLeaves: 63, MinLeaf: 40, L2: 1, Seed: 1}
}

const (
	// fitBins is the most bins a feature's values are cut into; a missing
	// value has the bin after them.
	fitBins    = 255
	missingBin = 255
	histWidth  = 256
	// fitHeldOut is the part of the rows held out to stop the fit, and
	// fitPatience how many trees may fail to lower their loss by fitTol
	// before it stops.
	fitHeldOut  = 0.1
	fitPatience = 10
	fitTol      = 1e-7
	// minHessian is the least sum of second derivatives a leaf may hold.
	minHessian = 1e-3
)

// FitPart is some of the rows of a fit, all of one weight.
type FitPart struct {
	// X holds the rows one after another, each of the fit's features; Y is
	// 1 where a row's target is yes.
	X []float32
	Y []uint8
	// Weight is what each row counts for.
	Weight float64
}

// Fit fits a forest on parts, whose rows hold the named features. The
// forest's confidence floor is left zero: it comes from readings the fit
// did not see.
func Fit(features []string, parts []FitPart, o FitOptions) (Forest, error) {
	d, err := newFitData(len(features), parts, o.Seed)
	if err != nil {
		return Forest{}, err
	}
	say := o.Log
	if say == nil {
		say = func(string, ...any) {}
	}
	say("fitting on %d rows, %d held out to stop; %d features", d.train, d.n-d.train, d.features)

	forest := Forest{Features: slices.Clone(features), Baseline: d.baseline()}
	raw := make([]float64, d.n)
	for i := range raw {
		raw[i] = forest.Baseline
	}
	g := &grower{d: d, o: o, grad: make([]float32, d.train), hess: make([]float32, d.train)}
	losses := []float64{d.heldOutLoss(raw)}
	for len(forest.Trees) < o.MaxTrees {
		d.gradients(raw, g.grad, g.hess)
		tree := g.grow(raw)
		forest.Trees = append(forest.Trees, tree.forestTree(d))
		for r := d.train; r < d.n; r++ {
			raw[r] += tree.value(d, r)
		}
		losses = append(losses, d.heldOutLoss(raw))
		if n := len(forest.Trees); n%25 == 0 {
			say("%d trees; held-out loss %.5f", n, losses[len(losses)-1])
		}
		if stalled(losses) {
			break
		}
	}
	say("fitted %d trees; held-out loss %.5f", len(forest.Trees), losses[len(losses)-1])
	return forest, nil
}

// stalled reports whether none of the last fitPatience losses is below the
// one before them by more than fitTol.
func stalled(losses []float64) bool {
	if len(losses) <= fitPatience {
		return false
	}
	reference := losses[len(losses)-fitPatience-1] - fitTol
	for _, l := range losses[len(losses)-fitPatience:] {
		if l < reference {
			return false
		}
	}
	return true
}

// fitData is the rows of a fit, binned: the first train of them are fitted
// on and the rest held out.
type fitData struct {
	features, n, train int
	// bins[f][r] is the bin of row r's value of feature f, and
	// thresholds[f][b] the largest value bin b holds.
	bins       [][]uint8
	thresholds [][]float64
	y          []uint8
	w          []float32
}

// rowRef is a row of a part.
type rowRef struct{ part, row int32 }

func newFitData(features int, parts []FitPart, seed uint64) (*fitData, error) {
	order, train, err := fitOrder(features, parts, seed)
	if err != nil {
		return nil, err
	}
	d := &fitData{features: features, train: train, n: len(order)}
	d.y, d.w = make([]uint8, d.n), make([]float32, d.n)
	for i, ref := range order {
		d.y[i], d.w[i] = parts[ref.part].Y[ref.row], float32(parts[ref.part].Weight)
	}
	d.bins, d.thresholds = make([][]uint8, features), make([][]float64, features)
	eachFeature(features, func(f int) {
		value := func(ref rowRef) float64 { return float64(parts[ref.part].X[int(ref.row)*features+f]) }
		values := make([]float32, 0, d.train)
		for _, ref := range order[:d.train] {
			if v := value(ref); !math.IsNaN(v) {
				values = append(values, float32(v))
			}
		}
		slices.Sort(values)
		t := binThresholds(values)
		bins := make([]uint8, d.n)
		for i, ref := range order {
			bins[i] = binOf(t, value(ref))
		}
		d.bins[f], d.thresholds[f] = bins, t
	})
	return d, nil
}

// binOf is the bin of v among the bins thresholds cut.
func binOf(thresholds []float64, v float64) uint8 {
	if math.IsNaN(v) {
		return missingBin
	}
	k, _ := slices.BinarySearch(thresholds, v)
	return uint8(k) //nolint:gosec // at most fitBins-1
}

// fitOrder returns the rows of parts in the order a fit holds them: the
// first train of them fitted on, the rest held out to stop it. A tenth of
// each kind is held out, drawn by seed, so both parts have the kinds in the
// proportion the whole has; within a part the rows are in the order they
// were given, so a node's rows are read in step with memory.
func fitOrder(features int, parts []FitPart, seed uint64) (order []rowRef, train int, err error) {
	var yes, no []rowRef
	for p, part := range parts {
		if len(part.X) != len(part.Y)*features {
			return nil, 0, errors.New("fit: a part's rows do not hold the fit's features")
		}
		for r, y := range part.Y {
			ref := rowRef{int32(p), int32(r)}
			if y != 0 {
				yes = append(yes, ref)
			} else {
				no = append(no, ref)
			}
		}
	}
	if len(yes) < 2*fitPatience || len(no) < 2*fitPatience {
		return nil, 0, errors.New("fit: too few rows of one kind to fit on")
	}
	rng := rand.New(rand.NewPCG(seed, 0)) //nolint:gosec // a reproducible draw, not a secret
	var held []rowRef
	for _, kind := range [][]rowRef{yes, no} {
		rng.Shuffle(len(kind), func(i, j int) { kind[i], kind[j] = kind[j], kind[i] })
		cut := int(math.Round(float64(len(kind)) * fitHeldOut))
		held = append(held, kind[:cut]...)
		order = append(order, kind[cut:]...)
	}
	before := func(a, b rowRef) int {
		if a.part != b.part {
			return int(a.part - b.part)
		}
		return int(a.row - b.row)
	}
	slices.SortFunc(order, before)
	slices.SortFunc(held, before)
	return append(order, held...), len(order), nil
}

// binThresholds cuts sorted values into at most fitBins bins and returns
// each bin's upper bound but the last's: between every two distinct values
// when they are few enough, and at even quantiles otherwise.
func binThresholds(sorted []float32) []float64 {
	var distinct []float32
	for _, v := range sorted {
		if len(distinct) == 0 || v != distinct[len(distinct)-1] {
			if distinct = append(distinct, v); len(distinct) > fitBins {
				break
			}
		}
	}
	var t []float64
	if len(distinct) <= fitBins {
		for i := 1; i < len(distinct); i++ {
			t = append(t, (float64(distinct[i-1])+float64(distinct[i]))/2)
		}
		return t
	}
	for i := 1; i < fitBins; i++ {
		at := float64(i) / fitBins * float64(len(sorted)-1)
		v := (float64(sorted[int(math.Floor(at))]) + float64(sorted[int(math.Ceil(at))])) / 2
		// The largest value has no bin above it to be told from.
		if (len(t) == 0 || v > t[len(t)-1]) && v < float64(sorted[len(sorted)-1]) {
			t = append(t, v)
		}
	}
	return t
}

// eachFeature calls do with every feature, on every core. What do does for
// one feature must not depend on another's.
func eachFeature(features int, do func(f int)) {
	workers := min(runtime.NumCPU(), features)
	var wg sync.WaitGroup
	for w := range workers {
		wg.Go(func() {
			for f := w; f < features; f += workers {
				do(f)
			}
		})
	}
	wg.Wait()
}

// baseline is the score that gives every row the fitted rows' weighted share
// of yes.
func (d *fitData) baseline() float64 {
	var yes, all float64
	for r := range d.train {
		all += float64(d.w[r])
		if d.y[r] != 0 {
			yes += float64(d.w[r])
		}
	}
	p := yes / all
	return math.Log(p / (1 - p))
}

// gradients fills grad and hess with the loss's first and second derivative
// in each fitted row's score.
func (d *fitData) gradients(raw []float64, grad, hess []float32) {
	const block = 1 << 14
	var wg sync.WaitGroup
	for from := 0; from < d.train; from += block {
		wg.Go(func() {
			for r := from; r < min(from+block, d.train); r++ {
				p := 1 / (1 + math.Exp(-raw[r]))
				w := float64(d.w[r])
				grad[r], hess[r] = float32((p-float64(d.y[r]))*w), float32(p*(1-p)*w)
			}
		})
	}
	wg.Wait()
}

// heldOutLoss is the weighted mean log loss of the held-out rows.
func (d *fitData) heldOutLoss(raw []float64) float64 {
	var loss, all float64
	for r := d.train; r < d.n; r++ {
		w := float64(d.w[r])
		// log(1 + e^raw), without overflow, less the score where the target is yes.
		l := math.Max(raw[r], 0) + math.Log1p(math.Exp(-math.Abs(raw[r])))
		if d.y[r] != 0 {
			l -= raw[r]
		}
		loss, all = loss+l*w, all+w
	}
	return loss / all
}

// histBin is the sums over a node's rows that have one bin of one feature.
type histBin struct {
	g, h float64
	n    int32
}

// A fitNode is a node of a tree being grown.
type fitNode struct {
	rows       []int32
	hist       []histBin
	g, h       float64
	leftChild  int
	rightChild int
	// The best split of the node's rows: none when gain is zero.
	split fitSplit
	leaf  bool
	value float64
}

// fitSplit sends a row left when its bin of feature is at most bin, or when
// its value is missing and missingLeft.
type fitSplit struct {
	gain        float64
	feature     int
	bin         int
	missingLeft bool
	// The left side's sums.
	g, h float64
	n    int
}

type fitTree struct{ nodes []*fitNode }

// grower grows the trees of one fit.
type grower struct {
	d          *fitData
	o          FitOptions
	grad, hess []float32
	// rows is the fitted rows in the order the tree being grown holds them,
	// each node a stretch of it; scratch, og and oh are working room.
	rows, scratch []int32
	og, oh        []float32
	free          [][]histBin
}

// grow fits one tree to the gradients and adds its leaves' values to the
// fitted rows' scores.
func (g *grower) grow(raw []float64) *fitTree {
	d := g.d
	if g.rows == nil {
		g.rows, g.scratch = make([]int32, d.train), make([]int32, d.train)
		g.og, g.oh = make([]float32, d.train), make([]float32, d.train)
	}
	for r := range g.rows {
		g.rows[r] = int32(r)
	}
	root := &fitNode{rows: g.rows, leaf: true}
	for r := range d.train {
		root.g, root.h = root.g+float64(g.grad[r]), root.h+float64(g.hess[r])
	}
	root.hist = g.histogram(root.rows)
	g.findSplit(root)
	tree := &fitTree{nodes: []*fitNode{root}}
	for leaves := 1; leaves < g.o.MaxLeaves; leaves++ {
		// The leaf whose split gains most; the earliest made of equals.
		var best *fitNode
		for _, n := range tree.nodes {
			if n.leaf && n.split.gain > 0 && (best == nil || n.split.gain > best.split.gain) {
				best = n
			}
		}
		if best == nil {
			break
		}
		left, right := g.splitNode(best)
		best.leftChild, best.rightChild = len(tree.nodes), len(tree.nodes)+1
		tree.nodes = append(tree.nodes, left, right)
	}
	for _, n := range tree.nodes {
		if !n.leaf {
			continue
		}
		n.value = -g.o.LearningRate * n.g / (n.h + g.o.L2)
		for _, r := range n.rows {
			raw[r] += n.value
		}
		g.free = append(g.free, n.hist)
		n.hist = nil
	}
	return tree
}

// splitNode makes n's two children by its best split.
func (g *grower) splitNode(n *fitNode) (left, right *fitNode) {
	s := n.split
	bins := g.d.bins[s.feature]
	// Left rows stay where they are, in order; right rows follow them.
	nl, nr := 0, 0
	for _, r := range n.rows {
		b := int(bins[r])
		if (b != missingBin && b <= s.bin) || (b == missingBin && s.missingLeft) {
			n.rows[nl] = r
			nl++
		} else {
			g.scratch[nr] = r
			nr++
		}
	}
	copy(n.rows[nl:], g.scratch[:nr])
	left = &fitNode{rows: n.rows[:nl], g: s.g, h: s.h, leaf: true}
	right = &fitNode{rows: n.rows[nl:], g: n.g - s.g, h: n.h - s.h, leaf: true}
	// The smaller child's sums are taken from its rows, and the larger's
	// are what is left of the parent's.
	small, large := left, right
	if nr < nl {
		small, large = right, left
	}
	small.hist = g.histogram(small.rows)
	large.hist = n.hist
	for i := range large.hist {
		large.hist[i].g -= small.hist[i].g
		large.hist[i].h -= small.hist[i].h
		large.hist[i].n -= small.hist[i].n
	}
	n.hist, n.leaf = nil, false
	g.findSplit(left)
	g.findSplit(right)
	return left, right
}

// histogram sums the gradients of rows by each feature's bins.
func (g *grower) histogram(rows []int32) []histBin {
	d := g.d
	var hist []histBin
	if n := len(g.free); n > 0 {
		hist, g.free = g.free[n-1], g.free[:n-1]
		clear(hist)
	} else {
		hist = make([]histBin, d.features*histWidth)
	}
	og, oh := g.og[:len(rows)], g.oh[:len(rows)]
	for i, r := range rows {
		og[i], oh[i] = g.grad[r], g.hess[r]
	}
	eachFeature(d.features, func(f int) {
		bins, h := d.bins[f], hist[f*histWidth:(f+1)*histWidth]
		for i, r := range rows {
			b := &h[bins[r]]
			b.g += float64(og[i])
			b.h += float64(oh[i])
			b.n++
		}
	})
	return hist
}

// findSplit sets n.split to the split of its rows that lowers the loss
// most, of those that leave both sides MinLeaf rows.
func (g *grower) findSplit(n *fitNode) {
	d := g.d
	n.split = fitSplit{}
	if len(n.rows) < 2*g.o.MinLeaf {
		return
	}
	best := make([]fitSplit, d.features)
	eachFeature(d.features, func(f int) {
		best[f] = g.featureSplit(n, f)
	})
	for _, s := range best {
		if s.gain > n.split.gain {
			n.split = s
		}
	}
}

func (g *grower) featureSplit(n *fitNode, f int) fitSplit {
	hist := n.hist[f*histWidth : (f+1)*histWidth]
	valued := len(g.d.thresholds[f]) + 1 // the bins values fall in
	missing := hist[missingBin]
	total := len(n.rows)
	parent := n.g * n.g / (n.h + g.o.L2)
	best := fitSplit{}
	try := func(bin int, missingLeft bool, gl, hl float64, nl int) {
		nr, gr, hr := total-nl, n.g-gl, n.h-hl
		if nl < g.o.MinLeaf || nr < g.o.MinLeaf || hl < minHessian || hr < minHessian {
			return
		}
		gain := gl*gl/(hl+g.o.L2) + gr*gr/(hr+g.o.L2) - parent
		if gain > best.gain {
			best = fitSplit{gain: gain, feature: f, bin: bin, missingLeft: missingLeft, g: gl, h: hl, n: nl}
		}
	}
	var gl, hl float64
	nl := 0
	for b := range valued {
		gl, hl, nl = gl+hist[b].g, hl+hist[b].h, nl+int(hist[b].n)
		// After the last bin with a value, only the missing are right.
		if b < valued-1 || missing.n > 0 {
			try(b, false, gl, hl, nl)
		}
		if b < valued-1 && missing.n > 0 {
			try(b, true, gl+missing.g, hl+missing.h, nl+int(missing.n))
		}
	}
	return best
}

// value is the tree's addition to the score of row r, by its bins.
func (t *fitTree) value(d *fitData, r int) float64 {
	n := t.nodes[0]
	for !n.leaf {
		b := int(d.bins[n.split.feature][r])
		if (b != missingBin && b <= n.split.bin) || (b == missingBin && n.split.missingLeft) {
			n = t.nodes[n.leftChild]
		} else {
			n = t.nodes[n.rightChild]
		}
	}
	return n.value
}

// forestTree is t as a forest holds it, its splits on values and not bins.
func (t *fitTree) forestTree(d *fitData) Tree {
	n := len(t.nodes)
	out := Tree{
		Feature: make([]int, n), Threshold: make([]float64, n), Left: make([]int, n), Right: make([]int, n),
		MissingLeft: make([]bool, n), Value: make([]float64, n),
	}
	for i, node := range t.nodes {
		if node.leaf {
			out.Feature[i], out.Value[i] = -1, node.value
			continue
		}
		s := node.split
		out.Feature[i], out.Left[i], out.Right[i], out.MissingLeft[i] = s.feature, node.leftChild, node.rightChild, s.missingLeft
		// Every value is left of a split after the last bin that has any:
		// the largest number says so where infinity cannot be written.
		out.Threshold[i] = math.MaxFloat64
		if s.bin < len(d.thresholds[s.feature]) {
			out.Threshold[i] = d.thresholds[s.feature][s.bin]
		}
	}
	return out
}
