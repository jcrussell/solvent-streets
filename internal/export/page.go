package export

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"html"
	"html/template"
	"os"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/jcrussell/solvent-streets/internal/build"
	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/redact"
)

// SiteTitle is the name a multi-city dashboard carries: [export] title, else
// fallback (the exporter passes its output folder's name).
func SiteTitle(cfg *config.Config, fallback string) string {
	return cmp.Or(cfg.Export.Title, fallback)
}

// PageMetaAndSeed builds the MetaJSON and forecast seed a page embeds. One
// entry gives that city's own, under its resolved forecast settings. Several
// give the config-wide aggregates under the top-level forecast settings and
// title: a page that shows every city must not present one city's totals as
// the headline for the whole config.
func PageMetaAndSeed(ctx context.Context, cfg *config.Config, entries []CityEntry, title string) (MetaJSON, template.JS, error) {
	if len(entries) == 1 {
		return CityPageMetaAndSeed(ctx, cfg, entries[0], NewDrawnGrid(ctx, entries[0], nil))
	}
	meta, err := BuildMultiCityMeta(ctx, entries, title)
	if err != nil {
		return MetaJSON{}, "", err
	}
	fc := cfg.ResolvedForecast(nil)
	seed, err := BuildMultiCityForecastSeed(ctx, &fc, entries)
	if err != nil {
		return MetaJSON{}, "", err
	}
	return meta, seed, nil
}

// CityPageMetaAndSeed is PageMetaAndSeed for one city, its meta.json built on
// grid, the city's DrawnGrid: the live server passes the one it shares with
// that city's data files, so rendering a page builds no grid of its own.
func CityPageMetaAndSeed(ctx context.Context, cfg *config.Config, entry CityEntry, grid *DrawnGrid) (MetaJSON, template.JS, error) {
	meta, err := BuildMetaOn(ctx, entry, 0, grid)
	if err != nil {
		return MetaJSON{}, "", err
	}
	fc := cfg.ResolvedForecast(&entry.City)
	seed, err := BuildForecastSeed(ctx, &fc, entry.Store)
	if err != nil {
		return MetaJSON{}, "", fmt.Errorf("build forecast seed: %w", err)
	}
	return meta, seed, nil
}

// NewTemplateData assembles what index.html and play.html render against, for
// the static export and the live server alike. cities is nil for a single-city
// site. hexEdges (HexEdges) is each city's published hex edge, for a
// single-city Settings tab. The caller sets IsLiveServer and ActiveSlug, which only the live
// server uses.
func NewTemplateData(cfg *config.Config, meta MetaJSON, seed template.JS, cities []CityInfo, unitSystem string, hexEdges map[string]float64) (TemplateData, error) {
	about, err := AboutHTML()
	if err != nil {
		return TemplateData{}, fmt.Errorf("render about: %w", err)
	}
	// A single-city Settings tab shows the file as written beside the resolved
	// settings; an unreadable or absent file leaves the raw view empty. A
	// multi-city page shows neither: the combined file runs to hundreds of
	// kilobytes, so its Settings tab shows the city in view's own settings
	// (meta.json settings_toml) instead.
	var rawTOML, resolvedTOML string
	switch {
	case len(cities) == 0 && len(cfg.Cities) > 1:
		// One city of a multi-city config (export --city, a one-city serve):
		// the file and its resolved form hold every city, so show this one's.
		resolvedTOML = meta.SettingsTOML
	case len(cities) == 0:
		if cfg.SourcePath != "" {
			if data, err := os.ReadFile(cfg.SourcePath); err == nil {
				rawTOML = publishableRawTOML(string(data))
			}
		}
		resolvedTOML = ResolvedTOMLWithEdges(cfg, hexEdges)
	}
	return TemplateData{
		MetaJSON:      meta,
		ForecastSeed:  seed,
		LayerColors:   ResourceColorsJS(),
		RawTOML:       rawTOML,
		ResolvedTOML:  resolvedTOML,
		UnitSystem:    unitSystem,
		Cities:        cities,
		TagDimensions: GroupCitiesByDimension(cities),
		DefaultSlug:   cfg.DefaultCitySlug(),
		AboutHTML:     about,
		BuildVersion:  build.Current().Version,
	}, nil
}

var generatorRe = regexp.MustCompile(`<meta name="generator" content="pvmt ([^"]+)">`)

// PageVersion is the pvmt version that rendered an exported index.html, from
// its generator tag, and "" for a page without one.
func PageVersion(index []byte) string {
	m := generatorRe.FindSubmatch(index)
	if m == nil {
		return ""
	}
	return html.UnescapeString(string(m[1]))
}

// RenderPage parses a page template (ParseIndexTemplate, ParseGameTemplate)
// and renders it against td into memory, so a failed Execute never leaves a
// partial page behind.
func RenderPage(parse func() (*template.Template, error), td TemplateData) ([]byte, error) {
	tmpl, err := parse()
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, td); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// rawTOMLWithheld stands in for the config file in the Settings tab when
// publishableRawTOML cannot show it safely.
const rawTOMLWithheld = "# The file as written is not shown: it carries a credential pvmt could not\n" +
	"# redact with certainty. The resolved settings are what this site was built with.\n"

// publishableRawTOML is the config file as the published Settings tab shows
// it: redacted (redact.String), and only when that provably removed every
// arcgis_url credential. TOML escapes can spell a token so a text-level
// redaction misses it, so the redacted text is decoded again, and it is
// withheld (rawTOMLWithheld) when it does not decode, when a city's decoded
// arcgis_url still carries a credential or does not redact to the same URL
// as the original's, or when any of the original's credential values still
// appears in the text.
func publishableRawTOML(raw string) string {
	red := redact.String(raw)
	type urls struct {
		Cities []struct {
			ArcGISURL string `toml:"arcgis_url"`
		} `toml:"cities"`
	}
	var orig, got urls
	if _, err := toml.Decode(raw, &orig); err != nil {
		return rawTOMLWithheld
	}
	if _, err := toml.Decode(red, &got); err != nil || len(got.Cities) != len(orig.Cities) {
		return rawTOMLWithheld
	}
	for i, city := range orig.Cities {
		after := got.Cities[i].ArcGISURL
		if redact.URL(after) != redact.URL(city.ArcGISURL) {
			return rawTOMLWithheld
		}
		for _, v := range redact.Secrets(after) {
			if v != redact.Placeholder {
				return rawTOMLWithheld
			}
		}
		for _, v := range redact.Secrets(city.ArcGISURL) {
			if v != redact.Placeholder && (strings.Contains(red, v) || strings.Contains(after, v)) {
				return rawTOMLWithheld
			}
		}
	}
	return red
}

// PageMeta is what a page tells a browser tab and a link preview about
// itself: its <title>, and the title and description search results and
// Open Graph previews show. The page_meta partial renders it.
type PageMeta struct {
	Title        string
	PreviewTitle string // the Open Graph title; Title when empty
	Description  string
}

// pageTitle is the project's name, then what the page shows.
func pageTitle(what string) string { return "Solvent Streets — " + what }

// IndexMeta is the dashboard's PageMeta, titled for the city it opens on
// (the page retitles itself as the reader switches cities).
func (d TemplateData) IndexMeta() PageMeta {
	desc := "What it costs to keep " + d.HeadingName() + "’s streets in repair, whether its budget covers it, " +
		"and where its streets are headed: a map, a forecast and a street-repair game."
	meta := PageMeta{Title: pageTitle(d.HeadingName()), Description: desc}
	// A multi-city page opens on its first city, but a preview of it is a
	// preview of every city.
	if n := len(d.Cities); n > 1 {
		meta.PreviewTitle = pageTitle(fmt.Sprintf("How %d cities’ streets compare", n))
		meta.Description = fmt.Sprintf("What it costs to keep the streets of %d cities in repair, whether each city’s budget covers it, "+
			"and how they compare: maps, forecasts and a street-repair game.", n)
	}
	return meta
}

// GameMeta is the play page's PageMeta.
func (d TemplateData) GameMeta() PageMeta {
	return PageMeta{
		Title: pageTitle("Play"),
		Description: "Keep a city’s streets from their tipping point: a street-repair game on its real road network, " +
			"its pavement’s decay and its budget.",
	}
}

// CommonCSS is common.css for a page that carries its styles inline: the 404
// page, which a host serves at any path, so it can link no file by a relative
// address.
func (TemplateData) CommonCSS() template.CSS { return template.CSS(commonCSS) }

// NotFoundMeta is the 404 page's PageMeta.
func (d TemplateData) NotFoundMeta() PageMeta {
	return PageMeta{Title: pageTitle("Page not found"), Description: d.IndexMeta().Description}
}
