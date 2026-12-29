package export

import (
	"cmp"
	"fmt"
	"html"
	"html/template"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/jcrussell/solvent-streets/internal/redact"
)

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
// itself: its <title>, and the description search results and Open Graph
// previews show. The page_meta partial renders it.
type PageMeta struct {
	SiteName, Title, Description string
	// URL is the page's full address, "" when the site does not know its own
	// (SiteURL).
	URL string
}

// SiteName is what the site is called, on every page and in every title: the
// config's export.title, else the project's name.
func (d TemplateData) SiteName() string { return cmp.Or(d.siteName, "Solvent Streets") }

// about is the PageMeta of a page about what, titled with it and then the
// site's name. The dashboard puts the tab in view before it (app.js showTab).
func (d TemplateData) about(what, description string) PageMeta {
	return PageMeta{SiteName: d.SiteName(), Title: what + " | " + d.SiteName(), Description: description, URL: d.pageURL()}
}

// pageURL is the page's full address, "" when the site does not know its own.
func (d TemplateData) pageURL() string {
	if d.SiteURL == "" {
		return ""
	}
	return d.SiteURL + d.Path
}

// PageMeta is the dashboard's PageMeta: its site page's, or its city's, whose
// preview is the city's own Headline.
func (d TemplateData) PageMeta() PageMeta {
	if d.SitePage != nil {
		return d.about(d.SitePage.Title, d.SitePage.Description)
	}
	if h := d.Headline(); h != nil {
		return d.about(d.Name, h.Description)
	}
	return d.about(d.Name, "What it costs to keep "+d.Name+"’s streets in repair, whether its budget covers it, "+
		"and where its streets are headed: a map, a forecast and a street-repair game.")
}

// GameMeta is the Play page's PageMeta.
func (d TemplateData) GameMeta() PageMeta {
	return d.about("Play: "+d.Name, "Keep "+d.Name+"’s streets from their tipping point: a street-repair game on its real road network, "+
		"its pavement’s decay and its budget.")
}

// LandingMeta is the landing page's PageMeta.
func (d TemplateData) LandingMeta() PageMeta {
	return PageMeta{
		SiteName: d.SiteName(),
		URL:      d.pageURL(),
		Title:    d.SiteName() + ": can your city afford its streets?",
		Description: fmt.Sprintf("What it costs to keep the streets of %d cities in repair, whether each city’s budget covers it, "+
			"and how they compare: maps, forecasts and a street-repair game.", len(d.Cities)),
	}
}

// NotFoundMeta is the 404 page's PageMeta.
func (d TemplateData) NotFoundMeta() PageMeta {
	m := d.about("Page not found", "This site has no page at that address.")
	m.URL = "" // served at whatever address was asked for
	return m
}

// CommonCSS is common.css for a page that carries its styles inline: the 404
// page, which a host serves at any path, so it can link no file by a relative
// address.
func (TemplateData) CommonCSS() template.CSS { return template.CSS(commonCSS) }
