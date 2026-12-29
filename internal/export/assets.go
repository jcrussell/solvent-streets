package export

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/jcrussell/solvent-streets/internal/fsutil"
	"github.com/jcrussell/solvent-streets/internal/hint"
)

// assetNames are the browser files every generated site carries at its root,
// in the order they are written and served. The pages reference them by
// these names, so this list is the one definition `pvmt export` writes,
// `pvmt serve` routes and `pvmt check-site` verifies.
var assetNames = []string{"pvmt.wasm", "wasm_exec.js", "app.js", "game.js", "selectors.js", "table.js", "common.js",
	"common.css", "index.css", "narrow.css", "game.css", "landing.css"}

// Assets is the set of site-root browser files: the forecast WASM, the Go
// runtime shim that loads it, and the pages' JavaScript and stylesheets. Production code gets
// the embedded copies from EmbeddedAssets; tests build small fakes with
// NewAssets (exporttest.AssetFiles), so no unit test needs the real 3.5 MB
// WASM. An Assets is immutable once built.
type Assets struct {
	files    map[string][]byte
	vendored bool
	urls     map[string]string // name → URL (see URL)
}

// NewAssets builds an Assets from file name to contents. It requires the
// site-root names (assetNames), each non-empty: a missing or empty asset
// would ship a page that cannot load. The third-party libraries and their
// licenses (vendoredFileNames) are all present or all absent: with them the
// site loads the libraries from its root, without them from their CDN.
func NewAssets(files map[string][]byte) (*Assets, error) {
	var missing, unknown, libsHad []string
	for _, name := range assetNames {
		if len(files[name]) == 0 {
			missing = append(missing, name)
		}
	}
	for _, name := range vendoredFileNames() {
		if len(files[name]) > 0 {
			libsHad = append(libsHad, name)
		}
	}
	for name := range files {
		if !slices.Contains(assetNames, name) && !slices.Contains(vendoredFileNames(), name) {
			unknown = append(unknown, name)
		}
	}
	slices.Sort(unknown)
	switch {
	case len(missing) > 0:
		return nil, fmt.Errorf("site assets: missing or empty %s", strings.Join(missing, ", "))
	case len(unknown) > 0:
		return nil, fmt.Errorf("site assets: unknown %s", strings.Join(unknown, ", "))
	case len(libsHad) > 0 && len(libsHad) < len(vendoredFileNames()):
		return nil, fmt.Errorf("site assets: only some vendored libraries (%s)", strings.Join(libsHad, ", "))
	}
	a := &Assets{files: files, vendored: len(libsHad) > 0, urls: map[string]string{}}
	for _, name := range a.Names() {
		a.urls[name] = name + versionQuery(files[name])
	}
	return a, nil
}

// assetVersionLen is how many hex digits of an asset's SHA-256 its URL
// carries: enough that two builds' copies never share one.
const assetVersionLen = 12

// versionQuery is the "?v=…" naming data's contents in a URL (Assets.URL).
func versionQuery(data []byte) string {
	sum := sha256.Sum256(data)
	return "?v=" + hex.EncodeToString(sum[:])[:assetVersionLen]
}

// URL is the name a page loads the asset by, with a query naming its
// contents ("app.js?v=3f2a…"): a deploy that changes an asset changes its
// URL, so a browser holding the old copy cannot pair it with the new page.
// The file is still written and served under its bare name; static hosts
// and pvmt serve ignore the query. A name not in Names is returned as is.
func (a *Assets) URL(name string) string {
	if u, ok := a.urls[name]; ok {
		return u
	}
	return name
}

// Names returns the asset file names in write/serve order: the vendored
// libraries and their licenses last, when there are any.
func (a *Assets) Names() []string {
	names := slices.Clone(assetNames)
	if a.vendored {
		names = append(names, vendoredFileNames()...)
	}
	return names
}

// Vendored reports whether the assets carry the third-party libraries, so the
// pages load them from the site root rather than their CDN.
func (a *Assets) Vendored() bool { return a.vendored }

// Bytes returns the named asset's contents, or nil for a name not in Names.
// The slice is shared: callers must not modify it.
func (a *Assets) Bytes(name string) []byte { return a.files[name] }

// WriteTo writes every asset into dir through write (the exporter's
// manifest-keeping writer), or atomically with fsutil.WriteFile when write is
// nil.
func (a *Assets) WriteTo(dir string, write func(path string, data []byte) error) error {
	if write == nil {
		write = func(path string, data []byte) error { return fsutil.WriteFile(path, data, 0o644) }
	}
	for _, name := range a.Names() {
		if err := write(filepath.Join(dir, name), a.files[name]); err != nil {
			return fmt.Errorf("write %s: %w", name, err)
		}
	}
	return nil
}

//go:generate go run ./internal/wasmgen

// wasmFS holds the forecast WASM pair when `go generate` built it. It embeds the
// directory, not the two files, so a build without them still compiles:
// wasm/README.md is tracked, while pvmt.wasm and wasm_exec.js are generated
// and gitignored, so `go install …@version` (which builds from the module zip
// of tracked files) gets a binary without them. EmbeddedAssets reports that
// as ErrNoWasm; only export, serve and check-site need the assets.
//
//go:embed wasm
var wasmFS embed.FS

// vendorFS holds the third-party libraries (libs) when `go generate` copied
// them from node_modules; like wasm/, the directory's README is its one
// tracked file. Without them the pages load the libraries from their CDN.
//
//go:embed vendor
var vendorFS embed.FS

// app.js and game.js are the index and play pages' application JavaScript,
// extracted out of index.html.tmpl / game.html.tmpl so they can be linted
// (ESLint + tsc --checkJs) as real files; common.js (formatting, the error
// banner, fetching, the WASM loader) and selectors.js (the selector logic) are
// what both pages load first, and table.js is the index page's table. They are tracked, so unlike the WASM they are always
// embedded. The templates reference all of them as external <script src>.
//
//go:embed templates/app.js
var appJS []byte

//go:embed templates/game.js
var gameJS []byte

//go:embed templates/selectors.js
var selectorsJS []byte

//go:embed templates/table.js
var tableJS []byte

//go:embed templates/common.js
var commonJS []byte

// The stylesheets: common.css (the theme and what the pages share) loads
// first, then the page's own. narrow.css is the dashboard's below a width
// index.html.tmpl sets.
//
//go:embed templates/common.css
var commonCSS []byte

//go:embed templates/index.css
var indexCSS []byte

//go:embed templates/narrow.css
var narrowCSS []byte

//go:embed templates/game.css
var gameCSS []byte

//go:embed templates/landing.css
var landingCSS []byte

// ErrNoWasm means this binary was built without the forecast WASM, so it
// cannot write, serve or verify a site.
var ErrNoWasm = errors.New("this pvmt binary was built without the forecast WASM")

// embeddedAssets loads once: embed.FS.ReadFile copies, and pvmt.wasm is
// ~3.5 MB.
var embeddedAssets = sync.OnceValues(func() (*Assets, error) { return loadEmbeddedAssets(wasmFS, vendorFS) })

// EmbeddedAssets returns the assets compiled into this binary, or an error
// wrapping ErrNoWasm, with a remediation hint, when it has no WASM.
func EmbeddedAssets() (*Assets, error) { return embeddedAssets() }

// loadEmbeddedAssets reads the WASM pair from wasm and the vendored libraries,
// if any, from vendor (the embeds in production, fstest.MapFS in tests), and
// joins them with the always-embedded JavaScript and stylesheets.
func loadEmbeddedAssets(wasm, vendor fs.FS) (*Assets, error) {
	wasmBin, werr := fs.ReadFile(wasm, "wasm/pvmt.wasm")
	execJS, jerr := fs.ReadFile(wasm, "wasm/wasm_exec.js")
	if werr != nil || jerr != nil || len(wasmBin) == 0 || len(execJS) == 0 {
		return nil, hint.With(ErrNoWasm,
			"install a release (.deb or tarball), or build from a checkout with 'make build':\n"+
				"'go install' builds from the published module, which cannot include the\n"+
				"generated WASM; every other pvmt command works with this binary")
	}
	files := map[string][]byte{
		"pvmt.wasm":    wasmBin,
		"wasm_exec.js": execJS,
		"app.js":       appJS,
		"game.js":      gameJS,
		"selectors.js": selectorsJS,
		"table.js":     tableJS,
		"common.js":    commonJS,
		"common.css":   commonCSS,
		"index.css":    indexCSS,
		"narrow.css":   narrowCSS,
		"game.css":     gameCSS,
		"landing.css":  landingCSS,
	}
	for _, name := range vendoredFileNames() {
		if b, err := fs.ReadFile(vendor, "vendor/"+name); err == nil {
			files[name] = b
		}
	}
	return NewAssets(files)
}
