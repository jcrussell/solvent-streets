// The Data tab's People section: who lives in the city in view and how much
// pavement there is for each of them. It is on show only for a city whose
// meta.json carries the census figures.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load } from './harness.mjs';
import { fullData, metaJSON } from './fixtures.mjs';

const summary = (label, total) => ({ label, unit: 'count', format: 'int', group: 'people', total, min: 0, median: 1, max: 2 });
// census gives the fixture city 10,000 residents in 4,000 homes, and its
// roads a length in both scopes.
const census = {
  ...metaJSON,
  metrics: { ...metaJSON.metrics, population: summary('Population', 10000), housing_units: summary('Housing units', 4000) },
  stats: metaJSON.stats.map(s => s.resource_type === 'roads' ? { ...s, length_m: 150000 } : s),
  city_stats: metaJSON.city_stats.map(s => s.resource_type === 'roads' ? { ...s, length_m: 90000 } : s),
};

async function open(meta, query = '?city=alpha-ca&tab=data&view=people') {
  const page = load({ data: { ...fullData, 'meta.json': meta }, url: 'https://example.test/index.html' + query });
  await page.flush();
  await page.win.loadCityData();
  await page.flush();
  page.win.selectUnits('metric');
  await page.flush();
  return page;
}
const params = (win) => new URLSearchParams(win.location.search);
const table = ($$) => Object.fromEntries($$('#people-table tbody tr').map(tr => [tr.children[0].firstChild.textContent, tr.children[1].textContent]));

test('a city with census figures has a People section, which a link can open', async () => {
  const { $, win } = await open(census);
  assert.equal($('#data-view-people-btn').hidden, false);
  assert.equal($('#data-view-people-btn').getAttribute('aria-selected'), 'true');
  assert.equal($('#data-view-people').hidden, false);
  assert.equal(params(win).get('view'), 'people');
  const tiles = Array.from($('#people-tiles').querySelectorAll('.headline-card')).map(c => [c.querySelector('.label').textContent, c.querySelector('.value').textContent]);
  // The header already gives the residents and homes: the tiles here are
  // what they come to per home, per unit of land and per stretch of road.
  assert.deepEqual(tiles.map(t => t[0]), ['Residents per sq km', 'Residents for each home', 'Residents for each km of road']);
  assert.deepEqual(tiles.slice(1), [['Residents for each home', '2.5'], ['Residents for each km of road', '111']]);
  assert.match($('#data-view-people').textContent, /^Who lives here10,000 residents in 4,000 homes, from the 2020 Census\./);
});

test('pavement for each resident is the city\'s own by default and follows the scope and units toggles', async () => {
  const { $, $$, win, flush } = await open(census);
  // City-maintained: 1,130,000 m² paved, 900,000 m² and 90 km of road,
  // 150,000 m² and 4,321 spaces of parking, 80,000 m² of sidewalk.
  assert.deepEqual(table($$), {
    'Paved area for each resident': '113 sq m',
    'Road area for each resident': '90 sq m',
    'Road length for each resident': '9.0 m',
    'Parking area for each resident': '15 sq m',
    'Mapped parking spaces for each resident': '0.43',
    'Mapped parking spaces for each home': '1.08',
    'Sidewalk area for each resident': '8 sq m',
  });
  assert.match($('#people-scope-note').textContent, /the city itself maintains/);
  // Both parking rows say what the count leaves out.
  const notes = $$('#people-table tbody tr').filter(tr => /parking spaces/.test(tr.textContent)).map(tr => tr.querySelector('small').textContent);
  assert.equal(notes.length, 2);
  for (const n of notes) assert.match(n, /no home garages or driveways/);
  win.selectScope('all', { push: false });
  await flush();
  assert.equal(table($$)['Road area for each resident'], '150 sq m');
  assert.match($('#people-scope-note').textContent, /whoever maintains it/);
  win.selectUnits('imperial');
  await flush();
  assert.equal(table($$)['Road length for each resident'], '49.2 ft');
  assert.match($('#people-tiles').textContent, /Residents for each mile of road107/);
});

test('a city with no census figures has no People section, and a link to it opens Pavement', async () => {
  const { $, $$, win } = await open(metaJSON);
  assert.equal($('#data-view-people-btn').hidden, true);
  assert.equal($('#data-view-people').hidden, true);
  assert.equal($('#data-view-people').innerHTML, '');
  assert.equal($('#data-view-pavement').hidden, false);
  assert.deepEqual($$('.subtab-btn').filter(b => b.getAttribute('aria-selected') === 'true').map(b => b.dataset.view), ['pavement']);
  assert.equal(params(win).get('view'), null, 'the address bar still names a section that is not on show');
  assert.equal(params(win).get('tab'), 'data');
});

test('switching to a city without census figures leaves People for Pavement', async () => {
  const beta = { ...metaJSON, name: 'Beta, CA' };
  // Key order matters: the fetch stub takes the first key the path ends with.
  const data = { 'beta-ca/data/meta.json': beta, ...fullData, 'meta.json': census };
  const { win, $, flush } = load({ data, url: 'https://example.test/index.html?city=alpha-ca&tab=data&view=people' });
  await flush();
  await win.loadCityData();
  await flush();
  assert.equal($('#data-view-people').hidden, false);
  win.selectCity('beta-ca');
  await flush();
  assert.equal($('#data-view-people-btn').hidden, true);
  assert.equal($('#data-view-pavement').hidden, false);
  assert.equal(params(win).get('view'), null);
});

test('the arrow keys skip a section that is not on show', async () => {
  const { $, win, flush } = await open(metaJSON, '?city=alpha-ca&tab=data&view=roads');
  const last = Array.from(win.document.querySelectorAll('.subtab-btn')).filter(b => !b.hidden).pop();
  last.dispatchEvent(new win.KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true, cancelable: true }));
  await flush();
  assert.equal($('#data-view-pavement').hidden, false, 'right from the last section on show wraps to the first');
  assert.equal($('#data-view-people').hidden, true);
});
