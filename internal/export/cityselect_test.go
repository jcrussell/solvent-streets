package export

import (
	"strings"
	"testing"
)

// citySelectFixture has a city in two groups (San Jose), a single-group city
// and an untagged one, so the selector has optgroups, a repeated option and
// bare options.
func citySelectFixture(activeSlug string) TemplateData {
	cities := []CityInfo{
		{Slug: "san-jose", Name: "San Jose, CA", BBox: [4]float64{-122.05, 37.1, -121.6, 37.5}, Tags: []string{"Bay Area", "Top 50"}},
		{Slug: "oakland", Name: "Oakland, CA", BBox: [4]float64{-122.4, 37.7, -122.1, 37.9}, Tags: []string{"Bay Area"}},
		{Slug: "denver", Name: "Denver, CO", BBox: [4]float64{-105.1, 39.6, -104.6, 39.9}},
	}
	return TemplateData{Cities: cities, TagDimensions: GroupCitiesByDimension(cities), ActiveSlug: activeSlug}
}

func TestSelectedCity(t *testing.T) {
	tests := []struct {
		name, active, def, want string
	}{
		{"no active city: the first option", "", "", "oakland"},
		{"an unknown active city: the first option", "nowhere", "", "oakland"},
		{"an untagged active city", "denver", "", "denver"},
		{"a city in two groups: its first listing only", "san-jose", "", "san-jose"},
		{"no active city: the default", "", "san-jose", "san-jose"},
		{"the active city over the default", "denver", "san-jose", "denver"},
		{"an unlisted default: the first option", "", "nowhere", "oakland"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			td := citySelectFixture(tc.active)
			td.DefaultSlug = tc.def
			if got := td.SelectedCity(); got == nil || got.Slug != tc.want {
				t.Errorf("SelectedCity = %+v; want %s", got, tc.want)
			}
		})
	}
}

// TestCitySelect_OnePartialForBothPages renders both pages over the same data
// and checks the selector markup is byte-identical.
func TestCitySelect_OnePartialForBothPages(t *testing.T) {
	td := citySelectFixture("")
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
