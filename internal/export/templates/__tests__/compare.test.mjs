// Compare sets up to six columns side by side, each a city or a tag, whose
// column is the median over its cities. With none picked it sets the city in
// view against its own tags. The fixture has three cities, too few for any tag
// to stand as a peer, so specs of the opening set add more to the page config.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load, params, compareCities, figure } from './harness.mjs';
import { fullData, readFixture } from './fixtures.mjs';

const roadsOf = (forecast) => forecast.find((f) => f.resource_type === 'roads');

/** files is the three cities' data, their budgets the given shares of need. */
function files(shares) {
  const data = {};
  for (const [slug, share] of Object.entries(shares)) {
    const forecast = readFixture('forecast.json');
    const fe = roadsOf(forecast);
    fe.current_budget = share === null ? undefined : fe.break_even_budget * share;
    fe.funding_gap = share === null ? undefined : 1 / share - 1;
    data[`cities/${slug}/data/forecast.json`] = forecast;
  }
  return { ...data, ...fullData };
}
const data = files({ 'alpha-ca': 0.5, 'beta-ca': 0.8, 'gamma-or': null });

async function page(query = '', opts = {}) {
  const h = load({ data, url: '/compare/?' + query, ...opts });
  await h.flush(20);
  return h;
}
const columns = (h) => h.$$('#compare-table [data-unpick]').map((b) => b.dataset.unpick);
const picked = (h) => params(h.win).getAll('vs');
// vsOf is the columns a link to Compare opens it on.
const vsOf = (h, sel) => {
  const u = new URL(h.$(sel).href);
  assert.equal(u.pathname, '/compare/');
  return u.searchParams.getAll('vs');
};
async function click(h, sel) {
  assert.ok(h.$(sel), 'nothing matches ' + sel);
  h.$(sel).click();
  await h.flush(12);
}
async function add(h, id) {
  const sel = h.$('#compare-add');
  sel.value = id;
  assert.equal(sel.value, id, id + ' is not offered');
  sel.dispatchEvent(new h.win.Event('change'));
  await h.flush(12);
}

// crowd gives the config enough cities that Alpha's group and state have
// peers, and its size does not.
const crowd = (_cfg, site) => {
  for (let i = 0; i < 6; i++) site.cities.push({ slug: 'x' + i, name: 'X' + i, tags: ['Metro', 'state:CA', 'size:Over'] });
};

test('with nothing picked the city in view is set against its own tags', async () => {
  const h = await page('', { config: crowd });
  assert.deepEqual(columns(h), ['alpha-ca', 'group:Metro', 'state:CA'], 'a tag too small to be typical is left out');
  assert.deepEqual(picked(h), columns(h), 'the address does not say what is compared');
  assert.ok(h.$('#compare-scope').textContent.includes('Alpha, CA'));
});

test('with nothing picked the city last viewed is compared', async () => {
  const h = await page('', { before: (win) => win.sessionStorage.setItem('pvmtCity', 'beta-ca') });
  assert.equal(columns(h)[0], 'beta-ca');
});

test('a city whose tags are all small is set against every city', async () => {
  const h = await page('');
  assert.deepEqual(columns(h), ['alpha-ca', 'all']);
});

test('columns are added and dropped, kept in the URL, and Back undoes it', async () => {
  const h = await page('');
  await add(h, 'gamma-or');
  assert.deepEqual(columns(h), ['alpha-ca', 'gamma-or', 'all']);
  assert.deepEqual(picked(h), ['alpha-ca', 'gamma-or', 'all']);
  await click(h, '[data-unpick="all"]');
  assert.deepEqual(picked(h), ['alpha-ca', 'gamma-or']);
  h.win.history.back();
  await h.flush(20);
  assert.deepEqual(columns(h), ['alpha-ca', 'gamma-or', 'all']);

  await click(h, '#compare-reset');
  assert.deepEqual(picked(h), ['alpha-ca', 'all']);
  assert.deepEqual(columns(h), ['alpha-ca', 'all']);
});

test('?vs= keeps what names a city or a tag, once each, and stops at six', async () => {
  const h = await page('&vs=alpha-ca&vs=nope&vs=alpha-ca&vs=group:Metro&vs=group:Nope&top=3');
  assert.deepEqual(columns(h), ['alpha-ca', 'group:Metro']);
  const full = await page('&vs=alpha-ca&vs=beta-ca&vs=gamma-or&vs=all&vs=group:Metro&vs=state:CA&vs=state:OR');
  assert.equal(columns(full).length, 6);
  assert.equal(full.$('#compare-add').disabled, true);
  assert.ok(full.$('#compare-full').textContent.length > 0, 'the full list does not say why');
});

test('Compare ignores the tag filters', async () => {
  const h = await page('&vs=gamma-or&vs=all&tag=group:Metro');
  assert.deepEqual(columns(h), ['gamma-or', 'all']);
  assert.match(h.$('#compare-table thead').textContent, /typical of 3 cities/);
});

test('a tag shows the median of the cities that have the figure, and how many do', async () => {
  const h = await page('&vs=alpha-ca&vs=beta-ca&vs=gamma-or&vs=all');
  const score = (i) => figure(h, 'score', i).textContent;
  assert.equal(score(0), '50');
  assert.equal(score(1), '80');
  assert.ok(figure(h, 'score', 2).querySelector('.no-figure[title]'), 'a missing score is not a dash with a reason');
  assert.match(score(3), /^65\s*known for 2 of 3 cities$/, 'the median of 50 and 80, over two cities');
  assert.equal(figure(h, 'width', 3).querySelector('small'), null, 'a figure every city has counts them');
});

test('median: the middle, or the mean of the middle two, with never-within-the-forecast last', async () => {
  const { win } = await page();
  assert.equal(win.median([]), null);
  assert.equal(win.median([3, 1, 2]), 2);
  assert.equal(win.median([10, 2, 9, 1]), 5.5, 'sorted as numbers');
  assert.equal(win.median([Infinity, 4, Infinity]), Infinity);
  assert.equal(win.median([Infinity, 4, 6]), 6);
});

test('a column keeps its color as others come and go', async () => {
  const h = await page('&vs=alpha-ca&vs=beta-ca&vs=gamma-or');
  const colors = () => Object.fromEntries(columns(h).map((id, i) => [id, h.$$('#compare-table .cat-dot')[i].getAttribute('style')]));
  const before = colors();
  assert.equal(new Set(Object.values(before)).size, 3);
  await click(h, '[data-unpick="alpha-ca"]');
  const after = colors();
  assert.equal(after['beta-ca'], before['beta-ca']);
  assert.equal(after['gamma-or'], before['gamma-or']);
  await add(h, 'all');
  assert.equal(new Set(Object.values(colors())).size, 3, 'a new column shares a color');
});

test('a budget over three times the hold-steady cost is not scored, but its dollars show', async () => {
  const h = await page('&vs=alpha-ca&vs=beta-ca', { data: files({ 'alpha-ca': 3.5, 'beta-ca': 2.9 }) });
  for (const key of ['score', 'gap']) {
    const none = figure(h, key, 0).querySelector('.no-figure');
    assert.ok(none, key + ' is shown');
    assert.match(none.title, /3× the hold-steady cost/);
  }
  assert.equal(figure(h, 'budget', 0).querySelector('.no-figure'), null);
  assert.equal(figure(h, 'hold', 0).querySelector('.no-figure'), null);
  assert.equal(figure(h, 'score', 1).textContent, '100', 'a surplus under three times is capped');
});

test('the charts draw a line, a pair of bars and a full stack for each column', async () => {
  const h = await page('&vs=alpha-ca&vs=all');
  const last = (sel) => h.chartsOn(sel).at(-1);
  const m = h.win.extractMetrics({ slug: 'alpha-ca', name: 'Alpha, CA', ...Object.fromEntries(
    [['meta', 'meta'], ['scenarios', 'scenarios'], ['seed', 'forecast_seed'], ['forecast', 'forecast']].map(([k, f]) => [k, readFixture(f + '.json')])) });
  h.win.applyRegionHorizon([m]);
  const lines = last('#compare-cost-chart').data.datasets;
  assert.deepEqual(Array.from(lines, (d) => d.label), ['Alpha, CA', 'All cities']);
  // The line ends at the table's figure.
  assert.ok(Math.abs(lines[0].data.at(-1) - m.horizonBacklogPerAreaUnit) < 1e-6);
  const need = last('#compare-need-chart').data.datasets;
  assert.ok(Math.abs(need[0].data[0] - m.year1PerAreaUnit) < 1e-6);
  const mix = last('#compare-mix-chart').data.datasets;
  for (const i of [0, 1]) assert.ok(Math.abs(mix.reduce((s, d) => s + d.data[i], 0) - 100) < 1e-6);
});

test('the road mix groups the map\'s classes into kinds, and keeps one it does not know', async () => {
  const seed = readFixture('forecast_seed.json');
  const road = (classification, area) => ({ ...seed.cohorts.find((c) => c.resource_type === 'roads'), classification, area });
  seed.cohorts = [road('residential', 50), road('tertiary', 10), road('secondary', 20), road('motorway', 15), road('busway', 5)];
  const h = await page('&vs=alpha-ca', { data: { 'cities/alpha-ca/data/forecast_seed.json': seed, ...data } });
  const mix = h.chartsOn('#compare-mix-chart').at(-1).data.datasets;
  assert.deepEqual(Array.from(mix, (d) => Math.round(d.data[0])), [50, 30, 15, 5]);
  assert.equal(new Set(Array.from(mix, (d) => d.label)).size, 4);
});

// A budget above the hold-steady cost is money to spare, not a gap: a bare
// minus sign read as a shortfall.
test('a surplus is put in words, and a shortfall is signed', async () => {
  const at = (gap) => {
    const forecast = readFixture('forecast.json');
    const fe = roadsOf(forecast);
    Object.assign(fe, { current_budget: fe.break_even_budget / (1 + gap), funding_gap: gap });
    return { name: 'c' + gap, meta: readFixture('meta.json'), scenarios: readFixture('scenarios.json'), seed: readFixture('forecast_seed.json'), forecast };
  };
  const h = load({ data: fullData, url: '/compare/' });
  await h.flush();
  compareCities(h, [at(-0.6), at(0.83), at(0)]);
  assert.match(figure(h, 'gap', 0).textContent, /^60%/);
  assert.doesNotMatch(figure(h, 'gap', 0).textContent, /^60%$/, 'a surplus reads as a plain percentage');
  assert.equal(figure(h, 'gap', 1).textContent, '+83%');
  assert.equal(figure(h, 'gap', 2).textContent, '0%');
});

test('a city missing a layer is left out of the per-area charts by name', async () => {
  const meta = { ...readFixture('meta.json'), missing_resources: ['sidewalks'] };
  const h = await page('&vs=alpha-ca&vs=beta-ca', { data: { 'cities/alpha-ca/data/meta.json': meta, ...data } });
  assert.deepEqual(Array.from(h.chartsOn('#compare-cost-chart').at(-1).data.datasets, (d) => d.label), ['Beta, CA']);
  for (const el of h.$$('#compare-tab [data-left-out]')) assert.match(el.textContent, /Alpha, CA/);
});

test('Explore picks cities for Compare, up to six', async () => {
  const h = load({ data, url: '/explore/' });
  await h.flush(20);
  assert.equal(h.$('#pick-bar').hidden, true);
  for (const slug of ['alpha-ca', 'gamma-or']) await click(h, `.row-pick[data-pick="${slug}"]`);
  assert.equal(h.$('#pick-bar').hidden, false);
  assert.deepEqual(h.$$('#pick-bar [data-unpick]').map((b) => b.dataset.unpick), ['alpha-ca', 'gamma-or']);
  // A redraw keeps the boxes.
  await click(h, '#explore-table [data-sort="city"]');
  assert.deepEqual(h.$$('.row-pick').filter((b) => b.checked).map((b) => b.dataset.pick).sort(), ['alpha-ca', 'gamma-or']);
  assert.deepEqual(vsOf(h, '#pick-go'), ['alpha-ca', 'gamma-or']);
});

test('the filters in force become columns', async () => {
  const h = load({ data, url: '/explore/?tag=group:Metro&tag=state:CA' });
  await h.flush(20);
  assert.deepEqual(vsOf(h, '#compare-tags'), ['group:Metro', 'state:CA']);
});

// Compare's per-area figures depend on the scope, so the scope toggle must
// re-render it, and a units round trip must not change it.
test('Compare follows the scope toggle and Back, and a units round trip leaves it unchanged', async () => {
  const h = await page('');
  const text = () => h.$('#compare-tab').textContent.replace(/\s+/g, ' ');
  const city = text();
  h.win.selectScope('all'); await h.flush(12);
  const all = text();
  assert.notEqual(all, city, 'the scope toggle did not re-render Compare');
  const flip = () => h.win.selectUnits(h.get('UNIT_SYSTEM') === 'metric' ? 'imperial' : 'metric');
  flip(); await h.flush(12);
  assert.notEqual(text(), all, 'the units did not change');
  flip(); await h.flush(12);
  assert.equal(text(), all, 'a units round trip changed Compare');
  h.win.history.back(); await h.flush(20);
  assert.equal(text(), city, 'Back left the all-owner figures');
});

test('a city with no paved streets of its own has no year it falls a round behind, and none of every owner\'s area', async () => {
  const forecast = readFixture('forecast.json');
  Object.assign(roadsOf(forecast), { current_budget: 1e6, tipping_point_year: null, break_even_budget: 0 });
  const seed = readFixture('forecast_seed.json');
  seed.city_cohorts = seed.city_cohorts.filter((c) => c.resource_type === 'roads').map((c) => ({ ...c, area: 0 }));
  delete seed.city_maintained_area;
  const h = load({ data: fullData, url: '/compare/' });
  await h.flush();
  const meta = readFixture('meta.json');
  meta.city_stats = [{ resource_type: 'roads', area: 0 }];
  const m = h.win.extractMetrics({ name: 'gravel', meta, scenarios: readFixture('scenarios.json'), seed, forecast });
  const tipping = h.get('figures')(30).find((f) => f.key === 'tipping');
  assert.equal(tipping.value(m), null);
  assert.equal(tipping.value({ ...m, breakEvenBudget: 5e5 }), Infinity);
  assert.equal(m.scopeAreaLarge, 0);
});

test('a full round behind past the forecast names the horizon, explained in a tooltip', async () => {
  const at = (year) => {
    const forecast = readFixture('forecast.json');
    Object.assign(roadsOf(forecast), { current_budget: 1e6, tipping_point_year: year });
    return { name: 'c' + year, meta: readFixture('meta.json'), scenarios: readFixture('scenarios.json'), seed: readFixture('forecast_seed.json'), forecast };
  };
  const h = load({ data: fullData, url: '/compare/' });
  await h.flush();
  const horizon = compareCities(h, [at(null), at(12)]);
  const never = figure(h, 'tipping', 0);
  assert.match(never.textContent, new RegExp('\\b' + horizon + '\\b'));
  assert.match(never.querySelector('[title]').title, new RegExp('\\b' + horizon + '\\b'));
  // Forecast year 1 is the year of the data, so year 12 is 11 years on.
  assert.equal(figure(h, 'tipping', 1).textContent, String(h.win.dataYear(readFixture('meta.json')) + 11));
  assert.equal(h.win.PvmtCommon.inYearsText(2), 'In 1 yr');
  assert.equal(h.win.PvmtCommon.inYearsText(1), 'This year');
});

test('the road width shows the range it probably lies in and what map tags give', async () => {
  const c = (widths) => ({ name: 'c', meta: { ...readFixture('meta.json'), widths }, scenarios: null, seed: null, forecast: [] });
  const h = load({ data: fullData, url: '/compare/' });
  await h.flush();
  h.win.selectUnits('metric');
  compareCities(h, [
    c({ scope: 'city', measured: true, total: { length_m: 1e5, mean_width_m: 11, mean_tag_width_m: 8, length_m_by_width_source: { read: 1e4 } }, uncertainty: { basis: 'sample', area_error: 0.1 } }),
    c({ scope: 'city', measured: true, total: { length_m: 1e5, mean_width_m: 9.5, mean_tag_width_m: 7, length_m_by_width_source: { read: 1e4 } } }),
    c(undefined),
  ]);
  assert.match(figure(h, 'width', 0).textContent, /^11\.0 m.*9\.9–12\.1.*8\.0/);
  assert.equal(figure(h, 'width', 1).textContent, '9.5 m', 'a width with no error figure has no range');
  assert.ok(figure(h, 'width', 2).querySelector('.no-figure'));
});

test('the range of a city never measured is centered below the width used', async () => {
  const h = load({ data: fullData, url: '/compare/' });
  await h.flush();
  h.win.selectUnits('metric');
  compareCities(h, [{ name: 'c', scenarios: null, seed: null, forecast: [], meta: { ...readFixture('meta.json'), widths: {
    scope: 'city', measured: false, total: { length_m: 1e5, mean_width_m: 11, mean_tag_width_m: 8 },
    uncertainty: { basis: 'none', area_error: 0.1, area_bias: 0.1 } } } }]);
  assert.match(figure(h, 'width', 0).textContent, /^11\.0 m.*9\.0–11\.0/);
});

test('a tag column says how many of its cities have an assumed PCI', async () => {
  const h = await page('&vs=alpha-ca&vs=group:Metro', {
    config: (_cfg, site) => site.cities.forEach((c) => { c.tags = c.tags.filter((t) => !t.startsWith('condition:')).concat('condition:' + (c.slug === 'alpha-ca' ? 'Cited' : 'Assumed') + ' PCI'); }),
  });
  assert.match(figure(h, 'pci', 1).textContent, /1 of 2 assumed$/);
  assert.equal(figure(h, 'pci', 0).querySelector('small'), null);
});

test('the focus moves to the next column when one is dropped', async () => {
  const h = await page('&vs=alpha-ca&vs=beta-ca&vs=gamma-or');
  const drop = async (id) => { h.$(`#compare-table [data-unpick="${id}"]`).focus(); await click(h, `#compare-table [data-unpick="${id}"]`); };
  await drop('beta-ca');
  assert.equal(h.doc.activeElement.dataset.unpick, 'gamma-or');
  await drop('gamma-or');
  assert.equal(h.doc.activeElement.id, 'compare-add', 'one column has nothing to drop');
});

test('the focus stays on the page when the sixth column closes the list', async () => {
  const h = await page('&vs=alpha-ca&vs=beta-ca&vs=gamma-or&vs=all&vs=group:Metro');
  h.$('#compare-add').focus();
  await add(h, 'state:CA');
  assert.equal(h.$('#compare-add').disabled, true);
  assert.equal(h.doc.activeElement.dataset.unpick, 'state:CA');
});

test('"Compare these tags" keeps the cities picked and says when they do not all fit', async () => {
  const tags = ['group:Metro', 'state:CA', 'state:OR'];
  const h = load({ data, url: '/explore/?' + tags.map((t) => 'tag=' + t).join('&') });
  await h.flush(20);
  assert.equal(h.$('#compare-tags').textContent, 'Compare these tags');
  h.win.eval("comparePicks = ['alpha-ca', 'beta-ca', 'gamma-or', 'all']; syncPicks()");
  assert.doesNotMatch(h.$('#compare-tags').textContent, /first/, 'three cities and three tags fit');
  assert.deepEqual(vsOf(h, '#compare-tags'), ['alpha-ca', 'beta-ca', 'gamma-or', ...tags]);
  // The fixture has no fourth tag to filter by, so repeat one.
  h.win.eval("selectedTags = { ...selectedTags, group: ['Metro', 'Metro'] }; syncPicks()");
  assert.match(h.$('#compare-tags').textContent, /first 6/);
});

test('an added city goes beside the first one, ahead of the tags', async () => {
  const h = load({ data: fullData, url: '/compare/' });
  await h.flush(12);
  const add = h.$('#compare-add');
  const before = h.$$('#compare-table [data-unpick]').map((b) => b.dataset.unpick);
  const slug = h.get('CITIES').map((c) => c.slug).find((s) => !before.includes(s));
  assert.ok(before.length > 1, 'fixture: the opening set has a tag or all cities');
  add.value = slug;
  add.dispatchEvent(new h.win.Event('change', { bubbles: true }));
  await h.flush(12);
  assert.deepEqual(h.$$('#compare-table [data-unpick]').map((b) => b.dataset.unpick), [before[0], slug, ...before.slice(1)]);
});

test('Compare says how many columns are past the edge', async () => {
  const h = load({ data: fullData, url: '/compare/' });
  await h.flush(12);
  const box = h.$('#compare-table').parentElement, note = h.$('#compare-more');
  assert.equal(note.hidden, true, 'said with nothing past the edge');
  const ths = h.$$('#compare-table thead th');
  Object.defineProperty(box, 'scrollWidth', { value: 900, configurable: true });
  Object.defineProperty(box, 'clientWidth', { value: 350, configurable: true });
  box.getBoundingClientRect = () => ({ right: 350 });
  ths.forEach((th, i) => { th.getBoundingClientRect = () => ({ left: 200 + 150 * i, right: 350 + 150 * i }); });
  box.dispatchEvent(new h.win.Event('scroll'));
  assert.equal(note.hidden, false);
  assert.match(note.textContent, new RegExp('for ' + (ths.length - 1) + ' more column'));
  ths.forEach((th) => { th.getBoundingClientRect = () => ({ left: 150, right: 300 }); });
  box.dispatchEvent(new h.win.Event('scroll'));
  assert.equal(note.hidden, false, 'the line went and the table jumped');
  assert.equal(note.textContent.trim(), '');
});

test('Compare gives the road length the city page gives', async () => {
  const h = load({ data: fullData, url: '/compare/' });
  await h.flush(12);
  const meta = readFixture('meta.json');
  meta.city_stats.find((s) => s.resource_type === 'roads').length_m = 90000;
  const m = h.win.extractMetrics({ name: 'c', meta, scenarios: null, seed: null, forecast: [] });
  assert.equal(m.roadLengthM, 90000);
  const row = h.get('figures')(30).find((f) => f.key === 'road-length');
  assert.equal(row.label, 'Road miles');
  assert.equal(row.fmt(row.value(m)), '56');
});

test('a city ticked on Explore goes ahead of the tags already picked', async () => {
  const h = load({ data: fullData, url: '/explore/?vs=alpha-ca&vs=all' });
  await h.flush(12);
  await click(h, '.row-pick[data-pick="gamma-or"]');
  assert.deepEqual(Array.from(h.get('comparePicks')), ['alpha-ca', 'gamma-or', 'all']);
});
