package cmdutil

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/hint"
	"github.com/jcrussell/solvent-streets/pkg/cmd/prompt"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"
)

// fakePrompter returns canned Confirm results. prompt.Stub can only pop
// values, never errors, so the ErrInterrupted path needs its own fake.
type fakePrompter struct {
	prompt.Stub
	confirmVal bool
	confirmErr error
}

func (f *fakePrompter) Confirm(_ context.Context, _ string, _ bool) (bool, error) {
	return f.confirmVal, f.confirmErr
}

func TestConfirmDestructiveYesBypassesPrompt(t *testing.T) {
	io, _, _, _ := iostreams.Test()
	// nil prompter: any prompt attempt would panic, proving the bypass.
	if err := ConfirmDestructive(context.Background(), io, nil, true, "?", "refused"); err != nil {
		t.Fatalf("got %v, want nil", err)
	}
}

func TestConfirmDestructiveRefusesOffTTY(t *testing.T) {
	io, _, _, _ := iostreams.Test()
	err := ConfirmDestructive(context.Background(), io, nil, false, "?", "refused")
	if _, ok := errors.AsType[*FlagError](err); !ok {
		t.Fatalf("got %v, want FlagError", err)
	}
	hint, ok := errors.AsType[*hint.ErrHint](err)
	if !ok || !strings.Contains(hint.Hint, "--yes") {
		t.Errorf("got %v, want --yes hint", err)
	}
}

func TestConfirmDestructiveNoCancels(t *testing.T) {
	io, _, _, errOut := iostreams.Test()
	io.SetStdinTTY(true)
	err := ConfirmDestructive(context.Background(), io, &fakePrompter{confirmVal: false}, false, "?", "refused")
	if !errors.Is(err, ErrCancel) {
		t.Fatalf("got %v, want ErrCancel", err)
	}
	// ErrCancel exits 0 and prints no error, so the cancel is acknowledged
	// here, on stderr.
	if strings.TrimSpace(errOut.String()) == "" {
		t.Error("declining printed nothing on stderr; the cancel should be acknowledged")
	}
}

func TestConfirmDestructiveYesAnswerProceeds(t *testing.T) {
	io, _, _, _ := iostreams.Test()
	io.SetStdinTTY(true)
	err := ConfirmDestructive(context.Background(), io, &fakePrompter{confirmVal: true}, false, "?", "refused")
	if err != nil {
		t.Fatalf("got %v, want nil", err)
	}
}

// Ctrl+C at the prompt is an interrupt, never a decline: ErrCancel would
// exit 0 and let a chained next step run.
func TestConfirmDestructiveInterruptIsNotDecline(t *testing.T) {
	io, _, _, _ := iostreams.Test()
	io.SetStdinTTY(true)
	err := ConfirmDestructive(context.Background(), io, &fakePrompter{confirmErr: prompt.ErrInterrupted}, false, "?", "refused")
	if !errors.Is(err, prompt.ErrInterrupted) {
		t.Errorf("got %v, want prompt.ErrInterrupted", err)
	}
	if errors.Is(err, ErrCancel) {
		t.Errorf("got %v: an interrupted prompt must not be ErrCancel (exit 0)", err)
	}
}

func TestConfirmDestructiveNotTTYFromPrompterGetsHint(t *testing.T) {
	// The prompter can refuse even when stdin passed the isatty gate
	// (TERM=dumb) — that refusal must carry the --yes hint too, not
	// fall through to the generic confirm-failure wrap.
	io, _, _, _ := iostreams.Test()
	io.SetStdinTTY(true)
	err := ConfirmDestructive(context.Background(), io, &fakePrompter{confirmErr: prompt.ErrNotTTY}, false, "?", "refused")
	if _, ok := errors.AsType[*FlagError](err); !ok {
		t.Fatalf("got %v, want FlagError", err)
	}
	hint, ok := errors.AsType[*hint.ErrHint](err)
	if !ok || !strings.Contains(hint.Hint, "--yes") {
		t.Errorf("got %v, want --yes hint", err)
	}
}

func TestConfirmDestructiveOtherErrorWrapped(t *testing.T) {
	io, _, _, _ := iostreams.Test()
	io.SetStdinTTY(true)
	boom := errors.New("boom")
	err := ConfirmDestructive(context.Background(), io, &fakePrompter{confirmErr: boom}, false, "?", "refused")
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "confirm:") {
		t.Fatalf("got %v, want confirm-wrapped boom", err)
	}
	if errors.Is(err, ErrCancel) {
		t.Error("unexpected ErrCancel for non-abort error")
	}
}
