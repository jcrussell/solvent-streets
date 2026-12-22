package cmdutil

import (
	"context"
	"sync"
)

// OnceCtx memoizes f's first result for a Factory closure that takes the
// caller's ctx (sync.OnceValues cannot pass one). It never keeps a ctx, and
// it does not cache an error from a call whose ctx was canceled, so a
// Ctrl-C during the first open is not remembered for the rest of the
// process. It asks the ctx, not the error: a driver's interrupt error need
// not wrap context.Canceled.
func OnceCtx[T any](f func(context.Context) (T, error)) func(context.Context) (T, error) {
	var (
		mu   sync.Mutex
		done bool
		v    T
		err  error
	)
	return func(ctx context.Context) (T, error) {
		mu.Lock()
		defer mu.Unlock()
		if done {
			return v, err
		}
		got, gerr := f(ctx)
		if gerr != nil && ctx.Err() != nil {
			return got, gerr
		}
		v, err, done = got, gerr, true
		return v, err
	}
}
