package export

import (
	"bytes"
	"html/template"
	"regexp"
	"strings"
	"testing"
)

// TestDashboardTablistAria asserts the WAI-ARIA tablist pattern is wired
// into the rendered dashboard: the tab row carries role="tablist", each tab
// button carries role="tab"/aria-selected/aria-controls and a unique id,
// and each tab panel carries role="tabpanel"/aria-labelledby pointing at
// the matching button.
func TestDashboardTablistAria(t *testing.T) {
	tmpl := parseDashboardTemplates(t)

	var buf bytes.Buffer
	// Cities populated so the optional Compare tab also renders and is
	// covered by the assertions below.
	if err := tmpl.Execute(&buf, TemplateData{
		Cities: []CityInfo{{Slug: "x", Name: "X"}},
	}); err != nil {
		t.Fatalf("execute index: %v", err)
	}
	out := buf.String()

	// The tab row is a tablist with an accessible name, whatever it says.
	if !regexp.MustCompile(`class="tab-tabs" role="tablist" aria-label="[^"]+"`).MatchString(out) {
		t.Error("tab-tabs missing role=tablist + aria-label")
	}

	tabs := []struct {
		id       string
		panelID  string
		selected string
		tabindex string
	}{
		{"map-tab-btn", "map-tab", "true", "0"},
		{"financials-tab-btn", "financials-tab", "false", "-1"},
		{"materials-tab-btn", "materials-tab", "false", "-1"},
		{"data-tab-btn", "data-tab", "false", "-1"},
		{"compare-tab-btn", "compare-tab", "false", "-1"},
		{"aggregate-tab-btn", "aggregate-tab", "false", "-1"},
		{"config-tab-btn", "config-tab", "false", "-1"},
		{"about-tab-btn", "about-tab", "false", "-1"},
	}
	for _, tc := range tabs {
		btn := `id="` + tc.id + `" role="tab" aria-selected="` + tc.selected + `" aria-controls="` + tc.panelID + `" tabindex="` + tc.tabindex + `"`
		if !strings.Contains(out, btn) {
			t.Errorf("tab button %q missing expected ARIA attributes (looking for %q)", tc.id, btn)
		}
		panel := `id="` + tc.panelID + `" class="tab-content`
		if !strings.Contains(out, panel) {
			t.Errorf("panel %q missing", tc.panelID)
			continue
		}
		labeledBy := `role="tabpanel" aria-labelledby="` + tc.id + `"`
		if !strings.Contains(out, labeledBy) {
			t.Errorf("panel %q missing role=tabpanel aria-labelledby=%q", tc.panelID, tc.id)
		}
	}

	// The Data tab's sections are a tablist of their own. Its buttons and
	// panels must not be page tabs: app.js selects .tab-btn and .tab-content
	// across the whole document.
	if !regexp.MustCompile(`class="subtab-list" id="data-views" role="tablist" aria-label="[^"]+"`).MatchString(out) {
		t.Error("the Data tab's sections are not a named tablist")
	}
	if n := len(regexp.MustCompile(`class="tab-btn[ "]`).FindAllString(out, -1)); n != len(tabs) {
		t.Errorf("%d .tab-btn buttons, want the %d page tabs and no sub-tab among them", n, len(tabs))
	}
}

// TestReducedMotionCSS asserts both pages carry the prefers-reduced-motion
// media query, so animations and transitions are cut for readers who opted
// out at the OS level.
func TestReducedMotionCSS(t *testing.T) {
	for name, parse := range map[string]func() (*template.Template, error){
		"index": ParseIndexTemplate,
		"play":  ParseGameTemplate,
	} {
		t.Run(name, func(t *testing.T) {
			page, err := RenderPage(parse, TemplateData{})
			if err != nil {
				t.Fatalf("render %s: %v", name, err)
			}
			out := string(page)
			if !strings.Contains(out, "@media (prefers-reduced-motion: reduce)") {
				t.Error("missing prefers-reduced-motion media query")
			}
			// Inside the block, at minimum, transition-duration should be capped.
			if !strings.Contains(out, "transition-duration: 0.001ms !important") {
				t.Error("prefers-reduced-motion block does not cap transition-duration")
			}
		})
	}
}

// TestDashboardNarrowViewportCSS asserts the narrow-viewport breakpoint
// is wired into the rendered dashboard so the legend, tabs, financial
// cards, and chart grids reflow on a 375px phone viewport rather than
// overflowing or covering the map.
func TestDashboardNarrowViewportCSS(t *testing.T) {
	tmpl := parseDashboardTemplates(t)

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, TemplateData{
		Cities: []CityInfo{{Slug: "x", Name: "X"}},
	}); err != nil {
		t.Fatalf("execute index: %v", err)
	}
	out := buf.String()

	if !strings.Contains(out, "@media (max-width: 640px)") {
		t.Fatal("missing narrow-viewport media query")
	}
	// Spot-check that the narrow-screen grids (financials cards and
	// chart grids) actually collapse to a single column inside the block.
	for _, s := range []string{
		".headlines { grid-template-columns: 1fr;",
		".chart-grid { grid-template-columns: 1fr;",
		".compare-charts { grid-template-columns: 1fr;",
	} {
		if !strings.Contains(out, s) {
			t.Errorf("narrow-viewport block does not collapse expected grid: %q", s)
		}
	}
}

// TestDashboardErrorBannerAlertRole asserts the error banner announces
// itself to assistive tech the moment it appears.
func TestDashboardErrorBannerAlertRole(t *testing.T) {
	tmpl := parseDashboardTemplates(t)

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, TemplateData{}); err != nil {
		t.Fatalf("execute index: %v", err)
	}
	out := buf.String()

	if !strings.Contains(out, `id="error-banner"`) {
		t.Fatal("error-banner missing")
	}
	if !strings.Contains(out, `role="alert" aria-live="assertive"`) {
		t.Error("error-banner missing role=alert + aria-live=assertive")
	}
}

// TestDashboardCompareChartLabels asserts the four static <canvas>
// elements on the Compare tab carry role=img + aria-label so screen
// readers describe rather than skip them.
func TestDashboardCompareChartLabels(t *testing.T) {
	tmpl := parseDashboardTemplates(t)

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, TemplateData{
		Cities: []CityInfo{{Slug: "x", Name: "X"}},
	}); err != nil {
		t.Fatalf("execute index: %v", err)
	}
	out := buf.String()

	wantChartLabels := []string{
		`id="compare-area-chart" role="img" aria-label="Infrastructure Breakdown chart"`,
		`id="compare-mix-chart" role="img" aria-label="Road Network Composition chart"`,
		// Canvas aria-labels are static HTML (not updated by JS), so they are
		// kept horizon-agnostic; the visible <h3> titles carry the dynamic
		// "N-Year" label set in renderCompare().
		`id="compare-cost-chart" role="img" aria-label="Deferred backlog trajectory chart"`,
		`id="compare-need-chart" role="img" aria-label="Year 1 vs final-year Maintenance Need chart"`,
	}
	for _, s := range wantChartLabels {
		if !strings.Contains(out, s) {
			t.Errorf("missing compare-tab canvas aria-label: %q", s)
		}
	}
}

// TestCitySelectorOptgroups asserts the city selector renders one <optgroup>
// per default-dimension tag (a multi-tag city appears under each) and bare
// <option>s for untagged ("Other") cities, and that the gear menu carries one
// tag filter per dimension (values listed once each, labels without the
// dimension prefix) and no single #tag-scope selector.
func TestCitySelectorOptgroups(t *testing.T) {
	tmpl := parseDashboardTemplates(t)

	cities := []CityInfo{
		{Slug: "san-jose", Name: "San Jose, CA", Tags: []string{"Bay Area", "Top 50", "state:CA"}},
		{Slug: "oakland", Name: "Oakland, CA", Tags: []string{"Bay Area", "state:CA"}},
		{Slug: "denver", Name: "Denver, CO", Tags: []string{"state:CO"}},
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, TemplateData{
		Cities:        cities,
		TagDimensions: GroupCitiesByDimension(cities),
	}); err != nil {
		t.Fatalf("execute index: %v", err)
	}
	out := buf.String()

	if !strings.Contains(out, `<optgroup label="Bay Area">`) {
		t.Error("missing <optgroup label=\"Bay Area\"> for tagged city")
	}
	if !strings.Contains(out, `<optgroup label="Top 50">`) {
		t.Error("missing <optgroup label=\"Top 50\"> for tagged city")
	}
	if !strings.Contains(out, `<option value="oakland"`) {
		t.Error("tagged city option missing")
	}
	// The city with no group tag must render as a bare <option> with no
	// optgroup wrapper; its state tag does not create a selector group.
	if !strings.Contains(out, `<option value="denver"`) {
		t.Error("untagged city option missing")
	}
	// Two optgroups (Bay Area, Top 50); state tags never become optgroups.
	if n := strings.Count(out, "<optgroup"); n != 2 {
		t.Errorf("expected exactly 2 optgroups, got %d", n)
	}
	// A multi-tag city appears once per group it belongs to: San Jose is in
	// both Bay Area and Top 50, so its option renders twice.
	if n := strings.Count(out, `<option value="san-jose"`); n != 2 {
		t.Errorf("expected San Jose option to render twice (Bay Area + Top 50), got %d", n)
	}

	// The top bar holds one filter per dimension beside the city selector,
	// outside the gear menu (one home for them): the group
	// filter lists each value once (not once per city), the state filter lists
	// its values by bare label. The legacy #tag-scope is gone.
	if strings.Contains(out, `id="tag-scope"`) {
		t.Error("legacy #tag-scope selector must not render")
	}
	bar := strings.Index(out, `id="topbar-filters"`)
	if bar < 0 {
		t.Fatal("missing the top-bar tag filters")
	}
	if gear := strings.Index(out, `id="gear-menu"`); gear < 0 || bar > gear {
		t.Error("the tag filters are not in the top bar, ahead of the gear menu")
	}
	if strings.Contains(out, `id="gear-cities-row"`) {
		t.Error("the gear menu still carries a Cities row")
	}
	if n := strings.Count(out, `class="filter-status"`); n != 2 {
		t.Errorf("expected a filter status line on Compare and Aggregate, got %d", n)
	}
	if !strings.Contains(out, `class="tag-filter" data-dim="group"`) || !strings.Contains(out, `class="tag-filter" data-dim="state"`) {
		t.Error("missing a tag-filter select for the group or state dimension")
	}
	// The group filter's accessible name names its dimension, and its first
	// option, the default, is the empty value that filters nothing.
	group := tagFilterTag(t, out, "group")
	if !regexp.MustCompile(`aria-label="[^"]*Group[^"]*"`).MatchString(group) {
		t.Errorf("group filter %s has no aria-label naming its dimension", group)
	}
	if !regexp.MustCompile(regexp.QuoteMeta(group) + `<option value="">[^<]*Group[^<]*</option>`).MatchString(out) {
		t.Error("group filter does not open with an empty-value default option naming its dimension")
	}
	if n := strings.Count(out, `<option value="Bay Area">Bay Area</option>`); n != 1 {
		t.Errorf("expected one Bay Area filter option, got %d", n)
	}
	if n := strings.Count(out, `<option value="state:CA">CA</option>`); n != 1 {
		t.Errorf("expected one state:CA filter option labeled CA, got %d", n)
	}
	if tagFilterHidden(group) {
		t.Error("the two-value group filter must not be hidden")
	}

	// The play page carries the same filters next to its own city selector.
	game, err := ParseGameTemplate()
	if err != nil {
		t.Fatalf("parse game: %v", err)
	}
	buf.Reset()
	if err := game.Execute(&buf, TemplateData{Cities: cities, TagDimensions: GroupCitiesByDimension(cities)}); err != nil {
		t.Fatalf("execute game: %v", err)
	}
	if !strings.Contains(buf.String(), `class="tag-filter" data-dim="state"`) {
		t.Error("play page missing the tag filters")
	}
}

// TestCitySelector_NoFilterRowWithoutChoice: a dimension with a single value
// cannot narrow anything, so when no dimension offers two or more values the
// Cities row is omitted entirely (HasTagFilters), and a single-value dimension
// alongside a real one renders hidden.
func TestCitySelector_NoFilterRowWithoutChoice(t *testing.T) {
	tmpl := parseDashboardTemplates(t)

	oneValue := []CityInfo{
		{Slug: "a", Name: "Alameda, CA", Tags: []string{"state:CA"}},
		{Slug: "b", Name: "Berkeley, CA", Tags: []string{"state:CA"}},
	}
	var buf bytes.Buffer
	td := TemplateData{Cities: oneValue, TagDimensions: GroupCitiesByDimension(oneValue)}
	if td.HasTagFilters() {
		t.Error("HasTagFilters() = true for a single-value dimension")
	}
	if err := tmpl.Execute(&buf, td); err != nil {
		t.Fatalf("execute: %v", err)
	}
	for _, id := range []string{`id="topbar-filters"`, `id="filter-btn"`, `class="filter-status"`, `class="tag-filter"`} {
		if strings.Contains(buf.String(), id) {
			t.Errorf("%s rendered although no filter offers a choice", id)
		}
	}

	mixed := []CityInfo{
		{Slug: "a", Name: "Alameda, CA", Tags: []string{"Bay Area", "state:CA"}},
		{Slug: "b", Name: "Boulder, CA", Tags: []string{"Front Range", "state:CA"}},
	}
	buf.Reset()
	td = TemplateData{Cities: mixed, TagDimensions: GroupCitiesByDimension(mixed)}
	if !td.HasTagFilters() {
		t.Error("HasTagFilters() = false although the group dimension has two values")
	}
	if err := tmpl.Execute(&buf, td); err != nil {
		t.Fatalf("execute: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, `id="topbar-filters"`) {
		t.Error("tag filters missing although the group dimension offers a choice")
	}
	if !tagFilterHidden(tagFilterTag(t, out, "state")) {
		t.Error("single-value state filter must render hidden")
	}
	if tagFilterHidden(tagFilterTag(t, out, "group")) {
		t.Error("the two-value group filter must not be hidden")
	}
}

// tagFilterTag returns the opening <select> tag of the first tag filter for
// dimension dim in the rendered page.
func tagFilterTag(t *testing.T, out, dim string) string {
	t.Helper()
	tag := regexp.MustCompile(`<select class="tag-filter" data-dim="` + regexp.QuoteMeta(dim) + `"[^>]*>`).FindString(out)
	if tag == "" {
		t.Fatalf("no tag-filter select for the %s dimension", dim)
	}
	return tag
}

// tagFilterHidden reports whether a tag filter's opening tag carries the
// hidden attribute.
func tagFilterHidden(tag string) bool {
	return regexp.MustCompile(`\shidden(\s|>|=)`).MatchString(tag)
}

// TestLayerTogglesInGearMenu asserts the #toggles container lives inside the
// #gear-menu popover (under a "Layers" row), not inside the stats panel. The
// change-handler selector "#toggles input" resolves because #toggles exists.
func TestLayerTogglesInGearMenu(t *testing.T) {
	tmpl := parseDashboardTemplates(t)

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, TemplateData{}); err != nil {
		t.Fatalf("execute index: %v", err)
	}
	out := buf.String()

	gearStart := strings.Index(out, `id="gear-menu"`)
	gearEnd := strings.Index(out, `id="map-tab"`)
	if gearStart < 0 || gearEnd < 0 || gearEnd <= gearStart {
		t.Fatalf("could not locate gear-menu/map-tab boundaries (start=%d end=%d)", gearStart, gearEnd)
	}
	gearMarkup := out[gearStart:gearEnd]

	if !strings.Contains(gearMarkup, `id="toggles"`) {
		t.Error("#toggles is not inside the gear-menu markup")
	}
	if !strings.Contains(gearMarkup, `id="gear-toggles-row"`) {
		t.Error("gear-toggles-row missing from gear-menu")
	}

	// The stats panel (after the gear menu) must not contain #toggles.
	statsMarkup := out[gearEnd:]
	if strings.Contains(statsMarkup, `id="toggles"`) {
		t.Error("#toggles still present outside the gear menu (stats panel)")
	}

	// Exactly one #toggles in the whole document (the moved one).
	if n := strings.Count(out, `id="toggles"`); n != 1 {
		t.Errorf("expected exactly one #toggles, got %d", n)
	}
}

// TestRegionSelectControl asserts the drag-to-select-region control and its
// supporting markup render and the template parses: the "Select Region"
// button, the rubber-band overlay div, and the region-result card class the
// JS injects (.region-detail) all exist.
func TestRegionSelectControl(t *testing.T) {
	tmpl := parseDashboardTemplates(t)

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, TemplateData{}); err != nil {
		t.Fatalf("execute index: %v", err)
	}
	out := buf.String()

	if !strings.Contains(out, `id="region-select-btn"`) {
		t.Error("missing region-select button")
	}
	// The button has visible text as its accessible name, whatever it says.
	if !regexp.MustCompile(`<button id="region-select-btn"[^>]*>\s*[^<\s][^<]*</button>`).MatchString(out) {
		t.Error("region-select button label missing")
	}
	if !strings.Contains(out, `id="region-rubberband"`) {
		t.Error("missing rubber-band overlay div")
	}
	// The result-card container class the JS injects must be styled/present
	// in the rendered output (CSS rule) so the panel renders correctly.
	if !strings.Contains(out, ".region-detail") {
		t.Error("missing .region-detail styling/markup for the result card")
	}
}

// TestDashboardFormLabelAssociations asserts both pages' form controls carry
// a <label for=...> or an aria-label rather than relying on visual proximity
// alone, and that each toggle group's buttons state which one is pressed.
func TestDashboardFormLabelAssociations(t *testing.T) {
	cities := []CityInfo{{Name: "Alpha", Slug: "alpha"}, {Name: "Beta", Slug: "beta"}}
	data := TemplateData{Cities: cities}
	tmpl := parseDashboardTemplates(t)

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		t.Fatalf("execute index: %v", err)
	}
	index := buf.String()

	game, err := ParseGameTemplate()
	if err != nil {
		t.Fatalf("parse game: %v", err)
	}
	buf.Reset()
	if err := game.Execute(&buf, data); err != nil {
		t.Fatalf("execute game: %v", err)
	}
	play := buf.String()

	for page, want := range map[string][]string{
		"index": {
			`<label for="budget-slider">`,
			`<label for="pci-slider">`,
			`<select id="city-select" aria-label="City"`,
		},
		"play": {
			`<label for="brush-size">`,
			`<label for="start-budget-slider"`,
			`<select id="city-select" aria-label="City"`,
			`id="horizon-buttons" role="group" aria-labelledby="horizon-label"`,
		},
	} {
		out := map[string]string{"index": index, "play": play}[page]
		for _, s := range want {
			if !strings.Contains(out, s) {
				t.Errorf("%s: missing form label association: %q", page, s)
			}
		}
	}

	// Every button of a toggle group states aria-pressed from the start; the
	// pages' scripts keep it in step with .active (PvmtCommon.markPressed).
	groupButtons := regexp.MustCompile(`(?s)id="(scope-toggle|units-toggle|strategy-buttons|speed-buttons|horizon-buttons)"[^>]*>(.*?)</div>`)
	button := regexp.MustCompile(`<button[^>]*>`)
	for page, out := range map[string]string{"index": index, "play": play} {
		for _, m := range groupButtons.FindAllStringSubmatch(out, -1) {
			buttons := button.FindAllString(m[2], -1)
			if len(buttons) < 2 {
				t.Errorf("%s #%s: %d buttons found; the group markup moved", page, m[1], len(buttons))
			}
			for _, b := range buttons {
				pressed := strings.Contains(b, `aria-pressed="true"`)
				if !pressed && !strings.Contains(b, `aria-pressed="false"`) {
					t.Errorf("%s #%s: button without aria-pressed: %s", page, m[1], b)
				}
				if active := strings.Contains(b, `class="active"`) || strings.Contains(b, `btn active`); active != pressed {
					t.Errorf("%s #%s: .active and aria-pressed disagree: %s", page, m[1], b)
				}
			}
		}
	}
	for page, groups := range map[string][]string{"index": {"scope-toggle", "units-toggle", "strategy-buttons"}, "play": {"speed-buttons", "horizon-buttons"}} {
		out := map[string]string{"index": index, "play": play}[page]
		for _, g := range groups {
			if !strings.Contains(out, `id="`+g+`"`) {
				t.Errorf("%s: no #%s to check", page, g)
			}
		}
	}
}
