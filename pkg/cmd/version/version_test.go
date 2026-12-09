package version

import (
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/pkg/cmd/cmdtest"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"
)

// TestNewCmdVersion_DefaultPrintsVersion locks in Out/ErrOut routing
// for a pure-data command: the version string is the command's DATA and
// must land on Out alone. ErrOut stays silent so `pvmt version | cat`
// captures the string with no chatter contamination.
func TestNewCmdVersion_DefaultPrintsVersion(t *testing.T) {
	ios, _, stdout, stderr := iostreams.Test()
	f := &cmdutil.Factory{IOStreams: ios}

	cmd := NewCmdVersion(f, nil)
	if err := cmdtest.Run(cmd); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := stdout.String()
	if !strings.HasPrefix(out, "pvmt ") {
		t.Errorf("expected output to start with 'pvmt ', got: %q", out)
	}
	if got := stderr.String(); got != "" {
		t.Errorf("stderr should be empty for pure-data command; got: %q", got)
	}
}
