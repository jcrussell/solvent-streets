package export

import (
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/config"
)

// citySelectFixture has a city in two groups (San Jose), a single-group city
// and an untagged one, so the selector has optgroups, a repeated option and
// bare options. The page is Oakland's.
func citySelectFixture() TemplateData {
	cities := []CityInfo{
		{Slug: "san-jose", Name: "San Jose, CA", BBox: [4]float64{-122.05, 37.1, -121.6, 37.5}, Tags: []string{"Bay Area", "Top 50"}},
		{Slug: "oakland", Name: "Oakland, CA", BBox: [4]float64{-122.4, 37.7, -122.1, 37.9}, Tags: []string{"Bay Area"}},
		{Slug: "denver", Name: "Denver, CO", BBox: [4]float64{-105.1, 39.6, -104.6, 39.9}},
	}
	return TemplateData{
		Cities: cities, TagDimensions: GroupCitiesByDimension(cities), siteDataURL: siteDataURL(cities),
		Name: "Oakland, CA", City: "oakland",
	}
}

// TestDefaultCity: the city a multi-city site features, and its site-wide pages
// lead back to, is the config's, else the selector's first option.
func TestDefaultCity(t *testing.T) {
	for configured, want := range map[string]string{"": "oakland", "san-jose": "san-jose", "nowhere": "oakland"} {
		cfg := &config.Config{Export: config.ExportConfig{DefaultCity: configured}}
		if got := defaultCity(cfg, citySelectFixture().Cities); got == nil || got.Slug != want {
			t.Errorf("default_city %q: got %+v, want %s", configured, got, want)
		}
	}
	if got := defaultCity(&config.Config{}, nil); got != nil {
		t.Errorf("default city of a site with none = %+v, want nil", got)
	}
}

// TestCitySelect_OnePartialForBothPages renders both pages over the same data
// and checks the selector markup is byte-identical, opened on the page's city.
func TestCitySelect_OnePartialForBothPages(t *testing.T) {
	td := citySelectFixture()
	cut := func(html []byte) string {
		s := string(html)
		a := strings.Index(s, `<select id="city-select"`)
		if a < 0 {
			t.Fatalf("no city selector rendered")
		}
		return s[a : a+strings.Index(s[a:], "</select>")]
	}
	index, err := RenderPage(ParseIndexTemplate, td)
	if err != nil {
		t.Fatal(err)
	}
	play, err := RenderPage(ParseGameTemplate, td)
	if err != nil {
		t.Fatal(err)
	}
	if cut(index) != cut(play) {
		t.Errorf("city selector differs:\nindex: %s\nplay:  %s", cut(index), cut(play))
	}
	if !strings.Contains(cut(index), `<option value="oakland" selected>Oakland, CA</option>`) {
		t.Errorf("unexpected option markup: %s", cut(index))
	}
}
