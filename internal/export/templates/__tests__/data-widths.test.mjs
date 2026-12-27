// The road widths, under the Data tab's Roads section: how the widths of the city in view
// were arrived at, how sure they are, where each road's width comes from and
// what the measured streets look like (meta.json widths).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { openCity } from './harness.mjs';
import { fullData, metaJSON } from './fixtures.mjs';

// part is a widths row: parts sets the length from each width source (read,
// name, near, class, prior, tags) and any other field.
const part = (length, width, tag, parts = {}) => {
  const bySource = { read: 0, name: 0, near: 0, class: 0, prior: 0, tags: 0 };
  const rest = {};
  for (const [k, v] of Object.entries(parts)) {
    if (k in bySource) bySource[k] = v; else rest[k] = v;
  }
  return { length_m: length, mean_width_m: width, mean_tag_width_m: tag, length_m_by_width_source: bySource, ...rest };
};
// measured: a city with a few stray readings, neither a sample nor measured
// street by street, so there is no figure for how sure its widths are and
// too few readings for a strip.
const measured = {
  scope: 'city',
  measured: true,
  total: part(100000, 9, 6.5, { read: 10000, name: 20000, near: 5000, class: 40000, prior: 15000, tags: 10000, read_count: 8, read_quantiles_m: [8, 9, 9.5, 10, 11] }),
  classes: [
    { class: 'residential', ...part(75000, 9.5, 5.5, { read: 10000, name: 20000, near: 5000, class: 40000, read_count: 8, read_quantiles_m: [8, 9, 9.5, 10, 11] }) },
    { class: 'service', ...part(10000, 3.5, 3.5, { tags: 10000 }) },
    { class: 'tertiary', ...part(15000, 11.34, 8.5, { prior: 15000 }) },
  ],
  area_change: 250000,
  readings: { reading_count: 105, sources: ['reader v3 on NAIP <2024>'], observed_from_date: '2024-05-15', observed_to_date: '2024-05-20' },
};
// stats sets the streets measured and sampled, and the quantiles of their
// widths.
const stats = (read, sample, q, hq) => ({
  read_count: read, sample_count: sample, read_quantiles_m: q,
  ...(hq ? { incidental_count: read - sample, incidental_quantiles_m: hq } : {}),
});
// sampledCity: 100 sampled streets and 30 more seen in the same imagery.
const sampledCity = {
  ...measured,
  total: { ...measured.total, ...stats(130, 100, [6, 7.5, 9, 10.5, 12], [7, 8, 9.5, 11, 13]) },
  classes: [
    { ...measured.classes[0], ...stats(104, 80, [6, 7, 9, 10, 11], [7, 8, 9.5, 10.5, 12]) },
    { ...measured.classes[1] },
    // Too few sampled streets for a strip of their own.
    { ...measured.classes[2], ...stats(4, 4, [9, 10, 11, 12, 13]) },
  ],
  uncertainty: { basis: 'sample', area_error: 0.061, sampling_error: 0.013 },
};
// fullCity: every street measured, none of them a sample.
const fullCity = {
  ...measured,
  total: { ...part(100000, 9, 6.5, { read: 91000, name: 4000, tags: 5000 }), ...stats(1700, 0, [6.5, 7.6, 9.4, 10.3, 11.8]) },
  classes: [
    { class: 'residential', ...part(95000, 9.3, 5.7, { read: 91000, name: 4000 }), ...stats(1700, 0, [6.5, 7.6, 9.4, 10.3, 11.8]) },
    { class: 'service', ...part(5000, 3.5, 3.5, { tags: 5000 }) },
  ],
  uncertainty: { basis: 'full', area_error: 0.061 },
};
const otherCities = {
  scope: 'city',
  measured: false,
  total: part(60000, 8.6, 6, { prior: 48000, tags: 12000 }),
  classes: [
    { class: 'residential', ...part(48000, 9.19, 5.5, { prior: 48000 }) },
    { class: 'service', ...part(12000, 3.5, 3.5, { tags: 12000 }) },
  ],
  area_change: 250000,
  uncertainty: { basis: 'none', area_error: 0.11, area_bias: 0.073 },
};
const unmeasured = {
  scope: 'city',
  measured: false,
  total: part(50000, 6.5, 6.5, { tags: 50000 }),
  classes: [{ class: 'residential', ...part(50000, 6.5, 6.5, { tags: 50000 }) }],
  area_change: 0,
};

// bare is the fixture's meta.json with no widths of its own.
const bare = Object.fromEntries(Object.entries(metaJSON).filter(([key]) => key !== 'widths'));

// open loads the Data tab of a city whose meta.json carries widths (none
// when widths is null).
function open(widths) {
  const meta = widths ? { ...bare, widths } : bare;
  const data = { ...fullData, 'meta.json': meta };
  return openCity({ data, url: 'https://example.test/index.html?city=alpha-ca&tab=data&view=roads' });
}

const tiles = ($$) => $$('#widths-tiles .headline-card').map(c => [c.querySelector('.label').textContent, c.querySelector('.value').textContent]);
const sources = ($$) => $$('#widths-sources li').map(li => [li.children[1].textContent, li.querySelector('.pct').textContent]);

test('a measured city says how much of its road length rests on measurements, and on which', async () => {
  const { $, $$ } = await open(measured);
  assert.match($('#widths-lead').textContent, /^75% of this city's road length takes its width from curb-to-curb measurements/);
  // Every source with any length, strongest evidence first, as its share.
  assert.deepEqual(sources($$), [
    ['Measured on the street itself', '10%'],
    ['From a measured street of the same name', '20%'],
    ['From the nearest measured streets', '5%'],
    ['This city\'s measured average for the type of road', '40%'],
    ['Average of the same type of road in other cities', '15%'],
    ['Guessed from map tags (road type, lanes, parking)', '10%'],
  ]);
  // The bar's segments are as wide as their shares.
  assert.deepEqual($$('#widths-sources .bar span').map(sp => Number(sp.style.flexGrow)), [0.1, 0.2, 0.05, 0.4, 0.15, 0.1]);
  assert.match($('#widths-readings').textContent, /Measurement record: 105 width measurements on file \(reader v3 on NAIP <2024>\)\. Imagery dated 2024-05-15 to 2024-05-20\./);
  assert.doesNotMatch($('#widths-readings').innerHTML, /<2024>/, 'a source is text, not markup');
  // 250,000 m² in the page's default large unit.
  assert.match($('#widths-change').textContent, /the measured widths add roughly 62 acres of road area/);
  // Neither a sample nor measured street by street: no figure for how sure,
  // and too few readings for a strip.
  assert.match($('#widths-sure').textContent, /not yet been estimated/);
  assert.deepEqual(tiles($$)[2], ['Total road area could be off by', 'Not estimated']);
  assert.equal($('#widths-dist'), null);
  const rows = $$('#widths-table tbody tr').map(tr => [...tr.querySelectorAll('td')].map(td => td.textContent));
  // Longest type first, as the roads by type above it, and the total last.
  assert.deepEqual(rows.map(r => r[0]), ['Residential', 'Connecting streets (tertiary)', 'Service roads', 'All roads']);
  // Measured, other cities' average, tags: each class's shares of its own length.
  assert.deepEqual(rows.map(r => r.slice(4)), [['100%', '0%', '0%'], ['0%', '100%', '0%'], ['0%', '0%', '100%'], ['75%', '15%', '10%']]);
  assert.ok($('#widths-table tbody tr:last-child').classList.contains('total-row'), 'the total is not marked as one');
});

test('a sampled city says how many streets were sampled and how sure the result is', async () => {
  const { $, $$, win, flush } = await open(sampledCity);
  win.selectUnits('metric'); await flush();
  assert.match($('#widths-lead').textContent, /^A sample of 100 streets was measured curb to curb on aerial imagery, along with 30 more that the same imagery showed\. The city's other streets take their width from those measurements/);
  assert.deepEqual(tiles($$), [['Average road width', '9.0 m'], ['Streets measured', '130'], ['Total road area could be off by', 'About 6%']]);
  const sure = $('#widths-sure').textContent;
  assert.match(sure, /Give or take about 6% on the total road area/);
  // What the figure was checked against is said, not left as "the truth".
  assert.match(sure, /Checked against careful readings of the same imagery in 30 cities/);
  assert.doesNotMatch(sure, /truth/);
  assert.match(sure, /A city measured street by street has the same figure: it comes from how widths are read, not from how many streets were read/);
  assert.match(sure, /Measuring a sample instead of every street is a smaller, separate source of error: about 1% on its own/);
});

test('a city measured street by street says so, with no sampling error', async () => {
  const { $, $$ } = await open(fullCity);
  assert.match($('#widths-lead').textContent, /streets were measured one by one, curb to curb, on aerial imagery: 91% of its road length has a measurement of its own/);
  assert.deepEqual(tiles($$)[1], ['Streets measured', '1,700']);
  assert.match($('#widths-sure').textContent, /Give or take about 6% on the total road area/);
  assert.doesNotMatch($('#widths-sure').textContent, /sample/);
  // One strip for the total and one for the class with readings; no incidental strips.
  assert.deepEqual($$('#widths-dist .dist-row:not(.dist-head)').map(r => r.dataset.class), ['', 'residential']);
  assert.equal($$('#widths-dist .dist-row.incidental').length, 0);
});

test('the strips show each road type\'s measured widths, the sample apart from the streets seen in passing', async () => {
  const { $, $$, win, flush } = await open(sampledCity);
  win.selectUnits('metric'); await flush();
  const rows = $$('#widths-dist .dist-row:not(.dist-head)');
  assert.equal($('#widths-dist .dist-head .dist-value').textContent, 'Midpoint', 'the figure on the right is not named');
  // The total, then residential; tertiary's four sampled streets are too few.
  assert.deepEqual(rows.map(r => [r.dataset.class, r.classList.contains('incidental')]), [['', false], ['', true], ['residential', false], ['residential', true]]);
  assert.deepEqual(rows.map(r => r.querySelector('.dist-label').textContent), [
    'All measured streets100 sampled streets', '+ 30 streets in the same imagery', 'Residential80 sampled streets', '+ 24 streets in the same imagery',
  ]);
  // The figure on the right is the midpoint.
  assert.deepEqual(rows.map(r => r.querySelector('.dist-value').textContent), ['9.0 m', '9.5 m', '9.0 m', '9.5 m']);
  // The axis runs 4 to 14 m: residential's box spans 7 to 10 m, 30% to 60%.
  assert.deepEqual($$('#widths-dist .dist-ticks span').map(sp => sp.textContent), ['4 m', '6 m', '8 m', '10 m', '12 m', '14 m']);
  const res = rows[2];
  const pct = (el, prop) => parseFloat(el.style[prop]);
  assert.deepEqual([pct(res.querySelector('.dist-box'), 'left'), pct(res.querySelector('.dist-box'), 'width')], [30, 30]);
  assert.deepEqual([pct(res.querySelector('.dist-line'), 'left'), pct(res.querySelector('.dist-line'), 'width')], [20, 50]);
  assert.equal(pct(res.querySelector('.dist-median'), 'left'), 50);
  // The width used (9.5 m) and the width tags give (5.5 m) are marked on it.
  assert.equal(pct(res.querySelector('.dist-used'), 'left'), 55);
  assert.equal(pct(res.querySelector('.dist-tags'), 'left'), 15);
  // An incidental strip carries no markers: they belong to the type, not to it.
  assert.equal(rows[3].querySelector('.dist-used'), null);
  // Read aloud, a strip says what it shows.
  assert.match(res.querySelector('.dist-track').getAttribute('aria-label'),
    /^Residential: 80 sampled streets measured\. Half of their length is between 7\.0 m and 10\.0 m wide, and the midpoint is 9\.0 m\. Average width used for this type of road: 9\.5 m\. Map tags alone would give 5\.5 m\.$/);
  assert.equal($$('#widths-dist-key li').length, 4, 'the key explains the box, the line and the two markers');
  // In feet the axis is in round feet.
  win.selectUnits('imperial'); await flush();
  assert.deepEqual($$('#widths-dist .dist-ticks span').map(sp => sp.textContent), ['15 ft', '20 ft', '25 ft', '30 ft', '35 ft', '40 ft', '45 ft']);
  assert.equal($$('#widths-dist .dist-row:not(.dist-head)')[2].querySelector('.dist-value').textContent, '29.5 ft');
});

test('an unmeasured city says its widths are other cities\' averages, and how far off those run', async () => {
  const { $, $$ } = await open(otherCities);
  const lead = $('#widths-lead').textContent;
  assert.match(lead, /No street widths have been measured for this city yet/);
  assert.match(lead, /drawn at the average width of the same type of road in the cities measured so far, and the types with no such average \(20% of road length\) are drawn as wide as their map tags suggest/);
  assert.deepEqual(sources($$), [['Average of the same type of road in other cities', '80%'], ['Guessed from map tags (road type, lanes, parking)', '20%']]);
  assert.deepEqual(tiles($$).slice(1), [['Streets measured', 'None'], ['Total road area could be off by', 'About 11%']]);
  assert.match($('#widths-change').textContent, /those averages add roughly 62 acres of road area/);
  assert.equal($('#widths-readings'), null);
  assert.match($('#widths-sure').textContent, /typically off by about 11%, and more often too high than too low \(7% high on average\)\. So the true figure here is more likely a little lower than shown\./);
  assert.equal($('#widths-dist'), null);
  const rows = $$('#widths-table tbody tr').map(tr => [...tr.querySelectorAll('td')].map(td => td.textContent));
  assert.deepEqual(rows.map(r => r.slice(4)), [['0%', '100%', '0%'], ['0%', '0%', '100%'], ['0%', '80%', '20%']]);
});

test('a city whose widths all come from tags says so, with no change or readings', async () => {
  const { $, $$ } = await open(unmeasured);
  assert.match($('#widths-lead').textContent, /No street widths have been measured for this city/);
  assert.equal($('#widths-readings'), null);
  assert.equal($('#widths-change'), null);
  // No figure exists for a city on tags alone: it says so and claims none.
  assert.match($('#widths-sure').textContent, /has not yet been estimated/);
  assert.deepEqual(tiles($$)[2], ['Total road area could be off by', 'Not estimated']);
  assert.deepEqual(sources($$), [['Guessed from map tags (road type, lanes, parking)', '100%']]);
  assert.ok($('#widths-table'));
});

test('widths follow the units toggle', async () => {
  const { $, $$, win, flush } = await open(measured);
  const cell = () => $('#widths-table tbody tr').querySelectorAll('td')[2].textContent;
  win.selectUnits('metric'); await flush();
  assert.equal(cell(), '9.5 m');
  assert.equal(tiles($$)[0][1], '9.0 m');
  win.selectUnits('imperial'); await flush();
  assert.equal(cell(), '31.2 ft');
  assert.equal(tiles($$)[0][1], '29.5 ft');
});

test('a share too small to round up is not shown as none', async () => {
  // 300 m of 100 km is on tags: 0.3%.
  const nearly = { ...otherCities, total: part(100000, 9, 6, { prior: 99700, tags: 300 }),
    classes: [{ class: 'residential', ...part(99700, 9.19, 5.5, { prior: 99700 }) }, { class: 'service', ...part(300, 3.5, 3.5, { tags: 300 }) }] };
  const { $, $$ } = await open(nearly);
  assert.match($('#widths-lead').textContent, /\(<1% of road length\)/);
  assert.equal(sources($$)[1][1], '<1%');
  assert.equal($$('#widths-table tbody tr').at(-1).querySelectorAll('td')[6].textContent, '<1%');
});

test('a class whose only readings are beside another direction\'s sample still gets its strip from the rest', async () => {
  // 40 read, 15 of them beside a sample and none sampled in this entry: its
  // strip is of the other 25, which are not called sampled.
  const mixed = { ...fullCity, classes: [
    { ...fullCity.classes[0], read_count: 40, sample_count: 0, incidental_count: 15, incidental_quantiles_m: [7, 8, 9, 10, 11] },
    fullCity.classes[1],
  ] };
  const { $$ } = await open(mixed);
  const rows = $$('#widths-dist .dist-row:not(.dist-head)').filter(r => r.dataset.class === 'residential');
  assert.deepEqual(rows.map(r => r.querySelector('.dist-label').textContent), ['Residential25 streets', '+ 15 streets in the same imagery']);
});

test('a city whose data did not load names the city in view over an empty tab', async () => {
  const beta = { ...bare, name: 'Beta, CA' };
  const data = { 'beta-ca/data/meta.json': beta, ...fullData, 'meta.json': { ...bare, widths: measured } };
  const { win, $, flush } = await openCity({ data, url: 'https://example.test/index.html?city=alpha-ca&tab=data' });
  win.selectCity('beta-ca');
  await flush();
  win.renderDataTab(null);
  assert.equal($('#data-city-widths').innerHTML, '');
  assert.equal($('#data-city-name').textContent, win.currentCityName());
});

test('map tags are explained where they are first leaned on, and a short class has a length', async () => {
  const { $, $$, win, flush } = await open(fullCity);
  win.selectUnits('metric'); await flush();
  assert.match($('#widths-tags-note').textContent, /Map tags are what volunteer mappers recorded about a road on OpenStreetMap/);
  // 5 km of service road reads "5.0 km"; a class of 300 m would read "0.3 km", not "0 km".
  const lengths = $$('#widths-table tbody tr').map(tr => tr.querySelectorAll('td')[1].textContent);
  assert.deepEqual(lengths, ['95 km', '5.0 km', '100 km']);
  assert.equal($$('#widths-table thead th')[4].textContent, 'Measured here, directly or filled in');
});

test('a city with no stored width summary says none is published', async () => {
  const { $ } = await open(null);
  assert.match($('#data-city-widths').textContent, /have not been published for this city yet/);
  assert.equal($('#widths-table'), null);
});

test('a city switch replaces the last city\'s widths and its name', async () => {
  const beta = { ...bare, name: 'Beta, CA' };
  // Key order matters: the fetch stub takes the first key the path ends with.
  const data = { 'beta-ca/data/meta.json': beta, ...fullData, 'meta.json': { ...bare, widths: measured } };
  const { win, $, flush } = await openCity({ data, url: 'https://example.test/index.html?city=alpha-ca&tab=data' });
  assert.ok($('#widths-table'));
  win.selectCity('beta-ca');
  await flush();
  assert.equal($('#widths-table'), null);
  assert.equal($('#data-city-name').textContent, 'Beta, CA');
});

test('a city that maintains no road says the widths are every owner\'s', async () => {
  const { $ } = await open({ ...unmeasured, scope: 'all' });
  assert.match($('#data-city-widths').textContent, /every owner's roads/);
});

test('under every owner\'s scope the widths say they are the city-maintained roads', async () => {
  const { $, win, flush } = await open(measured);
  win.selectUnits('metric');
  await flush();
  assert.equal($('#widths-scope-note'), null, 'the city scope needs no note');
  assert.match($('#data-city-widths').textContent, /All 100 km of city-maintained road, split by/);
  win.selectScope('all', { push: false });
  await flush();
  const roads = (bare.stats || []).find(s => s.resource_type === 'roads');
  assert.match($('#widths-scope-note').textContent, /^These widths are for the 100 km of road the city maintains/);
  if (roads && roads.length_m > 0) assert.match($('#widths-scope-note').textContent, /every owner's/);
});

test('the widths are a section of the Data tab, which a link can open, and not under Config', async () => {
  const { $ } = await open(measured);
  assert.ok($('#data-tab').classList.contains('active'), '?tab=data opens the Data tab');
  assert.ok($('#data-view-roads').contains($('#widths-table')));
  assert.equal($('#data-view-roads').hidden, false, '?view=roads opens the Roads section');
  assert.equal($('#data-view-overview').hidden, true);
  assert.equal($('#config-city-widths'), null);
  assert.equal($('#data-view-settings').querySelector('#widths-table'), null);
});

test('tags far wider than the measured streets are explained as right-of-way', async () => {
  const wide = { ...measured, total: { ...measured.total, mean_tag_width_m: 13.5 } };
  const { $ } = await open(wide);
  assert.match($('#widths-tags-wide').textContent, /right-of-way between property lines/);
  const plain = await open(measured);
  assert.equal(plain.$('#widths-tags-wide'), null);
});

test('a change under half a unit of area reads "less than one", not "roughly 0"', async () => {
  const { $, win, flush } = await open({ ...measured, area_change: 1000 });
  win.selectUnits('imperial');
  await flush();
  assert.match($('#widths-change').textContent, /add less than one acre of road area/);
});
