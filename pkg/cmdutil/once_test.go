package cmdutil

import (
	"context"
	"errors"
	"testing"
)

func TestOnceCtx_MemoizesFirstResult(t *testing.T) {
	calls := 0
	get := OnceCtx(func(context.Context) (int, error) { calls++; return calls, nil })
	for range 3 {
		if v, err := get(t.Context()); v != 1 || err != nil {
			t.Fatalf("get() = (%d, %v), want (1, nil)", v, err)
		}
	}
	if calls != 1 {
		t.Errorf("f ran %d times, want 1", calls)
	}
}

// A failure on a canceled ctx is the interrupt, not the dependency's
// answer: caching it would fail every later call in the process.
func TestOnceCtx_DoesNotCacheCanceledFailure(t *testing.T) {
	interrupted := errors.New("driver: interrupted") // need not wrap context.Canceled
	calls := 0
	get := OnceCtx(func(ctx context.Context) (string, error) {
		calls++
		if ctx.Err() != nil {
			return "", interrupted
		}
		return "open", nil
	})
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := get(canceled); !errors.Is(err, interrupted) {
		t.Fatalf("canceled get() error = %v, want %v", err, interrupted)
	}
	if v, err := get(t.Context()); v != "open" || err != nil {
		t.Errorf("get() after cancel = (%q, %v), want (\"open\", nil)", v, err)
	}
	if calls != 2 {
		t.Errorf("f ran %d times, want 2", calls)
	}
}

// An ordinary failure is the answer and is kept, as sync.OnceValues does.
func TestOnceCtx_CachesOrdinaryFailure(t *testing.T) {
	boom := errors.New("boom")
	calls := 0
	get := OnceCtx(func(context.Context) (int, error) { calls++; return 0, boom })
	_, _ = get(t.Context())
	if _, err := get(t.Context()); !errors.Is(err, boom) || calls != 1 {
		t.Errorf("second get() = %v after %d calls, want %v after 1", err, calls, boom)
	}
}
