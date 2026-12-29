// URL state: the path is the page, and ?tab= / ?scope= / ?tag= (repeated,
// dim:value) must round-trip and survive back/forward.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load, openCity, params, plain, cityOptions } from './harness.mjs';
import { fullData, hexgridJSON } from './fixtures.mjs';

test('a page is its address\'s city, on the tab the address names', async () => {
  const h = load({ data: fullData, url: '/cities/gamma-or/?tab=forecast' });
  await h.flush();
  assert.equal(h.$('#city-select').value, 'gamma-or');
  assert.equal(h.$('.tab-btn.active').dataset.tab, 'forecast-tab');
  h.fireMap('style.load');
  await h.flush(12);
  const files = h.fetches().filter((f) => f.includes('/data/'));
  assert.ok(files.length > 0 && files.every((f) => f.includes('cities/gamma-or/data/')), files.join(', '));
});

// Every page has one address: its folder, with the default tab left out.
test('the default tab and settings leave the address bare', async () => {
  const h = load({ data: fullData, url: '/cities/alpha-ca/?tab=summary&scope=city' });
  await h.flush();
  assert.equal(h.win.location.pathname + h.win.location.search, '/cities/alpha-ca/');
  h.win.selectTab('map-tab');
  assert.equal(h.win.location.search, '?tab=map');
  h.win.selectTab('summary-tab');
  assert.equal(h.win.location.pathname + h.win.location.search, '/cities/alpha-ca/');
});

// ?tab= names a tab. An element id that is not one, or a value that is no
// valid selector, must neither stop the boot nor leave every tab hidden.
for (const tab of ['bogus', 'about', 'city-select', 'stats', 'a"]b']) {
  test('?tab=' + tab + ' is ignored and the dashboard still boots', async () => {
    const errors = [];
    const { $, $$, flush } = load({
      data: fullData,
      url: '/cities/alpha-ca/?tab=' + encodeURIComponent(tab),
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

test('tag filters round-trip through the URL', async () => {
  const h = load({ data: fullData, url: '/explore/' });
  const { win, flush } = h;
  await flush();
  await addFilter(h, 'Metro');
  assert.deepEqual(params(win).getAll('tag'), ['group:Metro'], 'the filter did not reach the URL in dim:value form');
  await addFilter(h, 'state:CA');
  assert.deepEqual(params(win).getAll('tag'), ['group:Metro', 'state:CA']);
  assert.deepEqual(plain(win.selectedTags), { group: ['Metro'], state: ['state:CA'] });
});

test('repeated ?tag= values in one dimension show the cities with any of them', async () => {
  const { win, $, flush } = load({
    data: fullData,
    url: '/cities/alpha-ca/?tag=state:CA&tag=state:OR&tag=group:Metro',
  });
  await flush();

  assert.deepEqual(plain(win.selectedTags), { group: ['Metro'], state: ['state:CA', 'state:OR'] });
  assert.deepEqual(cityOptions($('#city-select')), ['alpha-ca', 'beta-ca'], 'Gamma (no Metro tag) must be filtered out');
});

test('a city outside the filters is shown, listed first, and the filters stay', async () => {
  const { win, $, flush } = load({ data: fullData, url: '/cities/gamma-or/?tag=state:CA' });
  await flush();
  assert.equal($('#city-select').value, 'gamma-or');
  assert.deepEqual(cityOptions($('#city-select')), ['gamma-or', 'alpha-ca', 'beta-ca']);
  assert.equal(win.location.pathname, '/cities/gamma-or/');
  assert.deepEqual(params(win).getAll('tag'), ['state:CA']);
  // Clearing them leaves the reader on the same page.
  $('#filter-chip').click();
  await flush();
  assert.equal(win.location.pathname + win.location.search, '/cities/gamma-or/');
  assert.equal(win.__went, undefined);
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

// Links between pages carry how the reader is viewing (filters, scope), so a
// page load does not lose it.
test('the links to other pages carry the filters and the scope', async () => {
  const h = load({ data: fullData, url: '/cities/beta-ca/?tab=forecast&scope=all&tag=group:Metro&budget=5000000' });
  await h.flush(12);
  const to = (sel) => { const u = new URL(h.$(sel).href); return u.pathname + u.search; };
  assert.equal(to('a.nav-link'), '/cities/beta-ca/play/?tag=group%3AMetro');
  assert.equal(to('#map-tab-btn'), '/cities/beta-ca/?tab=map&scope=all&tag=group%3AMetro');
  assert.equal(to('#explore-tab-btn'), '/explore/?scope=all&tag=group%3AMetro');
  assert.equal(to('#about-tab-btn'), '/about/?scope=all&tag=group%3AMetro');
});

test('a page about no city leads back to the last city viewed, else the default one', async () => {
  const mapLink = async (before) => {
    const h = load({ data: fullData, url: '/about/', before });
    await h.flush();
    return [new URL(h.$('#map-tab-btn').href).pathname, new URL(h.$('a.nav-link').href).pathname, h.$('#nav-city-heading').textContent];
  };
  assert.deepEqual(await mapLink(undefined), ['/cities/alpha-ca/', '/cities/alpha-ca/play/', 'Alpha, CA']);
  const seen = load({ data: fullData, url: '/cities/gamma-or/' }).win.sessionStorage.getItem('pvmtCity');
  assert.deepEqual(await mapLink((win) => win.sessionStorage.setItem('pvmtCity', seen)), ['/cities/gamma-or/', '/cities/gamma-or/play/', 'Gamma, OR']);
  assert.deepEqual(await mapLink((win) => win.sessionStorage.setItem('pvmtCity', 'gone-ca')), ['/cities/alpha-ca/', '/cities/alpha-ca/play/', 'Alpha, CA']);
});

test('a single-city site keeps its pages at the root, its tabs in the query', async () => {
  const h = load({ site: 'single', data: fullData, url: '/' });
  await h.flush();
  assert.deepEqual(h.$$('.tab-btn').map((b) => new URL(b.href).pathname + new URL(b.href).search),
    ['/', '/?tab=map', '/?tab=forecast', '/?tab=data', '/?tab=about']);
  assert.equal(new URL(h.$('a.nav-link').href).pathname, '/play/');
  h.win.selectTab('about-tab');
  assert.equal(h.win.location.search, '?tab=about');
  assert.ok(h.$('#about-tab').classList.contains('active'));
  h.fireMap('style.load');
  await h.flush(12);
  assert.ok(h.fetches().some((f) => f === 'data/meta.json'), h.fetches().join(', '));
});

test('back/forward restores the filter set', async () => {
  const h = load({ data: fullData, url: '/explore/' });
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
  assert.deepEqual(cityOptions($('#city-select')), ['', 'alpha-ca', 'beta-ca'], 'the selector was not rebuilt for the restored filter');
});

test('Back, Forward and a reload give each tab as it was left', async () => {
  const { win, $, flush } = load({ data: fullData });
  await flush();
  const at = () => $('.tab-btn.active').dataset.tab + ' ' + win.location.search;
  const seen = [at()];
  for (const tab of ['map-tab', 'data-tab']) { win.selectTab(tab); await flush(); seen.push(at()); }
  assert.deepEqual(seen, ['summary-tab ', 'map-tab ?tab=map', 'data-tab ?tab=data']);
  win.history.go(-2); await flush();
  assert.equal(at(), seen[0]);
  win.history.go(2); await flush();
  assert.equal(at(), seen[2]);
  const again = load({ data: fullData, url: win.location.href });
  await again.flush();
  assert.equal(again.$('.tab-btn.active').dataset.tab, 'data-tab');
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

test('Back to a different tab does not reload the city', async () => {
  const { win, fetches, fireMap, flush } = load({
    data: fullData,
    url: '/cities/beta-ca/',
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

// The page's own title is its city's; a tab but the first goes before it.
test('the browser tab names the page\'s tab and city', async () => {
  const { win, $, flush } = load({ data: fullData, url: '/cities/gamma-or/?tab=map' });
  await flush();
  assert.equal(win.document.title, 'Map: Gamma, OR | Solvent Streets');
  win.selectTab('summary-tab');
  assert.equal(win.document.title, 'Gamma, OR | Solvent Streets');
  win.history.back();
  await flush();
  assert.equal(win.document.title, 'Map: Gamma, OR | Solvent Streets');
  assert.equal(load({ url: '/explore/' }).win.document.title, 'Explore | Solvent Streets');
  assert.ok($('#panel h2'));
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
    url: '/cities/beta-ca/?scope=all',
  });
  await flush();
  fireMap('load');
  await flush(12);
  assert.equal(doc.getElementById('scope-toggle').hidden, false, 'the fixture data has both scopes');
  assert.equal(doc.querySelector('#scope-toggle button.active').dataset.scope, 'all');
  assert.equal(params(win).get('scope'), 'all', 'the deep-linked scope was dropped from the URL');
});

// ?tab= carries the page's short name and ?view= its section's.
test('?tab= is the short page name, and ?view= the section of it', async () => {
  const h = load({ data: fullData, url: '/cities/alpha-ca/?tab=forecast&view=materials' });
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
    const u = new URL(b.href), q = u.searchParams;
    if (u.pathname !== '/cities/alpha-ca/') assert.match(u.pathname, /^\/[a-z]+\/$/, 'page name');
    else if (q.has('tab')) assert.match(q.get('tab'), /^[a-z]+$/, 'tab name');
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
    const h = load({ data: fullData, url: '/cities/alpha-ca/?tab=' + bad, before: collectWarnings(warnings) });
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
  const h = load({ data: fullData, url: '/cities/alpha-ca/?tag=group:Nowhere', before: collectWarnings(warnings) });
  await h.flush();
  assert.equal(warnings.filter((w) => w.includes('?tag=group:Nowhere')).length, 1, JSON.stringify(warnings));
});

test('a link to a section of About opens at that section', async () => {
  const scrolled = [];
  const h = load({ data: fullData, url: '/about/#how-the-forecast-works',
    beforeParse(win) { win.Element.prototype.scrollIntoView = function () { scrolled.push(this.id); }; } });
  await h.flush();
  assert.deepEqual(scrolled, ['how-the-forecast-works']);
});

test('Back points the links to other pages at what it returns to', async () => {
  const h = await openCity({ data: fullData, url: '/cities/alpha-ca/?tab=data' });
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
});
