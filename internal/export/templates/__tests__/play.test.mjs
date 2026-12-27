// Play page (game.js) selector boot: the same ?tag= filters as the index page
// narrow its city selector, a deep-linked ?city= wins over a conflicting
// filter, and a filter change that keeps the current city only rewrites the
// URL (a change that switches city navigates, which jsdom cannot follow, so it
// is not exercised here — the shared rebuild logic is covered in
// selectors.test.mjs and router.test.mjs).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load, cityOptions } from './harness.mjs';

test('play: ?tag= narrows the city selector and the deep-linked city is kept', async () => {
  const { get, $, flush } = load({
    page: 'play',
    data: {},
    url: 'https://example.test/play.html?city=beta-ca&tag=state:CA',
  });
  await flush();

  assert.deepEqual(cityOptions($('#city-select')), ['alpha-ca', 'beta-ca'], 'Gamma, OR must be filtered out');
  assert.equal($('#city-select').value, 'beta-ca');
  // game.js declares DATA_PREFIX with `let`, so read it in script scope.
  assert.equal(get('DATA_PREFIX'), 'cities/beta-ca/');
  // The heading names the city the board shows, not the one the static page
  // was built to open on.
  assert.equal($('#hud-city').textContent, $('#city-select').selectedOptions[0].textContent);
  assert.match($('#hud-city').textContent, /Beta/);
});

test('play: a deep-linked city outside the filters is played, and the filters stay', async () => {
  const { get, $, flush } = load({
    page: 'play',
    data: {},
    url: 'https://example.test/play.html?city=gamma-or&tag=state:CA',
  });
  await flush();

  assert.equal($('#city-select').value, 'gamma-or');
  assert.equal(get('DATA_PREFIX'), 'cities/gamma-or/');
  assert.deepEqual(cityOptions($('#city-select')), ['gamma-or', 'alpha-ca', 'beta-ca']);
  assert.equal($('#filter-chip').hidden, false);
});

test('play (live server): the served city stays in charge when filters keep it', async () => {
  const gone = [];
  const { $, get } = load({ page: 'play-live', data: {}, navigate: (u) => gone.push(String(u)),
    url: 'https://example.test/play?city=gamma-or&tag=state:OR' });
  assert.equal($('#city-select').value, 'gamma-or');
  assert.equal(get('DATA_PREFIX'), 'cities/gamma-or/', 'the injected prefix must not be clobbered');
  assert.deepEqual(gone, [], 'no re-render needed');
});

test('play (live server): a filter that excludes the served city re-renders for the shown one', async () => {
  const gone = [];
  load({ page: 'play-live', data: {}, navigate: (u) => gone.push(String(u)),
    url: 'https://example.test/play?tag=state:CA' });
  assert.equal(gone.length, 1, 'must navigate exactly once');
  const q = new URL(gone[0]).searchParams;
  assert.equal(q.get('city'), 'alpha-ca', 'the first visible CA city');
  assert.deepEqual(q.getAll('tag'), ['state:CA'], 'the filters ride along');
});

test('play (live server): an unknown ?city= with no filters keeps the served city', async () => {
  const gone = [];
  const { $, get } = load({ page: 'play-live', data: {}, navigate: (u) => gone.push(String(u)),
    url: 'https://example.test/play?city=zzz' });
  assert.equal($('#city-select').value, 'gamma-or');
  assert.equal(get('DATA_PREFIX'), 'cities/gamma-or/');
  assert.deepEqual(gone, []);
});

// Filters no city passes still leave the served one to play.
test('play (live server): filters no city passes keep the served city', async () => {
  const gone = [];
  const { $ } = load({ page: 'play-live', data: {}, navigate: (u) => gone.push(String(u)),
    url: 'https://example.test/play?tag=group:Top%2050&tag=state:OR' });
  assert.equal($('#city-select').value, 'gamma-or');
  assert.deepEqual(gone, []);
});

test('play: Back to the page puts its city menu back on the board\'s city', async () => {
  const { win, $, flush } = load({ page: 'play', data: {}, navigate: () => {},
    url: 'https://example.test/play.html?city=beta-ca' });
  await flush();
  $('#city-select').value = 'gamma-or';
  $('#city-select').dispatchEvent(new win.Event('change'));
  win.dispatchEvent(new win.Event('pageshow'));
  assert.equal($('#city-select').value, 'beta-ca');
});
