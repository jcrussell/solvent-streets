package tui

import (
	"context"
	"errors"
	"io"

	tea "charm.land/bubbletea/v2"

	"github.com/jcrussell/solvent-streets/internal/par"
)

// WorkFunc is the signature for the background work function.
// It receives a context that is canceled when the TUI quits or the user
// hits ctrl+c, an io.Writer for normal output, an io.Writer for
// warnings/stderr, and a PhaseNotifier for step transitions. Implementations
// must thread ctx into cancellable operations so a ctrl+c actually stops work.
type WorkFunc func(ctx context.Context, out io.Writer, errOut io.Writer, notify PhaseNotifier) error

// Terminal is where a TUI reads keys and draws: the command's stdin and its
// stderr (the TUI is chatter, never data). Options are appended to the
// program's own; tests pass tea.WithoutRenderer.
type Terminal struct {
	In      io.Reader
	Out     io.Writer
	Options []tea.ProgramOption
}

// errWorkerPanicked is the result the UI shows when the worker panicked; the
// panic itself is raised again on Run's caller.
var errWorkerPanicked = errors.New("internal error: the work panicked")

// Run executes a bubbletea step-checklist TUI. It derives a cancelable child
// context, spawns workFn in a goroutine, and blocks until the TUI exits.
//
// The root signal.NotifyContext stays the only signal owner: the program is
// built WithoutSignalHandler and WithContext(ctx), so a SIGTERM (or a SIGINT
// sent with kill) cancels ctx, which quits the UI (tea.ErrProgramKilled, read
// here as cancellation). Raw mode turns a typed ctrl+c into a key, which the
// model maps to tea.Quit + ErrInterrupted (a context.Canceled).
//
// On any exit Run quits, then cancels the child ctx, then WAITS for the worker
// to return: under `all compute` the next resource's TUI must not start while
// an abandoned worker still writes to the same city store. A worker panic is
// recovered on the worker, shown as a failure in the UI, and raised again
// here, after the wait, as a *par.Panic carrying the worker's stack.
func Run(ctx context.Context, term Terminal, label string, steps []Step, done DoneConfig, workFn WorkFunc) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	model := NewStepModel(label, steps, done)
	// Keep Bubbletea's default panic catching (do NOT pass
	// tea.WithoutCatchPanics). On a panic inside the model's Update/View —
	// which runs on the p.Run() loop, not the worker goroutine below — the
	// default handler restores the terminal (exits the alt-screen, disables
	// raw mode) and returns a non-nil error from p.Run() instead of leaving
	// the terminal wedged.
	opts := append([]tea.ProgramOption{
		tea.WithInput(term.In),
		tea.WithOutput(term.Out),
		tea.WithoutSignalHandler(),
		tea.WithContext(ctx),
	}, term.Options...)
	p := tea.NewProgram(model, opts...)

	writer := NewProgressWriter(p)
	warnWriter := NewWarnWriter(p)
	notify := &TUINotifier{Program: p}

	var catch par.Catcher
	// Buffered so the worker never blocks on it; Run drains it before
	// returning (goroutine-exit-path).
	resultCh := make(chan error, 1)
	go func() {
		var workErr error
		defer func() { resultCh <- workErr }()
		// Runs after Recover (LIFO), so a panicking worker still marks the
		// UI done and cannot leave the screen hanging.
		defer func() {
			writer.Flush()
			warnWriter.Flush()
			uiErr := workErr
			if catch.Panicked() {
				uiErr = errWorkerPanicked
			}
			p.Send(allDoneMsg{err: uiErr})
		}()
		defer catch.Recover()
		workErr = workFn(ctx, writer, warnWriter, notify)
	}()

	finalModel, runErr := p.Run()
	if errors.Is(runErr, tea.ErrProgramKilled) && ctx.Err() != nil {
		// Canceled from outside (a signal on the root ctx): the worker's
		// ctx error reports it.
		runErr = nil
	}

	cancel()
	workErr := <-resultCh
	catch.Repanic()

	if runErr != nil {
		return runErr
	}
	if m, ok := finalModel.(StepModel); ok && m.Err() != nil {
		return m.Err()
	}
	return workErr
}
