package iostreams

import (
	"os"
	"path/filepath"
	"testing"
)

// TestIsTerminal_DevNullIsNotATerminal: /dev/null is
// a character device but not a terminal; counting it as one sent
// `pvmt roads compute > /dev/null` (cron, nohup, CI) into the TUI, which then
// died opening /dev/tty. Regular files and pipes are not terminals either.
func TestIsTerminal_DevNullIsNotATerminal(t *testing.T) {
	devNull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = devNull.Close() }) // best-effort close in test cleanup
	if isTerminal(devNull) {
		t.Errorf("isTerminal(%s) = true, want false", os.DevNull)
	}

	file, err := os.Create(filepath.Join(t.TempDir(), "out.txt"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() }) // best-effort close in test cleanup
	if isTerminal(file) {
		t.Error("isTerminal(regular file) = true, want false")
	}

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close(); _ = w.Close() }) // best-effort close in test cleanup
	if isTerminal(w) {
		t.Error("isTerminal(pipe) = true, want false")
	}
}

// TestShouldEnableColor pins the (isTTY, NO_COLOR) decision matrix:
// NO_COLOR must disable color whenever it is present —
// including the empty string — per https://no-color.org. Non-TTY always
// short-circuits regardless of NO_COLOR.
func TestShouldEnableColor(t *testing.T) {
	cases := []struct {
		name  string
		isTTY bool
		env   map[string]string
		want  bool
	}{
		{"tty + no env", true, nil, true},
		{"tty + NO_COLOR=1", true, map[string]string{"NO_COLOR": "1"}, false},
		{"tty + NO_COLOR= (empty, present)", true, map[string]string{"NO_COLOR": ""}, false},
		{"non-tty + no env", false, nil, false},
		{"non-tty + NO_COLOR=1", false, map[string]string{"NO_COLOR": "1"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lookup := func(k string) (string, bool) {
				v, ok := tc.env[k]
				return v, ok
			}
			if got := shouldEnableColor(tc.isTTY, lookup); got != tc.want {
				t.Errorf("shouldEnableColor(isTTY=%v, env=%v) = %v, want %v",
					tc.isTTY, tc.env, got, tc.want)
			}
		})
	}
}

// TestTest_NoColorByDefault confirms the Test() constructor — which most of
// the suite uses — never emits color. Tests that compare output by-string
// rely on this to avoid ANSI escapes leaking into golden strings.
func TestTest_NoColorByDefault(t *testing.T) {
	ios, _, _, _ := Test()
	if ios.IsTTY() {
		t.Error("Test() IOStreams reports IsTTY=true; want false")
	}
	cs := ios.ColorScheme()
	if cs == nil {
		t.Fatal("Test() ColorScheme() returned nil")
	}
	const in = "hello"
	if got := cs.Red(in); got != in {
		t.Errorf("Test().ColorScheme().Red(%q) = %q, want identity", in, got)
	}
}
