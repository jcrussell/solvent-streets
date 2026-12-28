// The Data tab's sub-tabs: a tablist of its own under the headline tiles,
// one section in view at a time, named in the URL as ?view=.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { openCity, params } from './harness.mjs';
import { fullData, metaJSON } from './fixtures.mjs';

function open(query = '?city=alpha-ca&tab=data') {
  return openCity({ data: fullData, url: 'https://example.test/index.html' + query });
}

// shown is the sub-tab in view: the selected button's view, checked against
// the one panel that is not hidden.
function shown($$) {
  const on = $$('#data-tab .subtab-btn').filter(b => b.getAttribute('aria-selected') === 'true');
  assert.equal(on.length, 1, 'exactly one sub-tab is selected');
  const open = $$('#data-tab .subtab-panel').filter(p => !p.hidden).map(p => p.id);
  assert.deepEqual(open, [on[0].getAttribute('aria-controls')], 'only the selected sub-tab\'s panel shows');
  assert.equal(on[0].getAttribute('tabindex'), '0');
  return on[0].dataset.view;
}

test('the Data tab opens on Pavement, with its sections a named tablist', async () => {
  const { $, $$, win } = await open();
  assert.ok($('#data-tab').classList.contains('active'));
  assert.equal(shown($$), 'overview');
  const list = $('#data-views');
  assert.equal(list.getAttribute('role'), 'tablist');
  assert.ok((list.getAttribute('aria-label') || '').trim().length > 0, 'the sub-tablist has no accessible name');
  for (const b of $$('#data-tab .subtab-btn')) {
    assert.equal(b.getAttribute('role'), 'tab');
    const panel = $('#' + b.getAttribute('aria-controls'));
    assert.ok(panel, `${b.dataset.view} controls no panel`);
    assert.equal(panel.getAttribute('role'), 'tabpanel');
    assert.equal(panel.getAttribute('aria-labelledby'), b.id);
    assert.ok($('#data-tab').contains(panel));
  }
  // Pavement is the default and is not written.
  assert.equal(params(win).get('view'), null);
});

test('a sub-tab is not a page tab: opening one leaves the page\'s tab and its tab code alone', async () => {
  const { $, $$, win, flush } = await open();
  assert.equal($$('#data-tab .tab-btn, #data-tab .tab-content').length, 0);
  $('#data-view-roads-btn').click();
  await flush();
  assert.equal(shown($$), 'roads');
  assert.equal($$('.tab-btn.active').length, 1);
  assert.equal($('.tab-btn.active').dataset.tab, 'data-tab');
  assert.equal(params(win).get('tab'), 'data');
  assert.equal(params(win).get('view'), 'roads');
});

test('?view= opens a section, and an unknown one opens Pavement', async () => {
  let page = await open('?city=alpha-ca&tab=data&view=roads');
  assert.equal(shown(page.$$), 'roads');
  assert.equal(params(page.win).get('view'), 'roads', 'the boot replace dropped ?view=');
  page = await open('?city=alpha-ca&tab=data&view=nonsense');
  assert.equal(shown(page.$$), 'overview');
  assert.equal(params(page.win).get('view'), null);
});

test('?view= belongs to the Data tab: another tab neither reads nor writes it', async () => {
  const { $, $$, win, flush } = await open('?city=alpha-ca&tab=compare&view=roads');
  assert.equal(params(win).get('view'), null, 'Compare kept a ?view= it does nothing with');
  assert.equal(shown($$), 'overview');
  win.selectTab('data-tab');
  await flush();
  $('#data-view-roads-btn').click();
  await flush();
  win.selectTab('map-tab');
  await flush();
  assert.equal(params(win).get('view'), null);
  // Coming back, the section in view is still the one left.
  win.selectTab('data-tab');
  await flush();
  assert.equal(shown($$), 'roads');
  assert.equal(params(win).get('view'), 'roads');
});

test('back and forward move between sections', async () => {
  const { $, $$, win, flush } = await open();
  $('#data-view-roads-btn').click();
  await flush();
  win.history.back();
  await flush();
  assert.equal(shown($$), 'overview');
  win.history.forward();
  await flush();
  assert.equal(shown($$), 'roads');
});

test('arrow keys move between the sections on show', async () => {
  const { $, $$, win, flush } = await open();
  const key = (el, k) => el.dispatchEvent(new win.KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true }));
  key($('#data-view-overview-btn'), 'ArrowRight');
  await flush();
  assert.equal(shown($$), 'roads');
  assert.equal(win.document.activeElement.id, 'data-view-roads-btn');
  key($('#data-view-roads-btn'), 'Home');
  await flush();
  assert.equal(shown($$), 'overview');
  // From the first, left wraps to the last section on show.
  key($('#data-view-overview-btn'), 'ArrowLeft');
  await flush();
  const last = $$('#data-tab .subtab-btn').filter(b => !b.hidden).pop();
  assert.equal(shown($$), last.dataset.view);
  assert.equal($('.tab-btn.active').dataset.tab, 'data-tab', 'a sub-tab key moved the page\'s tab');
});

// noParking is meta.json for a city whose parking other owners maintain, and
// with every, for one with no parking at all.
const noParking = (every) => {
  const without = (stats) => stats.filter((s) => s.resource_type !== 'parking');
  return { ...metaJSON, city_stats: without(metaJSON.city_stats), stats: every ? without(metaJSON.stats) : metaJSON.stats };
};

test('a scope with no such section leaves the entry before it whole for Back', async () => {
  const { $, $$, win, flush } = await openCity({ data: { ...fullData, 'meta.json': noParking(false) },
    url: 'https://example.test/index.html?city=alpha-ca&tab=data&view=parking&scope=all' });
  assert.equal(shown($$), 'parking', 'fixture: every owner has parking');
  const entries = win.history.length;
  win.selectScope('city');
  await flush();
  assert.equal(win.history.length, entries + 1);
  assert.equal($('#data-view-parking-btn').hidden, true, 'fixture: the city has parking');
  assert.equal(shown($$), 'overview');
  win.history.back();
  await flush();
  assert.equal(params(win).get('scope'), 'all', 'the entry left was written over');
  assert.equal(params(win).get('view'), 'parking');
});

test('Back to a city restores a section the city between has none of', async () => {
  const { $$, win, flush } = await openCity({
    data: { 'cities/beta-ca/data/meta.json': noParking(true), ...fullData },
    url: 'https://example.test/index.html?city=alpha-ca&tab=data&view=parking' });
  assert.equal(shown($$), 'parking');
  win.selectCity('beta-ca');
  await flush(12);
  assert.equal(shown($$), 'overview', 'fixture: Beta has parking');
  win.history.back();
  await flush(12);
  assert.equal(params(win).get('city'), 'alpha-ca');
  assert.equal(shown($$), 'parking');
  assert.equal(params(win).get('view'), 'parking');
});

test('two Backs in a row keep the section of the entry they land on', async () => {
  const h = await openCity({ data: { 'cities/beta-ca/data/meta.json': noParking(true), ...fullData },
    url: 'https://example.test/index.html?city=alpha-ca&tab=data' });
  h.win.selectSubtab('data-tab', 'parking');
  h.win.selectSubtab('data-tab', 'overview');
  h.win.selectCity('beta-ca');
  await h.flush(12);
  h.hold('cities/alpha-ca/data/meta.json');
  h.win.history.back();
  await h.flush();
  h.win.history.back();
  await h.flush();
  h.release('cities/alpha-ca/data/meta.json');
  await h.flush(12);
  assert.equal(params(h.win).get('view'), 'parking', 'the entry was written over');
  assert.equal(shown(h.$$), 'parking');
});
