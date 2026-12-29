// Explore lists every city as a table row: searched, sorted, filtered by its
// pills, and opened for every figure. The fixture's three cities share one
// set of data files, so specs that need them to differ vary the files per city.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load, params } from './harness.mjs';
import { fullData, readFixture } from './fixtures.mjs';

const roads = (forecast) => forecast.find((f) => f.resource_type === 'roads');

// cityFiles is the three cities' files, their budgets the given shares of
// what holds their streets steady (null: no budget).
/** @param {Record<string, number | null>} shares */
function cityFiles(shares) {
  const data = {};
  for (const [slug, share] of Object.entries(shares)) {
    const forecast = readFixture('forecast.json');
    const fe = roads(forecast);
    fe.current_budget = share === null ? undefined : fe.break_even_budget * share;
    data[`cities/${slug}/data/forecast.json`] = forecast;
  }
  return { ...data, ...fullData };
}

const files = cityFiles({ 'alpha-ca': 0.5, 'beta-ca': null, 'gamma-or': 0.8 });

async function explore(query = '', data = files) {
  const h = load({ data, url: '/explore/?' + query });
  await h.flush(20);
  return h;
}

const rows = (h) => h.$$('#explore-table tbody tr[data-key]').map((r) => r.dataset.key);
const cell = (h, slug, key) => {
  const i = h.$$('#explore-table thead th').findIndex((th) => th.querySelector(`[data-sort="${key}"]`));
  return h.$(`#explore-table tr[data-key="${slug}"]`).cells[i];
};
async function click(h, sel) {
  assert.ok(h.$(sel), 'nothing matches ' + sel);
  h.$(sel).click();
  await h.flush(12);
}

test('Explore opens on the best score first, cities without one last', async () => {
  const h = await explore();
  assert.deepEqual(rows(h), ['gamma-or', 'alpha-ca', 'beta-ca']);
  assert.equal(cell(h, 'alpha-ca', 'score').textContent, '50');
  const none = cell(h, 'beta-ca', 'score').querySelector('.no-figure');
  assert.ok(none && none.title.length > 0, 'a missing score is not explained');
  assert.equal(params(h.win).get('sort'), null, 'the default sort is in the URL');
});

test('the sort, columns and search are in the URL and come back from it', async () => {
  const h = await explore();
  await click(h, '#explore-cols [data-cols="streets"]');
  await click(h, '#explore-table [data-sort="population"]');
  const search = h.$('#explore-search');
  search.value = 'a, ca';
  search.dispatchEvent(new h.win.Event('input'));
  await h.flush(12);
  h.get('Router.replace()');
  const p = params(h.win);
  assert.deepEqual([p.get('cols'), p.get('sort'), p.get('q')], ['streets', '-population', 'a, ca']);

  const again = await explore('&cols=streets&sort=-population&q=a%2C+ca');
  assert.deepEqual(rows(again), rows(h));
  assert.equal(again.$('#explore-search').value, 'a, ca');
  assert.ok(again.$('#explore-table th[aria-sort="descending"] [data-sort="population"]'));

  // They are Explore's: a link to another page carries none of them.
  assert.equal(new URL(h.$('#map-tab-btn').href).search, '?tab=map');
});

test('an unknown sort or column set in the URL is ignored', async () => {
  const h = await explore('&cols=nope&sort=-nope');
  assert.equal(params(h.win).get('sort'), null, 'the unknown sort stays in the URL');
  assert.deepEqual(rows(h), ['gamma-or', 'alpha-ca', 'beta-ca']);
});

test('search matches names and tags', async () => {
  const h = await explore('&q=metro');
  assert.deepEqual(rows(h).sort(), ['alpha-ca', 'beta-ca']);
  const none = await explore('&q=zzz');
  assert.deepEqual(rows(none), []);
  assert.ok(none.$('#explore-table .table-empty'));
});

test('a row pill filters the site and stays on Explore', async () => {
  const h = await explore();
  await click(h, '#explore-table .pill[data-tag="Metro"]');
  assert.deepEqual(rows(h).sort(), ['alpha-ca', 'beta-ca']);
  assert.deepEqual(params(h.win).getAll('tag'), ['group:Metro']);
  assert.ok(h.$('#explore-tab').classList.contains('active'));
});

test('a row opens to every figure, whatever the columns', async () => {
  const h = await explore();
  await click(h, '#explore-table tr[data-key="alpha-ca"] .row-toggle');
  const detail = h.$('#explore-table .table-detail');
  const labels = Array.from(detail.querySelectorAll('dt')).map((d) => d.textContent);
  assert.equal(labels.length, h.get('figures(20)').length);
  assert.equal(new Set(labels).size, labels.length, 'a figure is listed twice');
});

test('an opened row links where the city\'s budget and condition come from, and says what the budget leaves out', async () => {
  const forecast = readFixture('forecast.json').map((f) => (f.resource_type === 'roads' ? { ...f,
    funding: { caveat: 'one part of its program', years: [2024, 2027], lines: [{ source: 'Slurry <b>seal</b>', amount: 8e5, url: 'https://example.com/cip' }] },
    initial_pci_cite: { source: 'odd', url: 'javascript:alert(1)' } } : f));
  const h = await explore('', { ...files, 'cities/alpha-ca/data/forecast.json': forecast });
  await click(h, '#explore-table tr[data-key="alpha-ca"] .row-toggle');
  await h.flush();
  const notes = h.$('#explore-table .table-detail .row-notes');
  assert.match(notes.textContent, /fiscal 2024–2027\): Slurry <b>seal<\/b>\. It is one part of its program\./);
  assert.match(notes.textContent, /Condition: odd/);
  assert.deepEqual(Array.from(notes.querySelectorAll('a'), (a) => a.getAttribute('href')), ['https://example.com/cip'], 'only an http(s) source is linked');
});

test('a row links to its city\'s page, and its details to the city\'s tabs', async () => {
  const h = await explore('tag=state:OR');
  const href = (sel) => { const u = new URL(h.$(sel).href); return u.pathname + u.search; };
  assert.equal(href('#explore-table a.city-link[data-city="gamma-or"]'), '/cities/gamma-or/?tag=state%3AOR');
  await click(h, '#explore-table tr[data-key="gamma-or"] .row-toggle');
  assert.deepEqual(h.$$('#explore-table .table-detail .row-actions a').map((a) => new URL(a.href).pathname + new URL(a.href).search).slice(0, 2),
    ['/cities/gamma-or/?tag=state%3AOR', '/cities/gamma-or/?tab=map&tag=state%3AOR']);
});

test('a figure that reads a layer the city lacks is a dash, not a zero', async () => {
  const meta = readFixture('meta.json');
  meta.missing_resources = ['parking'];
  const h = await explore('&cols=streets', { 'cities/alpha-ca/data/meta.json': meta, ...files });
  assert.ok(cell(h, 'alpha-ca', 'maintained').querySelector('.no-figure'));
  assert.equal(cell(h, 'gamma-or', 'maintained').querySelector('.no-figure'), null);
});

test('a city\'s page shows the tags about its data, each linking the cities that share it', async () => {
  const h = load({ data: files, url: '/cities/beta-ca/' });
  await h.flush(12);
  const pill = h.$('#headline-pills a.pill[data-tag="budget:Partial budget"]');
  assert.match(pill.getAttribute('aria-label'), /^Partial budget.*Explore$/);
  const link = new URL(pill.href);
  assert.equal(link.pathname, '/explore/');
  assert.deepEqual(link.searchParams.getAll('tag'), ['budget:Partial budget']);
  const there = await explore(link.search.slice(1));
  assert.deepEqual(rows(there), ['beta-ca']);
});

test('budgets past hold steady tie at 100 but sort by how far past', async () => {
  const h = await explore('', cityFiles({ 'alpha-ca': 1.2, 'beta-ca': 2.5, 'gamma-or': 1.8 }));
  assert.equal(cell(h, 'alpha-ca', 'score').textContent, cell(h, 'beta-ca', 'score').textContent);
  assert.deepEqual(rows(h), ['beta-ca', 'gamma-or', 'alpha-ca']);
});

test('a pill for a filter already in force says so, and its link keeps it', async () => {
  const h = load({ data: files, url: '/cities/beta-ca/?tag=budget:Partial%20budget' });
  await h.flush(12);
  const pill = h.$('#headline-pills .pill[data-tag="budget:Partial budget"]');
  assert.match(pill.getAttribute('aria-label'), /filter on/);
  assert.deepEqual(new URL(pill.href).searchParams.getAll('tag'), ['budget:Partial budget']);
});

test('a click for a new tab is left to the browser, as is one for another page', async () => {
  const h = load({ data: files, url: '/cities/gamma-or/' });
  await h.flush(12);
  // jsdom would try to follow it.
  h.win.addEventListener('click', (ev) => { h.taken = ev.defaultPrevented; ev.preventDefault(); });
  for (const [sel, ctrlKey, taken] of [['#map-tab-btn', true, false], ['#explore-tab-btn', false, false], ['#map-tab-btn', false, true]]) {
    h.$(sel).dispatchEvent(new h.win.MouseEvent('click', { bubbles: true, cancelable: true, ctrlKey }));
    assert.equal(h.taken, taken, sel);
    assert.equal(h.$('#map-tab').classList.contains('active'), taken, sel + ' changed the page');
  }
});

test('the focus stays on a row pill when its click redraws the table', async () => {
  const h = await explore();
  const sel = '#explore-table tr[data-key="alpha-ca"] .pill[data-tag="Metro"]';
  h.$(sel).focus();
  await click(h, sel);
  assert.equal(h.doc.activeElement, h.$(sel));
});

test('leaving a tab with the focus in it moves the focus to the new one', async () => {
  const h = load({ data: files });
  await h.flush(12);
  h.$$('#summary-tab a[data-page-link="map-tab"]').find((a) => !a.closest('[hidden]')).focus();
  h.win.selectTab('data-tab');
  assert.equal(h.doc.activeElement.id, 'data-tab');
});

// Some browsers change a closed list's value on every arrow key.
test('an arrow key in the closed filter list picks nothing until Enter', async () => {
  const h = await explore();
  const add = h.$('#explore-tab .filter-add');
  const key = (k) => add.dispatchEvent(new h.win.KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true }));
  const arrow = () => {
    key('ArrowDown');
    add.value = 'Metro';
    add.dispatchEvent(new h.win.Event('change'));
  };
  add.focus();
  arrow();
  await h.flush(12);
  assert.deepEqual(params(h.win).getAll('tag'), []);
  add.blur();
  assert.equal(add.value, '', 'a value not chosen still shows');
  add.focus();
  arrow();
  key('Enter');
  await h.flush(12);
  assert.deepEqual(params(h.win).getAll('tag'), ['group:Metro']);
});

test('the page of rows survives a redraw, not a search', async () => {
  const h = load({
    data: files, url: '/explore/',
    config: (_cfg, site) => { for (let i = 0; i < 30; i++) site.cities.push({ slug: 'x' + i, name: 'X' + i, tags: [] }); },
  });
  await h.flush(40);
  const page = () => h.$('#explore-pager .table-page').textContent;
  await click(h, '#explore-pager [data-step="1"]');
  assert.match(page(), /^Page 2/);
  h.win.selectUnits(h.get('UNIT_SYSTEM') === 'metric' ? 'imperial' : 'metric');
  await h.flush(12);
  assert.match(page(), /^Page 2/, 'the units moved it');
  h.$('#explore-search').value = 'x';
  h.$('#explore-search').dispatchEvent(new h.win.Event('input'));
  await h.flush(12);
  assert.match(page(), /^Page 1/);
});

test('cities sort by name as the city menu lists them', async () => {
  const names = { 'alpha-ca': 'Bell Gardens, CA', 'beta-ca': 'Bell, CA', 'gamma-or': 'Bend, OR' };
  const h = load({ data: files, url: '/explore/',
    config: (_cfg, site) => { for (const c of site.cities) c.name = names[c.slug]; } });
  await h.flush(20);
  await click(h, '#explore-table [data-sort="city"]');
  assert.deepEqual(rows(h), ['beta-ca', 'alpha-ca', 'gamma-or']);
});

test('search ignores accents and punctuation, on either side', async () => {
  const h = await explore();
  const finds = (name, q) => {
    h.win.eval('explore.q = ' + JSON.stringify(q));
    h.win.renderExplore({ list: [{ ...h.win.extractMetrics({ slug: 'alpha-ca', name, meta: null, scenarios: null, seed: null, forecast: null }) }], horizon: 30 });
    return rows(h).length === 1;
  };
  for (const [name, q] of [['La Cañada Flintridge, CA', 'canada'], ['La Canada Flintridge, CA', 'cañada'], ['Coeur d’Alene, ID', "coeur d'alene"],
    ['Coeur d\'Alene, ID', 'dalene'], ['St. Paul, MN', 'st paul'], ['Winston-Salem, NC', 'winston salem'], ['Boise, ID', 'boise,id']]) {
    assert.ok(finds(name, q), `"${q}" does not find ${name}`);
  }
  assert.equal(finds('Boise, ID', 'salem'), false);
});

test('under every owner\'s scope, figures about the city\'s own streets say so', async () => {
  const marked = (h) => h.$$('#explore-table thead th').filter((th) => /city streets only/.test(th.textContent)).map((th) => th.querySelector('[data-sort]').dataset.sort);
  assert.deepEqual(marked(await explore('&scope=city')), []);
  const h = await explore('&scope=all');
  assert.deepEqual(marked(h), ['score', 'budget', 'hold', 'gap', 'tipping']);
  const compare = load({ data: files, url: '/compare/?scope=all' });
  await compare.flush(20);
  const lines = compare.$$('#compare-table tr[data-figure]').filter((r) => /city streets only/.test(r.querySelector('th').textContent)).map((r) => r.dataset.figure);
  assert.deepEqual(lines, ['score', 'budget', 'hold', 'gap', 'tipping', 'width']);
});
