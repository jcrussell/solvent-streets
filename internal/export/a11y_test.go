package export

import (
	"bytes"
	"html/template"
	"regexp"
	"strings"
	"testing"
)

// TestDashboardNavAria asserts the navigation's ARIA in the rendered
// dashboard: the pages are buttons in a named nav, the one
// in view marked with aria-current, each page is a region named by its
// button, and the Data tab's sections are a tablist.
func TestDashboardNavAria(t *testing.T) {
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

	// The pages are buttons in a named nav, not a tablist: on a narrow
	// screen they are a menu. The one in view is marked with aria-current.
	if !regexp.MustCompile(`<nav class="site-nav" id="site-nav" aria-label="[^"]+"`).MatchString(out) {
		t.Error("the pages are not in a named nav")
	}

	tabs := []string{"summary", "map", "forecast", "data", "explore", "compare", "totals", "about"}
	for _, name := range tabs {
		current := ""
		if name == "summary" {
			current = ` aria-current="page"`
		}
		btn := `data-tab="` + name + `-tab" id="` + name + `-tab-btn"` + current + `>`
		if !strings.Contains(out, btn) {
			t.Errorf("page button %q missing expected attributes (looking for %q)", name, btn)
		}
		panel := regexp.MustCompile(`id="` + name + `-tab" class="tab-content[^"]*" role="region" tabindex="-1" aria-labelledby="` + name + `-tab-btn"`)
		if !panel.MatchString(out) {
			t.Errorf("panel %q is not a focusable region named by its button", name)
		}
	}

	// Every group's heading and the sidebar the menu button opens exist.
	for _, m := range regexp.MustCompile(`aria-(?:labelledby|controls)="(nav-[^"]+|site-nav)"`).FindAllStringSubmatch(out, -1) {
		if !strings.Contains(out, `id="`+m[1]+`"`) {
			t.Errorf("the nav refers to #%s, which is not on the page", m[1])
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

// TestSingleCityNav asserts a one-city page has no group of pages about many.
func TestSingleCityNav(t *testing.T) {
	var buf bytes.Buffer
	if err := parseDashboardTemplates(t).Execute(&buf, TemplateData{}); err != nil {
		t.Fatalf("execute index: %v", err)
	}
	if out := buf.String(); strings.Contains(out, `id="nav-cities-heading"`) || strings.Contains(out, `id="explore-tab-btn"`) {
		t.Error("a single-city page shows the All cities group")
	}
}

// TestReducedMotionCSS asserts both pages link the stylesheet with the
// prefers-reduced-motion media query, so animations and transitions are cut
// for readers who opted out at the OS level.
func TestReducedMotionCSS(t *testing.T) {
	for _, want := range []string{"@media (prefers-reduced-motion: reduce)", "transition-duration: 0.001ms !important"} {
		if !strings.Contains(string(commonCSS), want) {
			t.Errorf("common.css lacks %q", want)
		}
	}
	for name, parse := range map[string]func() (*template.Template, error){
		"index": ParseIndexTemplate,
		"play":  ParseGameTemplate,
	} {
		page, err := RenderPage(parse, TemplateData{})
		if err != nil {
			t.Fatalf("render %s: %v", name, err)
		}
		if !strings.Contains(string(page), `<link rel="stylesheet" href="common.css">`) {
			t.Errorf("%s does not link common.css", name)
		}
	}
}

// TestDashboardNarrowViewportCSS asserts the dashboard's stylesheet has the
// narrow-viewport breakpoint, so the legend, tabs, financial cards, and chart
// grids reflow on a 375px phone viewport rather than overflowing or covering
// the map, and that the page applies narrow.css below the width its own
// controls need.
func TestDashboardNarrowViewportCSS(t *testing.T) {
	for want, td := range map[string]TemplateData{
		`href="narrow.css" media="(max-width: 1250px)"`: {Cities: []CityInfo{{Slug: "x", Name: "X"}}},
		`href="narrow.css" media="(max-width: 800px)"`:  {},
	} {
		page, err := RenderPage(ParseIndexTemplate, td)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(page), want) {
			t.Errorf("a dashboard of %d cities lacks %s", len(td.Cities), want)
		}
	}
	out := string(indexCSS)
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
		`id="compare-mix-chart" role="img" aria-label="Road network composition chart"`,
		// Canvas aria-labels are static HTML (not updated by JS), so they are
		// kept horizon-agnostic; the visible <h3> titles carry the dynamic
		// "N-Year" label set in renderCompare().
		`id="compare-cost-chart" role="img" aria-label="Deferred backlog per unit of area by year, a line for each column"`,
		`id="compare-need-chart" role="img" aria-label="Year 1 and final-year need per unit of area, a pair of bars for each column"`,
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

	// The filters are edited in the gear menu and on the tabs they scope; the
	// top bar has only the chip that says they are on.
	bar, gear := strings.Index(out, `id="filter-chip"`), strings.Index(out, `id="gear-menu"`)
	if bar < 0 || gear < 0 || bar > gear {
		t.Error("the filter chip is not in the top bar, ahead of the gear menu")
	}
	if !strings.Contains(out[gear:], `class="filter-control"`) {
		t.Error("the gear menu has no filter control")
	}
	if strings.Count(out, `class="filter-control"`) != strings.Count(out, `class="filter-add" aria-label=`) {
		t.Error("a filter control's list has no accessible name")
	}

	// The play page has the chip, beside its own city selector, and no control.
	game, err := ParseGameTemplate()
	if err != nil {
		t.Fatalf("parse game: %v", err)
	}
	buf.Reset()
	if err := game.Execute(&buf, TemplateData{Cities: cities, TagDimensions: GroupCitiesByDimension(cities)}); err != nil {
		t.Fatalf("execute game: %v", err)
	}
	if !strings.Contains(buf.String(), `id="filter-chip"`) || strings.Contains(buf.String(), `class="filter-control"`) {
		t.Error("the play page should have the filter chip and no filter control")
	}
}

// TestCitySelector_NoFilterRowWithoutChoice: a dimension with a single value
// cannot narrow anything, so when no dimension offers two or more values the
// page has no filter controls at all (HasTagFilters).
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
	for _, id := range []string{`id="filter-chip"`, `class="filter-control"`, `id="gear-filter-row"`} {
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
	if !strings.Contains(buf.String(), `class="filter-control"`) {
		t.Error("filter controls missing although the group dimension offers a choice")
	}
}

// TestLayerTogglesInMapToolbar asserts the #toggles container lives in the
// map toolbar's Layers list, the map's own control, and that the gear menu
// holds only preferences: no layers, filters or jurisdiction.
func TestLayerTogglesInMapToolbar(t *testing.T) {
	tmpl := parseDashboardTemplates(t)

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, TemplateData{Cities: []CityInfo{{Slug: "x", Name: "X"}}}); err != nil {
		t.Fatalf("execute index: %v", err)
	}
	out := buf.String()

	gearStart := strings.Index(out, `id="gear-menu"`)
	toolbarStart := strings.Index(out, `id="map-toolbar"`)
	toolbarEnd := strings.Index(out, `id="region-rubberband"`)
	if gearStart < 0 || toolbarStart <= gearStart || toolbarEnd <= toolbarStart {
		t.Fatalf("could not locate the gear menu and map toolbar (gear=%d toolbar=%d end=%d)", gearStart, toolbarStart, toolbarEnd)
	}
	if toolbar := out[toolbarStart:toolbarEnd]; !strings.Contains(toolbar, `id="layers-menu"`) || !strings.Contains(toolbar, `id="toggles"`) {
		t.Error("#toggles is not inside the map toolbar's Layers list")
	}
	if n := strings.Count(out, `id="toggles"`); n != 1 {
		t.Errorf("expected exactly one #toggles, got %d", n)
	}
	gear := out[gearStart:strings.Index(out, `<main`)]
	for _, notHere := range []string{`id="toggles"`, `class="filter-control"`, `id="scope-toggle"`} {
		if strings.Contains(gear, notHere) {
			t.Errorf("the gear menu holds %s, which is not a preference", notHere)
		}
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
	// The result-card container class the JS injects is styled.
	if !strings.Contains(string(indexCSS), ".region-detail") {
		t.Error("index.css has no .region-detail rule for the result card")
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
			`<label for="pci-slider"`,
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
