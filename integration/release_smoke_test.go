//go:build release

package integration

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/goldentest"
)

// TestReleaseSmoke runs the binary a GoReleaser snapshot build wrote under
// dist/ for this runner's platform: the release workflow builds it (goreleaser
// build --snapshot --single-target) and then runs this test, on Linux and
// macOS. It checks what nothing in CI builds with the release flags:
//
//   - --version carries the ldflags-injected v<semver>-SNAPSHOT- version. If
//     the ldflags symbol path drifts, internal/build falls back to the module
//     version Go stamps from git (never -SNAPSHOT-), so a bare semver would
//     pass with the ldflags silently ignored.
//   - --help runs.
//   - status in examples/livermore-ca exits 0: the binary decodes a shipped
//     pvmt.toml, links modernc.org/sqlite under CGO_ENABLED=0 and -trimpath,
//     and resolves its data directory on a cold machine. The example is
//     pinned by name in examples_test.go, so a rename fails on the PR.
//   - export there exits 3, the empty database's "no snapshot", which it only
//     reaches after loading its assets: a binary built without the forecast
//     WASM fails before that (export.ErrNoWasm, exit 1).
func TestReleaseSmoke(t *testing.T) {
	root := goldentest.RepoRoot(t)
	bin := snapshotBinary(t, filepath.Join(root, "dist"))
	example := filepath.Join(root, "examples", "livermore-ca")
	// A cold machine: nothing of the runner's own pvmt state is read.
	for _, v := range []string{"XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "HOME"} {
		t.Setenv(v, t.TempDir())
	}

	// run returns the command's stdout, its stdout and stderr together, and
	// its exit code.
	run := func(dir string, args ...string) (string, string, int) {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Dir = dir
		var stdout, out bytes.Buffer
		cmd.Stdout, cmd.Stderr = io.MultiWriter(&stdout, &out), &out
		err := cmd.Run()
		var exit *exec.ExitError
		switch {
		case err == nil:
			return stdout.String(), out.String(), 0
		case errors.As(err, &exit):
			return stdout.String(), out.String(), exit.ExitCode()
		}
		t.Fatalf("run %s %v: %v", bin, args, err)
		return "", "", 0
	}

	// The version is matched on stdout alone: a warning on stderr must not
	// hide it, nor stand in for it.
	if stdout, out, code := run(root, "--version"); code != 0 || !regexp.MustCompile(`^pvmt v\d+\.\d+\.\d+-SNAPSHOT-`).MatchString(stdout) {
		t.Errorf("--version = %q (exit %d), want the ldflags-injected v<semver>-SNAPSHOT- version on stdout", out, code)
	}
	if _, out, code := run(root, "--help"); code != 0 {
		t.Errorf("--help exited %d:\n%s", code, out)
	}
	if _, out, code := run(example, "status"); code != 0 {
		t.Errorf("status in examples/livermore-ca exited %d:\n%s", code, out)
	}
	_, out, code := run(example, "export", "-o", t.TempDir())
	if code != 3 || strings.Contains(out, "without the forecast WASM") {
		t.Errorf("export exited %d, want 3 (no snapshot): is the forecast WASM embedded?\n%s", code, out)
	}
}

// snapshotBinary is the pvmt GoReleaser built under dist for this platform,
// in a directory named pvmt_<goos>_<goarch>[_<variant>].
func snapshotBinary(t *testing.T, dist string) string {
	t.Helper()
	dirs, err := filepath.Glob(filepath.Join(dist, "pvmt_"+runtime.GOOS+"_"+runtime.GOARCH+"*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range dirs {
		bin := filepath.Join(d, "pvmt")
		if fi, err := os.Stat(bin); err == nil && fi.Mode().IsRegular() {
			t.Logf("smoke-testing %s", bin)
			return bin
		}
	}
	t.Fatalf("no pvmt for %s/%s under %s: run goreleaser build --snapshot --single-target first", runtime.GOOS, runtime.GOARCH, dist)
	return ""
}
