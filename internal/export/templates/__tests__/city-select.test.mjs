// The city <select>: each page is served with the one city it opens on (the
// city_select partial), and fills in the rest from site-data.js as it starts
// (selectors.js rebuildCitySelect), without changing the city.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load, served } from './harness.mjs';

const PAGES = { index: ['index.html', 'alpha-ca'], play: ['play.html', 'alpha-ca'], 'play-live': ['play-live.html', 'gamma-or'] };
const options = (sel) => Array.from(sel.querySelectorAll('option'));
const marked = (sel) => options(sel).filter((o) => o.hasAttribute('selected'));

test('a page is served with the city it opens on, and nothing else, in its menu', () => {
  for (const [file, slug] of Object.values(PAGES)) {
    const sel = served(file).getElementById('city-select');
    assert.deepEqual(options(sel).map((o) => o.value), [slug], file);
    assert.equal(marked(sel).length, 1, file);
  }
});

test('the started page lists every city, by group, on the same one', () => {
  for (const [page, [, slug]] of Object.entries(PAGES)) {
    const sel = load({ page }).$('#city-select');
    assert.deepEqual(Array.from(sel.children).map((c) => (c.tagName === 'OPTGROUP' ? c.label : c.value)), ['Metro', 'Top 50', 'gamma-or'], page);
    assert.deepEqual(Array.from(sel.children).map((c) => c.querySelectorAll('option').length), [2, 1, 0], page);
    assert.equal(sel.value, slug, page);
    assert.deepEqual(marked(sel).map((o) => o.value), [slug], page);
  }
});

test('a city listed under two groups is selected once, at its first listing', () => {
  // Beta is in both Metro and Top 50.
  const sel = load({ url: 'https://example.test/index.html?city=beta-ca' }).$('#city-select');
  const beta = options(sel).filter((o) => o.value === 'beta-ca');
  assert.equal(beta.length, 2, 'fixture: Beta should be listed twice');
  assert.deepEqual(marked(sel), [beta[0]]);
});
