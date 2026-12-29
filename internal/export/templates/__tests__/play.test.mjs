// Play page (game.js) city menu: the same ?tag= filters as the dashboard narrow
// it, the page's own city stays in it whatever they are, and picking another
// goes to that city's board. The shared menu logic is covered in
// selectors.test.mjs.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { choose, cityOptions, load } from './harness.mjs';

test('play: ?tag= narrows the city menu', async () => {
  const { $, fetches, flush } = load({ url: '/cities/beta-ca/play/?tag=state:CA' });
  await flush();
  assert.deepEqual(cityOptions($('#city-select')), ['alpha-ca', 'beta-ca'], 'Gamma, OR must be filtered out');
  assert.equal($('#city-select').value, 'beta-ca');
  assert.match($('#hud-city').textContent, /Beta/);
  assert.ok(fetches().some((f) => f.endsWith('cities/beta-ca/data/meta.json')), fetches().join(', '));
});

test('play: a city outside the filters is played, and the filters stay', async () => {
  const { $, flush } = load({ url: '/cities/gamma-or/play/?tag=state:CA' });
  await flush();
  assert.equal($('#city-select').value, 'gamma-or');
  assert.deepEqual(cityOptions($('#city-select')), ['gamma-or', 'alpha-ca', 'beta-ca']);
  assert.equal($('#filter-chip').hidden, false);
});

test('play: picking a city goes to its board with the filters', async () => {
  for (const site of ['site', 'live']) {
    const { win, $, flush } = load({ site, url: '/cities/beta-ca/play/?tag=state:CA' });
    await flush();
    choose(win, $('#city-select'), 'alpha-ca');
    assert.equal(win.__went.pathname, '/cities/alpha-ca/play/');
    assert.deepEqual(win.__went.searchParams.getAll('tag'), ['state:CA']);
  }
});

test('play: Back to the page puts its city menu back on the board\'s city', async () => {
  const { win, $, flush } = load({ url: '/cities/beta-ca/play/' });
  await flush();
  choose(win, $('#city-select'), 'gamma-or');
  win.dispatchEvent(new win.Event('pageshow'));
  assert.equal($('#city-select').value, 'beta-ca');
});

test('play: a single city\'s board has no menu and reads the files at the root', async () => {
  const { $, fetches, flush } = load({ site: 'single', url: '/play/' });
  await flush();
  assert.equal($('#city-select'), null);
  assert.ok(fetches().some((f) => f.endsWith('data/meta.json') && !f.includes('cities/')), fetches().join(', '));
});
