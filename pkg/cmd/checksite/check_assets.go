package checksite

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
)

// checkWasmFreshness compares the site-root browser assets against the
// copies this binary would write. A mismatch means the site was built by a
// different (older) binary and must be regenerated.
func (r *runner) checkWasmFreshness(s *site) {
	if r.assets == nil {
		r.failf(chkWasmFreshness, "no assets to compare the site's copies against")
		return
	}
	assets, err := r.assets()
	if err != nil {
		// A binary without the WASM cannot vouch for a site's copy; say why
		// rather than reporting every asset as stale.
		r.failf(chkWasmFreshness, "cannot check the site's assets: %v (build pvmt with 'make build')", err)
		return
	}
	for _, name := range assets.Names() {
		path := filepath.Join(s.dir, name)
		onDisk, err := os.ReadFile(path)
		if err != nil {
			r.failf(chkWasmFreshness, "cannot read %s: %v", name, err)
			continue
		}
		if sha256.Sum256(onDisk) == sha256.Sum256(assets.Bytes(name)) {
			r.passf(chkWasmFreshness, "%s matches this binary's embedded copy", name)
		} else {
			r.failf(chkWasmFreshness, "%s is stale vs this binary's embedded copy — rebuild with make site", name)
		}
	}
}

// binaryExts are extensions skipped by the hygiene text scan: assets that are
// legitimately non-text and would otherwise produce noise or huge reads.
var binaryExts = map[string]bool{
	".wasm": true, ".png": true, ".jpg": true, ".jpeg": true,
	".gif": true, ".webp": true, ".ico": true, ".woff": true,
	".woff2": true, ".ttf": true, ".otf": true, ".eot": true,
	".gz": true, ".zip": true, ".pdf": true,
}

// hygienePatterns flag content that must never ship in a published tree: host
// filesystem paths, the author's email, and common secret tokens. config_id is
// deliberately NOT matched — it appears verbatim in the Input-Configuration
// HTML block and is not a secret.
//
// The /home/ and /Users/ path patterns require a path-boundary delimiter
// before the segment — start of text, whitespace, a quote, '=', etc. — and
// explicitly NOT a URL/domain character ([\w./-]). This distinguishes a real
// leaked absolute path ("/home/ubuntu/...") from a legitimate URL path segment
// such as a citation link "https://www.newtonma.gov/home/showpublisheddocument".
var hygienePatterns = []struct {
	name string
	re   *regexp.Regexp
}{
	{"host path /home/", regexp.MustCompile(`(^|[^\w./-])/home/`)},
	{"host path /Users/", regexp.MustCompile(`(^|[^\w./-])/Users/`)},
	// Not joncrussell.com, the showcase's own address (export.site_url).
	{"author email", regexp.MustCompile(`(?i)joncrussell($|[^.]|\.($|[^c]|c($|[^o]|o($|[^m]))))|@gmail`)},
	{"secret token", regexp.MustCompile(`(?i)(api[_-]?key|aws_|password|secret)`)},
}

// maxHygieneRead caps how much of any single file the hygiene scan reads. Site
// .geojson files can be large; a leak would appear in head text (paths, emails,
// secrets do not live deep inside coordinate arrays), so a generous prefix is
// sufficient and bounds memory.
const maxHygieneRead = 4 << 20 // 4 MiB

// checkHygiene walks every file under the site and fails when a text file
// contains a host path, an author email, or a secret token.
//
// The walk reads up to 4 MiB per file, so it stops at the first entry after
// ctx is canceled, recording nothing: the check loop reports the interrupt.
func (r *runner) checkHygiene(ctx context.Context, s *site) {
	var hits []string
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
		ext := filepath.Ext(path)
		if binaryExts[ext] {
			return nil
		}
		if name := scanHygiene(s.dir, path); name != "" {
			hits = append(hits, name)
		}
		return nil
	})
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		r.failf(chkHygiene, "walk failed: %v", err)
		return
	}
	if len(hits) == 0 {
		r.passf(chkHygiene, "no host paths, emails, or secrets found")
		return
	}
	for _, h := range hits {
		r.failf(chkHygiene, "%s", h)
	}
}

// scanHygiene reads up to maxHygieneRead bytes of path and returns a
// "<rel>: matched <pattern>" description for the first pattern that hits, or ""
// when clean / unreadable.
func scanHygiene(root, path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()

	// Read completely up to the cap. A single f.Read may short-read under the
	// cap (fewer bytes than requested without EOF), so io.ReadFull over a
	// LimitReader is used to fill the buffer or exhaust the file. ReadFull
	// returns ErrUnexpectedEOF when the file is shorter than the buffer (the
	// normal case for small files) and EOF when zero bytes were read; both mean
	// "we got the whole (short) file", so treat them as success and scan buf[:n].
	//
	// The cap only scans the file's header region, but it truncates very little
	// in practice: under ten files in a full multi-city tree of a couple thousand
	// clear 4 MiB, and they are the largest hex grids plus the largest boundary.
	// Minifying the export made boundary.geojson about 3.6x denser and took all
	// but the single biggest boundary under the cap; it did nothing for
	// hexgrid.geojson, which has always been written compact, so the same few
	// grids are still read as a prefix. The scan is sound either way — leaks in
	// these builds (host paths, emails, secrets) live in top-of-file properties,
	// never deep inside coordinate arrays — so the cap's job is bounding memory
	// on those outliers.
	buf := make([]byte, maxHygieneRead)
	n, err := io.ReadFull(io.LimitReader(f, maxHygieneRead), buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return ""
	}
	content := buf[:n]

	for _, p := range hygienePatterns {
		if p.re.Match(content) {
			rel, rerr := filepath.Rel(root, path)
			if rerr != nil {
				rel = path
			}
			return rel + ": matched " + p.name
		}
	}
	return ""
}
