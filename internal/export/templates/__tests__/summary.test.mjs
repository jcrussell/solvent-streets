// Summary is where a visit starts: the headline, one budget control that is
// the Forecast's own, the figures it moves, and the facts about the city's
// streets, with links on to the other pages.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { withSimulator, defaultSimulate, drag, load, openCity, params } from './harness.mjs';
import { fullData, forecastJSON, metaJSON, seedJSON } from './fixtures.mjs';

const TODAY = forecastJSON.find((f) => f.resource_type === 'roads').current_budget;
const HOLD = 30_000_000;

// Each run's PCI names its budget, so a tile says which run filled it.
function sim(input) {
  const out = defaultSimulate(input);
  if (input.solvency) {
    out.break_even_budget = HOLD;
    return out;
  }
  out.years.forEach((y) => { y.pci = 40 + (input.annual_budget || 0) / 1e6; });
  return out;
}
const ready = (opts = {}) => withSimulator({ data: fullData, simulate: sim, ...opts });
const visible = (el) => !!el && !el.closest('[hidden]') && !!el.closest('.tab-content.active');
const tile = (h, label) => {
  const card = h.$$('#summary-tab .headline-card').find((c) => c.querySelector('.label').textContent.startsWith(label));
  assert.ok(card, 'no "' + label + '" tile among ' + h.$$('#summary-tab .headline-card .label').map((l) => l.textContent).join(', '));
  return card.querySelector('.value').textContent + ' | ' + card.querySelector('.sub').textContent;
};
const button = (h, name) => h.$$('#summary-tab button').find((b) => !b.closest('[hidden]') && b.textContent.trim() === name);

test('a visit opens on Summary, which leads with the headline', async () => {
  const h = await ready();
  assert.equal(h.$('.tab-content.active').id, 'summary-tab');
  assert.equal(h.win.location.search, '', 'the opening page is spelled out in the address');
  assert.equal(h.$('#nav-here').textContent, 'Summary');
  assert.ok(visible(h.$('#solvency-headline')), 'the headline is not on the opening page');
  assert.match(h.$('#solvency-headline .lead').textContent, /^Alpha, CA /);
  assert.match(h.$('#summary-tab h2').textContent, new RegExp(metaJSON.name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')));
});

test('the headline is one element, on Summary and on Forecast', async () => {
  const h = await ready();
  h.win.selectTab('forecast-tab');
  assert.equal(h.$$('.solvency-headline').length, 1);
  assert.ok(visible(h.$('#solvency-headline')), 'Forecast lost the headline');
  h.win.selectTab('summary-tab');
  assert.ok(visible(h.$('#solvency-headline')), 'Summary lost the headline');
});

test('Summary\'s budget is the Forecast\'s: moving one moves the other, the tiles and the address', async () => {
  const h = await ready();
  const what = 6_000_000;
  assert.match(tile(h, 'Street condition'), new RegExp('→ ' + (40 + TODAY / 1e6) + ' '));
  drag(h.win, '#summary-budget', String(Math.round(1000 * what / HOLD)));
  assert.equal(params(h.win).get('budget'), String(what), 'the budget is not in the address');
  assert.match(tile(h, 'Street condition'), /→ 46 /);
  assert.match(tile(h, 'Yearly budget'), /^\$6\.0M \| 20% of what holding steady takes/);
  // The headline stays at today's budget, so the tiles say what it comes to.
  assert.ok(tile(h, 'Street condition').includes('At today’s budget: ' + (40 + TODAY / 1e6)), tile(h, 'Street condition'));
  assert.ok(tile(h, 'Yearly budget').includes('Today: ' + h.win.PvmtCommon.fmtMoney(TODAY)));
  assert.match(tile(h, 'Holding steady takes'), /^\$30\.0M/);
  assert.equal(h.$('#budget-slider').value, h.$('#summary-budget').value);

  h.win.selectTab('forecast-tab');
  assert.equal(params(h.win).get('budget'), String(what), 'Forecast dropped Summary\'s budget');
  assert.equal(Number(h.$('#hl-end-pci').textContent), 46);
  drag(h.win, '#budget-slider', String(Math.round(1000 * 9_000_000 / HOLD)));
  h.win.selectTab('summary-tab');
  assert.match(tile(h, 'Street condition'), /→ 49 /);
  assert.match(h.$('#summary-budget').getAttribute('aria-valuetext'), /\$9\.0M a year/);
});

test('Summary offers today\'s budget, twice it, and hold steady', async () => {
  const h = await ready();
  button(h, 'Double it').click();
  assert.equal(params(h.win).get('budget'), String(2 * TODAY));
  button(h, 'Hold steady').click();
  assert.equal(params(h.win).get('budget'), String(HOLD));
  assert.match(tile(h, 'Yearly budget'), /100% of what holding steady takes/);
  button(h, 'Today’s budget').click();
  assert.match(tile(h, 'Street condition'), new RegExp('→ ' + (40 + TODAY / 1e6) + ' '));
});

test('a link to Summary with a budget opens on that budget', async () => {
  const h = await ready({ url: '/cities/alpha-ca/?tab=summary&budget=6000000' });
  assert.match(tile(h, 'Street condition'), /→ 46 /);
  assert.equal(params(h.win).get('budget'), '6000000');
});

test('the key facts say how much road, how many people, and what each would pay', async () => {
  const pop = 12_345;
  const withLength = (stats, m) => stats.map((s) => (s.resource_type === 'roads' ? { ...s, length_m: m } : s));
  const meta = { ...metaJSON, metrics: { ...metaJSON.metrics, population: { total: pop } },
    stats: withLength(metaJSON.stats, 150_000), city_stats: withLength(metaJSON.city_stats, 90_000) };
  const h = await openCity({ data: { ...fullData, 'meta.json': meta }, simulate: sim });
  h.win.onWasmReady();
  await h.flush();
  assert.ok(tile(h, 'Paved road length').startsWith(h.win.lengthText(90_000)), 'the length is not the city-maintained streets\'');
  assert.match(tile(h, 'Residents'), new RegExp('^' + pop.toLocaleString('en-US')));
  assert.ok(tile(h, 'Needed per resident').startsWith(h.win.PvmtCommon.fmtMoney(HOLD / pop) + '/yr'));
});

// The facts are the city's own, so they read in the units and for the owners
// in view whether or not the city has a forecast to redraw.
test('the key facts follow the units and the owners in view, forecast or none', async () => {
  const withLength = (stats, m) => stats.map((s) => (s.resource_type === 'roads' ? { ...s, length_m: m } : s));
  const meta = { ...metaJSON, stats: withLength(metaJSON.stats, 150_000), city_stats: withLength(metaJSON.city_stats, 90_000) };
  const h = await openCity({ data: { 'meta.json': meta } });
  assert.match(tile(h, 'Paved road length'), / mi \| City-maintained roads/);
  h.win.selectUnits('metric');
  assert.match(tile(h, 'Paved road length'), /^90(\.0)? km /);
  h.win.selectScope('all');
  assert.match(tile(h, 'Paved road length'), /^150(\.0)? km \| Every owner/);
});

// A boundary kept at full detail has more points than a function takes
// arguments, and the outline is drawn before the map's own layers.
test('a boundary of very many points still draws, outline and map', async () => {
  const ring = [];
  for (let i = 0; i < 200_000; i++) ring.push([-122.3 + 0.1 * Math.cos(i / 200_000 * 2 * Math.PI), 37.7 + 0.1 * Math.sin(i / 200_000 * 2 * Math.PI)]);
  ring.push(ring[0]);
  const boundary = { type: 'FeatureCollection', features: [{ type: 'Feature', properties: {}, geometry: { type: 'Polygon', coordinates: [ring] } }] };
  const h = await openCity({ data: { ...fullData, 'boundary.geojson': boundary } });
  assert.ok(visible(h.$('#summary-outline')), 'no outline');
  assert.ok(h.win._map.getSource('boundary'), 'the outline kept the map from drawing the city');
});

test('Summary\'s links lead to the city\'s other views and to the pages of every city', async () => {
  const h = await ready();
  const links = h.$$('#summary-tab a[data-page-link]').filter((a) => !a.closest('[hidden]'));
  assert.ok(links.length >= 3);
  for (const a of links) {
    const u = new URL(a.href);
    const name = a.dataset.pageLink.replace('-tab', '');
    const want = ['map', 'forecast', 'data'].includes(name) ? '/cities/alpha-ca/?tab=' + name : '/' + name + '/';
    assert.ok((u.pathname + u.search).startsWith(want), a.textContent + ' links to ' + u);
  }
  h.$$('#summary-tab a[data-page-link="forecast-tab"]')[0].click();
  assert.equal(h.$('.tab-content.active').id, 'forecast-tab');
  assert.equal(h.doc.activeElement.id, 'forecast-tab', 'the focus stayed on the page left behind');
});

test('a city with no forecast says so in place of the answer', async () => {
  // Gamma is the fixture city whose page is written without a forecast.
  const h = load({ url: '/cities/gamma-or/', data: { 'meta.json': metaJSON } });
  await h.flush();
  assert.ok(visible(h.$('#summary-none')), 'Summary is blank for a city with no forecast');
  assert.equal(visible(h.$('#solvency-headline')), false);
  assert.equal(visible(h.$('#summary-budget')), false);
});

test('the city\'s outline is drawn from its boundary and leads to the map', async () => {
  const boundary = { type: 'FeatureCollection', features: [{ type: 'Feature', properties: {},
    geometry: { type: 'Polygon', coordinates: [[[-122.3, 37.7], [-122.2, 37.7], [-122.2, 37.8], [-122.3, 37.8], [-122.3, 37.7]]] } }] };
  const h = await openCity({ data: { ...fullData, 'boundary.geojson': boundary } });
  const outline = h.$('#summary-outline');
  assert.ok(visible(outline), 'no outline: ' + h.$('#summary-facts-section').outerHTML.slice(0, 400) + ' fetched ' + h.fetches().join(' '));
  assert.match(outline.querySelector('path').getAttribute('d'), /^M[\d. ]+L.*Z$/);
  outline.click();
  assert.equal(h.$('.tab-content.active').id, 'map-tab');

  const none = await openCity({ data: fullData });
  assert.equal(none.$('#summary-outline').hidden, true, 'an outline with no boundary to draw');
});

test('under every owner\'s scope the need per resident is every owner\'s, without the city\'s spending', async () => {
  const pop = 10_000;
  const meta = { ...metaJSON, metrics: { ...metaJSON.metrics, population: { total: pop } } };
  // Hold steady costs $1 a square meter, so it follows the streets in view.
  const areaOf = (cohorts) => cohorts.reduce((sum, c) => sum + c.area, 0);
  const perArea = (input) => {
    const out = sim(input);
    if (input.solvency) out.break_even_budget = areaOf(input.cohorts);
    return out;
  };
  const h = await openCity({ data: { ...fullData, 'meta.json': meta }, simulate: perArea });
  h.win.onWasmReady();
  await h.flush();
  const need = () => tile(h, 'Needed per resident');
  const roads = (cohorts) => areaOf(cohorts.filter((c) => c.resource_type === 'roads'));
  const money = h.win.PvmtCommon.fmtMoney;
  assert.ok(need().startsWith(money(roads(seedJSON.city_cohorts) / pop) + '/yr'), need());
  assert.match(need(), /The city spends/);
  h.win.selectScope('all');
  assert.ok(need().startsWith(money(roads(seedJSON.cohorts) / pop) + '/yr'), need());
  assert.doesNotMatch(need(), /The city spends/, 'the city\'s budget is set against streets it does not pay for');
});

test('the need per resident is at the city\'s own settings in either scope, valid tiers or not', async () => {
  const meta = { ...metaJSON, metrics: { ...metaJSON.metrics, population: { total: 10_000 } } };
  // Hold steady follows the streets in view and the cost multiplier.
  const simulate = (input) => {
    const out = sim(input);
    if (input.solvency) out.break_even_budget = input.cohorts.reduce((sum, c) => sum + c.area, 0) * (input.cost_multiplier || 1);
    return out;
  };
  const h = await openCity({ data: { ...fullData, 'meta.json': meta }, simulate });
  h.win.onWasmReady();
  await h.flush();
  const need = () => tile(h, 'Needed per resident');
  const city = need();
  h.win.selectScope('all');
  const all = need();
  assert.notEqual(all, city, 'fixture: every owner has more streets than the city');

  drag(h.win, '#multiplier-slider', '2');
  assert.equal(need(), all, 'it follows the cost multiplier');
  h.win.selectScope('city');
  assert.equal(need(), city);

  const cost = h.$('#tier-inputs input[data-tier="0"][data-field="cost_per_sqm"]');
  cost.value = '-5';
  cost.dispatchEvent(new h.win.Event('input'));
  h.win.selectScope('all');
  assert.equal(need(), all, 'the city\'s need is shown as every owner\'s');
});

test('Summary says when the starting condition is assumed', async () => {
  const forecast = forecastJSON.map((f) => (f.resource_type === 'roads' ? { ...f, initial_pci_source: 'default' } : f));
  const h = await ready({ data: { ...fullData, 'forecast.json': forecast } });
  assert.match(tile(h, 'Street condition'), /today \(assumed/);
  // A condition the reader set is theirs, not an assumption about the city.
  drag(h.win, '#pci-slider', '60');
  assert.doesNotMatch(tile(h, 'Street condition'), /assumed/);
  assert.doesNotMatch(tile(await ready(), 'Street condition'), /assumed/);
});

test('a budget too large to score shows its dollars, not its share', async () => {
  // Hidden Hills' budget is 22 times its hold-steady cost: the headline says
  // the two likely cover different streets, so no figure may divide them.
  const small = TODAY / 22;
  const h = await ready({ simulate: (input) => {
    const out = sim(input);
    if (input.solvency) out.break_even_budget = small;
    return out;
  } });
  assert.match(tile(h, 'Yearly budget'), /\| More than 3× what holding steady takes/);
  const spoken = h.$('#budget-slider').getAttribute('aria-valuetext');
  assert.match(spoken, /, more than 3× hold-steady$/);
});
