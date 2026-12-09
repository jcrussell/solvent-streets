package par

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/recovery"
)

func TestFor_CallsEveryIndexOnce(t *testing.T) {
	const n = 1000
	var seen [n]atomic.Int32
	For(context.Background(), n, 8, func(i int) { seen[i].Add(1) })
	for i := range seen {
		if got := seen[i].Load(); got != 1 {
			t.Fatalf("index %d called %d times, want 1", i, got)
		}
	}
}

func TestFor_StopsDispatchWhenCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var calls atomic.Int32
	For(ctx, 1000, 1, func(i int) {
		calls.Add(1)
		if i == 9 {
			cancel()
		}
	})
	if got := calls.Load(); got != 10 {
		t.Errorf("calls = %d, want 10 (none after the cancel)", got)
	}
}

// A worker's panic must reach the caller's goroutine, where recovery.Guard
// can turn it into an error, with the worker's stack in the report.
func TestFor_WorkerPanicReachesGuard(t *testing.T) {
	var report strings.Builder
	err := recovery.Guard(&report, func() error {
		For(context.Background(), 100, 4, func(i int) {
			if i == 42 {
				panicHere()
			}
		})
		return nil
	})
	if err == nil || err.Error() != "panic: worker 42" {
		t.Fatalf("err = %v, want panic: worker 42", err)
	}
	if !strings.Contains(report.String(), "par.panicHere") {
		t.Errorf("report lacks the worker's stack:\n%s", report.String())
	}
}

func panicHere() { panic("worker 42") }
