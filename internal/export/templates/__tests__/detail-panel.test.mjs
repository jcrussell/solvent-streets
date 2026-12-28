// The map's detail views. Clicking a hex opens a popup on the map with that
// hex's breakdown and leaves the city summary in the stats panel; dragging a
// region replaces #stats with its totals and a close button that restores
// the summary. A resource toggle, scope switch or units switch must leave an
// open popup or panel working, describing what the map now shows, and
// closing the region panel must land on a summary that reflects the change.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { openCity, hexFC, hexMetricsFile } from './harness.mjs';
import { fullData, metaJSON } from './fixtures.mjs';

// hex:0:0 has parking only outside the city limits, so the scope switch
// changes what its panel lists; hex:0:1 is identical in both scopes.
const grid = hexFC([
  {
    all: { roads: { area: 1000, share: 0.4 }, parking: { area: 3000, share: 0.7, spaces: 120 } },
    city: { roads: { area: 1000, share: 0.4 } },
  },
  { all: { roads: { area: 500, share: 0.2 } }, city_same: 1 },
]);

const costSummary = {
  all: { roads: { area: 1500, year1_need: 15000 }, parking: { area: 3000, year1_need: 6000 } },
  city: { roads: { area: 1500, year1_need: 15000 } },
};

// 132 residents, so the per-resident card shows in the summary.
const population = {
  label: 'Population', unit: '', format: 'int', source: 'test',
  scale: { kind: 'sequential', transform: 'linear', bands: [10, 100] },
  values: { 'hex:0:0': 50, 'hex:0:1': 82 },
};

// Fire response from two stations, so the popup has a Services row.
const fire = {
  label: 'Fire response', unit: 's', format: 'minutes', source: 'test', group: 'services', order: 1, threshold_s: 240,
  scale: { kind: 'sequential', transform: 'linear', bands: [240, 480] },
  values: { 'hex:0:0': 205, 'hex:0:1': 300 },
  refs: { 'hex:0:0': 0, 'hex:0:1': 1 },
  points: [
    { id: 'n/1', name: 'Station 4', position: [0, 0], source: 'osm' },
    { id: 'n/2', name: 'Station 7', position: [1, 1], source: 'osm' },
  ],
};

function loadGrid(metrics = {}) {
  return openCity({ data: {
    'meta.json': { ...metaJSON, metrics: { ...metaJSON.metrics, population: { min: 2, median: 50, max: 80, total: 132 } } },
    'hexgrid.geojson': grid,
    'hex-cost-summary.json': costSummary,
    'hex-metrics.json': hexMetricsFile({ population, fire_response_s: fire, ...metrics }),
  } });
}

// clickHex fires the map's click handlers for a click on a hex, as MapLibre
// would: the map-wide one (which closes an open popup) and the hex-fill one
// (which opens it at the clicked point).
function clickHex(h, id, lngLat = { lng: 0.5, lat: 0.5 }) {
  for (const fn of h.win.__mapHandlers.get('click')) fn({ features: [{ properties: { hex_id: id } }], lngLat });
}

// clickMap fires them for a click off the hexes: no features.
function clickMap(h) {
  for (const fn of h.win.__mapHandlers.get('click')) fn({ lngLat: { lng: 5, lat: 5 } });
}

function untick(h, type) {
  const cb = h.$(`#toggles input[data-type="${type}"]`);
  cb.checked = false;
  cb.dispatchEvent(new h.win.Event('change'));
}

const popup = (h) => h.$('.maplibregl-popup.hex-popup');

// hexRows names the resources the open hex popup lists: the pavement table's
// rows but the total.
const hexRows = (h) => Array.from(popup(h).querySelectorAll('.hex-detail tr:not(.total-row) td:first-child'))
  .map((td) => td.textContent);

// The rows of the panel and the popup carry no metric key, only a label. A
// row that shows a registry or stored metric is found by that metric's own
// label (lookupMetric: PVMT_CONFIG.hex_metrics, then hex-metrics.json), and
// read back to its key the same way, so no label is spelled out here.
const metricLabel = (h, key) => h.win.lookupMetric(key).label;
const metricKey = (h, label) => {
  const key = [...h.win.PVMT_CONFIG.hex_metrics.map((m) => m.key), ...Object.keys(h.get('hexMetrics'))]
    .find((k) => metricLabel(h, k) === label);
  assert.ok(key, `the row "${label}" matches no metric`);
  return key;
};

// The ratio rows divide the page's RATIO_FIGURES, in order, by the residents or
// the homes; the maintained area is the figure that divides `area`.
const ratioArea = (h, over) => {
  const i = h.get('RATIO_FIGURES').findIndex((f) => f.prop === 'area');
  const values = h.$$('#stats .ratio-rows[data-over="' + over + '"] .stat-value');
  return values[i] && values[i].textContent;
};
const perResidentArea = (h) => ratioArea(h, 'population');

// regionSummary reads the Selected Region card's rows by key: hexes, land
// area, maintained area, the share of land maintained, and the year-1 need
// when there is one.
const regionSummary = (h) => {
  const rows = h.$$('#stats .region-detail .summary-card .stat-row');
  const value = (key) => rows.find((r) => r.dataset.key === key)?.querySelector('.stat-value').textContent;
  return {
    hexes: value('hexes'), land: value('land'), maintained: value('maintained'), share: value('share'), need: value('need'),
    labels: rows.map((r) => r.querySelector('.stat-label').textContent),
  };
};

// pavementGroup is the popup group holding the per-resource table.
const pavementGroup = (h) => Array.from(popup(h).querySelectorAll('.hex-group')).find((g) => g.querySelector('table'));

test('a hex click opens a popup with its details and keeps the city summary in the panel', async () => {
  const h = await loadGrid();
  h.win.selectScope('all', { push: false });
  const summary = h.$('#stats').innerHTML;
  clickHex(h, 'hex:0:0', { lng: 0.25, lat: 0.75 });

  const p = popup(h);
  assert.ok(p, 'the click opened no popup');
  assert.equal(p.querySelector('.hex-detail').dataset.hex, 'hex:0:0');
  assert.deepEqual(hexRows(h), ['parking', 'roads']);
  // The hex's 120 parking spaces sit under its pavement table, named as the
  // Color by option for them is.
  assert.deepEqual(Array.from(pavementGroup(h).querySelectorAll('.stat-row'), (r) =>
    [metricKey(h, r.querySelector('.stat-label').textContent), r.querySelector('.stat-value').textContent]),
  [['parking_spaces', '120']]);
  assert.deepEqual(h.win.__popups[0].lngLat, { lng: 0.25, lat: 0.75 }, 'the popup is not at the clicked point');
  assert.equal(p.getAttribute('role'), 'dialog');
  assert.equal(p.getAttribute('aria-labelledby'), 'hex-popup-title');
  // The live region announces the popup: its heading and what it leads with.
  const announced = h.$('#hex-popup-status').textContent;
  assert.ok(announced.includes(p.querySelector('#hex-popup-title').textContent), 'the popup is not announced: ' + announced);
  assert.ok(announced.includes(p.querySelector('.hex-sub').textContent), 'the announcement does not describe the hex: ' + announced);

  assert.equal(h.$('#stats').innerHTML, summary, 'the click replaced the city summary');
  assert.equal(h.$('#stats .hex-detail'), null);

  p.querySelector('.maplibregl-popup-close-button').click();
  assert.equal(popup(h), null, 'the close button left the popup open');
  assert.equal(h.$('#hex-popup-status').textContent, '');
});

test('another hex moves the popup; a click off the hexes or Escape closes it', async () => {
  const h = await loadGrid();
  clickHex(h, 'hex:0:0');
  clickHex(h, 'hex:0:1', { lng: 0.9, lat: 0.1 });
  assert.equal(h.$$('.maplibregl-popup').length, 1);
  assert.equal(h.win.__popups.length, 1, 'a second popup was made rather than the first moved');
  assert.equal(popup(h).querySelector('.hex-detail').dataset.hex, 'hex:0:1');
  assert.deepEqual(h.win.__popups[0].lngLat, { lng: 0.9, lat: 0.1 });

  clickMap(h);
  assert.equal(popup(h), null, 'a click off the hexes left the popup open');

  clickHex(h, 'hex:0:0');
  h.doc.dispatchEvent(new h.win.KeyboardEvent('keydown', { key: 'Escape' }));
  assert.equal(popup(h), null, 'Escape left the popup open');
});

test('the popup closes on a city change and a Color by change', async () => {
  const h = await loadGrid();
  clickHex(h, 'hex:0:0');
  await h.win.loadCityData();
  await h.flush();
  assert.equal(popup(h), null, 'a city load left the old city\'s hex open');

  clickHex(h, 'hex:0:0');
  h.win.selectHexMetric('population', { push: false });
  assert.equal(popup(h), null, 'a Color by change left the popup open');
});

test('the hover tooltip stays off the hex the popup shows', async () => {
  const h = await loadGrid();
  const hover = (id) => {
    for (const fn of h.win.__mapHandlers.get('mousemove')) {
      fn({ features: [{ properties: { hex_id: id, share: 0.4, area: 1000 } }], point: { x: 10, y: 10 }, originalEvent: { clientX: 10, clientY: 10 } });
    }
  };
  const tip = h.$('#hex-tooltip');
  hover('hex:0:0');
  assert.equal(tip.style.display, 'block');
  clickHex(h, 'hex:0:0');
  assert.equal(tip.style.display, 'none', 'the tooltip stayed up over the new popup');
  hover('hex:0:0');
  assert.equal(tip.style.display, 'none', 'the popup\'s own hex showed a tooltip over it');
});

test('the hex popup follows a resource toggle', async () => {
  const h = await loadGrid();
  h.win.selectScope('all', { push: false });
  clickHex(h, 'hex:0:0');
  untick(h, 'parking');
  assert.deepEqual(hexRows(h), ['roads'], 'the open popup still lists the toggled-off resource');
  // Roads only: 1500 m² over 132 residents.
  assert.equal(perResidentArea(h), '122 sq ft', 'the summary did not follow the toggle');
});

test('the hex popup follows a scope switch', async () => {
  const h = await loadGrid();
  clickHex(h, 'hex:0:0');
  assert.deepEqual(hexRows(h), ['roads'], 'city scope has no parking in this hex');
  h.win.selectScope('all', { push: false });
  assert.deepEqual(hexRows(h), ['parking', 'roads'], 'the open popup kept the old scope');
});

test('the hex popup stays open across a units switch and follows it', async () => {
  const h = await loadGrid();
  clickHex(h, 'hex:0:0');
  // The pavement table's area cell carries the unit.
  const area = () => popup(h).querySelector('.hex-detail tr td:nth-child(2)').textContent;
  const imperial = h.win.areaUnit();
  assert.ok(area().endsWith(imperial), area());
  h.win.selectUnits('metric');
  assert.ok(popup(h), 'switching units closed the popup');
  assert.notEqual(h.win.areaUnit(), imperial);
  assert.ok(area().endsWith(h.win.areaUnit()), 'the open popup kept the old units: ' + area());
  assert.ok(!popup(h).textContent.includes(imperial), 'the open popup kept the old units');
});

test('the region panel stays open and closable after a resource toggle and follows it', async () => {
  const h = await loadGrid();
  h.win.selectScope('all', { push: false });
  selectAll(h);
  assert.ok(h.$('#stats .region-detail'), 'the drag did not open the region panel');
  assert.equal(regionSummary(h).need, '$21.0K');
  // One name for the metric: the panel row reads as the "Color by" option
  // does.
  assert.equal(regionSummary(h).labels.at(-1), metricLabel(h, 'year1_need'));

  untick(h, 'parking');
  assert.ok(h.$('#stats .region-detail'), 'the toggle closed the region panel');
  assert.equal(regionSummary(h).need, '$15.0K', 'the region panel kept the toggled-off resource');

  h.$('#close-region').click();
  assert.equal(h.$('#stats .region-detail'), null, 'the close button stopped working after the toggle');
  assert.equal(perResidentArea(h), '122 sq ft');
});

// The pavement of a hex nobody lives in counts too, as it does for the city.
test('a region that covers the city has the city\'s per-resident and per-home figures', async () => {
  const people = { ...population, values: { 'hex:0:0': 50 } };
  const h = await openCity({ data: {
    'meta.json': metaJSON,
    'hexgrid.geojson': grid,
    'hex-cost-summary.json': costSummary,
    'hex-metrics.json': hexMetricsFile({ population: people, housing_units: { ...people, label: 'Housing units', values: { 'hex:0:0': 20 } } }),
  } });
  const areas = () => ['population', 'housing_units'].map((over) => ratioArea(h, over));
  const city = areas();
  assert.ok(city.every(Boolean) && city[0] !== city[1], 'fixture: ' + city);
  selectAll(h);
  assert.ok(h.$('#stats .region-detail'), 'the drag did not open the region panel');
  assert.deepEqual(areas(), city);
});

test('the region hex count does not depend on Color by', async () => {
  // A third hex with residents but no pavement: a stored metric paints it,
  // but it is in the region either way.
  const empty = { type: 'Feature', geometry: grid.features[0].geometry, properties: { id: 'hex:0:2', all: {} } };
  const pop = { ...population, values: { ...population.values, 'hex:0:2': 7 } };
  const h = await openCity({ data: {
    'meta.json': metaJSON,
    'hexgrid.geojson': { ...grid, features: [...grid.features, empty] },
    'hex-cost-summary.json': costSummary,
    'hex-metrics.json': hexMetricsFile({ population: pop }),
  } });
  const regionCount = () => {
    selectAll(h);
    const n = regionSummary(h).hexes;
    h.$('#close-region').click();
    return n;
  };
  assert.equal(regionCount(), '3');
  h.win.selectHexMetric('population');
  assert.equal(regionCount(), '3', 'the count follows Color by');
});

// metricRows is the popup's metric rows as one [[metric key, value, point of
// service]] list per group, the groups in the order shown, without the
// pavement table's. The value is the row's own text, apart from the point of
// service set under it (.stat-ref).
const metricRows = (h) => Array.from(popup(h).querySelectorAll('.hex-group')).filter((g) => g !== pavementGroup(h))
  .map((g) => Array.from(g.querySelectorAll('.stat-row'), (r) => {
    const value = r.querySelector('.stat-value');
    const ref = value.querySelector('.stat-ref');
    return [metricKey(h, r.querySelector('.stat-label').textContent), value.firstChild.textContent, ref ? ref.textContent : null];
  }));

test('the hex popup groups pavement, people and services', async () => {
  const h = await loadGrid();
  h.win.selectScope('all', { push: false });
  clickHex(h, 'hex:0:0');
  const p = popup(h);
  assert.ok(p.querySelector('h3').textContent.trim().length > 0, 'the popup has no heading');
  assert.equal(p.querySelector('h3').id, p.getAttribute('aria-labelledby'), 'the dialog is not labeled by its heading');
  assert.doesNotMatch(p.textContent, /hex:0:0/, 'the popup shows the internal hex id');
  // Land is the first listed resource's area over its share: 3000 m² of
  // parking at 0.7 is a 4,286 m² hex, 1.1 acres. Roads and parking
  // together cover all of it.
  const sub = p.querySelector('.hex-sub').textContent;
  assert.ok(sub.includes('1.1 ' + h.win.areaLargeUnit()), sub);
  assert.match(sub, /\b100%/);
  assert.deepEqual(hexRows(h), ['parking', 'roads']);
  // Three groups, each under a heading of its own, pavement first.
  const groups = Array.from(p.querySelectorAll('.hex-group'));
  assert.equal(groups.length, 3);
  assert.equal(groups[0], pavementGroup(h));
  const headings = groups.map((g) => g.querySelector('h4').textContent.trim());
  assert.ok(headings.every((t) => t.length > 0) && new Set(headings).size === 3, 'the groups are not told apart: ' + headings);
  assert.match(p.querySelector('.total-row').textContent, /\$16\.0K/, 'the cost summary\'s year-1 cost is missing');
  // The people living there (per-resident ratios are city and region
  // figures, not per hex), then the services that reach them: 205 s from the
  // hex's nearest station, which is named under the time.
  assert.deepEqual(metricRows(h), [
    [['population', '50', null]],
    [['fire_response_s', '3 min 25 s', fire.points[fire.refs['hex:0:0']].name]],
  ]);
  // Each metric sits under the heading the page files its registry group under.
  assert.equal(h.win.lookupMetric('fire_response_s').group, 'services');
  assert.deepEqual(headings.slice(1), ['population', 'fire_response_s'].map((k) => h.win.metricGroup(h.win.lookupMetric(k))));
});

test('a hex with no stored metrics shows no People or Services group', async () => {
  const h = await openCity({ data: { 'meta.json': metaJSON, 'hexgrid.geojson': grid, 'hex-cost-summary.json': costSummary } });
  clickHex(h, 'hex:0:1');
  assert.deepEqual(Array.from(popup(h).querySelectorAll('.hex-group')), [pavementGroup(h)]);
  assert.deepEqual(metricRows(h), []);
  assert.deepEqual(hexRows(h), ['roads']);
});

// selectAll drags a region over every hex. The drag starts on the map and is
// released on the window; touch does it with a finger, to is where it ends.
function selectAll(h, { touch = false, to = 10 } = {}) {
  h.win._map.unproject = ([x]) => (x === 0 ? { lng: -1, lat: -1 } : { lng: 2, lat: 2 });
  if (h.$('#region-select-btn').getAttribute('aria-pressed') !== 'true') h.$('#region-select-btn').click();
  const at = (x) => (touch ? { touches: [{ clientX: x, clientY: x }] } : { clientX: x, clientY: x });
  for (const fn of h.win.__mapHandlers.get(touch ? 'touchstart' : 'mousedown')) fn({ originalEvent: at(0) });
  const up = new h.win.Event(touch ? 'touchend' : 'mouseup');
  h.win.dispatchEvent(Object.assign(up, touch ? { touches: [], changedTouches: at(to).touches } : at(to)));
}
const highlighted = (h) => {
  const src = h.win._map.getSource('region-highlight');
  return src && h.win._map.getLayer('region-highlight') ? Array.from(src.data.features, (f) => f.properties.hex_id).sort() : null;
};

// regionValues are the region's stat values, in order, for a resource type
// or a stored metric's key.
const regionValues = (h, of) => {
  const rows = h.$(`#stats .region-detail :is([data-type="${of}"], [data-metric="${of}"])`);
  assert.ok(rows, `the region has no rows for ${of}`);
  return Array.from(rows.querySelectorAll('.stat-value'), (v) => v.textContent);
};

test('the region shows the city panel\'s cards: summary, each resource, each metric', async () => {
  const h = await loadGrid();
  h.win.selectScope('all', { push: false });
  h.win.selectHexMetric('fire_response_s', { push: false });
  selectAll(h);
  // A 4,286 m² hex (parking's 3000 m² at 0.7) and a 2,500 m² one (roads'
  // 500 m² at 0.2), with 4,500 m² paved between them: the share is paved
  // over land, not the paved-area-weighted mean of the hexes' shares.
  const summary = regionSummary(h);
  assert.deepEqual([summary.hexes, summary.land, summary.maintained, summary.share, summary.need],
    ['2', '1.7', '1.1', '66.3%', '$21.0K']);
  // The two areas are in the large unit, and say so.
  assert.equal(h.win.areaLargeUnit(), 'acres');
  for (const at of [1, 2]) assert.ok(summary.labels[at].includes('acres'), summary.labels[at]);
  // The summary first, then the pavement with the resources in the city
  // panel's order.
  const cards = h.$$('#stats .region-detail .stat-card');
  assert.ok(cards[0].classList.contains('summary-card'));
  assert.equal(cards[1].querySelector('h3').textContent, 'Pavement');
  assert.deepEqual(Array.from(cards[1].querySelectorAll('.type-rows'), (r) => r.dataset.type), ['roads', 'parking']);
  // A resource's rows: its area, the spaces where it has any, the year-1 need.
  const parking = regionValues(h, 'parking');
  assert.equal(parking.length, 3);
  assert.equal(parking[1], '120');
  const roads = regionValues(h, 'roads');
  assert.equal(roads.length, 2, 'roads have no parking spaces to list');
  assert.equal(roads.at(-1), '$15.0K');
  // The metrics: the share of the hexes within the threshold and their
  // median time, and the residents in them.
  assert.deepEqual(regionValues(h, 'fire_response_s'), ['100%', '4 min 13 s']);
  assert.deepEqual(regionValues(h, 'population'), ['132']);
});

test('a region gives the median hex of a width or a density, and says so', async () => {
  const spec = (label, format, group, a, b) => ({ ...population, label, format, group, values: { 'hex:0:0': a, 'hex:0:1': b } });
  const h = await loadGrid({
    mean_width: spec('Road width', 'meters', 'pavement', 9, 11),
    width_local_share: spec('Width measured nearby', 'percent', 'pavement', 0, 1),
    population_density: spec('Population density', 'density', 'people', 0.00001, 0.00003),
  });
  selectAll(h);
  const row = (key) => {
    const r = h.$(`#stats .region-detail [data-metric="${key}"]`);
    return [r.querySelector('.stat-label').textContent, r.querySelector('.stat-value').textContent];
  };
  assert.deepEqual(row('mean_width'), ['Road width (median hex)', h.win.widthText(10)]);
  // meta.json has no density for the city: the region's own hexes do.
  assert.deepEqual(row('population_density'), [h.win.densityLabel() + ' (median hex)', '52']);
  // A share of a hex's roads says nothing of the region as a whole.
  assert.equal(h.$('#stats .region-detail [data-metric="width_local_share"]'), null);
});

test('a region says when its width is for the city\'s roads only, and gives no density of nobody', async () => {
  const spec = (label, format, a, b) => ({ ...population, label, format, values: { 'hex:0:0': a, 'hex:0:1': b } });
  const h = await openCity({ data: {
    'meta.json': { ...metaJSON, widths: { scope: 'city', measured: true, total: { length_m: 1000, mean_width_m: 9.7, mean_tag_width_m: 6.2, length_m_by_width_source: { read: 500 } }, classes: [] } },
    'hexgrid.geojson': grid, 'hex-cost-summary.json': costSummary,
    'hex-metrics.json': hexMetricsFile({ mean_width: spec('Road width', 'meters', 9, 11), population_density: spec('Population density', 'density', 0, 1e-8) }),
  } });
  h.win.selectScope('all', { push: false });
  selectAll(h);
  const label = () => h.$('#stats .region-detail [data-metric="mean_width"] .stat-label').textContent;
  assert.match(label(), /city-maintained/);
  assert.equal(h.$('#stats .region-detail [data-metric="population_density"]'), null);
  h.win.selectScope('city', { push: false });
  assert.doesNotMatch(label(), /city-maintained/);
});

test('a region is drawn by touch, and a click or tap draws none', async () => {
  const h = await loadGrid();
  const pressed = () => h.$('#region-select-btn').getAttribute('aria-pressed');
  for (const touch of [false, true]) {
    selectAll(h, { touch, to: 2 });
    assert.equal(h.$('#stats .region-detail'), null, 'a click selected a region');
    assert.equal(pressed(), 'true', 'a click ended the selection');
    selectAll(h, { touch });
    assert.ok(h.$('#stats .region-detail'), 'the drag drew no region');
    assert.equal(pressed(), 'false');
    h.$('#close-region').click();
  }
});

test('a region counts its unpaved land, its spaces without area and the hexes no station reaches', async () => {
  // hex:0:1 has no pavement, and hex:0:2 parking with spaces but no area.
  const square = hexFC([
    { all: { roads: { area: 1000, share: 0.1 } }, city_same: 1 },
    { all: {} },
    { all: { parking: { area: 0, share: 0, spaces: 40 } }, city_same: 1 },
  ]);
  const hex = (/** @type {number} */ x) => ({ type: 'Polygon', coordinates: [[[x, 0], [x, 0.001], [x + 0.001, 0.001], [x + 0.001, 0], [x, 0]]] });
  square.features.forEach((f, i) => { f.geometry = hex(i * 0.001); });
  const h = await openCity({ data: {
    'meta.json': { ...metaJSON, metrics: { fire_response_s: { min: 205, median: 205, max: 205, threshold_s: 240, within_threshold_share: 0.5, unreachable_count: 1 } } },
    'hexgrid.geojson': square,
    'hex-metrics.json': hexMetricsFile({ fire_response_s: { ...fire, values: { 'hex:0:0': 205 }, refs: { 'hex:0:0': 0 }, unreachable: ['hex:0:1'] } }),
  } });
  selectAll(h);
  const s = regionSummary(h);
  assert.equal(s.hexes, '3');
  // 1,000 of 10,000 m² in the first hex; the others are 0.001° squares.
  const land = 10_000 + 2 * (111.32 ** 2);
  assert.equal(s.land, h.win.PvmtCommon.fmtNum1(h.win.toAreaLarge(land)));
  assert.equal(s.share, h.win.PvmtCommon.pct1(1000 / land));
  assert.deepEqual(regionValues(h, 'parking').slice(0, 2), ['0.0', '40']);
  // One hex timed within, one no station reaches: the city's own 50%.
  assert.equal(regionValues(h, 'fire_response_s')[0], '50%');
});

test('a hex\'s land comes from its largest share, not a sliver\'s rounded one', async () => {
  const h = await openCity({ data: { 'meta.json': metaJSON,
    'hexgrid.geojson': hexFC([{ all: { parking: { area: 39, share: 0.001 }, roads: { area: 5180, share: 0.2 } }, city_same: 1 }]) } });
  assert.equal(Math.round(h.win.hexFigures('hex:0:0').land), 25900);
});

test('the region\'s hexes are highlighted until the selection is cleared or the city changes', async () => {
  const h = await loadGrid();
  h.win.selectScope('all', { push: false });
  selectAll(h);
  assert.deepEqual(highlighted(h), ['hex:0:0', 'hex:0:1']);

  untick(h, 'parking');
  assert.deepEqual(highlighted(h), ['hex:0:0', 'hex:0:1'], 'a toggle dropped the highlight');

  h.$('#clear-region').click();
  assert.equal(h.$('#stats .region-detail'), null, 'Clear selection left the region card open');
  assert.equal(highlighted(h), null, 'Clear selection left the highlight on the map');

  selectAll(h);
  h.$('#close-region').click();
  assert.equal(highlighted(h), null, 'closing the card left the highlight on the map');

  selectAll(h);
  await h.win.loadCityData();
  await h.flush();
  assert.equal(highlighted(h), null, 'a city change left the old region highlighted');
});

// Stations are a layer of their own: under the coloring they belong to they
// show without asking, and Layers shows or hides them under any other.
const stations = (h) => h.win._map.getSource('metric-points');
const stationsBox = (h) => Array.from(h.$$('#toggles label')).find((l) => l.textContent.trim() === 'Fire stations').querySelector('input');
// clickStation fires the map's click handlers as a click on a station over a
// hex would: the map-wide one, the hex's, then the station's.
function clickStation(h, point, hex = 'hex:0:0') {
  const lngLat = { lng: 0.5, lat: 0.5 };
  const [any, onHex, onStation] = h.win.__mapHandlers.get('click');
  any({ lngLat });
  onHex({ features: [{ properties: { hex_id: hex } }], lngLat });
  onStation({ features: [{ properties: { point } }], lngLat });
}

test('Layers shows the fire stations under any coloring', async () => {
  const h = await loadGrid();
  assert.equal(stations(h), undefined, 'stations drawn over a coloring that is not theirs, unasked');
  assert.equal(stationsBox(h).checked, false);
  stationsBox(h).click();
  assert.equal(stations(h).data.features.length, 2);
  assert.equal(h.get('hexMetric'), 'maintained_share', 'showing the stations changed the coloring');

  // Under their own coloring they show without asking, and can be hidden.
  const own = await loadGrid();
  own.win.selectHexMetric('fire_response_s', { push: false });
  assert.equal(stations(own).data.features.length, 2);
  assert.equal(stationsBox(own).checked, true);
  stationsBox(own).click();
  assert.equal(stations(own), undefined);
});

test('a station click opens its popup, over the hex under it, and outlines the hexes it serves', async () => {
  const h = await loadGrid();
  stationsBox(h).click();
  clickStation(h, 1);
  const p = popup(h);
  assert.equal(p.querySelector('#hex-popup-title').textContent, 'Station 7', 'the click ended on the hex, not the station');
  assert.equal(p.getAttribute('role'), 'dialog');
  const rows = Object.fromEntries(Array.from(p.querySelectorAll('.stat-row'), (r) =>
    [r.querySelector('.stat-label').textContent, r.querySelector('.stat-value').textContent]));
  // Station 7 is nearest to hex:0:1 alone: its 82 residents, five minutes away.
  assert.equal(rows['Nearest station for'], '1 hex');
  assert.equal(rows['Residents there'], '82');
  assert.match(rows['Typical fire response'], /^5(:00)? min/);
  assert.match(p.textContent, /OpenStreetMap/);
  assert.ok(h.$('#hex-popup-status').textContent.includes('Station 7'), 'the station is not announced');
  assert.deepEqual(Array.from(h.win._map.getSource('served-highlight').data.features, (f) => f.properties.hex_id), ['hex:0:1']);

  // A hex click takes the popup back and drops the outline.
  clickHex(h, 'hex:0:0');
  assert.equal(popup(h).querySelector('#hex-popup-title').textContent, 'Hex details');
  assert.equal(h.win._map.getSource('served-highlight'), undefined, 'the station\'s hexes stayed outlined');

  // Closing the station's popup drops it too, as does hiding the stations.
  clickStation(h, 0);
  assert.ok(h.win._map.getSource('served-highlight'));
  stationsBox(h).click();
  assert.equal(popup(h), null, 'the popup outlived its station');
  assert.equal(h.win._map.getSource('served-highlight'), undefined);
});

test('every panel card shows a figure, and names each once', async () => {
  const h = await loadGrid();
  assert.equal(h.$('#stats details'), null, 'a card hides rows');
  for (const card of h.$$('#stats .stat-card')) {
    assert.ok(card.querySelector('.stat-value'), card.textContent + ' has no figure');
    // Resources and metrics share a card, so a row must say whose it is.
    const labels = Array.from(card.querySelectorAll('.stat-label'), (l) => l.textContent);
    assert.equal(new Set(labels).size, labels.length, 'two rows read alike: ' + labels.join(', '));
  }
});

test('a hex with no pavement listed says why', async () => {
  const h = await openCity({ data: {
    ...fullData,
    'meta.json': metaJSON,
    'hexgrid.geojson': hexFC([
      { all: { roads: { area: 1000, share: 0.4 } } }, // another owner's road
      { all: { roads: { area: 1000, share: 0.4 } }, city_same: 1 },
      {},
    ]),
  } });
  const lead = (id) => { clickHex(h, id); return h.$('#hex-popup-status').textContent; };
  assert.match(lead('hex:0:0'), /no city-maintained pavement/);
  assert.match(lead('hex:0:1'), /40% city-maintained pavement/);
  assert.match(lead('hex:0:2'), /no mapped pavement/);
  h.win.selectScope('all', { push: false });
  assert.match(lead('hex:0:0'), /40% paved/);
  const roads = h.$('#toggles input[data-type="roads"]');
  roads.click();
  assert.match(lead('hex:0:0'), /no pavement in the layers shown/);
});

test('a region no station reaches says so', async () => {
  const h = await openCity({ data: {
    'meta.json': { ...metaJSON, metrics: { fire_response_s: { min: 205, median: 205, max: 205, threshold_s: 240, within_threshold_share: 0, unreachable_count: 2 } } },
    'hexgrid.geojson': grid,
    'hex-metrics.json': hexMetricsFile({ fire_response_s: { ...fire, values: {}, refs: {}, unreachable: ['hex:0:0', 'hex:0:1'] } }),
  } });
  selectAll(h);
  // The share within and the count, and no median of no times.
  assert.deepEqual(regionValues(h, 'fire_response_s'), ['0%', '2']);
});

test('while a region is drawn a tap then a drag does not zoom, and the right button draws nothing', async () => {
  const h = await loadGrid();
  h.$('#region-select-btn').click();
  assert.equal(h.win.__gestures.tapDragZoom, false);
  assert.notEqual(h.win.__gestures.touchZoomRotate, false, 'the pinch went with it');
  for (const fn of h.win.__mapHandlers.get('mousedown')) fn({ originalEvent: { clientX: 0, clientY: 0, button: 2 } });
  h.win.dispatchEvent(Object.assign(new h.win.Event('mouseup'), { clientX: 10, clientY: 10 }));
  assert.equal(h.$('#stats .region-detail'), null, 'the right button drew a region');
  h.$('#region-select-btn').click();
  assert.equal(h.win.__gestures.tapDragZoom, true);
});
