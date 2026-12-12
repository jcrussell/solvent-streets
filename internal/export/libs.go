package export

import "path"

// Lib is a third-party browser library the pages load: a file from an npm
// package's dist directory. A binary built with node_modules present embeds
// the file (`make vendor`) and the site serves it from its own root, so the
// site loads without reaching a CDN; a binary built without it points the
// pages at the CDN copy, pinned by Integrity (subresource integrity).
//
// Version must equal package.json's pin (TestLibsMatchPackageLock), so a
// Dependabot bump of package.json fails the tests until this table, and its
// hashes, are updated (node scripts/sync-libs.mjs).
type Lib struct {
	Pkg     string // npm package name
	Version string // exact version, as pinned in package.json
	Dist    string // file path within the package
	// CDN is the base URL the package is served from, ending in "/";
	// the file's URL is CDN + Pkg@Version + "/" + Dist.
	CDN string
	// Integrity is the file's SRI hash ("sha384-<base64>").
	Integrity string
	// Game is whether the play page loads it too (the index loads every lib).
	Game bool
}

const (
	maplibreVersion = "5.24.1"
	chartVersion    = "4.6.3"
)

// libs are the pages' third-party libraries, in load order: a stylesheet
// before the scripts that use it.
var libs = []Lib{
	{
		Pkg: "maplibre-gl", Version: maplibreVersion, Dist: "dist/maplibre-gl.css",
		CDN: "https://unpkg.com/", Game: true,
		Integrity: "sha384-uTttxo/aOKbdE5RlD/SPzSDoDmNvGlUYPjONi2MN/b7c9HPSvW07OIuyP7uL6jxK",
	},
	{
		Pkg: "maplibre-gl", Version: maplibreVersion, Dist: "dist/maplibre-gl.js",
		CDN: "https://unpkg.com/", Game: true,
		Integrity: "sha384-nXMl9YiLoSG5KBPTFgvxVuIqQQcqIvo0bFrvoEaGJC6r7IibIzF1S36Zbf/sKBtL",
	},
	{
		Pkg: "chart.js", Version: chartVersion, Dist: "dist/chart.umd.js",
		CDN:       "https://cdn.jsdelivr.net/npm/",
		Integrity: "sha384-TX/f1lZ1ZdNiOfK82U+1WdqZ2ROz/gZ1YoyFc8Dpf0ufPTgbFQHjAG1Ef1U5hGGo",
	},
}

// File is the lib's site-root file name, the dist file's base name.
func (l Lib) File() string { return path.Base(l.Dist) }

// URL is the lib's CDN URL.
func (l Lib) URL() string { return l.CDN + l.Pkg + "@" + l.Version + "/" + l.Dist }

// CDNFallbackNote is the warning export and serve print when the binary has
// no vendored libraries, so the site needs a CDN to draw its map and charts.
const CDNFallbackNote = "this pvmt was built without node_modules, so the site loads maplibre-gl and " +
	"chart.js from their CDN; run 'npm ci && make build' to serve them from the site"

// LibTag is one <script> or <link rel="stylesheet"> a page renders for a lib.
type LibTag struct {
	Src       string
	Integrity string // empty for a site-root copy, which needs no SRI
	Style     bool
}

// LibLicensesFile is the site-root file with the license text of every
// library in libs, which `make vendor` writes beside them: a binary and a
// site that carry the libraries carry their licenses.
const LibLicensesFile = "THIRD-PARTY-LICENSES.txt"

// vendoredFileNames are the files `make vendor` writes, all embedded or none:
// the libs in load order, then their licenses.
func vendoredFileNames() []string {
	out := make([]string, 0, len(libs)+1)
	for _, l := range libs {
		out = append(out, l.File())
	}
	return append(out, LibLicensesFile)
}

// pageLibs is the tags for the libs a page loads: from the site root, by
// their content-hashed URLs, when assets carries them, else from the CDN.
func pageLibs(game bool, assets *Assets) []LibTag {
	var out []LibTag
	for _, l := range libs {
		if game && !l.Game {
			continue
		}
		tag := LibTag{Src: l.URL(), Integrity: l.Integrity, Style: path.Ext(l.Dist) == ".css"}
		if assets != nil && assets.Vendored() {
			tag.Src, tag.Integrity = assets.URL(l.File()), ""
		}
		out = append(out, tag)
	}
	return out
}
