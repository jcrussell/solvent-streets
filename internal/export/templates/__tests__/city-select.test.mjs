// The city <select>: each page is served with the one city it opens on (the
// city_select partial), and fills in the rest from site-data.js as it starts
// (selectors.js rebuildCitySelect), without changing the city.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { choose, load, served } from './harness.mjs';

const PAGES = [['/cities/alpha-ca/', 'site', 'alpha-ca'], ['/cities/gamma-or/play/', 'site', 'gamma-or'],
  ['/cities/beta-ca/', 'live', 'beta-ca'], ['/explore/', 'site', '']];
const options = (sel) => Array.from(sel.querySelectorAll('option'));
const marked = (sel) => options(sel).filter((o) => o.hasAttribute('selected'));

test('a page is served with its own city, and nothing else, in its menu', () => {
  for (const [url, site, slug] of PAGES) {
    const sel = served(url, site).getElementById('city-select');
    assert.deepEqual(options(sel).map((o) => o.value), [slug], url);
    assert.equal(marked(sel).length, 1, url);
  }
});

test('the started page lists every city, by group, on the same one', () => {
  for (const [url, site, slug] of PAGES) {
    const sel = load({ url, site }).$('#city-select');
    const groups = Array.from(sel.children).map((c) => (c.tagName === 'OPTGROUP' ? c.label + ' ' + c.children.length : c.value));
    assert.deepEqual(groups, (slug ? [] : ['']).concat(['Metro 2', 'Top 50 1', 'gamma-or']), url);
    assert.equal(sel.value, slug, url);
    assert.deepEqual(marked(sel).map((o) => o.value), [slug], url);
  }
});

test('a city listed under two groups is selected once, at its first listing', () => {
  // Beta is in both Metro and Top 50.
  const sel = load({ url: '/cities/beta-ca/' }).$('#city-select');
  const beta = options(sel).filter((o) => o.value === 'beta-ca');
  assert.equal(beta.length, 2, 'fixture: Beta should be listed twice');
  assert.deepEqual(marked(sel), [beta[0]]);
});

test('picking a city goes to its page, on the same tab, with what belongs to no one city', () => {
  const { win, $ } = load({ url: '/cities/alpha-ca/?tab=forecast&view=materials&scope=all&tag=state:CA&budget=5000000&pci=60' });
  choose(win, $('#city-select'), 'beta-ca');
  assert.equal(win.__went.pathname, '/cities/beta-ca/');
  assert.deepEqual(Array.from(win.__went.searchParams), [['tab', 'forecast'], ['view', 'materials'], ['scope', 'all'], ['tag', 'state:CA']]);
});

test('picking a city on a page about none opens its Summary', () => {
  const { win, $ } = load({ url: '/explore/?tag=state:CA&q=al' });
  choose(win, $('#city-select'), 'beta-ca');
  assert.equal(win.__went.pathname + win.__went.search, '/cities/beta-ca/?tag=state%3ACA');
});

// A closed menu changes its value at each arrow press in some browsers, which
// must not leave the page before the reader has reached their city.
test('by keyboard the menu goes to a city on Enter, not at each arrow press', () => {
  const { win, $ } = load({});
  const sel = $('#city-select');
  const key = (k) => sel.dispatchEvent(new win.KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true }));
  key('ArrowDown');
  sel.value = 'beta-ca';
  sel.dispatchEvent(new win.Event('change'));
  assert.equal(win.__went, undefined, 'an arrow press left the page');
  sel.dispatchEvent(new win.Event('blur'));
  assert.equal(sel.value, 'alpha-ca', 'the menu names a city the page is not about');

  key('ArrowDown');
  sel.value = 'gamma-or';
  sel.dispatchEvent(new win.Event('change'));
  key('Enter');
  assert.equal(win.__went.pathname, '/cities/gamma-or/');
});

// keyPick is one key press and the value the browser moves the menu to on it.
function keyPick(win, sel, init, value) {
  sel.dispatchEvent(new win.KeyboardEvent('keydown', { ...init, bubbles: true, cancelable: true }));
  if (value === undefined) return;
  sel.value = value;
  sel.dispatchEvent(new win.Event('change'));
}

// Picking from an open list is one change, made on purpose, even after arrow
// presses that chose nothing.
for (const [name, init] of [['Alt+ArrowDown', { key: 'ArrowDown', altKey: true }], ['F4', { key: 'F4' }], ['Space', { key: ' ' }]]) {
  test('a city picked from the list ' + name + ' opened is gone to at once', () => {
    const { win, $ } = load({});
    const sel = $('#city-select');
    keyPick(win, sel, { key: 'ArrowUp' });
    keyPick(win, sel, init, 'beta-ca');
    assert.equal(win.__went?.pathname, '/cities/beta-ca/');
  });
}

test('a space typed in a city’s name does not open the list', () => {
  const { win, $ } = load({});
  const sel = $('#city-select');
  keyPick(win, sel, { key: 'b' }, 'beta-ca');
  keyPick(win, sel, { key: ' ' }, 'gamma-or');
  assert.equal(win.__went, undefined, 'typing left the page');
});
