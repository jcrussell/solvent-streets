// The Compare tab's road width chart and its mark for cities whose widths
// are assumed (meta.json widths, the same object compare.json carries).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load } from './harness.mjs';
import { metaJSON, scenariosJSON, forecastJSON, seedJSON } from './fixtures.mjs';

const bare = Object.fromEntries(Object.entries(metaJSON).filter(([key]) => key !== 'widths'));

// city is one element of the array renderCompare consumes, with the given
// widths (none when null).
function city(name, widths, slug) {
  return {
    slug: slug || name.toLowerCase(),
    name,
    meta: widths ? { ...bare, widths } : bare,
    scenarios: scenariosJSON,
    seed: seedJSON,
    forecast: forecastJSON,
  };
}
const widths = (used, tags, measured, uncertainty) => ({
  scope: 'city', measured, total: { length_m: 100000, mean_width_m: used, tag_width_m: tags, read_m: measured ? 10000 : 0 }, uncertainty,
});
const sampled = { basis: 'sample', area_error: 0.061, sampling_error: 0.02 };
const none = { basis: 'none', area_error: 0.11, area_bias: 0.073 };

const cities = () => [
  city('Wide', widths(11, 8, true, sampled)),
  city('Unmeasured', widths(10, 7, false, none)),
  city('Narrow', widths(9, 6.5, true, { basis: 'full', area_error: 0.061 })),
  // Measured, but with no figure for how sure: it has no range.
  city('Unsure', widths(9.5, 7, true, undefined)),
  // Computed before the summary was stored: not on the chart at all.
  city('Old', null),
];

async function renderWith(list, units = 'metric') {
  const h = load({ data: { 'meta.json': metaJSON, 'scenarios.json': scenariosJSON, 'forecast.json': forecastJSON, 'forecast_seed.json': seedJSON } });
  await h.flush();
  h.win.onWasmReady();
  await h.flush();
  h.win.selectUnits(units);
  await h.flush();
  h.win.renderCompare(list);
  return h;
}

// widthChart is the chart drawn on the width card's canvas.
const widthChart = (h) => h.win.__charts.filter((c) => c.data && c.data.datasets[0] && /^Average road width/.test(c.data.datasets[0].label)).at(-1);

test('the width chart ranks every city with a summary, narrowest first, measured apart from not', async () => {
  const h = await renderWith(cities());
  const chart = widthChart(h);
  assert.ok(chart, 'no width chart was drawn');
  assert.equal(h.$('#compare-width-card').hidden, false);
  assert.deepEqual(Array.from(chart.data.labels), ['Narrow', 'Unsure', 'Unmeasured', 'Wide']);
  const [measured, unmeasured, tags, range] = chart.data.datasets.map((d) => JSON.parse(JSON.stringify(d.data)));
  assert.deepEqual(measured, [9, 9.5, null, 11]);
  assert.deepEqual(unmeasured, [null, null, 10, null]);
  assert.deepEqual(tags, [6.5, 7, 7, 8]);
  // The range is the width less and plus the road area's uncertainty: 6.1%
  // of 9 m for a city read in full; 6.4% of 11 m for a sample, whose two
  // errors add in quadrature. Other cities' averages run 7.3% high, so an
  // unmeasured city's range is 11% either side of 10 / 1.073 = 9.3 m, below
  // the width used. A city with no figure has no range.
  assert.deepEqual(range, [[8.5, 9.5], null, [8.3, 10.3], [10.3, 11.7]]);
  // Marks are positions, not bars from zero.
  assert.equal(chart.options.scales.y.beginAtZero, false);
  assert.match(h.$('#compare-width-scope').textContent, /^All 4 cities with width data, narrowest to widest\. 3 measured, 1 not yet measured\.$/);
  // Each mark is told apart by more than color, and the legend names it.
  assert.notEqual(chart.data.datasets[0].pointStyle, chart.data.datasets[1].pointStyle);
  assert.ok(chart.data.datasets.length === 4 && chart.data.datasets.every((d) => d.label.length > 0), 'a mark has no legend name');
});

test('the width chart follows the units toggle', async () => {
  const h = await renderWith(cities(), 'imperial');
  const chart = widthChart(h);
  assert.equal(JSON.parse(JSON.stringify(chart.data.datasets[0].data))[0], 29.5);
  assert.match(chart.options.scales.y.title.text, /\(ft\)$/);
});

test('the tooltip says in words what each mark is', async () => {
  const h = await renderWith(cities());
  const chart = widthChart(h);
  const label = (datasetIndex, dataIndex) => chart.options.plugins.tooltip.callbacks.label({
    datasetIndex, dataIndex, dataset: chart.data.datasets[datasetIndex], raw: chart.data.datasets[datasetIndex].data[dataIndex],
  });
  assert.equal(label(0, 0), 'Average road width: 9.0 m (measured)');
  assert.equal(label(1, 2), 'Average road width: 10.0 m (not measured: an estimate)');
  assert.equal(label(2, 0), 'Map tags alone: 6.5 m');
  assert.equal(label(3, 2), 'Probably between 8.3 and 10.3 m (other cities\' averages tend to run high)');
  assert.equal(label(3, 0), 'Probably between 8.5 and 9.5 m');
  // A city's empty marks stay out of its tooltip.
  assert.equal(chart.options.plugins.tooltip.filter({ raw: null }), false);
  assert.equal(chart.options.plugins.tooltip.filter({ raw: 9 }), true);
});

test('the city in view is picked out on the width chart, and again when it changes', async () => {
  // The page's own city is one of the cities charted.
  const probe = await renderWith([]);
  const slug = probe.get('DATA_PREFIX').replace(/^cities\//, '').replace(/\/$/, '');
  assert.ok(slug.length > 0, 'the fixture page has no city in view');
  const list = [city('Wide', widths(11, 8, true, sampled), slug), city('Narrow', widths(9, 6.5, true, sampled)), city('Unmeasured', widths(10, 7, false, none))];
  const h = await renderWith(list);
  const chart = widthChart(h);
  const radius = () => JSON.parse(JSON.stringify(Array.from(chart.data.datasets).slice(0, 2).map((d) => d.pointRadius)));
  // Axis order: Narrow, Unmeasured, Wide. Wide is the city in view: the mark
  // at its place is the large one (in both series; only one has a mark there).
  assert.deepEqual(radius(), [[4, 4, 7], [5, 5, 8]]);
  const border = (i) => chart.data.datasets[0].pointBorderColor({ dataIndex: i });
  assert.equal(border(0), chart.data.datasets[0].pointBackgroundColor(), 'a city not in view is ringed');
  assert.notEqual(border(2), border(0), 'the city in view has no ring');
  assert.match(h.$('#compare-width-ringed').textContent, /^ The ringed mark is .+\.$/, 'the ring is not explained');
  // The view moves to the unmeasured city: its mark is the large one now.
  h.get("DATA_PREFIX = 'cities/unmeasured/'");
  h.win.markCurrentCity();
  assert.deepEqual(radius(), [[4, 7, 4], [5, 8, 5]]);
});

test('with no width summary anywhere the card is hidden and no chart drawn', async () => {
  const h = await renderWith([city('Old', null), city('Older', null)]);
  assert.equal(h.$('#compare-width-card').hidden, true);
  assert.equal(widthChart(h), undefined);
  assert.equal(h.$('#widths-assumed-note').hidden, true);
});

test('a city whose widths are assumed is marked in the leaderboards, with a note', async () => {
  const h = await renderWith(cities());
  assert.equal(h.$('#widths-assumed-note').hidden, false);
  assert.match(h.$('#widths-assumed-note').textContent, /^‡ Road widths assumed/);
  const marked = new Set(h.$$('#leaderboard-list .lb-row').filter((r) => r.querySelector('.widths-assumed'))
    .map((r) => r.getAttribute('data-slug')));
  assert.deepEqual([...marked], ['unmeasured']);
  assert.ok(h.$('#leaderboard-list .widths-assumed').getAttribute('title').length > 0, 'the mark does not say what it means');

  // Every city measured: no mark and no note.
  const all = await renderWith([city('Wide', widths(11, 8, true, sampled)), city('Narrow', widths(9, 6.5, true, sampled))]);
  assert.equal(all.$('#widths-assumed-note').hidden, true);
  assert.equal(all.$('#leaderboard-list .widths-assumed'), null);
});
