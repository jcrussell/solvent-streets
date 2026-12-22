package iostreams

import "testing"

// A TUI reads keys from stdin, draws on stderr and owns stdout's data, so
// any one of the three redirected keeps the command on its plain path.
func TestCanRunTUI_NeedsAllThreeTerminals(t *testing.T) {
	for _, tc := range []struct {
		stdin, stdout, stderr, want bool
	}{
		{true, true, true, true},
		{false, true, true, false},
		{true, false, true, false},
		{true, true, false, false},
	} {
		ios, _, _, _ := Test()
		ios.SetStdinTTY(tc.stdin)
		ios.SetTTY(tc.stdout)
		ios.SetStderrTTY(tc.stderr)
		if got := ios.CanRunTUI(); got != tc.want {
			t.Errorf("stdin %v stdout %v stderr %v: CanRunTUI = %v, want %v",
				tc.stdin, tc.stdout, tc.stderr, got, tc.want)
		}
	}
}
