package tui

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/jcrussell/solvent-streets/internal/par"
)

type boomMsg struct{}

type panicModel struct{}

func (panicModel) Init() tea.Cmd { return func() tea.Msg { return boomMsg{} } }

func (m panicModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(boomMsg); ok {
		panic("boom in Update")
	}
	return m, nil
}

func (m panicModel) View() tea.View { return tea.NewView("") }

// TestProgramCatchesModelPanic: Run constructs the Bubbletea
// program WITHOUT tea.WithoutCatchPanics, so a panic in the model's Update
// (which runs on the event loop) is caught by Bubbletea — it restores the
// terminal and returns an error — instead of propagating and wedging the
// terminal. This mirrors run.go's construction; a regression that re-adds
// WithoutCatchPanics would let the panic escape and fail this test.
func TestProgramCatchesModelPanic(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("model panic escaped Run instead of being caught: %v", r)
		}
	}()

	p := tea.NewProgram(
		panicModel{},
		tea.WithInput(strings.NewReader("")),
		tea.WithOutput(io.Discard),
		tea.WithoutRenderer(),
	)
	if _, err := p.Run(); err == nil {
		t.Fatal("expected Run to return an error after a model panic")
	} else if !errors.Is(err, tea.ErrProgramPanic) {
		t.Errorf("expected ErrProgramPanic, got %v", err)
	}
}

// headless is a Terminal with no keyboard and no screen, for driving Run in
// tests.
func headless() Terminal {
	return Terminal{In: strings.NewReader(""), Out: io.Discard, Options: []tea.ProgramOption{tea.WithoutRenderer()}}
}

func TestRun_ReturnsTheWorkResult(t *testing.T) {
	boom := errors.New("boom")
	for name, want := range map[string]error{"success": nil, "failure": boom} {
		t.Run(name, func(t *testing.T) {
			err := Run(t.Context(), headless(), "test", []Step{{Name: "one"}}, DoneConfig{},
				func(context.Context, io.Writer, io.Writer, PhaseNotifier) error { return want })
			if !errors.Is(err, want) || (want == nil && err != nil) {
				t.Errorf("Run() = %v, want %v", err, want)
			}
		})
	}
}

// A cancel from outside (the root ctx, which a SIGTERM cancels) quits the UI
// and Run reports the cancellation, not Bubble Tea's ErrProgramKilled, after
// the worker has returned.
func TestRun_ExternalCancelIsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	var workerReturned atomic.Bool
	err := Run(ctx, headless(), "test", []Step{{Name: "one"}}, DoneConfig{},
		func(ctx context.Context, _ io.Writer, _ io.Writer, _ PhaseNotifier) error {
			defer workerReturned.Store(true)
			cancel()
			<-ctx.Done()
			return ctx.Err()
		})
	if !errors.Is(err, context.Canceled) || errors.Is(err, tea.ErrProgramKilled) {
		t.Errorf("Run() = %v, want context.Canceled", err)
	}
	if !workerReturned.Load() {
		t.Error("Run returned before its worker")
	}
}

// A panic in the work must reach Run's caller as a *par.Panic carrying the
// worker's stack, where recovery.Guard prints it, not be flattened into an
// error that reads like an ordinary failure.
func TestRun_WorkerPanicReraisedWithStack(t *testing.T) {
	var got any
	func() {
		defer func() { got = recover() }()
		_ = Run(t.Context(), headless(), "test", []Step{{Name: "one"}}, DoneConfig{},
			func(context.Context, io.Writer, io.Writer, PhaseNotifier) error { panic("boom in work") })
	}()
	p, ok := got.(*par.Panic)
	if !ok {
		t.Fatalf("recovered %T (%v), want *par.Panic", got, got)
	}
	if p.Value != "boom in work" || !strings.Contains(string(p.Stack), "TestRun_WorkerPanicReraisedWithStack") {
		t.Errorf("panic = %v with stack lacking the worker frame:\n%s", p.Value, p.Stack)
	}
}
