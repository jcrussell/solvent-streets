package geo

import (
	"context"
	"sync/atomic"

	"github.com/jcrussell/solvent-streets/internal/par"
)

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
