package fsutil

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// tempInfix separates a temp file's target name from its random digits:
// WriteFile writes "<base>.tmp-<digits>" beside base.
const tempInfix = ".tmp-"

// TempPattern returns the os.CreateTemp pattern of the temp files WriteFile
// writes for a given target basename, "<base>.tmp-*". Tests use it to lay
// down the residue a killed write leaves; TempTarget recognizes it.
func TempPattern(base string) string { return base + tempInfix + "*" }

// TempTarget reports the file a temp file named name stands in for: "a.json"
// for "a.json.tmp-123". WriteFile's normal error paths clean up after
// themselves, but a SIGKILL between creating the temp file and the rename
// does not, so a sweep that reclaims the residue matches it with this rather
// than with a second copy of the shape that could drift.
func TempTarget(name string) (string, bool) {
	i := strings.LastIndex(name, tempInfix)
	if i <= 0 {
		return "", false
	}
	digits := name[i+len(tempInfix):]
	if digits == "" || strings.Trim(digits, "0123456789") != "" {
		return "", false
	}
	return name[:i], true
}

// WriteFile writes data to path atomically: temp file in the same
// directory, fsync, then rename.
// If a write or rename fails, the temp file is removed so the target
// never sees a partial body and the directory accumulates no garbage.
func WriteFile(path string, data []byte, perm fs.FileMode) error {
	return WriteFileFunc(path, perm, writeBytes(data))
}

// WriteFileFunc is WriteFile for a body that write streams out rather than
// one held in memory: the file takes path's place only once write has
// returned nil and the body is synced, so a step that fails or is killed
// leaves no part of a file for the next one to take for all of it.
func WriteFileFunc(path string, perm fs.FileMode, write func(io.Writer) error) error {
	dir, base := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("opening %q: %w", dir, err)
	}
	defer func() { _ = root.Close() }()
	return WriteFileInFunc(root, base, perm, write)
}

// WriteFileIn is WriteFile for name under root: every step goes through
// root, so no symlink can take the write outside it. name's directory must
// exist.
func WriteFileIn(root *os.Root, name string, data []byte, perm fs.FileMode) error {
	return WriteFileInFunc(root, name, perm, writeBytes(data))
}

// WriteFileInFunc is WriteFileFunc for name under root (WriteFileIn).
func WriteFileInFunc(root *os.Root, name string, perm fs.FileMode, write func(io.Writer) error) error {
	tmp, f, err := createTemp(root, name)
	if err != nil {
		return err
	}
	cleanup := func() { _ = root.Remove(tmp) }

	if err := write(f); err != nil {
		_ = f.Close()
		cleanup()
		return fmt.Errorf("writing %q: %w", tmp, err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		cleanup()
		return fmt.Errorf("syncing %q: %w", tmp, err)
	}
	if err := f.Close(); err != nil {
		cleanup()
		return fmt.Errorf("closing %q: %w", tmp, err)
	}
	if err := root.Chmod(tmp, perm); err != nil && !errors.Is(err, fs.ErrNotExist) {
		cleanup()
		return fmt.Errorf("chmod %q: %w", tmp, err)
	}
	if err := root.Rename(tmp, name); err != nil {
		cleanup()
		return fmt.Errorf("renaming %q to %q: %w", tmp, name, err)
	}
	// The body is durable (f.Sync above) and the rename is atomic with
	// respect to concurrent readers, but the DIRECTORY ENTRY the rename creates
	// is not durable until the directory itself is synced. On ext4 and XFS it
	// can be lost to a power failure even though WriteFile returned nil — so
	// `pvmt export` reports success, the machine loses power seconds later, and
	// meta.json comes back absent or stale.
	return syncDir(root, filepath.Dir(name))
}

func writeBytes(data []byte) func(io.Writer) error {
	return func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	}
}

// createTemp creates a new, empty temp file beside name under root
// (TempPattern's shape), private until the rename.
func createTemp(root *os.Root, name string) (string, *os.File, error) {
	var lastErr error
	for range 100 {
		tmp := name + tempInfix + strconv.FormatUint(rand.Uint64N(1e10), 10) //nolint:gosec // O_EXCL settles a clash; the name need not be unguessable
		f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			return tmp, f, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", nil, fmt.Errorf("creating temp file for %q: %w", name, err)
		}
		lastErr = err
	}
	return "", nil, fmt.Errorf("creating temp file for %q: %w", name, lastErr)
}

// syncDir fsyncs dir under root so a rename into it survives a power failure.
//
// A failure to OPEN the directory is reported: the write itself succeeded, but
// its durability is unknown, and silently swallowing that would put this back
// where it started. A failure to SYNC is not, because some filesystems
// legitimately refuse fsync on a directory handle; on those there is nothing
// the caller could do differently, and failing the write over it would be
// worse than the risk it guards.
func syncDir(root *os.Root, dir string) error {
	d, err := root.Open(dir)
	if err != nil {
		return fmt.Errorf("opening %q to sync: %w", dir, err)
	}
	defer func() { _ = d.Close() }()
	_ = d.Sync()
	return nil
}
