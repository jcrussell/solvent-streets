package serve

import (
	"context"
	"errors"
	"testing"

	"github.com/jcrussell/solvent-streets/pkg/cmd/cmdtest"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/spf13/cobra"
)

// TestNewCmdServe_Defaults pins what a bare `pvmt serve` hands runF: the
// factory's streams, loopback on port 8080, and no ready file.
func TestNewCmdServe_Defaults(t *testing.T) {
	ios, _, _, _ := iostreams.Test()
	f := &cmdutil.Factory{IOStreams: ios}
	got, err := cmdtest.Capture(func(runF func(context.Context, *Options) error) *cobra.Command {
		return NewCmdServe(f, runF)
	})
	if err != nil || got == nil {
		t.Fatalf("runF reached = %v, err = %v", got != nil, err)
	}
	if got.IO != ios || got.Host != "127.0.0.1" || got.Port != 8080 || got.ReadyFile != "" {
		t.Errorf("options = %+v, want the factory's streams on 127.0.0.1:8080 with no ready file", *got)
	}
}

// TestOptions_Validate_Port: bad --port
// surfaces as FlagError before any listener bind or DB open. Port 0 is
// rejected even though net/http accepts it (means "pick free") so the
// served address stays predictable.
func TestOptions_Validate_Port(t *testing.T) {
	cases := map[string]int{
		"zero":         0,
		"negative":     -1,
		"above range":  65536,
		"way too high": 99999,
	}
	for name, port := range cases {
		t.Run(name, func(t *testing.T) {
			opts := &Options{Port: port}
			err := opts.Validate()
			if err == nil {
				t.Fatalf("expected FlagError for port=%d, got nil", port)
			}
			if _, ok := errors.AsType[*cmdutil.FlagError](err); !ok {
				t.Errorf("error %v is not *FlagError", err)
			}
		})
	}
	for name, port := range map[string]int{
		"low end":  1,
		"default":  8080,
		"high end": 65535,
	} {
		t.Run("accepts "+name, func(t *testing.T) {
			opts := &Options{Port: port}
			if err := opts.Validate(); err != nil {
				t.Errorf("port=%d unexpectedly rejected: %v", port, err)
			}
		})
	}
}
