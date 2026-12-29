package export

import (
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"html"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jcrussell/solvent-streets/internal/goldentest"
)

// TestLibsMatchPackageLock: each lib's version is the one package-lock.json
// resolves, and it has a hash, so a Dependabot bump of package.json fails
// here until `npm ci && go generate ./internal/export` updates libs_gen.go.
func TestLibsMatchPackageLock(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(goldentest.RepoRoot(t), "package-lock.json"))
	if err != nil {
		t.Fatal(err)
	}
	var lock struct {
		Packages map[string]struct {
			Version string `json:"version"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(raw, &lock); err != nil {
		t.Fatal(err)
	}
	for _, l := range libs {
		if got := lock.Packages["node_modules/"+l.Pkg].Version; got != l.Version {
			t.Errorf("%s: libs_gen.go pins %q, package-lock.json has %q; run 'npm ci && go generate ./internal/export'", l.Pkg, l.Version, got)
		}
		if l.Integrity == "" {
			t.Errorf("%s/%s: libs_gen.go pins no hash; run 'npm ci && go generate ./internal/export'", l.Pkg, l.Dist)
		}
	}
}

// TestLibsIntegrity: each lib's SRI hash is that of the file npm installed,
// which is the file the CDN serves. Skipped without node_modules.
func TestLibsIntegrity(t *testing.T) {
	root := goldentest.RepoRoot(t)
	for _, l := range libs {
		data, err := os.ReadFile(filepath.Join(root, "node_modules", l.Pkg, l.Dist))
		if os.IsNotExist(err) {
			t.Skipf("node_modules/%s missing; run 'npm ci'", l.Pkg)
		}
		if err != nil {
			t.Fatal(err)
		}
		sum := sha512.Sum384(data)
		if want := "sha384-" + base64.StdEncoding.EncodeToString(sum[:]); l.Integrity != want {
			t.Errorf("%s/%s: Integrity = %s, want %s; run 'go generate ./internal/export'", l.Pkg, l.Dist, l.Integrity, want)
		}
	}
}

// TestPageLibs: vendored, each page loads its libs from the site root by the
// names Assets writes (with their content-hash query), with no SRI; otherwise from the pinned CDN URLs with
// SRI. Play has no charts, and a page about no one city no map.
func TestPageLibs(t *testing.T) {
	files := map[string][]byte{}
	for _, name := range assetNames {
		files[name] = []byte("x")
	}
	for _, name := range vendoredFileNames() {
		files[name] = []byte("lib")
	}
	a, err := NewAssets(files)
	if err != nil {
		t.Fatal(err)
	}
	for name, parse := range map[string]func() ([]byte, error){
		"index": func() ([]byte, error) { return RenderPage(ParseIndexTemplate, TemplateData{Assets: a}) },
		"explore": func() ([]byte, error) {
			return RenderPage(ParseIndexTemplate, TemplateData{Assets: a, SitePage: &SitePages[0]})
		},
		"play": func() ([]byte, error) { return RenderPage(ParseGameTemplate, TemplateData{Assets: a}) },
	} {
		page, err := parse()
		if err != nil {
			t.Fatalf("render %s: %v", name, err)
		}
		for _, l := range libs {
			loads := strings.Contains(string(page), `"`+a.URL(l.File())+`"`)
			if want := name == "index" || l.Map == (name == "play"); loads != want {
				t.Errorf("%s vendored: loads %s = %v, want %v", name, l.File(), loads, want)
			}
			if !slices.Contains(a.Names(), l.File()) {
				t.Errorf("vendored assets do not write %s", l.File())
			}
		}
		if strings.Contains(string(page), "https://unpkg.com") || strings.Contains(string(page), "integrity=") {
			t.Errorf("%s vendored still points at a CDN", name)
		}
	}

	page, err := RenderPage(ParseIndexTemplate, TemplateData{})
	if err != nil {
		t.Fatal(err)
	}
	// html/template writes the hash's '+' as &#43;, which the browser decodes.
	unescaped := html.UnescapeString(string(page))
	for _, l := range libs {
		tag := `"` + l.URL() + `" integrity="` + l.Integrity + `" crossorigin="anonymous"`
		if !strings.Contains(unescaped, tag) {
			t.Errorf("index without vendored libs lacks %s", tag)
		}
	}
}

// TestNewAssets_LibsAllOrNone: a partial set of vendored libraries is refused,
// since a page would then load one from the root that is not there.
func TestNewAssets_LibsAllOrNone(t *testing.T) {
	files := map[string][]byte{}
	for _, name := range assetNames {
		files[name] = []byte("x")
	}
	files[vendoredFileNames()[0]] = []byte("lib")
	if _, err := NewAssets(files); err == nil {
		t.Error("NewAssets accepted a partial set of vendored libraries")
	}
	vendor := fstest.MapFS{}
	for _, name := range vendoredFileNames() {
		vendor["vendor/"+name] = &fstest.MapFile{Data: []byte("lib")}
	}
	wasm := fstest.MapFS{"wasm/pvmt.wasm": {Data: []byte("\x00asm")}, "wasm/wasm_exec.js": {Data: []byte("//")}}
	a, err := loadEmbeddedAssets(wasm, vendor)
	if err != nil || !a.Vendored() {
		t.Fatalf("loadEmbeddedAssets with vendor/: vendored=%v err=%v", a != nil && a.Vendored(), err)
	}
	// A site that carries the libraries carries their licenses.
	if !slices.Contains(a.Names(), LibLicensesFile) {
		t.Errorf("vendored asset names %v lack %s", a.Names(), LibLicensesFile)
	}
}

// TestLibsLicenses_CoverEveryLib: the license file `go generate` wrote has a
// section for each library's package. Skipped before it has run.
func TestLibsLicenses_CoverEveryLib(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(goldentest.RepoRoot(t), "internal", "export", "vendor", LibLicensesFile))
	if os.IsNotExist(err) {
		t.Skipf("%s missing; run 'npm ci && go generate ./internal/export'", LibLicensesFile)
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range libs {
		if !strings.Contains(string(data), "\n"+l.Pkg+"\n") {
			t.Errorf("%s has no section for %s; run 'go generate ./internal/export'", LibLicensesFile, l.Pkg)
		}
	}
}
