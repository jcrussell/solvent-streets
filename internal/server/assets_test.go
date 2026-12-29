package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/export"
	"github.com/jcrussell/solvent-streets/internal/export/exporttest"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"
)

// testAssets is the fake asset set server tests serve, so none of them needs
// `go generate ./internal/export` (the real embedded assets are exercised in
// integration/).
func testAssets(t *testing.T) *export.Assets {
	t.Helper()
	return newAssets(t, exporttest.AssetFiles())
}

// vendoredAssets is testAssets with the third-party libraries a binary built
// with node_modules carries, so the server serves them from the site root.
func vendoredAssets(t *testing.T) *export.Assets {
	t.Helper()
	files := exporttest.AssetFiles()
	files["maplibre-gl.css"] = []byte("/* fake maplibre-gl.css */\n")
	files["maplibre-gl.js"] = []byte("// fake maplibre-gl.js\n")
	files["chart.umd.js"] = []byte("// fake chart.umd.js\n")
	files[export.LibLicensesFile] = []byte("fake licenses\n")
	return newAssets(t, files)
}

func newAssets(t *testing.T, files map[string][]byte) *export.Assets {
	t.Helper()
	a, err := export.NewAssets(files)
	if err != nil {
		t.Fatalf("NewAssets: %v", err)
	}
	return a
}

// TestAssets_ServedAtSiteRoot pins that the server routes every site-root
// asset — the same list `pvmt export` writes — through the real handler,
// with the bytes it was given, the right Content-Type, and the same
// Cache-Control as the JSON endpoints so browsers stop re-downloading the
// immutable-per-binary assets on every page load.
func TestAssets_ServedAtSiteRoot(t *testing.T) {
	ios, _, _, _ := iostreams.Test()
	assets := vendoredAssets(t)
	h := New(nil, "127.0.0.1", 0, ios, assets).handler()

	// Exact types: the server sends nosniff, so a browser drops a stylesheet
	// served as a script.
	wantType := map[string]string{
		"pvmt.wasm":            "application/wasm",
		"wasm_exec.js":         "application/javascript",
		"app.js":               "application/javascript",
		"game.js":              "application/javascript",
		"selectors.js":         "application/javascript",
		"table.js":             "application/javascript",
		"common.js":            "application/javascript",
		"common.css":           "text/css; charset=utf-8",
		"index.css":            "text/css; charset=utf-8",
		"narrow.css":           "text/css; charset=utf-8",
		"game.css":             "text/css; charset=utf-8",
		"maplibre-gl.css":      "text/css; charset=utf-8",
		"maplibre-gl.js":       "application/javascript",
		"chart.umd.js":         "application/javascript",
		export.LibLicensesFile: "text/plain; charset=utf-8",
	}
	if len(assets.Names()) != len(wantType) {
		t.Fatalf("asset names = %v; update wantType", assets.Names())
	}
	// The pages load each asset by its content-hashed URL (Assets.URL); the
	// query names the contents, not another file.
	for _, name := range assets.Names() {
		for _, path := range []string{"/" + name, "/" + assets.URL(name)} {
			t.Run(path, func(t *testing.T) {
				req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil)
				w := httptest.NewRecorder()
				h.ServeHTTP(w, req)

				if w.Code != http.StatusOK {
					t.Fatalf("GET %s = %d, want 200", path, w.Code)
				}
				if got := w.Body.String(); got != string(assets.Bytes(name)) {
					t.Errorf("body = %q; want the asset bytes %q", got, assets.Bytes(name))
				}
				if got := w.Header().Get("Content-Type"); got != wantType[name] {
					t.Errorf("Content-Type = %q, want %q", got, wantType[name])
				}
				if got := w.Header().Get("Cache-Control"); got != "public, max-age=300" {
					t.Errorf("Cache-Control = %q, want %q", got, "public, max-age=300")
				}
			})
		}
	}
}
