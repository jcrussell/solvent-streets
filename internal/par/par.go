// Package par runs work on several goroutines without letting a panic in
// one of them take the process down.
//
// A panic on a goroutine other than the caller's cannot be recovered by the
// caller, so a recovery.Guard around a parallel loop would never fire. The
// helpers here recover a worker's panic, let the other workers finish, and
// raise it again on the calling goroutine, where a deferred recover sees it.
package par

import (
	"context"
	"fmt"
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"
)

// Panic is the value a worker panicked with, re-raised on the goroutine
// that waited for it. Stack is the worker's stack at the panic, which the
// re-raising goroutine's own stack does not show.
type Panic struct {
	Value any
	Stack []byte
}

// Error makes a re-raised panic read as its value: recovery.Guard formats
// the recovered value with %v.
func (p *Panic) Error() string { return fmt.Sprint(p.Value) }

// PanicStack is the worker's stack, for recovery.Guard to print in place of
// its own.
func (p *Panic) PanicStack() []byte { return p.Stack }

// Catcher holds the first panic recovered on any of a group's goroutines.
// The zero value is ready to use: each goroutine defers Recover, and the
// goroutine that waits for them calls Repanic after the wait.
type Catcher struct {
	p atomic.Pointer[Panic]
}

// Recover recovers a panic on the calling goroutine and keeps the first
// one. It must be deferred directly.
func (c *Catcher) Recover() {
	if r := recover(); r != nil {
		c.p.CompareAndSwap(nil, &Panic{Value: r, Stack: debug.Stack()})
	}
}

// Panicked reports whether any goroutine has panicked yet.
func (c *Catcher) Panicked() bool { return c.p.Load() != nil }

// Repanic raises the kept panic, if any, on the calling goroutine.
func (c *Catcher) Repanic() {
	if p := c.p.Load(); p != nil {
		panic(p)
	}
}

// For calls do(i) for every i in [0, n) on up to workers goroutines (at
// least one; workers <= 0 means one a CPU), each taking the next index
// until none is left. Once ctx is done or a call has panicked, no further
// index is started; calls already running finish. A panic in do is raised
// again on the calling goroutine (as a *Panic) once every worker has
// returned. What do does for one index must not depend on another's.
func For(ctx context.Context, n, workers int, do func(i int)) {
	if n <= 0 {
		return
	}
	if workers <= 0 {
		workers = runtime.NumCPU()
	}
	var (
		next  atomic.Int64
		wg    sync.WaitGroup
		catch Catcher
	)
	for range min(workers, n) {
		wg.Go(func() {
			defer catch.Recover()
			for {
				i := int(next.Add(1)) - 1
				if i >= n || ctx.Err() != nil || catch.Panicked() {
					return
				}
				do(i)
			}
		})
	}
	wg.Wait()
	catch.Repanic()
}
