package prompt_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jcrussell/solvent-streets/pkg/cmd/prompt"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"
)

// ttyIO returns an IOStreams whose In holds the given canned key bytes and
// whose stdin TTY flag is on, so Live methods don't short-circuit with
// ErrNotTTY. The bytes are parsed by bubbletea's input reader as key
// events ("\r" = Enter, "\x03" = Ctrl+C, etc.).
func ttyIO(t *testing.T, input string) *iostreams.IOStreams {
	t.Helper()
	t.Setenv("TERM", "xterm-256color")
	io, in, _, _ := iostreams.Test()
	in.WriteString(input)
	io.SetStdinTTY(true)
	return io
}

// scriptedCtx bounds a scripted-input test. If the canned bytes fail to
// complete the form, the tea program waits forever after input EOF — the
// deadline turns that into a fast, diagnosable failure instead of a
// go-test-timeout stall.
func scriptedCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestLiveReturnsErrNotTTYWhenStdinNotTTY(t *testing.T) {
	io, _, _, _ := iostreams.Test()
	_, err := prompt.NewLive(io).Confirm(context.Background(), "?", false)
	if !errors.Is(err, prompt.ErrNotTTY) {
		t.Errorf("got %v, want ErrNotTTY", err)
	}
}

func TestLiveRefusesDumbTerminal(t *testing.T) {
	// huh silently flips to its accessible mode on TERM=dumb, which
	// breaks the ctx and abort contracts — the live impl must refuse
	// instead, even though stdin claims to be a TTY.
	t.Setenv("TERM", "dumb")
	io, _, _, _ := iostreams.Test()
	io.SetStdinTTY(true)
	p := prompt.NewLive(io)
	_, err := p.Confirm(context.Background(), "?", false)
	if !errors.Is(err, prompt.ErrNotTTY) {
		t.Errorf("got %v, want ErrNotTTY", err)
	}
}

func TestLiveConfirmScripted(t *testing.T) {
	cases := []struct {
		name  string
		input string
		def   bool
		want  bool
	}{
		{"y-submits-yes", "y", false, true},
		{"n-submits-no", "n", true, false},
		{"enter-accepts-default-true", "\r", true, true},
		{"enter-accepts-default-false", "\r", false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := prompt.NewLive(ttyIO(t, c.input))
			got, err := p.Confirm(scriptedCtx(t), "?", c.def)
			if err != nil {
				t.Fatalf("Confirm: %v", err)
			}
			if got != c.want {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestLiveConfirmCtrlCAborts(t *testing.T) {
	p := prompt.NewLive(ttyIO(t, "\x03"))
	_, err := p.Confirm(scriptedCtx(t), "?", false)
	if !errors.Is(err, prompt.ErrInterrupted) {
		t.Errorf("got %v, want ErrInterrupted", err)
	}
}

func TestLiveConfirmHonorsCtxCancel(t *testing.T) {
	t.Setenv("TERM", "xterm-256color") // TERM=dumb in the env would trip the dumb-terminal refusal first
	io, _, _, _ := iostreams.Test()
	io.SetStdinTTY(true)
	io.In = hangReader{}
	p := prompt.NewLive(io)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := p.Confirm(ctx, "?", false)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want context.Canceled", err)
	}
}

// hangReader blocks forever. tea's input goroutine does enter Read before
// noticing the canceled ctx; the ctx-kill shutdown path abandons the
// read without waiting, so each use parks one goroutine for the life of
// the test binary — the caller still sees ctx.Err() immediately via the
// live impl's ctx check.
type hangReader struct{}

func (hangReader) Read(_ []byte) (int, error) { select {} }
func (hangReader) Close() error               { return nil }

// A Ctrl-C at a prompt is a cancellation, so cmdutil.ForEachCity stops on it
// as it does on the TUI's interrupt, instead of prompting for the next city.
func TestErrInterrupted_IsCancellation(t *testing.T) {
	if !errors.Is(prompt.ErrInterrupted, context.Canceled) {
		t.Error("prompt.ErrInterrupted does not match context.Canceled")
	}
}
