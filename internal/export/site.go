package export

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html/template"
	"os"
	"sync"

	"github.com/jcrussell/solvent-streets/internal/build"
	"github.com/jcrussell/solvent-streets/internal/config"
)

// SiteOptions is what a caller chooses about a Site.
type SiteOptions struct {
	// UnitSystem is the display units the pages open in.
	UnitSystem string
	// Assets are the site-root browser files the pages load.
	Assets *Assets
	// HexEdges is a single-city site's published hex edge (HexEdges), for its
	// Settings tab.
	HexEdges map[string]float64
	// Live marks pages pvmt serve renders (TemplateData.IsLiveServer).
	Live bool
}

// Site renders a site's pages, for the static export and the live server
// alike. What the pages share (the city list, its tags, the settings, the
// parsed templates) is worked out once, however many pages there are. It is
// safe for concurrent use.
type Site struct {
	cfg  *config.Config
	opts SiteOptions
	base TemplateData // the fields every page has in common

	city, play, landing, notFound func() (*template.Template, error)
}

// NewSite is the site listing cities (CityInfos), or, with none, a single
// city's.
func NewSite(cfg *config.Config, cities []CityInfo, opts SiteOptions) (*Site, error) {
	about, err := AboutHTML()
	if err != nil {
		return nil, fmt.Errorf("render about: %w", err)
	}
	return &Site{
		cfg:  cfg,
		opts: opts,
		base: TemplateData{
			LayerColors:   ResourceColorsJS(),
			UnitSystem:    opts.UnitSystem,
			Cities:        cities,
			TagDimensions: GroupCitiesByDimension(cities),
			DefaultCity:   defaultCity(cfg, cities),
			Collection:    cfg.Export.Title,
			siteDataURL:   siteDataURL(cities),
			SiteURL:       publishedURL(cfg, cities, opts),
			AboutHTML:     about,
			BuildVersion:  build.Current().Version,
			Assets:        opts.Assets,
			IsLiveServer:  opts.Live,
		},
		city:     sync.OnceValues(ParseIndexTemplate),
		play:     sync.OnceValues(ParseGameTemplate),
		landing:  sync.OnceValues(ParseLandingTemplate),
		notFound: sync.OnceValues(ParseNotFoundTemplate),
	}, nil
}

// publishedURL is the address the site will be published at, "" when the
// config names none, or when this is not the site it names: what pvmt serve
// shows, or one city taken from a config of many.
func publishedURL(cfg *config.Config, cities []CityInfo, opts SiteOptions) string {
	if opts.Live || (len(cities) == 0 && len(cfg.Cities) > 1) {
		return ""
	}
	return cfg.SiteURL()
}

// CityDocs are the documents a city's pages are written from, the ones its
// data files carry.
type CityDocs struct {
	Meta      MetaJSON
	Seed      template.JS
	Forecasts []ForecastExport
}

// BuildCityDocs builds src's CityDocs, as its data files are built.
func BuildCityDocs(ctx context.Context, src CitySource) (CityDocs, error) {
	var docs CityDocs
	for _, f := range CityFiles {
		if f.Name != MetaFileName && f.Name != ForecastSeedFileName && f.Name != ForecastFileName {
			continue
		}
		doc, _, err := f.Build(ctx, src)
		if err != nil {
			return CityDocs{}, fmt.Errorf("build %s: %w", f.Name, err)
		}
		docs.keep(f.Name, doc)
	}
	return docs, nil
}

// keep takes doc, the city's CityFiles document called name, if it is one the
// pages use.
func (d *CityDocs) keep(name string, doc any) {
	switch name {
	case MetaFileName:
		d.Meta, _ = doc.(MetaJSON)
	case ForecastSeedFileName:
		seed, _ := doc.(json.RawMessage)
		d.Seed = template.JS(seed)
	case ForecastFileName:
		d.Forecasts, _ = doc.([]ForecastExport)
	}
}

// CityPage is the city's dashboard page, at CityPath.
func (s *Site) CityPage(docs CityDocs) ([]byte, error) {
	td := s.cityData(docs)
	td.Path = CityPath(td.CitySlug())
	td.RawTOML, td.ResolvedTOML = s.settings(docs.Meta)
	return RenderPage(s.city, td)
}

// PlayPage is the city's game, at PlayPath.
func (s *Site) PlayPage(docs CityDocs) ([]byte, error) {
	td := s.cityData(docs)
	td.Path = PlayPath(td.CitySlug())
	return RenderPage(s.play, td)
}

// SitePage is one of SitePages.
func (s *Site) SitePage(p SitePage) ([]byte, error) {
	td := s.base
	td.SitePage, td.Path = &p, p.Path()
	// The page's own settings are the config's top level: no city's figures
	// are its to show before its script has loaded every city's.
	fc := s.cfg.ResolvedForecast(nil)
	seed, err := marshalForecastSeed(&fc, scenarioAreas{}, cohortSet{AllAsphaltShare: 1, CityAsphaltShare: 1})
	if err != nil {
		return nil, err
	}
	td.ForecastSeed = seed
	if td.DefaultCity != nil {
		td.Center = td.DefaultCity.Center
	}
	return RenderPage(s.city, td)
}

// Landing is a multi-city site's first page, at the root.
func (s *Site) Landing() ([]byte, error) { return RenderPage(s.landing, s.base) }

// NotFound is the page for an address the site does not have.
func (s *Site) NotFound() ([]byte, error) {
	td := s.base
	td.HomeURL = s.base.SiteURL
	if s.opts.Live {
		td.HomeURL = "/"
	}
	return RenderPage(s.notFound, td)
}

// Sitemap is SitemapFileName's contents: every page by its full address. nil
// for a site that does not know its own.
func (s *Site) Sitemap() ([]byte, error) {
	if s.base.SiteURL == "" {
		return nil, nil
	}
	type entry struct {
		Loc string `xml:"loc"`
	}
	doc := struct {
		XMLName xml.Name `xml:"http://www.sitemaps.org/schemas/sitemap/0.9 urlset"`
		Pages   []entry  `xml:"url"`
	}{}
	for _, path := range PagePaths(s.base.Cities) {
		doc.Pages = append(doc.Pages, entry{s.base.SiteURL + path})
	}
	body, err := xml.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("render %s: %w", SitemapFileName, err)
	}
	return append([]byte(xml.Header), body...), nil
}

func (s *Site) cityData(docs CityDocs) TemplateData {
	td := s.base
	td.MetaJSON, td.ForecastSeed, td.Forecasts = docs.Meta, docs.Seed, docs.Forecasts
	return td
}

// settings is what a single-city site's Settings tab shows: the config file as
// written, empty when it cannot be read, and the resolved settings. A
// multi-city page has neither: the combined file runs to hundreds of
// kilobytes, so the tab shows the city's own settings (meta.json
// settings_toml) instead.
func (s *Site) settings(meta MetaJSON) (raw, resolved string) {
	switch {
	case len(s.base.Cities) > 0:
		return "", ""
	case len(s.cfg.Cities) > 1:
		// One city of a multi-city config (export --city, a one-city serve):
		// the file and its resolved form hold every city, so show this one's.
		return "", meta.SettingsTOML
	}
	if s.cfg.SourcePath != "" {
		if data, err := os.ReadFile(s.cfg.SourcePath); err == nil {
			raw = publishableRawTOML(string(data))
		}
	}
	return raw, ResolvedTOMLWithEdges(s.cfg, s.opts.HexEdges)
}

// RenderPage renders a page into memory, so a failed Execute never leaves a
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
