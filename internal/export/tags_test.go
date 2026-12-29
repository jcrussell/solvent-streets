package export

import (
	"encoding/json"
	"html/template"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/config"
)

// TestCityInfoTagsJSONRoundTrip asserts the tags field omits from JSON when
// empty and round-trips when set.
func TestCityInfoTagsJSONRoundTrip(t *testing.T) {
	// Empty tags must be omitted (omitempty).
	empty := CityInfo{Slug: "denver", Name: "Denver"}
	b, err := json.Marshal(empty)
	if err != nil {
		t.Fatalf("marshal untagged city: %v", err)
	}
	if strings.Contains(string(b), "tags") {
		t.Errorf("empty tags should be omitted from JSON, got %s", b)
	}

	// Set tags must serialize and round-trip.
	set := CityInfo{Slug: "san-jose", Name: "San Jose", Tags: []string{"Bay Area", "Top 50"}}
	b, err = json.Marshal(set)
	if err != nil {
		t.Fatalf("marshal tagged city: %v", err)
	}
	if !strings.Contains(string(b), `"tags":["Bay Area","Top 50"]`) {
		t.Errorf("expected tags in JSON, got %s", b)
	}
	var back CityInfo
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !slices.Equal(back.Tags, []string{"Bay Area", "Top 50"}) {
		t.Errorf("tags did not round-trip: got %v", back.Tags)
	}
}

// siteDataJSON is the JSON object SiteDataJS assigns to window.PVMT_SITE.
func siteDataJSON(t *testing.T, cities []CityInfo) []byte {
	t.Helper()
	js := string(SiteDataJS(cities))
	body, ok := strings.CutPrefix(js, "window.PVMT_SITE=")
	if !ok || !strings.HasSuffix(body, ";\n") {
		t.Fatalf("SiteDataJS is not one assignment: %s", js)
	}
	return []byte(strings.TrimSuffix(body, ";\n"))
}

// TestSiteDataJS_EmitsTags asserts the city list — the only input to app.js's
// client-side tag filter — carries each city's tags, and omits the field for
// untagged cities.
func TestSiteDataJS_EmitsTags(t *testing.T) {
	cities := []CityInfo{
		{Slug: "san-jose", Name: "San Jose", Tags: []string{"Bay Area", "Top 50"}},
		{Slug: "reno", Name: "Reno"}, // untagged
	}
	var cfg struct {
		Cities []struct {
			Slug string   `json:"slug"`
			Tags []string `json:"tags"`
		} `json:"cities"`
	}
	if err := json.Unmarshal(siteDataJSON(t, cities), &cfg); err != nil {
		t.Fatalf("unmarshal SiteDataJS: %v", err)
	}
	if len(cfg.Cities) != 2 {
		t.Fatalf("expected 2 cities in payload, got %d", len(cfg.Cities))
	}
	if !slices.Equal(cfg.Cities[0].Tags, []string{"Bay Area", "Top 50"}) {
		t.Errorf("San Jose tags = %v; want [Bay Area Top 50]", cfg.Cities[0].Tags)
	}
	// Untagged city must omit the field entirely (omitempty), so app.js's
	// (city.tags || []) guard sees an absent key, not [].
	if cfg.Cities[1].Tags != nil {
		t.Errorf("untagged Reno should have no tags key, got %v", cfg.Cities[1].Tags)
	}
}

// TestGroupCitiesByTag asserts grouping order: non-empty tags first (ascending
// by label), cities ascending by name within each, and the untagged group last.
func TestGroupCitiesByTag(t *testing.T) {
	cities := []CityInfo{
		{Name: "Zephyr"}, // untagged
		{Name: "Oakland", Tags: []string{"Bay Area"}},
		{Name: "Boulder", Tags: []string{"Colorado"}},
		{Name: "Alameda", Tags: []string{"Bay Area"}},
		{Name: "Aspen"}, // untagged
		{Name: "Denver", Tags: []string{"Colorado"}},
	}

	got := GroupCitiesByTag(cities)
	if len(got) != 3 {
		t.Fatalf("expected 3 groups (Bay Area, Colorado, untagged), got %d: %+v", len(got), got)
	}

	// Group order: Bay Area, Colorado, then "" last.
	wantTags := []string{"Bay Area", "Colorado", ""}
	for i, w := range wantTags {
		if got[i].Tag != w {
			t.Errorf("group[%d].Tag = %q; want %q", i, got[i].Tag, w)
		}
	}

	// Cities within Bay Area sorted by name: Alameda, Oakland.
	if names := cityNames(got[0].Cities); !slices.Equal(names, []string{"Alameda", "Oakland"}) {
		t.Errorf("Bay Area cities = %v; want [Alameda Oakland]", names)
	}
	// Colorado: Boulder, Denver.
	if names := cityNames(got[1].Cities); !slices.Equal(names, []string{"Boulder", "Denver"}) {
		t.Errorf("Colorado cities = %v; want [Boulder Denver]", names)
	}
	// Untagged group sorted by name: Aspen, Zephyr.
	if names := cityNames(got[2].Cities); !slices.Equal(names, []string{"Aspen", "Zephyr"}) {
		t.Errorf("untagged cities = %v; want [Aspen Zephyr]", names)
	}

	// Why the index DATA_PREFIX alignment matters: the selector's
	// first DOM <option> — the first city of the first tag group here, "Alameda"
	// — differs from the flat alphabetical first city ("Aspen") that seeds
	// CITIES[0]/DATA_PREFIX. Without the boot-time realignment the page would
	// load Aspen's data while the dropdown shows Alameda.
	flatFirst := cityNames(got[2].Cities)[0] // "Aspen"
	selectorFirst := got[0].Cities[0].Name   // "Alameda"
	if selectorFirst == flatFirst {
		t.Fatalf("expected selector-first %q to differ from flat-first %q", selectorFirst, flatFirst)
	}
}

// TestGroupCitiesByTag_MultiMembership asserts a city carrying multiple tags
// appears under each matching group (once per tag), and untagged cities do not
// leak into a tagged group.
func TestGroupCitiesByTag_MultiMembership(t *testing.T) {
	cities := []CityInfo{
		{Name: "San Jose", Tags: []string{"Bay Area", "Top 50"}},
		{Name: "Oakland", Tags: []string{"Bay Area"}},
		{Name: "Reno"}, // untagged
	}
	got := GroupCitiesByTag(cities)

	// Groups: Bay Area, Top 50, "" (untagged) — sorted with empty last.
	wantTags := []string{"Bay Area", "Top 50", ""}
	if len(got) != len(wantTags) {
		t.Fatalf("expected %d groups, got %d: %+v", len(wantTags), len(got), got)
	}
	for i, w := range wantTags {
		if got[i].Tag != w {
			t.Errorf("group[%d].Tag = %q; want %q", i, got[i].Tag, w)
		}
	}
	// San Jose appears under both Bay Area and Top 50.
	if names := cityNames(got[0].Cities); !slices.Equal(names, []string{"Oakland", "San Jose"}) {
		t.Errorf("Bay Area cities = %v; want [Oakland San Jose]", names)
	}
	if names := cityNames(got[1].Cities); !slices.Equal(names, []string{"San Jose"}) {
		t.Errorf("Top 50 cities = %v; want [San Jose]", names)
	}
	if names := cityNames(got[2].Cities); !slices.Equal(names, []string{"Reno"}) {
		t.Errorf("untagged cities = %v; want [Reno]", names)
	}
}

// TestGroupCitiesByTag_AllUntagged asserts that when no city has a tag, a single
// untagged group is returned (rendered as bare options).
func TestGroupCitiesByTag_AllUntagged(t *testing.T) {
	cities := []CityInfo{{Name: "B"}, {Name: "A"}}
	got := GroupCitiesByTag(cities)
	if len(got) != 1 {
		t.Fatalf("expected 1 group, got %d", len(got))
	}
	if got[0].Tag != "" {
		t.Errorf("group tag = %q; want empty", got[0].Tag)
	}
	if names := cityNames(got[0].Cities); !slices.Equal(names, []string{"A", "B"}) {
		t.Errorf("cities = %v; want [A B]", names)
	}
}

// TestGroupCitiesByTag_EmptyTagString pins the untagged group being keyed off
// the map rather than a flag set only in the len(Tags)==0 branch. A city
// carrying an explicit "" tag lands in the same bucket; under the flag the
// group went unrendered and the city vanished from the selector while still
// appearing in cities.json. config.validateCities rejects empty tags, so this
// guards CityInfo built outside that path.
func TestGroupCitiesByTag_EmptyTagString(t *testing.T) {
	cities := []CityInfo{
		{Name: "Oakland", Tags: []string{"Bay Area"}},
		{Name: "Ghost", Tags: []string{""}},
	}
	got := GroupCitiesByTag(cities)

	wantTags := []string{"Bay Area", ""}
	if len(got) != len(wantTags) {
		t.Fatalf("expected %d groups, got %d: %+v", len(wantTags), len(got), got)
	}
	for i, w := range wantTags {
		if got[i].Tag != w {
			t.Errorf("group[%d].Tag = %q; want %q", i, got[i].Tag, w)
		}
	}
	if names := cityNames(got[1].Cities); !slices.Equal(names, []string{"Ghost"}) {
		t.Errorf("untagged cities = %v; want [Ghost]", names)
	}
}

// TestGroupCitiesByTag_Empty asserts nil in, nil out.
func TestGroupCitiesByTag_Empty(t *testing.T) {
	if got := GroupCitiesByTag(nil); got != nil {
		t.Errorf("expected nil for empty input, got %+v", got)
	}
}

func cityNames(cs []CityInfo) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.Name
	}
	return out
}

// TestGroupCitiesByTag_CaseDifferingTagsDeterministic pins the byte-identical
// regen property the export pipeline preserves elsewhere (hex.go,
// export.go). tags is built by ranging a map, so a comparator that keys only on
// strings.ToLower leaves case-differing tags as ties, and sort.Slice is not
// stable -- group order then followed map iteration and index.html changed
// between regens of unchanged data. Case-differing tags do coexist: unionTags
// dedupes on exact equality and validateTags only rejects blanks.
//
// Run enough iterations that Go's map randomization actually shuffles the tie.
func TestGroupCitiesByTag_CaseDifferingTagsDeterministic(t *testing.T) {
	cities := []CityInfo{
		{Name: "Oakland", Tags: []string{"Bay Area"}},
		{Name: "Alameda", Tags: []string{"bay area"}},
		{Name: "Zed", Tags: []string{"Zeta"}},
	}
	want := []string{"Bay Area", "bay area", "Zeta"}
	for i := range 200 {
		got := GroupCitiesByTag(cities)
		tags := make([]string, len(got))
		for j, g := range got {
			tags[j] = g.Tag
		}
		if !slices.Equal(tags, want) {
			t.Fatalf("iteration %d: group order = %v; want %v", i, tags, want)
		}
	}
}

// TestGroupCitiesByDimension_Order pins the dimension layout the templates
// and PVMT_CONFIG depend on: the default "group" dimension first (so index 0
// is always the city selector's optgroup source), remaining dimensions in name
// order, groups within a dimension sorted by label (not by the raw
// "state:CA" string), and the untagged "Other" group only in the default
// dimension.
func TestGroupCitiesByDimension_Order(t *testing.T) {
	cities := []CityInfo{
		{Name: "Zephyr"}, // no tags at all
		{Name: "Oakland", Tags: []string{"Bay Area", "state:CA", "metro:East Bay"}},
		{Name: "Boulder", Tags: []string{"state:CO"}},
		{Name: "Alameda", Tags: []string{"Bay Area", "state:CA"}},
	}
	got := GroupCitiesByDimension(cities)
	if len(got) != 3 {
		t.Fatalf("expected 3 dimensions (group, metro, state), got %d: %+v", len(got), got)
	}
	wantNames := []string{"group", "metro", "state"}
	wantLabels := []string{"Group", "Metro", "State"}
	for i := range wantNames {
		if got[i].Name != wantNames[i] || got[i].Label != wantLabels[i] {
			t.Errorf("dim[%d] = (%q, %q); want (%q, %q)", i, got[i].Name, got[i].Label, wantNames[i], wantLabels[i])
		}
	}
	// group: "Bay Area" then untagged (Boulder + Zephyr have no group tag).
	grp := got[0].Groups
	if len(grp) != 2 || grp[0].Tag != "Bay Area" || grp[0].Label != "Bay Area" || grp[1].Tag != "" {
		t.Fatalf("group dimension groups = %+v", grp)
	}
	if names := cityNames(grp[1].Cities); !slices.Equal(names, []string{"Boulder", "Zephyr"}) {
		t.Errorf("untagged = %v; want [Boulder Zephyr]", names)
	}
	// metro: only Oakland, no untagged bucket.
	if m := got[1].Groups; len(m) != 1 || m[0].Tag != "metro:East Bay" || m[0].Label != "East Bay" || len(m[0].Cities) != 1 {
		t.Errorf("metro groups = %+v", m)
	}
	// state: CA before CO, labels without prefix, no untagged bucket.
	st := got[2].Groups
	if len(st) != 2 || st[0].Tag != "state:CA" || st[0].Label != "CA" || st[1].Tag != "state:CO" {
		t.Fatalf("state groups = %+v", st)
	}
	if names := cityNames(st[0].Cities); !slices.Equal(names, []string{"Alameda", "Oakland"}) {
		t.Errorf("state:CA cities = %v; want [Alameda Oakland]", names)
	}
}

// TestGroupCitiesByDimension_SizeBySize: the size dimension lists its bands
// smallest first, not alphabetically ("100k–500k" would sort before
// "25k–100k"), with any other explicit size value after them.
func TestGroupCitiesByDimension_SizeBySize(t *testing.T) {
	cities := []CityInfo{
		{Name: "A", Tags: []string{"size:500k+"}},
		{Name: "B", Tags: []string{"size:100k–500k"}},
		{Name: "C", Tags: []string{"size:Metro"}},
		{Name: "D", Tags: []string{"size:Under 25k"}},
		{Name: "E", Tags: []string{"size:25k–100k"}},
	}
	var size []CityGroup
	for _, d := range GroupCitiesByDimension(cities) {
		if d.Name == config.SizeTagDimension {
			size = d.Groups
		}
	}
	var labels []string
	for _, g := range size {
		labels = append(labels, g.Label)
	}
	if want := []string{"Under 25k", "25k–100k", "100k–500k", "500k+", "Metro"}; !slices.Equal(labels, want) {
		t.Errorf("size groups %v, want %v", labels, want)
	}
}

// TestGroupCitiesByDimension_DataTagsLast: the dimensions that rate a city's
// data follow the ones that describe the city, each with its best data first.
func TestGroupCitiesByDimension_DataTagsLast(t *testing.T) {
	got := GroupCitiesByDimension([]CityInfo{
		{Name: "A", Tags: []string{"zone:Hot", "widths:Estimated widths", "budget:No budget", "condition:Assumed PCI"}},
		{Name: "B", Tags: []string{"state:CA", "widths:Measured widths", "budget:City budget", "condition:Cited PCI"}},
		{Name: "C", Tags: []string{"budget:Partial budget"}},
		{Name: "D", Tags: []string{"budget:Reported spending"}},
	})
	var names, budgets []string
	for _, d := range got {
		names = append(names, d.Name)
		if d.Name == config.BudgetTagDimension {
			for _, g := range d.Groups {
				budgets = append(budgets, g.Label)
			}
		}
	}
	if want := []string{"group", "state", "zone", "condition", "budget", "widths"}; !slices.Equal(names, want) {
		t.Errorf("dimensions %v, want %v", names, want)
	}
	if want := []string{"City budget", "Partial budget", "Reported spending", "No budget"}; !slices.Equal(budgets, want) {
		t.Errorf("budget values %v, want %v", budgets, want)
	}
}

// TestGroupCitiesByDimension_DefaultAlwaysFirst: a city list with only
// non-default tags still yields the default dimension at index 0 (holding every
// city as untagged), because the selector template reads index 0.
func TestGroupCitiesByDimension_DefaultAlwaysFirst(t *testing.T) {
	got := GroupCitiesByDimension([]CityInfo{{Name: "Denver", Tags: []string{"state:CO"}}})
	if len(got) != 2 || got[0].Name != "group" || len(got[0].Groups) != 1 || got[0].Groups[0].Tag != "" {
		t.Fatalf("got %+v", got)
	}
	if GroupCitiesByDimension(nil) != nil {
		t.Error("nil in should be nil out")
	}
}

// TestGroupCitiesByDimension_Deterministic shuffles the input and runs many
// iterations: output must be byte-identical regardless of input order or map
// iteration order (index.html is diffed across regens).
func TestGroupCitiesByDimension_Deterministic(t *testing.T) {
	base := []CityInfo{
		{Name: "Oakland", Tags: []string{"Bay Area", "state:CA"}},
		{Name: "Alameda", Tags: []string{"bay area", "state:CA"}},
		{Name: "Zed", Tags: []string{"Zeta", "state:CO", "metro:X"}},
		{Name: "Aspen"},
	}
	want, _ := json.Marshal(GroupCitiesByDimension(base))
	for i := range 200 {
		shuffled := make([]CityInfo, len(base))
		copy(shuffled, base)
		for j := range shuffled {
			k := (i*7 + j*3) % len(shuffled)
			shuffled[j], shuffled[k] = shuffled[k], shuffled[j]
		}
		got, _ := json.Marshal(GroupCitiesByDimension(shuffled))
		if string(got) != string(want) {
			t.Fatalf("iteration %d: output differs:\n%s\n%s", i, got, want)
		}
	}
}

// TestTemplateData_CityGroups pins the nil-safe accessor the templates use in
// place of `index .TagDimensions 0`.
func TestTemplateData_CityGroups(t *testing.T) {
	if got := (TemplateData{}).CityGroups(); got != nil {
		t.Errorf("empty TemplateData CityGroups = %v, want nil", got)
	}
	cities := []CityInfo{{Name: "Oakland", Tags: []string{"Bay Area"}}}
	td := TemplateData{Cities: cities, TagDimensions: GroupCitiesByDimension(cities)}
	if got := td.CityGroups(); len(got) != 1 || got[0].Tag != "Bay Area" {
		t.Errorf("CityGroups = %+v", got)
	}
}

// TestSiteDataJS_EmitsTagDimensions: the city list carries tag_dimensions, the
// untagged group dropped and labels stripped of the prefix.
func TestSiteDataJS_EmitsTagDimensions(t *testing.T) {
	cities := []CityInfo{
		{Slug: "oak", Name: "Oakland", Tags: []string{"Bay Area", "state:CA"}},
		{Slug: "den", Name: "Denver</script>"},
	}
	var site struct {
		TagDimensions []jsTagDimension `json:"tag_dimensions"`
	}
	js := siteDataJSON(t, cities)
	if err := json.Unmarshal(js, &site); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, js)
	}
	want := []jsTagDimension{
		{Name: "group", Label: "Group", Values: []jsTagValue{{Tag: "Bay Area", Label: "Bay Area"}}},
		{Name: "state", Label: "State", Values: []jsTagValue{{Tag: "state:CA", Label: "CA"}}},
	}
	if !reflect.DeepEqual(site.TagDimensions, want) {
		t.Errorf("tag_dimensions = %+v, want %+v", site.TagDimensions, want)
	}
	if strings.Contains(string(js), "</script>") {
		t.Errorf("a city name closes a script: %s", js)
	}
	// No cities: [] not null, so the client can read .length.
	if got := string(siteDataJSON(t, nil)); got != `{"cities":[],"tag_dimensions":[]}` {
		t.Errorf("empty city list = %s", got)
	}
}

// TestSiteDataURL: only a multi-city page loads the list, and its URL changes
// with the contents.
func TestSiteDataURL(t *testing.T) {
	a := citySelectFixture("")
	b := a
	b.Cities = a.Cities[1:]
	if a.SiteDataURL() == b.SiteDataURL() {
		t.Error("two different city lists share a URL")
	}
	for _, parse := range []func() (*template.Template, error){ParseIndexTemplate, ParseGameTemplate} {
		for _, tc := range []struct {
			td   TemplateData
			want bool
		}{{a, true}, {TemplateData{}, false}} {
			page, err := RenderPage(parse, tc.td)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(string(page), `<script defer src="`+a.SiteDataURL()+`">`); got != tc.want {
				t.Errorf("page of %d cities loads the city list = %v, want %v", len(tc.td.Cities), got, tc.want)
			}
		}
	}
}

// GroupCitiesByTag (test helper) groups cities by their DEFAULT-dimension tags, the same
// grouping GroupCitiesByDimension gives the default dimension: non-empty tags first, sorted ascending by label, with cities sorted
// ascending by name within each group. A city with multiple tags appears in
// every matching group (multi-membership). Cities with no default-dimension tag
// are collected into a final group (Tag == "") rendered as ungrouped ("Other")
// options. Tags in other dimensions ("state:CA") are ignored here; see
// GroupCitiesByDimension for the per-dimension view. The input slice is not
// mutated. Returns nil when cities is empty.
func GroupCitiesByTag(cities []CityInfo) []CityGroup {
	if len(cities) == 0 {
		return nil
	}
	return groupCitiesInDimension(cities, config.DefaultTagDimension)
}
