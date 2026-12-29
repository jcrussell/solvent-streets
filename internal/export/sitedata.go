package export

import "encoding/json"

// SiteDataFileName is the script a multi-city site's pages load its city list
// from: window.PVMT_SITE, the cities and their tag dimensions, and the names
// of the pages about no one city (SitePages). It is one file every page shares
// and the browser caches, where the list on each page would outweigh the page.
// Unlike the assets it is generated per site, so it is not one of assetNames.
const SiteDataFileName = "site-data.js"

// SiteDataJS is SiteDataFileName's contents for cities, the list CityInfos
// returns. json.Marshal escapes "<", ">" and "&", so a name cannot close a
// <script> it is ever pasted into.
func SiteDataJS(cities []CityInfo) []byte {
	if cities == nil {
		cities = []CityInfo{}
	}
	pages := make([]string, len(SitePages))
	for i, p := range SitePages {
		pages[i] = p.Name
	}
	data, _ := json.Marshal(struct {
		Cities        []CityInfo       `json:"cities"`
		TagDimensions []jsTagDimension `json:"tag_dimensions"`
		Pages         []string         `json:"pages"`
	}{cities, jsTagDimensions(GroupCitiesByDimension(cities)), pages})
	return append(append([]byte("window.PVMT_SITE="), data...), ";\n"...)
}

// siteDataURL is the URL cities' SiteDataFileName is loaded by, from the site
// root, versioned by its contents as an asset's is (Assets.URL). "" for a
// single-city site, which has none.
func siteDataURL(cities []CityInfo) string {
	if len(cities) == 0 {
		return ""
	}
	return SiteDataFileName + versionQuery(SiteDataJS(cities))
}

// SiteDataURL is the URL the page loads its site's city list by.
func (d TemplateData) SiteDataURL() string { return d.Root() + d.siteDataURL }
