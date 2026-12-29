package export

import (
	"path"
	"slices"
)

//go:generate go run ./internal/libsgen

// Lib is a third-party browser library the pages load: a file from an npm
// package's dist directory. A binary built with node_modules present embeds
// the file (`go generate`, which `make build` runs, copies it into vendor/)
// and the site serves it from its own root, so the site loads without
// reaching a CDN; a binary built without it points the pages at the CDN
// copy, pinned by Integrity (subresource integrity).
//
// Version and Integrity come from libs_gen.go, which `go generate` writes
// from node_modules. Version must equal package-lock.json's
// (TestLibsMatchPackageLock), so a Dependabot bump fails the tests until
// `npm ci && go generate ./internal/export` updates the pins.
type Lib struct {
	Pkg     string // npm package name
	Version string // exact version, as installed from package-lock.json
	Dist    string // file path within the package
	// CDN is the base URL the package is served from, ending in "/";
	// the file's URL is CDN + Pkg@Version + "/" + Dist.
	CDN string
	// Integrity is the file's SRI hash ("sha384-<base64>").
	Integrity string
	// Map marks a lib that draws the map. Play loads only those, a page about
	// no one city only the others, and a city's page every lib.
	Map bool
}

// libs are the pages' third-party libraries, in load order: a stylesheet
// before the scripts that use it.
var libs = pinned([]Lib{
	{Pkg: "maplibre-gl", Dist: "dist/maplibre-gl.css", CDN: "https://unpkg.com/", Map: true},
	{Pkg: "maplibre-gl", Dist: "dist/maplibre-gl.js", CDN: "https://unpkg.com/", Map: true},
	{Pkg: "chart.js", Dist: "dist/chart.umd.js", CDN: "https://cdn.jsdelivr.net/npm/"},
})

// pinned sets each lib's Version and Integrity from libs_gen.go.
func pinned(ls []Lib) []Lib {
	for i, l := range ls {
		ls[i].Version = libVersions[l.Pkg]
		ls[i].Integrity = libIntegrity[l.Pkg+"/"+l.Dist]
	}
	return ls
}

// Libs is the pages' third-party libraries, in load order, for libsgen.
func Libs() []Lib { return slices.Clone(libs) }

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
// library in libs, which `go generate` writes beside them: a binary and a
// site that carry the libraries carry their licenses.
const LibLicensesFile = "THIRD-PARTY-LICENSES.txt"

// vendoredFileNames are the files `go generate` writes, all embedded or none:
// the libs in load order, then their licenses.
func vendoredFileNames() []string {
	out := make([]string, 0, len(libs)+1)
	for _, l := range libs {
		out = append(out, l.File())
	}
	return append(out, LibLicensesFile)
}

// pageLibs is the tags for those of libs that load picks: from the site root,
// by their content-hashed URLs, when d.Assets carries them, else from the CDN.
func (d TemplateData) pageLibs(load func(Lib) bool) []LibTag {
	var out []LibTag
	for _, l := range libs {
		if !load(l) {
			continue
		}
		tag := LibTag{Src: l.URL(), Integrity: l.Integrity, Style: path.Ext(l.Dist) == ".css"}
		if d.Assets != nil && d.Assets.Vendored() {
			tag.Src, tag.Integrity = d.AssetURL(l.File()), ""
		}
		out = append(out, tag)
	}
	return out
}
