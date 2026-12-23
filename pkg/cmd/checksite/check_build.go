package checksite

import (
	"os"
	"path/filepath"

	"github.com/jcrussell/solvent-streets/internal/export"
)

// checkBuild FAILs a tree whose pages another pvmt than version exported, or
// do not say which did. An empty version checks nothing.
func (r *runner) checkBuild(s *site, version string) {
	if version == "" {
		return
	}
	for _, ex := range s.examples {
		// An unreadable page has no version either, and checkReferences names
		// the error.
		data, _ := os.ReadFile(filepath.Join(ex.dir, export.IndexFileName))
		switch got := export.PageVersion(data); got {
		case version:
			r.passf(chkBuild, "%s was exported by pvmt %s", ex.slug, version)
		case "":
			r.failf(chkBuild, "%s does not say which pvmt exported it, want %s: re-export", ex.slug, version)
		default:
			r.failf(chkBuild, "%s was exported by pvmt %s, want %s: re-export", ex.slug, got, version)
		}
	}
}
