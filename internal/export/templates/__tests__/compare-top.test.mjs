// Compare's tile sections show the top N cities (10 by default; 3, 10, 25
// or All from #compare-top, routed as ?top=), so on a large site the
// leaderboards and charts are not buried under hundreds of tiles. A site
// the default shows in full has no selector.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load } from './harness.mjs';
import { metaJSON, scenariosJSON, forecastJSON, seedJSON, readFixture } from './fixtures.mjs';

// cities builds n cities with distinct Solvency Scores, best first.
function cities(n) {
  return Array.from({ length: n }, (_, i) => {
    const forecast = readFixture('forecast.json').map((f) =>
      (f.resource_type === 'roads' ? { ...f, break_even_budget: 1e7, current_budget: 1e7 * (2 - i / n) } : f));
    const slug = 'city-' + String(i).padStart(3, '0');
    return { slug, name: slug.toUpperCase(), meta: metaJSON, scenarios: scenariosJSON, seed: seedJSON, forecast };
  });
}

async function render(n, url = 'https://example.test/index.html?tab=compare') {
  // The page's own Compare load (the fixture's few cities) is held, so the
  // tiles are the n given here.
  const h = load({ url, hold: ['compare.json'], data: { 'meta.json': metaJSON, 'scenarios.json': scenariosJSON, 'forecast.json': forecastJSON, 'forecast_seed.json': seedJSON } });
  await h.flush();
  h.win.renderCompare(cities(n));
  return h;
}

const tiles = (h, id) => h.$$(`#${id} .score-card`).map((c) => c.dataset.slug);
const top = (h) => new URL(h.win.location.href).searchParams.get('top');

function choose(h, value) {
  const sel = h.$('#compare-top');
  sel.value = value;
  sel.dispatchEvent(new h.win.Event('change'));
}

test('a large site shows the top 10 tiles in each section, in rank order', async () => {
  const h = await render(30);
  assert.equal(h.$('#compare-toolbar').hidden, false);
  assert.equal(h.$('#compare-top').value, '10');
  assert.match(h.$('#compare-top-of').textContent, /\b30\b/);
  assert.deepEqual(tiles(h, 'solvency-cards'), cities(10).map((c) => c.slug));
  assert.equal(tiles(h, 'infra-cards').length, 10);
  // The podium keeps its medals.
  assert.equal(h.$('#solvency-cards .score-card').querySelector('.rank-medal').textContent, '\u{1F947}');
  // The leaderboards follow the same N, and say how many they leave out.
  const board = h.$$('#leaderboard-list .lb-category')[0];
  assert.equal(board.querySelectorAll('.lb-row').length, 10);
  assert.match(board.querySelector('.lb-more').textContent, /\b20\b/);
});

test('the selector changes N and writes it to the URL, leaving the default out', async () => {
  const h = await render(30);
  choose(h, '3');
  assert.equal(tiles(h, 'solvency-cards').length, 3);
  assert.equal(tiles(h, 'infra-cards').length, 3);
  assert.equal(top(h), '3');
  assert.equal(h.$$('#leaderboard-list .lb-category')[0].querySelectorAll('.lb-row').length, 3);

  choose(h, 'all');
  assert.equal(tiles(h, 'solvency-cards').length, 30);
  assert.equal(h.$$('#leaderboard-list .lb-category')[0].querySelectorAll('.lb-row').length, 30);
  assert.equal(h.$('#leaderboard-list .lb-more'), null);
  assert.equal(top(h), 'all');

  choose(h, '10');
  assert.equal(tiles(h, 'solvency-cards').length, 10);
  assert.equal(top(h), null, 'the default N was written to the URL');
});

test('?top= is read back, and Back restores the previous N', async () => {
  const h = await render(30, 'https://example.test/index.html?tab=compare&top=25');
  assert.equal(h.$('#compare-top').value, '25');
  assert.equal(tiles(h, 'solvency-cards').length, 25);
  assert.equal(top(h), '25', 'the boot dropped ?top= from the URL');

  choose(h, '3');
  h.win.history.back();
  await h.flush();
  assert.equal(tiles(h, 'solvency-cards').length, 25, 'Back did not restore N');
  assert.equal(h.$('#compare-top').value, '25');
});

test('a count at or past the site\'s size reads as All', async () => {
  const h = await render(20, 'https://example.test/index.html?tab=compare&top=25');
  assert.equal(h.$('#compare-top').value, 'all');
  assert.deepEqual(Array.from(h.$('#compare-top').options, (o) => o.value), ['3', '10', 'all']);
  assert.equal(tiles(h, 'solvency-cards').length, 20);
});

test('a small site shows every tile and no selector', async () => {
  const h = await render(6, 'https://example.test/index.html?tab=compare&top=3');
  assert.equal(h.$('#compare-toolbar').hidden, true);
  assert.equal(tiles(h, 'solvency-cards').length, 6);
  assert.equal(tiles(h, 'infra-cards').length, 6);
  assert.equal(top(h), null, 'a ?top= the page ignores stayed in the URL');
});

// The charts plot the same top N, up to 25 cities: the infrastructure
// charts by the Infrastructure Index, the money charts by the Solvency
// Score, each in its ranking's order, and each says which cities it shows.
test('the charts plot the top N of their ranking and follow the selector', async () => {
  const h = await render(30);
  const chart = (id) => h.chartsOn('#' + id).at(-1);
  const solvNames = cities(10).map((c) => c.name);
  const scopes = () => h.$$('#compare-charts [data-rank]').map((el) => el.textContent);
  assert.deepEqual(chart('compare-need-chart').data.labels, solvNames, 'the need chart is not the Solvency top 10');
  assert.deepEqual(chart('compare-cost-chart').data.datasets.map((d) => d.label), solvNames);
  assert.equal(chart('compare-area-chart').data.labels.length, 10);
  assert.equal(chart('compare-mix-chart').data.labels.length, 10);
  assert.equal(scopes().length, 4);
  for (const t of scopes()) assert.match(t, /\b10\b/);

  choose(h, '3');
  assert.deepEqual(chart('compare-need-chart').data.labels, solvNames.slice(0, 3));
  assert.equal(chart('compare-area-chart').data.labels.length, 3);
  choose(h, 'all');
  assert.equal(chart('compare-need-chart').data.labels.length, 25, 'the charts did not stop at 25 cities');
  assert.equal(chart('compare-area-chart').data.labels.length, 25);
  for (const t of scopes()) assert.match(t, /^Top 25 by /);
});

test('the cost trajectory picks out the city in view, says so, and names a line under the pointer', async () => {
  const h = await render(30);
  const cost = () => h.chartsOn('#compare-cost-chart').at(-1);
  // Ten lines cannot be told apart by color: one is picked out, and no legend.
  assert.equal(cost().options.plugins.legend.display, false);
  assert.equal(cost().options.interaction.mode, 'nearest', 'the tooltip lists lines it cannot tell apart');
  const [series, muted] = [h.win.PvmtCommon.cssVar('--series'), h.win.PvmtCommon.cssVar('--series-muted')];
  assert.ok(series && muted && series !== muted, 'the theme has no series colors');
  const look = () => cost().data.datasets.map((d) => [d.borderColor(), d.borderWidth(), d.order]);
  const said = () => h.$('#compare-cost-marked').textContent;

  // The view moves to the fourth city: its line is heavy, colored and drawn
  // over the rest, the chart is redrawn, and the text names it.
  const city = cities(10)[3];
  let redrawn = 0;
  cost().update = () => { redrawn++; };
  h.get(`DATA_PREFIX = 'cities/${city.slug}/'`);
  h.win.markCurrentCity();
  assert.ok(redrawn > 0, 'the chart is not redrawn when the city in view changes');
  assert.deepEqual(look(), cities(10).map((c) => (c.slug === city.slug ? [series, 3, 0] : [muted, 1.5, 1])));
  assert.match(said(), /^The heavy line is .+\. Point at a line for its city\.$/);

  // A city outside the lines: none is picked out, and the text says why.
  h.get("DATA_PREFIX = 'cities/city-029/'");
  h.win.markCurrentCity();
  assert.ok(look().every((l) => l[0] === muted && l[2] === 1));
  assert.match(said(), / is not one of these lines\./);
});

test('the city in view stays findable when the top N cuts it', async () => {
  const h = await render(30);
  h.get("DATA_PREFIX = 'cities/city-020/'");
  h.win.renderCompareTiles();
  // Its card follows the cut, under its rank, and is marked.
  assert.deepEqual(tiles(h, 'solvency-cards'), cities(10).map((c) => c.slug).concat('city-020'));
  assert.match(h.$('#solvency-cards .pinned-city-note').textContent, /: rank 21 of 30$/);
  assert.ok(h.$('#solvency-cards .score-card[data-slug="city-020"]').classList.contains('current-city'));
  const board = h.$$('#leaderboard-list .lb-category')[0];
  const rows = [...board.querySelectorAll('.lb-row')].map((r) => r.dataset.slug);
  assert.equal(rows.length, 11);
  assert.equal(rows.at(-1), 'city-020');
  assert.ok(board.querySelector('.lb-row[data-slug="city-020"]').classList.contains('current-city'));
  // A city with no cited budget is listed after the ranked ones and gets
  // no rank.
  const noBudget = cities(30).map((c) => (c.slug !== 'city-020' ? c : {
    ...c, forecast: c.forecast.map((f) => (f.resource_type === 'roads' ? { ...f, current_budget: 0 } : f)),
  }));
  h.win.renderCompare(noBudget);
  h.get("DATA_PREFIX = 'cities/city-020/'");
  h.win.renderCompareTiles();
  assert.match(h.$('#solvency-cards .pinned-city-note').textContent, /: not ranked$/);
  h.win.renderCompare(cities(30));
  // A city inside the cut is not repeated.
  h.get("DATA_PREFIX = 'cities/city-002/'");
  h.win.renderCompareTiles();
  assert.equal(h.$('#solvency-cards .pinned-city-note'), null);
  assert.equal(tiles(h, 'solvency-cards').length, 10);
});
