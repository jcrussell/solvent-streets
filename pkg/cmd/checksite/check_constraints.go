package checksite

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/jcrussell/solvent-streets/internal/export"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
)

const (
	maxFileBytes = 100 << 20 // 100 MiB GitHub per-file hard limit
	warnTreeSize = 1 << 30   // 1 GiB — warn, GitHub Pages soft guidance
)

// checkConstraints enforces the publish size limits and the .nojekyll guard:
// no single file over 100 MB, a present zero-byte .nojekyll, and a reported
// total tree size (warned over 1 GB).
func (r *runner) checkConstraints(ctx context.Context, s *site) {
	var total int64
	var oversized []string
	err := filepath.WalkDir(s.dir, func(path string, d fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		total += info.Size()
		if info.Size() > maxFileBytes {
			rel, rerr := filepath.Rel(s.dir, path)
			if rerr != nil {
				rel = path
			}
			oversized = append(oversized, rel)
		}
		return nil
	})
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		r.failf(chkConstraints, "size walk failed: %v", err)
		return
	}

	for _, f := range oversized {
		r.failf(chkConstraints, "%s exceeds the 100 MB per-file limit", f)
	}
	if len(oversized) == 0 {
		r.passf(chkConstraints, "no file exceeds the 100 MB per-file limit")
	}

	r.checkNojekyll(s)

	if total > warnTreeSize {
		r.warnf(chkConstraints, "total tree size is %s (over 1 GB)", cmdutil.HumanSize(total))
	} else {
		r.passf(chkConstraints, "total tree size is %s", cmdutil.HumanSize(total))
	}
}

// checkNojekyll fails if .nojekyll is missing or non-zero-byte. GitHub Pages
// only skips Jekyll when the file is present; the zero-byte convention keeps it
// an unambiguous marker rather than accidentally-meaningful content.
func (r *runner) checkNojekyll(s *site) {
	info, err := os.Stat(filepath.Join(s.dir, export.NojekyllFileName))
	switch {
	case err != nil:
		r.failf(chkConstraints, ".nojekyll is missing")
	case info.IsDir():
		r.failf(chkConstraints, ".nojekyll is a directory, expected a zero-byte file")
	case info.Size() != 0:
		r.failf(chkConstraints, ".nojekyll is %d bytes, expected zero-byte", info.Size())
	default:
		r.passf(chkConstraints, ".nojekyll present and zero-byte")
	}
}
