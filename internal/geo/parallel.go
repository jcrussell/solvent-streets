package geo

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"

	"github.com/jcrussell/solvent-streets/internal/par"
)

// mapHexes is ParallelMap over hexes for an fn that can fail. Every hex is
// tried, and any failure fails the whole map: a hex left out would be area
// missing from the city's totals with nothing to say so. The error counts the
// failed hexes and carries the first, in input order (HexError). A canceled
// map returns its partial result and no error, as ParallelMap does.
func mapHexes[R any](ctx context.Context, hexes []Hex, fn func(Hex) ([]R, error), counter *atomic.Int64) ([]R, error) {
	out, err := mapHexesPartial(ctx, hexes, fn, counter)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// mapHexesPartial is mapHexes that returns the hexes that did not fail beside
// the error for those that did.
func mapHexesPartial[R any](ctx context.Context, hexes []Hex, fn func(Hex) ([]R, error), counter *atomic.Int64) ([]R, error) {
	errs := make([]error, len(hexes))
	out := ParallelMap(ctx, hexes, func(i int, h Hex) []R {
		r, err := fn(h)
		errs[i] = err
		return r
	}, counter)
	if canceled(ctx) {
		return out, nil
	}
	return out, hexFailures(hexes, errs)
}

// canceled reports whether ctx is done. A pass that is cut short returns what
// it has without an error, and its caller asks ctx why.
func canceled(ctx context.Context) bool { return ctx.Err() != nil }

// HexError reports the hexes a per-hex pass could not measure.
type HexError struct {
	Failed, Total int
	// Hex is the first hex that failed, in input order, and Err why.
	Hex string
	Err error
	// Geom is the index, in the pass's input, of a geometry the failure
	// involves: the one that could not be clipped, or one of those that could
	// not be unioned. -1 when the pass has no input but the boundary.
	Geom int
	// Name is what the caller calls that geometry (NameGeom).
	Name string
}

func (e *HexError) Error() string {
	name := ""
	if e.Name != "" {
		name = " at " + e.Name
	}
	return fmt.Sprintf("geometry failed in %d of %d hexes; the first, %s%s: %v", e.Failed, e.Total, e.Hex, name, e.Err)
}

func (e *HexError) Unwrap() error { return e.Err }

// NameGeom names the geometry a pass failed on: when err is a pass's HexError
// that points at one of its input geometries, name gives what to call it.
// Returns err.
func NameGeom(err error, name func(i int) string) error {
	if he, ok := errors.AsType[*HexError](err); ok && he.Geom >= 0 {
		he.Name = name(he.Geom)
	}
	return err
}

// geomError is a failure at one geometry of a pass's input.
type geomError struct {
	geom int
	err  error
}

func (e *geomError) Error() string { return e.err.Error() }
func (e *geomError) Unwrap() error { return e.err }

// hexFailures is one HexError for the hexes whose entry in errs is set, nil
// when none is. errs is index-aligned with hexes.
func hexFailures(hexes []Hex, errs []error) error {
	var out *HexError
	for i, err := range errs {
		if err == nil {
			continue
		}
		if out == nil {
			out = &HexError{Total: len(hexes), Hex: hexes[i].ID, Err: err, Geom: -1}
			if ge, ok := errors.AsType[*geomError](err); ok {
				out.Geom = ge.geom
			}
		}
		out.Failed++
	}
	if out == nil {
		return nil // not a nil *HexError in a non-nil error
	}
	return out
}

// ParallelMap applies fn to each element of input in parallel, one worker a
// CPU. Each fn call returns zero or more results; output preserves input
// order. If counter is non-nil it is incremented after each input item is
// processed, enabling external progress tracking.
//
// Cancellation: when ctx is canceled, in-flight workers complete the item
// they have already started but no further items dispatch. The function then
// returns the partial result. fn itself is not passed ctx and is not
// expected to fail; the cancellation seam exists so a long compute run can
// abort cleanly on SIGINT instead of running to completion.
//
// A panic in fn is raised again on the caller's goroutine (see par.For), so
// a recovery.Guard around the call turns it into an error.
func ParallelMap[T any, R any](ctx context.Context, input []T, fn func(int, T) []R, counter *atomic.Int64) []R {
	n := len(input)
	if n == 0 {
		return nil
	}

	results := make([][]R, n)
	par.For(ctx, n, 0, func(i int) {
		results[i] = fn(i, input[i])
		if counter != nil {
			counter.Add(1)
		}
	})

	total := 0
	for _, r := range results {
		total += len(r)
	}
	out := make([]R, 0, total)
	for _, r := range results {
		out = append(out, r...)
	}
	return out
}
