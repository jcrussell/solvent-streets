// URL state: ?tab= / ?city= / ?scope= / ?tag= (repeated, dim:value) must round-trip and survive
// back/forward.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load, openCity, params, plain, cityOptions } from './harness.mjs';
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
    url: 'https://example.test/index.html?tab=forecast',
  });
  await flush();

  const active = $('.tab-btn.active');
  assert.ok(active, 'no active tab');
  assert.equal(active.dataset.tab, 'forecast-tab',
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

// addFilter picks tag in Explore's filter list.
async function addFilter(h, tag) {
  const add = h.$('#explore-tab .filter-add');
  add.value = tag;
  add.dispatchEvent(new h.win.Event('change'));
  await h.flush();
}

test('tag filters round-trip through the URL on every tab', async () => {
  const h = load({ data: fullData });
  const { win, flush } = h;
  await flush();

  // The filters apply everywhere, so they serialize on the Map tab too.
  win.selectTab('map-tab');
  await addFilter(h, 'Metro');
  assert.deepEqual(params(win).getAll('tag'), ['group:Metro'], 'the filter did not reach the URL in dim:value form');
  await addFilter(h, 'state:CA');
  assert.deepEqual(params(win).getAll('tag'), ['group:Metro', 'state:CA']);
  assert.deepEqual(plain(win.selectedTags), { group: ['Metro'], state: ['state:CA'] });
});

test('repeated ?tag= values in one dimension show the cities with any of them', async () => {
  const { win, $, flush } = load({
    data: fullData,
    url: 'https://example.test/index.html?tag=state:CA&tag=state:OR&tag=group:Metro',
  });
  await flush();

  assert.deepEqual(plain(win.selectedTags), { group: ['Metro'], state: ['state:CA', 'state:OR'] });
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

test('filtering never changes the city in view', async () => {
  const h = load({ data: fullData });
  const { win, $, flush } = h;
  await flush();
  win.selectCity('gamma-or');
  await flush();

  await addFilter(h, 'state:CA');
  assert.equal($('#city-select').value, 'gamma-or');
  assert.equal(params(win).get('city'), 'gamma-or');
  assert.equal(win.DATA_PREFIX, 'cities/gamma-or/');
  assert.deepEqual(cityOptions($('#city-select')), ['gamma-or', 'alpha-ca', 'beta-ca'], 'the city in view is listed first');

  // Leaving it drops its extra entry; going back lists it again.
  win.selectCity('beta-ca');
  await flush();
  assert.deepEqual(cityOptions($('#city-select')), ['alpha-ca', 'beta-ca']);
  win.history.back();
  await flush();
  assert.equal($('#city-select').value, 'gamma-or');
  assert.equal(win.DATA_PREFIX, 'cities/gamma-or/');
});

test('a deep-linked city outside the filters is shown, and the filters stay', async () => {
  const { win, $, flush } = load({
    data: fullData,
    url: 'https://example.test/index.html?city=gamma-or&tag=state:CA',
  });
  await flush();

  assert.equal($('#city-select').value, 'gamma-or');
  assert.equal(win.DATA_PREFIX, 'cities/gamma-or/');
  assert.deepEqual(params(win).getAll('tag'), ['state:CA']);
});

test('scopeCityData keeps the cities the filters let through', async () => {
  const { win, flush } = load({ data: fullData });
  await flush();

  const rows = [{ slug: 'alpha-ca' }, { slug: 'beta-ca' }, { slug: 'gamma-or' }];
  win.applyFilters({ group: ['Metro'], state: ['state:CA'] });
  assert.deepEqual(plain(win.scopeCityData(rows)).map((r) => r.slug), ['alpha-ca', 'beta-ca']);
  win.applyFilters({ group: ['Top 50'], state: ['state:CA'] });
  assert.deepEqual(plain(win.scopeCityData(rows)).map((r) => r.slug), ['beta-ca']);
  win.applyFilters({});
  assert.equal(win.scopeCityData(rows).length, 3);
});

test('the Play link carries the city and the filters', async () => {
  const h = load({ data: fullData });
  const { $, flush } = h;
  await flush();

  await addFilter(h, 'Metro');
  const href = $('a.nav-link').getAttribute('href');
  const q = new URLSearchParams(href.slice(href.indexOf('?') + 1));
  assert.equal(q.get('city'), $('#city-select').value);
  assert.deepEqual(q.getAll('tag'), ['group:Metro']);
});

test('back/forward restores the filter set', async () => {
  const h = load({ data: fullData });
  const { win, $, flush } = h;
  await flush();

  await addFilter(h, 'Metro');
  $('#filter-chip').click();
  await flush();
  assert.deepEqual(params(win).getAll('tag'), []);

  win.history.back();
  await flush();
  assert.deepEqual(params(win).getAll('tag'), ['group:Metro']);
  assert.deepEqual(plain(win.selectedTags), { group: ['Metro'] }, 'going back did not restore the filter');
  assert.equal($('#filter-chip').hidden, false, 'the chip did not follow the restored filter');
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

  const row = doc.getElementById('scope-toggle');
  assert.ok(row, '#scope-toggle missing from the template');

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

  win.selectTab('forecast-tab');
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

test('a history entry whose tab is no valid selector is ignored', async () => {
  const errors = [];
  const { win, $, flush } = load({ data: fullData,
    before: (w) => w.addEventListener('error', (e) => errors.push(String(e.message))) });
  await flush();
  win.dispatchEvent(new win.PopStateEvent('popstate', { state: { tab: 'a"]b' } }));
  await flush();
  assert.deepEqual(errors, []);
  assert.equal($('.tab-btn.active').dataset.tab, 'summary-tab');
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
  assert.equal(doc.getElementById('scope-toggle').hidden, false, 'the fixture data has both scopes');
  assert.equal(doc.querySelector('#scope-toggle button.active').dataset.scope, 'all');
  assert.equal(params(win).get('scope'), 'all', 'the deep-linked scope was dropped from the URL');
});

// A tab switch that reveals the scope row pushes one entry for the new tab
// and leaves the one it came from alone, so Back returns to it.
test('a tab switch that reveals the scope row keeps the previous history entry', async () => {
  // A city with every-jurisdiction scenarios only, in a region whose other
  // cities have both: the row stays hidden on the Map tab, the scope in view
  // is 'all', and the Totals page shows the row.
  const data = { 'cities/beta-ca/data/scenarios.json': { all: scenariosJSON.all }, ...fullData };
  const { win, doc, get, flush } = load({ data, url: 'https://example.test/index.html?city=beta-ca&tab=map' });
  await flush();
  assert.equal(doc.getElementById('scope-toggle').hidden, true, 'the row must start hidden');
  assert.equal(get('currentScope'), 'all');
  const before = win.history.length;

  get('regionHasBothScopes = true');
  win.selectTab('totals-tab');
  await flush();
  assert.equal(doc.getElementById('scope-toggle').hidden, false, 'the tab switch did not reveal the row');
  assert.equal(win.history.length, before + 1, 'want one new history entry');
  assert.equal(params(win).get('tab'), 'totals');
  assert.equal(params(win).get('scope'), 'all');

  win.history.back();
  await flush();
  assert.equal(params(win).get('tab'), 'map', 'Back did not return to the Map tab');
});

// ?tab= carries the page's short name and ?view= its section's.
test('?tab= is the short page name, and ?view= the section of it', async () => {
  const h = load({ data: fullData, url: 'https://example.test/index.html?tab=forecast&view=materials' });
  await h.flush();
  assert.ok(h.$('#forecast-tab').classList.contains('active'), '?tab=forecast did not open Forecast');
  assert.equal(h.$('#forecast-view-materials').hidden, false, '?view=materials did not open Materials');
  const q = new URLSearchParams(h.win.location.search);
  assert.deepEqual([q.get('tab'), q.get('view')], ['forecast', 'materials']);
  // The first section is the default and stays out of the address bar.
  h.$('#forecast-view-money-btn').click();
  await h.flush();
  assert.equal(new URLSearchParams(h.win.location.search).get('view'), null);
});

// Every page name and query variable is one word, so an address reads and
// types easily.
test('page names and query variables are single words', async () => {
  const h = load({ data: fullData });
  await h.flush();
  for (const b of h.$$('.tab-btn')) {
    assert.match(b.textContent.trim(), /^[A-Z][a-z]+$/, 'page label');
    const q = new URL(b.href).searchParams;
    assert.match(q.get('tab'), /^[a-z]+$/, 'page name');
    for (const k of q.keys()) assert.match(k, /^[a-z]+$/, 'query variable');
  }
  for (const b of h.$$('.subtab-btn')) assert.match(b.dataset.view, /^[a-z]+$/, 'section name');
});

// warnings collects what the page logs with console.warn as it boots.
const collectWarnings = (into) => (win) => { win.console.warn = (...args) => into.push(args.join(' ')); };

// An unknown ?tab= (a long element id, a capitalized name, a typo) lands on
// Summary, and the console says why, once, as it does for an unknown ?tag=.
test('an unknown ?tab= lands on Summary and says so once', async () => {
  for (const bad of ['forecast-tab', 'Forecast', 'bogus']) {
    const warnings = [];
    const h = load({ data: fullData, url: 'https://example.test/index.html?tab=' + bad, before: collectWarnings(warnings) });
    await h.flush();
    assert.ok(h.$('#summary-tab').classList.contains('active'), bad + ' did not land on Summary');
    const said = warnings.filter((w) => w.includes('?tab=' + bad));
    assert.equal(said.length, 1, bad + ': ' + JSON.stringify(warnings));
    assert.match(said[0], /forecast/, 'the warning does not list the tabs: ' + said[0]);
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

test('a link to a section of About opens at that section', async () => {
  const scrolled = [];
  const h = load({ data: fullData, url: 'https://example.test/index.html?tab=about#how-the-forecast-works',
    beforeParse(win) { win.Element.prototype.scrollIntoView = function () { scrolled.push(this.id); }; } });
  await h.flush();
  assert.deepEqual(scrolled, ['how-the-forecast-works']);
});

test('Back points the links to other pages at what it returns to', async () => {
  const h = await openCity({ data: fullData, url: 'https://example.test/index.html?city=alpha-ca&tab=data' });
  h.$('#scope-toggle').hidden = false;
  const linked = (key) => ['#map-tab-btn', '#summary-outline'].map((sel) =>
    new URL(h.$(sel).getAttribute('href'), h.win.location.href).searchParams.get(key));
  h.win.selectScope('all');
  await h.flush();
  assert.deepEqual(linked('scope'), ['all', 'all']);
  h.win.history.back();
  await h.flush();
  assert.equal(params(h.win).get('scope'), null);
  assert.deepEqual(linked('scope'), [null, null], 'the links still carry the scope left');
  assert.deepEqual(linked('city'), ['alpha-ca', 'alpha-ca']);
});
