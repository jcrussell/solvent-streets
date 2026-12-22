package cmdutil

import (
	"context"
	"errors"
	"fmt"

	"github.com/jcrussell/solvent-streets/internal/hint"
	"github.com/jcrussell/solvent-streets/pkg/cmd/prompt"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"
)

// yesHint is the remedy offered when a confirmation cannot be asked.
const yesHint = "pass --yes/-y to skip the prompt in non-interactive environments"

// ConfirmHelp is the help paragraph for a command that goes through
// ConfirmDestructive and offers --dry-run; verb is what it refuses to do
// unconfirmed ("delete"). Every command that deletes stored data or cached
// responses shares it, so they all describe the same contract.
func ConfirmHelp(verb string) string {
	return `Confirmation: prompts on TTY by default. Pass --yes/-y to skip the
prompt for non-interactive use (scripts, CI). Without --yes and
without a TTY the command refuses to ` + verb + `. --dry-run reports
what would go, never prompts, and writes nothing.`
}

// ConfirmDestructive gates a destructive delete behind a user confirmation.
// When yes is true the gate is open. Otherwise: on a TTY it prompts via
// prompter and returns ErrCancel on "no"; off a TTY it refuses with a
// FlagError hinting --yes (silently confirming
// because stdin isn't a TTY is exactly the failure mode the prompter
// contract is designed to prevent).
func ConfirmDestructive(ctx context.Context, io *iostreams.IOStreams, prompter prompt.Prompter, yes bool, question, refusal string) error {
	if yes {
		return nil
	}
	if !io.IsStdinTTY() {
		return hint.Withf(
			FlagErrorf("%s", refusal),
			yesHint,
		)
	}
	ok, err := prompter.Confirm(ctx, question, false)
	if errors.Is(err, prompt.ErrInterrupted) {
		// Ctrl+C on the confirm is an interrupt, not a "no": it must not
		// exit 0, or `pvmt gc && next-step` would run next-step after the
		// user stopped the chain. Returned bare so the runner prints
		// "Error: interrupted" and exits 1, like any other interrupt.
		return err
	}
	if errors.Is(err, prompt.ErrNotTTY) {
		// The prompter can refuse even when stdin passed the isatty check
		// above (e.g. TERM=dumb, where the TUI prompt can't render) —
		// give those callers the same --yes hint, not a bare error.
		return hint.Withf(
			FlagErrorf("%s", refusal),
			yesHint,
		)
	}
	if err != nil {
		return fmt.Errorf("confirm: %w", err)
	}
	if !ok {
		fmt.Fprintln(io.ErrOut, "Canceled.")
		return ErrCancel
	}
	return nil
}
