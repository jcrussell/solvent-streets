package export

import (
	"path/filepath"
	"strings"
)

// The files and folders of a generated site. `pvmt export` writes this
// layout, `pvmt serve` routes it, and `pvmt check-site` audits it, all by
// these names.
const (
	// IndexFileName is the file each page is, in the page's own folder: a
	// page's address is that folder, with a trailing slash (PagePaths).
	IndexFileName = "index.html"
	// NotFoundFileName is the page a static host serves for a path the site
	// does not have.
	NotFoundFileName = "404.html"
	// NojekyllFileName is the empty marker that stops GitHub Pages running
	// the site through Jekyll.
	NojekyllFileName = ".nojekyll"
	// SitemapFileName lists the site's pages for a search engine. Only a site
	// that knows its own address (export.site_url) has one.
	SitemapFileName = "sitemap.xml"
	// CitiesFileName lists a multi-city site's cities (CityInfos).
	CitiesFileName = "cities.json"
	// DataDirName holds one city's data files, in the city's folder
	// (CityPath).
	DataDirName   = "data"
	CitiesDirName = "cities"
	// playPath is a city's Play page, under the city's folder.
	playPath = "play/"
)

// CityPath is a city's folder, relative to the site root: its page is there,
// its Play page in play/ and its files in data/. A single-city site keeps its
// city at the root, which the empty slug names.
func CityPath(slug string) string {
	if slug == "" {
		return ""
	}
	return CitiesDirName + "/" + slug + "/"
}

// PlayPath is a city's Play page, relative to the site root.
func PlayPath(slug string) string { return CityPath(slug) + playPath }

// SitePage is a page about every city, or about the site: a multi-city site
// has these beside its landing page and its cities.
type SitePage struct {
	// Name is the page's folder at the site root, its ?tab= name on a
	// single-city site, and its section's element id without -tab.
	Name string
	// Title is the page's name for a reader, and Description what a link
	// preview says of it.
	Title       string
	Description string
}

// Path is the page's address, relative to the site root.
func (p SitePage) Path() string { return p.Name + "/" }

// SitePages lists the pages of a multi-city site that are about no one city.
var SitePages = []SitePage{
	{"explore", "Explore", "Every city in one table: its street budget, what holding its streets steady would take, and how much pavement it keeps up."},
	{"compare", "Compare", "Cities side by side: their street budgets, their pavement and where their streets are headed."},
	{"totals", "Totals", "Every city’s streets, parking and sidewalks summed into one network, and what keeping it in repair would take."},
	{"about", "About", "How Solvent Streets works out what a city’s streets cost to keep, and what the figures can and cannot say."},
}

// PagePaths are the addresses, relative to the site root, of every page of a
// site listing cities: each a folder with a trailing slash holding an
// IndexFileName, the root "". No cities makes a single-city site, the city's
// page and its Play page.
func PagePaths(cities []CityInfo) []string {
	if len(cities) == 0 {
		return []string{CityPath(""), PlayPath("")}
	}
	paths := make([]string, 0, 1+len(SitePages)+2*len(cities))
	paths = append(paths, "")
	for _, p := range SitePages {
		paths = append(paths, p.Path())
	}
	for _, c := range cities {
		paths = append(paths, CityPath(c.Slug), PlayPath(c.Slug))
	}
	return paths
}

// rootOf is the relative path from the page at path back to the site root.
func rootOf(path string) string { return strings.Repeat("../", strings.Count(path, "/")) }

// SiteRootFiles are the files every site root carries: its first page, the
// 404 page, the .nojekyll marker and the browser assets. A site from a binary
// that vendored the third-party libraries (Assets.Vendored) also carries those.
func SiteRootFiles() []string {
	return append([]string{IndexFileName, NotFoundFileName, NojekyllFileName}, assetNames...)
}

// CityDataDir is where a multi-city site under root keeps slug's data files.
func CityDataDir(root, slug string) string {
	return filepath.Join(root, CitiesDirName, slug, DataDirName)
}

// A static export leaves a data file out when the city has nothing to put in
// it, and the page treats the missing file as empty. The live server answers
// every data file, so for those cities it serves the documents below: what
// each builder's output looks like with nothing in it.

// EmptyHexGrid is hexgrid.geojson for a city with no per-hex results. It
// carries the file version: the page refuses a hex grid whose version it does
// not recognize, which would turn "no hex stats yet" into a failed city load.
func EmptyHexGrid() map[string]any {
	return map[string]any{"type": "FeatureCollection", "v": HexGridFileVersion, "features": []any{}}
}

// EmptyBoundary is boundary.geojson for a city with no boundary stored.
func EmptyBoundary() map[string]any {
	return map[string]any{"type": "FeatureCollection", "features": []any{}}
}

// EmptyHexMetrics is hex-metrics.json for a city with no metric rows.
func EmptyHexMetrics() HexMetricsJSON {
	return HexMetricsJSON{V: HexMetricsFileVersion, Metrics: map[string]MetricJSON{}}
}
