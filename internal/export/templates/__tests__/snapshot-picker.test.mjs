// The snapshot picker on `pvmt serve`'s dashboard. Its default
// option is what the server pinned: the city's newest snapshot, or for a city
// with no snapshot its latest compute. "Latest compute (not snapshotted)"
// requests ?snapshot=latest, and meta.json's latest_compute shows the badge.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { choose, load, params } from './harness.mjs';
import { fullData, readFixture } from './fixtures.mjs';

const snapshots = [
  { id: 5, name: 'v0.6.0', created_at: '2026-11-10T12:00:00Z', compute_epoch: 2, config_hash: 'abcdef0123456789', hex_edge_m: 100, parts: [] },
  { id: 3, name: 'v0.5.0', created_at: '2026-10-01T08:30:00Z', compute_epoch: 1, config_hash: '0123456789abcdef', hex_edge_m: 150, parts: [] },
];

const options = (sel) => Array.from(sel.options).map((o) => [o.value, o.textContent]);

test('a city with snapshots defaults to the newest, and offers the latest compute', async () => {
  const { $, flush } = load({ site: 'live', data: { ...fullData, snapshots } });
  await flush();
  const sel = $('#snapshot-picker');
  // The default, the latest compute, then each snapshot by name, newest first.
  const opts = options(sel);
  assert.deepEqual(opts.map((o) => o[0]), ['', 'latest', 'v0.6.0', 'v0.5.0']);
  // The default names the snapshot it stands for and its date; a snapshot's
  // own option gives its name with the date and time it was made.
  assert.ok(opts[0][1].includes('v0.6.0') && opts[0][1].includes('2026-11-10'), opts[0][1]);
  assert.ok(opts[1][1].trim().length > 0 && !/v0\.\d/.test(opts[1][1]), opts[1][1]);
  for (const [at, when] of [[2, '2026-11-10 12:00'], [3, '2026-10-01 08:30']]) {
    assert.ok(opts[at][1].includes(opts[at][0]) && opts[at][1].includes(when), opts[at][1]);
  }
  assert.equal(sel.value, '');
});

test('a server pinned to an older snapshot defaults to it', async () => {
  const pinned = [snapshots[0], { ...snapshots[1], served: true }];
  const { $, flush } = load({ site: 'live', data: { ...fullData, snapshots: pinned } });
  await flush();
  const [value, text] = options($('#snapshot-picker'))[0];
  assert.equal(value, '');
  assert.ok(text.includes('v0.5.0') && text.includes('2026-10-01'), text);
  // A pinned snapshot is not presented as the newest: the default option
  // reads differently from an unpinned server's, beyond the name and date.
  const unpinned = load({ site: 'live', data: { ...fullData, snapshots } });
  await unpinned.flush();
  const frame = (/** @type {string} */ t) => t.replace(/v0\.\d\.\d/, '').replace(/\d{4}-\d\d-\d\d/, '');
  assert.notEqual(frame(text), frame(options(unpinned.$('#snapshot-picker'))[0][1]));
});

test('a city with no snapshot defaults to its latest compute', async () => {
  const { $, flush } = load({ site: 'live', data: { ...fullData, snapshots: [] } });
  await flush();
  // Its one option is the default, and reads as the latest-compute option of
  // a city that has snapshots does.
  const opts = options($('#snapshot-picker'));
  assert.equal(opts.length, 1);
  assert.equal(opts[0][0], '');
  const withSnapshots = load({ site: 'live', data: { ...fullData, snapshots } });
  await withSnapshots.flush();
  const latest = options(withSnapshots.$('#snapshot-picker')).find((o) => o[0] === 'latest');
  assert.equal(opts[0][1], latest[1]);
});

test('meta.json latest_compute shows the badge; a snapshot hides it', async () => {
  const latest = { ...readFixture('meta.json'), latest_compute: true };
  const shown = load({ site: 'live', data: { ...fullData, 'meta.json': latest, snapshots: [] } });
  await shown.flush();
  shown.fireMap('load'); // the page loads the city's data once the map is ready
  await shown.flush();
  assert.equal(shown.$('#latest-compute-badge').hidden, false);

  const snap = { ...readFixture('meta.json'), snapshot: 'v0.6.0' };
  const hidden = load({ site: 'live', data: { ...fullData, 'meta.json': snap, snapshots } });
  await hidden.flush();
  hidden.fireMap('load');
  await hidden.flush();
  assert.equal(hidden.$('#latest-compute-badge').hidden, true);
});

test('the static export has neither picker nor badge', () => {
  const { $ } = load({ data: fullData });
  assert.equal($('#snapshot-picker'), null);
  assert.equal($('#latest-compute-badge'), null);
});

// The headline and the board are written for one snapshot, so another one is
// another page load.
test('choosing a snapshot opens the page at it, on the same tab', async () => {
  const h = load({ site: 'live', data: { ...fullData, snapshots }, url: '/cities/alpha-ca/?tab=map&tag=state:CA' });
  await h.flush();
  for (const [value, want] of [['v0.5.0', 'v0.5.0'], ['latest', 'latest']]) {
    choose(h.win, h.$('#snapshot-picker'), value);
    const to = h.win.__went;
    assert.equal(to.pathname, '/cities/alpha-ca/');
    assert.deepEqual([to.searchParams.get('snapshot'), to.searchParams.get('tab'), to.searchParams.get('tag')], [want, 'map', 'state:CA']);
  }
  // Back restores the page as it was left, still at the served snapshot.
  h.win.dispatchEvent(new h.win.Event('pageshow'));
  assert.equal(h.$('#snapshot-picker').value, '');
  const at = load({ site: 'live', data: { ...fullData, snapshots }, url: '/cities/alpha-ca/?snapshot=v0.5.0' });
  await at.flush();
  choose(at.win, at.$('#snapshot-picker'), '');
  assert.equal(at.win.__went.search, '', 'the served snapshot needs no name');
});

test('a page at a snapshot asks for its data at it, and its tabs stay there', async () => {
  const { win, $, flush, fetchURLs } = load({ site: 'live', data: { ...fullData, snapshots },
    url: '/cities/alpha-ca/?snapshot=v0.5.0' });
  await flush(12);
  assert.equal($('#snapshot-picker').value, 'v0.5.0');
  assert.equal(params(win).get('snapshot'), 'v0.5.0');
  const data = fetchURLs().filter((u) => u.includes('/data/'));
  assert.ok(data.length > 0 && data.every((u) => u.endsWith('?snapshot=v0.5.0')), data.join(', '));
  win.selectTab('map-tab');
  assert.equal(params(win).get('snapshot'), 'v0.5.0');
  // A snapshot is one city's: the way to another drops it.
  choose(win, $('#city-select'), 'beta-ca');
  assert.equal(win.__went.search, '?tab=map');
});
