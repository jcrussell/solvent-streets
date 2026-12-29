package export

import (
	"context"
	"encoding/json"
	"html"
	"html/template"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/export/exporttest"
)

// TestAssetURL_ChangesWithContents: an asset's URL carries a hash of its
// bytes, so a deploy that changes app.js changes the URL the page loads it
// by, and a browser cannot pair the new page with its cached old copy. The
// same bytes give the same URL, so an unchanged asset stays cached.
func TestAssetURL_ChangesWithContents(t *testing.T) {
	files := exporttest.AssetFiles()
	before, err := NewAssets(files)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := NewAssets(maps.Clone(files))
	changed := maps.Clone(files)
	changed["app.js"] = append([]byte("// a new release\n"), files["app.js"]...)
	after, err := NewAssets(changed)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range before.Names() {
		if !regexp.MustCompile(`^` + regexp.QuoteMeta(name) + `\?v=[0-9a-f]{12}$`).MatchString(before.URL(name)) {
			t.Errorf("URL(%q) = %q, want %s?v=<12 hex digits>", name, before.URL(name), name)
		}
		if before.URL(name) != again.URL(name) {
			t.Errorf("the same %s gave two URLs: %q, %q", name, before.URL(name), again.URL(name))
		}
	}
	if before.URL("app.js") == after.URL("app.js") {
		t.Errorf("a changed app.js kept its URL %q", before.URL("app.js"))
	}
	if before.URL("game.js") != after.URL("game.js") {
		t.Errorf("an unchanged game.js changed URL: %q → %q", before.URL("game.js"), after.URL("game.js"))
	}
}

// TestPages_LoadAssetsByContentURL: both pages load every local script by
// its content-hashed URL, and PVMT_CONFIG.assets gives common.js the URLs of
// the WASM and its loader, which it fetches itself.
func TestPages_LoadAssetsByContentURL(t *testing.T) {
	a := testAssets(t)
	td := TemplateData{Assets: a}
	for name, parse := range map[string]func() (*template.Template, error){
		IndexFileName: ParseIndexTemplate,
		PlayFileName:  ParseGameTemplate,
	} {
		page, err := RenderPage(parse, td)
		if err != nil {
			t.Fatalf("render %s: %v", name, err)
		}
		n := 0
		for _, m := range localAssetRe.FindAllStringSubmatch(string(page), -1) {
			src := html.UnescapeString(m[1])
			if strings.HasPrefix(src, "https://") {
				continue
			}
			n++
			bare, _, _ := strings.Cut(src, "?")
			if src != a.URL(bare) {
				t.Errorf("%s loads %q, want %q", name, src, a.URL(bare))
			}
		}
		if n == 0 {
			t.Errorf("%s loads no local script", name)
		}
	}
	for page, cfgJSON := range map[string]template.JS{IndexFileName: td.IndexConfigJSON(), PlayFileName: td.GameConfigJSON()} {
		var cfg struct {
			Assets map[string]string `json:"assets"`
		}
		if err := json.Unmarshal([]byte(cfgJSON), &cfg); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"pvmt.wasm", "wasm_exec.js"} {
			if cfg.Assets[name] != a.URL(name) {
				t.Errorf("%s PVMT_CONFIG.assets[%q] = %q, want %q", page, name, cfg.Assets[name], a.URL(name))
			}
		}
	}
}

// TestPages_DescribeThemselves: every page has a title, a description and
// the Open Graph title and description a link preview shows, and the site
// icon, inline so it costs no request.
func TestPages_DescribeThemselves(t *testing.T) {
	td := TemplateData{Name: "Solo City"}
	for name, parse := range map[string]func() (*template.Template, error){
		IndexFileName:    ParseIndexTemplate,
		PlayFileName:     ParseGameTemplate,
		NotFoundFileName: ParseNotFoundTemplate,
	} {
		page, err := RenderPage(parse, td)
		if err != nil {
			t.Fatalf("render %s: %v", name, err)
		}
		text := html.UnescapeString(string(page))
		for _, want := range []*regexp.Regexp{
			regexp.MustCompile(`<title>Solvent Streets — [^<]+</title>`),
			regexp.MustCompile(`<meta name="description" content="[^"]{40,}">`),
			regexp.MustCompile(`<meta property="og:title" content="Solvent Streets — [^"]+">`),
			regexp.MustCompile(`<meta property="og:description" content="[^"]{40,}">`),
			regexp.MustCompile(`<link rel="icon" href="data:image/svg\+xml,`),
		} {
			if !want.MatchString(text) {
				t.Errorf("%s lacks %s", name, want)
			}
		}
	}
	if d := td.IndexMeta().Description; !strings.Contains(d, "Solo City") {
		t.Errorf("a one-city dashboard's description %q does not name the city", d)
	}
	multi := TemplateData{Cities: []CityInfo{{Slug: "a", Name: "A"}, {Slug: "b", Name: "B"}}}
	m := multi.IndexMeta()
	if !strings.Contains(m.Description, "2 cities") || !strings.Contains(m.PreviewTitle, "2 cities") || strings.Contains(m.Description+m.PreviewTitle, "A’s") {
		t.Errorf("a multi-city dashboard's preview %+v should count its cities, not name the first", m)
	}
	page, err := RenderPage(ParseIndexTemplate, multi)
	if err != nil {
		t.Fatal(err)
	}
	if want := `<meta property="og:title" content="` + m.PreviewTitle + `">`; !strings.Contains(html.UnescapeString(string(page)), want) {
		t.Errorf("a multi-city dashboard lacks %s", want)
	}
}

// TestRun_WritesNotFoundPage: a static host serves 404.html for a path the
// site does not have; the export writes it, and it leads back to the
// dashboard.
func TestRun_WritesNotFoundPage(t *testing.T) {
	cfg := &config.Config{}
	entry := roadEntry(t, cfg, "Solo City", "solo-city", exportBoundaryA)
	dir := t.TempDir()
	if err := New([]CityEntry{entry}, cfg, dir, "metric", testAssets(t)).Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	page, err := os.ReadFile(filepath.Join(dir, NotFoundFileName))
	if err != nil {
		t.Fatalf("read %s: %v", NotFoundFileName, err)
	}
	if !strings.Contains(string(page), "Page not found") || !strings.Contains(string(page), `href="index.html"`) {
		t.Errorf("%s does not say the page is missing and link to the dashboard:\n%s", NotFoundFileName, page)
	}
}

// TestPages_BelowTheRoot: a page in a folder reaches every file of the site by
// the way back to the root, in its markup and in its scripts' config.
func TestPages_BelowTheRoot(t *testing.T) {
	td := citySelectFixture("")
	td.Root, td.Assets = "../../", testAssets(t)
	for name, parse := range map[string]func() (*template.Template, error){IndexFileName: ParseIndexTemplate, PlayFileName: ParseGameTemplate} {
		page, err := RenderPage(parse, td)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range localAssetRe.FindAllStringSubmatch(string(page), -1) {
			if src := m[1]; !strings.HasPrefix(src, "../../") && !strings.HasPrefix(src, "https://") {
				t.Errorf("%s loads %s, which is not at the site root", name, src)
			}
		}
	}
	for name, js := range map[string]template.JS{IndexFileName: td.IndexConfigJSON(), PlayFileName: td.GameConfigJSON()} {
		var cfg struct {
			Root   string            `json:"root"`
			Assets map[string]string `json:"assets"`
		}
		if err := json.Unmarshal([]byte(js), &cfg); err != nil {
			t.Fatal(err)
		}
		if cfg.Root != td.Root || !strings.HasPrefix(cfg.Assets["pvmt.wasm"], td.Root) {
			t.Errorf("%s: root %q, assets %v; want both under %q", name, cfg.Root, cfg.Assets, td.Root)
		}
	}
}
