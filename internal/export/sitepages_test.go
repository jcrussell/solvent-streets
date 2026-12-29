package export

import (
	"context"
	"encoding/json"
	"html"
	"html/template"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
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

// sitePages renders every page of a site, by address (PagePaths).
func sitePages(t *testing.T, cfg *config.Config, cities []CityInfo) map[string]string {
	t.Helper()
	site, err := NewSite(cfg, cities, SiteOptions{UnitSystem: "imperial", Assets: testAssets(t)})
	if err != nil {
		t.Fatal(err)
	}
	pages := map[string]string{}
	keep := func(path string, page []byte, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("render %q: %v", path, err)
		}
		pages[path] = string(page)
	}
	city := func(c CityInfo) {
		tipping := 3
		docs := CityDocs{Meta: MetaJSON{Name: c.Name, City: c.Slug, Center: c.Center},
			Forecasts: []ForecastExport{{ResourceType: "roads", BreakEvenBudget: 2e6, CurrentBudget: 1e6, TippingPointYear: &tipping}}}
		page, err := site.CityPage(docs)
		keep(CityPath(c.Slug), page, err)
		page, err = site.PlayPage(docs)
		keep(PlayPath(c.Slug), page, err)
	}
	if len(cities) == 0 {
		city(CityInfo{Name: "Solo City"})
	} else {
		page, err := site.Landing()
		keep("", page, err)
		for _, p := range SitePages {
			page, err := site.SitePage(p)
			keep(p.Path(), page, err)
		}
		for _, c := range cities {
			city(c)
		}
	}
	if want := PagePaths(cities); len(pages) != len(want) {
		t.Fatalf("rendered %d pages, want the %d of PagePaths", len(pages), len(want))
	}
	return pages
}

// sitePage is the one of SitePages called name.
func sitePage(name string) *SitePage {
	return &SitePages[slices.IndexFunc(SitePages, func(p SitePage) bool { return p.Name == name })]
}

// bothSites are the two kinds of site, a multi-city one and a single city's.
func bothSites() map[string][]CityInfo {
	return map[string][]CityInfo{"multi-city": citySelectFixture().Cities, "single-city": nil}
}

// linkRe matches the address of everything a page links or loads.
var linkRe = regexp.MustCompile(` (?:href|src)="([^"]*)"`)

// TestPages_LinksResolve: from its own address, every relative link of every
// page reaches a page or file the site has, and names a page by its one
// address: the folder, never index.html. One to a section names a heading
// that page has.
func TestPages_LinksResolve(t *testing.T) {
	for name, cities := range bothSites() {
		t.Run(name, func(t *testing.T) {
			has := map[string]bool{SiteDataFileName: len(cities) > 0}
			for _, p := range PagePaths(cities) {
				has[p] = true
			}
			for _, f := range testAssets(t).Names() {
				has[f] = true
			}
			pages := sitePages(t, &config.Config{}, cities)
			for path, page := range pages {
				base := &url.URL{Scheme: "https", Host: "example.test", Path: "/mount/" + path}
				for _, m := range linkRe.FindAllStringSubmatch(page, -1) {
					ref, err := url.Parse(html.UnescapeString(m[1]))
					if err != nil {
						t.Fatalf("%q links %q: %v", path, m[1], err)
					}
					if ref.IsAbs() {
						continue
					}
					to, ok := strings.CutPrefix(base.ResolveReference(ref).Path, "/mount/")
					if !ok || !has[to] {
						t.Errorf("page %q links %q, which is not in the site", path, m[1])
					}
					if ref.Fragment != "" && !strings.Contains(pages[to], `id="`+ref.Fragment+`"`) {
						t.Errorf("page %q links %q, a section that page does not have", path, m[1])
					}
				}
			}
		})
	}
}

// TestPages_LoadAssetsByContentURL: every page loads the local scripts and
// styles by their content-hashed URLs from the site root, and
// PVMT_CONFIG gives common.js the way there and the URLs of the WASM and its
// loader, which it fetches itself.
func TestPages_LoadAssetsByContentURL(t *testing.T) {
	a := testAssets(t)
	for path, page := range sitePages(t, &config.Config{}, citySelectFixture().Cities) {
		n := 0
		for _, m := range localAssetRe.FindAllStringSubmatch(page, -1) {
			src := html.UnescapeString(m[1])
			bare, _, _ := strings.Cut(strings.TrimPrefix(src, rootOf(path)), "?")
			if strings.HasPrefix(src, "https://") || bare == SiteDataFileName {
				continue
			}
			n++
			if want := rootOf(path) + a.URL(bare); src != want {
				t.Errorf("%q loads %q, want %q", path, src, want)
			}
		}
		if n == 0 {
			t.Errorf("%q loads no local file", path)
		}
	}
	td := citySelectFixture()
	td.Path, td.Assets = CityPath("oakland"), a
	for name, js := range map[string]template.JS{"dashboard": td.IndexConfigJSON(), "play": td.GameConfigJSON()} {
		var cfg struct {
			Root   string            `json:"root"`
			Assets map[string]string `json:"assets"`
		}
		if err := json.Unmarshal([]byte(js), &cfg); err != nil {
			t.Fatal(err)
		}
		if cfg.Root != "../../" {
			t.Errorf("%s root = %q, want ../../", name, cfg.Root)
		}
		for _, asset := range []string{"pvmt.wasm", "wasm_exec.js"} {
			if want := "../../" + a.URL(asset); cfg.Assets[asset] != want {
				t.Errorf("%s assets[%q] = %q, want %q", name, asset, cfg.Assets[asset], want)
			}
		}
	}
}

var (
	titleRe       = regexp.MustCompile(`<title>([^<]+)</title>`)
	descriptionRe = regexp.MustCompile(`<meta name="description" content="([^"]+)">`)
)

// TestPages_DescribeThemselves: every page has its own title and description,
// the same in its link preview, naming its city if it is about one; and the
// site icon, inline so it costs no request.
func TestPages_DescribeThemselves(t *testing.T) {
	for name, cities := range bothSites() {
		t.Run(name, func(t *testing.T) {
			titles := map[string]string{}
			names := map[string]string{"": "Solo City", PlayPath(""): "Solo City"}
			if len(cities) > 0 {
				names = map[string]string{}
			}
			for _, c := range cities {
				names[CityPath(c.Slug)], names[PlayPath(c.Slug)] = c.Name, c.Name
			}
			for path, page := range sitePages(t, &config.Config{Export: config.ExportConfig{Title: "Our Streets"}}, cities) {
				title, desc := titleRe.FindStringSubmatch(page), descriptionRe.FindStringSubmatch(page)
				if title == nil || desc == nil || len(desc[1]) < 40 {
					t.Errorf("%q lacks a title or a description: %q %q", path, title, desc)
					continue
				}
				if other, dup := titles[title[1]]; dup {
					t.Errorf("%q and %q share the title %q", path, other, title[1])
				}
				titles[title[1]] = path
				if !strings.HasSuffix(title[1], " | Solvent Streets") {
					t.Errorf("%q title %q does not name the site", path, title[1])
				}
				if city := names[path]; !strings.Contains(title[1], city) || !strings.Contains(desc[1], city) {
					t.Errorf("%q is about %s, but its title %q or description %q does not say so", path, city, title[1], desc[1])
				}
				for _, want := range []string{
					`<meta property="og:title" content="` + title[1] + `">`,
					`<meta property="og:description" content="` + desc[1] + `">`,
					`<meta property="og:site_name" content="Solvent Streets">`,
					`<link rel="icon" href="data:image/svg`,
				} {
					if !strings.Contains(page, want) {
						t.Errorf("%q lacks %s", path, want)
					}
				}
			}
		})
	}
}

// TestPages_SayTheyAreEstimates: every page says what kind of figures the site
// shows, and links to what that means.
func TestPages_SayTheyAreEstimates(t *testing.T) {
	note := regexp.MustCompile(`<a href="[^"]*#keep-in-mind"[^>]*>Planning estimates, not an engineering survey</a>`)
	for name, cities := range bothSites() {
		for path, page := range sitePages(t, &config.Config{}, cities) {
			if !note.MatchString(page) {
				t.Errorf("%s: %q does not say its figures are estimates", name, path)
			}
		}
	}
}

// TestSite_NamesPagesInFull: a site that knows its address gives every page's
// in full, on the page and in the sitemap, and its 404 page links home. One
// that does not, and one city taken from a config of many, which is not the
// site at that address, name none.
func TestSite_NamesPagesInFull(t *testing.T) {
	const at = "https://example.org/streets/"
	known := config.Config{Export: config.ExportConfig{SiteURL: strings.TrimSuffix(at, "/")}}
	many := known
	many.Cities = make([]config.CityConfig, 2)
	for name, tc := range map[string]struct {
		cfg    config.Config
		cities []CityInfo
		live   bool
		named  bool
	}{
		"many cities":      {known, citySelectFixture().Cities, false, true},
		"one city":         {known, nil, false, true},
		"no address":       {config.Config{}, citySelectFixture().Cities, false, false},
		"one city of many": {many, nil, false, false},
		"live server":      {known, citySelectFixture().Cities, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			site, err := NewSite(&tc.cfg, tc.cities, SiteOptions{Assets: testAssets(t), Live: tc.live})
			if err != nil {
				t.Fatal(err)
			}
			sitemap, err := site.Sitemap()
			if err != nil {
				t.Fatal(err)
			}
			if (sitemap != nil) != tc.named {
				t.Fatalf("sitemap = %q, want one: %v", sitemap, tc.named)
			}
			notFound, err := site.NotFound()
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(notFound), `href="`+at+`"`) != tc.named || strings.Contains(string(notFound), "canonical") {
				t.Error("the 404 page's address or link home is wrong")
			}
			if tc.live {
				return
			}
			for path, page := range sitePages(t, &tc.cfg, tc.cities) {
				for _, tag := range []string{`<link rel="canonical" href="`, `<meta property="og:url" content="`} {
					if want := tag + at + path + `">`; strings.Contains(page, want) != tc.named {
						t.Errorf("%q has %s: %v, want %v", path, want, !tc.named, tc.named)
					}
				}
				if tc.named && strings.Count(string(sitemap), "<loc>"+at+path+"</loc>") != 1 {
					t.Errorf("the sitemap does not list %q once", path)
				}
			}
		})
	}
}

// TestPages_CarryTheSitesName: the bar of every page says Solvent Streets
// whatever the config's title, which heads the first page alone.
func TestPages_CarryTheSitesName(t *testing.T) {
	const title = "Bay Area Pavement"
	for name, cities := range bothSites() {
		t.Run(name, func(t *testing.T) {
			for path, page := range sitePages(t, &config.Config{Export: config.ExportConfig{Title: title}}, cities) {
				landing := path == "" && len(cities) > 0
				if !strings.Contains(page, ">Solvent Streets</") {
					t.Errorf("%q does not show the site's name", path)
				}
				if got := strings.Contains(page, "<h1>"+title+"</h1>"); got != landing {
					t.Errorf("%q is headed with the config's title = %v, want %v", path, got, landing)
				}
			}
		})
	}
}

// TestLanding_LinksEveryCityOnce: the landing page lists each city under one
// heading, whatever groups it is in, and needs no script to do so.
func TestLanding_LinksEveryCityOnce(t *testing.T) {
	tagged := citySelectFixture().Cities
	stated := []CityInfo{
		{Slug: "austin-tx", Name: "Austin, TX", Tags: []string{"Top 50", "state:TX"}},
		{Slug: "oakland-ca", Name: "Oakland, CA", Tags: []string{"Bay Area", "Top 50", "state:CA"}},
	}
	for name, cities := range map[string][]CityInfo{"by group": tagged, "by state": stated} {
		page := sitePages(t, &config.Config{Export: config.ExportConfig{DefaultCity: cities[0].Slug}}, cities)[""]
		for i, c := range cities {
			want := 1
			if i == 0 {
				want = 2 // the featured city, too
			}
			if got := strings.Count(page, `href="`+CityPath(c.Slug)+`"`); got != want {
				t.Errorf("%s: %d links to %s, want %d", name, got, c.Name, want)
			}
		}
	}
	page := sitePages(t, &config.Config{}, stated)[""]
	if !strings.Contains(page, ">TX</h3>") || !strings.Contains(page, `">Austin</a>`) {
		t.Error("cities that all have a state are not listed under it by their bare names")
	}
}

// TestSitePages_LeadToTheDefaultCity: a site-wide page's city tabs open the
// site's default city, and it says which page it is.
func TestSitePages_LeadToTheDefaultCity(t *testing.T) {
	pages := sitePages(t, &config.Config{Export: config.ExportConfig{DefaultCity: "denver"}}, citySelectFixture().Cities)
	for _, p := range SitePages {
		page := pages[p.Path()]
		for _, want := range []string{`href="../cities/denver/"`, `href="../cities/denver/?tab=map"`, `href="../cities/denver/play/"`} {
			if !strings.Contains(page, want) {
				t.Errorf("%s has no link %s", p.Path(), want)
			}
		}
		if strings.Contains(page, `selected>Denver`) {
			t.Errorf("%s says it is about the default city", p.Path())
		}
	}
}

// TestRun_WritesNotFoundPage: a static host serves 404.html for a path the site
// does not have, at whatever address was asked for, so the page says so and
// carries no relative link or file, which would resolve against that address.
func TestRun_WritesNotFoundPage(t *testing.T) {
	cfg := &config.Config{}
	entry := roadEntry(t, cfg, "Solo City", "solo-city", exportBoundaryA)
	dir := t.TempDir()
	if err := New([]CityEntry{entry}, cfg, dir, "metric", testAssets(t)).Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, NotFoundFileName))
	if err != nil {
		t.Fatalf("read %s: %v", NotFoundFileName, err)
	}
	page := string(data)
	if !strings.Contains(page, "Page not found") {
		t.Errorf("%s does not say the page is missing:\n%s", NotFoundFileName, page)
	}
	for _, m := range linkRe.FindAllStringSubmatch(page, -1) {
		if !strings.HasPrefix(m[1], "data:") {
			t.Errorf("%s links %q, which depends on the address it is served at", NotFoundFileName, m[1])
		}
	}
}

// TestRun_WritesEveryPage: the export writes each of the site's pages at its
// address, for the cities it kept: one with no boundary gets no page, and no
// page links it, though it is the config's default city.
func TestRun_WritesEveryPage(t *testing.T) {
	cfg := &config.Config{Export: config.ExportConfig{DefaultCity: "Ghost City"}}
	ghost := roadEntry(t, cfg, "Ghost City", "ghost-city", exportBoundaryA)
	ghost.Store.(*dbtest.MockStore).GetBoundaryFunc = func(context.Context) (string, error) { return "", nil }
	entries := []CityEntry{
		roadEntry(t, cfg, "Beta City", "beta-city", exportBoundaryA),
		ghost,
		roadEntry(t, cfg, "Alpha City", "alpha-city", exportBoundaryB),
	}
	dir := t.TempDir()
	if err := New(entries, cfg, dir, "metric", testAssets(t)).Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	var got []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Name() == IndexFileName {
			rel, _ := filepath.Rel(dir, p)
			got = append(got, strings.TrimSuffix(filepath.ToSlash(rel), IndexFileName))
			page, _ := os.ReadFile(p)
			if strings.Contains(string(page), "ghost-city") {
				t.Errorf("%s links a city the site does not have", rel)
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	want := PagePaths([]CityInfo{{Slug: "alpha-city"}, {Slug: "beta-city"}})
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("pages = %q, want %q", got, want)
	}
}
