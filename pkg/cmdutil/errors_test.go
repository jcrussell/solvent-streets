package cmdutil

import (
	"errors"
	"testing"
)

// Compile-time guards: constructors that can fail must return the `error`
// interface, not the concrete pointer. Returning *FlagError from a function
// signature creates the typed-nil-in-interface trap — `var err error = ctor()`
// is non-nil even when the constructor returned `(*FlagError)(nil)`.
var _ func(string, ...any) error = FlagErrorf

func TestFlagErrorf_ReturnsErrorInterface(t *testing.T) {
	err := FlagErrorf("bad flag %q", "x")
	if err == nil {
		t.Fatal("FlagErrorf returned nil")
	}
	if _, ok := errors.AsType[*FlagError](err); !ok {
		t.Fatalf("errors.AsType[*FlagError] failed: %T", err)
	}
	if got, want := err.Error(), `bad flag "x"`; got != want {
		t.Errorf("Error(): got %q, want %q", got, want)
	}
}

func TestFlagError_UnwrapAndIs(t *testing.T) {
	base := errors.New("missing required flag")
	err := error(&FlagError{Err: base})
	if !errors.Is(err, base) {
		t.Error("errors.Is(err, base) = false; Unwrap chain broken")
	}
}
