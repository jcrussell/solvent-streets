// URL state: ?tab= / ?city= / ?scope= / ?tag= (repeated, dim:value) must round-trip and survive
// back/forward.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load, params, plain, cityOptions } from './harness.mjs';
import { fullData, hexgridJSON, scenariosJSON } from './fixtures.mjs';

test('selecting a city writes it to the URL', async () => {
  const { win, flush } = load({ data: fullData });
  await flush();

  win.selectCity('beta-ca');
  await flush();

  assert.equal(params(win).get('city'), 'beta-ca');
});

test('a deep-linked city is restored on load', async () => {
  const { $, flush } = load({
    data: fullData,
    url: 'https://example.test/index.html?city=gamma-or',
  });
  await flush();

  assert.equal($('#city-select').value, 'gamma-or',
    'the city selector did not adopt ?city=');
});

test('a deep-linked tab is restored on load', async () => {
  const { $, flush } = load({
    data: fullData,
    url: 'https://example.test/index.html?tab=financials',
  });
  await flush();

  const active = $('.tab-btn.active');
  assert.ok(active, 'no active tab');
  assert.equal(active.dataset.tab, 'financials-tab',
    'the active tab did not adopt ?tab=');
});

// ?tab= names a tab. An element id that is not one, or a value that is no
// valid selector, must neither stop the boot nor leave every tab hidden.
for (const tab of ['map', 'city-select', 'stats', 'a"]b']) {
  test('?tab=' + tab + ' is ignored and the dashboard still boots', async () => {
    const errors = [];
    const { $, $$, flush } = load({
      data: fullData,
      url: 'https://example.test/index.html?tab=' + encodeURIComponent(tab),
      before: (w) => w.addEventListener('error', (e) => errors.push(String(e.message))),
    });
    await flush();

    assert.deepEqual(errors, []);
    assert.equal($$('.tab-content.active').length, 1, 'exactly one tab panel is active');
    assert.equal($('.tab-btn.active').dataset.tab, $('.tab-content.active').id);
  });
}

const filter = ($, dim) => $('select.tag-filter[data-dim="' + dim + '"]');

test('tag filters round-trip through the URL on every tab', async () => {
  const { win, $, flush } = load({ data: fullData });
  await flush();

  // The filters live in the top bar and apply everywhere, so they
  // serialize on the Map tab too. Both dimensions are present: "group" from
  // the explicit tags, "state" derived from the ", XX" name suffix.
  win.selectTab('map-tab');
  await flush();
  assert.equal($('#tag-scope'), null, 'tag filtering lives in the per-dimension filters, not a #tag-scope selector');
  assert.equal(filter($, 'group').hidden, false);
  assert.equal(filter($, 'state').hidden, false);

  filter($, 'group').value = 'Metro';
  win.onTagFilterChange();
  await flush();
  assert.deepEqual(params(win).getAll('tag'), ['group:Metro'], 'the filter did not reach the URL in dim:value form');

  filter($, 'state').value = 'state:CA';
  win.onTagFilterChange();
  await flush();
  assert.deepEqual(params(win).getAll('tag'), ['group:Metro', 'state:CA']);
  assert.deepEqual(plain(win.selectedTags), { group: 'Metro', state: 'state:CA' });
});

test('a ?tag= in the default dimension narrows the selector', async () => {
  const { win, $, flush } = load({
    data: fullData,
    url: 'https://example.test/index.html?tag=group:Metro',
  });
  await flush();

  assert.deepEqual(plain(win.selectedTags), { group: 'Metro' });
  assert.equal(filter($, 'group').value, 'Metro');
  assert.deepEqual(cityOptions($('#city-select')), ['alpha-ca', 'beta-ca'], 'Gamma (no Metro tag) must be filtered out');
  assert.ok($('#city-select option[value="alpha-ca"]').dataset.bbox, 'rebuilt options must keep data-bbox for selectCity');
});

test('without ?city=, the data in view follows the selector default, not CITIES[0]', async () => {
  // A ?tag= filter that excludes CITIES[0] (Alpha, flat-alphabetical first)
  // leaves the dropdown defaulting to Gamma. DATA_PREFIX was seeded from
  // CITIES[0], so without the boot-time alignment the page would load Alpha's
  // data under a dropdown naming Gamma.
  const { win, $, flush } = load({
    data: fullData,
    url: 'https://example.test/index.html?tag=state:OR',
  });
  await flush();

  assert.deepEqual(cityOptions($('#city-select')), ['gamma-or'], 'the filter should leave only Gamma');
  assert.equal($('#city-select').value, 'gamma-or');
  assert.equal(win.DATA_PREFIX, 'cities/gamma-or/', 'the data prefix must follow the shown city');
});

test('filtering out the city in view switches to the first visible city', async () => {
  const { win, $, flush } = load({ data: fullData });
  await flush();

  win.selectCity('gamma-or');
  await flush();
  assert.equal(params(win).get('city'), 'gamma-or');

  filter($, 'state').value = 'state:CA';
  win.onTagFilterChange();
  await flush();
  assert.equal($('#city-select').value, 'alpha-ca');
  assert.equal(params(win).get('city'), 'alpha-ca', 'the URL must follow the switched city');
  assert.equal(win.DATA_PREFIX, 'cities/alpha-ca/', 'the data prefix must follow the switched city');
});

test('an empty match keeps the current city and renders a disabled placeholder', async () => {
  const { win, $, flush } = load({ data: fullData });
  await flush();
  win.selectCity('gamma-or');
  await flush();

  filter($, 'group').value = 'Top 50';
  filter($, 'state').value = 'state:OR';
  win.onTagFilterChange();
  await flush();
  const opts = Array.from($('#city-select').options);
  assert.equal(opts.length, 1);
  assert.equal(opts[0].disabled, true);
  assert.equal(win.DATA_PREFIX, 'cities/gamma-or/', 'no match must not switch the data in view');
});

test('a deep-linked city outside the filters wins and the filters are dropped', async () => {
  const { win, $, flush } = load({
    data: fullData,
    url: 'https://example.test/index.html?city=gamma-or&tag=state:CA',
  });
  await flush();

  assert.equal($('#city-select').value, 'gamma-or');
  assert.equal(win.DATA_PREFIX, 'cities/gamma-or/');
  assert.equal(filter($, 'state').value, '', 'the conflicting filter must be reset');
  assert.deepEqual(params(win).getAll('tag'), [], 'replaceState must record the dropped filter');
});

test('scopeCityData ANDs the selected dimensions', async () => {
  const { win, flush } = load({ data: fullData });
  await flush();

  const rows = [{ slug: 'alpha-ca' }, { slug: 'beta-ca' }, { slug: 'gamma-or' }];
  win.applyTagFilters({ group: 'Metro', state: 'state:CA' });
  assert.deepEqual(plain(win.scopeCityData(rows)).map((r) => r.slug), ['alpha-ca', 'beta-ca']);
  win.applyTagFilters({ group: 'Top 50', state: 'state:CA' });
  assert.deepEqual(plain(win.scopeCityData(rows)).map((r) => r.slug), ['beta-ca']);
  win.applyTagFilters({});
  assert.equal(win.scopeCityData(rows).length, 3);
});

test('the Play link carries the city and the filters', async () => {
  const { win, $, flush } = load({ data: fullData });
  await flush();

  filter($, 'group').value = 'Metro';
  win.onTagFilterChange();
  await flush();
  const href = $('a.nav-link').getAttribute('href');
  const q = new URLSearchParams(href.slice(href.indexOf('?') + 1));
  assert.equal(q.get('city'), $('#city-select').value);
  assert.deepEqual(q.getAll('tag'), ['group:Metro']);
});

test('back/forward restores the filter set', async () => {
  const { win, $, flush } = load({ data: fullData });
  await flush();

  filter($, 'group').value = 'Metro';
  win.onTagFilterChange();
  await flush();
  filter($, 'group').value = '';
  win.onTagFilterChange();
  await flush();
  assert.deepEqual(params(win).getAll('tag'), []);

  win.history.back();
  await flush();
  assert.deepEqual(params(win).getAll('tag'), ['group:Metro']);
  assert.deepEqual(plain(win.selectedTags), { group: 'Metro' }, 'going back did not restore the filter');
  assert.equal(filter($, 'group').value, 'Metro', 'the select did not follow the restored filter');
  assert.deepEqual(cityOptions($('#city-select')), ['alpha-ca', 'beta-ca'], 'the selector was not rebuilt for the restored filter');
});

test('back/forward restores prior state', async () => {
  const { win, $, flush } = load({ data: fullData });
  await flush();

  win.selectCity('beta-ca');
  await flush();
  win.selectCity('gamma-or');
  await flush();
  assert.equal(params(win).get('city'), 'gamma-or');

  win.history.back();
  await flush();
  // jsdom fires popstate asynchronously; app.js's handler re-reads the URL.
  assert.equal($('#city-select').value, 'beta-ca',
    'going back did not restore the previous city');
});

test('scope selection round-trips only while the scope row is visible', async () => {
  const { win, doc, get, flush } = load({ data: fullData });
  await flush();

  const row = doc.getElementById('gear-scope-row');
  assert.ok(row, '#gear-scope-row missing from the template');

  row.hidden = true;
  get('Router.push()');
  assert.equal(params(win).get('scope'), null,
    'a hidden scope row must not pin ?scope=');

  row.hidden = false;
  win.selectScope('all', { push: true });
  await flush();
  assert.equal(params(win).get('scope'), 'all');

  // City-only is the default and is never written, visible row or not, so
  // the same view has one URL.
  win.selectScope('city', { push: true });
  await flush();
  assert.equal(params(win).get('scope'), null, 'the default scope must not pin ?scope=city');

  // Back to the ?scope=all entry, then forward to the bare one: the bare URL
  // restores city-only rather than keeping the scope it came from.
  win.history.back();
  await flush();
  assert.equal(doc.querySelector('#scope-toggle button.active').dataset.scope, 'all');
  win.history.forward();
  await flush();
  assert.equal(doc.querySelector('#scope-toggle button.active').dataset.scope, 'city');
});

test('back to a different tab of the same city does not reload the city', async () => {
  // Deep-link a city so every history entry carries ?city=: the reload must not
  // be gated on the entry having a city at all, which a same-city back
  // navigation always does.
  const { win, fetches, fireMap, flush } = load({
    data: fullData,
    url: 'https://example.test/index.html?city=beta-ca',
  });
  await flush();
  fireMap('load');
  await flush();
  const cityLoads = () => fetches().filter((f) => f.endsWith('/meta.json')).length;
  const before = cityLoads();
  assert.ok(before > 0, 'the deep-linked city never loaded');
  const startTab = params(win).get('tab');

  win.selectTab('financials-tab');
  await flush();
  assert.notEqual(params(win).get('tab'), startTab, 'selectTab did not push a new tab');
  win.history.back();
  await flush();

  assert.equal(params(win).get('tab'), startTab, 'going back did not return to the earlier tab');
  assert.equal(cityLoads(), before, 'a tab-only back navigation reloaded the city');
});

// The browser tab names the city in view: the one the
// selector opens on, then whichever city is selected.
test('the tab title follows the selected city', async () => {
  const { win, $, flush } = load({ data: fullData });
  await flush();
  const shown = $('#city-select').selectedOptions[0].textContent.trim();
  assert.ok(shown.length > 0);
  assert.ok(win.document.title.endsWith(shown), 'the title must name the city the selector opened on: ' + win.document.title);
  const site = win.document.title.slice(0, -shown.length);

  // Checked before the city's data load settles: the fixtures serve one
  // meta.json (Alpha's) for every city, so the load would rename it back.
  win.selectCity('gamma-or');
  const gamma = $('#city-select option[value="gamma-or"]').textContent.trim();
  assert.notEqual(gamma, shown);
  assert.equal(win.document.title, site + gamma, 'only the city changes in the title');
  assert.equal($('#panel h2').textContent, gamma);
});

// One shared empty state. The city-scoped tabs give way
// to "No cities match ... Clear filters", the URL names no city (so a reload
// keeps the filters, as /play does), and Clear filters restores the view.
test('no matching city shows the no-match panel; clearing restores the city', async () => {
  const { win, $, flush } = load({ data: fullData });
  await flush();
  win.selectCity('gamma-or');
  await flush();

  filter($, 'group').value = 'Top 50';
  filter($, 'state').value = 'state:OR';
  win.onTagFilterChange();
  await flush();
  assert.ok(win.document.body.classList.contains('no-city-match'));
  assert.equal($('#no-match').hidden, false, 'the Map tab must show the no-match panel');
  // The panel names both filters by the labels their options show.
  const named = ['group', 'state'].map((dim) => filter($, dim).selectedOptions[0].textContent);
  const text = $('#no-match-text').textContent;
  assert.ok(named.every((label) => label.length > 0 && text.includes(label)), 'the panel names the filters: ' + text);
  assert.ok(text.indexOf(named[0]) < text.lastIndexOf(named[1]), text);
  assert.equal(params(win).get('city'), null, 'an empty match must not name a city in the URL');
  assert.deepEqual(params(win).getAll('tag').sort(), ['group:Top 50', 'state:OR'].sort());

  win.selectTab('about-tab');
  assert.equal($('#no-match').hidden, true, 'About is not city-scoped and stays readable');
  win.selectTab('compare-tab');
  await flush();
  assert.equal($('#no-match').hidden, false, 'Compare gets the same empty state');

  $('#no-match-clear').click();
  await flush();
  assert.ok(!win.document.body.classList.contains('no-city-match'));
  assert.equal($('#no-match').hidden, true);
  assert.notEqual($('#city-select').value, '', 'clearing the filters selects a city again');
});

test('a history entry whose tab is no valid selector is ignored', async () => {
  const errors = [];
  const { win, $, flush } = load({ data: fullData,
    before: (w) => w.addEventListener('error', (e) => errors.push(String(e.message))) });
  await flush();
  win.dispatchEvent(new win.PopStateEvent('popstate', { state: { tab: 'a"]b' } }));
  await flush();
  assert.deepEqual(errors, []);
  assert.equal($('.tab-btn.active').dataset.tab, 'map-tab');
});

// The boot replace runs before the city's data reveals the scope row, so a
// deep-linked ?scope=all is written back once the row shows. The hex grid is
// in so the default metric is available and nothing else rewrites the URL.
test('a deep-linked ?scope=all survives the boot replace', async () => {
  const { win, doc, fireMap, flush } = load({
    data: { ...fullData, 'hexgrid.geojson': hexgridJSON },
    url: 'https://example.test/index.html?city=beta-ca&scope=all',
  });
  await flush();
  fireMap('load');
  await flush(12);
  assert.equal(doc.getElementById('gear-scope-row').hidden, false, 'the fixture data has both scopes');
  assert.equal(doc.querySelector('#scope-toggle button.active').dataset.scope, 'all');
  assert.equal(params(win).get('scope'), 'all', 'the deep-linked scope was dropped from the URL');
});

// A tab switch that reveals the scope row pushes one entry for the new tab
// and leaves the one it came from alone, so Back returns to it.
test('a tab switch that reveals the scope row keeps the previous history entry', async () => {
  // A city with every-jurisdiction scenarios only, in a region whose other
  // cities have both: the row stays hidden on the Map tab, the scope in view
  // is 'all', and the Aggregate tab shows the row.
  const data = { 'cities/beta-ca/data/scenarios.json': { all: scenariosJSON.all }, ...fullData };
  const { win, doc, get, flush } = load({ data, url: 'https://example.test/index.html?city=beta-ca&tab=map' });
  await flush();
  assert.equal(doc.getElementById('gear-scope-row').hidden, true, 'the row must start hidden');
  assert.equal(get('currentScope'), 'all');
  const before = win.history.length;

  get('regionHasBothScopes = true');
  win.selectTab('aggregate-tab');
  await flush();
  assert.equal(doc.getElementById('gear-scope-row').hidden, false, 'the tab switch did not reveal the row');
  assert.equal(win.history.length, before + 1, 'want one new history entry');
  assert.equal(params(win).get('tab'), 'aggregate');
  assert.equal(params(win).get('scope'), 'all');

  win.history.back();
  await flush();
  assert.equal(params(win).get('tab'), 'map', 'Back did not return to the Map tab');
});

// ?tab= carries the tab's short name.
test('?tab= is the short tab name', async () => {
  const h = load({ data: fullData, url: 'https://example.test/index.html?tab=materials' });
  await h.flush();
  assert.ok(h.$('#materials-tab').classList.contains('active'), '?tab=materials did not open Materials');
  assert.equal(new URLSearchParams(h.win.location.search).get('tab'), 'materials');
});

// warnings collects what the page logs with console.warn as it boots.
const collectWarnings = (into) => (win) => { win.console.warn = (...args) => into.push(args.join(' ')); };

// An unknown ?tab= (a long element id, a capitalized name, a typo) lands on
// Map, and the console says why, once, as it does for an unknown ?tag=.
test('an unknown ?tab= lands on Map and says so once', async () => {
  for (const bad of ['materials-tab', 'Materials', 'bogus']) {
    const warnings = [];
    const h = load({ data: fullData, url: 'https://example.test/index.html?tab=' + bad, before: collectWarnings(warnings) });
    await h.flush();
    assert.ok(h.$('#map-tab').classList.contains('active'), bad + ' did not land on Map');
    const said = warnings.filter((w) => w.includes('?tab=' + bad));
    assert.equal(said.length, 1, bad + ': ' + JSON.stringify(warnings));
    assert.match(said[0], /materials/, 'the warning does not list the tabs: ' + said[0]);
  }
});

// The page reads its URL more than once as it boots; an unknown ?tag= is
// still reported once.
test('an unknown ?tag= is reported once per load', async () => {
  const warnings = [];
  const h = load({ data: fullData, url: 'https://example.test/index.html?tag=group:Nowhere', before: collectWarnings(warnings) });
  await h.flush();
  assert.equal(warnings.filter((w) => w.includes('?tag=group:Nowhere')).length, 1, JSON.stringify(warnings));
});
