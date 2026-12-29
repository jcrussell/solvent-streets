package checksite

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/export"
)

// checkStructure verifies the site root carries its shared assets and every
// example carries every page of its site and each city's data files.
func (r *runner) checkStructure(s *site) {
	// Every file the exporter writes at a site root, alongside the city data.
	for _, name := range export.SiteRootFiles() {
		if fileExists(filepath.Join(s.dir, name)) {
			r.passf(chkStructure, "site root has %s", name)
		} else {
			r.failf(chkStructure, "site root is missing %s", name)
		}
	}

	if len(s.examples) == 0 {
		r.failf(chkStructure, "no exports found under %s (expected at least one)", s.dir)
		return
	}

	// The site root classified as the sole example, yet child directories also
	// look like exports — the audit is only covering the root and silently
	// skipping those children. Flag it rather than passing vacuously.
	if len(s.shadowed) > 0 {
		r.warnf(chkStructure, "site root is an export but also has example subdirectories that were skipped: %s",
			strings.Join(s.shadowed, ", "))
	}

	for _, ex := range s.examples {
		r.checkExampleStructure(ex)
	}
}

func (r *runner) checkExampleStructure(ex example) {
	r.checkPages(ex)
	if ex.dataDir != "" {
		r.checkDataDir(ex.slug, ex.dataDir)
		return
	}
	// Multi-city.
	// The city list, as data and as the pages load it, and the Compare/Totals
	// rollup; without that those tabs fall back to fetching four files per city.
	for _, name := range []string{export.CitiesFileName, export.SiteDataFileName, export.CompareFileName} {
		if fileExists(filepath.Join(ex.dir, name)) {
			r.passf(chkStructure, "%s has %s", ex.slug, name)
		} else {
			r.failf(chkStructure, "%s is missing %s", ex.slug, name)
		}
	}
	if len(ex.cities) == 0 {
		r.failf(chkStructure, "%s has a cities/ dir with no city subdirectories", ex.slug)
	}
	for _, c := range ex.cities {
		r.checkDataDir(ex.slug+"/"+c.slug, c.dataDir)
	}
}

// checkPages confirms the example has a page at each of its addresses
// (examplePages).
func (r *runner) checkPages(ex example) {
	pages := examplePages(ex)
	var missing []string
	for _, page := range pages {
		if !fileExists(filepath.Join(ex.dir, filepath.FromSlash(page))) {
			missing = append(missing, page)
		}
	}
	if len(missing) > 0 {
		r.failf(chkStructure, "%s is missing page(s): %s", ex.slug, strings.Join(missing, ", "))
		return
	}
	r.passf(chkStructure, "%s has all %d pages", ex.slug, len(pages))
}

// examplePages are the example's page files, relative to it with forward
// slashes: those of a site listing the cities its cities.json does, or the
// ones it has a folder for when that file cannot be read.
func examplePages(ex example) []string {
	var cities []export.CityInfo
	if ex.dataDir == "" {
		data, err := os.ReadFile(filepath.Join(ex.dir, export.CitiesFileName))
		if err == nil {
			err = json.Unmarshal(data, &cities)
		}
		if err != nil {
			cities = nil
			for _, c := range ex.cities {
				cities = append(cities, export.CityInfo{Slug: c.slug})
			}
		}
	}
	pages := export.PagePaths(cities)
	for i, path := range pages {
		pages[i] = path + export.IndexFileName
	}
	return pages
}

// checkDataDir confirms a data directory holds exactly the expected files:
// every name in export.DataFileNames (a missing one FAILs), optionally any of
// export.OptionalDataFileNames (neither missing nor extra), and reports any
// other file as a WARN.
func (r *runner) checkDataDir(label, dataDir string) {
	present := make(map[string]bool)
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		r.failf(chkStructure, "%s: cannot read data dir %q: %v", label, dataDir, err)
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			present[e.Name()] = true
		}
	}

	expected := make(map[string]bool, len(export.DataFileNames)+len(export.OptionalDataFileNames))
	var missing []string
	for _, name := range export.DataFileNames {
		expected[name] = true
		if !present[name] {
			missing = append(missing, name)
		}
	}
	for _, name := range export.OptionalDataFileNames {
		expected[name] = true
	}
	var extra []string
	for name := range present {
		if !expected[name] {
			extra = append(extra, name)
		}
	}
	slices.Sort(missing)
	slices.Sort(extra)

	if len(missing) == 0 {
		r.passf(chkStructure, "%s has all %d data files", label, len(export.DataFileNames))
	} else {
		r.failf(chkStructure, "%s is missing data file(s): %s", label, strings.Join(missing, ", "))
	}
	if len(extra) > 0 {
		r.warnf(chkStructure, "%s has unexpected data file(s): %s", label, strings.Join(extra, ", "))
	}
}

// refAttrRe captures the value of an href= or src= attribute, single or double
// quoted. checkReferences filters the captures down to local addresses.
var refAttrRe = regexp.MustCompile(`(?:href|src)\s*=\s*["']([^"']+)["']`)

// checkReferences scans every page for the local files and pages it links and
// fails when one is not on disk.
func (r *runner) checkReferences(s *site) {
	for _, ex := range s.examples {
		r.checkExampleReferences(ex)
		r.checkSitemap(ex)
	}
}

// checkSitemap fails when the example's sitemap, if it has one, lists a page
// that is not on disk. Its first entry is the site's first page, which the
// others' addresses are under.
func (r *runner) checkSitemap(ex example) {
	data, err := os.ReadFile(filepath.Join(ex.dir, export.SitemapFileName))
	if errors.Is(err, fs.ErrNotExist) {
		return // the site does not know its own address
	}
	var doc struct {
		Pages []string `xml:"url>loc"`
	}
	if err == nil {
		err = xml.Unmarshal(data, &doc)
	}
	if err != nil || len(doc.Pages) == 0 {
		r.failf(chkReferences, "%s: cannot read any page from %s: %v", ex.slug, export.SitemapFileName, err)
		return
	}
	var missing []string
	for _, loc := range doc.Pages {
		page, under := strings.CutPrefix(loc, doc.Pages[0])
		if !under || !fileExists(filepath.Join(ex.dir, filepath.FromSlash(page), export.IndexFileName)) {
			missing = append(missing, loc)
		}
	}
	if len(missing) > 0 {
		r.failf(chkReferences, "%s/%s lists missing page(s): %s", ex.slug, export.SitemapFileName, strings.Join(missing, ", "))
		return
	}
	r.passf(chkReferences, "%s: %d page(s) in %s are on disk", ex.slug, len(doc.Pages), export.SitemapFileName)
}

func (r *runner) checkExampleReferences(ex example) {
	pages := examplePages(ex)
	refs := refChecker{exists: map[string]bool{}}
	broken := false
	for _, page := range pages {
		dangling, err := refs.dangling(filepath.Join(ex.dir, filepath.FromSlash(page)))
		switch {
		case errors.Is(err, fs.ErrNotExist): // checkPages names it
		case err != nil:
			r.failf(chkReferences, "%s: cannot read %s: %v", ex.slug, page, err)
			broken = true
		case len(dangling) > 0:
			r.failf(chkReferences, "%s/%s links missing file(s): %s", ex.slug, page, strings.Join(dangling, ", "))
			broken = true
		}
	}
	if !broken {
		r.passf(chkReferences, "%s: %d local link(s) in %d page(s) resolve", ex.slug, refs.checked, len(pages))
	}
}

// refChecker resolves pages' references, asking the disk about each file once:
// a site's many thousand links lead to the same few hundred.
type refChecker struct {
	exists  map[string]bool
	checked int
}

// dangling lists the references of the page at path to files not on disk, each
// once.
func (c *refChecker) dangling(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, m := range refAttrRe.FindAllStringSubmatch(string(data), -1) {
		target, ok := localRef(filepath.Dir(path), m[1])
		if !ok {
			continue
		}
		c.checked++
		if _, seen := c.exists[target]; !seen {
			c.exists[target] = fileExists(target)
		}
		if !c.exists[target] && !slices.Contains(out, m[1]) {
			out = append(out, m[1])
		}
	}
	return out, nil
}

// localRef is the file that ref, found in a page in dir, names: a folder's
// address names its IndexFileName. ok is false for a ref that leaves the site
// (any URL with a scheme or host) or stays on the page (a fragment).
func localRef(dir, ref string) (target string, ok bool) {
	// A reference can come from a JS string literal (script.src =
	// '..\/wasm_exec.js'), where the slash is escaped.
	u, err := url.Parse(strings.ReplaceAll(strings.TrimSpace(ref), `\/`, "/"))
	if err != nil || u.Scheme != "" || u.Host != "" || u.Path == "" {
		return "", false
	}
	target = filepath.Join(dir, filepath.FromSlash(u.Path))
	if strings.HasSuffix(u.Path, "/") || isDir(target) {
		target = filepath.Join(target, export.IndexFileName)
	}
	return target, true
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}
