// Package prompt defines the narrow Prompter interface that destructive
// commands depend on to confirm. It holds only what a command calls today
// (Confirm); add a method with its first caller. The live impl (live.go)
// is backed by charm.land/huh/v2, which shares the repo's charm.land
// bubbletea/v2 dependency tree (huh v1.x would fork it onto
// github.com/charmbracelet). Consequences of the huh form that callers
// accept: stdin EOF mid-prompt does not surface io.EOF (the form blocks
// until ctx cancellation), and the answered prompt is cleared from
// scrollback when the form quits.
package prompt

import (
	"context"
	"errors"
	"fmt"
)

// ErrNotTTY is returned by Live methods when stdin is not a terminal.
// Callers that have a --yes flag should short-circuit before consulting
// the Prompter; callers without one should map this to a clear error
// ("pass --yes to skip confirmation in
// non-interactive environments").
var ErrNotTTY = errors.New("no TTY available for prompting")

// ErrInterrupted is returned when the user presses Ctrl+C at a prompt.
// Under the live impl's raw terminal mode Ctrl+C is a key event that
// aborts the form, not a SIGINT, so the root context never cancels; this
// error stands in for that interrupt. It is never a declined answer:
// callers return it (the runner exits 1, as for any interrupt) and never
// retry-loop on it, or Ctrl+C would trap the user in the prompt. It wraps
// context.Canceled, as tui.ErrInterrupted does, so a per-city loop
// (cmdutil.ForEachCity) stops on it.
var ErrInterrupted = fmt.Errorf("interrupted: %w", context.Canceled)

// Prompter is the surface every command depends on for interactive
// input. Each method takes context.Context first so prompts inherit
// the caller's cancellation; the live impl wires ctx into the huh form
// (tea.WithContext), so cancellation tears the prompt down and the
// caller sees ctx.Err() immediately.
type Prompter interface {
	Confirm(ctx context.Context, msg string, def bool) (bool, error)
}
